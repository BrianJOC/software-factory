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

func TestGardenConfigProtectedPathsAndSchema(t *testing.T) {
	setupReadyRepo := func(t *testing.T) string {
		t.Helper()
		tmp := t.TempDir()
		mustWrite(t, filepath.Join(tmp, "go.mod"), "module sample\n\ngo 1.24\n")
		mustWrite(t, filepath.Join(tmp, "AGENTS.md"), "# AGENTS.md\n\n- test: go test ./...\n")
		mustWrite(t, filepath.Join(tmp, "constraints.md"), "# constraints\n")
		mustWrite(t, filepath.Join(tmp, "internal/arch_test.go"), "package internal_test\n")
		mustWrite(t, filepath.Join(tmp, ".github/workflows/ci.yml"), "name: CI\n")
		mustWrite(t, filepath.Join(tmp, ".gitignore"), strings.Join([]string{
			".env",
			".trellis/handoffs/",
			".trellis/tickets/",
			".trellis/verdicts/",
			".trellis/observations/",
			".trellis/runs/",
			".trellis/tmp/",
		}, "\n")+"\n")
		for _, d := range []string{".trellis/postmortems"} {
			if err := os.MkdirAll(filepath.Join(tmp, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return tmp
	}

	t.Run("schema_contract_and_valid_protected_paths", func(t *testing.T) {
		schemaPath, err := filepath.Abs("../../schemas/garden-config.schema.json")
		if err != nil {
			t.Fatal(err)
		}
		rawSchema, err := os.ReadFile(schemaPath)
		if err != nil {
			t.Fatalf("read schema: %v", err)
		}
		var schemaDoc map[string]any
		if err := json.Unmarshal(rawSchema, &schemaDoc); err != nil {
			t.Fatalf("parse schema JSON: %v", err)
		}
		if ap, ok := schemaDoc["additionalProperties"].(bool); !ok || ap {
			t.Fatalf("expected additionalProperties=false, got %v", schemaDoc["additionalProperties"])
		}
		reqRaw, ok := schemaDoc["required"].([]any)
		if !ok || len(reqRaw) != 2 || reqRaw[0] != "schema_version" || reqRaw[1] != "maturity" {
			t.Fatalf("expected required=[schema_version, maturity], got %v", schemaDoc["required"])
		}
		props, ok := schemaDoc["properties"].(map[string]any)
		if !ok {
			t.Fatalf("expected properties map in schema")
		}
		ppSchema, ok := props["protected_paths"].(map[string]any)
		if !ok {
			t.Fatalf("expected protected_paths property in schemas/garden-config.schema.json")
		}
		if ppSchema["type"] != "array" {
			t.Fatalf("expected protected_paths.type=array, got %v", ppSchema["type"])
		}
		itemsSchema, ok := ppSchema["items"].(map[string]any)
		if !ok || itemsSchema["type"] != "string" || itemsSchema["minLength"] != float64(1) {
			t.Fatalf("expected protected_paths.items={type:string, minLength:1}, got %v", ppSchema["items"])
		}

		tmp := setupReadyRepo(t)
		mustWrite(t, filepath.Join(tmp, ".trellis/garden.yaml"), strings.Join([]string{
			`schema_version: "1.0.0"`,
			`maturity: "maintained"`,
			`protected_paths:`,
			`  - "specs/invariants/**"`,
			`  - "pkg/Auth/**"`,
		}, "\n")+"\n")

		cfg, found, err := garden.LoadGardenConfig(tmp)
		if err != nil || !found {
			t.Fatalf("LoadGardenConfig valid protected_paths: found=%v err=%v", found, err)
		}
		if len(cfg.ProtectedPaths) != 2 || cfg.ProtectedPaths[0] != "specs/invariants/**" || cfg.ProtectedPaths[1] != "pkg/Auth/**" {
			t.Fatalf("expected cfg.ProtectedPaths=[specs/invariants/** pkg/Auth/**], got %v", cfg.ProtectedPaths)
		}
		rawCfg, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("marshal cfg: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(rawCfg, &decoded); err != nil {
			t.Fatalf("unmarshal cfg: %v", err)
		}
		for k := range decoded {
			if _, allowed := props[k]; !allowed {
				t.Fatalf("marshaled GardenConfig key %q violates schema additionalProperties: false", k)
			}
		}
		rawPP, ok := decoded["protected_paths"].([]any)
		if !ok || len(rawPP) != 2 || rawPP[0] != "specs/invariants/**" || rawPP[1] != "pkg/Auth/**" {
			t.Fatalf("expected protected_paths in marshaled GardenConfig, got %v", decoded["protected_paths"])
		}
		for i, item := range rawPP {
			s, ok := item.(string)
			if !ok || len([]rune(s)) < 1 {
				t.Fatalf("protected_paths[%d] violates schema items constraint: %v", i, item)
			}
		}

		r := garden.AuditGarden(tmp)
		if r.OverallStatus != garden.AuditReady || r.ExitCode != 0 {
			t.Fatalf("expected READY with valid protected_paths, got %+v", r)
		}
		if code := run([]string{"audit", "--target", tmp, "--json"}); code != 0 {
			t.Fatalf("CLI garden-init audit exit=%d, want 0", code)
		}
	})

	t.Run("missing_omitted_and_empty_protected_paths_succeed", func(t *testing.T) {
		tmpMissing := t.TempDir()
		cfg, found, err := garden.LoadGardenConfig(tmpMissing)
		if err != nil || found || len(cfg.ProtectedPaths) != 0 {
			t.Fatalf("missing garden.yaml: found=%v protected=%v err=%v", found, cfg.ProtectedPaths, err)
		}
		if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), "protected_paths") {
			t.Fatalf("expected omitted protected_paths in JSON, got %s", string(raw))
		}

		tmpOmitted := t.TempDir()
		mustWrite(t, filepath.Join(tmpOmitted, ".trellis/garden.yaml"), "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\n")
		cfg, found, err = garden.LoadGardenConfig(tmpOmitted)
		if err != nil || !found || len(cfg.ProtectedPaths) != 0 {
			t.Fatalf("omitted protected_paths: found=%v protected=%v err=%v", found, cfg.ProtectedPaths, err)
		}
		if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), "protected_paths") {
			t.Fatalf("expected omitted protected_paths in JSON, got %s", string(raw))
		}

		tmpEmpty := t.TempDir()
		mustWrite(t, filepath.Join(tmpEmpty, ".trellis/garden.yaml"), "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths: []\n")
		cfg, found, err = garden.LoadGardenConfig(tmpEmpty)
		if err != nil || !found || len(cfg.ProtectedPaths) != 0 {
			t.Fatalf("empty protected_paths []: found=%v protected=%v err=%v", found, cfg.ProtectedPaths, err)
		}
		if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), "protected_paths") {
			t.Fatalf("expected empty protected_paths omitted via omitempty, got %s", string(raw))
		}
	})

	t.Run("malformed_and_blank_protected_paths_fail_closed", func(t *testing.T) {
		cases := []struct {
			name string
			yaml string
		}{
			{
				name: "explicit_null",
				yaml: "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths: null\n",
			},
			{
				name: "empty_block_null",
				yaml: "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths:\n",
			},
			{
				name: "scalar_string",
				yaml: "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths: \"specs/invariants/**\"\n",
			},
			{
				name: "scalar_bool",
				yaml: "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths: true\n",
			},
			{
				name: "object_value",
				yaml: "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths: {}\n",
			},
			{
				name: "non_string_int_item",
				yaml: "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths:\n  - 123\n",
			},
			{
				name: "non_string_bool_item",
				yaml: "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths:\n  - true\n",
			},
			{
				name: "non_string_null_item",
				yaml: "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths:\n  - null\n",
			},
			{
				name: "empty_string_item",
				yaml: "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths:\n  - \"\"\n",
			},
			{
				name: "whitespace_only_item",
				yaml: "schema_version: \"1.0.0\"\nmaturity: \"maintained\"\nprotected_paths:\n  - \"   \\t  \"\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tmp := setupReadyRepo(t)
				mustWrite(t, filepath.Join(tmp, ".trellis/garden.yaml"), tc.yaml)

				if _, _, err := garden.LoadGardenConfig(tmp); err == nil {
					t.Fatalf("%s: expected LoadGardenConfig error, got nil", tc.name)
				}
				r := garden.AuditGarden(tmp)
				if r.OverallStatus != garden.AuditInconclusive || r.ExitCode != 2 {
					t.Fatalf("%s: expected INCONCLUSIVE exit 2, got %+v", tc.name, r)
				}
				assertCheckStatusAndSeverity(t, r, "garden_config", "FAIL", "required")
				if code := run([]string{"audit", "--target", tmp, "--json"}); code != 2 {
					t.Fatalf("%s: CLI garden-init audit exit=%d, want 2", tc.name, code)
				}
			})
		}
	})
}

