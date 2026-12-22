package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/BrianJOC/software-factory/internal/runner"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArgumentBoundary(t *testing.T) {
	const token = "$" + "{slice.path}"
	for name, arg := range map[string]string{"plain": token, "single": "'before " + token + " after'", "double": "\"before " + token + " after\"", "joined": "--path=" + token, "escaped": "a\\ " + token, "heredoc": "<<EOF " + token, "comment": "# " + token, "substitution": "$(echo " + token + " )"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, ".trellis/tickets", "ticket 'with spaces'.json")
			testFile(t, path, "{\"id\":\"tr-demo\"}")
			cmd := "printf '%s\\n' " + arg + " > marker"
			steps := strings.Replace(probeGate(0, true), "\"echo executed >> marker && exit 0\"", fmt.Sprintf("%q", cmd), 1)
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+steps)
			st, err := runner.Start(runner.RunOptions{RepoDir: root, RunID: "study", Mode: "exec", RecipePath: "study.yaml"})
			marker := probeRun{t, root}.marker()
			if name == "plain" {
				if err != nil || st.Status != "COMPLETED" || marker != path+"\n" {
					t.Fatal(marker, err, st.LastMessage)
				}
			} else if st.Status != "WAITING_HITL" || marker != "" || st.TicketStates["tr-demo"] == "closed" {
				t.Fatalf("ambiguous argument ran: %s %q", st.Status, marker)
			} else if !strings.Contains(st.LastMessage, "path") {
				t.Fatal("unexpected stop", st.LastMessage)
			}
		})
	}
}
func TestArgumentBoundaryDiagnostic(t *testing.T) {
	for _, kind := range []string{"unknown", "role", "exit"} {
		steps := probeGate(1, true)
		want := "unsupported pipeline step"
		switch kind {
		case "unknown":
			steps = strings.Replace(steps, "deterministic_gate", "unknown", 1)
		case "role":
			steps = strings.Replace(interactiveSteps(0), "slice_implementer_fast", "does_not_exist", 1)
			want = "unsupported skill"
		case "exit":
			steps = strings.Replace(steps, "echo executed >> marker", "echo sensitive-example", 1)
		}
		r, _ := startProbe(t, "exec", steps, map[string][]string{ticketA: nil})
		st := r.state()
		if kind != "exit" {
			if st.Status != "WAITING_HITL" || !strings.Contains(st.LastMessage, want) || r.marker() != "" {
				t.Fatal(st.LastMessage)
			}
		} else {
			b, err := os.ReadFile(filepath.Join(runner.RunDir(r.root, "study"), "evidence", "batch", ticketA, "1", "probe.json"))
			if err != nil || !strings.Contains(string(b), "output_sha256") || strings.Contains(string(b), "sensitive-example") {
				t.Fatal("missing safe diagnostic", err)
			}
		}
	}
}

type argumentExecutor struct {
	mockExecutor
	calls int
}

func (m *argumentExecutor) RunGate(root, command string) (int, string, error) {
	m.calls++
	return 2, "private-output", fmt.Errorf("backend said private-output")
}

func TestArgumentBoundaryContexts(t *testing.T) {
	const handoff = ".trellis/handoffs/handoff.yaml"
	const ticket = "$" + "{slice.path}"
	for name, cmd := range map[string]string{
		"handoff":    "printf \"%s\\n\" " + handoff + " > marker",
		"joined":     "echo --handoff=" + handoff,
		"quoted":     "echo 'before " + handoff + " after'",
		"read":       "cat < " + ticket,
		"write":      "echo x > " + handoff,
		"shell":      "/bin/sh " + ticket,
		"compound":   "true && bash -e " + handoff,
		"executable": "true && " + ticket,
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "with spaces and 'quotes'")
			safetyTicket(t, root, ticketA, "\"AFK\"", "")
			testFile(t, filepath.Join(root, handoff), "handoff_id: h\nspecification:\n  spec_hash: frozen\n")
			steps := strings.Replace(probeGate(0, true), "\"echo executed >> marker && exit 0\"", fmt.Sprintf("%q", cmd), 1)
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+steps)
			opts := runner.RunOptions{RepoDir: root, RunID: "study", Mode: "exec", RecipePath: "study.yaml"}
			recorder := &argumentExecutor{}
			if name != "handoff" {
				opts.Executor = recorder
			}
			st, err := runner.Start(opts)
			if name == "handoff" {
				if err != nil || st.Status != "COMPLETED" || (probeRun{t, root}).marker() != filepath.Join(root, handoff)+"\n" {
					t.Fatalf("handoff was not one argument: %v %s", err, st.LastMessage)
				}
			} else if err != nil || st.Status != "WAITING_HITL" || recorder.calls != 0 || !strings.Contains(st.LastMessage, "separate unquoted argument") {
				t.Fatalf("rejection: calls=%d err=%v %s", recorder.calls, err, st.LastMessage)
			}
		})
	}
}

