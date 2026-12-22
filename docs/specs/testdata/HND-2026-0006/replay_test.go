// Regression proposal for HND-2026-0006. Run through overlay.json from the repository root.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/runner"
)

const replayHeader = `schema_version: "1.0.0"
recipe_id: "study"
tier: 2
door_type: "reversible"
stop_before_implementation: false
description: "Local replay"
sandbox:
  provider: "local"
  network_egress: "deny"
  secrets_mounted: false
  git_worktree: false
stages:
`

const replayReview = `  - id: "review"
    kind: "parallel_review"
    context_isolation: "fresh"
    strip_builder_reasoning: true
    output_schema: "schemas/verdict.schema.json"
    goal_gate: true
    tasks:
      - skill: "review-skeptic"
        role: "adversarial_reviewer"
`

func replayGate(rc int, nested bool) string {
	gate := fmt.Sprintf(`  - id: "probe"
    kind: "deterministic_gate"
    command: "echo executed >> marker && exit %d"
    goal_gate: true
`, rc)
	if !nested {
		return gate
	}
	return `  - id: "batch"
    kind: "parallel_ready_frontier"
    max_concurrency: 1
    respect_execution_mode: true
    per_slice_pipeline:
` + "    " + strings.ReplaceAll(strings.TrimSuffix(gate, "\n"), "\n", "\n    ") + "\n"
}

type replayRun struct {
	t    *testing.T
	root string
}