func TestPolyglotBoundaryAndToolchainDiscovery(t *testing.T) {
	setupMaintainedBase := func(t *testing.T) string {
		t.Helper()
		tmp := t.TempDir()
		mustWrite(t, filepath.Join(tmp, "go.mod"), "module polyglot\n\ngo 1.24\n")
		mustWrite(t, filepath.Join(tmp, "AGENTS.md"), "# AGENTS.md\n\n- test: go test ./...\n")
		mustWrite(t, filepath.Join(tmp, "constraints.md"), "# constraints\n")
		mustWrite(t, filepath.Join(tmp, ".github/workflows/ci.yml"), "name: CI\n")
		mustWrite(t, filepath.Join(tmp, ".gitignore"), strings.Join([]string{
			".env",
			".claude/settings.local.json",
			".trellis/handoffs/",
			".trellis/tickets/",
			".trellis/verdicts/",
			".trellis/observations/",
			".trellis/runs/",
			".trellis/tmp/",
		}, "\n")+"\n")
		mustWrite(t, filepath.Join(tmp, "feature-map.md"), "# feature-map\n")
		mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), "/.github/workflows/ @org/sec\n/.trellis/garden.yaml @org/platform\n")
		for _, d := range []string{".trellis/handoffs", ".trellis/tickets", ".trellis/verdicts", ".trellis/postmortems"} {
			if err := os.MkdirAll(filepath.Join(tmp, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return tmp
	}

	t.Run("nested_go_arch_test_depth_2_and_depth_3", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			rel  string
		}{
			{name: "depth_2", rel: "services/internal/arch_test.go"},
			{name: "depth_3", rel: "apps/api/internal/arch_test.go"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tmp := setupMaintainedBase(t)
				mustWrite(t, filepath.Join(tmp, filepath.FromSlash(tc.rel)), "package internal_test\n")
				r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
				if r.OverallStatus != garden.AuditReady || r.ExitCode != 0 {
					t.Fatalf("%s: expected READY, got %+v", tc.rel, r)
				}
				chk := assertCheckStatusAndSeverity(t, r, "layer2_boundary", "PASS", "required")
				wantDetail := "boundary config found: " + tc.rel
				if chk.Detail != wantDetail {
					t.Fatalf("got detail %q, want %q", chk.Detail, wantDetail)
				}
			})
		}

		// Depth 4 and skipWalkDirs must remain excluded.
		for _, rel := range []string{
			"a/b/c/internal/arch_test.go",
			"vendor/svc/internal/arch_test.go",
		} {
			tmp := setupMaintainedBase(t)
			mustWrite(t, filepath.Join(tmp, filepath.FromSlash(rel)), "package internal_test\n")
			r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
			assertCheckStatusAndSeverity(t, r, "layer2_boundary", "FAIL", "required")
		}
	})

	t.Run("rejects_bare_and_non_internal_arch_test", func(t *testing.T) {
		for _, rel := range []string{
			"arch_test.go",
			"foo/arch_test.go",
			"pkg/cpu/arch_test.go",
			"pkg/myinternal/arch_test.go",
		} {
			t.Run(rel, func(t *testing.T) {
				tmp := setupMaintainedBase(t)
				mustWrite(t, filepath.Join(tmp, filepath.FromSlash(rel)), "package arch_test\n")
				r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
				if r.OverallStatus != garden.AuditGapsFound || r.ExitCode != 1 {
					t.Fatalf("%s: expected GAPS_FOUND, got %+v", rel, r)
				}
				assertCheckStatusAndSeverity(t, r, "layer2_boundary", "FAIL", "required")
			})
		}
	})

	t.Run("nested_polyglot_linter_configs_and_precedence", func(t *testing.T) {
		for _, rel := range []string{
			"python/tach.toml",
			"services/.golangci.yml",
			"services/.golangci.yaml",
			"web/.dependency-cruiser.js",
			"web/.dependency-cruiser.cjs",
			"web/.dependency-cruiser.json",
		} {
			t.Run(rel, func(t *testing.T) {
				tmp := setupMaintainedBase(t)
				mustWrite(t, filepath.Join(tmp, filepath.FromSlash(rel)), "# config\n")
				r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
				if r.OverallStatus != garden.AuditReady || r.ExitCode != 0 {
					t.Fatalf("%s: expected READY, got %+v", rel, r)
				}
				chk := assertCheckStatusAndSeverity(t, r, "layer2_boundary", "PASS", "required")
				wantDetail := "boundary config found: " + rel
				if chk.Detail != wantDetail {
					t.Fatalf("got detail %q, want %q", chk.Detail, wantDetail)
				}
			})
		}

		// Deterministic lexicographical sorting across nested hits.
		tmpLex := setupMaintainedBase(t)
		mustWrite(t, filepath.Join(tmpLex, "web/.dependency-cruiser.js"), "module.exports = {}\n")
		mustWrite(t, filepath.Join(tmpLex, "python/tach.toml"), "source_root = '.'\n")
		rLex := garden.AuditGardenWithOptions(tmpLex, garden.AuditOptions{Maturity: garden.MaturityMaintained})
		chkLex := assertCheckStatusAndSeverity(t, rLex, "layer2_boundary", "PASS", "required")
		if chkLex.Detail != "boundary config found: python/tach.toml" {
			t.Fatalf("expected deterministic lexicographical first hit python/tach.toml, got %q", chkLex.Detail)
		}

		// Root candidate precedence over nested hit.
		mustWrite(t, filepath.Join(tmpLex, "tach.toml"), "source_root = '.'\n")
		rRoot := garden.AuditGardenWithOptions(tmpLex, garden.AuditOptions{Maturity: garden.MaturityMaintained})
		chkRoot := assertCheckStatusAndSeverity(t, rRoot, "layer2_boundary", "PASS", "required")
		if chkRoot.Detail != "boundary config found: tach.toml" {
			t.Fatalf("expected root candidate tach.toml precedence, got %q", chkRoot.Detail)
		}
	})

	t.Run("nested_uv_lock_depth_1_2_and_depth_3_exclusion", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			rel  string
		}{
			{name: "depth_1", rel: "python/uv.lock"},
			{name: "depth_2", rel: "services/python/uv.lock"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tmp := setupMaintainedBase(t)
				mustWrite(t, filepath.Join(tmp, "internal/arch_test.go"), "package internal_test\n")
				mustWrite(t, filepath.Join(tmp, filepath.FromSlash(tc.rel)), "version = 1\n")
				r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
				if r.OverallStatus != garden.AuditReady || r.ExitCode != 0 {
					t.Fatalf("%s: expected critical READY, got %+v", tc.rel, r)
				}
				chk := assertCheckStatusAndSeverity(t, r, "toolchain_pinned", "PASS", "required")
				wantDetail := "pinned toolchain: " + tc.rel
				if chk.Detail != wantDetail {
					t.Fatalf("got detail %q, want %q", chk.Detail, wantDetail)
				}
			})
		}

		for _, rel := range []string{
			"a/b/c/uv.lock",
			".venv/uv.lock",
		} {
			t.Run("excluded_"+rel, func(t *testing.T) {
				tmp := setupMaintainedBase(t)
				mustWrite(t, filepath.Join(tmp, "internal/arch_test.go"), "package internal_test\n")
				mustWrite(t, filepath.Join(tmp, filepath.FromSlash(rel)), "version = 1\n")
				r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
				if r.OverallStatus != garden.AuditGapsFound || r.ExitCode != 1 {
					t.Fatalf("%s: expected critical GAPS_FOUND, got %+v", rel, r)
				}
				assertCheckStatusAndSeverity(t, r, "toolchain_pinned", "FAIL", "required")
			})
		}
	})
}

