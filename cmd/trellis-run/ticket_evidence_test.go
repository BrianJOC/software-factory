package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/BrianJOC/software-factory/internal/runner"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func rejectNote(t *testing.T, stages, stage string, tickets map[string][]string) {
	t.Helper()
	r, code := startProbe(t, "interactive", stages, tickets)
	before := r.state()
	if code != 0 || before.Status != "WAITING_HITL" || before.CurrentStageID != stage {
		t.Fatalf("expected a live %s prompt, got %+v", stage, before)
	}
	if got := r.cli("complete-stage", "--stage", stage, "--note", "done"); got != 1 {
		t.Errorf("empty %s report returned %d, want rejection (1)", stage, got)
	}
	if got := r.cli("resume"); got != 0 {
		t.Errorf("resume must return to the waiting stage, got %d", got)
	}
	after := r.state()
	if after.Status != "WAITING_HITL" || after.CurrentStageID != stage || after.StageCompletions[stage] != "" || after.TicketStates[ticketA] == "closed" {
		t.Errorf("empty report advanced %s: %+v", stage, after)
	}
	r.noPass()
}
func TestRunnerUnprovenBatch(t *testing.T) {
	rejectNote(t, probeGate(1, true)+probeReview, "batch", map[string][]string{ticketA: nil, ticketB: nil, ticketC: {ticketA, ticketB}})
}
func TestRunnerHumanStop(t *testing.T) {
	rejectNote(t, "  - id: signoff\n    kind: human_approval\n", "signoff", nil)
}

func oneWork(t *testing.T, root, run string) runner.WorkItem {
	t.Helper()
	n, err := runner.ComputeNextAction(root, run)
	if err != nil || len(n.WorkItems) != 1 || n.CompleteCommand != "" {
		t.Fatalf("expected one work item: %+v %v", n, err)
	}
	return n.WorkItems[0]
}

func writeResult(t *testing.T, root string, st runner.PhaseState, w runner.WorkItem, worktree string) runner.StepReport {
	t.Helper()
	r := runner.StepResult{RunID: st.RunID, StageID: st.CurrentStageID, TicketID: w.TicketID, StepID: w.StepID, Attempt: w.Attempt, SpecHash: w.SpecHash, Status: "VERIFIED", Artifacts: []runner.Artifact{}, Worktree: worktree}
	for _, id := range w.RequiredGates {
		path := w.EvidencePath + "." + id
		body, err := json.Marshal(map[string]any{"gate_id": id, "status": "VERIFIED", "ticket_id": r.TicketID, "attempt": r.Attempt, "stage_id": r.StageID, "step_id": r.StepID, "run_id": r.RunID, "spec_hash": r.SpecHash})
		if err != nil {
			t.Fatal(err)
		}
		data := string(body)
		testFile(t, filepath.Join(root, path), data)
		r.Artifacts = append(r.Artifacts, runner.Artifact{Path: path, SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(data)))})
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	testFile(t, filepath.Join(root, w.EvidencePath), string(b))
	return runner.StepReport{TicketID: w.TicketID, StepID: w.StepID, Attempt: w.Attempt}
}
func sendResult(t *testing.T, root string, st runner.PhaseState, w runner.WorkItem) {
	t.Helper()
	report := writeResult(t, root, st, w, "")
	if _, err := runner.ReportStage(root, st.RunID, st.CurrentStageID, "", report); err != nil {
		t.Fatal(err)
	}
}
func interactiveSteps(exit int) string {
	return strings.Replace(probeGate(exit, true), "      - id: \"probe\"", `      - id: build
        kind: agent_skill
        skill: implement-slice
        role: slice_implementer_fast
      - id: "probe"`, 1)
}
func TestInteractiveEvidence(t *testing.T) {
	r, _ := startProbe(t, "interactive", interactiveSteps(1), map[string][]string{ticketA: nil})
	st := r.state()
	w := oneWork(t, r.root, "study")
	if w.Attempt != 1 || w.StepID != "build" || w.TicketID != ticketA || !strings.Contains(w.CompleteCommand, "--attempt 1") {
		t.Fatalf("unexpected work %+v", w)
	}
	for _, id := range []string{"batch", "ticket:" + ticketA, "ticket:" + ticketB} {
		if _, err := runner.Approve(r.root, "study", id, "test", ""); err == nil {
			t.Fatalf("accepted approval %s", id)
		}
	}
	call := func() int { return r.cli("complete-stage", "--ticket", ticketA, "--step", "build", "--attempt", "1") }
	if call() != 1 {
		t.Fatal("missing evidence accepted")
	}
	for _, dir := range []string{filepath.Join(r.root, "absent"), t.TempDir()} {
		if !strings.HasSuffix(dir, "absent") {
			if err := exec.Command("git", "init", "-q", dir).Run(); err != nil {
				t.Fatal(err)
			}
		}
		writeResult(t, r.root, st, w, dir)
		if call() != 1 || r.marker() != "" {
			t.Fatalf("accepted invalid checkout %s", dir)
		}
	}
	stale := w
	stale.Attempt = 2
	writeResult(t, r.root, st, stale, "")
	if call() != 1 {
		t.Fatal("accepted stale evidence")
	}
	writeResult(t, r.root, st, w, "")
	if call() != 0 || call() != 1 || r.cli("resume") != 1 || r.marker() != "executed\n" || r.state().TicketStates[ticketA] == "closed" {
		t.Fatal("expected exactly one failing gate after the accepted report")
	}
}

func TestLegacyCheckpoint(t *testing.T) {
	r, _ := startProbe(t, "interactive", interactiveSteps(0), map[string][]string{ticketA: nil})
	st := r.state()
	st.RecipeSHA = ""
	st.Frontiers = nil
	st.StageCompletions["batch"] = "legacy"
	if err := runner.SaveState(r.root, st); err != nil {
		t.Fatal(err)
	}
	if r.cli("resume") != 0 || r.state().Status != "WAITING_HITL" || r.marker() != "" || !strings.Contains(r.state().LastMessage, "fresh run") {
		t.Fatal("legacy state was trusted")
	}
}

func gitTest(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Fixture", "-c", "user.email=fixture@localhost", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestLinkedWorktreeExecution(t *testing.T) {
	r, _ := startProbe(t, "interactive", interactiveSteps(0), map[string][]string{ticketA: nil})
	gitTest(t, r.root, "commit", "--allow-empty", "-qm", "base")
	dir := filepath.Join(t.TempDir(), "assigned")
	gitTest(t, r.root, "worktree", "add", "-q", "--detach", dir)
	st := r.state()
	w := oneWork(t, r.root, "study")
	report := writeResult(t, r.root, st, w, dir)
	if _, err := runner.ReportStage(r.root, "study", "batch", "", report); err != nil {
		t.Fatal(err)
	}
	if r.cli("resume") != 0 || r.state().TicketStates[ticketA] != "closed" || r.marker() != "" || (probeRun{t, dir}).marker() != "executed\n" {
		t.Fatal("check did not run in assigned checkout")
	}
}
