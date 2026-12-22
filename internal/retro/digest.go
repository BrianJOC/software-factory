package retro

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

// DigestOptions configures the 4-stream deterministic retro aggregation window.
type DigestOptions struct {
	Since          string // duration like "14d" or git ref/date; defaults to "14d"
	ChurnThreshold int    // minimum touches in window to flag high-churn file; defaults to 3
}

// VerdictSignal captures a candidate_rule, CHALLENGE, or BLOCK finding from .trellis/verdicts/*.json.
type VerdictSignal struct {
	File          string `json:"file"`
	Reviewer      string `json:"reviewer"`
	Verdict       string `json:"verdict"`
	FindingID     string `json:"finding_id,omitempty"`
	Category      string `json:"category,omitempty"`
	Severity      string `json:"severity,omitempty"`
	Path          string `json:"path,omitempty"`
	Message       string `json:"message,omitempty"`
	CandidateRule string `json:"candidate_rule,omitempty"`
}

// RunAuditSignal captures retries, blocks, or HITL guard violations from .trellis/runs/*/audit.jsonl.
type RunAuditSignal struct {
	RunID  string `json:"run_id"`
	Event  string `json:"event"`
	Stage  string `json:"stage,omitempty"`
	Detail string `json:"detail,omitempty"`
	At     string `json:"at,omitempty"`
}

// GitCommitSignal represents a revert or post-review fixup commit in git history.
type GitCommitSignal struct {
	SHA     string   `json:"sha"`
	Date    string   `json:"date"`
	Kind    string   `json:"kind"` // "revert" or "fixup"
	Subject string   `json:"subject"`
	Files   []string `json:"files,omitempty"`
}

// FileChurn captures a file modified repeatedly within the retro window.
type FileChurn struct {
	Path    string `json:"path"`
	Touches int    `json:"touches"`
}

// RetirementAlert flags an existing postmortem guardrail due for retirement or API escalation.
type RetirementAlert struct {
	PostmortemID   string  `json:"postmortem_id"`
	Path           string  `json:"path"`
	TargetLayer    string  `json:"target_layer"`
	Reason         string  `json:"reason"`
	TriggeredCount int     `json:"triggered_count"`
	RecurredCount  int     `json:"recurred_count"`
	PreventedCount int     `json:"prevented_count"`
	RecurrenceRate float64 `json:"recurrence_rate"`
}

// WeedCluster groups recurring signals by tag or directory prefix for human retro triage.
type WeedCluster struct {
	ClusterKey     string   `json:"cluster_key"`
	SignalCount    int      `json:"signal_count"`
	ScopeHint      string   `json:"scope_hint"` // "repo", "factory", "mixed", "unknown"
	ObservationIDs []string `json:"observation_ids,omitempty"`
	VerdictRefs    []string `json:"verdict_refs,omitempty"`
	HighChurnFiles []string `json:"high_churn_files,omitempty"`
	Summaries      []string `json:"summaries,omitempty"`
}

// InvalidatedAssumption captures an invalidated assumption-graph node discovered under docs/.
type InvalidatedAssumption struct {
	ID            string   `json:"id"`
	Type          string   `json:"type,omitempty"`
	Path          string   `json:"path"`
	InvalidatedBy string   `json:"invalidated_by,omitempty"`
	CodeRefs      []string `json:"code_refs,omitempty"`
}

// RetroDigest aggregates all deterministic evidence streams for batch retro triage.
type RetroDigest struct {
	SchemaVersion          string                  `json:"schema_version"`
	GeneratedAt            string                  `json:"generated_at"`
	TargetPath             string                  `json:"target_path"`
	Window                 string                  `json:"window"`
	OpenObservations       []Observation           `json:"open_observations"`
	WatchObservations      []Observation           `json:"watching_observations"`
	VerdictSignals         []VerdictSignal         `json:"verdict_signals"`
	RunAuditSignals        []RunAuditSignal        `json:"run_audit_signals"`
	GitSignals             []GitCommitSignal       `json:"git_signals"`
	HighChurnFiles         []FileChurn             `json:"high_churn_files"`
	RetirementAlerts       []RetirementAlert       `json:"retirement_alerts"`
	InvalidatedAssumptions []InvalidatedAssumption `json:"invalidated_assumptions"`
	CandidateClusters      []WeedCluster           `json:"candidate_clusters"`
}