func TestInitGardenEphemeralGitignoreAndGitkeepHygiene(t *testing.T) {
	t.Run("fresh_repo_scaffolds_durable_gitkeep_only_and_ephemeral_gitignore", func(t *testing.T) {
		tmp := t.TempDir()
		res, err := garden.InitGarden(tmp, garden.InitOptions{})
		if err != nil {
			t.Fatalf("InitGarden failed: %v", err)
		}

		// Durable .trellis/postmortems/.gitkeep must exist and be reported in Created.
		postmortemsKeep := filepath.Join(tmp, ".trellis/postmortems/.gitkeep")
		if info, err := os.Stat(postmortemsKeep); err != nil || info.IsDir() {
			t.Fatalf("expected .trellis/postmortems/.gitkeep file, err=%v", err)
		}
		assertContains(t, res.Created, ".trellis/postmortems/.gitkeep")

		// Ephemeral directories must exist on disk without .gitkeep and be reported with trailing slash.
		ephemeralDirs := []string{
			".trellis/handoffs",
			".trellis/tickets",
			".trellis/verdicts",
			".trellis/observations",
		}
		for _, d := range ephemeralDirs {
			info, err := os.Stat(filepath.Join(tmp, filepath.FromSlash(d)))
			if err != nil || !info.IsDir() {
				t.Fatalf("expected ephemeral directory %s to exist on disk, err=%v", d, err)
			}
			if _, err := os.Stat(filepath.Join(tmp, filepath.FromSlash(d), ".gitkeep")); !os.IsNotExist(err) {
				t.Fatalf("must not create .gitkeep inside ephemeral dir %s, stat err=%v", d, err)
			}
			assertContains(t, res.Created, d+"/")
		}

		// .gitignore must contain all 7 default .trellis/ entries.
		rawGI, err := os.ReadFile(filepath.Join(tmp, ".gitignore"))
		if err != nil {
			t.Fatalf("read .gitignore: %v", err)
		}
		giLines := map[string]int{}
		for _, line := range strings.Split(string(rawGI), "\n") {
			giLines[strings.TrimSpace(line)]++
		}
		wantEntries := []string{
			".trellis/handoffs/",
			".trellis/tickets/",
			".trellis/verdicts/",
			".trellis/observations/",
			".trellis/tmp/",
			".trellis/runs/",
			".trellis/readiness-report.json",
		}
		for _, entry := range wantEntries {
			if giLines[entry] != 1 {
				t.Fatalf("expected .gitignore entry %q exactly once, got %d in:\n%s", entry, giLines[entry], string(rawGI))
			}
		}

		// Second InitGarden invocation must be idempotent: zero new Created, all Preserved.
		res2, err := garden.InitGarden(tmp, garden.InitOptions{})
		if err != nil {
			t.Fatalf("second InitGarden failed: %v", err)
		}
		if len(res2.Created) != 0 {
			t.Fatalf("expected idempotent re-init with 0 Created, got %v", res2.Created)
		}
		assertContains(t, res2.Preserved, ".trellis/postmortems/.gitkeep")
		assertContains(t, res2.Preserved, ".gitignore")
		for _, d := range ephemeralDirs {
			assertContains(t, res2.Preserved, d+"/")
		}
	})

	t.Run("brownfield_preserves_existing_ephemeral_gitkeep_and_deduplicates_gitignore", func(t *testing.T) {
		tmp := t.TempDir()
		mustWrite(t, filepath.Join(tmp, ".trellis/handoffs/.gitkeep"), "")
		mustWrite(t, filepath.Join(tmp, ".gitignore"), ".env\n.trellis/handoffs/\n")

		res, err := garden.InitGarden(tmp, garden.InitOptions{})
		if err != nil {
			t.Fatalf("InitGarden on brownfield failed: %v", err)
		}

		// Existing .trellis/handoffs/.gitkeep must never be deleted.
		if _, err := os.Stat(filepath.Join(tmp, ".trellis/handoffs/.gitkeep")); err != nil {
			t.Fatalf("brownfield .trellis/handoffs/.gitkeep was unexpectedly removed: %v", err)
		}
		assertContains(t, res.Preserved, ".trellis/handoffs/")

		// Other ephemeral dirs must still not get .gitkeep files created.
		for _, d := range []string{".trellis/tickets", ".trellis/verdicts", ".trellis/observations"} {
			if _, err := os.Stat(filepath.Join(tmp, filepath.FromSlash(d), ".gitkeep")); !os.IsNotExist(err) {
				t.Fatalf("must not create .gitkeep inside %s", d)
			}
			assertContains(t, res.Created, d+"/")
		}

		// .trellis/handoffs/ must appear only once in .gitignore; remaining entries appended.
		rawGI, err := os.ReadFile(filepath.Join(tmp, ".gitignore"))
		if err != nil {
			t.Fatalf("read .gitignore: %v", err)
		}
		counts := map[string]int{}
		for _, line := range strings.Split(string(rawGI), "\n") {
			counts[strings.TrimSpace(line)]++
		}
		for _, entry := range []string{
			".trellis/handoffs/",
			".trellis/tickets/",
			".trellis/verdicts/",
			".trellis/observations/",
			".trellis/tmp/",
			".trellis/runs/",
			".trellis/readiness-report.json",
		} {
			if counts[entry] != 1 {
				t.Fatalf("expected %q exactly once, got %d in:\n%s", entry, counts[entry], string(rawGI))
			}
		}
	})
}

