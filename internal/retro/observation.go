package retro

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

const (
	StatusOpen      = "open"
	StatusWatching  = "watching"
	StatusGraduated = "graduated"
	StatusDismissed = "dismissed"

	ScopeRepo    = "repo"
	ScopeFactory = "factory"
	ScopeUnknown = "unknown"
)

var validSources = map[string]bool{
	"human-pr-review": true,
	"external-review": true,
	"post-merge-fix":  true,
	"agent-friction":  true,
	"prod-incident":   true,
}

var validScopes = map[string]bool{
	ScopeRepo:    true,
	ScopeFactory: true,
	ScopeUnknown: true,
}

var validStatuses = map[string]bool{
	StatusOpen:      true,
	StatusWatching:  true,
	StatusGraduated: true,
	StatusDismissed: true,
}

// ObservationResolution records how an observation was triaged during a retro.
type ObservationResolution struct {
	ResolvedAt   string `json:"resolved_at"`
	PostmortemID string `json:"postmortem_id,omitempty"`
	ReviewAfter  string `json:"review_after,omitempty"`
	Reason       string `json:"reason"`
}

// Observation is a single post-PR correction, external review note, or friction record
// stored at .trellis/observations/OBS-*.yaml.
type Observation struct {
	SchemaVersion string                 `json:"schema_version"`
	ObsID         string                 `json:"obs_id"`
	CreatedAt     string                 `json:"created_at"`
	Source        string                 `json:"source"`
	Summary       string                 `json:"summary"`
	Scope         string                 `json:"scope"`
	Status        string                 `json:"status"`
	Ref           string                 `json:"ref,omitempty"`
	CommitSHA     string                 `json:"commit_sha,omitempty"`
	Files         []string               `json:"files,omitempty"`
	Tags          []string               `json:"tags,omitempty"`
	Excerpt       string                 `json:"excerpt,omitempty"`
	Resolution    *ObservationResolution `json:"resolution,omitempty"`
}

// CaptureOptions supplies fields for creating a new observation YAML file.
type CaptureOptions struct {
	Source  string
	Summary string
	Scope   string
	Ref     string
	Files   []string
	Tags    []string
	Excerpt string
}

// CaptureResult describes the saved observation record.
type CaptureResult struct {
	ObsID       string      `json:"obs_id"`
	Path        string      `json:"path"`
	Observation Observation `json:"observation"`
}

// CaptureObservation creates a new .trellis/observations/OBS-YYYYMMDD-xxxx.yaml file.
func CaptureObservation(targetDir string, opts CaptureOptions) (CaptureResult, error) {
	if !validSources[opts.Source] {
		return CaptureResult{}, fmt.Errorf("invalid --source %q (expected human-pr-review, external-review, post-merge-fix, agent-friction, or prod-incident)", opts.Source)
	}
	summary := strings.TrimSpace(opts.Summary)
	if summary == "" {
		return CaptureResult{}, fmt.Errorf("--summary is required")
	}
	scope := opts.Scope
	if scope == "" {
		scope = ScopeUnknown
	}
	if !validScopes[scope] {
		return CaptureResult{}, fmt.Errorf("invalid --scope %q (expected repo, factory, or unknown)", scope)
	}

	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return CaptureResult{}, err
	}
	obsDir := filepath.Join(absTarget, ".trellis", "observations")
	if err := os.MkdirAll(obsDir, 0o755); err != nil {
		return CaptureResult{}, fmt.Errorf("create observations dir: %w", err)
	}

	now := time.Now().UTC()
	obsID := fmt.Sprintf("OBS-%s-%s", now.Format("20060102"), shortRandHex(4))
	commitSHA := gitdiff.ResolveCommitSHA(absTarget, "HEAD")

	obs := Observation{
		SchemaVersion: "1.0.0",
		ObsID:         obsID,
		CreatedAt:     now.Format(time.RFC3339),
		Source:        opts.Source,
		Summary:       summary,
		Scope:         scope,
		Status:        StatusOpen,
		Ref:           strings.TrimSpace(opts.Ref),
		CommitSHA:     commitSHA,
		Files:         cleanStringSlice(opts.Files),
		Tags:          cleanStringSlice(opts.Tags),
		Excerpt:       strings.TrimRight(opts.Excerpt, "\r\n"),
	}

	outPath := filepath.Join(obsDir, obsID+".yaml")
	if err := writeObservationYAML(outPath, obs); err != nil {
		return CaptureResult{}, err
	}
	return CaptureResult{
		ObsID:       obsID,
		Path:        outPath,
		Observation: obs,
	}, nil
}

// LoadObservations reads all .trellis/observations/*.yaml files sorted by obs_id.
func LoadObservations(targetDir string) ([]Observation, error) {
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return nil, err
	}
	obsDir := filepath.Join(absTarget, ".trellis", "observations")
	entries, err := os.ReadDir(obsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Observation{}, nil
		}
		return nil, fmt.Errorf("read %s: %w", obsDir, err)
	}
	var out []Observation
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !(strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")) {
			continue
		}
		obs, err := readObservationYAML(filepath.Join(obsDir, name))
		if err != nil {
			return nil, err
		}
		out = append(out, obs)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ObsID < out[j].ObsID })
	return out, nil
}

