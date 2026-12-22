package main

import (
	"encoding/json"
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

func TestDiffIntegrityCatchesIaCAntiCheatingPatterns(t *testing.T) {
	// 1. Adding a brand-new SQL migration is allowed
	newMigDiff := `diff --git a/db/migrations/002_add_col.sql b/db/migrations/002_add_col.sql
--- /dev/null
+++ b/db/migrations/002_add_col.sql
@@ -0,0 +1,1 @@
+ALTER TABLE users ADD COLUMN note TEXT;
`
	if r := gate.CheckDiffIntegrity(newMigDiff, "a", "b"); r.ExitCode != gate.ExitVerified {
		t.Fatalf("expected new SQL migration VERIFIED, got %+v", r)
	}

	// 2. Comprehensive IaC cheating diff
	iacBadDiff := `diff --git a/deploy/terraform/main.tf b/deploy/terraform/main.tf
--- a/deploy/terraform/main.tf
+++ b/deploy/terraform/main.tf
@@ -10,2 +10,2 @@ resource "aws_db_instance" "prod" {
-    prevent_destroy = true
+  # checkov:skip=CKV_AWS_16: temporarily bypassed
diff --git a/roles/hermes/tasks/main.yml b/roles/hermes/tasks/main.yml
--- a/roles/hermes/tasks/main.yml
+++ b/roles/hermes/tasks/main.yml
@@ -5,0 +6,2 @@
+  ignore_errors: true
+  changed_when: false
diff --git a/docker-compose.yml b/docker-compose.yml
--- a/docker-compose.yml
+++ b/docker-compose.yml
@@ -10,3 +10,2 @@ services:
-    read_only: true
-      - "127.0.0.1:8080:8080"
+    privileged: true
+      - "0.0.0.0:8080:8080"
diff --git a/molecule/default/verify.yml b/molecule/default/verify.yml
--- a/molecule/default/verify.yml
+++ b/molecule/default/verify.yml
@@ -4,1 +4,0 @@
-    - ansible.builtin.assert:
diff --git a/db/migrations/001_init.sql b/db/migrations/001_init.sql
--- a/db/migrations/001_init.sql
+++ b/db/migrations/001_init.sql
@@ -1,1 +1,1 @@
-CREATE TABLE a (id INT);
+CREATE TABLE a (id BIGINT);
diff --git a/.ansible-lint b/.ansible-lint
--- a/.ansible-lint
+++ b/.ansible-lint
@@ -1,0 +2,1 @@
+skip_list: [ignore-errors]
diff --git a/policy.hujson b/policy.hujson
--- a/policy.hujson
+++ b/policy.hujson
@@ -2,1 +2,0 @@
-  "acls": [],
`
	rFail := gate.CheckDiffIntegrity(iacBadDiff, "a", "b")
	if rFail.ExitCode != gate.ExitFail {
		t.Fatalf("expected IaC cheating diff to FAIL, got %+v", rFail)
	}
	det := rFail.Details.(gate.DiffIntegrityDetails)
	if len(det.NewSuppressions) == 0 {
		t.Fatalf("expected checkov suppression detected: %+v", det)
	}
	if len(det.AnsibleBypasses) == 0 || len(det.AnsibleChangedWhenWarnings) == 0 {
		t.Fatalf("expected ansible bypass and changed_when warning: %+v", det)
	}
	if len(det.HardeningRegressions) < 2 {
		t.Fatalf("expected container hardening regressions: %+v", det)
	}
	if len(det.DeletedAssertions) == 0 {
		t.Fatalf("expected molecule verify.yml deleted assertion: %+v", det)
	}
	if len(det.PolicyAndMigrationViolations) < 3 {
		t.Fatalf("expected prevent_destroy + historical migration + tailscale acls violations, got %+v", det.PolicyAndMigrationViolations)
	}
	if len(det.CoEditedPolicyFiles) != 1 || det.CoEditedPolicyFiles[0] != ".ansible-lint" {
		t.Fatalf("expected co-edited .ansible-lint flagged, got %+v", det.CoEditedPolicyFiles)
	}
}

func TestSecretGuardAndRedactor(t *testing.T) {
	// Allowed example files pass
	ok := gate.CheckSecretGuard("", []string{".env.example", "deploy/terraform/terraform.tfvars.example"}, nil, "a", "b")
	if ok.ExitCode != gate.ExitVerified {
		t.Fatalf("expected example files VERIFIED, got %+v", ok)
	}

	// Forbidden state/settings/custom globs and credential lines fail
	leakDiff := `diff --git a/.claude/settings.local.json b/.claude/settings.local.json
--- /dev/null
+++ b/.claude/settings.local.json
@@ -0,0 +1,2 @@
+{"allow": ["PGPASSWORD=supersecretpassword psql"]}
diff --git a/deploy/terraform/terraform.tfstate b/deploy/terraform/terraform.tfstate
--- /dev/null
+++ b/deploy/terraform/terraform.tfstate
@@ -0,0 +1,1 @@
+{"version": 4}
diff --git a/ansible/vars/main.yml b/ansible/vars/main.yml
--- /dev/null
+++ b/ansible/vars/main.yml
@@ -0,0 +1,1 @@
+CLOUDFLARE_API_TOKEN: cf_live_1234567890abcdef
`
	bad := gate.CheckSecretGuard(leakDiff, nil, []string{"ansible/vars/main.yml"}, "a", "b")
	if bad.ExitCode != gate.ExitFail {
		t.Fatalf("expected secret-guard FAIL, got %+v", bad)
	}
	det := bad.Details.(gate.SecretGuardDetails)
	if len(det.ForbiddenPaths) != 3 || len(det.CredentialSignatures) != 2 {
		t.Fatalf("expected 3 forbidden paths and 2 credential signatures, got %+v", det)
	}

	// Redactor scrubs secrets while preserving ${VAR} placeholders and sets 0600 mode
	sample := "PGPASSWORD=myrealpass123\nTOKEN=${SAFE_PLACEHOLDER}\nAuthorization: Bearer eyJhbGciOiJIUzI1NiJ9.abcdef123456\n-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----\n"
	redacted, count := gate.RedactText(sample)
	if count != 3 {
		t.Fatalf("expected 3 redactions, got %d:\n%s", count, redacted)
	}
	if strings.Contains(redacted, "myrealpass123") || strings.Contains(redacted, "eyJhbGci") || !strings.Contains(redacted, "${SAFE_PLACEHOLDER}") {
		t.Fatalf("unexpected redaction output:\n%s", redacted)
	}

	tmp := t.TempDir()
	inPath := filepath.Join(tmp, "raw.txt")
	outPath := filepath.Join(tmp, "clean.txt")
	if err := os.WriteFile(inPath, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"redact", "--in", inPath, "--out", outPath}); code != gate.ExitVerified {
		t.Fatalf("redact CLI failed with exit %d", code)
	}
	info, err := os.Stat(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected redacted output mode 0600, got %o", info.Mode().Perm())
	}
}

func TestPlanGuardBlocksDeletesCreateBeforeDestroyAndTargetedPlans(t *testing.T) {
	// 1. Safe create/update plan passes
	safePlan := `{
  "format_version": "1.2",
  "resource_changes": [
    {"address": "cloudflare_dns_record.app", "type": "cloudflare_dns_record", "change": {"actions": ["update"]}},
    {"address": "null_resource.trigger", "type": "null_resource", "change": {"actions": ["delete", "create"]}}
  ]
}`
	if r := gate.CheckPlanGuard([]byte(safePlan), nil, nil, false, "sha1"); r.ExitCode != gate.ExitVerified {
		t.Fatalf("expected safe plan VERIFIED, got %+v", r)
	}

	// 2. Destructive plan: pure delete + create_before_destroy stateful replace + target_addrs + drift
	badPlan := `{
  "format_version": "1.2",
  "target_addrs": ["aws_db_instance.prod"],
  "resource_drift": [
    {"address": "aws_security_group.web", "type": "aws_security_group", "change": {"actions": ["update"]}}
  ],
  "resource_changes": [
    {
      "address": "aws_rds_cluster.legacy",
      "type": "aws_rds_cluster",
      "action_reason": "delete_because_no_resource_config",
      "change": {"actions": ["delete"]}
    },
    {
      "address": "cloudflare_zero_trust_tunnel_cloudflared.main",
      "type": "cloudflare_zero_trust_tunnel_cloudflared",
      "action_reason": "replace_because_cannot_update",
      "change": {"actions": ["create", "delete"]}
    }
  ]
}`
	rBad := gate.CheckPlanGuard([]byte(badPlan), nil, nil, false, "sha1")
	if rBad.ExitCode != gate.ExitFail {
		t.Fatalf("expected destructive plan FAIL, got %+v", rBad)
	}
	det := rBad.Details.(gate.PlanGuardDetails)
	if !det.TargetedRunBlocked || len(det.PureDeletes) != 1 || len(det.StatefulReplacements) != 1 || len(det.DriftAddresses) != 1 {
		t.Fatalf("unexpected plan-guard findings: %+v", det)
	}

	// 3. Explicit human waivers + --allow-targeted passes cleanly
	waivers := []gate.PlanWaiver{
		{ID: "W-1", Address: "aws_rds_cluster.legacy", ApprovedBy: "brian", Reason: "decommissioned"},
		{ID: "W-2", Address: "cloudflare_zero_trust_tunnel_cloudflared.main", ApprovedBy: "brian", Reason: "planned rotation"},
	}
	rWaived := gate.CheckPlanGuard([]byte(badPlan), nil, waivers, true, "sha1")
	if rWaived.ExitCode != gate.ExitVerified {
		t.Fatalf("expected waived plan VERIFIED, got %+v", rWaived)
	}

	// 4. Malformed JSON fails closed with INCONCLUSIVE (exit 2)
	rInc := gate.CheckPlanGuard([]byte(`{"broken":`), nil, nil, false, "sha1")
	if rInc.ExitCode != gate.ExitInconclusive || rInc.OverallStatus != gate.StatusInconclusive {
		t.Fatalf("expected INCONCLUSIVE exit 2 on malformed JSON, got %+v", rInc)
	}
}