func TestArgumentBoundaryOutput(t *testing.T) {
	for _, name := range []string{"failure", "inconclusive", "executor"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			testFile(t, filepath.Join(root, ".trellis/tickets", ticketA+".json"), fmt.Sprintf("{\"id\":%q}", ticketA))
			code, status := 2, "WAITING_HITL"
			if name == "failure" {
				code, status = 1, "FAILED"
			}
			steps := strings.Replace(probeGate(code, true), "echo executed >> marker", "echo private-output", 1)
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+steps)
			opts := runner.RunOptions{RepoDir: root, RunID: "study", Mode: "exec", RecipePath: "study.yaml"}
			if name == "executor" {
				opts.Executor = &argumentExecutor{}
			}
			st, err := runner.Start(opts)
			dir := runner.RunDir(root, "study")
			var report runner.StepResult
			b, readErr := os.ReadFile(filepath.Join(dir, "evidence", "batch", ticketA, "1", "probe.json"))
			if st.Status != status || readErr != nil || json.Unmarshal(b, &report) != nil || report.Exit == nil || *report.Exit != code || report.OutputSHA != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("private-output"))) {
				t.Fatalf("missing output digest for %s: %v %v %s", name, err, readErr, st.LastMessage)
			}
			audit, e := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
			if e != nil || strings.Contains(st.LastMessage+string(b)+string(audit), "private-output") {
				t.Fatal("unsafe diagnostic", e)
			}
		})
	}
}

// Record dispatch without evaluating any command, even on an unpatched runner.
type pathRecorder struct {
	mockExecutor
	commands []string
	code     int
	output   string
	err      error
}

func (m *pathRecorder) RunGate(root, command string) (int, string, error) {
	m.commands = append(m.commands, command)
	return m.code, m.output, m.err
}