func startReplay(t *testing.T, mode, stages string, tickets map[string][]string) (replayRun, int) {
	t.Helper()
	r := replayRun{t, t.TempDir()}
	for _, v := range os.Environ() {
		k, _, _ := strings.Cut(v, "=")
		if strings.HasPrefix(k, "GIT_") {
			t.Setenv(k, "")
			if err := os.Unsetenv(k); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	if out, err := exec.Command("git", "init", "-q", r.root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	put := func(path string, data []byte) {
		dst := filepath.Join(r.root, path)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	put("study.yaml", []byte(replayHeader+stages))
	for _, schema := range []string{"ticket", "verdict"} {
		p := "schemas/" + schema + ".schema.json"
		b, err := os.ReadFile(filepath.Join("../..", p))
		if err != nil {
			t.Fatal(err)
		}
		put(p, b)
	}
	for id, parents := range tickets {
		deps := []map[string]string{}
		for _, p := range parents {
			deps = append(deps, map[string]string{"target_id": p, "type": "waits-for"})
		}
		b, err := json.Marshal(map[string]any{
			"schema_version": "1.0.0", "id": id, "parent_handoff_id": "HND-STUDY", "spec_hash": "sha256:" + strings.Repeat("a", 64),
			"title": id, "issue_type": "slice", "execution_mode": "AFK", "priority": 1, "status": "open", "decision_ids": []string{"DEC-001"},
			"dependencies": deps, "scope": map[string]any{"write_allowlist": []string{id + ".go"}},
			"acceptance_criteria": []string{"The probe runs"}, "verification_commands": []string{"true"}, "external_refs": map[string]string{},
		})
		if err != nil {
			t.Fatal(err)
		}
		put(".trellis/tickets/"+id+".json", b)
	}
	return r, run([]string{"start", "--repo", r.root, "--run-id", "study", "--mode", mode, "--recipe", "study.yaml"})
}
func (r replayRun) cli(verb string, args ...string) int {
	return run(append([]string{verb, "--repo", r.root, "--run", "study"}, args...))
}
func (r replayRun) state() runner.PhaseState {
	r.t.Helper()
	st, err := runner.LoadState(r.root, "study")
	if err != nil {
		r.t.Fatal(err)
	}
	if count, err := runner.VerifyAuditChain(r.root, "study"); err != nil || count == 0 {
		r.t.Fatalf("audit entries=%d err=%v", count, err)
	}
	return st
}
func (r replayRun) marker() string {
	b, err := os.ReadFile(filepath.Join(r.root, "marker"))
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
	return string(b)
}
func (r replayRun) noPass() {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(runner.RunDir(r.root, "study"), "audit.jsonl"))
	if err != nil {
		r.t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e runner.AuditEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			r.t.Fatal(err)
		}
		switch e.Event {
		case "REVIEW_COUNCIL_PASSED", "RUN_COMPLETED", "SAFE_OUTPUT_COMPLETED":
			r.t.Errorf("unexpected %s", e.Event)
		}
	}
}

const ra = "tkt-0001"
const rb = "tkt-0002"
const rc = "tkt-0003"

func TestReplayGate(t *testing.T) {
	for _, tc := range []struct {
		name              string
		nested            bool
		gateExit, cliExit int
		status            string
	}{
		{"Control", false, 1, 1, "FAILED"},
		{"Inconclusive", false, 2, 0, "WAITING_HITL"},
		{"NestedFailure", true, 1, 1, "FAILED"},
		{"NestedInconclusive", true, 2, 0, "WAITING_HITL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, code := startReplay(t, "exec", replayGate(tc.gateExit, tc.nested), map[string][]string{ra: nil})
			st := r.state()
			if m := r.marker(); m != "executed\n" || code != tc.cliExit || st.Status != tc.status || st.TicketStates[ra] == "closed" {
				t.Errorf("marker=%q exit=%d state=%s tickets=%v, want one invocation, exit %d, %s and no closure", m, code, st.Status, st.TicketStates, tc.cliExit, tc.status)
			}
			r.noPass()
		})
	}
}

func TestReplayDependencyWaves(t *testing.T) {
	steps := strings.Replace(replayGate(0, true), "echo executed", "basename ${slice.path}", 1)
	r, code := startReplay(t, "exec", steps, map[string][]string{ra: nil, rb: nil, rc: {ra, rb}})
	st := r.state()
	if code != 0 || st.Status != "COMPLETED" || st.TicketStates[ra] != "closed" || st.TicketStates[rb] != "closed" || st.TicketStates[rc] != "closed" {
		t.Errorf("all three tickets must close before completion, got exit=%d status=%s tickets=%v", code, st.Status, st.TicketStates)
	}
	m := r.marker()
	if m != "tkt-0001.json\ntkt-0002.json\ntkt-0003.json\n" && m != "tkt-0002.json\ntkt-0001.json\ntkt-0003.json\n" {
		t.Errorf("expected both parents once then C, got %q", m)
	}
}

func TestReplayMissingDependency(t *testing.T) {
	r, code := startReplay(t, "exec", replayGate(0, true), map[string][]string{rc: {ra}})
	st := r.state()
	if code != 1 || st.Status != "FAILED" || !strings.Contains(st.LastMessage, ra) || st.TicketStates[rc] == "closed" || r.marker() != "" {
		t.Errorf("expected rejection naming %s before dispatch, got exit=%d state=%s message=%q", ra, code, st.Status, st.LastMessage)
	}
	r.noPass()
}

func rejectEmptyReport(t *testing.T, stages, stage string, tickets map[string][]string) {
	t.Helper()
	r, code := startReplay(t, "interactive", stages, tickets)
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
	if after.Status != "WAITING_HITL" || after.CurrentStageID != stage || after.StageCompletions[stage] != "" || after.TicketStates[ra] == "closed" {
		t.Errorf("empty report advanced %s: %+v", stage, after)
	}
	r.noPass()
}
func TestReplayUnprovenBatch(t *testing.T) {
	rejectEmptyReport(t, replayGate(1, true)+replayReview, "batch", map[string][]string{ra: nil, rb: nil, rc: {ra, rb}})
}
func TestReplayMissingVerdict(t *testing.T) {
	rejectEmptyReport(t, replayReview, "review", nil)
}
func TestReplayHumanStop(t *testing.T) {
	rejectEmptyReport(t, "  - id: signoff\n    kind: human_approval\n", "signoff", nil)
}