// ResolveOptions configures resolving an observation after retro triage.
type ResolveOptions struct {
	ObsID        string
	Status       string
	Scope        string
	PostmortemID string
	ReviewAfter  string
	Reason       string
}

// ResolveObservation transitions an observation's lifecycle status and writes it back cleanly.
func ResolveObservation(targetDir string, opts ResolveOptions) (Observation, error) {
	if strings.TrimSpace(opts.ObsID) == "" {
		return Observation{}, fmt.Errorf("--id is required")
	}
	if !validStatuses[opts.Status] || opts.Status == StatusOpen {
		return Observation{}, fmt.Errorf("invalid resolve --status %q (expected watching, graduated, or dismissed)", opts.Status)
	}
	reason := strings.TrimSpace(opts.Reason)
	if reason == "" {
		return Observation{}, fmt.Errorf("--reason is required when resolving an observation")
	}
	if opts.Status == StatusGraduated && strings.TrimSpace(opts.PostmortemID) == "" {
		return Observation{}, fmt.Errorf("--pm <PM-id> is required when resolving with --status graduated")
	}
	if opts.Scope != "" && !validScopes[opts.Scope] {
		return Observation{}, fmt.Errorf("invalid --scope %q (expected repo, factory, or unknown)", opts.Scope)
	}

	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return Observation{}, err
	}
	obsPath := filepath.Join(absTarget, ".trellis", "observations", opts.ObsID+".yaml")
	obs, err := readObservationYAML(obsPath)
	if err != nil {
		return Observation{}, err
	}

	obs.Status = opts.Status
	if opts.Scope != "" {
		obs.Scope = opts.Scope
	}
	obs.Resolution = &ObservationResolution{
		ResolvedAt:   time.Now().UTC().Format(time.RFC3339),
		PostmortemID: strings.TrimSpace(opts.PostmortemID),
		ReviewAfter:  strings.TrimSpace(opts.ReviewAfter),
		Reason:       reason,
	}

	if err := writeObservationYAML(obsPath, obs); err != nil {
		return Observation{}, err
	}
	return obs, nil
}

func readObservationYAML(path string) (Observation, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Observation{}, fmt.Errorf("read %s: %w", path, err)
	}
	parsed, err := yamlparse.Parse(string(raw))
	if err != nil {
		return Observation{}, fmt.Errorf("parse %s: %w", path, err)
	}
	encoded, err := json.Marshal(parsed)
	if err != nil {
		return Observation{}, fmt.Errorf("marshal %s: %w", path, err)
	}
	var obs Observation
	if err := json.Unmarshal(encoded, &obs); err != nil {
		return Observation{}, fmt.Errorf("decode %s: %w", path, err)
	}
	return obs, nil
}

func writeObservationYAML(path string, obs Observation) error {
	var b strings.Builder
	b.WriteString("schema_version: " + strconv.Quote(obs.SchemaVersion) + "\n")
	b.WriteString("obs_id: " + strconv.Quote(obs.ObsID) + "\n")
	b.WriteString("created_at: " + strconv.Quote(obs.CreatedAt) + "\n")
	b.WriteString("source: " + strconv.Quote(obs.Source) + "\n")
	b.WriteString("summary: " + strconv.Quote(obs.Summary) + "\n")
	b.WriteString("scope: " + strconv.Quote(obs.Scope) + "\n")
	b.WriteString("status: " + strconv.Quote(obs.Status) + "\n")
	if obs.Ref != "" {
		b.WriteString("ref: " + strconv.Quote(obs.Ref) + "\n")
	}
	if obs.CommitSHA != "" {
		b.WriteString("commit_sha: " + strconv.Quote(obs.CommitSHA) + "\n")
	}
	if len(obs.Files) > 0 {
		b.WriteString("files:\n")
		for _, f := range obs.Files {
			b.WriteString("  - " + strconv.Quote(f) + "\n")
		}
	}
	if len(obs.Tags) > 0 {
		b.WriteString("tags:\n")
		for _, t := range obs.Tags {
			b.WriteString("  - " + strconv.Quote(t) + "\n")
		}
	}
	if obs.Excerpt != "" {
		b.WriteString("excerpt: |-\n")
		for _, line := range strings.Split(strings.ReplaceAll(obs.Excerpt, "\r\n", "\n"), "\n") {
			b.WriteString("  " + line + "\n")
		}
	}
	if obs.Resolution != nil {
		b.WriteString("resolution:\n")
		b.WriteString("  resolved_at: " + strconv.Quote(obs.Resolution.ResolvedAt) + "\n")
		if obs.Resolution.PostmortemID != "" {
			b.WriteString("  postmortem_id: " + strconv.Quote(obs.Resolution.PostmortemID) + "\n")
		}
		if obs.Resolution.ReviewAfter != "" {
			b.WriteString("  review_after: " + strconv.Quote(obs.Resolution.ReviewAfter) + "\n")
		}
		b.WriteString("  reason: " + strconv.Quote(obs.Resolution.Reason) + "\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func cleanStringSlice(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func shortRandHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(buf)
}