func TestArgumentBoundaryOperand(t *testing.T) {
	const ticket = "$" + "{slice.path}"
	const handoff = ".trellis/handoffs/handoff.yaml"
	const diff = "verify-gate diff-integrity --base origin/main --head HEAD && "
	const scope = "verify-gate blast-radius --ticket " + ticket
	const pair = " --handoff " + handoff
	const refs = " --base origin/main --head HEAD"
	for _, tc := range []struct {
		name, cmd string
		supported bool
	}{
		{"tier3", "verify-gate tier3 --ticket " + ticket + pair, true},
		{"tier2", diff + scope + pair + refs, true},
		{"infra", diff + "verify-gate secret-guard" + refs + " && " + scope + pair + refs, true},
		{"retro", diff + scope + refs, true},
		{"basename", "basename " + ticket + " >> marker", true},
		{"printf", "printf '%s\\n' " + handoff + " > marker", true},
		{"timeout", "timeout 5 " + ticket, false},
		{"wrapped-interpreter", "timeout 5 sh " + handoff, false},
		{"versioned-interpreter", "python3.12 " + ticket, false},
		{"semicolon", "true ; " + ticket, false},
		{"fd-redirect", "printf x 2>&1 " + handoff, false},
		{"nohup", "nohup " + handoff, false},
		{"xargs", "xargs " + ticket, false},
		{"then", "if true; then " + ticket + " ; fi", false},
		{"reserved", "! " + handoff, false},
		{"awk", "awk -f " + ticket, false},
		{"sed", "sed -f " + handoff, false},
		{"unknown", "unlisted-wrapper " + ticket, false},
		{"chain", "verify-gate tier3 --ticket " + ticket + " && timeout 5 " + handoff, false},
		{"pipeline", "printf x | xargs " + ticket, false},
		{"append", "printf x >> " + handoff, false},
		{"joined", "verify-gate tier3 --ticket=" + ticket, false},
		{"joined-suffix", "basename " + ticket + ".bak", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "scratch checkout")
			safetyTicket(t, root, ticketA, "\"AFK\"", "")
			testFile(t, filepath.Join(root, handoff), "handoff_id: h\nspecification:\n  spec_hash: frozen\n")
			steps := strings.Replace(probeGate(0, true), "\"echo executed >> marker && exit 0\"", fmt.Sprintf("%q", tc.cmd), 1)
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+steps)
			m := &pathRecorder{}
			st, err := runner.Start(runner.RunOptions{RepoDir: root, RunID: "study", Mode: "exec", RecipePath: "study.yaml", Executor: m})
			closed := st.TicketStates[ticketA] == "closed"
			if tc.supported {
				if err != nil || !closed || st.Status != "COMPLETED" || len(m.commands) != 1 {
					t.Fatalf("expected one dispatch: %v %q %s", err, m.commands, st.LastMessage)
				}
				for token, path := range map[string]string{ticket: ".trellis/tickets/" + ticketA + ".json", handoff: handoff} {
					if strings.Contains(tc.cmd, token) && strings.Count(m.commands[0], filepath.Join(root, path)) != 1 {
						t.Fatalf("expected one resolved path for %s in %q", token, m.commands[0])
					}
				}
			} else if err != nil || closed || st.Status != "WAITING_HITL" || len(m.commands) != 0 || !strings.Contains(st.LastMessage, "separate unquoted argument") {
				t.Fatalf("expected path rejection before dispatch: calls=%d status=%s err=%v %s", len(m.commands), st.Status, err, st.LastMessage)
			}
		})
	}
}

func TestArgumentBoundaryFailedDiagnostics(t *testing.T) {
	const private = "private-argument-probe"
	for _, tc := range []struct {
		name   string
		code   int
		output string
		err    error
	}{
		{"backend-no-output", 2, "", fmt.Errorf("backend: %s", private)},
		{"malformed", 0, private, nil},
		{"unexpected-gate", 0, fmt.Sprintf("{\"gate_id\":%q,\"status\":\"VERIFIED\"}", private), nil},
		{"duplicate-field", 0, fmt.Sprintf("{%q:0,%q:1}", private, private), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			testFile(t, filepath.Join(root, ".trellis/tickets", ticketA+".json"), fmt.Sprintf("{\"id\":%q}", ticketA))
			steps := probeGate(0, true) + "        required_gates: [\"proof\"]\n"
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+steps)
			m := &pathRecorder{code: tc.code, output: tc.output, err: tc.err}
			st, err := runner.Start(runner.RunOptions{RepoDir: root, RunID: "study", Mode: "exec", RecipePath: "study.yaml", Executor: m})
			if err != nil || len(m.commands) != 1 || st.Status != "WAITING_HITL" || st.TicketStates[ticketA] == "closed" {
				t.Fatalf("expected an inconclusive execution: %v %s", err, st.Status)
			}
			dir := runner.RunDir(root, "study")
			body, e := os.ReadFile(filepath.Join(dir, "evidence", "batch", ticketA, "1", "probe.json"))
			var result runner.StepResult
			if e != nil || json.Unmarshal(body, &result) != nil || result.Exit == nil || *result.Exit != tc.code || result.Status != "INCONCLUSIVE" {
				t.Fatalf("missing execution record: %v", e)
			}
			diagnostic := tc.output
			if diagnostic == "" {
				diagnostic = tc.err.Error()
			}
			if result.OutputSHA != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(diagnostic))) {
				t.Error("missing or incorrect diagnostic digest")
			}
			audit, e := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
			if e != nil || strings.Contains(st.LastMessage+string(body)+string(audit), private) {
				t.Error("private diagnostic in message, evidence or audit", e)
			}
		})
	}
}