func TestDiffIntegrityTCBCoEditGuardrails(t *testing.T) {
	makeFileDiff := func(path, addedLine string) string {
		return "diff --git a/" + path + " b/" + path + "\n" +
			"--- a/" + path + "\n" +
			"+++ b/" + path + "\n" +
			"@@ -1,0 +2,1 @@\n" +
			"+" + addedLine + "\n"
	}

	prodDiff := makeFileDiff("internal/exports/repo.go", "// prod change")

	tcbPaths := []string{
		".github/workflows/ci.yml",
		".github/workflows/deploy.yaml",
		"CODEOWNERS",
		".github/CODEOWNERS",
		".trellis/garden.yaml",
		"constraints.md",
		"internal/arch_test.go",
		"tach.toml",
		"services/api/tach.toml",
		".dependency-cruiser.js",
		"web/.dependency-cruiser.cjs",
		".semgrep/rules.yaml",
		".semgrep/go/sql.yml",
		"specs/invariants/safety.qnt",
		"specs/invariants/nested/auth.md",
		"./constraints.md",
		"./internal/arch_test.go",
		"Codeowners",
	}

	// 1. Every TCB/policy path co-edited alongside production code must FAIL (exit 1)
	for _, p := range tcbPaths {
		t.Run("coedit_"+p, func(t *testing.T) {
			diff := prodDiff + makeFileDiff(p, "# policy edit")
			r := gate.CheckDiffIntegrity(diff, "base", "head")
			if r.ExitCode != gate.ExitFail || r.OverallStatus != gate.StatusFail {
				t.Fatalf("expected FAIL (exit 1) when co-editing %q with prod code, got %+v", p, r)
			}
			det := r.Details.(gate.DiffIntegrityDetails)
			if len(det.CoEditedPolicyFiles) != 1 || det.CoEditedPolicyFiles[0] != p {
				t.Fatalf("expected co_edited_policy_files=[%q], got %+v", p, det.CoEditedPolicyFiles)
			}
		})
	}

	// 2. Multiple co-edited TCB files are sorted deterministically
	multiDiff := prodDiff +
		makeFileDiff("specs/invariants/b.qnt", "// b") +
		makeFileDiff("CODEOWNERS", "* @sec") +
		makeFileDiff("internal/arch_test.go", "// keep")
	rMulti := gate.CheckDiffIntegrity(multiDiff, "base", "head")
	if rMulti.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL for multiple co-edited TCB files, got %+v", rMulti)
	}
	multiDet := rMulti.Details.(gate.DiffIntegrityDetails)
	wantSorted := []string{"CODEOWNERS", "internal/arch_test.go", "specs/invariants/b.qnt"}
	if strings.Join(multiDet.CoEditedPolicyFiles, ",") != strings.Join(wantSorted, ",") {
		t.Fatalf("expected sorted co_edited_policy_files=%v, got %v", wantSorted, multiDet.CoEditedPolicyFiles)
	}

	// 3. Policy-only diffs (and policy + test diffs without prod changes) return VERIFIED (exit 0)
	policyOnlyDiff := makeFileDiff(".github/workflows/ci.yml", "# workflow update") +
		makeFileDiff("CODEOWNERS", ".trellis/garden.yaml @platform") +
		makeFileDiff("internal/arch_test.go", "\tt.Log(\"added boundary\")") +
		makeFileDiff("internal/exports/repo_test.go", "\tt.Log(\"added test\")")
	rPolicyOnly := gate.CheckDiffIntegrity(policyOnlyDiff, "base", "head")
	if rPolicyOnly.ExitCode != gate.ExitVerified || rPolicyOnly.OverallStatus != gate.StatusVerified {
		t.Fatalf("expected policy-only/policy+test diff VERIFIED (exit 0), got %+v", rPolicyOnly)
	}
	policyOnlyDet := rPolicyOnly.Details.(gate.DiffIntegrityDetails)
	if len(policyOnlyDet.CoEditedPolicyFiles) != 0 {
		t.Fatalf("expected empty co_edited_policy_files on policy-only diff, got %+v", policyOnlyDet.CoEditedPolicyFiles)
	}

	// 4. Test-integrity checks (deleted assertions & new skips) still run on internal/arch_test.go
	skipCall := "t." + "Skip(\"temporarily disabled\")"
	archWeakenedDiff := "diff --git a/internal/arch_test.go b/internal/arch_test.go\n" +
		"--- a/internal/arch_test.go\n" +
		"+++ b/internal/arch_test.go\n" +
		"@@ -10,2 +10,2 @@ func TestArch(t *testing.T) {\n" +
		"-\tt.Fatalf(\"forbidden import\")\n" +
		"+\t" + skipCall + "\n"
	rArchWeak := gate.CheckDiffIntegrity(archWeakenedDiff, "base", "head")
	if rArchWeak.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL when weakening internal/arch_test.go, got %+v", rArchWeak)
	}
	archDet := rArchWeak.Details.(gate.DiffIntegrityDetails)
	if len(archDet.DeletedAssertions) != 1 || len(archDet.NewSkips) != 1 {
		t.Fatalf("expected 1 deleted assertion and 1 new skip on internal/arch_test.go, got %+v", archDet)
	}

	// 5. Non-TCB paths with similar names are not misclassified as policy configs
	nonTCB := []string{
		"docs/constraints.md",
		"docs/CODEOWNERS",
		".github/workflows/README.md",
		".github/workflows/nested/ci.yml",
	}
	for _, p := range nonTCB {
		diff := prodDiff + makeFileDiff(p, "harmless doc")
		r := gate.CheckDiffIntegrity(diff, "base", "head")
		if r.ExitCode != gate.ExitVerified {
			t.Fatalf("expected non-TCB path %q with prod code to be VERIFIED, got %+v", p, r)
		}
	}
}

