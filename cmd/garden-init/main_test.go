package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/garden"
)

func TestInitAuditAndRatchetLifecycle(t *testing.T) {
	tmp := t.TempDir()

	// Greenfield repo initially fails audit
	r0 := garden.AuditGarden(tmp)
	if r0.Mode != "greenfield" || r0.ExitCode != 1 {
		t.Fatalf("expected greenfield GAPS_FOUND, got %+v", r0)
	}

	// Non-destructive init with starters
	initRes, err := garden.InitGarden(tmp, garden.InitOptions{WithStarters: true})
	if err != nil {
		t.Fatalf("InitGarden failed: %v", err)
	}
	if len(initRes.Created) == 0 {
		t.Fatalf("expected created files, got none")
	}

	// Add AGENTS.md (<80L), Go boundary test, CI workflow, and go.mod
	mustWrite(t, filepath.Join(tmp, "go.mod"), "module sample\n\ngo 1.24\n")
	mustWrite(t, filepath.Join(tmp, "AGENTS.md"), "# AGENTS.md\n\n- test: go test ./...\n")
	mustWrite(t, filepath.Join(tmp, "internal/arch_test.go"), "package internal_test\n")
	mustWrite(t, filepath.Join(tmp, ".github/workflows/ci.yml"), "name: CI\n")

	r1 := garden.AuditGarden(tmp)
	if r1.Mode != "brownfield" || r1.OverallStatus != garden.AuditReady || r1.ExitCode != 0 {
		t.Fatalf("expected READY brownfield repo, got %+v", r1)
	}

	// Shrink-only ratchet lifecycle
	rUninit, err := garden.CheckOrTightenRatchet(tmp, "depguard", 12, false)
	if err != nil || rUninit.ExitCode != 1 {
		t.Fatalf("expected FAIL when baseline missing on check, got %+v err=%v", rUninit, err)
	}
	rSeed, err := garden.CheckOrTightenRatchet(tmp, "depguard", 12, true)
	if err != nil || rSeed.ExitCode != 0 || rSeed.NewCeiling != 12 {
		t.Fatalf("expected baseline initialized at 12, got %+v err=%v", rSeed, err)
	}
	rRegress, err := garden.CheckOrTightenRatchet(tmp, "depguard", 13, false)
	if err != nil || rRegress.ExitCode != 1 {
		t.Fatalf("expected FAIL on regression 13 > 12, got %+v err=%v", rRegress, err)
	}
	rTight, err := garden.CheckOrTightenRatchet(tmp, "depguard", 7, true)
	if err != nil || rTight.ExitCode != 0 || rTight.NewCeiling != 7 {
		t.Fatalf("expected tightened ceiling 7, got %+v err=%v", rTight, err)
	}
	rAfterTight, err := garden.CheckOrTightenRatchet(tmp, "depguard", 8, false)
	if err != nil || rAfterTight.ExitCode != 1 {
		t.Fatalf("expected FAIL on 8 > tightened 7, got %+v err=%v", rAfterTight, err)
	}
}

