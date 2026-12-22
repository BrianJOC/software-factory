package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/runner"
)

type mockExecutor struct {
	reviewer   func(runner.DispatchRequest) string
	outputs    int
	partial    bool
	skillCalls []string
	gateCalls  int
	failGateOn int
	inconclOn  int
}

func (m *mockExecutor) RunSkill(req runner.DispatchRequest, spec runner.CommandSpec) (int, string, error) {
	m.skillCalls = append(m.skillCalls, req.SkillName+":"+spec.Binary)
	if req.OutputFile != "" && m.reviewer != nil {
		return 0, m.reviewer(req), nil
	}
	if req.SkillName == "verify-runtime" {
		_, fields, _ := strings.Cut(req.Prompt, "Include these fields in each receipt: ")
		var receipt map[string]any
		if err := json.Unmarshal([]byte(fields), &receipt); err != nil {
			return 2, "", err
		}
		receipt["gate_id"] = "G3_behavioral_evidence"
		receipt["status"] = "VERIFIED"
		receipt["observation"] = "fixture runtime completed"
		head, _ := exec.Command("git", "-C", req.RepoDir, "rev-parse", "HEAD").Output()
		receipt["commit_sha"] = strings.TrimSpace(string(head))
		b, err := json.Marshal(receipt)
		return 0, string(b), err
	}
	return 0, "ok", nil
}

func (m *mockExecutor) RunGate(repoDir, command string) (int, string, error) {
	m.gateCalls++
	if m.inconclOn > 0 && m.gateCalls == m.inconclOn {
		return 2, "flaky sensor inconclusive", nil
	}
	if m.failGateOn > 0 && m.gateCalls == m.failGateOn {
		return 1, "gate failed once", nil
	}
	if strings.Contains(command, "--out .trellis/tmp/") {
		dec := json.NewDecoder(strings.NewReader(nativeFixture(repoDir, "tr-0001", "")))
		var raw [4]json.RawMessage
		for i := range raw {
			if err := dec.Decode(&raw[i]); err != nil {
				return 2, "", err
			}
		}
		if strings.Contains(command, "verify-gate provenance ") {
			return 0, string(raw[0]) + "\n" + string(raw[1]), nil
		}
		return 0, string(raw[3]), nil
	}
	if strings.Contains(command, "verify-gate tier3 ") && !m.partial {
		id := "tr-0001"
		if strings.Contains(command, "tkt-hitl.md") {
			id = "tkt-hitl"
		}
		if strings.Contains(command, "tr-0002.md") {
			id = "tr-0002"
		}
		return 0, nativeFixture(repoDir, id, ""), nil
	}
	if m.partial && strings.Contains(command, "verify-gate tier3 ") {
		receipts := `{"gate_id":"G2_test_integrity","status":"VERIFIED"}
{"gate_id":"G5_blast_radius","status":"VERIFIED"}`
		return 0, receipts, nil
	}
	return 0, "verified", nil
}

func (m *mockExecutor) RunSafeOutput(repoDir, stageID, sopsEnvFile string) (int, string, error) {
	m.outputs++
	return 0, "pr created", nil
}