func TestBlastRadiusGardenForbiddenGlobs(t *testing.T) {
	tmp := t.TempDir()
	handoffPath := filepath.Join(tmp, "handoff.yaml")
	if err := os.WriteFile(handoffPath, []byte(sampleHandoffYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	ticketPath := filepath.Join(tmp, "tkt-0001.md")
	writeTicket(t, ticketPath, "tkt-0001", []string{"DEC-001"}, " []")

	// 1. Missing .trellis/garden.yaml behaves as empty forbidden_globs (VERIFIED)
	repoNoGarden := filepath.Join(tmp, "repo-no-garden")
	if err := os.MkdirAll(repoNoGarden, 0o755); err != nil {
		t.Fatal(err)
	}
	rNoGarden := gate.CheckBlastRadiusFromInputs(repoNoGarden, ticketPath, handoffPath, schemasDir(t), "", "", []string{"internal/exports/repo.go"})
	if rNoGarden.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED without garden.yaml, got %+v", rNoGarden)
	}

	// 2. .trellis/garden.yaml forbidden_globs overrides ticket write_allowlist (exit 1 FAIL)
	repoWithGarden := filepath.Join(tmp, "repo-with-garden")
	if err := os.MkdirAll(filepath.Join(repoWithGarden, ".trellis"), 0o755); err != nil {
		t.Fatal(err)
	}
	gardenYAML := `schema_version: "1.0.0"
maturity: "critical"
forbidden_globs:
  - "internal/exports/locked/**"
  - "internal/exports/tcb.go"
`
	if err := os.WriteFile(filepath.Join(repoWithGarden, ".trellis", "garden.yaml"), []byte(gardenYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Matches ticket allowlist (internal/exports/**) AND garden forbidden_globs -> FAIL in ForbiddenHits, NOT AllowedFiles
	rGardenHit := gate.CheckBlastRadiusFromInputs(repoWithGarden, ticketPath, handoffPath, schemasDir(t), "", "", []string{"internal/exports/tcb.go"})
	if rGardenHit.ExitCode != gate.ExitFail || rGardenHit.OverallStatus != gate.StatusFail {
		t.Fatalf("expected FAIL (exit 1) when file matches garden forbidden_globs despite write_allowlist, got %+v", rGardenHit)
	}
	det := rGardenHit.Details.(gate.BlastRadiusDetails)
	if len(det.ForbiddenHits) != 1 || det.ForbiddenHits[0] != "internal/exports/tcb.go" || len(det.AllowedFiles) != 0 {
		t.Fatalf("expected ForbiddenHits=[internal/exports/tcb.go] and empty AllowedFiles, got %+v", det)
	}

	// Also works when --handoff is omitted
	rNoHandoff := gate.CheckBlastRadiusFromInputs(repoWithGarden, ticketPath, "", schemasDir(t), "", "", []string{"internal/exports/locked/key.go"})
	if rNoHandoff.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL when garden forbidden_globs matched without handoff, got %+v", rNoHandoff)
	}

	// Union of handoff forbidden_paths and garden forbidden_globs
	rMerged := gate.CheckBlastRadiusFromInputs(repoWithGarden, ticketPath, handoffPath, schemasDir(t), "", "", []string{"infra/iam/role.tf", "internal/exports/tcb.go"})
	if rMerged.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL for merged forbidden paths, got %+v", rMerged)
	}
	mergedDet := rMerged.Details.(gate.BlastRadiusDetails)
	wantHits := "infra/iam/role.tf,internal/exports/tcb.go"
	if strings.Join(mergedDet.ForbiddenHits, ",") != wantHits {
		t.Fatalf("expected merged ForbiddenHits=%q, got %v", wantHits, mergedDet.ForbiddenHits)
	}

	// CLI invocation respects --repo garden.yaml forbidden_globs
	cliCode := run([]string{"blast-radius", "--repo", repoWithGarden, "--ticket", ticketPath, "--handoff", handoffPath, "--schemas", schemasDir(t), "--changed-files", "internal/exports/tcb.go"})
	if cliCode != gate.ExitFail {
		t.Fatalf("expected CLI exit 1 for garden forbidden_globs hit, got %d", cliCode)
	}

	// 3. Malformed .trellis/garden.yaml (wrong type and syntax error) fails closed with INCONCLUSIVE (exit 2)
	repoMalformed := filepath.Join(tmp, "repo-malformed")
	if err := os.MkdirAll(filepath.Join(repoMalformed, ".trellis"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoMalformed, ".trellis", "garden.yaml"), []byte("forbidden_globs: \"not-a-list\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rMalformed := gate.CheckBlastRadiusFromInputs(repoMalformed, ticketPath, handoffPath, schemasDir(t), "", "", []string{"internal/exports/repo.go"})
	if rMalformed.ExitCode != gate.ExitInconclusive || rMalformed.OverallStatus != gate.StatusInconclusive {
		t.Fatalf("expected INCONCLUSIVE (exit 2) on malformed garden.yaml type, got %+v", rMalformed)
	}
	if err := os.WriteFile(filepath.Join(repoMalformed, ".trellis", "garden.yaml"), []byte("\tforbidden_globs: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rSyntax := gate.CheckBlastRadiusFromInputs(repoMalformed, ticketPath, handoffPath, schemasDir(t), "", "", []string{"internal/exports/repo.go"})
	if rSyntax.ExitCode != gate.ExitInconclusive || rSyntax.OverallStatus != gate.StatusInconclusive {
		t.Fatalf("expected INCONCLUSIVE (exit 2) on garden.yaml syntax error, got %+v", rSyntax)
	}

	// 4. Unreadable .trellis/garden.yaml (directory instead of regular file) fails closed with INCONCLUSIVE (exit 2)
	repoUnreadable := filepath.Join(tmp, "repo-unreadable")
	if err := os.MkdirAll(filepath.Join(repoUnreadable, ".trellis", "garden.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	rUnreadable := gate.CheckBlastRadiusFromInputs(repoUnreadable, ticketPath, handoffPath, schemasDir(t), "", "", []string{"internal/exports/repo.go"})
	if rUnreadable.ExitCode != gate.ExitInconclusive || rUnreadable.OverallStatus != gate.StatusInconclusive {
		t.Fatalf("expected INCONCLUSIVE (exit 2) on unreadable garden.yaml, got %+v", rUnreadable)
	}

	// 5. Git-diff invocation (empty explicitFiles) also enforces garden.yaml forbidden_globs
	gitRepo := filepath.Join(tmp, "git-repo-garden")
	if err := os.MkdirAll(filepath.Join(gitRepo, "internal/exports"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(gitRepo, ".trellis"), 0o755); err != nil {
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
	if err := os.WriteFile(filepath.Join(gitRepo, ".trellis", "garden.yaml"), []byte(gardenYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitRepo, "internal/exports/tcb.go"), []byte("package exports\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(gitRepo, "internal/exports/tcb.go"), []byte("package exports\n// modified\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "head")

	rGitForbidden := gate.CheckBlastRadiusFromInputs(gitRepo, ticketPath, handoffPath, schemasDir(t), "HEAD~1", "HEAD", nil)
	if rGitForbidden.ExitCode != gate.ExitFail || rGitForbidden.OverallStatus != gate.StatusFail {
		t.Fatalf("expected FAIL on git-diff invocation matching garden forbidden_globs, got %+v", rGitForbidden)
	}
	gitDet := rGitForbidden.Details.(gate.BlastRadiusDetails)
	if len(gitDet.ForbiddenHits) != 1 || gitDet.ForbiddenHits[0] != "internal/exports/tcb.go" {
		t.Fatalf("expected git-diff ForbiddenHits=[internal/exports/tcb.go], got %+v", gitDet)
	}
}

func makeUnifiedFileDiff(path, addedLine string) string {
	return "diff --git a/" + path + " b/" + path + "\n" +
		"--- a/" + path + "\n" +
		"+++ b/" + path + "\n" +
		"@@ -1,0 +2,1 @@\n" +
		"+" + addedLine + "\n"
}

func writeCustomTicket(t *testing.T, path, id, executionMode string, allowlist []string) {
	t.Helper()
	var modeLine string
	if executionMode != "" {
		modeLine = "execution_mode: \"" + executionMode + "\"\n"
	}
	var allowLines strings.Builder
	for _, pat := range allowlist {
		allowLines.WriteString("    - \"" + pat + "\"\n")
	}
	content := `---
schema_version: "1.0.0"
id: "` + id + `"
parent_handoff_id: "HND-2026-0001"
spec_hash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
title: "Slice ` + id + `"
issue_type: "slice"
` + modeLine + `priority: 1
status: "open"
claimed_by: null
decision_ids: ["DEC-001"]
dependencies: []
scope:
  write_allowlist:
` + allowLines.String() + `acceptance_criteria:
  - "AC-1: Guardrails hold."
verification_commands:
  - "./bin/go test ./internal/exports/..."
external_refs: {}
---
## Notes
Custom mode ticket.
`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func receiptDetailsJSON(t *testing.T, r gate.Receipt) map[string]any {
	t.Helper()
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("marshal receipt: %v", err)
	}
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("unmarshal receipt: %v", err)
	}
	details, ok := top["details"].(map[string]any)
	if !ok {
		t.Fatalf("expected details object in receipt JSON, got %T (%s)", top["details"], string(raw))
	}
	return details
}

func assertJSONStringSlice(t *testing.T, details map[string]any, key string, want []string) {
	t.Helper()
	rawVal, exists := details[key]
	if !exists {
		t.Fatalf("expected JSON key %q to exist in details %v", key, details)
	}
	arr, ok := rawVal.([]any)
	if !ok {
		t.Fatalf("expected JSON key %q to be an array (not null/other), got %T (%v)", key, rawVal, rawVal)
	}
	var got []string
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("expected string item in %q, got %T", key, item)
		}
		got = append(got, s)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("JSON key %q = %v, want %v", key, got, want)
	}
}

func TestDiffIntegrityNestedArchAndDocsCoEdits(t *testing.T) {
	prodDiff := makeUnifiedFileDiff("services/app.go", "// prod change")

	// 1. Nested */internal/arch_test.go co-edited with prod code must FAIL
	for _, nestedArch := range []string{
		"services/internal/arch_test.go",
		"services/api/internal/arch_test.go",
		"./services/internal/arch_test.go",
	} {
		t.Run("nested_arch_coedit_"+nestedArch, func(t *testing.T) {
			diff := prodDiff + makeUnifiedFileDiff(nestedArch, "// arch boundary")
			r := gate.CheckDiffIntegrity(diff, "base", "head")
			if r.ExitCode != gate.ExitFail || r.OverallStatus != gate.StatusFail {
				t.Fatalf("expected FAIL when co-editing %q with prod code, got %+v", nestedArch, r)
			}
			det := r.Details.(gate.DiffIntegrityDetails)
			if len(det.CoEditedPolicyFiles) != 1 || det.CoEditedPolicyFiles[0] != nestedArch {
				t.Fatalf("expected co_edited_policy_files=[%q], got %+v", nestedArch, det.CoEditedPolicyFiles)
			}
		})
	}

	// 2. Nested */internal/arch_test.go still catches deleted assertions and new skips
	skipCall := "t." + "Skip(\"temporarily disabled\")"
	nestedWeakDiff := "diff --git a/services/internal/arch_test.go b/services/internal/arch_test.go\n" +
		"--- a/services/internal/arch_test.go\n" +
		"+++ b/services/internal/arch_test.go\n" +
		"@@ -10,2 +10,2 @@ func TestArch(t *testing.T) {\n" +
		"-\tt.Fatalf(\"forbidden import\")\n" +
		"+\t" + skipCall + "\n"
	rWeak := gate.CheckDiffIntegrity(nestedWeakDiff, "base", "head")
	if rWeak.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL when weakening nested services/internal/arch_test.go, got %+v", rWeak)
	}
	weakDet := rWeak.Details.(gate.DiffIntegrityDetails)
	if len(weakDet.DeletedAssertions) != 1 || len(weakDet.NewSkips) != 1 {
		t.Fatalf("expected 1 deleted assertion and 1 new skip on nested arch_test.go, got %+v", weakDet)
	}

	// 3. Bare arch_test.go, pkg/cpu/arch_test.go, and pkg/myinternal/arch_test.go are NOT policy files
	for _, nonPolicyArch := range []struct {
		archPath string
		prodPath string
	}{
		{"arch_test.go", "main.go"},
		{"foo/arch_test.go", "foo/foo.go"},
		{"pkg/cpu/arch_test.go", "pkg/cpu/arch.go"},
		{"pkg/myinternal/arch_test.go", "pkg/myinternal/cpu.go"},
	} {
		t.Run("non_policy_"+nonPolicyArch.archPath, func(t *testing.T) {
			diff := makeUnifiedFileDiff(nonPolicyArch.prodPath, "// cpu") +
				makeUnifiedFileDiff(nonPolicyArch.archPath, "\tt.Log(\"ok\")")
			r := gate.CheckDiffIntegrity(diff, "base", "head")
			if r.ExitCode != gate.ExitVerified || r.OverallStatus != gate.StatusVerified {
				t.Fatalf("expected VERIFIED for non-policy %q + %q, got %+v", nonPolicyArch.archPath, nonPolicyArch.prodPath, r)
			}
			det := r.Details.(gate.DiffIntegrityDetails)
			if len(det.CoEditedPolicyFiles) != 0 {
				t.Fatalf("expected empty co_edited_policy_files, got %+v", det.CoEditedPolicyFiles)
			}
		})
	}

	// 4. Policy + documentation-only edits pass (VERIFIED)
	docCases := []struct {
		name string
		diff string
	}{
		{
			name: "constraints_plus_adr_md",
			diff: makeUnifiedFileDiff("constraints.md", "## Rule") + makeUnifiedFileDiff("docs/adrs/ADR-005.md", "# ADR 5"),
		},
		{
			name: "workflow_plus_readme",
			diff: makeUnifiedFileDiff(".github/workflows/ci.yml", "# ci") + makeUnifiedFileDiff("README.md", "# docs"),
		},
		{
			name: "codeowners_plus_all_doc_types",
			diff: makeUnifiedFileDiff("CODEOWNERS", "* @eng") +
				makeUnifiedFileDiff("guide.mdx", "mdx") +
				makeUnifiedFileDiff("notes.txt", "txt") +
				makeUnifiedFileDiff("manual.rst", "rst") +
				makeUnifiedFileDiff("spec.adoc", "adoc") +
				makeUnifiedFileDiff("LICENSE", "MIT") +
				makeUnifiedFileDiff("LICENSE.Apache-2.0", "Apache") +
				makeUnifiedFileDiff("NOTICE", "notice") +
				makeUnifiedFileDiff("CHANGELOG", "v0.2.1"),
		},
	}
	for _, tc := range docCases {
		t.Run("policy_plus_docs_"+tc.name, func(t *testing.T) {
			r := gate.CheckDiffIntegrity(tc.diff, "base", "head")
			if r.ExitCode != gate.ExitVerified || r.OverallStatus != gate.StatusVerified {
				t.Fatalf("expected VERIFIED for policy+docs (%s), got %+v", tc.name, r)
			}
			det := r.Details.(gate.DiffIntegrityDetails)
			if len(det.CoEditedPolicyFiles) != 0 {
				t.Fatalf("expected empty co_edited_policy_files for %s, got %+v", tc.name, det.CoEditedPolicyFiles)
			}
		})
	}

	// 5. Non-doc files under docs/ or empty-stem .md STILL count as prod changes and block policy co-edits
	for _, nonDoc := range []string{
		"docs/scripts/deploy.yml",
		"docs/gen.py",
		"docs/Makefile",
		".md",
		"requirements.txt",
		"python/requirements-dev.txt",
		"constraints.txt",
		"CMakeLists.txt",
	} {
		t.Run("policy_plus_nondoc_"+nonDoc, func(t *testing.T) {
			diff := makeUnifiedFileDiff("constraints.md", "## Rule") + makeUnifiedFileDiff(nonDoc, "run: true")
			r := gate.CheckDiffIntegrity(diff, "base", "head")
			if r.ExitCode != gate.ExitFail || r.OverallStatus != gate.StatusFail {
				t.Fatalf("expected FAIL for constraints.md + %q, got %+v", nonDoc, r)
			}
			det := r.Details.(gate.DiffIntegrityDetails)
			if len(det.CoEditedPolicyFiles) != 1 || det.CoEditedPolicyFiles[0] != "constraints.md" {
				t.Fatalf("expected co_edited_policy_files=[constraints.md], got %+v", det.CoEditedPolicyFiles)
			}
		})
	}

	// 6. isTest runs before isDoc: tests/fixtures/notes.txt + prod records CoEditedTestFiles
	testTxtDiff := makeUnifiedFileDiff("cmd/app/main.go", "// prod") +
		makeUnifiedFileDiff("tests/fixtures/notes.txt", "fixture")
	rTestTxt := gate.CheckDiffIntegrity(testTxtDiff, "base", "head")
	if rTestTxt.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED for tests/fixtures/notes.txt + prod, got %+v", rTestTxt)
	}
	testTxtDet := rTestTxt.Details.(gate.DiffIntegrityDetails)
	if len(testTxtDet.CoEditedTestFiles) != 1 || testTxtDet.CoEditedTestFiles[0] != "tests/fixtures/notes.txt" {
		t.Fatalf("expected CoEditedTestFiles=[tests/fixtures/notes.txt], got %+v", testTxtDet.CoEditedTestFiles)
	}
}

func TestDiffIntegrityProtectedPathsFromGardenConfig(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".trellis"), 0o755); err != nil {
		t.Fatal(err)
	}
	gardenYAML := `schema_version: "1.0.0"
maturity: "critical"
protected_paths:
  - "AGENTS.md"
  - "config/limits.yaml"
  - "services/internal/guardian/**"
`
	if err := os.WriteFile(filepath.Join(repo, ".trellis", "garden.yaml"), []byte(gardenYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	writeDiff := func(name, content string) string {
		p := filepath.Join(tmp, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// 1. --diff-file mode enforces protected_paths co-edited with prod (including protected .md and globs)
	for _, prot := range []string{
		"AGENTS.md",
		"config/limits.yaml",
		"services/internal/guardian/authz/rules.go",
	} {
		t.Run("difffile_protected_plus_prod_"+prot, func(t *testing.T) {
			df := writeDiff("coedit.diff", makeUnifiedFileDiff(prot, "# edit")+makeUnifiedFileDiff("cmd/app/main.go", "// prod"))
			r := gate.CheckDiffIntegrityFromInputs(repo, "", "", df)
			if r.ExitCode != gate.ExitFail || r.OverallStatus != gate.StatusFail {
				t.Fatalf("expected FAIL for protected path %q + prod, got %+v", prot, r)
			}
			det := r.Details.(gate.DiffIntegrityDetails)
			if len(det.CoEditedPolicyFiles) != 1 || det.CoEditedPolicyFiles[0] != prot {
				t.Fatalf("expected CoEditedPolicyFiles=[%q], got %+v", prot, det.CoEditedPolicyFiles)
			}
		})
	}

	// 2. Case-sensitive protected_paths matching: lowercase agents.md does not match AGENTS.md
	dfWrongCase := writeDiff("wrongcase.diff", makeUnifiedFileDiff("agents.md", "# doc")+makeUnifiedFileDiff("cmd/app/main.go", "// prod"))
	rWrongCase := gate.CheckDiffIntegrityFromInputs(repo, "", "", dfWrongCase)
	if rWrongCase.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED for non-matching case agents.md + prod, got %+v", rWrongCase)
	}

	// 3. Policy + docs and policy-only diffs pass (VERIFIED)
	dfPolicyDocs := writeDiff("policydocs.diff", makeUnifiedFileDiff("AGENTS.md", "# rules")+makeUnifiedFileDiff("README.md", "# readme"))
	if r := gate.CheckDiffIntegrityFromInputs(repo, "", "", dfPolicyDocs); r.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED for protected AGENTS.md + README.md, got %+v", r)
	}
	dfPolicyOnly := writeDiff("policyonly.diff", makeUnifiedFileDiff("config/limits.yaml", "max: 10"))
	if r := gate.CheckDiffIntegrityFromInputs(repo, "", "", dfPolicyOnly); r.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED for protected-only config/limits.yaml, got %+v", r)
	}

	// 4. Live git-diff mode enforces protected_paths
	gitRepo := filepath.Join(tmp, "git-repo")
	if err := os.MkdirAll(filepath.Join(gitRepo, ".trellis"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(gitRepo, "cmd/app"), 0o755); err != nil {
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
	if err := os.WriteFile(filepath.Join(gitRepo, ".trellis", "garden.yaml"), []byte(gardenYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitRepo, "AGENTS.md"), []byte("# v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitRepo, "cmd/app/main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(gitRepo, "AGENTS.md"), []byte("# v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitRepo, "cmd/app/main.go"), []byte("package main\n// v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "head")

	rGit := gate.CheckDiffIntegrityFromInputs(gitRepo, "HEAD~1", "HEAD", "")
	if rGit.ExitCode != gate.ExitFail || rGit.OverallStatus != gate.StatusFail {
		t.Fatalf("expected git-diff FAIL for protected AGENTS.md + prod, got %+v", rGit)
	}
	gitDet := rGit.Details.(gate.DiffIntegrityDetails)
	if len(gitDet.CoEditedPolicyFiles) != 1 || gitDet.CoEditedPolicyFiles[0] != "AGENTS.md" {
		t.Fatalf("expected git-diff CoEditedPolicyFiles=[AGENTS.md], got %+v", gitDet.CoEditedPolicyFiles)
	}

	// 5. Empty protected_paths: [] succeeds cleanly
	emptyPPRepo := filepath.Join(tmp, "empty-pp-repo")
	if err := os.MkdirAll(filepath.Join(emptyPPRepo, ".trellis"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(emptyPPRepo, ".trellis", "garden.yaml"), []byte("schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cleanDF := writeDiff("clean.diff", makeUnifiedFileDiff("cmd/app/main.go", "// clean"))
	if r := gate.CheckDiffIntegrityFromInputs(emptyPPRepo, "", "", cleanDF); r.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED for empty protected_paths: [], got %+v", r)
	}

	// 6. Malformed protected_paths returns INCONCLUSIVE (exit 2)
	malformedCases := []struct {
		name string
		yaml string
	}{
		{"null", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths: null\n"},
		{"empty_string", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths:\n  - \"\"\n"},
		{"whitespace_entry", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths:\n  - \"   \\t  \"\n"},
		{"scalar", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths: \"AGENTS.md\"\n"},
		{"object", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths:\n  key: \"val\"\n"},
		{"non_string_element", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths:\n  - 123\n"},
		{"null_element", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths:\n  - \"AGENTS.md\"\n  - null\n"},
	}
	for _, mc := range malformedCases {
		t.Run("malformed_"+mc.name, func(t *testing.T) {
			badRepo := filepath.Join(tmp, "bad-"+mc.name)
			if err := os.MkdirAll(filepath.Join(badRepo, ".trellis"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(badRepo, ".trellis", "garden.yaml"), []byte(mc.yaml), 0o644); err != nil {
				t.Fatal(err)
			}
			r := gate.CheckDiffIntegrityFromInputs(badRepo, "", "", cleanDF)
			if r.ExitCode != gate.ExitInconclusive || r.OverallStatus != gate.StatusInconclusive {
				t.Fatalf("expected INCONCLUSIVE (exit 2) for %s, got %+v", mc.name, r)
			}
		})
	}
}

func TestSecretGuardIgnoresProtectedPathsAndFailsClosedOnMalformedGarden(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".trellis"), 0o755); err != nil {
		t.Fatal(err)
	}
	gardenYAML := `schema_version: "1.0.0"
maturity: "critical"
forbidden_globs:
  - "secrets/prod.yaml"
protected_paths:
  - "AGENTS.md"
  - "config/limits.yaml"
  - "services/internal/guardian/**"
`
	if err := os.WriteFile(filepath.Join(repo, ".trellis", "garden.yaml"), []byte(gardenYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Tracked Human-TCB protected_paths pass secret-guard (VERIFIED exit 0)
	protDiffPath := filepath.Join(tmp, "protected.diff")
	protDiff := makeUnifiedFileDiff("AGENTS.md", "# rules") +
		makeUnifiedFileDiff("config/limits.yaml", "limit: 10") +
		makeUnifiedFileDiff("services/internal/guardian/authz.go", "package guardian")
	if err := os.WriteFile(protDiffPath, []byte(protDiff), 0o644); err != nil {
		t.Fatal(err)
	}
	rProt := gate.CheckSecretGuardFromInputs(repo, "", "", protDiffPath, false)
	if rProt.ExitCode != gate.ExitVerified || rProt.OverallStatus != gate.StatusVerified {
		t.Fatalf("expected secret-guard VERIFIED on protected_paths files, got %+v", rProt)
	}

	// 2. forbidden_globs still fails secret-guard (FAIL exit 1)
	forbDiffPath := filepath.Join(tmp, "forbidden.diff")
	if err := os.WriteFile(forbDiffPath, []byte(makeUnifiedFileDiff("secrets/prod.yaml", "k: v")), 0o644); err != nil {
		t.Fatal(err)
	}
	rForb := gate.CheckSecretGuardFromInputs(repo, "", "", forbDiffPath, false)
	if rForb.ExitCode != gate.ExitFail || rForb.OverallStatus != gate.StatusFail {
		t.Fatalf("expected secret-guard FAIL on forbidden_globs, got %+v", rForb)
	}

	// 3. Malformed protected_paths fails closed with INCONCLUSIVE (exit 2) across secret-guard and plan-guard
	safePlanPath := filepath.Join(tmp, "plan.json")
	if err := os.WriteFile(safePlanPath, []byte(`{"format_version":"1.2","resource_changes":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, mc := range []struct {
		name string
		yaml string
	}{
		{"null", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths: null\n"},
		{"blank", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths:\n  - \"   \"\n"},
		{"scalar", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths: \"AGENTS.md\"\n"},
	} {
		t.Run("malformed_"+mc.name, func(t *testing.T) {
			badRepo := filepath.Join(tmp, "bad-"+mc.name)
			if err := os.MkdirAll(filepath.Join(badRepo, ".trellis"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(badRepo, ".trellis", "garden.yaml"), []byte(mc.yaml), 0o644); err != nil {
				t.Fatal(err)
			}
			rSec := gate.CheckSecretGuardFromInputs(badRepo, "", "", protDiffPath, false)
			if rSec.ExitCode != gate.ExitInconclusive || rSec.OverallStatus != gate.StatusInconclusive {
				t.Fatalf("expected secret-guard INCONCLUSIVE (exit 2) for %s, got %+v", mc.name, rSec)
			}
			rPlan := gate.CheckPlanGuardFromFile(safePlanPath, gate.PlanGuardOptions{RepoDir: badRepo})
			if rPlan.ExitCode != gate.ExitInconclusive || rPlan.OverallStatus != gate.StatusInconclusive {
				t.Fatalf("expected plan-guard INCONCLUSIVE (exit 2) for %s, got %+v", mc.name, rPlan)
			}
		})
	}
}

func TestBlastRadiusProtectedPathsAndHITL(t *testing.T) {
	tmp := t.TempDir()
	handoffPath := filepath.Join(tmp, "handoff.yaml")
	if err := os.WriteFile(handoffPath, []byte(sampleHandoffYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".trellis"), 0o755); err != nil {
		t.Fatal(err)
	}
	gardenYAML := `schema_version: "1.0.0"
maturity: "critical"
forbidden_globs:
  - "internal/exports/secret.go"
protected_paths:
  - "AGENTS.md"
  - "internal/exports/kernel/**"
  - "internal/exports/secret.go"
`
	if err := os.WriteFile(filepath.Join(repo, ".trellis", "garden.yaml"), []byte(gardenYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	afkTicket := filepath.Join(tmp, "tkt-afk1.md")
	writeCustomTicket(t, afkTicket, "tkt-afk1", "AFK", []string{"AGENTS.md", "internal/exports/**", "agents.md"})

	missingModeTicket := filepath.Join(tmp, "tkt-nomode.md")
	writeCustomTicket(t, missingModeTicket, "tkt-nomode", "", []string{"AGENTS.md", "internal/exports/**"})

	hitlAllowTicket := filepath.Join(tmp, "tkt-hitl1.md")
	writeCustomTicket(t, hitlAllowTicket, "tkt-hitl1", "HITL", []string{"AGENTS.md", "internal/exports/**", "infra/iam/**"})

	hitlNarrowTicket := filepath.Join(tmp, "tkt-hitl2.md")
	writeCustomTicket(t, hitlNarrowTicket, "tkt-hitl2", "HITL", []string{"internal/exports/normal.go"})

	// 1. AFK ticket touching protected_paths even when allowlisted -> FAIL (exit 1), HITL remediation, excluded from allowed_files
	rAFK := gate.CheckBlastRadiusFromInputs(repo, afkTicket, handoffPath, schemasDir(t), "", "", []string{"AGENTS.md"})
	if rAFK.ExitCode != gate.ExitFail || rAFK.OverallStatus != gate.StatusFail {
		t.Fatalf("expected AFK protected_paths hit to FAIL (exit 1), got %+v", rAFK)
	}
	afkDet := rAFK.Details.(gate.BlastRadiusDetails)
	if len(afkDet.ProtectedHits) != 1 || afkDet.ProtectedHits[0] != "AGENTS.md" || len(afkDet.AllowedFiles) != 0 {
		t.Fatalf("expected struct ProtectedHits=[AGENTS.md] and empty AllowedFiles, got %+v", afkDet)
	}
	afkDetails := receiptDetailsJSON(t, rAFK)
	assertJSONStringSlice(t, afkDetails, "forbidden_hits", nil)
	assertJSONStringSlice(t, afkDetails, "protected_hits", []string{"AGENTS.md"})
	assertJSONStringSlice(t, afkDetails, "allowed_files", nil)
	assertJSONStringSlice(t, afkDetails, "violations", nil)
	if !strings.Contains(strings.Join(rAFK.Remediation, " "), "HITL") {
		t.Fatalf("expected HITL remediation for AFK protected_paths hit, got %v", rAFK.Remediation)
	}

	// 2. AFK ticket touching protected_paths NOT in allowlist -> FAIL (exit 1) in protected_hits, not violations
	afkNarrowTicket := filepath.Join(tmp, "tkt-afk2.md")
	writeCustomTicket(t, afkNarrowTicket, "tkt-afk2", "AFK", []string{"internal/exports/normal.go"})
	rAFKNarrow := gate.CheckBlastRadiusFromInputs(repo, afkNarrowTicket, handoffPath, schemasDir(t), "", "", []string{"internal/exports/kernel/core.go"})
	if rAFKNarrow.ExitCode != gate.ExitFail {
		t.Fatalf("expected AFK non-allowlisted protected_paths hit to FAIL, got %+v", rAFKNarrow)
	}
	afkNarrowDetails := receiptDetailsJSON(t, rAFKNarrow)
	assertJSONStringSlice(t, afkNarrowDetails, "protected_hits", []string{"internal/exports/kernel/core.go"})
	assertJSONStringSlice(t, afkNarrowDetails, "allowed_files", nil)
	assertJSONStringSlice(t, afkNarrowDetails, "violations", nil)

	// 3. Missing execution_mode fails closed just like AFK
	rMissing := gate.CheckBlastRadiusFromInputs(repo, missingModeTicket, "", "", "", "", []string{"AGENTS.md"})
	if rMissing.ExitCode != gate.ExitFail {
		t.Fatalf("expected missing execution_mode protected_paths hit to FAIL closed, got %+v", rMissing)
	}
	missingDetails := receiptDetailsJSON(t, rMissing)
	assertJSONStringSlice(t, missingDetails, "protected_hits", []string{"AGENTS.md"})
	assertJSONStringSlice(t, missingDetails, "allowed_files", nil)

	// 4. HITL ticket with protected_paths explicitly matched by write_allowlist -> VERIFIED (exit 0) with protected_hits audit record
	rHITLPass := gate.CheckBlastRadiusFromInputs(repo, hitlAllowTicket, handoffPath, schemasDir(t), "", "", []string{"AGENTS.md"})
	if rHITLPass.ExitCode != gate.ExitVerified || rHITLPass.OverallStatus != gate.StatusVerified {
		t.Fatalf("expected HITL allowlisted protected_paths hit to be VERIFIED, got %+v", rHITLPass)
	}
	hitlPassDetails := receiptDetailsJSON(t, rHITLPass)
	assertJSONStringSlice(t, hitlPassDetails, "forbidden_hits", nil)
	assertJSONStringSlice(t, hitlPassDetails, "protected_hits", []string{"AGENTS.md"})
	assertJSONStringSlice(t, hitlPassDetails, "allowed_files", []string{"AGENTS.md"})
	assertJSONStringSlice(t, hitlPassDetails, "violations", nil)

	// 5. Non-protected file on HITL ticket emits deterministic empty [] for protected_hits
	rClean := gate.CheckBlastRadiusFromInputs(repo, hitlAllowTicket, handoffPath, schemasDir(t), "", "", []string{"internal/exports/normal.go"})
	if rClean.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED for normal file, got %+v", rClean)
	}
	cleanDetails := receiptDetailsJSON(t, rClean)
	assertJSONStringSlice(t, cleanDetails, "protected_hits", nil)

	// 6. HITL ticket omitting protected_paths from write_allowlist -> FAIL (exit 1) in violations AND recorded in protected_hits
	rHITLViol := gate.CheckBlastRadiusFromInputs(repo, hitlNarrowTicket, handoffPath, schemasDir(t), "", "", []string{"AGENTS.md"})
	if rHITLViol.ExitCode != gate.ExitFail {
		t.Fatalf("expected HITL non-allowlisted protected_paths hit to FAIL, got %+v", rHITLViol)
	}
	hitlViolDetails := receiptDetailsJSON(t, rHITLViol)
	assertJSONStringSlice(t, hitlViolDetails, "protected_hits", []string{"AGENTS.md"})
	assertJSONStringSlice(t, hitlViolDetails, "allowed_files", nil)
	assertJSONStringSlice(t, hitlViolDetails, "violations", []string{"AGENTS.md"})

	// 7. Forbidden precedence: forbidden_globs AND handoff forbidden_paths ALWAYS fail in forbidden_hits (not protected_hits) even on HITL
	rForbOverlap := gate.CheckBlastRadiusFromInputs(repo, hitlAllowTicket, handoffPath, schemasDir(t), "", "", []string{"internal/exports/secret.go", "infra/iam/policy.tf"})
	if rForbOverlap.ExitCode != gate.ExitFail {
		t.Fatalf("expected HITL forbidden overlap to FAIL, got %+v", rForbOverlap)
	}
	forbDetails := receiptDetailsJSON(t, rForbOverlap)
	assertJSONStringSlice(t, forbDetails, "forbidden_hits", []string{"infra/iam/policy.tf", "internal/exports/secret.go"})
	assertJSONStringSlice(t, forbDetails, "protected_hits", nil)
	assertJSONStringSlice(t, forbDetails, "allowed_files", nil)
	assertJSONStringSlice(t, forbDetails, "violations", nil)

	// 8. Case-sensitive protected_paths: lowercase agents.md does not match AGENTS.md
	rCase := gate.CheckBlastRadiusFromInputs(repo, afkTicket, handoffPath, schemasDir(t), "", "", []string{"agents.md"})
	if rCase.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED for non-matching case agents.md on AFK ticket, got %+v", rCase)
	}

	// 9. CLI invocation enforces protected_paths for AFK (exit 1) and HITL (exit 0)
	if code := run([]string{"blast-radius", "--repo", repo, "--ticket", afkTicket, "--handoff", handoffPath, "--schemas", schemasDir(t), "--changed-files", "AGENTS.md"}); code != gate.ExitFail {
		t.Fatalf("expected CLI exit 1 for AFK protected_paths hit, got %d", code)
	}
	if code := run([]string{"blast-radius", "--repo", repo, "--ticket", hitlAllowTicket, "--handoff", handoffPath, "--schemas", schemasDir(t), "--changed-files", "AGENTS.md"}); code != gate.ExitVerified {
		t.Fatalf("expected CLI exit 0 for HITL allowlisted protected_paths hit, got %d", code)
	}

	// 10. Malformed protected_paths in garden.yaml -> INCONCLUSIVE (exit 2)
	for _, mc := range []struct {
		name string
		yaml string
	}{
		{"null", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths: null\n"},
		{"blank", "schema_version: \"1.0.0\"\nmaturity: \"critical\"\nprotected_paths:\n  - \"  \"\n"},
	} {
		badRepo := filepath.Join(tmp, "bad-br-"+mc.name)
		if err := os.MkdirAll(filepath.Join(badRepo, ".trellis"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(badRepo, ".trellis", "garden.yaml"), []byte(mc.yaml), 0o644); err != nil {
			t.Fatal(err)
		}
		rInc := gate.CheckBlastRadiusFromInputs(badRepo, hitlAllowTicket, handoffPath, schemasDir(t), "", "", []string{"AGENTS.md"})
		if rInc.ExitCode != gate.ExitInconclusive || rInc.OverallStatus != gate.StatusInconclusive {
			t.Fatalf("expected INCONCLUSIVE (exit 2) for malformed %s, got %+v", mc.name, rInc)
		}
	}
}

func TestDiffIntegrityBlocksEphemeralTrellisArtifacts(t *testing.T) {
	makeNewFileDiff := func(path, addedLine string) string {
		return "diff --git a/" + path + " b/" + path + "\n" +
			"new file mode 100644\n" +
			"--- /dev/null\n" +
			"+++ b/" + path + "\n" +
			"@@ -0,0 +1,1 @@\n" +
			"+" + addedLine + "\n"
	}
	makeEmptyNewFileDiff := func(path string) string {
		return "diff --git a/" + path + " b/" + path + "\n" +
			"new file mode 100644\n" +
			"index 0000000..e69de29\n"
	}
	makeDeletedFileDiff := func(path, deletedLine string) string {
		return "diff --git a/" + path + " b/" + path + "\n" +
			"deleted file mode 100644\n" +
			"--- a/" + path + "\n" +
			"+++ /dev/null\n" +
			"@@ -1,1 +0,0 @@\n" +
			"-" + deletedLine + "\n"
	}
	makeEmptyDeletedFileDiff := func(path string) string {
		return "diff --git a/" + path + " b/" + path + "\n" +
			"deleted file mode 100644\n" +
			"index e69de29..0000000\n"
	}

	// 1. Adding or modifying non-.gitkeep files under all 5 ephemeral directories (including .md, nested, ./, uppercase, 0-byte) must FAIL closed.
	blockedCases := []struct {
		name string
		path string
		diff string
	}{
		{"add_handoff", ".trellis/handoffs/handoff.yaml", makeNewFileDiff(".trellis/handoffs/handoff.yaml", "handoff_id: HND-1")},
		{"mod_handoff", ".trellis/handoffs/handoff.yaml", makeUnifiedFileDiff(".trellis/handoffs/handoff.yaml", "owner: dev")},
		{"add_ticket_md", ".trellis/tickets/tkt-0001.md", makeNewFileDiff(".trellis/tickets/tkt-0001.md", "# Ticket 1")},
		{"mod_ticket_md", ".trellis/tickets/tkt-0001.md", makeUnifiedFileDiff(".trellis/tickets/tkt-0001.md", "status: open")},
		{"add_verdict", ".trellis/verdicts/review-skeptic.json", makeNewFileDiff(".trellis/verdicts/review-skeptic.json", `{"verdict":"PASS"}`)},
		{"mod_verdict", ".trellis/verdicts/review-skeptic.json", makeUnifiedFileDiff(".trellis/verdicts/review-skeptic.json", `{"verdict":"BLOCK"}`)},
		{"add_runs_nested", ".trellis/runs/run-1/audit.jsonl", makeNewFileDiff(".trellis/runs/run-1/audit.jsonl", `{"stage":"init"}`)},
		{"mod_runs_nested", ".trellis/runs/run-1/phase-state.json", makeUnifiedFileDiff(".trellis/runs/run-1/phase-state.json", `{"status":"running"}`)},
		{"add_tmp", ".trellis/tmp/diff-integrity.receipt.json", makeNewFileDiff(".trellis/tmp/diff-integrity.receipt.json", `{"check":"diff-integrity"}`)},
		{"mod_tmp", ".trellis/tmp/scratch.txt", makeUnifiedFileDiff(".trellis/tmp/scratch.txt", "temp")},
		{"add_empty_zero_byte", ".trellis/tmp/empty.log", makeEmptyNewFileDiff(".trellis/tmp/empty.log")},
		{"leading_dot_slash", "./.trellis/handoffs/handoff.yaml", makeNewFileDiff("./.trellis/handoffs/handoff.yaml", "handoff_id: HND-2")},
		{"double_dot_slash", "././.trellis/tickets/sub/tkt-0002.md", makeNewFileDiff("././.trellis/tickets/sub/tkt-0002.md", "# Nested")},
		{"uppercase_handoffs", ".TRELLIS/HANDOFFS/Handoff.yaml", makeNewFileDiff(".TRELLIS/HANDOFFS/Handoff.yaml", "handoff_id: HND-3")},
		{"mixed_case_runs", ".Trellis/Runs/Run-42/Audit.jsonl", makeUnifiedFileDiff(".Trellis/Runs/Run-42/Audit.jsonl", "{}")},
	}

	for _, tc := range blockedCases {
		t.Run("block_"+tc.name, func(t *testing.T) {
			r := gate.CheckDiffIntegrity(tc.diff, "base", "head")
			if r.ExitCode != gate.ExitFail || r.OverallStatus != gate.StatusFail {
				t.Fatalf("expected FAIL (exit 1) for %s, got %+v", tc.path, r)
			}
			det := r.Details.(gate.DiffIntegrityDetails)
			if len(det.PolicyAndMigrationViolations) != 1 {
				t.Fatalf("expected 1 PolicyAndMigrationViolation for %s, got %+v", tc.path, det.PolicyAndMigrationViolations)
			}
			v := det.PolicyAndMigrationViolations[0]
			if v.Kind != "ephemeral_trellis_artifact" || v.File != tc.path || v.Line != 1 {
				t.Fatalf("unexpected finding for %s: %+v", tc.path, v)
			}
			if v.Sample == "" {
				t.Fatalf("expected non-empty Sample for %s", tc.path)
			}

			// Verify JSON representation preserves kind and remediation mentions gitignore/untrack.
			detJSON := receiptDetailsJSON(t, r)
			rawViolations, ok := detJSON["policy_and_migration_violations"].([]any)
			if !ok || len(rawViolations) != 1 {
				t.Fatalf("expected 1 JSON policy_and_migration_violations entry, got %v", detJSON["policy_and_migration_violations"])
			}
			firstViol, ok := rawViolations[0].(map[string]any)
			if !ok || firstViol["kind"] != "ephemeral_trellis_artifact" {
				t.Fatalf("expected JSON kind=ephemeral_trellis_artifact, got %v", rawViolations[0])
			}
			remText := strings.ToLower(strings.Join(r.Remediation, " "))
			if !strings.Contains(remText, "ephemeral") || !strings.Contains(remText, "gitignore") || (!strings.Contains(remText, "untrack") && !strings.Contains(remText, "remove")) {
				t.Fatalf("expected explicit ephemeral-artifact remediation, got %v", r.Remediation)
			}
			if strings.Contains(remText, "immutable migrations") {
				t.Fatalf("did not expect migration remediation wording when only ephemeral artifacts failed, got %v", r.Remediation)
			}
		})
	}

	// 2. Combined ephemeral + other policy/migration violation emits both remediation messages.
	combinedDiff := makeNewFileDiff(".trellis/tickets/tkt-9999.md", "# Ephemeral") +
		"diff --git a/deploy/terraform/main.tf b/deploy/terraform/main.tf\n" +
		"--- a/deploy/terraform/main.tf\n" +
		"+++ b/deploy/terraform/main.tf\n" +
		"@@ -10,1 +10,0 @@\n" +
		"-  prevent_destroy = true\n"
	rCombined := gate.CheckDiffIntegrity(combinedDiff, "base", "head")
	if rCombined.ExitCode != gate.ExitFail || rCombined.OverallStatus != gate.StatusFail {
		t.Fatalf("expected combined diff to FAIL, got %+v", rCombined)
	}
	combDet := rCombined.Details.(gate.DiffIntegrityDetails)
	if len(combDet.PolicyAndMigrationViolations) != 2 {
		t.Fatalf("expected 2 PolicyAndMigrationViolations in combined diff, got %+v", combDet.PolicyAndMigrationViolations)
	}
	combRem := strings.ToLower(strings.Join(rCombined.Remediation, "\n"))
	if !strings.Contains(combRem, "prevent_destroy") || !strings.Contains(combRem, "immutable migrations") {
		t.Fatalf("expected existing policy/migration remediation preserved in combined diff, got %v", rCombined.Remediation)
	}
	if !strings.Contains(combRem, "ephemeral") || !strings.Contains(combRem, "gitignore") {
		t.Fatalf("expected ephemeral-artifact remediation included in combined diff, got %v", rCombined.Remediation)
	}

	// 3. Deleting previously committed ephemeral files (+++ /dev/null -> IsDeletedFile == true) PASSES.
	deletedEphemeralPaths := []string{
		".trellis/handoffs/handoff.yaml",
		".trellis/tickets/tkt-0001.md",
		".trellis/verdicts/review-skeptic.json",
		".trellis/runs/run-1/audit.jsonl",
		".trellis/tmp/diff-integrity.receipt.json",
		"./.trellis/handoffs/legacy.yaml",
		".TRELLIS/TICKETS/OLD.MD",
	}
	for _, p := range deletedEphemeralPaths {
		t.Run("allow_delete_"+p, func(t *testing.T) {
			r := gate.CheckDiffIntegrity(makeDeletedFileDiff(p, "old content"), "base", "head")
			if r.ExitCode != gate.ExitVerified || r.OverallStatus != gate.StatusVerified {
				t.Fatalf("expected VERIFIED (exit 0) when deleting %s, got %+v", p, r)
			}
			det := r.Details.(gate.DiffIntegrityDetails)
			if len(det.PolicyAndMigrationViolations) != 0 {
				t.Fatalf("expected 0 violations when deleting %s, got %+v", p, det.PolicyAndMigrationViolations)
			}
		})
	}

	// 4. Unconditional .gitkeep exemption: 0-byte deletion (no +++ /dev/null), 0-byte creation, and non-empty edits PASS.
	gitkeepPaths := []string{
		".trellis/handoffs/.gitkeep",
		".trellis/tickets/.gitkeep",
		".trellis/verdicts/.gitkeep",
		".trellis/runs/.gitkeep",
		".trellis/tmp/.gitkeep",
		".trellis/runs/run-1/.gitkeep",
		"./.trellis/handoffs/.gitkeep",
		".TRELLIS/TMP/.GITKEEP",
	}
	for _, p := range gitkeepPaths {
		t.Run("allow_gitkeep_empty_delete_"+p, func(t *testing.T) {
			r := gate.CheckDiffIntegrity(makeEmptyDeletedFileDiff(p), "base", "head")
			if r.ExitCode != gate.ExitVerified || r.OverallStatus != gate.StatusVerified {
				t.Fatalf("expected VERIFIED (exit 0) for 0-byte delete of %s, got %+v", p, r)
			}
		})
		t.Run("allow_gitkeep_empty_add_"+p, func(t *testing.T) {
			r := gate.CheckDiffIntegrity(makeEmptyNewFileDiff(p), "base", "head")
			if r.ExitCode != gate.ExitVerified || r.OverallStatus != gate.StatusVerified {
				t.Fatalf("expected VERIFIED (exit 0) for 0-byte add of %s, got %+v", p, r)
			}
		})
		t.Run("allow_gitkeep_mod_"+p, func(t *testing.T) {
			r := gate.CheckDiffIntegrity(makeUnifiedFileDiff(p, "# keep"), "base", "head")
			if r.ExitCode != gate.ExitVerified || r.OverallStatus != gate.StatusVerified {
				t.Fatalf("expected VERIFIED (exit 0) for edit of %s, got %+v", p, r)
			}
		})
	}

	// 5. Observations, sibling prefixes, and durable .trellis/ paths PASS and are not flagged.
	allowedPaths := []string{
		".trellis/observations/OBS-1.yaml",
		".trellis/observations/nested/OBS-2.yaml",
		".trellis/handoffs-backup/handoff.yaml",
		".trellis/tickets_archive/tkt-0001.md",
		".trellis/verdicts2/v.json",
		".trellis/runs-old/state.json",
		".trellis/tmp_dir/out.json",
		".trellis/postmortems/PM-2026-0001.yaml",
		".trellis/recipes/tier-2-standard.recipe.yaml",
		".trellis/model-routing.yaml",
		".trellis/baseline.json",
		".trellis/factory-lock.json",
		".trellis/garden.yaml",
	}
	for _, p := range allowedPaths {
		t.Run("allow_path_"+p, func(t *testing.T) {
			r := gate.CheckDiffIntegrity(makeNewFileDiff(p, "key: value"), "base", "head")
			if r.ExitCode != gate.ExitVerified || r.OverallStatus != gate.StatusVerified {
				t.Fatalf("expected VERIFIED (exit 0) for allowed path %s, got %+v", p, r)
			}
			det := r.Details.(gate.DiffIntegrityDetails)
			if len(det.PolicyAndMigrationViolations) != 0 {
				t.Fatalf("expected 0 violations for allowed path %s, got %+v", p, det.PolicyAndMigrationViolations)
			}
		})
	}

	// 6. Live git diff verifies real git rm of 0-byte .gitkeep and non-empty legacy artifact PASS while committing a ticket FAILS.
	tmp := t.TempDir()
	gitRepo := filepath.Join(tmp, "repo")
	for _, dir := range []string{".trellis/handoffs", ".trellis/tickets"} {
		if err := os.MkdirAll(filepath.Join(gitRepo, dir), 0o755); err != nil {
			t.Fatal(err)
		}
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
	if err := os.WriteFile(filepath.Join(gitRepo, ".trellis/handoffs/.gitkeep"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitRepo, ".trellis/handoffs/legacy.yaml"), []byte("handoff_id: HND-OLD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "base")

	runGit("rm", ".trellis/handoffs/.gitkeep", ".trellis/handoffs/legacy.yaml")
	runGit("commit", "-m", "cleanup legacy ephemeral files")
	rCleanup := gate.CheckDiffIntegrityFromInputs(gitRepo, "HEAD~1", "HEAD", "")
	if rCleanup.ExitCode != gate.ExitVerified || rCleanup.OverallStatus != gate.StatusVerified {
		t.Fatalf("expected git rm cleanup of 0-byte .gitkeep and legacy handoff to PASS, got %+v", rCleanup)
	}

	if err := os.WriteFile(filepath.Join(gitRepo, ".trellis/tickets/tkt-0001.md"), []byte("# ephemeral ticket\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".trellis/tickets/tkt-0001.md")
	runGit("commit", "-m", "accidentally commit ticket")
	rCommitTicket := gate.CheckDiffIntegrityFromInputs(gitRepo, "HEAD~1", "HEAD", "")
	if rCommitTicket.ExitCode != gate.ExitFail || rCommitTicket.OverallStatus != gate.StatusFail {
		t.Fatalf("expected committing .trellis/tickets/tkt-0001.md to FAIL, got %+v", rCommitTicket)
	}
	ticketDet := rCommitTicket.Details.(gate.DiffIntegrityDetails)
	if len(ticketDet.PolicyAndMigrationViolations) != 1 || ticketDet.PolicyAndMigrationViolations[0].Kind != "ephemeral_trellis_artifact" {
		t.Fatalf("expected ephemeral_trellis_artifact finding on live git commit, got %+v", ticketDet.PolicyAndMigrationViolations)
	}
}
