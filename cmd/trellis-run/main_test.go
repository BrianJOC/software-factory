package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/runner"
)

type mockExecutor struct {
	skillCalls []string
	gateCalls  int
	failGateOn int
	inconclOn  int
}

func (m *mockExecutor) RunSkill(req runner.DispatchRequest, spec runner.CommandSpec) (int, string, error) {
	m.skillCalls = append(m.skillCalls, req.SkillName+":"+spec.Binary)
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
	return 0, "verified", nil
}

func (m *mockExecutor) RunSafeOutput(repoDir, stageID, sopsEnvFile string) (int, string, error) {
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
execution_mode: "AFK"
status: "open"
dependencies: []
---
Slice 1
`
	t2 := `---
id: "tr-0002"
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
	tmp := seedRunnerWorkspace(t)
	mock := &mockExecutor{}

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
	if st.Status != runner.StatusWaitingHITL || st.CurrentStageID != "expert_merge_gate" {
		t.Fatalf("expected WAITING_HITL at expert_merge_gate, got %+v", st)
	}

	// Approve expert_merge_gate -> resume -> completes emit_release_pr -> COMPLETED
	if _, err := runner.Approve(tmp, "tier3-test-1", "expert_merge_gate", "sec@dev", "Explainability bar verified"); err != nil {
		t.Fatalf("approve expert_merge_gate: %v", err)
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
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "t2-skeptic", Mode: runner.ModeInteractive})
	if err != nil || st.CurrentStageID != "slice_graph" {
		t.Fatalf("expected slice_graph, got %+v err=%v", st, err)
	}
	if _, err := runner.CompleteStage(tmp, "t2-skeptic", "slice_graph", "sliced"); err != nil {
		t.Fatalf("CompleteStage slice_graph failed: %v", err)
	}
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "t2-skeptic", Mode: runner.ModeInteractive})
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
	if _, err := runner.CompleteStage(tmp, "t2-skeptic", "build_frontier", "built"); err != nil {
		t.Fatalf("CompleteStage build_frontier failed: %v", err)
	}
	// With respect_execution_mode: true, unapproved HITL ticket keeps build_frontier paused
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "t2-skeptic", Mode: runner.ModeInteractive})
	if err != nil || st.CurrentStageID != "build_frontier" || st.Status != runner.StatusWaitingHITL {
		t.Fatalf("expected build_frontier to remain paused on unapproved HITL ticket, got %+v err=%v", st, err)
	}
	if _, err := runner.Approve(tmp, "t2-skeptic", "ticket:tkt-hitl", "reviewer", "ok"); err != nil {
		t.Fatalf("Approve ticket:tkt-hitl failed: %v", err)
	}
	st, err = runner.Resume(runner.RunOptions{RepoDir: tmp, RunID: "t2-skeptic", Mode: runner.ModeInteractive})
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
