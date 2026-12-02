package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/BrianJOC/software-factory/internal/retro"
)

func TestCaptureResolveAndFourStreamDigest(t *testing.T) {
	tmp := t.TempDir()

	// Initialize a real git repo with churn + fixup + revert commits
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit("init", "-b", "main")
	mustWrite(t, filepath.Join(tmp, "internal/server/handler.go"), "package server\n// v1\n")
	runGit("add", ".")
	runGit("commit", "-m", "feat: initial handler")
	mustWrite(t, filepath.Join(tmp, "internal/server/handler.go"), "package server\n// v2\n")
	runGit("add", ".")
	runGit("commit", "-m", "fix: address PR review feedback on tenant check")
	mustWrite(t, filepath.Join(tmp, "internal/server/handler.go"), "package server\n// v3\n")
	runGit("add", ".")
	runGit("commit", "-m", `Revert "feat: broken patch"`)

	// 1. Capture two observations (one repo-scoped, one factory-scoped, with multiline excerpt)
	c1, err := retro.CaptureObservation(tmp, retro.CaptureOptions{
		Source:  "human-pr-review",
		Summary: "PATCH handler missed tenant check",
		Scope:   retro.ScopeRepo,
		Ref:     "PR#42",
		Files:   []string{"internal/server/handler.go"},
		Tags:    []string{"auth"},
		Excerpt: "Reviewer noted:\nPATCH /items/:id bypassed tenant_id guard.",
	})
	if err != nil {
		t.Fatalf("CaptureObservation c1 failed: %v", err)
	}
	c2, err := retro.CaptureObservation(tmp, retro.CaptureOptions{
		Source:  "external-review",
		Summary: "Factory audit missed custom linter config",
		Scope:   retro.ScopeFactory,
		Ref:     "external-audit-1",
		Tags:    []string{"auth", "factory-gate"},
	})
	if err != nil {
		t.Fatalf("CaptureObservation c2 failed: %v", err)
	}
	c3, err := retro.CaptureObservation(tmp, retro.CaptureOptions{
		Source:  "agent-friction",
		Summary: "One-off typo in comment",
		Scope:   retro.ScopeRepo,
		Tags:    []string{"typo"},
	})
	if err != nil {
		t.Fatalf("CaptureObservation c3 failed: %v", err)
	}

	// Resolve c3 as dismissed so it drops from open digest
	if _, err := retro.ResolveObservation(tmp, retro.ResolveOptions{
		ObsID:  c3.ObsID,
		Status: retro.StatusDismissed,
		Reason: "One-off typo; does not warrant a rule",
	}); err != nil {
		t.Fatalf("ResolveObservation dismissed failed: %v", err)
	}
	// Graduated without --pm must fail
	if _, err := retro.ResolveObservation(tmp, retro.ResolveOptions{
		ObsID:  c1.ObsID,
		Status: retro.StatusGraduated,
		Reason: "missing pm",
	}); err == nil {
		t.Fatalf("expected error resolving graduated without postmortem_id")
	}

	// 2. Seed verdict with candidate_rule
	verdictJSON := `{
  "reviewer": "review-principles",
  "verdict": "CHALLENGE",
  "findings": [
    {
      "id": "F-1",
      "category": "auth",
      "severity": "high",
      "path": "internal/server/handler.go",
      "message": "Tenant check missing",
      "candidate_rule": "Require tenant helper on all mutating handlers"
    }
  ]
}`
	mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/pr42.json"), verdictJSON)

	// 3. Seed run audit retry signal
	mustWrite(t, filepath.Join(tmp, ".trellis/runs/run-1/audit.jsonl"),
		`{"event":"GATE_FAILED_RETRY","stage_id":"verify_gates","detail":"diff-integrity failed","timestamp":"2026-12-01T00:00:00Z"}`+"\n")

	// 4. Seed postmortem exceeding 15% recurrence threshold
	pmYAML := `schema_version: "1.0.0"
postmortem_id: "PM-2026-0001"
trigger_source: "repeated_review_comment"
recurrence_count: 4
linked_traces:
  - session_id: "s1"
    pr_url: "https://example.invalid/pull/1"
    fault_edit_index: 5
    ghost_nodes:
      - "constraints.md"
root_cause_class: "ignored_convention"
pyramid_routing:
  target_layer: "prose_last_resort"
  prose_bloating_rejected_reason: "Initially prose."
  permanent_artifacts:
    - kind: "minimal_prose"
      path: "constraints.md"
      remediation_message: "Always check tenant."
proof_and_retirement:
  holdout_split_pct: 20
  scorecard_metrics:
    triggered_count: 10
    recurred_count: 3
    prevented_count: 7
  review_after_days: 30
  retirement_rule: "Escalate if > 15%."
  approved_by: "brian"
`
	mustWrite(t, filepath.Join(tmp, ".trellis/postmortems/PM-2026-0001.yaml"), pmYAML)

	// Build full 4-stream digest via CLI
	digestOut := filepath.Join(tmp, ".trellis/tmp/retro-digest.json")
	if code := run([]string{"digest", "--target", tmp, "--since", "14d", "--out", digestOut}); code != 0 {
		t.Fatalf("digest CLI exited %d", code)
	}
	raw, err := os.ReadFile(digestOut)
	if err != nil {
		t.Fatal(err)
	}
	var d retro.RetroDigest
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}

	if len(d.OpenObservations) != 2 {
		t.Fatalf("expected 2 open observations (dismissed excluded), got %d", len(d.OpenObservations))
	}
	if len(d.VerdictSignals) != 1 || len(d.RunAuditSignals) != 1 {
		t.Fatalf("expected 1 verdict signal and 1 run audit signal, got verdicts=%d runs=%d", len(d.VerdictSignals), len(d.RunAuditSignals))
	}
	if len(d.GitSignals) != 2 || len(d.HighChurnFiles) != 1 || d.HighChurnFiles[0].Touches != 3 {
		t.Fatalf("expected 2 git signals (fixup+revert) and 1 high-churn file (3 touches), got git=%+v churn=%+v", d.GitSignals, d.HighChurnFiles)
	}
	if len(d.RetirementAlerts) != 1 || d.RetirementAlerts[0].PostmortemID != "PM-2026-0001" {
		t.Fatalf("expected 1 retirement alert for PM-2026-0001, got %+v", d.RetirementAlerts)
	}
	// Top cluster should be tag:auth with 3 signals (c1 + c2 + verdict) and mixed scope
	if len(d.CandidateClusters) == 0 || d.CandidateClusters[0].ClusterKey != "tag:auth" || d.CandidateClusters[0].SignalCount != 3 || d.CandidateClusters[0].ScopeHint != "mixed" {
		t.Fatalf("expected top cluster tag:auth (signals=3, scope=mixed), got %+v", d.CandidateClusters)
	}

	// Graduate c1 with PM-2026-0002 and verify list filtering
	if _, err := retro.ResolveObservation(tmp, retro.ResolveOptions{
		ObsID:        c1.ObsID,
		Status:       retro.StatusGraduated,
		PostmortemID: "PM-2026-0002",
		Reason:       "Graduated to arch/handler lint rule",
	}); err != nil {
		t.Fatalf("ResolveObservation graduated failed: %v", err)
	}
	if _, err := retro.ResolveObservation(tmp, retro.ResolveOptions{
		ObsID:       c2.ObsID,
		Status:      retro.StatusWatching,
		ReviewAfter: "14d",
		Reason:      "Watch for second occurrence before upstreaming",
	}); err != nil {
		t.Fatalf("ResolveObservation watching failed: %v", err)
	}
	d2, err := retro.BuildRetroDigest(tmp, retro.DigestOptions{Since: "14d"})
	if err != nil {
		t.Fatal(err)
	}
	if len(d2.OpenObservations) != 0 || len(d2.WatchObservations) != 1 {
		t.Fatalf("expected 0 open and 1 watching after triage, got open=%d watching=%d", len(d2.OpenObservations), len(d2.WatchObservations))
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