// BuildRetroDigest scans observations, verdicts/runs, git history, and postmortem scorecards.
func BuildRetroDigest(targetDir string, opts DigestOptions) (RetroDigest, error) {
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return RetroDigest{}, err
	}
	since := strings.TrimSpace(opts.Since)
	if since == "" {
		since = "14d"
	}
	churnMin := opts.ChurnThreshold
	if churnMin <= 0 {
		churnMin = 3
	}

	allObs, err := LoadObservations(absTarget)
	if err != nil {
		return RetroDigest{}, err
	}
	openObs := []Observation{}
	watchObs := []Observation{}
	for _, o := range allObs {
		switch o.Status {
		case StatusOpen:
			openObs = append(openObs, o)
		case StatusWatching:
			watchObs = append(watchObs, o)
		}
	}

	verdictSigs := collectVerdictSignals(absTarget)
	runSigs := collectRunAuditSignals(absTarget)
	gitSigs, churn := collectGitSignals(absTarget, since, churnMin)
	retireAlerts := collectRetirementAlerts(absTarget)
	invalidatedAssumptions := collectInvalidatedAssumptions(absTarget)
	clusters := buildClusters(openObs, watchObs, verdictSigs, churn)

	return RetroDigest{
		SchemaVersion:          "1.0.0",
		GeneratedAt:            time.Now().UTC().Format(time.RFC3339),
		TargetPath:             absTarget,
		Window:                 since,
		OpenObservations:       openObs,
		WatchObservations:      watchObs,
		VerdictSignals:         verdictSigs,
		RunAuditSignals:        runSigs,
		GitSignals:             gitSigs,
		HighChurnFiles:         churn,
		RetirementAlerts:       retireAlerts,
		InvalidatedAssumptions: invalidatedAssumptions,
		CandidateClusters:      clusters,
	}, nil
}

func collectVerdictSignals(root string) []VerdictSignal {
	out := []VerdictSignal{}
	dir := filepath.Join(root, ".trellis", "verdicts")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var v struct {
			Reviewer json.RawMessage `json:"reviewer"`
			Verdict  string          `json:"verdict"`
			Findings []struct {
				ID            string `json:"id"`
				Category      string `json:"category"`
				Severity      string `json:"severity"`
				Path          string `json:"path"`
				Location      string `json:"location"`
				Message       string `json:"message"`
				Claim         string `json:"claim"`
				CandidateRule string `json:"candidate_rule"`
			} `json:"findings"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			continue
		}
		verdict := strings.TrimSpace(v.Verdict)
		if verdict == "" {
			continue
		}
		reviewerName := resolveReviewerName(v.Reviewer)
		relFile := filepath.ToSlash(filepath.Join(".trellis/verdicts", e.Name()))
		matchedFinding := false
		for _, f := range v.Findings {
			if f.CandidateRule != "" || verdict == "CHALLENGE" || verdict == "BLOCK" {
				matchedFinding = true
				path := f.Path
				if path == "" {
					path = f.Location
				}
				msg := f.Message
				if msg == "" {
					msg = f.Claim
				}
				out = append(out, VerdictSignal{
					File:          relFile,
					Reviewer:      reviewerName,
					Verdict:       verdict,
					FindingID:     f.ID,
					Category:      f.Category,
					Severity:      f.Severity,
					Path:          path,
					Message:       msg,
					CandidateRule: f.CandidateRule,
				})
			}
		}
		if !matchedFinding && (verdict == "CHALLENGE" || verdict == "BLOCK") {
			out = append(out, VerdictSignal{
				File:     relFile,
				Reviewer: reviewerName,
				Verdict:  verdict,
			})
		}
	}
	return out
}

func resolveReviewerName(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Skill string `json:"skill"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return strings.TrimSpace(obj.Skill)
	}
	return ""
}

