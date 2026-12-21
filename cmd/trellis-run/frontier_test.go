package main

import (
	"fmt"
	"github.com/BrianJOC/software-factory/internal/runner"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunnerDependencyWaves(t *testing.T) {
	steps := strings.Replace(probeGate(0, true), "echo executed", "basename ${slice.path}", 1)
	r, code := startProbe(t, "exec", steps, map[string][]string{ticketA: nil, ticketB: nil, ticketC: {ticketA, ticketB}})
	st := r.state()
	if code != 0 || st.Status != "COMPLETED" || st.TicketStates[ticketA] != "closed" || st.TicketStates[ticketB] != "closed" || st.TicketStates[ticketC] != "closed" {
		t.Errorf("all three tickets must close before completion, got exit=%d status=%s tickets=%v", code, st.Status, st.TicketStates)
	}
	m := r.marker()
	if m != "tkt-0001.json\ntkt-0002.json\ntkt-0003.json\n" && m != "tkt-0002.json\ntkt-0001.json\ntkt-0003.json\n" {
		t.Errorf("expected both parents once then C, got %q", m)
	}
}

func TestRunnerMissingDependency(t *testing.T) {
	r, code := startProbe(t, "exec", probeGate(0, true), map[string][]string{ticketC: {ticketA}})
	st := r.state()
	if code != 1 || st.Status != "FAILED" || !strings.Contains(st.LastMessage, ticketA) || st.TicketStates[ticketC] == "closed" || r.marker() != "" {
		t.Errorf("expected rejection naming %s before dispatch, got exit=%d state=%s message=%q", ticketA, code, st.Status, st.LastMessage)
	}
	r.noPass()
}

func TestFrontierRestarts(t *testing.T) {
	r, _ := startProbe(t, "interactive", interactiveSteps(0), map[string][]string{ticketA: nil, ticketB: nil, ticketC: {ticketA, ticketB}})
	for _, id := range []string{ticketA, ticketB, ticketC} {
		st := r.state()
		w := oneWork(t, r.root, st.RunID)
		if w.TicketID != id || st.CurrentStageID != "batch" {
			t.Fatalf("expected %s in batch, got %+v", id, w)
		}
		r.noPass()
		sendResult(t, r.root, st, w)
		if r.cli("resume") != 0 || r.state().TicketStates[id] != "closed" {
			t.Fatalf("failed to finish %s", id)
		}
	}
	before, _ := runner.VerifyAuditChain(r.root, "study")
	if r.state().Status != "COMPLETED" || r.cli("resume") != 0 || r.marker() != strings.Repeat("executed\n", 3) {
		t.Fatal("incomplete or repeated ticket")
	}
	after, err := runner.VerifyAuditChain(r.root, "study")
	if err != nil || after != before {
		t.Fatal("completed resume changed the audit log")
	}
}

func TestFrontierRejectsDrift(t *testing.T) {
	for _, change := range []string{"remove", "add", "edit", "duplicate", "close"} {
		t.Run(change, func(t *testing.T) {
			r, _ := startProbe(t, "interactive", interactiveSteps(0), map[string][]string{ticketA: nil, ticketB: nil})
			path := filepath.Join(r.root, ".trellis/tickets", ticketB+".json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "remove":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "edit":
				testFile(t, path, string(raw)+"\n")
			case "add":
				testFile(t, path+".json", strings.ReplaceAll(string(raw), ticketB, ticketC))
			case "duplicate":
				testFile(t, path+".json", string(raw))
			case "close":
				testFile(t, path, strings.ReplaceAll(string(raw), "open", "closed"))
			}
			if r.cli("resume") != 1 || len(r.state().TicketStates) != 0 || r.marker() != "" {
				t.Fatal("accepted plan drift")
			}
			r.noPass()
		})
	}
}

func TestPlanValidation(t *testing.T) {
	for _, tc := range []struct {
		name, tickets string
		ok            bool
	}{
		{"cycle", `[{"target_id":"tr-seed","type":"waits-for"}]`, false},
		{"soft", `[{"target_id":"tr-none","type":"related"}]`, true},
		{"foreign", `[]`, false}, {"spec", `[]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+probeGate(0, true))
			parent, hash := "example", "expected"
			if tc.name == "foreign" {
				parent = "foreign"
			}
			if tc.name == "spec" {
				hash = "stale"
			}
			testFile(t, filepath.Join(root, ".trellis/handoffs/handoff.yaml"), "handoff_id: example\nspecification:\n  spec_hash: expected\n")
			testFile(t, filepath.Join(root, ".trellis/tickets/tr-seed.json"), fmt.Sprintf(`{"id":"tr-seed","parent_handoff_id":%q,"spec_hash":%q,"status":"closed","dependencies":%s}`, parent, hash, tc.tickets))
			st, err := runner.Start(runner.RunOptions{RepoDir: root, RecipePath: "study.yaml", RunID: "study", Mode: "exec"})
			m := probeRun{t, root}.marker()
			if tc.ok && (err != nil || m != "executed\n" || st.Status != "COMPLETED") || !tc.ok && (err == nil || m != "" || st.Status != "FAILED") {
				t.Fatalf("status=%s err=%v marker=%q", st.Status, err, m)
			}
		})
	}
}

func TestSlicingPostCheck(t *testing.T) {
	for code, want := range []string{"COMPLETED", "FAILED", "WAITING_HITL"} {
		steps := fmt.Sprintf(`  - id: slice
    kind: agent_skill
    skill: slice-tickets
    role: intake_architect
    post_check: "echo slice >> marker && exit %d"
`, code) + probeGate(0, true)
		r, _ := startProbe(t, "interactive", steps, map[string][]string{ticketA: nil})
		if r.cli("complete-stage", "--stage", "slice") != 0 {
			t.Fatal("slice not accepted")
		}
		r.cli("resume", "--execute-gates")
		marker := "slice\n"
		if code == 0 {
			marker += "executed\n"
		}
		if r.state().Status != want || r.marker() != marker {
			t.Fatalf("code %d status=%s marker=%q", code, r.state().Status, r.marker())
		}
	}
}
