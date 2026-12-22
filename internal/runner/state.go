package runner

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BrianJOC/software-factory/internal/schema"
)

const (
	StatusPending     = "PENDING"
	StatusRunning     = "RUNNING"
	StatusWaitingHITL = "WAITING_HITL"
	StatusFailed      = "FAILED"
	StatusCompleted   = "COMPLETED"

	ModeInteractive = "interactive"
	ModeDryRun      = "dry-run"
	ModeExec        = "exec"
)

// ApprovalRecord stores an explicit human sign-off bound to commit SHA and stage ID.
type ApprovalRecord struct {
	BaseSHA    string `json:"base_sha,omitempty"`
	StageID    string `json:"stage_id"`
	Approver   string `json:"approver"`
	ApprovedAt string `json:"approved_at"`
	CommitSHA  string `json:"commit_sha,omitempty"`
	Note       string `json:"note,omitempty"`
}

func (a ApprovalRecord) auditDetail() string {
	detail := fmt.Sprintf("approver=%s commit=%s", a.Approver, a.CommitSHA)
	if a.BaseSHA != "" {
		detail += fmt.Sprintf(" base=%s approved_at=%s", a.BaseSHA, a.ApprovedAt)
	}
	return detail
}

// PhaseState persists durable state-machine checkpoints in .trellis/runs/<run_id>/phase-state.json.
type PhaseState struct {
	Solo              *soloRequest `json:"solo_request,omitempty"`
	FeedbackHead      string       `json:"feedback_head,omitempty"`
	FeedbackBase      string       `json:"feedback_base,omitempty"`
	nextHead          string
	PullRequest       *PullRequestRef           `json:"pull_request,omitempty"`
	PreparedSpec      *Artifact                 `json:"prepared_spec,omitempty"`
	PostCheck         string                    `json:"post_check_in_flight,omitempty"`
	Reviews           map[string]*ReviewState   `json:"reviews,omitempty"`
	RecipeSHA         string                    `json:"recipe_sha256,omitempty"`
	Frontiers         map[string]*FrontierState `json:"frontiers,omitempty"`
	SchemaVersion     string                    `json:"schema_version"`
	RunID             string                    `json:"run_id"`
	RecipeID          string                    `json:"recipe_id"`
	RecipePath        string                    `json:"recipe_path"`
	Mode              string                    `json:"mode"`
	CurrentStageIndex int                       `json:"current_stage_index"`
	CurrentStageID    string                    `json:"current_stage_id"`
	Status            string                    `json:"status"`
	FrozenSpecHash    string                    `json:"frozen_spec_hash,omitempty"`
	HeadCommitSHA     string                    `json:"head_commit_sha,omitempty"`
	Approvals         map[string]ApprovalRecord `json:"approvals"`
	StageEvidence     map[string]string         `json:"stage_evidence,omitempty"`
	StageCompletions  map[string]string         `json:"stage_completions,omitempty"`
	RetryCounts       map[string]int            `json:"retry_counts"`
	CompletedStages   []string                  `json:"completed_stages"`
	TicketStates      map[string]string         `json:"ticket_states,omitempty"`
	LastMessage       string                    `json:"last_message,omitempty"`
	UpdatedAt         string                    `json:"updated_at"`
}

// AuditEntry is one append-only hash-chained record in audit.jsonl.
type AuditEntry struct {
	Seq       int    `json:"seq"`
	Timestamp string `json:"timestamp"`
	Event     string `json:"event"`
	StageID   string `json:"stage_id"`
	Detail    string `json:"detail"`
	PrevHash  string `json:"prev_hash"`
	Hash      string `json:"_hash"`
}

// RunDir returns the directory for runID inside repoDir.
func RunDir(repoDir, runID string) string {
	return filepath.Join(repoDir, ".trellis", "runs", runID)
}