func TestSyncSkillsReadOnlyAndDuplicateCollisionGuard(t *testing.T) {
	factoryRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()

	lock, err := garden.SyncSkills(target, factoryRoot, garden.SyncOptions{
		ReadOnly:   true,
		AllowDirty: true,
	})
	if err != nil {
		t.Fatalf("SyncSkills failed: %v", err)
	}
	if len(lock.Skills) < 10 {
		t.Fatalf("expected >= 10 synced skills, got %d", len(lock.Skills))
	}

	// Ensure synced SKILL.md is read-only
	skillFile := filepath.Join(target, ".agents/skills/review-skeptic/SKILL.md")
	info, err := os.Stat(skillFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("expected read-only file mode, got %o", info.Mode().Perm())
	}

	// Make writable for temp dir cleanup
	_ = filepath.WalkDir(filepath.Join(target, ".agents/skills"), func(p string, d os.DirEntry, err error) error {
		if err == nil {
			if d.IsDir() {
				_ = os.Chmod(p, 0o755)
			} else {
				_ = os.Chmod(p, 0o644)
			}
		}
		return nil
	})

	// Creating .claude/skills triggers duplicate-discovery collision failure
	if err := os.MkdirAll(filepath.Join(target, ".claude/skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := garden.SyncSkills(target, factoryRoot, garden.SyncOptions{AllowDirty: true}); err == nil {
		t.Fatalf("expected duplicate-discovery collision error when .claude/skills exists")
	}
}

func TestPromoteSkillFromInbox(t *testing.T) {
	tmp := t.TempDir()
	inboxSkill := filepath.Join(tmp, "inbox/custom-check")
	mustWrite(t, filepath.Join(inboxSkill, "SKILL.md"), "---\nname: custom-check\ndescription: Checks invariants.\n---\nBody\n")
	fakeFactory := filepath.Join(tmp, "factory")
	if err := os.MkdirAll(filepath.Join(fakeFactory, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := garden.PromoteSkill(inboxSkill, fakeFactory, false)
	if err != nil {
		t.Fatalf("PromoteSkill failed: %v", err)
	}
	if res.SkillName != "custom-check" || res.FilesCopied != 1 {
		t.Fatalf("unexpected promote result: %+v", res)
	}
	if _, err := garden.PromoteSkill(inboxSkill, fakeFactory, false); err == nil {
		t.Fatalf("expected error without --overwrite when skill already exists")
	}
}

func TestGraduatedMaturityAndNestedIaCDetection(t *testing.T) {
	tmp := t.TempDir()
	mustWrite(t, filepath.Join(tmp, "go.mod"), "module hybrid\n\ngo 1.24\n")
	mustWrite(t, filepath.Join(tmp, "docker-compose.yml"), "services: {}\n")
	mustWrite(t, filepath.Join(tmp, "atlas.hcl"), "env \"local\" {}\n")
	mustWrite(t, filepath.Join(tmp, "deploy/terraform/main.tf"), "terraform {}\n")
	mustWrite(t, filepath.Join(tmp, "deploy/terraform/terraform.tfstate"), "{}\n")
	mustWrite(t, filepath.Join(tmp, "deploy/ansible/ansible.cfg"), "[defaults]\n")
	mustWrite(t, filepath.Join(tmp, "deploy/ansible/.ansible-lint"), "profile: safety\n")
	mustWrite(t, filepath.Join(tmp, "AGENTS.md"), "# AGENTS.md\n\n- test: go test ./...\n")

	// Scaffold mvp garden config + .gitignore hygiene
	if _, err := garden.InitGarden(tmp, garden.InitOptions{Maturity: garden.MaturityMVP}); err != nil {
		t.Fatalf("InitGarden mvp failed: %v", err)
	}

	// MVP passes Day-1 Safe Floor even without CI/constraints/feature-map and with WARN on local tfstate
	rMVP := garden.AuditGarden(tmp)
	if rMVP.Maturity != garden.MaturityMVP || rMVP.OverallStatus != garden.AuditReady || rMVP.ExitCode != 0 {
		t.Fatalf("expected mvp READY, got %+v", rMVP)
	}
	wantStacks := map[string]bool{"go": true, "docker": true, "sql-migrations": true, "terraform": true, "ansible": true}
	for _, s := range rMVP.DetectedStacks {
		delete(wantStacks, s)
	}
	if len(wantStacks) != 0 {
		t.Fatalf("missing detected stacks %v in %v", wantStacks, rMVP.DetectedStacks)
	}
	assertCheckStatus(t, rMVP, "layer2_boundary", "PASS")
	assertCheckStatus(t, rMVP, "no_local_tfstate", "WARN")
	assertCheckStatusAndSeverity(t, rMVP, "codeowners_tcb", "WARN", "recommended")

	// Maintained fails due to local tfstate + missing constraints/CI
	rMaint := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
	if rMaint.OverallStatus != garden.AuditGapsFound || rMaint.ExitCode != 1 {
		t.Fatalf("expected maintained GAPS_FOUND, got %+v", rMaint)
	}
	assertCheckStatus(t, rMaint, "no_local_tfstate", "FAIL")
	assertCheckStatusAndSeverity(t, rMaint, "codeowners_tcb", "WARN", "recommended")

	// Remove local tfstate and satisfy maintained requirements
	_ = os.Remove(filepath.Join(tmp, "deploy/terraform/terraform.tfstate"))
	mustWrite(t, filepath.Join(tmp, "constraints.md"), "# constraints\n")
	mustWrite(t, filepath.Join(tmp, ".github/workflows/ci.yml"), "name: CI\n")
	rMaintOK := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
	if rMaintOK.OverallStatus != garden.AuditReady || rMaintOK.ExitCode != 0 {
		t.Fatalf("expected maintained READY after fixes, got %+v", rMaintOK)
	}
	assertCheckStatusAndSeverity(t, rMaintOK, "codeowners_tcb", "WARN", "recommended")

	// Critical fails until toolchain pin + feature-map + CODEOWNERS TCB coverage exist
	rCrit := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
	if rCrit.OverallStatus != garden.AuditGapsFound || rCrit.ExitCode != 1 {
		t.Fatalf("expected critical GAPS_FOUND without feature-map/pin, got %+v", rCrit)
	}
	assertCheckStatusAndSeverity(t, rCrit, "codeowners_tcb", "FAIL", "required")

	mustWrite(t, filepath.Join(tmp, "deploy/terraform/.terraform.lock.hcl"), "# lock\n")
	mustWrite(t, filepath.Join(tmp, "feature-map.md"), "# feature-map\n")
	rCritNoCO := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
	if rCritNoCO.OverallStatus != garden.AuditGapsFound || rCritNoCO.ExitCode != 1 {
		t.Fatalf("expected critical GAPS_FOUND without CODEOWNERS, got %+v", rCritNoCO)
	}
	assertCheckStatusAndSeverity(t, rCritNoCO, "codeowners_tcb", "FAIL", "required")

	mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), "/.github/workflows/ @org/security\n/.trellis/garden.yaml @org/platform\n")
	rCritOK := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
	if rCritOK.OverallStatus != garden.AuditReady || rCritOK.ExitCode != 0 {
		t.Fatalf("expected critical READY, got %+v", rCritOK)
	}
	assertCheckStatusAndSeverity(t, rCritOK, "codeowners_tcb", "PASS", "required")

	// Adding specs/invariants/ requires explicit CODEOWNERS coverage at critical
	mustWrite(t, filepath.Join(tmp, "specs/invariants/safety.qnt"), "// safety invariant\n")
	rCritInvMissing := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
	if rCritInvMissing.OverallStatus != garden.AuditGapsFound || rCritInvMissing.ExitCode != 1 {
		t.Fatalf("expected critical GAPS_FOUND when specs/invariants/ uncovered, got %+v", rCritInvMissing)
	}
	assertCheckStatusAndSeverity(t, rCritInvMissing, "codeowners_tcb", "FAIL", "required")

	mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), "/.github/workflows/ @org/security\n/.trellis/garden.yaml @org/platform\n/specs/invariants/ @org/formal\n")
	rCritInvOK := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
	if rCritInvOK.OverallStatus != garden.AuditReady || rCritInvOK.ExitCode != 0 {
		t.Fatalf("expected critical READY once specs/invariants/ covered, got %+v", rCritInvOK)
	}
	assertCheckStatusAndSeverity(t, rCritInvOK, "codeowners_tcb", "PASS", "required")

	// Invalid maturity fails closed with exit 2
	rBad := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: "invalid"})
	if rBad.OverallStatus != garden.AuditInconclusive || rBad.ExitCode != 2 {
		t.Fatalf("expected INCONCLUSIVE exit 2 for invalid maturity, got %+v", rBad)
	}
}