func seedRunnerWorkspace(t *testing.T) string {
	t.Helper()
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()

	// Copy .trellis/model-routing.yaml and recipes
	copyFile := func(srcRel, dstRel string) {
		raw, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(srcRel)))
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(tmp, filepath.FromSlash(dstRel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	copyFile(".trellis/model-routing.yaml", ".trellis/model-routing.yaml")
	copyFile(".trellis/recipes/tier-1-direct.recipe.yaml", ".trellis/recipes/tier-1-direct.recipe.yaml")
	copyFile(".trellis/recipes/tier-3-heavy.recipe.yaml", ".trellis/recipes/tier-3-heavy.recipe.yaml")

	// Seed handoff with spec_hash + 2 tickets (1 AFK, 1 HITL blocked by AFK)
	handoff := `schema_version: "1.0.0"
handoff_id: "HND-2026-0001"
specification:
  spec_hash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
`
	if err := os.MkdirAll(filepath.Join(tmp, ".trellis/handoffs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".trellis/handoffs/HND-2026-0001.yaml"), []byte(handoff), 0o644); err != nil {
		t.Fatal(err)
	}

	t1 := `---
id: "tr-0001"
parent_handoff_id: "HND-2026-0001"
spec_hash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
decision_ids: ["DEC-001"]
execution_mode: "AFK"
status: "open"
dependencies: []
---
Slice 1
`
	t2 := `---
id: "tr-0002"
parent_handoff_id: "HND-2026-0001"
spec_hash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
decision_ids: ["DEC-001"]
execution_mode: "HITL"
status: "open"
dependencies:
  - target_id: "tr-0001"
    type: "blocks"
---
Slice 2
`
	if err := os.MkdirAll(filepath.Join(tmp, ".trellis/tickets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".trellis/tickets/tr-0001.md"), []byte(t1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".trellis/tickets/tr-0002.md"), []byte(t2), 0o644); err != nil {
		t.Fatal(err)
	}
	return tmp
}

func TestTier3FullLifecycleWithHITLPausesAndAuditChain(t *testing.T) {
	t.Setenv("TRELLIS_SLICE_HEAD", "")
	t.Setenv("TRELLIS_SLICE_BASE", strings.Repeat("1", 40))
	tmp := seedRunnerWorkspace(t)
	seedReviewTarget(t, tmp)
	mock := &mockExecutor{reviewer: fixtureReviewer(t, "PASS")}

	// Start Tier 3 in exec mode: should run intake then pause at handoff_approval
	st, err := runner.Start(runner.RunOptions{
		RepoDir:    tmp,
		RecipePath: ".trellis/recipes/tier-3-heavy.recipe.yaml",
		RunID:      "tier3-test-1",
		Mode:       runner.ModeExec,
		Executor:   mock,
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if st.Status != runner.StatusWaitingHITL || st.CurrentStageID != "handoff_approval" {
		t.Fatalf("expected WAITING_HITL at handoff_approval, got %+v", st)
	}
	na, err := runner.ComputeNextAction(tmp, "tier3-test-1")
	if err != nil || na.Action != "human_approval" || na.StageID != "handoff_approval" {
		t.Fatalf("expected next action human_approval at handoff_approval, got %+v err=%v", na, err)
	}
	// Agent cannot bypass human_approval using complete-stage
	if _, err := runner.CompleteStage(tmp, "tier3-test-1", "handoff_approval", "agent tried"); err == nil || !strings.Contains(err.Error(), "HITL GUARD VIOLATION") {
		t.Fatalf("expected HITL GUARD VIOLATION on complete-stage for human_approval, got %v", err)
	}

	// Approve handoff_approval -> freezes spec_hash -> resume -> pauses at architecture_approval
	if _, err := runner.Approve(tmp, "tier3-test-1", "handoff_approval", "alice@dev", "handoff ok"); err != nil {
		t.Fatalf("approve handoff_approval: %v", err)
	}
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "tier3-test-1", Executor: mock})
	if err != nil {
		t.Fatalf("resume 1: %v", err)
	}
	if st.Status != runner.StatusWaitingHITL || st.CurrentStageID != "architecture_approval" {
		t.Fatalf("expected WAITING_HITL at architecture_approval, got %+v", st)
	}
	if st.FrozenSpecHash == "" {
		t.Fatalf("expected frozen_spec_hash after approval")
	}

	// Approve architecture_approval -> resume -> runs slice_graph, implement_slices, full_review_council -> pauses at expert_merge_gate
	if _, err := runner.Approve(tmp, "tier3-test-1", "architecture_approval", "bob@dev", "ADR approved"); err != nil {
		t.Fatalf("approve architecture_approval: %v", err)
	}
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "tier3-test-1", Executor: mock})
	if err != nil {
		t.Fatalf("resume 2: %v", err)
	}
	if st.Status != "WAITING_HITL" || st.CurrentStageID != "implement_slices" || st.TicketStates["tr-0001"] != "closed" || st.TicketStates["tr-0002"] == "closed" {
		t.Fatalf("expected newly ready human ticket %+v", st)
	}
	if _, err = runner.Approve(tmp, st.RunID, "ticket:tr-0002", "bob@dev", "proceed"); err != nil {
		t.Fatal(err)
	}
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: st.RunID, Executor: mock})
	if err != nil || st.TicketStates["tr-0002"] != "closed" {
		t.Fatalf("second wave: %+v %v", st, err)
	}
	if st.Status != runner.StatusWaitingHITL || st.CurrentStageID != "expert_merge_gate" {
		t.Fatalf("expected WAITING_HITL at expert_merge_gate, got %+v", st)
	}

	if mock.outputs != 1 {
		t.Fatal("draft output must precede expert review")
	}
	if _, err := runner.Approve(tmp, "tier3-test-1", "expert_merge_gate", "sec@dev", "Explainability bar verified"); err == nil {
		t.Fatal("a local name cannot approve a pull request")
	}
	prHost(t, tmp)
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "tier3-test-1", Executor: mock, PRNumber: 42})
	if err != nil {
		t.Fatalf("approve expert_merge_gate: %v", err)
	}
	if st.Status != runner.StatusCompleted || st.PullRequest == nil || st.PullRequest.Number != 42 || mock.outputs != 1 {
		t.Fatalf("missing verified PR %+v", st)
	}
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "tier3-test-1", Executor: mock})
	if err != nil {
		t.Fatalf("resume 3: %v", err)
	}
	if st.Status != runner.StatusCompleted {
		t.Fatalf("expected COMPLETED, got %+v", st)
	}

	// Verify 16-char SHA-256 hash-chained audit log
	count, err := runner.VerifyAuditChain(tmp, "tier3-test-1")
	if err != nil || count < 10 {
		t.Fatalf("expected valid audit chain with >=10 entries, got count=%d err=%v", count, err)
	}

	// Tamper with audit.jsonl and verify detection fails closed
	auditPath := filepath.Join(runner.RunDir(tmp, "tier3-test-1"), "audit.jsonl")
	raw, _ := os.ReadFile(auditPath)
	tampered := strings.Replace(string(raw), "RUN_STARTED", "RUN_TAMPERED", 1)
	if err := os.WriteFile(auditPath, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.VerifyAuditChain(tmp, "tier3-test-1"); err == nil {
		t.Fatalf("expected tampered audit.jsonl to fail VerifyAuditChain")
	}
}

