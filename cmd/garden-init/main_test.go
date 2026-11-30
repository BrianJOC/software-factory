package main

import (
	"os"
	"path/filepath"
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

	// Maintained fails due to local tfstate + missing constraints/CI
	rMaint := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
	if rMaint.OverallStatus != garden.AuditGapsFound || rMaint.ExitCode != 1 {
		t.Fatalf("expected maintained GAPS_FOUND, got %+v", rMaint)
	}
	assertCheckStatus(t, rMaint, "no_local_tfstate", "FAIL")

	// Remove local tfstate and satisfy maintained requirements
	_ = os.Remove(filepath.Join(tmp, "deploy/terraform/terraform.tfstate"))
	mustWrite(t, filepath.Join(tmp, "constraints.md"), "# constraints\n")
	mustWrite(t, filepath.Join(tmp, ".github/workflows/ci.yml"), "name: CI\n")
	rMaintOK := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityMaintained})
	if rMaintOK.OverallStatus != garden.AuditReady || rMaintOK.ExitCode != 0 {
		t.Fatalf("expected maintained READY after fixes, got %+v", rMaintOK)
	}

	// Critical fails until toolchain pin + feature-map exist
	rCrit := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
	if rCrit.OverallStatus != garden.AuditGapsFound || rCrit.ExitCode != 1 {
		t.Fatalf("expected critical GAPS_FOUND without feature-map/pin, got %+v", rCrit)
	}
	mustWrite(t, filepath.Join(tmp, "deploy/terraform/.terraform.lock.hcl"), "# lock\n")
	mustWrite(t, filepath.Join(tmp, "feature-map.md"), "# feature-map\n")
	rCritOK := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: garden.MaturityCritical})
	if rCritOK.OverallStatus != garden.AuditReady || rCritOK.ExitCode != 0 {
		t.Fatalf("expected critical READY, got %+v", rCritOK)
	}

	// Invalid maturity fails closed with exit 2
	rBad := garden.AuditGardenWithOptions(tmp, garden.AuditOptions{Maturity: "invalid"})
	if rBad.OverallStatus != garden.AuditInconclusive || rBad.ExitCode != 2 {
		t.Fatalf("expected INCONCLUSIVE exit 2 for invalid maturity, got %+v", rBad)
	}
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

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