func TestCodeownersTCBCheck(t *testing.T) {
	setupBase := func(t *testing.T) string {
		t.Helper()
		tmp := t.TempDir()
		if _, err := garden.InitGarden(tmp, garden.InitOptions{Maturity: garden.MaturityCritical, WithStarters: true}); err != nil {
			t.Fatalf("InitGarden failed: %v", err)
		}
		mustWrite(t, filepath.Join(tmp, "go.mod"), "module sample\n\ngo 1.24\n")
		mustWrite(t, filepath.Join(tmp, "AGENTS.md"), "# AGENTS.md\n\n- test: go test ./...\n")
		mustWrite(t, filepath.Join(tmp, "internal/arch_test.go"), "package internal_test\n")
		mustWrite(t, filepath.Join(tmp, ".github/workflows/ci.yml"), "name: CI\n")
		mustWrite(t, filepath.Join(tmp, "bin/hermit"), "#!/bin/sh\n")
		mustWrite(t, filepath.Join(tmp, "feature-map.md"), "# feature-map\n")
		return tmp
	}

	t.Run("missing_both_remediation_and_graduated_severity", func(t *testing.T) {
		tmp := setupBase(t)
		for _, tc := range []struct {
			maturity   string
			wantStatus string
			wantSev    string
			wantExit   int
		}{
			{garden.MaturityMVP, "WARN", "recommended", 0},
			{garden.MaturityMaintained, "WARN", "recommended", 0},
			{garden.MaturityCritical, "FAIL", "required", 1},
		} {
			r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: tc.maturity})
			if r.ExitCode != tc.wantExit {
				t.Fatalf("maturity=%s: got exit %d, want %d (report=%+v)", tc.maturity, r.ExitCode, tc.wantExit, r)
			}
			chk := assertCheckStatusAndSeverity(t, r, "codeowners_tcb", tc.wantStatus, tc.wantSev)
			if !strings.Contains(chk.Remediation, ".github/CODEOWNERS") || !strings.Contains(chk.Remediation, "CODEOWNERS") {
				t.Fatalf("expected remediation naming both .github/CODEOWNERS and CODEOWNERS, got %q", chk.Remediation)
			}
		}
	})

	t.Run("comment_only_and_ownerless_lines_rejected", func(t *testing.T) {
		tmp := setupBase(t)
		mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), strings.Join([]string{
			"# Commented out rules must not count",
			"# /.github/workflows/ @org/sec",
			"   ",
			"/.github/workflows/ # @org/sec",
			"/.trellis/garden.yaml",
		}, "\n")+"\n")
		r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
		if r.ExitCode != 1 || r.OverallStatus != garden.AuditGapsFound {
			t.Fatalf("expected GAPS_FOUND for comment-only/ownerless CODEOWNERS, got %+v", r)
		}
		assertCheckStatusAndSeverity(t, r, "codeowners_tcb", "FAIL", "required")
	})

	t.Run("bare_wildcard_rejected", func(t *testing.T) {
		for _, rule := range []string{
			"* @org/maintainers\n",
			"/* @org/maintainers\n",
			"** @org/maintainers\n",
			"/** @org/maintainers\n",
			"**/* @org/maintainers\n",
		} {
			tmp := setupBase(t)
			mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), rule)
			r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
			if r.ExitCode != 1 || r.OverallStatus != garden.AuditGapsFound {
				t.Fatalf("rule %q: expected GAPS_FOUND, got %+v", rule, r)
			}
			assertCheckStatusAndSeverity(t, r, "codeowners_tcb", "FAIL", "required")
		}
	})

	t.Run("partial_coverage_reports_missing_paths", func(t *testing.T) {
		tmp := setupBase(t)
		mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), ".github/workflows/ @org/sec\n")
		r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
		chk := assertCheckStatusAndSeverity(t, r, "codeowners_tcb", "FAIL", "required")
		if !strings.Contains(chk.Detail, ".trellis/garden.yaml") {
			t.Fatalf("expected detail mentioning .trellis/garden.yaml, got %q", chk.Detail)
		}

		mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), ".trellis/garden.yaml @org/platform\n")
		r2 := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
		chk2 := assertCheckStatusAndSeverity(t, r2, "codeowners_tcb", "FAIL", "required")
		if !strings.Contains(chk2.Detail, ".github/workflows") {
			t.Fatalf("expected detail mentioning .github/workflows, got %q", chk2.Detail)
		}

		// Non-recursive .github/* does not cover nested .github/workflows/ci.yml,
		// and trailing-slash .trellis/garden.yaml/ only matches a directory, not the file.
		mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), ".github/* @org/sec\n.trellis/garden.yaml/ @org/platform\n")
		r3 := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
		chk3 := assertCheckStatusAndSeverity(t, r3, "codeowners_tcb", "FAIL", "required")
		if !strings.Contains(chk3.Detail, ".github/workflows") || !strings.Contains(chk3.Detail, ".trellis/garden.yaml") {
			t.Fatalf("expected both missing TCB paths in detail, got %q", chk3.Detail)
		}
	})

	t.Run("inline_comments_and_leading_slash_and_globs_pass", func(t *testing.T) {
		cases := []struct {
			name    string
			content string
		}{
			{
				name:    "leading_slash_and_inline_comments",
				content: "/.github/workflows/ @org/sec # workflows\n/.trellis/garden.yaml @org/platform # config\n",
			},
			{
				name:    "directory_prefixes",
				content: ".github/ @org/sec\n.trellis/ @org/platform\n",
			},
			{
				name:    "explicit_globs",
				content: ".github/workflows/*.yml @org/sec\n.trellis/*.yaml @org/platform\n",
			},
			{
				name:    "double_star_globs",
				content: ".github/workflows/** @org/sec\n.trellis/** @org/platform\n",
			},
			{
				name:    "bare_path_names",
				content: ".github/workflows @org/sec\n.trellis/garden.yaml @org/platform\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tmp := setupBase(t)
				mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), tc.content)
				r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
				if r.ExitCode != 0 || r.OverallStatus != garden.AuditReady {
					t.Fatalf("expected READY, got %+v", r)
				}
				assertCheckStatusAndSeverity(t, r, "codeowners_tcb", "PASS", "required")
			})
		}
	})

	t.Run("root_codeowners_fallback_and_github_precedence", func(t *testing.T) {
		// Root CODEOWNERS works when .github/CODEOWNERS is absent
		tmp := setupBase(t)
		mustWrite(t, filepath.Join(tmp, "CODEOWNERS"), ".github/workflows/* @org/sec\n.trellis/garden.yaml @org/platform\n")
		r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
		if r.ExitCode != 0 || r.OverallStatus != garden.AuditReady {
			t.Fatalf("expected READY via root CODEOWNERS, got %+v", r)
		}
		assertCheckStatusAndSeverity(t, r, "codeowners_tcb", "PASS", "required")

		// .github/CODEOWNERS as a directory is not a regular file, so falls back to root CODEOWNERS
		tmpDirCase := setupBase(t)
		if err := os.MkdirAll(filepath.Join(tmpDirCase, ".github/CODEOWNERS"), 0o755); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(tmpDirCase, "CODEOWNERS"), ".github/workflows/ @org/sec\n.trellis/garden.yaml @org/platform\n")
		rDir := garden.AuditGardenWithOptions(tmpDirCase, garden.AuditOptions{Maturity: garden.MaturityCritical})
		if rDir.ExitCode != 0 || rDir.OverallStatus != garden.AuditReady {
			t.Fatalf("expected READY fallback when .github/CODEOWNERS is a directory, got %+v", rDir)
		}
		assertCheckStatusAndSeverity(t, rDir, "codeowners_tcb", "PASS", "required")

		// When .github/CODEOWNERS exists as a regular file, it takes precedence over root CODEOWNERS
		mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), "* @org/all\n")
		rPrec := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
		if rPrec.ExitCode != 1 || rPrec.OverallStatus != garden.AuditGapsFound {
			t.Fatalf("expected .github/CODEOWNERS precedence to fail despite valid root CODEOWNERS, got %+v", rPrec)
		}
		assertCheckStatusAndSeverity(t, rPrec, "codeowners_tcb", "FAIL", "required")
	})

	t.Run("specs_invariants_conditional_requirement", func(t *testing.T) {
		tmp := setupBase(t)
		mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), ".github/workflows/ @org/sec\n.trellis/garden.yaml @org/platform\n")

		// If specs/invariants is a regular file (not a directory), it is not required
		mustWrite(t, filepath.Join(tmp, "specs/invariants"), "not a dir\n")
		rFile := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
		assertCheckStatusAndSeverity(t, rFile, "codeowners_tcb", "PASS", "required")

		// Replace with specs/invariants directory: now required
		_ = os.Remove(filepath.Join(tmp, "specs/invariants"))
		mustWrite(t, filepath.Join(tmp, "specs/invariants/safety.qnt"), "module safety {}\n")
		rUncovered := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
		if rUncovered.ExitCode != 1 || rUncovered.OverallStatus != garden.AuditGapsFound {
			t.Fatalf("expected GAPS_FOUND when specs/invariants/ uncovered, got %+v", rUncovered)
		}
		chk := assertCheckStatusAndSeverity(t, rUncovered, "codeowners_tcb", "FAIL", "required")
		if !strings.Contains(chk.Detail, "specs/invariants") {
			t.Fatalf("expected detail mentioning specs/invariants, got %q", chk.Detail)
		}

		// Covering specs/invariants/ makes it PASS
		mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), ".github/workflows/ @org/sec\n.trellis/garden.yaml @org/platform\nspecs/invariants/* @org/formal\n")
		rCovered := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
		if rCovered.ExitCode != 0 || rCovered.OverallStatus != garden.AuditReady {
			t.Fatalf("expected READY when specs/invariants/ covered, got %+v", rCovered)
		}
		assertCheckStatusAndSeverity(t, rCovered, "codeowners_tcb", "PASS", "required")

		// Verify serialized JSON has exact schema fields for codeowners_tcb
		raw, err := json.Marshal(rCovered)
		if err != nil {
			t.Fatalf("marshal report: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("unmarshal report: %v", err)
		}
		checks, ok := decoded["checks"].([]any)
		if !ok || len(checks) == 0 {
			t.Fatalf("expected non-empty checks array in JSON report")
		}
		found := false
		for _, item := range checks {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if m["id"] == "codeowners_tcb" {
				found = true
				if len(m) != 5 {
					t.Fatalf("expected exactly 5 keys in AuditCheck (additionalProperties: false), got %v", m)
				}
				if detail, _ := m["detail"].(string); detail == "" {
					t.Fatalf("expected non-empty detail")
				}
			}
		}
		if !found {
			t.Fatalf("codeowners_tcb not found in marshaled checks")
		}
	})
}

func assertCheckStatus(t *testing.T, r garden.ReadinessReport, id, want string) {
	t.Helper()
	for _, c := range r.Checks {
		if c.ID == id {
			if c.Status != want {
				t.Fatalf("check %s: got status %s, want %s (detail=%s)", id, c.Status, want, c.Detail)
			}
			return
		}
	}
	t.Fatalf("check %s not found in report: %+v", id, r.Checks)
}

func assertCheckStatusAndSeverity(t *testing.T, r garden.ReadinessReport, id, wantStatus, wantSeverity string) garden.AuditCheck {
	t.Helper()
	for _, c := range r.Checks {
		if c.ID == id {
			if c.Status != wantStatus {
				t.Fatalf("check %s: got status %s, want %s (detail=%s)", id, c.Status, wantStatus, c.Detail)
			}
			if c.Severity != wantSeverity {
				t.Fatalf("check %s: got severity %s, want %s (detail=%s)", id, c.Severity, wantSeverity, c.Detail)
			}
			return c
		}
	}
	t.Fatalf("check %s not found in report: %+v", id, r.Checks)
	return garden.AuditCheck{}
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