func collectRunAuditSignals(root string) []RunAuditSignal {
	out := []RunAuditSignal{}
	runsDir := filepath.Join(root, ".trellis", "runs")
	entries, err := os.ReadDir(runsDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		auditPath := filepath.Join(runsDir, e.Name(), "audit.jsonl")
		f, err := os.Open(auditPath)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var ev struct {
				Event     string `json:"event"`
				Stage     string `json:"stage"`
				StageID   string `json:"stage_id"`
				Detail    string `json:"detail"`
				Note      string `json:"note"`
				Timestamp string `json:"timestamp"`
			}
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				continue
			}
			upper := strings.ToUpper(ev.Event)
			if strings.Contains(upper, "FAIL") || strings.Contains(upper, "RETRY") ||
				strings.Contains(upper, "INCONCLUSIVE") || strings.Contains(upper, "BLOCK") ||
				strings.Contains(upper, "VIOLATION") {
				st := ev.Stage
				if st == "" {
					st = ev.StageID
				}
				det := ev.Detail
				if det == "" {
					det = ev.Note
				}
				out = append(out, RunAuditSignal{
					RunID:  e.Name(),
					Event:  ev.Event,
					Stage:  st,
					Detail: det,
					At:     ev.Timestamp,
				})
			}
		}
		_ = f.Close()
	}
	return out
}

func collectGitSignals(root, since string, churnMin int) ([]GitCommitSignal, []FileChurn) {
	commits := []GitCommitSignal{}
	churnOut := []FileChurn{}

	gitArgs := []string{"log", "--no-merges", "--date=short", "--pretty=format:===COMMIT===%H|%ad|%s", "--name-only"}
	if strings.HasSuffix(since, "d") {
		if days, err := strconv.Atoi(strings.TrimSuffix(since, "d")); err == nil && days > 0 {
			gitArgs = append(gitArgs, fmt.Sprintf("--since=%d days ago", days))
		}
	} else if since != "" {
		gitArgs = append(gitArgs, since+"..HEAD")
	}

	cmd := exec.Command("git", gitArgs...)
	cmd.Dir = root
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return commits, churnOut
	}

	fileCounts := map[string]int{}
	var curSHA, curDate, curSubj string
	var curFiles []string

	flush := func() {
		if curSHA == "" {
			return
		}
		for _, f := range curFiles {
			fileCounts[f]++
		}
		lower := strings.ToLower(curSubj)
		kind := ""
		if strings.HasPrefix(lower, "revert ") || strings.Contains(lower, "revert \"") {
			kind = "revert"
		} else if strings.HasPrefix(lower, "fixup!") || strings.Contains(lower, "review") ||
			strings.Contains(lower, "hotfix") || strings.Contains(lower, "correction") {
			kind = "fixup"
		}
		if kind != "" {
			shaShort := curSHA
			if len(shaShort) > 10 {
				shaShort = shaShort[:10]
			}
			commits = append(commits, GitCommitSignal{
				SHA:     shaShort,
				Date:    curDate,
				Kind:    kind,
				Subject: curSubj,
				Files:   append([]string{}, curFiles...),
			})
		}
		curSHA, curDate, curSubj = "", "", ""
		curFiles = nil
	}

	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "===COMMIT===") {
			flush()
			parts := strings.SplitN(strings.TrimPrefix(line, "===COMMIT==="), "|", 3)
			if len(parts) == 3 {
				curSHA, curDate, curSubj = parts[0], parts[1], parts[2]
			}
			continue
		}
		if line != "" && curSHA != "" {
			curFiles = append(curFiles, filepath.ToSlash(line))
		}
	}
	flush()

	for p, n := range fileCounts {
		if n >= churnMin {
			churnOut = append(churnOut, FileChurn{Path: p, Touches: n})
		}
	}
	sort.Slice(churnOut, func(i, j int) bool {
		if churnOut[i].Touches != churnOut[j].Touches {
			return churnOut[i].Touches > churnOut[j].Touches
		}
		return churnOut[i].Path < churnOut[j].Path
	})
	return commits, churnOut
}