func TestGateRetryAndInconclusiveStop(t *testing.T) {
	tmp := seedRunnerWorkspace(t)

	seedReviewTarget(t, tmp)
	gitTest(t, tmp, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitTest(t, tmp, "commit", "-qm", "change", "--allow-empty")
	t.Setenv("TRELLIS_SLICE_HEAD", "")
	t.Setenv("TRELLIS_SLICE_BASE", gitTest(t, tmp, "rev-parse", "origin/main"))
	// Fail verify_diff once -> retries implement -> succeeds on 2nd pass
	retryMock := &mockExecutor{failGateOn: 1}
	st, err := runner.Start(runner.RunOptions{
		RepoDir:    tmp,
		RecipePath: ".trellis/recipes/tier-1-direct.recipe.yaml",
		RunID:      "tier1-retry",
		Mode:       runner.ModeExec,
		Executor:   retryMock,
	})
	if err != nil {
		t.Fatalf("expected retry to recover, got err: %v", err)
	}
	if st.Status != runner.StatusCompleted || st.RetryCounts["verify_diff"] != 1 {
		t.Fatalf("expected COMPLETED with 1 retry on verify_diff, got %+v", st)
	}

	// INCONCLUSIVE (exit 2) must halt immediately in WAITING_HITL
	incMock := &mockExecutor{inconclOn: 1}
	st2, err := runner.Start(runner.RunOptions{
		RepoDir:    tmp,
		RecipePath: ".trellis/recipes/tier-1-direct.recipe.yaml",
		RunID:      "tier1-inconclusive",
		Mode:       runner.ModeExec,
		Executor:   incMock,
	})
	if err != nil {
		t.Fatalf("unexpected error on inconclusive pause: %v", err)
	}
	if st2.Status != runner.StatusWaitingHITL || !strings.Contains(st2.LastMessage, "INCONCLUSIVE != PASS") {
		t.Fatalf("expected WAITING_HITL with INCONCLUSIVE message, got %+v", st2)
	}
}

func TestReadyFrontierRespectsBlockingEdgesAndHITL(t *testing.T) {
	tmp := seedRunnerWorkspace(t)
	ticketsDir := filepath.Join(tmp, ".trellis/tickets")

	f1, err := runner.ComputeReadyFrontier(ticketsDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(f1.ReadyAFK) != 1 || f1.ReadyAFK[0].ID != "tr-0001" || len(f1.Blocked) != 1 {
		t.Fatalf("unexpected initial frontier: %+v", f1)
	}

	// After tr-0001 closes, tr-0002 (HITL) unblocks into ReadyHITL
	f2, err := runner.ComputeReadyFrontier(ticketsDir, map[string]string{"tr-0001": "closed"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f2.ReadyHITL) != 1 || f2.ReadyHITL[0].ID != "tr-0002" {
		t.Fatalf("expected tr-0002 in ReadyHITL after tr-0001 closed, got %+v", f2)
	}
}

func TestInteractiveModeUsesCompleteStageAndBlocksOnHITL(t *testing.T) {
	tmp := seedRunnerWorkspace(t)
	st, err := runner.Start(runner.RunOptions{
		RepoDir:    tmp,
		RecipePath: ".trellis/recipes/tier-3-heavy.recipe.yaml",
		RunID:      "interactive-1",
		Mode:       runner.ModeInteractive,
		Fresh:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != runner.StatusWaitingHITL || st.CurrentStageID != "intake" {
		t.Fatalf("expected interactive pause at intake, got %+v", st)
	}
	na, err := runner.ComputeNextAction(tmp, "interactive-1")
	if err != nil || na.Action != "run_skill" || na.CompleteCommand == "" || na.ApproveCommand != "" {
		t.Fatalf("expected run_skill with complete_command only, got %+v err=%v", na, err)
	}
	if _, err := runner.CompleteStage(tmp, "interactive-1", "intake", "handoff written"); err != nil {
		t.Fatalf("CompleteStage on agent_skill failed: %v", err)
	}
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "interactive-1"})
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != runner.StatusWaitingHITL || st.CurrentStageID != "handoff_approval" {
		t.Fatalf("expected pause at handoff_approval, got %+v", st)
	}
	na2, err := runner.ComputeNextAction(tmp, "interactive-1")
	if err != nil || na2.Action != "human_approval" || na2.ApproveCommand == "" || na2.CompleteCommand != "" {
		t.Fatalf("expected human_approval with approve_command only, got %+v err=%v", na2, err)
	}
}

func TestBackendCommandAdapters(t *testing.T) {
	backends := []struct {
		backend string
		wantBin string
		wantArg string
	}{
		{"claude-code", "claude", "--bare"},
		{"codex-cli", "codex", "read-only"},
		{"hermes", "hermes", "-s"},
		{"agy", "agy", "--approval-mode=plan"},
		{"cursor-cli", "cursor-agent", "--output-format"},
	}
	for _, tc := range backends {
		spec, err := runner.BuildBackendCommand(runner.DispatchRequest{
			SkillName:             "review-skeptic",
			SkillPath:             "skills/review-skeptic/SKILL.md",
			RoleName:              "adversarial_reviewer",
			StripBuilderReasoning: true,
			OutputSchema:          "schemas/verdict.schema.json",
			Role: runner.RoleConfig{
				Backend:   tc.backend,
				Model:     "test-model",
				Isolation: "read_only_ephemeral_fresh_context",
			},
		})
		if err != nil {
			t.Fatalf("backend %s failed: %v", tc.backend, err)
		}
		if spec.Binary != tc.wantBin || !strings.Contains(strings.Join(spec.Args, " "), tc.wantArg) {
			t.Errorf("backend %s got %+v, want binary=%s arg containing %q", tc.backend, spec, tc.wantBin, tc.wantArg)
		}
	}
}

func TestAutoResolveEmbeddedRecipeAndFastForwardArtifacts(t *testing.T) {
	// Target repo with ZERO .trellis/recipes/ and ZERO .trellis/model-routing.yaml
	tmp := t.TempDir()
	handoff := `schema_version: "1.0.0"
handoff_id: "HND-2026-0099"
effort_sizing:
  tier: "tier-2-standard"
specification:
  spec_path: "docs/specs/spec.md"
  spec_hash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
handoff_contract:
  next_recipe: ".trellis/recipes/tier-2-standard.recipe.yaml"
`
	if err := os.MkdirAll(filepath.Join(tmp, ".trellis/handoffs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmp, "docs/specs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".trellis/handoffs/handoff.yaml"), []byte(handoff), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "docs/specs/spec.md"), []byte("# Approved Spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Bare Start (empty RecipePath) auto-resolves tier-2-standard from embedded FS
	// AND fast-forwards past intake + spec_authoring straight to spec_approval_gate!
	st, err := runner.Start(runner.RunOptions{
		RepoDir: tmp,
		RunID:   "auto-1",
		Mode:    runner.ModeInteractive,
	})
	if err != nil {
		t.Fatalf("bare Start failed: %v", err)
	}
	if st.RecipeID != "tier-2-standard" {
		t.Fatalf("expected auto-resolved recipe tier-2-standard, got %q", st.RecipeID)
	}
	if st.Status != runner.StatusWaitingHITL || st.CurrentStageID != "spec_approval_gate" {
		t.Fatalf("expected fast-forward directly to spec_approval_gate, got status=%s stage=%s completed=%v",
			st.Status, st.CurrentStageID, st.CompletedStages)
	}
	if len(st.CompletedStages) != 2 || st.CompletedStages[0] != "intake" || st.CompletedStages[1] != "spec_authoring" {
		t.Fatalf("expected intake & spec_authoring fast-forwarded, got %v", st.CompletedStages)
	}

	// Verify audit chain stays cryptographically valid across PRE_EXISTING_ARTIFACT entries
	if _, err := runner.VerifyAuditChain(tmp, "auto-1"); err != nil {
		t.Fatalf("audit chain invalid after fast-forward: %v", err)
	}

	// Short recipe name also resolves from embedded FS without full path
	st2, err := runner.Start(runner.RunOptions{
		RepoDir:    tmp,
		RecipePath: "infra-change",
		RunID:      "short-1",
		Mode:       runner.ModeInteractive,
		Fresh:      true,
	})
	if err != nil || st2.RecipeID != "infra-change" || st2.CurrentStageID != "intake" {
		t.Fatalf("expected short recipe infra-change fresh start at intake, got %+v err=%v", st2, err)
	}
}

func TestTier2StandardIncludesSkepticAndRespectsHITL(t *testing.T) {
	tmp := t.TempDir()
	handoff := `schema_version: "1.0.0"
handoff_id: "HND-2026-0100"
effort_sizing:
  tier: "tier-2-standard"
specification:
  spec_path: "docs/specs/spec.md"
  spec_hash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
handoff_contract:
  next_recipe: ".trellis/recipes/tier-2-standard.recipe.yaml"
`
	hitlTicket := `---
id: "tkt-hitl"
parent_handoff_id: "HND-2026-0100"
spec_hash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
decision_ids: ["DEC-001"]
status: "open"
execution_mode: "HITL"
priority: 1
dependencies: []
---
# HITL protected path change
`
	for _, dir := range []string{".trellis/handoffs", ".trellis/tickets", "docs/specs"} {
		if err := os.MkdirAll(filepath.Join(tmp, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, ".trellis/handoffs/handoff.yaml"), []byte(handoff), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "docs/specs/spec.md"), []byte("# Spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".trellis/tickets/tkt-hitl.md"), []byte(hitlTicket), 0o644); err != nil {
		t.Fatal(err)
	}

	seedReviewTarget(t, tmp)
	gitTest(t, tmp, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitTest(t, tmp, "commit", "-qm", "tier two change", "--allow-empty")
	t.Setenv("TRELLIS_SLICE_HEAD", "")
	t.Setenv("TRELLIS_SLICE_BASE", gitTest(t, tmp, "rev-parse", "origin/main"))
	st, err := runner.Start(runner.RunOptions{
		RepoDir: tmp,
		RunID:   "t2-skeptic",
		Mode:    runner.ModeInteractive,
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if st.CurrentStageID != "spec_approval_gate" {
		t.Fatalf("expected spec_approval_gate, got %s", st.CurrentStageID)
	}
	if _, err := runner.Approve(tmp, "t2-skeptic", "spec_approval_gate", "reviewer", "ok"); err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "t2-skeptic", Mode: runner.ModeInteractive, Executor: &mockExecutor{}})
	if err != nil || st.CurrentStageID != "slice_graph" {
		t.Fatalf("expected slice_graph, got %+v err=%v", st, err)
	}
	if _, err := runner.CompleteStage(tmp, "t2-skeptic", "slice_graph", "sliced"); err != nil {
		t.Fatalf("CompleteStage slice_graph failed: %v", err)
	}
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "t2-skeptic", Mode: runner.ModeInteractive, Executor: &mockExecutor{}})
	if err != nil || st.CurrentStageID != "build_frontier" {
		t.Fatalf("expected build_frontier, got %+v err=%v", st, err)
	}
	nextFrontier, err := runner.ComputeNextAction(tmp, "t2-skeptic")
	if err != nil {
		t.Fatalf("ComputeNextAction build_frontier failed: %v", err)
	}
	if len(nextFrontier.ReadyHITLTickets) != 1 || nextFrontier.ReadyHITLTickets[0] != "tkt-hitl" {
		t.Fatalf("expected build_frontier to surface HITL ticket tkt-hitl, got %+v", nextFrontier)
	}
	if _, err := runner.CompleteStage(tmp, "t2-skeptic", "build_frontier", "built"); err == nil {
		t.Fatal("unapproved batch accepted")
	} else if !strings.Contains(err.Error(), "admitted ticket") {
		t.Fatalf("CompleteStage build_frontier failed: %v", err)
	}
	// With respect_execution_mode: true, unapproved HITL ticket keeps build_frontier paused
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "t2-skeptic", Mode: runner.ModeInteractive, Executor: &mockExecutor{}})
	if err != nil || st.CurrentStageID != "build_frontier" || st.Status != runner.StatusWaitingHITL {
		t.Fatalf("expected build_frontier to remain paused on unapproved HITL ticket, got %+v err=%v", st, err)
	}
	if _, err := runner.Approve(tmp, "t2-skeptic", "ticket:tkt-hitl", "reviewer", "ok"); err != nil {
		t.Fatalf("Approve ticket:tkt-hitl failed: %v", err)
	}
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "t2-skeptic", Mode: runner.ModeInteractive, Executor: &mockExecutor{}})
	if err != nil || st.CurrentStageID != "build_frontier" || len(st.TicketStates) != 0 {
		t.Fatalf("approval alone advanced the ticket: %+v %v", st, err)
	}
	for _, step := range []string{"code", "runtime_proof"} {
		w := oneWork(t, tmp, st.RunID)
		if w.StepID != step {
			t.Fatalf("expected %s, got %+v", step, w)
		}
		if step == "runtime_proof" {
			gardenCLI{t, tmp}.observedResult(st, w, "", gitTest(t, tmp, "rev-parse", "HEAD"), "fixture ticket passed")
			if _, err = runner.ReportStage(tmp, st.RunID, st.CurrentStageID, "", runner.StepReport{TicketID: w.TicketID, StepID: w.StepID, Attempt: w.Attempt}); err != nil {
				t.Fatal(err)
			}
		} else {
			sendResult(t, tmp, st, w)
		}
		st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: st.RunID, Executor: &mockExecutor{}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err != nil || st.CurrentStageID != "review_council" {
		t.Fatalf("expected review_council after approving ticket:tkt-hitl, got %+v err=%v", st, err)
	}
	nextReview, err := runner.ComputeNextAction(tmp, "t2-skeptic")
	if err != nil {
		t.Fatalf("ComputeNextAction review_council failed: %v", err)
	}
	want := []string{"review-skeptic", "review-principles", "review-north-star"}
	if len(nextReview.Skills) != len(want) {
		t.Fatalf("expected review_council skills %v, got %v", want, nextReview.Skills)
	}
	for i := range want {
		if nextReview.Skills[i] != want[i] {
			t.Fatalf("expected skill[%d]=%q, got %q (all=%v)", i, want[i], nextReview.Skills[i], nextReview.Skills)
		}
	}
}

func nativeFixture(root, id, fault string) string {
	return nativeCheckoutFixture(root, root, id, fault)
}

func nativeCheckoutFixture(root, checkout, id, fault string) string {
	hash := func(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }
	ticket, _ := os.ReadFile(filepath.Join(root, ".trellis/tickets", id+".md"))
	handoff, _ := os.ReadFile(filepath.Join(root, ".trellis/handoffs/HND-2026-0001.yaml"))
	if id == "tkt-hitl" {
		handoff, _ = os.ReadFile(filepath.Join(root, ".trellis/handoffs/handoff.yaml"))
	}
	base, head := os.Getenv("TRELLIS_SLICE_BASE"), os.Getenv("TRELLIS_SLICE_HEAD")
	if base == "" {
		base = strings.Repeat("1", 40)
	}
	if head == "" {
		rev, _ := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
		head = strings.TrimSpace(string(rev))
	}
	if fault == "head" {
		head = strings.Repeat("4", 40)
	}
	if fault == "base" {
		base = strings.Repeat("5", 40)
	}
	var lines []string
	for _, check := range []string{"provenance", "diff-integrity", "contract-check", "blast-radius"} {
		if check == fault {
			continue
		}
		r := struct {
			Schema  string            `json:"schema_version"`
			ID      string            `json:"receipt_id"`
			Check   string            `json:"check"`
			Head    string            `json:"commit_sha"`
			Base    string            `json:"base_sha"`
			Status  string            `json:"overall_status"`
			Exit    int               `json:"exit_code"`
			Details map[string]string `json:"details"`
			Digest  string            `json:"receipt_sha256"`
		}{"1.0.0", "fixture-" + check, check, head, base, "VERIFIED", 0, map[string]string{}, ""}
		if check == "provenance" {
			worktree := checkout
			if root == checkout {
				worktree = ""
			}
			verified, err := runner.InspectCheckout(root, worktree)
			if err != nil {
				panic(fmt.Sprintf("invalid native checkout fixture: %v", err))
			}
			r.Details = map[string]string{"checkout_sha256": verified.Identity, "ticket_id": id, "spec_hash": hash([]byte("test")), "ticket_sha256": hash(ticket), "handoff_sha256": hash(handoff), "handoff_id": "HND-2026-0001"}
			if fault == "ticket_sha256" || fault == "handoff_sha256" || fault == "checkout_sha256" {
				r.Details[fault] = hash(nil)
			}
		}
		if check == "blast-radius" {
			r.Details["ticket_id"] = id
			if fault == "scope-ticket" {
				r.Details["ticket_id"] = "tr-other"
			}
		}
		if fault == "mixed" && check == "blast-radius" {
			r.Head = strings.Repeat("6", 40)
		}
		b, _ := json.Marshal(r)
		r.Digest = hash(b)
		if check == "diff-integrity" {
			switch fault {
			case "digest":
				r.Digest = hash(nil)
			case "payload":
				r.Details["extra"] = "altered"
			case "substitute":
				lines = append(lines, `{"gate_id":"G2_test_integrity","status":"VERIFIED"}`)
				continue
			}
		}
		b, _ = json.MarshalIndent(r, "", "  ")
		lines = append(lines, string(b))
	}
	return strings.Join(lines, "\n")
}

func TestTier3NativeReceiptStream(t *testing.T) {
	for fault, reason := range map[string]string{
		"": "", "digest": "receipt digest", "payload": "receipt digest", "mixed": "inconsistent gate revisions", "head": "assigned head", "base": "assigned base", "substitute": "native receipt", "scope-ticket": "scope ticket",
		"provenance": "missing gate results [G1_provenance]", "contract-check": "missing gate results [G4_contract_check]",
		"diff-integrity": "missing gate results [G2_test_integrity]", "blast-radius": "missing gate results [G5_blast_radius]",
		"ticket_sha256": "provenance differs", "handoff_sha256": "handoff differs", "checkout_sha256": "physical checkout",
	} {
		t.Run("case-"+fault, func(t *testing.T) {
			t.Setenv("TRELLIS_SLICE_BASE", strings.Repeat("1", 40))
			root := seedRunnerWorkspace(t)
			steps := strings.Replace(probeGate(0, true), "echo executed >> marker && exit 0", "cat receipts", 1)
			steps += "        required_gates: [\"G1_provenance\", \"G2_test_integrity\", \"G4_contract_check\", \"G5_blast_radius\"]\n"
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+steps)
			testFile(t, filepath.Join(root, ".gitignore"), "/receipts\n")
			gitTest(t, root, "init", "-q")
			gitTest(t, root, "add", ".")
			gitTest(t, root, "commit", "-qm", "candidate")
			t.Setenv("TRELLIS_SLICE_HEAD", gitTest(t, root, "rev-parse", "HEAD"))
			testFile(t, filepath.Join(root, "receipts"), nativeFixture(root, "tr-0001", fault))
			st, err := runner.Start(runner.RunOptions{RepoDir: root, RunID: "study", Mode: "exec", RecipePath: "study.yaml"})
			closed := st.TicketStates["tr-0001"] == "closed"
			if err != nil || closed != (fault == "") || st.Status != "WAITING_HITL" || !strings.Contains(st.LastMessage, reason) {
				t.Fatalf("expected %q closed=%v err=%v %s", reason, closed, err, st.LastMessage)
			}
		})
	}
}

