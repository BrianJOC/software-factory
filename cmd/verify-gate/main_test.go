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