// SaveState writes phase-state.json atomically.
func SaveState(repoDir string, st PhaseState) error {
	dir := RunDir(repoDir, st.RunID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	st.SchemaVersion = "1.0.0"
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if st.Frontiers == nil {
		st.Frontiers = map[string]*FrontierState{}
	}
	if st.Approvals == nil {
		st.Approvals = map[string]ApprovalRecord{}
	}
	if st.StageCompletions == nil {
		st.StageCompletions = map[string]string{}
	}
	if st.RetryCounts == nil {
		st.RetryCounts = map[string]int{}
	}
	if st.CompletedStages == nil {
		st.CompletedStages = []string{}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeCheckpoint(filepath.Join(dir, "phase-state.json"), append(data, '\n'))
}

// LoadState reads phase-state.json for runID.
func LoadState(repoDir, runID string) (PhaseState, error) {
	if !safeID(runID) {
		return PhaseState{}, fmt.Errorf("invalid run ID")
	}
	path := filepath.Join(RunDir(repoDir, runID), "phase-state.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return PhaseState{}, fmt.Errorf("load phase-state %s: %w", path, err)
	}
	var st PhaseState
	if err := json.Unmarshal(raw, &st); err != nil {
		return PhaseState{}, fmt.Errorf("parse phase-state %s: %w", path, err)
	}
	if st.Frontiers == nil {
		st.Frontiers = map[string]*FrontierState{}
	}
	if st.Approvals == nil {
		st.Approvals = map[string]ApprovalRecord{}
	}
	if st.StageCompletions == nil {
		st.StageCompletions = map[string]string{}
	}
	if st.RetryCounts == nil {
		st.RetryCounts = map[string]int{}
	}
	if st.RunID != runID || st.CurrentStageIndex < 0 {
		return PhaseState{}, fmt.Errorf("invalid run checkpoint")
	}
	if st.TicketStates == nil {
		st.TicketStates = map[string]string{}
	}
	return st, nil
}

// AppendAudit appends a hash-chained JSONL entry to .trellis/runs/<run_id>/audit.jsonl.
func AppendAudit(repoDir, runID, event, stageID, detail string) (AuditEntry, error) {
	dir := RunDir(repoDir, runID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return AuditEntry{}, err
	}
	logPath := filepath.Join(dir, "audit.jsonl")

	seq := 1
	prevHash := "0000000000000000"
	if raw, err := os.ReadFile(logPath); err == nil {
		lines := nonEmptyLines(string(raw))
		if len(lines) > 0 {
			var last AuditEntry
			if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
				return AuditEntry{}, fmt.Errorf("corrupt audit.jsonl tail: %w", err)
			}
			seq = last.Seq + 1
			prevHash = last.Hash
		}
	}

	entry := AuditEntry{
		Seq:       seq,
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		Event:     event,
		StageID:   stageID,
		Detail:    detail,
		PrevHash:  prevHash,
	}
	entry.Hash = computeAuditHash(entry)

	line, err := json.Marshal(entry)
	if err != nil {
		return AuditEntry{}, err
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return AuditEntry{}, err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return AuditEntry{}, err
	}
	return entry, nil
}

// VerifyAuditChain validates the SHA-256 hash chain of audit.jsonl for runID.
func VerifyAuditChain(repoDir, runID string) (int, error) {
	entries, err := verifiedAudit(repoDir, runID)
	return len(entries), err
}

func verifiedAudit(repoDir, runID string) ([]AuditEntry, error) {
	logPath := filepath.Join(RunDir(repoDir, runID), "audit.jsonl")
	raw, err := os.ReadFile(logPath)
	if err != nil {
		return nil, fmt.Errorf("read audit.jsonl: %w", err)
	}
	lines := nonEmptyLines(string(raw))
	entries := make([]AuditEntry, 0, len(lines))
	expectedPrev := "0000000000000000"
	for i, line := range lines {
		var e AuditEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return entries, fmt.Errorf("audit.jsonl line %d invalid JSON: %w", i+1, err)
		}
		if e.Seq != i+1 {
			return entries, fmt.Errorf("audit.jsonl line %d: expected seq %d, got %d", i+1, i+1, e.Seq)
		}
		if e.PrevHash != expectedPrev {
			return entries, fmt.Errorf("audit.jsonl line %d: broken prev_hash chain (got %s, want %s)", i+1, e.PrevHash, expectedPrev)
		}
		wantHash := computeAuditHash(e)
		if e.Hash != wantHash {
			return entries, fmt.Errorf("audit.jsonl line %d: hash mismatch (got %s, want %s)", i+1, e.Hash, wantHash)
		}
		entries = append(entries, e)
		expectedPrev = e.Hash
	}
	return entries, nil
}