// Supply a captured receipt stream at the executor boundary. The assignment
// uses real linked Git worktrees and the coordinator's ticket and handoff.
type capturedTier3 struct {
	mockExecutor
	stream        string
	duringRuntime func()
}

func (e *capturedTier3) RunSkill(req runner.DispatchRequest, spec runner.CommandSpec) (int, string, error) {
	if req.SkillName == "verify-runtime" && e.duringRuntime != nil {
		e.duringRuntime()
	}
	return e.mockExecutor.RunSkill(req, spec)
}

func (e *capturedTier3) RunGate(dir, command string) (int, string, error) {
	e.gateCalls++
	return 0, e.stream, nil
}

func TestTier3NativePinnedInputs(t *testing.T) {
	for _, tc := range []struct{ name, reason string }{
		{"control", ""},
		{"symbolic-base", "base"},
		{"same-revision", "base"},
		{"substitute-all", "native receipt"},
		{"before-gate-head", "head"},
		{"omit-provenance", "missing native requirement g1_provenance"},
		{"before-runtime-dirty", "checkout"},
		{"control-single", ""},
		{"before-gate-head-single", "head"},
		{"before-runtime-dirty-single", "checkout"},
		{"before-runtime-head-single", "head"},
		{"after-runtime-head-single", "head"},
		{"after-runtime-dirty-single", "checkout"},
		{"before-runtime-assume-unchanged-single", "checkout"},
		{"before-runtime-literal-single", "checkout"},
		{"before-runtime-alias", "checkout"},
		{"after-runtime-alias", "checkout"},
		{"before-runtime-replacement", "checkout"},
		{"after-runtime-replacement", "checkout"},
		{"before-runtime-index-single", "checkout"},
		{"after-runtime-skip-worktree-single", "checkout"},
		{"after-runtime-submodule-single", "checkout"},
		{"after-runtime-deinit-single", "checkout"},
		{"before-runtime-deinit-single", "checkout"},
		{"before-runtime-switch-single", "worktree"},
		{"custom-switch-single", ""},
		{"before-runtime-parent-single", "checkout"},
		{"after-runtime-parent-single", "checkout"},
		{"exec-dirty-single", "checkout"},
		{"exec-control-single", ""},
		{"before-runtime-skip-worktree", "checkout"},
		{"after-runtime-assume-unchanged", "checkout"},
		{"before-runtime-head", "head"},
		{"before-runtime-handoff", "handoff"},
		{"after-runtime-head", "head"},
		{"after-runtime-handoff", "handoff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			single := strings.HasSuffix(tc.name, "-single")
			tc.name = strings.TrimSuffix(tc.name, "-single")
			root := seedRunnerWorkspace(t)
			gitTest(t, root, "init", "-q")
			testFile(t, filepath.Join(root, "tracked.txt"), "base")
			gitTest(t, root, "add", "tracked.txt")
			gitTest(t, root, "commit", "-qm", "base")
			base := gitTest(t, root, "rev-parse", "HEAD")
			gitTest(t, root, "update-ref", "refs/remotes/origin/main", base)
			dir := filepath.Join(t.TempDir(), "ticket")
			reported := dir
			if single {
				dir, reported = root, ""
				// The fixture recipe is local input, created after the commit.
				testFile(t, filepath.Join(root, ".gitignore"), "/study.yaml\n")
				gitTest(t, root, "add", ".")
			} else {
				gitTest(t, root, "worktree", "add", "-q", "--detach", dir)
			}
			if tc.name == "after-runtime-submodule" || strings.HasSuffix(tc.name, "-deinit") {
				src := t.TempDir()
				gitTest(t, src, "init", "-q")
				testFile(t, filepath.Join(src, "tracked.txt"), "original")
				gitTest(t, src, "add", ".")
				gitTest(t, src, "commit", "-qm", "submodule input")
				gitTest(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", src, "sub")
			}
			gitTest(t, dir, "commit", "-qm", "candidate", "--allow-empty")
			head := gitTest(t, dir, "rev-parse", "HEAD")
			if strings.HasSuffix(tc.name, "-parent") {
				// The outer repository ignores this worktree and has the same HEAD.
				outer := t.TempDir()
				gitTest(t, outer, "clone", "-q", "--no-hardlinks", root, ".")
				testFile(t, filepath.Join(outer, ".git/info/exclude"), "/inner\n")
				root = filepath.Join(outer, "inner")
				gitTest(t, outer, "worktree", "add", "-q", "--detach", root, head)
				dir = root
			}
			t.Setenv("TRELLIS_SLICE_BASE", base)
			t.Setenv("TRELLIS_SLICE_HEAD", head)
			if tc.name == "same-revision" {
				t.Setenv("TRELLIS_SLICE_BASE", head)
			}
			if tc.name == "symbolic-base" {
				t.Setenv("TRELLIS_SLICE_BASE", "origin/main")
			}
			if strings.HasSuffix(tc.name, "-alias") {
				reported = filepath.Join(t.TempDir(), "linked")
				if err := os.Symlink(dir, reported); err != nil {
					t.Fatal(err)
				}
			}
			e := &capturedTier3{stream: nativeCheckoutFixture(root, dir, "tr-0001", "")}
			if tc.name == "control" || tc.name == "symbolic-base" {
				// The default branch name must resolve to a commit ID in the receipt.
				t.Setenv("TRELLIS_SLICE_BASE", "")
			}
			if tc.name == "substitute-all" || tc.name == "custom-switch" {
				// Generic producers report status only. A native command must provide the full receipts.
				e.stream = `{"gate_id":"G1_provenance","status":"VERIFIED"}
{"gate_id":"G2_test_integrity","status":"VERIFIED"}
{"gate_id":"G4_contract_check","status":"VERIFIED"}
{"gate_id":"G5_blast_radius","status":"VERIFIED"}`
			}
			command := "verify-gate tier3 --ticket $" + "{slice.path} --handoff .trellis/handoffs/handoff.yaml"
			if tc.name == "custom-switch" {
				command = "echo custom-producer"
			}
			steps := strings.Replace(interactiveSteps(0), "echo executed >> marker && exit 0", command, 1)
			steps += "        required_gates: [\"G1_provenance\", \"G2_test_integrity\", \"G4_contract_check\", \"G5_blast_radius\"]\n" +
				"      - id: runtime\n        kind: agent_skill\n        skill: verify-runtime\n        role: runtime_verifier\n        required_gates: [\"G3_behavioral_evidence\"]\n"
			if tc.name == "omit-provenance" {
				steps = strings.Replace(steps, "\"G1_provenance\", ", "", 1)
				e.stream = nativeFixture(root, "tr-0001", "provenance")
			}
			testFile(t, filepath.Join(root, "study.yaml"), probeHeader+steps)
			opts := runner.RunOptions{RepoDir: root, RunID: "study", RecipePath: "study.yaml", Mode: "interactive", Executor: e}
			if strings.HasPrefix(tc.name, "exec-") {
				opts.Mode = runner.ModeExec
				calls := 0
				e.duringRuntime = func() {
					calls++
					if tc.reason != "" {
						testFile(t, filepath.Join(dir, "during-runtime.txt"), "unexpected")
					}
				}
				st, err := runner.Start(opts)
				if err != nil || calls != 1 || e.gateCalls != 1 {
					t.Fatalf("exec runtime calls=%d gates=%d err=%v message=%s", calls, e.gateCalls, err, st.LastMessage)
				}
				item := st.Frontiers["batch"].Items["tr-0001"]
				if tc.reason == "" {
					if st.TicketStates["tr-0001"] != "closed" || item.Status != "verified" {
						t.Fatal("clean execution did not close", st.LastMessage)
					}
				} else if st.TicketStates["tr-0001"] == "closed" || item.Status != "inconclusive" || !strings.Contains(st.LastMessage, tc.reason) {
					t.Fatalf("stale execution advanced: %s %s", item.Status, st.LastMessage)
				}
				return
			}
			st, err := runner.Start(opts)
			if err != nil {
				t.Fatal(err)
			}
			build := oneWork(t, root, st.RunID)
			if build.StepID != "build" || build.TicketID != "tr-0001" {
				t.Fatal("wrong build", build)
			}
			report := writeResult(t, root, st, build, reported)
			if _, err = runner.ReportStage(root, st.RunID, "batch", "", report); err != nil {
				t.Fatal(err)
			}
			change := func() {
				t.Helper()
				if strings.HasSuffix(tc.name, "-replacement") {
					admin := gitTest(t, dir, "rev-parse", "--absolute-git-dir")
					gitTest(t, root, "worktree", "remove", dir)
					gitTest(t, root, "worktree", "add", "-q", "--detach", dir, head)
					if gitTest(t, dir, "rev-parse", "--absolute-git-dir") != admin || gitTest(t, dir, "status", "--porcelain") != "" {
						t.Fatal("replacement must be clean at the original paths")
					}
				} else if strings.HasSuffix(tc.name, "-index") {
					gitTest(t, dir, "update-index", "--assume-unchanged", "tracked.txt")
					t.Setenv("GIT_INDEX_FILE", filepath.Join(t.TempDir(), "alternate"))
					gitTest(t, dir, "read-tree", "HEAD")
					if got := gitTest(t, dir, "ls-files", "-v", "tracked.txt"); got != "H tracked.txt" {
						t.Fatal("expected an ordinary entry in the alternate index", got)
					}
				} else if strings.HasSuffix(tc.name, "-alias") {
					other := filepath.Join(t.TempDir(), "other")
					gitTest(t, root, "worktree", "add", "-q", "--detach", other, head)
					if err := os.Remove(reported); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(other, reported); err != nil {
						t.Fatal(err)
					}
					if gitTest(t, reported, "rev-parse", "HEAD") != head || gitTest(t, reported, "status", "--porcelain") != "" {
						t.Fatal("expected another clean worktree at the same commit")
					}
				} else if strings.HasSuffix(tc.name, "-literal") {
					t.Setenv("GIT_LITERAL_PATHSPECS", "1")
					gitTest(t, dir, "update-index", "--assume-unchanged", "tracked.txt")
					testFile(t, filepath.Join(dir, "tracked.txt"), "hidden")
					if gitTest(t, dir, "status", "--porcelain", "--", "tracked.txt") != "" {
						t.Fatal("expected a hidden edit in literal pathspec mode")
					}
				} else if strings.HasSuffix(tc.name, "-parent") {
					if err := os.Rename(filepath.Join(dir, ".git"), filepath.Join(t.TempDir(), "saved-marker")); err != nil {
						t.Fatal(err)
					}
					testFile(t, filepath.Join(dir, "tracked.txt"), "changed")
					if gitTest(t, dir, "rev-parse", "HEAD") != head || gitTest(t, dir, "status", "--porcelain") != "" {
						t.Fatal("expected clean enclosing repository at the same commit")
					}
				} else if strings.HasSuffix(tc.name, "-deinit") {
					gitTest(t, dir, "submodule", "deinit", "--", "sub")
					if got := gitTest(t, dir, "status", "--porcelain", "--ignore-submodules=none", "--", "sub"); got != "" {
						t.Fatal("expected deinitialized submodule to look clean", got)
					}
				} else if tc.name == "after-runtime-submodule" {
					sub := filepath.Join(dir, "sub")
					gitTest(t, sub, "update-index", "--skip-worktree", "tracked.txt")
					testFile(t, filepath.Join(sub, "tracked.txt"), "hidden modification")
					if got := gitTest(t, dir, "status", "--porcelain", "--ignore-submodules=none", "--", "sub"); got != "" {
						t.Fatal("expected a hidden submodule edit", got)
					}
				} else if strings.HasSuffix(tc.name, "-assume-unchanged") || strings.HasSuffix(tc.name, "-skip-worktree") {
					gitTest(t, dir, "update-index", "--"+strings.SplitN(tc.name, "-", 3)[2], "tracked.txt")
					testFile(t, filepath.Join(dir, "tracked.txt"), "hidden modification")
					if got := gitTest(t, dir, "status", "--porcelain", "--", "tracked.txt"); got != "" {
						t.Fatal("expected a hidden edit, got", got)
					}
				} else if tc.reason == "checkout" {
					testFile(t, filepath.Join(dir, "changed.txt"), "unexpected change")
				} else if tc.reason == "head" {
					gitTest(t, dir, "commit", "-qm", "changed candidate", "--allow-empty")
				} else if tc.reason == "handoff" {
					path := filepath.Join(root, ".trellis/handoffs/HND-2026-0001.yaml")
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					testFile(t, path, string(data)+"  blast_radius_budget:\n    max_files_per_slice: 99\n")
				}
			}
			if tc.name == "before-gate-head" {
				change()
			}
			st, err = runner.Resume(opts)
			expectedCalls := 1
			if tc.name == "omit-provenance" {
				expectedCalls = 0
			}
			if err != nil || st.Status != "WAITING_HITL" || e.gateCalls != expectedCalls {
				t.Fatalf("initial gate: %v %s calls=%d", err, st.LastMessage, e.gateCalls)
			}
			if tc.reason == "base" || tc.name == "before-gate-head" || tc.name == "substitute-all" || tc.name == "omit-provenance" {
				if st.Frontiers["batch"].Items[build.TicketID].Status != "inconclusive" || !strings.Contains(strings.ToLower(st.LastMessage), tc.reason) {
					t.Fatalf("expected %q rejection at gate, got %s", tc.reason, st.LastMessage)
				}
				return
			}
			work := oneWork(t, root, st.RunID)
			if work.StepID != "runtime" || work.TicketID != build.TicketID {
				t.Fatal("missing runtime assignment", work)
			}
			if tc.name == "before-runtime-switch" || tc.name == "custom-switch" {
				reported = filepath.Join(t.TempDir(), "later")
				gitTest(t, root, "worktree", "add", "-q", "--detach", reported, head)
			}
			report = writeResult(t, root, st, work, reported)
			if strings.HasPrefix(tc.name, "before-runtime-") {
				change()
			}
			st, err = runner.ReportStage(root, st.RunID, "batch", "", report)
			if strings.HasPrefix(tc.name, "before-runtime-") {
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), tc.reason) || st.TicketStates[build.TicketID] == "closed" {
					t.Fatalf("stale %s accepted at runtime: %v closed=%v", tc.reason, err, st.TicketStates[build.TicketID] == "closed")
				}
				return
			}
			if err != nil || st.TicketStates[build.TicketID] != "closed" {
				t.Fatalf("control did not close: %v %s", err, st.LastMessage)
			}
			// Later tickets use a different pair. Revalidate the saved receipt
			// against its original checkout, independent of the next assignment.
			t.Setenv("TRELLIS_SLICE_BASE", head)
			t.Setenv("TRELLIS_SLICE_HEAD", strings.Repeat("a", 40))
			change()
			st, err = runner.Resume(opts)
			if err != nil || st.Status != "WAITING_HITL" || e.gateCalls != 1 {
				t.Fatalf("replay: %v %s calls=%d", err, st.LastMessage, e.gateCalls)
			}
			if tc.name == "control" || tc.name == "custom-switch" {
				if st.Frontiers["batch"].PendingTicket != "tr-0002" {
					t.Fatal("valid closure blocked", st.LastMessage)
				}
			} else if st.Frontiers["batch"].PendingTicket != "" || !strings.Contains(strings.ToLower(st.LastMessage), tc.reason) {
				t.Fatalf("stale %s accepted on replay: %s", tc.reason, st.LastMessage)
			}
		})
	}
}

