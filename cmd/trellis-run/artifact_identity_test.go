package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/runner"
)

// Keep the valid value last. A case-insensitive struct decoder would silently
// overwrite a conflicting canonical value. Gate maps have the opposite risk:
// a conflicting alias can be ignored while the canonical field is accepted.
func conflictingField(t *testing.T, raw []byte, key, wrong string, gate bool) []byte {
	t.Helper()
	canonical := fmt.Sprintf("%q:", key)
	alias := fmt.Sprintf("%q:", strings.ToUpper(key))
	first, last := canonical, alias
	if gate {
		first, last = alias, canonical
	}
	b := bytes.Replace(raw, []byte(canonical), []byte(first+wrong+","+last), 1)
	if bytes.Equal(b, raw) || !json.Valid(b) {
		t.Fatalf("could not construct conflicting %q fields", key)
	}
	return b
}

func TestArtifactIdentity(t *testing.T) {
	const (
		mismatch     = "report does not match requested skill result"
		inconsistent = "inconsistent gate evidence"
		outcome      = "gate outcome differs from report"
		missing      = "missing evidence for second"
	)
	type testCase struct {
		name, field, wrong   string
		report, live, second string
		extra                string
		reject               string
	}
	cases := []testCase{
		{name: "control"},
		{name: "optional-gate-spec"},
		// An attachment with no gate identifier is opaque. It must still be hashed.
		{name: "supporting-json", extra: `{"Status":"FAIL","Run_ID":"unrelated","Attempt":3}`},
		{name: "stale-support", extra: `{"Status":"FAIL"}`, reject: "digest mismatch for support"},
		// Both genuine gates are present. An invalid third marker must not hide as a log.
		{name: "extra-gate", field: "mis-cased", extra: `{"Gate_ID":"live"}`, reject: inconsistent},
		{name: "extra-gate", field: "empty", extra: `{"gate_id":""}`, reject: inconsistent},
		{name: "extra-gate", field: "null", extra: `{"gate_id":null}`, reject: inconsistent},
		{name: "extra-gate", field: "number", extra: `{"gate_id":5}`, reject: inconsistent},
		{name: "extra-gate", field: "duplicate", extra: `{"gate_id":"live","gate_id":null}`, reject: inconsistent},
		// Preserve the original numeric token. The first fraction rounds to 1 in float64.
		{name: "attempt-token", field: "rounded", wrong: "1.00000000000000000000001", reject: inconsistent},
		{name: "attempt-token", field: "decimal", wrong: "1.0", reject: inconsistent},
		{name: "attempt-token", field: "exponent", wrong: "1e0", reject: inconsistent},
		{name: "attempt-token", field: "string", wrong: `"1"`, reject: inconsistent},
		{name: "absent", field: "run_id", reject: inconsistent},
		{name: "duplicate", reject: inconsistent},
		{name: "duplicate-report", reject: "repeated field"},
		{name: "unknown-report-field", reject: `unexpected report field "unexpected"`},
		{name: "missing-gate-id", reject: "missing evidence for live"},
		{name: "unknown-gate", reject: inconsistent},
		{name: "duplicate-gate", reject: inconsistent},
		{name: "missing-gate-status", reject: "invalid status for live"},
		{name: "unknown-gate-status", live: "PASS", reject: "invalid status for live"},
		{name: "unknown-report-status", report: "PASS", reject: mismatch},
		{name: "stale-hash", reject: "digest mismatch for live"},
		{name: "stale-second", reject: "digest mismatch for second"},
		{name: "blocked", reject: "for an admitted ticket"},
		{name: "wrong-step", reject: "expected skill step build"},
		{name: "wrong-attempt", reject: "unexpected or stale ticket report"},
		{name: "wrong-stage", reject: `cannot complete "other"`},
		{name: "missing-worktree", reject: "unavailable worktree"},
		{name: "foreign-worktree", reject: "unrelated worktree"},
		{name: "partial-verified", reject: missing},
		{name: "partial-fail", report: "FAIL", live: "FAIL", reject: missing},
		{name: "partial-inconclusive", report: "INCONCLUSIVE", live: "INCONCLUSIVE", reject: missing},
		{name: "mixed-fail", report: "FAIL", live: "FAIL"},
		{name: "mixed-inconclusive", report: "INCONCLUSIVE", second: "INCONCLUSIVE"},
		{name: "fail-first", report: "FAIL", live: "FAIL", second: "INCONCLUSIVE"},
		{name: "fail-last", report: "FAIL", live: "INCONCLUSIVE", second: "FAIL"},
		{name: "verified-over-fail", second: "FAIL", reject: outcome},
		{name: "verified-over-inconclusive", live: "INCONCLUSIVE", reject: outcome},
		{name: "inconclusive-over-fail", report: "INCONCLUSIVE", live: "FAIL", second: "INCONCLUSIVE", reject: outcome},
		{name: "fail-over-inconclusive", report: "FAIL", second: "INCONCLUSIVE", reject: outcome},
		{name: "fail-over-verified", report: "FAIL", reject: outcome},
		{name: "inconclusive-over-verified", report: "INCONCLUSIVE", reject: outcome},
	}
	for _, field := range []string{"run_id", "stage_id", "step_id", "ticket_id", "attempt", "spec_hash"} {
		cases = append(cases,
			testCase{name: field, reject: inconsistent},
			testCase{name: "wrong-report", field: field, reject: mismatch},
			testCase{name: "missing-report", field: field, reject: mismatch})
		if field != "run_id" && field != "spec_hash" {
			cases = append(cases, testCase{name: "absent", field: field, reject: inconsistent})
		}
	}
	for _, field := range []struct{ key, wrong string }{
		{"run_id", `"other"`}, {"stage_id", `"other"`}, {"step_id", `"other"`},
		{"ticket_id", `"other"`}, {"attempt", "2"}, {"spec_hash", `"other"`},
		{"status", `"FAIL"`}, {"gate_id", `"other"`}, {"artifacts", "[]"},
		{"path", `"absent"`}, {"sha256", `"stale"`},
	} {
		if field.key != "gate_id" {
			reason := fmt.Sprintf("unexpected report field %q", strings.ToUpper(field.key))
			cases = append(cases, testCase{name: "ambiguous-report", field: field.key, wrong: field.wrong, reject: reason},
				testCase{name: "mis-cased-report", field: field.key, reject: reason})
		}
		if field.key != "artifacts" && field.key != "path" && field.key != "sha256" {
			cases = append(cases, testCase{name: "ambiguous-gate", field: field.key, wrong: field.wrong, reject: inconsistent})
		}
	}
	for _, tc := range cases {
		k := tc.name
		t.Run(strings.TrimSuffix(k+"/"+tc.field, "/"), func(t *testing.T) {
			steps := strings.Replace(interactiveSteps(0), "skill: implement-slice", "required_gates: [\"live\", \"second\"]\n        skill: implement-slice", 1)
			r, code := startProbe(t, "interactive", steps, map[string][]string{ticketA: nil, ticketB: {ticketA}})
			w := oneWork(t, r.root, "study")
			st := r.state()
			if code != 0 || st.Status != "WAITING_HITL" || w.TicketID != ticketA || w.Attempt != 1 || !slices.Equal(w.RequiredGates, []string{"live", "second"}) {
				t.Fatalf("expected a pending two-gate request, got %+v (start=%d)", w, code)
			}
			res := runner.StepResult{RunID: "study", StageID: "batch", StepID: w.StepID, TicketID: ticketA, Attempt: 1, SpecHash: w.SpecHash, Status: "VERIFIED"}
			if k == "missing-worktree" {
				res.Worktree = filepath.Join(r.root, "absent")
			}
			if k == "foreign-worktree" {
				res.Worktree = t.TempDir()
				gitTest(t, res.Worktree, "init", "-q")
			}
			if tc.report != "" {
				res.Status = tc.report
			}
			for _, gate := range w.RequiredGates {
				if gate == "second" && strings.HasPrefix(k, "partial-") {
					continue
				}
				m := map[string]any{"run_id": "study", "stage_id": "batch", "step_id": w.StepID, "ticket_id": ticketA, "attempt": 1, "spec_hash": w.SpecHash, "gate_id": gate, "status": "VERIFIED"}
				if gate == "live" {
					if tc.live != "" {
						m["status"] = tc.live
					}
					switch k {
					case "run_id", "stage_id", "step_id", "ticket_id", "spec_hash":
						m[k] = "other"
					case "attempt":
						m[k] = 2
					case "attempt-token":
						m["attempt"] = json.RawMessage(tc.wrong)
					case "absent":
						delete(m, tc.field)
					case "optional-gate-spec":
						delete(m, "spec_hash")
					case "unknown-gate":
						m["gate_id"] = "other"
					case "missing-gate-id":
						delete(m, "gate_id")
					case "missing-gate-status":
						delete(m, "status")
					}
				} else if tc.second != "" {
					m["status"] = tc.second
				}
				b, err := json.Marshal(m)
				if err != nil {
					t.Fatal(err)
				}
				if k == "duplicate" {
					b = append([]byte("{\"attempt\":8,"), b[1:]...)
				}
				if k == "ambiguous-gate" && gate == "live" {
					b = conflictingField(t, b, tc.field, tc.wrong, true)
				}
				testFile(t, filepath.Join(r.root, gate), string(b))
				hash := fmt.Sprintf("sha256:%x", sha256.Sum256(b))
				if k == "stale-hash" || k == "stale-second" && gate == "second" {
					hash = "sha256:" + strings.Repeat("a", 64)
				}
				res.Artifacts = append(res.Artifacts, runner.Artifact{Path: gate, SHA256: hash})
			}
			if tc.extra != "" {
				hash := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(tc.extra)))
				testFile(t, filepath.Join(r.root, "support"), tc.extra)
				if k == "stale-support" {
					testFile(t, filepath.Join(r.root, "support"), tc.extra+" ")
				}
				res.Artifacts = append(res.Artifacts, runner.Artifact{Path: "support", SHA256: hash})
			}
			if k == "duplicate-gate" {
				res.Artifacts = append(res.Artifacts, res.Artifacts[0])
			}
			b, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			switch k {
			case "missing-report", "wrong-report":
				var fields map[string]any
				if err := json.Unmarshal(b, &fields); err != nil {
					t.Fatal(err)
				}
				delete(fields, tc.field)
				if k == "wrong-report" {
					fields[tc.field] = "other"
					if tc.field == "attempt" {
						fields[tc.field] = 2
					}
				}
				b, err = json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
			case "ambiguous-report":
				b = conflictingField(t, b, tc.field, tc.wrong, false)
			case "mis-cased-report":
				b = bytes.Replace(b, []byte(fmt.Sprintf("%q:", tc.field)), []byte(fmt.Sprintf("%q:", strings.ToUpper(tc.field))), 1)
			case "duplicate-report":
				b = append([]byte(`{"status":"FAIL",`), b[1:]...)
			case "unknown-report-field":
				b = append([]byte(`{"unexpected":true,`), b[1:]...)
			}
			testFile(t, filepath.Join(r.root, w.EvidencePath), string(b))
			stage := st.CurrentStageID
			target := runner.StepReport{TicketID: ticketA, StepID: w.StepID, Attempt: 1}
			switch k {
			case "blocked":
				target.TicketID = ticketB
			case "wrong-step":
				target.StepID = "probe"
			case "wrong-stage":
				stage = "other"
			case "wrong-attempt":
				target.Attempt++
			}
			_, err = runner.ReportStage(r.root, "study", stage, "", target)
			rejected := false
			switch {
			case k == "control" || k == "optional-gate-spec" || k == "supporting-json":
				if err != nil || r.cli("resume") != 0 || r.state().TicketStates[ticketA] != "closed" {
					t.Fatal("control", err)
				}
				if r.marker() != "executed\n" {
					t.Fatal("expected one coordinator gate")
				}
				return
			case tc.reject == "" && res.Status == "FAIL":
				if r.state().Status != "FAILED" {
					t.Fatalf("failure not recorded: %v", err)
				}
				if err == nil || !strings.Contains(err.Error(), "status=FAIL ") {
					t.Fatalf("expected the failed attempt diagnostic, got %v", err)
				}
				checkArtifactStop(t, r, "FAILED", "failed")
			case tc.reject == "" && res.Status == "INCONCLUSIVE":
				if err != nil || !strings.Contains(r.state().LastMessage, "status=INCONCLUSIVE ") {
					t.Fatalf("expected an inconclusive outcome, got %v, %s", err, r.state().LastMessage)
				}
				checkArtifactStop(t, r, "WAITING_HITL", "inconclusive")
			default:
				rejected = true
				if tc.reject == "" {
					t.Fatal("missing expected rejection diagnostic")
				}
				checkArtifactStop(t, r, "WAITING_HITL", "waiting")
			}
			if rejected && err == nil {
				t.Error("accepted wrong evidence")
			} else if rejected && !strings.Contains(err.Error(), tc.reject) {
				t.Errorf("report error = %v, want %q", err, tc.reject)
			}
			if _, err := runner.Resume(runner.RunOptions{RepoDir: r.root, RunID: "study"}); err != nil {
				t.Fatal(err)
			}
			if r.marker() != "" || r.state().TicketStates[ticketA] == "closed" {
				t.Fatal("unexpected coordinator execution")
			}
			r.noPass()
		})
	}
}