func collectRetirementAlerts(root string) []RetirementAlert {
	alerts := []RetirementAlert{}
	dir := filepath.Join(root, ".trellis", "postmortems")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return alerts
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !(strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")) {
			continue
		}
		full := filepath.Join(dir, name)
		info, statErr := os.Stat(full)
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		parsed, err := yamlparse.Parse(string(raw))
		if err != nil {
			continue
		}
		encoded, err := json.Marshal(parsed)
		if err != nil {
			continue
		}
		var pm struct {
			PostmortemID   string `json:"postmortem_id"`
			PyramidRouting struct {
				TargetLayer string `json:"target_layer"`
			} `json:"pyramid_routing"`
			ProofAndRetirement struct {
				ReviewAfterDays  int `json:"review_after_days"`
				ScorecardMetrics struct {
					TriggeredCount int `json:"triggered_count"`
					RecurredCount  int `json:"recurred_count"`
					PreventedCount int `json:"prevented_count"`
				} `json:"scorecard_metrics"`
			} `json:"proof_and_retirement"`
		}
		if err := json.Unmarshal(encoded, &pm); err != nil || pm.PostmortemID == "" {
			continue
		}
		sc := pm.ProofAndRetirement.ScorecardMetrics
		rate := 0.0
		if sc.TriggeredCount > 0 {
			rate = float64(sc.RecurredCount) / float64(sc.TriggeredCount)
		}
		var reasons []string
		if sc.TriggeredCount >= 5 && rate > 0.15 {
			reasons = append(reasons, fmt.Sprintf("recurrence rate %.0f%% exceeds 15%% threshold; escalate to API redesign", rate*100))
		}
		if sc.TriggeredCount >= 30 && sc.PreventedCount == 0 {
			reasons = append(reasons, "zero prevented occurrences after 30+ triggers; candidate for retirement")
		}
		if statErr == nil && pm.ProofAndRetirement.ReviewAfterDays > 0 {
			ageDays := int(time.Since(info.ModTime()).Hours() / 24)
			if ageDays >= pm.ProofAndRetirement.ReviewAfterDays {
				reasons = append(reasons, fmt.Sprintf("review_after_days (%d) elapsed (age %d days)", pm.ProofAndRetirement.ReviewAfterDays, ageDays))
			}
		}
		if len(reasons) > 0 {
			alerts = append(alerts, RetirementAlert{
				PostmortemID:   pm.PostmortemID,
				Path:           filepath.ToSlash(filepath.Join(".trellis/postmortems", name)),
				TargetLayer:    pm.PyramidRouting.TargetLayer,
				Reason:         strings.Join(reasons, "; "),
				TriggeredCount: sc.TriggeredCount,
				RecurredCount:  sc.RecurredCount,
				PreventedCount: sc.PreventedCount,
				RecurrenceRate: rate,
			})
		}
	}
	sort.Slice(alerts, func(i, j int) bool { return alerts[i].PostmortemID < alerts[j].PostmortemID })
	return alerts
}

