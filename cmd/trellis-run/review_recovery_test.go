package main

import (
	"encoding/json"
	"github.com/BrianJOC/software-factory/internal/runner"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Each case uses councilFixture's disposable repository and fake executor.
func TestReviewRecoveryChallenge(t *testing.T) {
	for _, change := range []string{"control", "replace_result", "new_commit"} {
		t.Run(change, func(t *testing.T) {
			mock := &mockExecutor{}
			opts, _ := councilFixture(t, "interactive", mock)
			requests := reviewRequests(t, opts)
			if err := submitCouncil(t, opts, "CHALLENGE"); err != nil {
				t.Fatal(err)
			}
			if change == "replace_result" {
				for _, r := range requests {
					v := makeVerdict(t, filepath.Join(opts.RepoDir, r.PacketPath), r.Skill, "PASS")
					b, err := json.Marshal(v)
					if err != nil {
						t.Fatal(err)
					}
					testFile(t, filepath.Join(opts.RepoDir, r.VerdictPath), string(b))
				}
			}
			if change == "new_commit" {
				gitTest(t, opts.RepoDir, "commit", "--allow-empty", "-qm", "updated target")
			}
			st, err := runner.Resume(opts)
			if err != nil {
				t.Fatal(err)
			}
			if st.Reviews["review"].Cycle != 2 || st.Frontiers["batch"].Items[ticketA].Attempt != 2 || st.Frontiers["batch"].Items[ticketB].Attempt != 2 {
				t.Logf("cycle=%d retries=%d calls=%d", st.Reviews["review"].Cycle, st.RetryCounts["review"], mock.gateCalls)
				t.Fatal("challenge did not renew all tickets")
			}
			if st.CurrentStageID == "review" {
				if err := submitCouncil(t, opts, "PASS"); err != nil {
					t.Fatal(err)
				}
				st, err = runner.Resume(opts)
				if err != nil {
					t.Fatal(err)
				}
				if reviewProof(t, st).Outcome != "PASS" || st.Reviews["review"].Cycle != 2 {
					t.Fatal("new verdict missing")
				}
			}
			if st.CurrentStageID != "expert" || (st.RetryCounts["review"] != 1 || mock.gateCalls != 4) {
				t.Error("accepted challenge did not trigger rework")
			}
		})
	}
}

func TestReviewRecoveryExecRecovery(t *testing.T) {
	good := fixtureReviewer(t, "PASS")
	calls := 0
	mock := &mockExecutor{reviewer: func(req runner.DispatchRequest) string {
		calls++
		if calls == 2 {
			return ""
		}
		return good(req)
	}}
	opts, st := councilFixture(t, "exec", mock)
	if st.CurrentStageID != "review" || st.Status != "WAITING_HITL" {
		t.Fatalf("missing result should leave review paused, got %s %s", st.CurrentStageID, st.Status)
	}
	mock.reviewer = good
	st, err := runner.Resume(opts)
	if err != nil {
		t.Fatal(err)
	}
	if st.CurrentStageID != "expert" || len(mock.skillCalls) != 5 {
		t.Errorf("replacement reviewer available but resume stalled with %d calls: %s", len(mock.skillCalls), st.LastMessage)
	}
}

func TestReviewRecoveryProofAfterChange(t *testing.T) {
	m := &mockExecutor{}
	opts, _ := councilFixture(t, "interactive", m)
	if err := submitCouncil(t, opts, "PASS"); err != nil {
		t.Fatal(err)
	}
	gitTest(t, opts.RepoDir, "commit", "--allow-empty", "-qm", "next")
	st, err := runner.Resume(opts)
	if err != nil || st.CurrentStageID != "review" || m.gateCalls != 4 || st.Frontiers["batch"].Items[ticketA].Attempt != 2 {
		t.Fatalf("old evidence reused: calls=%d, %v", m.gateCalls, err)
	}
}
func TestReviewRecoveryDuplicate(t *testing.T) {
	good := fixtureReviewer(t, "PASS")
	for _, env := range []bool{false, true} {
		mock := &mockExecutor{reviewer: func(req runner.DispatchRequest) string {
			raw := good(req)
			if env {
				return "{\"result\":\"invalid\",\"result\":" + strconv.Quote(raw) + "}"
			}
			return "{\"verdict\":\"BLOCK\"," + raw[1:]
		}}
		_, st := councilFixture(t, "exec", mock)
		if st.CurrentStageID != "review" || st.Status != "WAITING_HITL" {
			t.Errorf("ambiguous input advanced (envelope=%t)", env)
		}
		if !strings.Contains(st.LastMessage, "repeated field") {
			t.Errorf("wrong duplicate rejection %s", st.LastMessage)
		}
	}
}
func TestReviewRecoveryPassCrash(t *testing.T) {
	opts, _ := councilFixture(t, "interactive", &mockExecutor{})
	if err := submitCouncil(t, opts, "PASS"); err != nil {
		t.Fatal(err)
	}
	before, err := runner.LoadState(opts.RepoDir, "study")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runner.Resume(opts); err != nil {
		t.Fatal(err)
	}
	if err = runner.SaveState(opts.RepoDir, before); err != nil {
		t.Fatal(err)
	}
	st, err := runner.Resume(opts)
	if err != nil || st.CurrentStageID != "expert" {
		t.Fatal(err, st.LastMessage)
	}
	raw, err := os.ReadFile(filepath.Join(runner.RunDir(opts.RepoDir, "study"), "audit.jsonl"))
	if err != nil || strings.Count(string(raw), "REVIEW_COUNCIL_PASSED") != 1 {
		t.Fatal("duplicate council pass after interruption", err)
	}
}

func TestReviewRecoveryRetryBudget(t *testing.T) {
	for _, reason := range []string{"challenge", "commit-drift"} {
		t.Run(reason, func(t *testing.T) {
			mock := &mockExecutor{}
			opts, st := councilFixture(t, "interactive", mock)
			allowed := 1
			message := "no further permitted retry"
			if reason == "commit-drift" {
				allowed = 2
				message = "review retry limit reached"
			}
			initial := mock.gateCalls
			for n := 0; n <= allowed; n++ {
				if st.Reviews["review"].Cycle != n+1 {
					t.Fatal("unexpected review cycle")
				}
				if reason == "challenge" {
					if err := submitCouncil(t, opts, "CHALLENGE"); err != nil {
						t.Fatal(err)
					}
				} else {
					gitTest(t, opts.RepoDir, "commit", "--allow-empty", "-qm", "target change")
				}
				var err error
				st, err = runner.Resume(opts)
				if n < allowed {
					if err != nil || st.CurrentStageID != "review" || st.Frontiers["batch"].Items[ticketA].Attempt != n+2 {
						t.Fatalf("missing rework %d: %v %s", n, err, st.LastMessage)
					}
				} else if err == nil || st.Status != "FAILED" || !strings.Contains(st.LastMessage, message) || mock.gateCalls != initial*(1+allowed) || mock.outputs != 0 {
					t.Fatalf("retry limit ignored: calls=%d %v %s", mock.gateCalls, err, st.LastMessage)
				}
			}
		})
	}
}

func TestReviewRecoveryDispatchMismatch(t *testing.T) {
	for _, which := range []string{"tampered", "unconfirmed", "changed-before-validation"} {
		t.Run(which, func(t *testing.T) {
			good := fixtureReviewer(t, "PASS")
			calls := 0
			var first string
			mock := &mockExecutor{reviewer: func(req runner.DispatchRequest) string {
				calls++
				if calls == 1 {
					first = req.OutputFile
				}
				if calls == 2 && which != "changed-before-validation" {
					return ""
				}
				if calls == 4 {
					raw, err := os.ReadFile(first)
					if err != nil {
						t.Fatal(err)
					}
					testFile(t, first, string(raw)+"\n")
				}
				return good(req)
			}}
			opts, st := councilFixture(t, "exec", mock)
			want := "unconfirmed review result"
			if which != "changed-before-validation" {
				if calls != 2 || len(reviewProof(t, st).Confirmed) != 1 {
					t.Fatal("fixture did not stop after one confirmation")
				}
				if which == "tampered" {
					raw, err := os.ReadFile(first)
					if err != nil {
						t.Fatal(err)
					}
					testFile(t, first, string(raw)+"\n")
					want = "digest mismatch"
				} else {
					// Simulate losing only the stored dispatch confirmations.
					raw, e := json.Marshal(st.Reviews["review"])
					if e != nil {
						t.Fatal(e)
					}
					var entry map[string]json.RawMessage
					if e = json.Unmarshal(raw, &entry); e != nil {
						t.Fatal(e)
					}
					delete(entry, "confirmed")
					raw, e = json.Marshal(entry)
					if e != nil {
						t.Fatal(e)
					}
					var restored runner.ReviewState
					if e = json.Unmarshal(raw, &restored); e != nil {
						t.Fatal(e)
					}
					st.Reviews["review"] = &restored
					if err := runner.SaveState(opts.RepoDir, st); err != nil {
						t.Fatal(err)
					}
					want = "no confirmed dispatch"
				}
				var err error
				st, err = runner.Resume(opts)
				if err != nil {
					t.Fatal(err)
				}
				if calls != 2 {
					t.Fatal("dispatched after uncertain result")
				}
			}
			if st.Status != "WAITING_HITL" || st.CurrentStageID != "review" || !strings.Contains(st.LastMessage, want) {
				t.Fatalf("wrong stop: %s", st.LastMessage)
			}
			probeRun{t, opts.RepoDir}.noPass()
		})
	}
}

func TestReviewRecoveryRestartAudit(t *testing.T) {
	for _, event := range []string{"REVIEW_CHALLENGE", "REVIEW_TARGET_CHANGED"} {
		t.Run(event, func(t *testing.T) {
			mock := &mockExecutor{}
			opts, _ := councilFixture(t, "interactive", mock)
			if event == "REVIEW_CHALLENGE" {
				if err := submitCouncil(t, opts, "CHALLENGE"); err != nil {
					t.Fatal(err)
				}
			} else {
				gitTest(t, opts.RepoDir, "commit", "--allow-empty", "-qm", "next")
			}
			before, err := runner.LoadState(opts.RepoDir, "study")
			if err != nil {
				t.Fatal(err)
			}
			// Stop at the next dispatch so no attempt-two command has run yet.
			opts.ExecuteGates = false
			st, err := runner.Resume(opts)
			if err != nil || st.CurrentStageID != "batch" || mock.gateCalls != 2 {
				t.Fatal("restart setup", err, st.LastMessage)
			}
			if err := runner.SaveState(opts.RepoDir, before); err != nil {
				t.Fatal(err)
			}
			st, err = runner.Resume(opts)
			if err != nil || st.CurrentStageID != "batch" || st.Reviews["review"].Cycle != 2 || mock.gateCalls != 2 {
				t.Fatal("replayed wrong restart", err, st.LastMessage)
			}
			raw, err := os.ReadFile(filepath.Join(runner.RunDir(opts.RepoDir, "study"), "audit.jsonl"))
			if err != nil || strings.Count(string(raw), event) != 1 {
				t.Errorf("duplicate %s event after checkpoint recovery", event)
			}
			if _, err = runner.VerifyAuditChain(opts.RepoDir, "study"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReviewRecoveryAfterExpertPause(t *testing.T) {
	for _, cause := range []string{"commit", "verdict"} {
		t.Run(cause, func(t *testing.T) {
			m := &mockExecutor{}
			opts, _ := councilFixture(t, "interactive", m)
			req := reviewRequests(t, opts)[0]
			if err := submitCouncil(t, opts, "PASS"); err != nil {
				t.Fatal(err)
			}
			before, err := runner.Resume(opts)
			if err != nil || before.CurrentStageID != "expert" || m.gateCalls != 2 {
				t.Fatal("expected expert pause", err)
			}
			if cause == "commit" {
				gitTest(t, opts.RepoDir, "commit", "--allow-empty", "-qm", "new target")
			} else {
				file := filepath.Join(opts.RepoDir, req.VerdictPath)
				b, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				testFile(t, file, string(b)+"\n")
			}
			if _, err = runner.Approve(opts.RepoDir, "study", "expert", "fixture", ""); err == nil || !strings.Contains(err.Error(), "expired review") {
				t.Errorf("expected expired review before approval, got %v", err)
			}
			opts.ExecuteGates = false
			expected := "review"
			if cause == "commit" {
				expected = "batch"
			}
			// Replay the checkpoint from just before the review expired.
			for n := 0; n < 2; n++ {
				if n == 1 {
					if e := runner.SaveState(opts.RepoDir, before); e != nil {
						t.Fatal(e)
					}
				}
				st, e := runner.Resume(opts)
				if e != nil || st.CurrentStageID != expected || st.Reviews["review"].Cycle != 2 || st.Approvals["expert"].Approver != "" || m.gateCalls != 2 || m.outputs != 0 {
					t.Fatalf("wrong restart after %s: %s %v %s", cause, st.CurrentStageID, e, st.LastMessage)
				}
			}
			audit, e := os.ReadFile(filepath.Join(runner.RunDir(opts.RepoDir, "study"), "audit.jsonl"))
			if e != nil || strings.Count(string(audit), "REVIEW_EXPIRED") != 1 {
				t.Error("review expiration must be recorded once", e)
			}
			if _, e := runner.VerifyAuditChain(opts.RepoDir, "study"); e != nil {
				t.Fatal(e)
			}
		})
	}
}

// Read the wire representation so this same test can run on an older runner
// whose ReviewState did not yet store decisions or dispatch digests.
type durableReview struct {
	Outcome   string            `json:"outcome"`
	Confirmed map[string]string `json:"confirmed"`
}

func reviewProof(t *testing.T, st runner.PhaseState) durableReview {
	t.Helper()
	data, err := json.Marshal(st.Reviews["review"])
	if err != nil {
		t.Fatal(err)
	}
	var proof durableReview
	if err = json.Unmarshal(data, &proof); err != nil {
		t.Fatal(err)
	}
	return proof
}
func TestReviewRecoveryInteractiveDuplicate(t *testing.T) {
	opts, _ := councilFixture(t, "interactive", &mockExecutor{})
	for i, r := range reviewRequests(t, opts) {
		v := makeVerdict(t, filepath.Join(opts.RepoDir, r.PacketPath), r.Skill, "PASS")
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		body := string(raw)
		if i == 0 {
			body = "{\"verdict\":\"BLOCK\"," + body[1:]
		}
		testFile(t, filepath.Join(opts.RepoDir, r.VerdictPath), body)
	}
	st, err := runner.CompleteStage(opts.RepoDir, "study", "review", "test")
	if err == nil || !strings.Contains(err.Error(), "repeated field") || st.Reviews["review"].Accepted != "" {
		t.Fatalf("did not reject ambiguous verdict: %v", err)
	}
	probeRun{t, opts.RepoDir}.noPass()
}