func checkArtifactStop(t *testing.T, r probeRun, status, itemStatus string) {
	t.Helper()
	st := r.state()
	f := st.Frontiers["batch"]
	it := f.Items[ticketA]
	if st.Status != status || st.CurrentStageID != "batch" || it == nil || it.Status != itemStatus ||
		it.Step != 0 || it.Attempt != 1 || len(it.Results) != 0 || f.Items[ticketB] != nil ||
		st.TicketStates[ticketA] == "closed" || r.marker() != "" {
		t.Errorf("want %s with %s ticket at step 0, got %+v (%s)", status, itemStatus, it, st.LastMessage)
	}
}

// The headless producer also emits JSON numbers. Check its receipt parser
// independently of ReportStage, without relying on wording from an agent prompt.
type identityExecutor struct {
	mockExecutor
	token string
}

func (m *identityExecutor) RunSkill(_ runner.DispatchRequest, _ runner.CommandSpec) (int, string, error) {
	return 0, fmt.Sprintf(`{"gate_id":"live","status":"VERIFIED","run_id":"study","stage_id":"batch","ticket_id":"tr-0001","step_id":"build","attempt":%s}`, m.token), nil
}

func TestArtifactIdentityHeadless(t *testing.T) {
	for _, tc := range []struct{ name, token string }{
		{"integer", "1"},
		{"other-attempt", "2"},
		{"rounded", "1.00000000000000000000001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := seedRunnerWorkspace(t)
			steps := strings.Replace(interactiveSteps(0), "skill: implement-slice", "required_gates: [\"live\"]\n        skill: implement-slice", 1)
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+steps)
			ex := &identityExecutor{token: tc.token}
			st, err := runner.Start(runner.RunOptions{RepoDir: root, RunID: "study", Mode: "exec", RecipePath: "study.yaml", Executor: ex})
			if err != nil || st.Status != "WAITING_HITL" {
				t.Fatal(err, st.LastMessage)
			}
			closed := st.TicketStates["tr-0001"] == "closed"
			if tc.token == "1" {
				if !closed || ex.gateCalls != 1 || st.Frontiers["batch"].PendingTicket != "tr-0002" {
					t.Fatalf("valid headless receipt rejected: %s", st.LastMessage)
				}
			} else if closed || ex.gateCalls != 0 || !strings.Contains(st.LastMessage, "misaddressed gate") {
				t.Fatalf("headless identity check: closed=%t calls=%d %s", closed, ex.gateCalls, st.LastMessage)
			}
		})
	}
}
