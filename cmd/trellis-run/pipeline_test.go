package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/runner"
)

func testFile(t *testing.T, path string, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestOrderedPipeline(t *testing.T) {
	for _, tc := range []struct{ name, second, status, marker string }{
		{"pass", "echo check >> marker", "COMPLETED", "build\ncheck\n"},
		{"retry", "echo check >> marker && exit 1", "FAILED", "build\ncheck\nbuild\ncheck\n"},
		{"inconclusive", "exit 2", "WAITING_HITL", "build\n"},
		{"unresolved", "echo ${missing}", "WAITING_HITL", "build\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := strings.Replace(probeGate(0, true), "echo executed >> marker && exit 0", "echo build >> marker", 1) + `      - id: "check"
        kind: "deterministic_gate"
        command: "` + tc.second + `"
        on_fail:
          retry_target: "probe"
          max_retries: 1
`
			r, _ := startProbe(t, "exec", steps, map[string][]string{ticketA: nil})
			st := r.state()
			if st.Status != tc.status || r.marker() != tc.marker {
				t.Fatalf("status=%s marker=%q", st.Status, r.marker())
			}
			b, err := os.ReadFile(filepath.Join(runner.RunDir(r.root, "study"), "phase-state.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := runner.ValidateCheckpoint("../../schemas/phase-state.schema.json", b); err != nil {
				t.Fatal(err)
			}
			if tc.name == "retry" && st.Frontiers["batch"].Items[ticketA].Attempt != 2 {
				t.Fatal("wrong retry count")
			}
		})
	}
}

func TestTicketPathAndDryRun(t *testing.T) {
	root := t.TempDir()
	name := "ticket 'with spaces' $(echo nope).md"
	testFile(t, filepath.Join(root, ".trellis/tickets", name), "---\nid: tr-path\n---\n")
	testFile(t, filepath.Join(root, "study.yaml"), probeHeader+strings.Replace(probeGate(0, true), "echo executed", "basename ${slice.path}", 1))
	for _, mode := range []string{"dry-run", "exec"} {
		st, err := runner.Start(runner.RunOptions{RunID: mode, RepoDir: root, RecipePath: "study.yaml", Mode: mode})
		if err != nil || st.Status != "COMPLETED" {
			t.Fatalf("run: %+v %v", st, err)
		}
		m := probeRun{t, root}.marker()
		if mode == "dry-run" && (m != "" || len(st.TicketStates) > 0 || len(st.Frontiers) > 0) {
			t.Fatal("dry run executed work")
		}
		if mode == "exec" && m != name+"\n" {
			t.Fatalf("bad argument %q", m)
		}
	}
}

func TestTier3PartialReceipts(t *testing.T) {
	tmp := seedRunnerWorkspace(t)
	opts := runner.RunOptions{RepoDir: tmp, RunID: "partial", RecipePath: "tier-3-heavy", Mode: "exec", Executor: &mockExecutor{partial: true}}
	st, err := runner.Start(opts)
	for _, stage := range []string{"handoff_approval", "architecture_approval"} {
		if err != nil || st.CurrentStageID != stage {
			t.Fatalf("%+v %v", st, err)
		}
		if _, err := runner.Approve(tmp, st.RunID, stage, "test", "fixture"); err != nil {
			t.Fatal(err)
		}
		st, err = runner.Resume(opts)
	}
	if err != nil || st.Status != "WAITING_HITL" || !strings.Contains(st.LastMessage, "G1_provenance G4_contract_check") || len(st.TicketStates) != 0 {
		t.Fatalf("%+v %v", st, err)
	}
}
