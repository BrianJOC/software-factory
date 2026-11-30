package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/gate"
)

func schemasDir(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs("../../schemas")
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

const sampleHandoffYAML = `schema_version: "1.0.0"
handoff_id: "HND-2026-0001"
created_at: "2026-11-29T00:00:00Z"
origin_ref: "issue-1"
owner: "eng@example.dev"
effort_sizing:
  tier: "tier-2-standard"
  door_type: "two-way"
  risk_profile:
    consequence: "medium"
    uncertainty: "low"
    reversibility: "high"
    evidence_strength: "high"
  rationale: "Scoped feature slice."
specification:
  spec_path: "docs/specs/HND-2026-0001.md"
  spec_hash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
  blast_radius_budget:
    allowed_paths:
      - "internal/exports/**"
    forbidden_paths:
      - "infra/iam/**"
    max_files_per_slice: 2
decision_ledger:
  - id: "DEC-001"
    status: "active"
    question: "Enforce tenant scoping?"
    raw_answer: "Yes, via repository layer."
    normalized_constraint: "All queries bind tenant_id."
    verification_ref: "internal/exports/repo_test.go"
  - id: "DEC-002"
    status: "active"
    question: "Return 202 on async?"
    raw_answer: "Yes, with Location header."
    normalized_constraint: "POST returns 202 + Location."
    verification_ref: "internal/exports/http_test.go"
  - id: "DEC-003"
    status: "deferred"
    question: "Add CSV compression?"
    raw_answer: "Defer to phase 2."
    normalized_constraint: "Deferred."
    verification_ref: "n/a"
handoff_contract:
  stop_before_implementation: true
  required_approvals:
    - role: "spec-reviewer"
      approved_by: null
      approved_at: null
  next_recipe: ".trellis/recipes/tier-2-standard.recipe.yaml"
`

func writeTicket(t *testing.T, path, id string, decIDs []string, depsYAML string) {
	t.Helper()
	var decs []string
	for _, d := range decIDs {
		decs = append(decs, `"`+d+`"`)
	}
	content := `---
schema_version: "1.0.0"
id: "` + id + `"
parent_handoff_id: "HND-2026-0001"
spec_hash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
title: "Slice ` + id + `"
issue_type: "slice"
execution_mode: "AFK"
priority: 1
status: "open"
claimed_by: null
decision_ids: [` + strings.Join(decs, ", ") + `]
dependencies:` + depsYAML + `
scope:
  write_allowlist:
    - "internal/exports/**"
acceptance_criteria:
  - "AC-1: Tenant isolation holds."
verification_commands:
  - "./bin/go test ./internal/exports/..."
external_refs: {}
---
## Notes
Tracer bullet slice.
`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiffIntegrityBlocksDeletedAssertionsSkipsAndSuppressions(t *testing.T) {
	cleanDiff := `diff --git a/internal/exports/repo_test.go b/internal/exports/repo_test.go
--- a/internal/exports/repo_test.go
+++ b/internal/exports/repo_test.go
@@ -5,0 +6,2 @@ func TestRepo(t *testing.T) {
+	if got != want {
+		t.Fatalf("mismatch")
`
	okReceipt := gate.CheckDiffIntegrity(cleanDiff, "aaa", "bbb")
	if okReceipt.ExitCode != gate.ExitVerified || okReceipt.OverallStatus != gate.StatusVerified {
		t.Fatalf("expected VERIFIED, got %+v", okReceipt)
	}
	if !strings.HasPrefix(okReceipt.ReceiptSHA256, "sha256:") {
		t.Fatalf("expected sha256 receipt hash, got %q", okReceipt.ReceiptSHA256)
	}

	badDiff := `diff --git a/internal/exports/repo.go b/internal/exports/repo.go
--- a/internal/exports/repo.go
+++ b/internal/exports/repo.go
@@ -10,0 +11,1 @@ func Run() {
+	// nosemgrep
diff --git a/internal/exports/repo_test.go b/internal/exports/repo_test.go
--- a/internal/exports/repo_test.go
+++ b/internal/exports/repo_test.go
@@ -12,2 +12,2 @@ func TestRepo(t *testing.T) {
-	t.Fatalf("cross tenant read must fail")
+	t.Skip("flaky")
`
	failReceipt := gate.CheckDiffIntegrity(badDiff, "aaa", "bbb")
	if failReceipt.ExitCode != gate.ExitFail || failReceipt.OverallStatus != gate.StatusFail {
		t.Fatalf("expected FAIL, got %+v", failReceipt)
	}
	det := failReceipt.Details.(gate.DiffIntegrityDetails)
	if len(det.DeletedAssertions) != 1 || len(det.NewSkips) != 1 || len(det.NewSuppressions) != 1 {
		t.Fatalf("expected 1 deleted assertion, 1 skip, 1 suppression; got %+v", det)
	}
	if len(det.CoEditedTestFiles) != 1 {
		t.Fatalf("expected co-edited test file recorded, got %+v", det.CoEditedTestFiles)
	}
}

func TestBlastRadiusWithLiveGitRepoAndAllowlist(t *testing.T) {
	tmp := t.TempDir()
	handoffPath := filepath.Join(tmp, "handoff.yaml")
	if err := os.WriteFile(handoffPath, []byte(sampleHandoffYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	ticketPath := filepath.Join(tmp, "tr-1a2b.md")
	writeTicket(t, ticketPath, "tr-1a2b", []string{"DEC-001"}, " []")

	rPass := gate.CheckBlastRadius(ticketPath, handoffPath, schemasDir(t), []string{"internal/exports/repo.go", "internal/exports/repo_test.go"}, "base", "head")
	if rPass.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED, got %+v", rPass)
	}

	rViolation := gate.CheckBlastRadius(ticketPath, handoffPath, schemasDir(t), []string{"internal/exports/repo.go", "cmd/other/main.go"}, "base", "head")
	if rViolation.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL for allowlist violation, got %+v", rViolation)
	}

	rForbidden := gate.CheckBlastRadius(ticketPath, handoffPath, schemasDir(t), []string{"infra/iam/policy.tf"}, "base", "head")
	if rForbidden.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL for forbidden path, got %+v", rForbidden)
	}

	rMaxFiles := gate.CheckBlastRadius(ticketPath, handoffPath, schemasDir(t), []string{"internal/exports/a.go", "internal/exports/b.go", "internal/exports/c.go"}, "base", "head")
	if rMaxFiles.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL for exceeding max_files_per_slice=2, got %+v", rMaxFiles)
	}

	// Verify live git integration
	gitRepo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(gitRepo, "internal/exports"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = gitRepo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(gitRepo, "internal/exports/repo.go"), []byte("package exports\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(gitRepo, "internal/exports/repo.go"), []byte("package exports\n// v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "head")

	rGit := gate.CheckBlastRadiusFromInputs(gitRepo, ticketPath, handoffPath, schemasDir(t), "HEAD~1", "HEAD", nil)
	if rGit.ExitCode != gate.ExitVerified {
		t.Fatalf("expected git blast-radius VERIFIED, got %+v", rGit)
	}
}

func TestDecisionCoverageAndDAGCycles(t *testing.T) {
	tmp := t.TempDir()
	handoffPath := filepath.Join(tmp, "handoff.yaml")
	if err := os.WriteFile(handoffPath, []byte(sampleHandoffYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 100% active DEC-001 + DEC-002 covered (DEC-003 is deferred and excluded)
	passDir := filepath.Join(tmp, "pass")
	writeTicket(t, filepath.Join(passDir, "tr-0001.md"), "tr-0001", []string{"DEC-001"}, " []")
	writeTicket(t, filepath.Join(passDir, "tr-0002.md"), "tr-0002", []string{"DEC-002"}, "\n  - target_id: \"tr-0001\"\n    type: \"blocks\"")
	rPass := gate.CheckDecisionCoverage(handoffPath, []string{passDir}, schemasDir(t), "abc1234")
	if rPass.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED, got %+v", rPass)
	}

	// Missing active DEC-002
	missDir := filepath.Join(tmp, "missing")
	writeTicket(t, filepath.Join(missDir, "tr-0001.md"), "tr-0001", []string{"DEC-001"}, " []")
	rMiss := gate.CheckDecisionCoverage(handoffPath, []string{missDir}, schemasDir(t), "abc1234")
	if rMiss.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL for missing DEC-002, got %+v", rMiss)
	}

	// Blocking DAG cycle
	cycleDir := filepath.Join(tmp, "cycle")
	writeTicket(t, filepath.Join(cycleDir, "tr-0001.md"), "tr-0001", []string{"DEC-001"}, "\n  - target_id: \"tr-0002\"\n    type: \"blocks\"")
	writeTicket(t, filepath.Join(cycleDir, "tr-0002.md"), "tr-0002", []string{"DEC-002"}, "\n  - target_id: \"tr-0001\"\n    type: \"blocks\"")
	rCycle := gate.CheckDecisionCoverage(handoffPath, []string{cycleDir}, schemasDir(t), "abc1234")
	if rCycle.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL for DAG cycle, got %+v", rCycle)
	}

	// Missing input returns INCONCLUSIVE (exit 2)
	rInc := gate.CheckDecisionCoverage(filepath.Join(tmp, "does-not-exist.yaml"), []string{passDir}, schemasDir(t), "")
	if rInc.ExitCode != gate.ExitInconclusive || rInc.OverallStatus != gate.StatusInconclusive {
		t.Fatalf("expected INCONCLUSIVE (exit 2), got %+v", rInc)
	}
}

func TestCLIOutReceiptFlag(t *testing.T) {
	tmp := t.TempDir()
	diffPath := filepath.Join(tmp, "clean.diff")
	receiptPath := filepath.Join(tmp, "out/receipt.json")
	if err := os.WriteFile(diffPath, []byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n+package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code := run([]string{"diff-integrity", "--diff-file", diffPath, "--out", receiptPath})
	if code != gate.ExitVerified {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if _, err := os.Stat(receiptPath); err != nil {
		t.Fatalf("expected receipt file written: %v", err)
	}
}