func TestAuditFreshCloneAndEphemeralGitignore(t *testing.T) {
	fullEphemeralGI := strings.Join([]string{
		".env",
		".claude/settings.local.json",
		".trellis/handoffs/",
		".trellis/tickets/",
		".trellis/verdicts/",
		".trellis/observations/",
		".trellis/runs/",
		".trellis/tmp/",
	}, "\n") + "\n"

	setupFreshClone := func(t *testing.T) string {
		t.Helper()
		tmp := t.TempDir()
		mustWrite(t, filepath.Join(tmp, "go.mod"), "module freshclone\n\ngo 1.24\n")
		mustWrite(t, filepath.Join(tmp, "AGENTS.md"), "# AGENTS.md\n\n- test: go test ./...\n")
		mustWrite(t, filepath.Join(tmp, "constraints.md"), "# constraints\n")
		mustWrite(t, filepath.Join(tmp, "internal/arch_test.go"), "package internal_test\n")
		mustWrite(t, filepath.Join(tmp, ".github/workflows/ci.yml"), "name: CI\n")
		mustWrite(t, filepath.Join(tmp, "bin/hermit"), "#!/bin/sh\n")
		mustWrite(t, filepath.Join(tmp, "feature-map.md"), "# feature-map\n")
		mustWrite(t, filepath.Join(tmp, ".github/CODEOWNERS"), "/.github/workflows/ @org/sec\n/.trellis/garden.yaml @org/platform\n")
		mustWrite(t, filepath.Join(tmp, ".gitignore"), fullEphemeralGI)
		mustWrite(t, filepath.Join(tmp, ".trellis/postmortems/.gitkeep"), "")
		return tmp
	}

	t.Run("fresh_clone_without_ephemeral_dirs_passes_trellis_dirs_and_audit", func(t *testing.T) {
		tmp := setupFreshClone(t)
		for _, maturity := range []string{garden.MaturityMVP, garden.MaturityMaintained, garden.MaturityCritical} {
			r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: maturity})
			if r.OverallStatus != garden.AuditReady || r.ExitCode != 0 {
				t.Fatalf("maturity=%s: expected READY on fresh clone, got %+v", maturity, r)
			}
			wantSev := "required"
			if maturity == garden.MaturityMVP {
				wantSev = "recommended"
			}
			assertCheckStatusAndSeverity(t, r, "trellis_dirs", "PASS", wantSev)
			assertCheckStatusAndSeverity(t, r, "gitignore_ephemeral_trellis", "PASS", wantSev)
		}
	})

	t.Run("missing_postmortems_dir_graduated_severity", func(t *testing.T) {
		tmp := setupFreshClone(t)
		if err := os.RemoveAll(filepath.Join(tmp, ".trellis/postmortems")); err != nil {
			t.Fatal(err)
		}

		for _, tc := range []struct {
			maturity   string
			wantStatus string
			wantSev    string
			wantExit   int
		}{
			{garden.MaturityMVP, "WARN", "recommended", 0},
			{garden.MaturityMaintained, "FAIL", "required", 1},
			{garden.MaturityCritical, "FAIL", "required", 1},
		} {
			r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: tc.maturity})
			if r.ExitCode != tc.wantExit {
				t.Fatalf("maturity=%s: got exit %d, want %d (report=%+v)", tc.maturity, r.ExitCode, tc.wantExit, r)
			}
			chk := assertCheckStatusAndSeverity(t, r, "trellis_dirs", tc.wantStatus, tc.wantSev)
			if !strings.Contains(chk.Detail, ".trellis/postmortems") {
				t.Fatalf("expected detail mentioning .trellis/postmortems, got %q", chk.Detail)
			}
		}
		// Regular file at .trellis/postmortems (not a directory) must also fail trellis_dirs.
		mustWrite(t, filepath.Join(tmp, ".trellis/postmortems"), "not a dir\n")
		rFile := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
		if rFile.ExitCode != 1 || rFile.OverallStatus != garden.AuditGapsFound {
			t.Fatalf("expected GAPS_FOUND when .trellis/postmortems is a file, got %+v", rFile)
		}
		assertCheckStatusAndSeverity(t, rFile, "trellis_dirs", "FAIL", "required")
	})

	t.Run("missing_gitignore_ephemeral_rules_graduated_severity_and_canonical_order", func(t *testing.T) {
		tmp := setupFreshClone(t)
		mustWrite(t, filepath.Join(tmp, ".gitignore"), ".env\n.claude/settings.local.json\n")

		wantMissing := ".trellis/handoffs/, .trellis/tickets/, .trellis/verdicts/, .trellis/observations/, .trellis/runs/, .trellis/tmp/"
		for _, tc := range []struct {
			maturity   string
			wantStatus string
			wantSev    string
			wantExit   int
		}{
			{garden.MaturityMVP, "WARN", "recommended", 0},
			{garden.MaturityMaintained, "FAIL", "required", 1},
			{garden.MaturityCritical, "FAIL", "required", 1},
		} {
			r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: tc.maturity})
			if r.ExitCode != tc.wantExit {
				t.Fatalf("maturity=%s: got exit %d, want %d (report=%+v)", tc.maturity, r.ExitCode, tc.wantExit, r)
			}
			chk := assertCheckStatusAndSeverity(t, r, "gitignore_ephemeral_trellis", tc.wantStatus, tc.wantSev)
			if !strings.Contains(chk.Detail, wantMissing) {
				t.Fatalf("expected canonical missing list %q in detail %q", wantMissing, chk.Detail)
			}
		}

		// Completely absent .gitignore reports all 6 ephemeral directories missing.
		if err := os.Remove(filepath.Join(tmp, ".gitignore")); err != nil {
			t.Fatal(err)
		}
		rNoGI := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMVP})
		chkNoGI := assertCheckStatusAndSeverity(t, rNoGI, "gitignore_ephemeral_trellis", "WARN", "recommended")
		if !strings.Contains(chkNoGI.Detail, wantMissing) {
			t.Fatalf("absent .gitignore: expected %q in detail %q", wantMissing, chkNoGI.Detail)
		}

		// Partial coverage reports only missing dirs in canonical order.
		mustWrite(t, filepath.Join(tmp, ".gitignore"), strings.Join([]string{
			".env",
			".trellis/handoffs/",
			".trellis/tickets/",
			".trellis/observations/",
			".trellis/runs/",
		}, "\n")+"\n")
		rPartial := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
		chkPartial := assertCheckStatusAndSeverity(t, rPartial, "gitignore_ephemeral_trellis", "FAIL", "required")
		wantPartial := ".gitignore missing ephemeral .trellis ignore rules: .trellis/verdicts/, .trellis/tmp/"
		if chkPartial.Detail != wantPartial {
			t.Fatalf("got detail %q, want %q", chkPartial.Detail, wantPartial)
		}
	})

	t.Run("accepted_pattern_forms_leading_prefixes_crlf_and_file_negation", func(t *testing.T) {
		cases := []struct {
			name    string
			content string
		}{
			{
				name: "mixed_valid_forms_and_prefixes",
				content: strings.Join([]string{
					".env",
					".trellis/handoffs",
					"/.trellis/tickets/",
					"/.trellis/verdicts/*",
					"/.trellis/observations/**",
					"/.trellis/runs/",
					"/.trellis/tmp/*",
				}, "\n") + "\n",
			},
			{
				name: "crlf_line_endings",
				content: strings.Join([]string{
					".env",
					".trellis/handoffs/",
					".trellis/tickets/",
					".trellis/verdicts/",
					".trellis/observations/",
					".trellis/runs/",
					".trellis/tmp/",
				}, "\r\n") + "\r\n",
			},
			{
				name: "file_specific_negation_preserves_directory_coverage",
				content: strings.Join([]string{
					".env",
					".trellis/handoffs/",
					"!.trellis/handoffs/.gitkeep",
					".trellis/tickets/",
					".trellis/verdicts/",
					".trellis/observations/",
					".trellis/runs/",
					".trellis/tmp/",
				}, "\n") + "\n",
			},
			{
				name: "directory_negation_then_re_ignore_restores_coverage",
				content: strings.Join([]string{
					".env",
					".trellis/handoffs/",
					"!.trellis/handoffs/",
					".trellis/handoffs/**",
					".trellis/tickets/",
					".trellis/verdicts/",
					".trellis/observations/",
					".trellis/runs/",
					".trellis/tmp/",
				}, "\n") + "\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tmp := setupFreshClone(t)
				mustWrite(t, filepath.Join(tmp, ".gitignore"), tc.content)
				r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
				if r.ExitCode != 0 || r.OverallStatus != garden.AuditReady {
					t.Fatalf("%s: expected READY, got %+v", tc.name, r)
				}
				assertCheckStatusAndSeverity(t, r, "gitignore_ephemeral_trellis", "PASS", "required")
			})
		}
	})

	t.Run("rejected_patterns_and_order_sensitive_directory_negation", func(t *testing.T) {
		baseFive := strings.Join([]string{
			".env",
			".trellis/tickets/",
			".trellis/verdicts/",
			".trellis/observations/",
			".trellis/runs/",
			".trellis/tmp/",
		}, "\n") + "\n"

		cases := []struct {
			name    string
			content string
			wantDir string
		}{
			{
				name:    "commented_out_rule",
				content: baseFive + "# .trellis/handoffs/\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "negation_only_rule",
				content: baseFive + "!.trellis/handoffs/\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "directory_negation_after_positive_resets_coverage",
				content: baseFive + ".trellis/handoffs/\n!.trellis/handoffs/\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "directory_wildcard_negation_resets_coverage",
				content: baseFive + ".trellis/handoffs/\n!/.trellis/handoffs/*\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "dot_prefix_rejected",
				content: baseFive + "./.trellis/handoffs/*\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "root_dot_prefix_rejected",
				content: baseFive + "/./.trellis/handoffs/**\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "multiple_root_slashes_rejected",
				content: baseFive + "///.trellis/handoffs/\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "repeated_dot_prefix_rejected",
				content: baseFive + "././.trellis/handoffs/*\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "sibling_prefix_rejected",
				content: baseFive + ".trellis/handoffs-backup/\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "single_file_ignore_rejected",
				content: baseFive + ".trellis/handoffs/handoff.yaml\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "bare_star_wildcard_rejected",
				content: ".env\n*\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "bare_double_star_wildcard_rejected",
				content: ".env\n**\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "blanket_trellis_dir_rejected",
				content: ".env\n.trellis/\n",
				wantDir: ".trellis/handoffs/",
			},
			{
				name:    "blanket_trellis_glob_rejected",
				content: ".env\n.trellis/**\n",
				wantDir: ".trellis/handoffs/",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tmp := setupFreshClone(t)
				mustWrite(t, filepath.Join(tmp, ".gitignore"), tc.content)
				r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
				if r.ExitCode != 1 || r.OverallStatus != garden.AuditGapsFound {
					t.Fatalf("%s: expected GAPS_FOUND, got %+v", tc.name, r)
				}
				chk := assertCheckStatusAndSeverity(t, r, "gitignore_ephemeral_trellis", "FAIL", "required")
				if !strings.Contains(chk.Detail, tc.wantDir) {
					t.Fatalf("%s: expected %q in detail %q", tc.name, tc.wantDir, chk.Detail)
				}
			})
		}
	})

	t.Run("readiness_report_schema_exact_5_keys", func(t *testing.T) {
		tmp := setupFreshClone(t)
		r := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatalf("marshal report: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("unmarshal report: %v", err)
		}
		checks, ok := decoded["checks"].([]any)
		if !ok {
			t.Fatalf("expected checks array")
		}
		found := false
		for _, item := range checks {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if m["id"] == "gitignore_ephemeral_trellis" {
				found = true
				if len(m) != 5 {
					t.Fatalf("expected exactly 5 keys in AuditCheck, got %v", m)
				}
				if detail, _ := m["detail"].(string); detail == "" {
					t.Fatalf("expected non-empty detail")
				}
			}
		}
		if !found {
			t.Fatalf("gitignore_ephemeral_trellis not found in marshaled checks")
		}
	})
}

func assertContains(t *testing.T, items []string, want string) {
	t.Helper()
	for _, it := range items {
		if it == want {
			return
		}
	}
	t.Fatalf("expected %q in %v", want, items)
}
