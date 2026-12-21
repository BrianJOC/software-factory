package main

import (
	"crypto/sha256"
	"fmt"
	"github.com/BrianJOC/software-factory/internal/runner"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func safetyTicket(t *testing.T, root, id, mode, dep string) {
	deps := "[]"
	if dep != "" {
		deps = fmt.Sprintf("[{\"type\":\"waits-for\",\"target_id\":%q}]", dep)
	}
	testFile(t, filepath.Join(root, ".trellis/tickets", id+".json"), fmt.Sprintf("{\"id\":%q,\"execution_mode\":%s,\"dependencies\":%s,\"spec_hash\":\"frozen\",\"parent_handoff_id\":\"h\"}", id, mode, deps))
}
func TestFrontierSafety(t *testing.T) {
	for _, scenario := range []string{"lost", "mirror", "frozen", "postcheck", "mixed", "forged", "malformed", "null", "empty", "plan"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			r := probeRun{t, root}
			steps, mode := probeGate(0, true), "exec"
			m := "\"AFK\""
			invalid := map[string]string{"malformed": "[\"HITL\"]", "null": "null", "empty": "\"\""}
			if raw, ok := invalid[scenario]; ok {
				m = raw
			}
			safetyTicket(t, root, ticketA, m, "")
			if scenario == "mixed" || scenario == "forged" {
				steps = strings.Replace(interactiveSteps(0), "max_concurrency: 1", "max_concurrency: 2", 1)
				safetyTicket(t, root, ticketB, m, ticketA)
				mode = "interactive"
			}
			if scenario == "plan" {
				steps += "  - id: manual\n    kind: human_approval\n  - id: output\n    kind: safe_output\n"
			} else {
				safetyTicket(t, root, ticketC, "\"HITL\"", "")
			}
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+steps)
			opts := runner.RunOptions{RunID: "study", RepoDir: root, RecipePath: "study.yaml", Mode: mode}
			st, err := runner.Start(opts)
			if _, ok := invalid[scenario]; ok {
				if r.marker() != "" || st.Status == "COMPLETED" || err == nil {
					t.Fatal("malformed mode executed")
				}
				if !strings.Contains(err.Error(), "invalid execution mode") {
					t.Fatal("wrong invalid mode rejection", err)
				}
				return
			}
			if err != nil || st.Status != "WAITING_HITL" {
				t.Fatal(err, st.LastMessage)
			}
			f := st.Frontiers["batch"]
			inspect := func(reason string) {
				t.Helper()
				action, e := runner.ComputeNextAction(root, "study")
				if e != nil || action.Action != "inspect" || !strings.Contains(action.Instructions, reason) || action.ResumeCommand != "" || action.ApproveCommand != "" {
					t.Errorf("expected inspection for %q, got %+v, %v", reason, action, e)
				}
			}
			deny := func(stage, reason string) {
				t.Helper()
				if _, e := runner.Approve(root, "study", stage, "fixture", ""); e == nil || !strings.Contains(e.Error(), reason) {
					t.Fatalf("expected rejection for %q, got %v", reason, e)
				}
			}
			switch scenario {
			case "lost", "mirror", "frozen", "postcheck":
				if st.TicketStates[ticketA] != "closed" || r.marker() != "executed\n" || f.PendingTicket != ticketC {
					t.Fatal("control")
				}
				reason := ""
				switch scenario {
				case "lost":
					delete(f.Items, ticketA)
					reason = "missing verified progress for " + ticketA
				case "mirror":
					delete(st.TicketStates, ticketA)
					reason = "invalid closure for " + ticketA
				case "frozen":
					st.FrozenSpecHash = "changed"
					reason = "frozen spec changed"
				case "postcheck":
					st.PostCheck = "slicing"
					reason = "unknown post-check outcome for slicing"
				}
				if err = runner.SaveState(root, st); err != nil {
					t.Fatal(err)
				}
				inspect(reason)
				deny("ticket:"+ticketC, reason)
				st, err = runner.Resume(opts)
				if r.marker() != "executed\n" {
					t.Fatal("closed ticket ran again")
				}
				if scenario == "frozen" {
					reason = "SPEC_HASH_DRIFT"
				}
				if (scenario == "postcheck") != (err == nil) || !strings.Contains(st.LastMessage, reason) {
					t.Fatalf("expected stop for %q, got %v %s", reason, err, st.LastMessage)
				}
			case "mixed":
				if f.PendingTicket != ticketC {
					t.Fatal("missing approval pause")
				}
				sendResult(t, root, st, oneWork(t, root, "study"))
				st, err = runner.Resume(opts)
				if err != nil || st.Frontiers["batch"].Items[ticketB] != nil || st.TicketStates[ticketA] != "closed" {
					t.Fatal("B admitted or A interrupted", err)
				}
				if _, err = runner.Approve(root, "study", "ticket:"+ticketC, "fixture", ""); err != nil {
					t.Fatal(err)
				}
				st, err = runner.Resume(opts)
				if err != nil || st.Frontiers["batch"].Items[ticketB] == nil {
					t.Fatal("B did not resume", err)
				}
			case "forged":
				f.PendingTicket = ticketB
				if err = runner.SaveState(root, st); err != nil {
					t.Fatal(err)
				}
				if _, err = runner.Approve(root, "study", "ticket:"+ticketB, "fixture", ""); err == nil {
					t.Fatal("approved blocked AFK ticket")
				}
				if !strings.Contains(err.Error(), "no pending human approval") {
					t.Fatalf("wrong approval rejection: %v", err)
				}
				inspect("invalid pending approval for " + ticketB)
				st, err = runner.Resume(opts)
				if err == nil || !strings.Contains(err.Error(), "invalid pending approval for "+ticketB) || r.marker() != "" || st.Frontiers["batch"].Items[ticketB] != nil {
					t.Fatal("forged pause admitted a ticket", err, st.LastMessage)
				}
			case "plan":
				safetyTicket(t, root, ticketB, m, "")
				inspect("ticket plan changed during batch")
				deny("manual", "ticket plan changed during batch")
				st, err = runner.Resume(opts)
				if err != nil || !strings.Contains(st.LastMessage, "ticket plan changed during batch") || st.Status == "COMPLETED" || st.CurrentStageID == "output" {
					t.Fatal("modified plan reached output")
				}
			}
		})
	}
}

