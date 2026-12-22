package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/runner"
)

func TestRunnerMissingVerdict(t *testing.T) {
	rejectNote(t, probeReview, "review", nil)
}

func seedReviewTarget(t *testing.T, repo string) {
	t.Helper()
	b, err := os.ReadFile("../../schemas/verdict.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	testFile(t, filepath.Join(repo, "schemas/verdict.schema.json"), string(b))
	testFile(t, filepath.Join(repo, ".gitignore"), ".trellis/\n")
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "integrated")
}

func makeVerdict(t *testing.T, packetPath, skill, decision string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(packetPath)
	if err != nil {
		t.Fatal(err)
	}
	var p runner.ReviewPacket
	if err = json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../skills/review-skeptic/assets/verdict-template.json")
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	v["ticket_id"] = p.TicketID
	v["verdict_id"] = fmt.Sprintf("VRD-%s-%s-%d", skill, p.TicketID, p.Cycle)
	v["reviewer"].(map[string]any)["skill"] = skill
	v["cycle_index"] = p.Cycle
	v["spec_hash"] = p.SpecHash
	v["evaluated_commit_sha"] = p.Commit
	v["evidence_packet_sha256"] = fmt.Sprintf("sha256:%x", sha256.Sum256(data))
	v["verdict"] = decision
	v["decision_coverage"] = map[string]string{"DEC-001": "VERIFIED"}
	v["findings"] = []any{}
	v["certance_gates"].(map[string]any)["G3_behavioral_evidence"].(map[string]any)["status"] = "PASS"
	return v
}