func computeAuditHash(e AuditEntry) string {
	material := fmt.Sprintf("%s|%d|%s|%s|%s|%s", e.PrevHash, e.Seq, e.Timestamp, e.Event, e.StageID, e.Detail)
	sum := sha256.Sum256([]byte(material))
	return hex.EncodeToString(sum[:])[:16]
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// FrontierState stores admitted work separately from the historical ticket_states mirror.
type FrontierState struct {
	PendingTicket string                     `json:"pending_ticket,omitempty"`
	Plan          map[string]TicketNode      `json:"plan,omitempty"`
	PlanSHA       string                     `json:"plan_sha256,omitempty"`
	Items         map[string]*TicketProgress `json:"items"`
}

type TicketProgress struct {
	Ticket   TicketNode     `json:"ticket"`
	Attempt  int            `json:"attempt"`
	Step     int            `json:"step"`
	Status   string         `json:"status"`
	Worktree string         `json:"worktree,omitempty"`
	Results  []Artifact     `json:"results,omitempty"`
	Retries  map[string]int `json:"retries,omitempty"`
}

type Artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

func newFrontier() *FrontierState { return &FrontierState{Items: map[string]*TicketProgress{}} }

func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func writeCheckpoint(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".checkpoint-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// ValidateCheckpoint checks the persisted JSON against a supplied phase-state schema.
func ValidateCheckpoint(path string, data []byte) error {
	v, err := schema.LoadFile(path)
	if err != nil {
		return err
	}
	var obj any
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	if issues := v.Validate(obj); len(issues) > 0 {
		return fmt.Errorf("invalid phase state: %v", issues)
	}
	return nil
}

// ReviewState binds a council cycle to its target and accepted file set.
type ReviewState struct {
	Outcome   string            `json:"outcome,omitempty"`
	Confirmed map[string]string `json:"confirmed,omitempty"`
	Cycle     int               `json:"cycle"`
	Target    string            `json:"target"`
	Accepted  string            `json:"accepted,omitempty"`
}

// recordReviewOnce also handles a crash after the audit append and before SaveState.
// The transition detail includes the cycle so a later retry gets its own event.
func recordReviewOnce(repo, run, event, stage, detail string) error {
	entries, err := verifiedAudit(repo, run)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Event == event && entry.StageID == stage && entry.Detail == detail {
			return nil
		}
	}
	_, err = AppendAudit(repo, run, event, stage, detail)
	return err
}

// uniqueJSON rejects conflicting keys before decoding an object into a map.
func uniqueJSON(raw []byte) error {
	if !json.Valid(raw) {
		return fmt.Errorf("invalid JSON")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	var value func() error
	value = func() error {
		token, err := d.Token()
		if err != nil {
			return err
		}
		if token != json.Delim('{') && token != json.Delim('[') {
			return nil
		}
		keys := map[string]bool{}
		for d.More() {
			if token == json.Delim('{') {
				k, err := d.Token()
				if err != nil {
					return err
				}
				key, ok := k.(string)
				if !ok || keys[key] {
					return fmt.Errorf("invalid or repeated field %q", key)
				}
				keys[key] = true
			}
			if err := value(); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	}
	return value()
}
