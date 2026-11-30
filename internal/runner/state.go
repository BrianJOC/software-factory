package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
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
	StageID    string `json:"stage_id"`
	Approver   string `json:"approver"`
	ApprovedAt string `json:"approved_at"`
	CommitSHA  string `json:"commit_sha,omitempty"`
	Note       string `json:"note,omitempty"`
}

// PhaseState persists durable state-machine checkpoints in .trellis/runs/<run_id>/phase-state.json.
type PhaseState struct {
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
	return os.WriteFile(filepath.Join(dir, "phase-state.json"), append(data, '\n'), 0o644)
}

// LoadState reads phase-state.json for runID.
func LoadState(repoDir, runID string) (PhaseState, error) {
	path := filepath.Join(RunDir(repoDir, runID), "phase-state.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return PhaseState{}, fmt.Errorf("load phase-state %s: %w", path, err)
	}
	var st PhaseState
	if err := json.Unmarshal(raw, &st); err != nil {
		return PhaseState{}, fmt.Errorf("parse phase-state %s: %w", path, err)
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
	logPath := filepath.Join(RunDir(repoDir, runID), "audit.jsonl")
	raw, err := os.ReadFile(logPath)
	if err != nil {
		return 0, fmt.Errorf("read audit.jsonl: %w", err)
	}
	lines := nonEmptyLines(string(raw))
	expectedPrev := "0000000000000000"
	for i, line := range lines {
		var e AuditEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return i, fmt.Errorf("audit.jsonl line %d invalid JSON: %w", i+1, err)
		}
		if e.Seq != i+1 {
			return i, fmt.Errorf("audit.jsonl line %d: expected seq %d, got %d", i+1, i+1, e.Seq)
		}
		if e.PrevHash != expectedPrev {
			return i, fmt.Errorf("audit.jsonl line %d: broken prev_hash chain (got %s, want %s)", i+1, e.PrevHash, expectedPrev)
		}
		wantHash := computeAuditHash(e)
		if e.Hash != wantHash {
			return i, fmt.Errorf("audit.jsonl line %d: hash mismatch (got %s, want %s)", i+1, e.Hash, wantHash)
		}
		expectedPrev = e.Hash
	}
	return len(lines), nil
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