func collectInvalidatedAssumptions(root string) []InvalidatedAssumption {
	out := []InvalidatedAssumption{}
	docsDir := filepath.Join(root, "docs")
	info, err := os.Stat(docsDir)
	if err != nil || !info.IsDir() {
		return out
	}
	_ = filepath.WalkDir(docsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if path != docsDir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		fm, _, hasFM, err := yamlparse.SplitFrontmatter(string(raw))
		if err != nil || !hasFM {
			return nil
		}
		parsed, err := yamlparse.Parse(fm)
		if err != nil {
			return nil
		}
		doc, ok := parsed.(map[string]any)
		if !ok {
			return nil
		}
		id := strings.TrimSpace(asString(doc["id"]))
		status := strings.TrimSpace(asString(doc["status"]))
		if id == "" || status != "invalidated" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		out = append(out, InvalidatedAssumption{
			ID:            id,
			Type:          strings.TrimSpace(asString(doc["type"])),
			Path:          filepath.ToSlash(rel),
			InvalidatedBy: strings.TrimSpace(asString(doc["invalidated_by"])),
			CodeRefs:      asStringSlice(doc["code_refs"]),
		})
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asStringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	var out []string
	for _, item := range raw {
		if s, ok := item.(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func buildClusters(openObs, watchObs []Observation, verdicts []VerdictSignal, churn []FileChurn) []WeedCluster {
	type acc struct {
		key      string
		obsIDs   map[string]bool
		vRefs    map[string]bool
		churnSet map[string]bool
		scopes   map[string]bool
		sums     []string
		count    int
	}
	buckets := map[string]*acc{}
	get := func(key string) *acc {
		if buckets[key] == nil {
			buckets[key] = &acc{
				key:      key,
				obsIDs:   map[string]bool{},
				vRefs:    map[string]bool{},
				churnSet: map[string]bool{},
				scopes:   map[string]bool{},
			}
		}
		return buckets[key]
	}

	allObs := append([]Observation{}, openObs...)
	allObs = append(allObs, watchObs...)
	for _, o := range allObs {
		keys := []string{}
		for _, t := range o.Tags {
			keys = append(keys, "tag:"+strings.ToLower(t))
		}
		if len(keys) == 0 && len(o.Files) > 0 {
			keys = append(keys, "area:"+areaPrefix(o.Files[0]))
		}
		if len(keys) == 0 {
			keys = append(keys, "source:"+o.Source)
		}
		for _, k := range keys {
			b := get(k)
			if !b.obsIDs[o.ObsID] {
				b.obsIDs[o.ObsID] = true
				b.count++
				b.sums = append(b.sums, fmt.Sprintf("[%s/%s] %s", o.ObsID, o.Status, o.Summary))
			}
			b.scopes[o.Scope] = true
		}
	}

	for _, v := range verdicts {
		k := ""
		if v.Category != "" {
			k = "tag:" + strings.ToLower(v.Category)
		} else if v.Path != "" {
			k = "area:" + areaPrefix(v.Path)
		} else {
			k = "verdict:" + v.Reviewer
		}
		b := get(k)
		ref := v.File
		if v.FindingID != "" {
			ref += "#" + v.FindingID
		}
		if !b.vRefs[ref] {
			b.vRefs[ref] = true
			b.count++
			msg := v.CandidateRule
			if msg == "" {
				msg = v.Message
			}
			if msg != "" {
				b.sums = append(b.sums, fmt.Sprintf("[%s] %s", v.Verdict, msg))
			}
		}
		b.scopes[ScopeRepo] = true
	}

	for _, fc := range churn {
		k := "area:" + areaPrefix(fc.Path)
		if b, exists := buckets[k]; exists {
			b.churnSet[fc.Path] = true
		}
	}

	clusters := make([]WeedCluster, 0, len(buckets))
	for _, b := range buckets {
		clusters = append(clusters, WeedCluster{
			ClusterKey:     b.key,
			SignalCount:    b.count,
			ScopeHint:      rollupScope(b.scopes),
			ObservationIDs: sortedMapKeys(b.obsIDs),
			VerdictRefs:    sortedMapKeys(b.vRefs),
			HighChurnFiles: sortedMapKeys(b.churnSet),
			Summaries:      b.sums,
		})
	}
	sort.Slice(clusters, func(i, j int) bool {
		if clusters[i].SignalCount != clusters[j].SignalCount {
			return clusters[i].SignalCount > clusters[j].SignalCount
		}
		return clusters[i].ClusterKey < clusters[j].ClusterKey
	})
	return clusters
}

func areaPrefix(p string) string {
	norm := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(p)), "./")
	parts := strings.Split(norm, "/")
	if len(parts) >= 2 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

func rollupScope(scopes map[string]bool) string {
	hasRepo := scopes[ScopeRepo]
	hasFactory := scopes[ScopeFactory]
	switch {
	case hasRepo && hasFactory:
		return "mixed"
	case hasFactory:
		return ScopeFactory
	case hasRepo:
		return ScopeRepo
	default:
		return ScopeUnknown
	}
}

func sortedMapKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