type interruptedPostCheck struct {
	mockExecutor
	root   string
	calls  int
	change bool
}

func (m *interruptedPostCheck) RunGate(root, command string) (int, string, error) {
	m.calls++
	if m.calls == 1 {
		if !m.change {
			panic("power loss")
		}
		for _, file := range []string{".trellis/handoffs/handoff.yaml", ".trellis/tickets/" + ticketA + ".json"} {
			path := filepath.Join(m.root, file)
			b, e := os.ReadFile(path)
			if e != nil {
				return 2, "", e
			}
			if e = os.WriteFile(path, []byte(strings.ReplaceAll(string(b), "frozen", "tampered")), 0644); e != nil {
				return 2, "", e
			}
		}
	}
	return 0, "", nil
}
func TestFrontierSafetyPostCheck(t *testing.T) {
	for _, change := range []bool{false, true} {
		root := t.TempDir()
		safetyTicket(t, root, ticketA, "\"AFK\"", "")
		testFile(t, filepath.Join(root, ".trellis/handoffs/handoff.yaml"), "handoff_id: h\nspecification:\n  spec_hash: frozen\n")
		stages := "  - id: approve\n    kind: human_approval\n  - id: slicing\n    kind: agent_skill\n    skill: slice-tickets\n    role: intake_architect\n    post_check: check\n"
		testFile(t, filepath.Join(root, "study.yaml"), probeHeader+stages+probeGate(0, true))
		m := &interruptedPostCheck{root: root, change: change}
		opts := runner.RunOptions{RunID: "study", RepoDir: root, RecipePath: "study.yaml", Mode: "exec", Executor: m}
		if _, err := runner.Start(opts); err != nil {
			t.Fatal(err)
		}
		if st, err := runner.Approve(root, "study", "approve", "fixture", ""); err != nil || st.FrozenSpecHash != "frozen" {
			t.Fatal("freeze", err, st.LastMessage)
		}
		if !change {
			func() {
				defer func() {
					if recover() != "power loss" {
						t.Fatal("missing simulated interruption")
					}
				}()
				_, _ = runner.Resume(opts)
			}()
		}
		st, err := runner.Resume(opts)
		want := "unknown post-check outcome"
		if change {
			want = "frozen spec changed before plan capture"
		}
		if !strings.Contains(st.LastMessage, want) {
			t.Fatalf("wrong post-check stop: %v %s", err, st.LastMessage)
		}
		if m.calls != 1 || st.Status == "COMPLETED" {
			t.Errorf("change=%t calls=%d status=%s", change, m.calls, st.Status)
		}
	}
}

type privateDiagnostic struct {
	mockExecutor
	code int
}

func (m *privateDiagnostic) RunGate(repo, cmd string) (int, string, error) {
	m.gateCalls++
	if m.code == 0 {
		return 0, "", fmt.Errorf("private-backend-error")
	}
	return m.code, "private-gate-output", nil
}

func TestFrontierSafetyFailedCheck(t *testing.T) {
	for _, stage := range []string{"postcheck", "gate"} {
		for _, code := range []int{0, 1, 2} {
			t.Run(fmt.Sprintf("%s-%d", stage, code), func(t *testing.T) {
				root := t.TempDir()
				check := probeGate(0, false)
				if stage == "postcheck" {
					check = "  - id: slicing\n    kind: agent_skill\n    skill: slice-tickets\n    role: intake_architect\n    post_check: check\n"
				}
				testFile(t, filepath.Join(root, "study.yaml"), probeHeader+check+probeGate(0, true))
				m := &privateDiagnostic{code: code}
				st, err := runner.Start(runner.RunOptions{RunID: "study", RepoDir: root, RecipePath: "study.yaml", Mode: "exec", Executor: m})
				want := "WAITING_HITL"
				if code == 1 {
					want = "FAILED"
				}
				if st.Status != want || m.gateCalls != 1 || st.Frontiers["batch"] != nil {
					t.Fatalf("failed check advanced or reran: %s %v %s", st.Status, err, st.LastMessage)
				}
				sensitive := "private-gate-output"
				if code == 0 {
					sensitive = "private-backend-error"
				}
				hash := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(sensitive)))
				raw, e := os.ReadFile(filepath.Join(runner.RunDir(root, "study"), "audit.jsonl"))
				if e != nil || strings.Contains(st.LastMessage+string(raw)+fmt.Sprint(err), sensitive) || !strings.Contains(st.LastMessage, hash) {
					t.Fatal("unexpected disclosure or missing diagnostic digest", e)
				}
			})
		}
	}
}
