package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/runner"
)

func TestRunnerPrivateDiagnostics(t *testing.T) {
	installTools(t)
	const marker = "synthetic-private-marker"
	const message = "fixture unavailable, token=" + marker
	const receipt = `{"status": "VERIFIED", "gate_id":"proof"}`
	const framed = "  \t" + receipt + "  \r\n"
	const extra = "  " + `{"gate_id":"extra","status":"VERIFIED"}` + "\t\n"
	const skill = "  " + `{"gate_id":"proof","status":"VERIFIED","run_id":"garden","stage_id":"batch","ticket_id":"` + ticketA + `","step_id":"build","attempt":1}` + " \n"
	const chatter = "echo '" + message + "' >&2\n"
	const proof = "printf '%s' '" + receipt + "'"
	const backendError = `echo '{"error":"` + marker + `"}'`
	for _, tc := range []struct {
		name, kind, script string
		exit, stepExit     int
		status, result     string
	}{
		{"gate", "gate", chatter, 2, 2, "WAITING_HITL", "INCONCLUSIVE"},
		{"skill", "skill", chatter, 2, 2, "WAITING_HITL", "INCONCLUSIVE"},
		{"empty", "gate", "", 1, 1, "FAILED", "FAIL"},
		{"large", "skill", chatter + "printf '%1048576s' x >&2\n" + chatter, 73, 73, "WAITING_HITL", "INCONCLUSIVE"},
		{"missing-envelope", "skill", chatter, 0, 2, "WAITING_HITL", "INCONCLUSIVE"},
		{"error-envelope", "skill", chatter + backendError, 0, 1, "WAITING_HITL", "INCONCLUSIVE"},
		{"valid-envelope", "skill", chatter + "echo '{}'", 0, 0, "COMPLETED", "VERIFIED"},
		{"stderr-only-receipt", "gate", proof + " >&2", 0, 0, "WAITING_HITL", "INCONCLUSIVE"},
		{"stdout-receipt", "gate", chatter + proof, 0, 0, "COMPLETED", "VERIFIED"},
		{"framed-gate", "gate", chatter + "printf '%s' '" + framed + "'", 0, 0, "COMPLETED", "VERIFIED"},
		{"framed-skill", "skill", chatter + "printf '%s' '" + skill + "'", 0, 0, "COMPLETED", "VERIFIED"},
		{"receipt-stream", "gate", chatter + "printf '%s' '" + framed + extra + "'", 0, 0, "COMPLETED", "VERIFIED"},
		{"malformed-tail", "gate", chatter + "printf '%s' '" + framed + marker + "'", 0, 0, "WAITING_HITL", "INCONCLUSIVE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := gardenCLI{t, t.TempDir()}
			gitTest(t, g.root, "init", "-q")
			g.file(".trellis/tickets/"+ticketA+".json", fmt.Sprintf(`{"id":%q}`, ticketA))
			steps := strings.Replace(probeGate(0, true), "echo executed >> marker && exit 0", "fixture-gate", 1) + "        required_gates: [\"proof\"]\n"
			step, binary := "probe", "fixture-gate"
			if tc.kind == "skill" {
				g.file(".trellis/model-routing.yaml", "roles:\n  slice_implementer_fast:\n    backend: cursor-cli\n")
				steps = interactiveSteps(0)
				step, binary = "build", "cursor-agent"
			}
			if tc.name == "framed-skill" {
				steps = strings.Replace(steps, "kind: agent_skill", "kind: agent_skill\n        required_gates: [\"proof\"]", 1)
			}
			if tc.name == "receipt-stream" {
				steps = strings.Replace(steps, `["proof"]`, `["proof", "extra"]`, 1)
			}
			g.file("study.yaml", probeHeader+steps)
			dir := t.TempDir()
			stub := filepath.Join(dir, binary)
			testFile(t, stub, fmt.Sprintf("#!/bin/sh\nset -e\n%s\nexit %d\n", tc.script, tc.exit))
			if err := os.Chmod(stub, 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

			cmd := exec.Command("trellis-run", "start", "--recipe", "study.yaml", "--mode", "exec", "--run-id", "garden")
			cmd.Dir = g.root
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			wantCode := 0
			if tc.status == "FAILED" {
				wantCode = 1
			}
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != wantCode {
				t.Fatalf("expected CLI exit %d, got %v", wantCode, err)
			}
			state := g.state()
			if !json.Valid(out) || state.Status != tc.status || (state.TicketStates[ticketA] == "closed") != (tc.result == "VERIFIED") {
				t.Fatal("unexpected CLI output or ticket outcome", state.Status)
			}
			path := filepath.Join(".trellis/runs/garden/evidence/batch", ticketA, "1", step+".json")
			var result runner.StepResult
			if json.Unmarshal([]byte(g.readFile(path)), &result) != nil || result.Exit == nil || *result.Exit != tc.stepExit || result.Status != tc.result {
				t.Fatal("wrong child exit or step result", result.Status)
			}
			if tc.name == "framed-gate" {
				if g.readFile(path+".proof.receipt") != framed {
					t.Fatal("gate stdout framing changed")
				}
			} else if tc.name == "framed-skill" {
				if g.readFile(path+".proof.receipt") != skill {
					t.Fatal("skill stdout framing changed")
				}
			} else if tc.name == "receipt-stream" {
				if g.readFile(path+".proof.receipt") != framed || g.readFile(path+".extra.receipt") != extra {
					t.Fatal("gate receipt stream changed")
				}
			} else if tc.name == "malformed-tail" {
				if result.OutputSHA == "" {
					t.Fatal("missing digest for malformed stdout")
				}
			} else if tc.result == "VERIFIED" && tc.kind == "gate" {
				if g.readFile(path+".proof.receipt") != receipt {
					t.Fatal("stdout receipt changed")
				}
			} else if len(result.Artifacts) != 0 || (result.OutputSHA != "") != (tc.exit != tc.stepExit) {
				t.Fatal("only backend envelope failures should have an output digest")
			}

			private := func(s string) bool {
				return strings.Contains(s, marker) || strings.Contains(s, "fixture unavailable")
			}
			if private(string(out)) || private(stderr.String()) {
				t.Fatal("child text disclosed on CLI")
			}
			if err := filepath.WalkDir(g.root, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				body, err := os.ReadFile(path)
				if private(string(body)) || bytes.Contains(body, []byte("stderr sha256:")) {
					t.Errorf("private diagnostic persisted in %s", path)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if tc.stepExit == 0 {
				if stderr.Len() != 0 {
					t.Fatal("unexpected diagnostic for successful child")
				}
				return
			}
			data := message + "\n"
			if tc.name == "large" {
				data += strings.Repeat(" ", 4096-len(data))
			}
			detail := fmt.Sprintf("stderr sha256:%x", sha256.Sum256([]byte(data)))
			if tc.name == "empty" {
				detail = "stderr empty"
			} else if tc.name == "large" {
				detail += " (truncated)"
			}
			status := fmt.Sprintf("exited %d", tc.exit)
			if tc.name == "missing-envelope" {
				status += " with an invalid JSON envelope"
			} else if tc.name == "error-envelope" {
				status += " with an error in the JSON envelope"
			}
			want := fmt.Sprintf("%s %s, %s. Check the %s", tc.kind, status, detail, tc.kind)
			if stderr.Len() > 512 || !strings.Contains(stderr.String(), want) || bytes.Contains(out, []byte(detail)) {
				t.Fatalf("missing bounded local %s diagnostic for exit %d", tc.kind, tc.exit)
			}
			t.Log(strings.SplitN(stderr.String(), "\n", 2)[0])
		})
	}
}