func fixtureReviewer(t *testing.T, decision string) func(runner.DispatchRequest) string {
	return func(req runner.DispatchRequest) string {
		path := filepath.Join(filepath.Dir(req.OutputFile), "packet.json")
		if !req.StripBuilderReasoning || !strings.Contains(req.Prompt, "packet.json") || req.OutputSchema == "" {
			t.Fatal("missing isolated reviewer inputs")
		}
		v := makeVerdict(t, path, req.SkillName, decision)
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

func councilFixture(t *testing.T, mode string, mock *mockExecutor) (runner.RunOptions, runner.PhaseState) {
	t.Helper()
	root := t.TempDir()
	steps := probeHeader + strings.Replace(probeGate(0, true), "echo executed", "true", 1) + probeReview + `      - skill: review-principles
        role: principles_reviewer_fast
    on_challenge:
      retry_target: batch
      max_retries: 1
  - id: expert
    kind: human_approval
    expires_on_commit_change: true
  - id: publish
    kind: safe_output
`
	testFile(t, filepath.Join(root, "study.yaml"), steps)
	for _, key := range []string{ticketA, ticketB} {
		testFile(t, filepath.Join(root, ".trellis/tickets", key+".json"), fmt.Sprintf(`{"id":%q,"spec_hash":"sha256:%s","decision_ids":["DEC-001"]}`, key, strings.Repeat("b", 64)))
	}
	seedReviewTarget(t, root)
	opts := runner.RunOptions{RepoDir: root, RecipePath: "study.yaml", Mode: mode, RunID: "study", Executor: mock, ExecuteGates: true}
	st, err := runner.Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "interactive" {
		st, err = runner.Resume(opts)
		if err != nil || st.CurrentStageID != "review" {
			t.Fatalf("expected council, got %+v %v", st, err)
		}
	}
	return opts, st
}

func reviewRequests(t *testing.T, opts runner.RunOptions) []runner.ReviewRequest {
	t.Helper()
	n, err := runner.ComputeNextAction(opts.RepoDir, opts.RunID)
	if err != nil || len(n.ReviewRequests) != 4 || n.Action != "run_parallel_review" {
		t.Fatalf("%+v %v", n, err)
	}
	return n.ReviewRequests
}

func submitCouncil(t *testing.T, opts runner.RunOptions, decision string) error {
	t.Helper()
	for _, r := range reviewRequests(t, opts) {
		v := makeVerdict(t, filepath.Join(opts.RepoDir, r.PacketPath), r.Skill, decision)
		if r.Digest != v["evidence_packet_sha256"] {
			t.Fatal("incorrect packet hash")
		}
		b, _ := json.Marshal(v)
		testFile(t, filepath.Join(opts.RepoDir, r.VerdictPath), string(b))
	}
	_, err := runner.CompleteStage(opts.RepoDir, opts.RunID, "review", "submitted")
	return err
}

func TestVerdictMatrix(t *testing.T) {
	opts, _ := councilFixture(t, "interactive", &mockExecutor{})
	reqs := reviewRequests(t, opts)
	for _, r := range reqs[1:] {
		v := makeVerdict(t, filepath.Join(opts.RepoDir, r.PacketPath), r.Skill, "PASS")
		b, _ := json.Marshal(v)
		testFile(t, filepath.Join(opts.RepoDir, r.VerdictPath), string(b))
	}
	r := reqs[0]
	path := filepath.Join(opts.RepoDir, r.VerdictPath)
	for _, variant := range []string{"partial", "malformed", "reviewer", "ticket", "spec", "commit", "packet", "duplicate", "gate", "coverage", "unexpected", "schema", "cycle"} {
		t.Run(variant, func(t *testing.T) {
			v := makeVerdict(t, filepath.Join(opts.RepoDir, r.PacketPath), r.Skill, "PASS")
			switch variant {
			case "reviewer":
				v["reviewer"].(map[string]any)["skill"] = "review-other"
			case "ticket":
				v["ticket_id"] = ticketB
			case "spec":
				v["spec_hash"] = "sha256:" + strings.Repeat("a", 64)
			case "commit":
				v["evaluated_commit_sha"] = strings.Repeat("0", 40)
			case "packet":
				v["evidence_packet_sha256"] = "sha256:" + strings.Repeat("0", 64)
			case "duplicate":
				v["verdict_id"] = "VRD-" + reqs[1].Skill + "-" + reqs[1].TicketID + "-1"
			case "gate":
				v["certance_gates"].(map[string]any)["G2_test_integrity"].(map[string]any)["status"] = "FAIL"
			case "coverage":
				v["decision_coverage"] = map[string]any{}
			case "unexpected":
				extra := path + ".extra"
				testFile(t, extra, "{}")
				defer os.Remove(extra)
			case "schema":
				delete(v, "max_cycles")
			case "cycle":
				v["cycle_index"] = 2
			}
			b, _ := json.Marshal(v)
			if variant == "malformed" {
				b = []byte("{")
			}
			if variant != "partial" {
				testFile(t, path, string(b))
			}
			if _, err := runner.CompleteStage(opts.RepoDir, "study", "review", "done"); err == nil {
				t.Fatal("invalid submission accepted")
			}
			st, err := runner.Resume(opts)
			if err != nil || st.CurrentStageID != "review" || st.StageCompletions["review"] != "" {
				t.Fatalf("invalid council advanced %+v %v", st, err)
			}
			probeRun{t, opts.RepoDir}.noPass()
		})
	}
	if err := submitCouncil(t, opts, "PASS"); err != nil {
		t.Fatal(err)
	}
	st, err := runner.Resume(opts)
	if err != nil || st.CurrentStageID != "expert" {
		t.Fatalf("valid council failed: %+v %v", st, err)
	}
	if _, err = runner.Approve(opts.RepoDir, "study", "expert", "fixture", ""); err != nil {
		t.Fatal(err)
	}
	st, err = runner.Resume(opts)
	if err != nil || st.Status != "COMPLETED" {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err = runner.VerifyAuditChain(opts.RepoDir, "study"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(runner.RunDir(opts.RepoDir, "study"), "audit.jsonl"))
	if err != nil || strings.Count(string(data), "REVIEW_COUNCIL_PASSED") != 1 {
		t.Fatal("council pass must be recorded once")
	}
}

func TestReviewStaleAfterSubmission(t *testing.T) {
	for _, after := range []bool{false, true} {
		opts, _ := councilFixture(t, "interactive", &mockExecutor{})
		if err := submitCouncil(t, opts, "PASS"); err != nil {
			t.Fatal(err)
		}
		if after {
			st, err := runner.Resume(opts)
			if err != nil || st.CurrentStageID != "expert" {
				t.Fatalf("%+v %v", st, err)
			}
			if _, err = runner.Approve(opts.RepoDir, "study", "expert", "fixture", ""); err != nil {
				t.Fatal(err)
			}
		}
		gitTest(t, opts.RepoDir, "commit", "--allow-empty", "-qm", "edited")
		st, err := runner.Resume(opts)
		if err != nil || st.CurrentStageID != "review" || st.Reviews["review"].Cycle != 2 || st.Approvals["expert"].Approver != "" {
			t.Fatalf("stale review advanced: %+v %v", st, err)
		}
		if !after {
			probeRun{t, opts.RepoDir}.noPass()
		}
		if _, err = runner.CompleteStage(opts.RepoDir, "study", "review", "done"); err == nil {
			t.Fatal("accepted old cycle")
		}
	}
}

func TestReviewOutcomes(t *testing.T) {
	mock := &mockExecutor{}
	opts, st := councilFixture(t, "exec", mock)
	if st.Status != "WAITING_HITL" || st.CurrentStageID != "review" || mock.outputs != 0 {
		t.Fatalf("empty adapter verdict passed: %+v", st)
	}
	probeRun{t, opts.RepoDir}.noPass()
	for _, v := range []string{"BLOCK", "CHALLENGE", "PASS"} {
		mock = &mockExecutor{reviewer: fixtureReviewer(t, v)}
		opts, st = councilFixture(t, "interactive", mock)
		err := submitCouncil(t, opts, v)
		switch v {
		case "BLOCK":
			if err == nil {
				t.Fatal("block accepted")
			}
			st, err = runner.Resume(opts)
			if err != nil || st.Status != "FAILED" {
				t.Fatalf("%+v %v", st, err)
			}
		case "CHALLENGE":
			if err != nil {
				t.Fatal(err)
			}
			st, err = runner.Resume(opts)
			if err != nil || st.CurrentStageID != "review" || st.Frontiers["batch"].Items[ticketA].Attempt != 2 {
				t.Fatalf("retry: %+v %v", st, err)
			}
			if err = submitCouncil(t, opts, v); err != nil {
				t.Fatal(err)
			}
			st, err = runner.Resume(opts)
			if err == nil || st.Status != "FAILED" {
				t.Fatalf("retry bound: %+v %v", st, err)
			}
		case "PASS":
			opts, st = councilFixture(t, "exec", mock)
			if st.CurrentStageID != "expert" || len(mock.skillCalls) != 4 {
				t.Fatalf("expected 4 decisions: %+v", st)
			}
			if _, err = runner.Approve(opts.RepoDir, "study", "expert", "fixture", ""); err != nil {
				t.Fatal(err)
			}
			st, err = runner.Resume(opts)
			if err != nil || st.Status != "COMPLETED" || mock.outputs != 1 {
				t.Fatalf("%+v %v", st, err)
			}
			continue
		}
		probeRun{t, opts.RepoDir}.noPass()
	}
}

func TestReviewRevalidatesBytes(t *testing.T) {
	opts, _ := councilFixture(t, "interactive", &mockExecutor{})
	req := reviewRequests(t, opts)[0]
	if err := submitCouncil(t, opts, "PASS"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(opts.RepoDir, req.VerdictPath)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	testFile(t, path, string(raw)+"\n")
	st, err := runner.Resume(opts)
	if err != nil || st.CurrentStageID != "review" || st.StageCompletions["review"] != "" {
		t.Fatalf("edited verdict advanced the run: %+v %v", st, err)
	}
	probeRun{t, opts.RepoDir}.noPass()
}

func TestEndToEndPipelineRecovery(t *testing.T) {
	for _, mode := range []string{"exec", "interactive"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			steps := strings.Replace(interactiveSteps(0), "echo executed >> marker && exit 0", "check", 1) + `        on_fail:
          retry_target: build
          max_retries: 1
` + probeReview + `  - id: expert
    kind: human_approval
`
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+steps)
			for _, id := range []string{ticketA, ticketB} {
				deps := "[]"
				if id == ticketB {
					deps = `[{"type":"waits-for","target_id":"tkt-0001"}]`
				}
				testFile(t, filepath.Join(root, ".trellis/tickets", id+".json"), fmt.Sprintf(`{"id":%q,"spec_hash":"sha256:%s","decision_ids":["DEC-001"],"dependencies":%s}`, id, strings.Repeat("b", 64), deps))
			}
			seedReviewTarget(t, root)
			mock := &mockExecutor{failGateOn: 1, reviewer: fixtureReviewer(t, "PASS")}
			opts := runner.RunOptions{RepoDir: root, RecipePath: "study.yaml", Mode: mode, RunID: "study", Executor: mock}
			st, err := runner.Start(opts)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "interactive" {
				for _, id := range []string{ticketA, ticketA, ticketB} {
					w := oneWork(t, root, st.RunID)
					if w.TicketID != id {
						t.Fatalf("wrong ticket %s", w.TicketID)
					}
					sendResult(t, root, st, w)
					st, err = runner.Resume(opts)
					if err != nil {
						t.Fatal(err)
					}
				}
				n, err := runner.ComputeNextAction(root, st.RunID)
				if err != nil || len(n.ReviewRequests) != 2 {
					t.Fatalf("review requests: %+v %v", n, err)
				}
				for i, r := range n.ReviewRequests {
					v := makeVerdict(t, filepath.Join(root, r.PacketPath), r.Skill, "PASS")
					b, _ := json.Marshal(v)
					testFile(t, filepath.Join(root, r.VerdictPath), string(b))
					if _, err = runner.CompleteStage(root, st.RunID, "review", ""); (err == nil) != (i == 1) {
						t.Fatalf("review after %d verdicts: %v", i+1, err)
					}
				}
				st, err = runner.Resume(opts)
			}
			if err != nil || st.CurrentStageID != "expert" || st.Status != "WAITING_HITL" || st.Frontiers["batch"].Items[ticketA].Attempt != 2 || mock.gateCalls != 3 || mock.outputs != 0 {
				t.Fatalf("recovery: %+v %v", st, err)
			}
			if _, err := runner.VerifyAuditChain(root, st.RunID); err != nil {
				t.Fatal(err)
			}
		})
	}
}