func TestTier3NativeCheckoutAtPRReview(t *testing.T) {
	t.Setenv("TRELLIS_SLICE_HEAD", "")
	t.Setenv("TRELLIS_SLICE_BASE", strings.Repeat("1", 40))
	root := seedRunnerWorkspace(t)
	seedReviewTarget(t, root)
	mock := &mockExecutor{reviewer: fixtureReviewer(t, "PASS")}
	opts := runner.RunOptions{RepoDir: root, RunID: "pr-checkout", RecipePath: "tier-3-heavy", Mode: runner.ModeExec, Executor: mock}
	st, err := runner.Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"handoff_approval", "architecture_approval", "ticket:tr-0002"} {
		if _, err = runner.Approve(root, opts.RunID, stage, "fixture", ""); err != nil {
			t.Fatal(err)
		}
		if st, err = runner.Resume(opts); err != nil {
			t.Fatal(err)
		}
	}
	if st.CurrentStageID != "expert_merge_gate" || mock.outputs != 1 {
		t.Fatal("expected PR review pause", st.LastMessage)
	}
	file, _ := prHost(t, root)
	gitTest(t, root, "commit", "--allow-empty", "-qm", "new revision while waiting")
	opts.PRNumber = 42
	calls := mock.gateCalls
	for i := 0; i < 2; i++ {
		n, e := runner.ComputeNextAction(root, opts.RunID)
		if e != nil || n.Action != "inspect" || n.ResumeCommand != "" || n.ApproveCommand != "" {
			t.Fatalf("stale PR action %+v %v", n, e)
		}
		st, err = runner.Resume(opts)
		if err != nil || st.Status != runner.StatusWaitingHITL || st.CurrentStageID != "expert_merge_gate" || !strings.Contains(st.LastMessage, "head") || mock.gateCalls != calls || mock.outputs != 1 {
			t.Fatalf("stale receipt advanced or repeated work %s %v", st.LastMessage, err)
		}
	}
	if _, err = os.Stat(file + ".calls"); !os.IsNotExist(err) {
		t.Fatal("queried GitHub despite stale evidence", err)
	}
	if _, err = runner.VerifyAuditChain(root, opts.RunID); err != nil {
		t.Fatal(err)
	}
}
