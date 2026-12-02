package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/factory"
)

func seedMinimalFactory(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	schemasSrc := filepath.Join(repoRoot, "schemas")
	schemasDst := filepath.Join(tmp, "schemas")
	if err := os.MkdirAll(schemasDst, 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(schemasSrc)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".schema.json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(schemasSrc, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(schemasDst, e.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, "AGENTS.md"), []byte("# AGENTS.md\n\nMinimal map.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return tmp
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestValidateFactoryPassesCleanSkill(t *testing.T) {
	tmp := seedMinimalFactory(t)
	writeFile(t, filepath.Join(tmp, "skills/sample-skill/references/rubric.md"), "# Rubric\n")
	writeFile(t, filepath.Join(tmp, "skills/sample-skill/SKILL.md"), `---
name: sample-skill
description: Audits diffs for regressions. Use when reviewing diffs. Do not use for writing code.
license: MIT
compatibility: Read-only git workspace
metadata:
  category: "review"
  tool_profile: "read-only"
allowed-tools: Read Grep Glob
---
# Sample Skill

See [rubric](references/rubric.md).
`)

	res := factory.Validate(factory.Options{Root: tmp, Strict: true, RequireSkills: []string{"sample-skill"}})
	if !res.OK(true) {
		t.Fatalf("expected clean validation, got errors: %v", res.Errors)
	}
}

func TestValidateFactoryRejectsViolations(t *testing.T) {
	t.Run("vendor frontmatter key", func(t *testing.T) {
		tmp := seedMinimalFactory(t)
		writeFile(t, filepath.Join(tmp, "skills/bad-vendor/SKILL.md"), "---\nname: bad-vendor\ndescription: Test skill\ncontext: fork\n---\nBody\n")
		res := factory.Validate(factory.Options{Root: tmp, Strict: true})
		if res.OK(true) || !containsError(res.Errors, "forbidden non-spec frontmatter key") {
			t.Fatalf("expected vendor key error, got: %v", res.Errors)
		}
	})

	t.Run("skill over 200 lines", func(t *testing.T) {
		tmp := seedMinimalFactory(t)
		body := strings.Repeat("line\n", 200)
		writeFile(t, filepath.Join(tmp, "skills/too-long/SKILL.md"), "---\nname: too-long\ndescription: Test skill\n---\n"+body)
		res := factory.Validate(factory.Options{Root: tmp, Strict: true})
		if res.OK(true) || !containsError(res.Errors, "must be strictly < 200") {
			t.Fatalf("expected line limit error, got: %v", res.Errors)
		}
	})

	t.Run("nested subdirectory deeper than 1 level", func(t *testing.T) {
		tmp := seedMinimalFactory(t)
		writeFile(t, filepath.Join(tmp, "skills/deep-ref/references/sub/doc.md"), "# Nested\n")
		writeFile(t, filepath.Join(tmp, "skills/deep-ref/SKILL.md"), "---\nname: deep-ref\ndescription: Test skill\n---\nSee [doc](references/sub/doc.md).\n")
		res := factory.Validate(factory.Options{Root: tmp, Strict: true})
		if res.OK(true) || !containsError(res.Errors, "deeper than 1 level") {
			t.Fatalf("expected depth error, got: %v", res.Errors)
		}
	})

	t.Run("hardcoded runtime name", func(t *testing.T) {
		tmp := seedMinimalFactory(t)
		writeFile(t, filepath.Join(tmp, "skills/leaky-skill/SKILL.md"), "---\nname: leaky-skill\ndescription: Test skill\n---\nRun this inside Claude Code.\n")
		res := factory.Validate(factory.Options{Root: tmp, Strict: true})
		if res.OK(true) || !containsError(res.Errors, "specific agent runtime") {
			t.Fatalf("expected runtime leak error, got: %v", res.Errors)
		}
	})

	t.Run("read-only review skill with Write tool", func(t *testing.T) {
		tmp := seedMinimalFactory(t)
		writeFile(t, filepath.Join(tmp, "skills/review-bad/SKILL.md"), "---\nname: review-bad\ndescription: Reviews code\nallowed-tools: Read Write\n---\nBody\n")
		res := factory.Validate(factory.Options{Root: tmp, Strict: true})
		if res.OK(true) || !containsError(res.Errors, "read-only skill cannot declare mutating tool") {
			t.Fatalf("expected read-only allowed-tools error, got: %v", res.Errors)
		}
	})

	t.Run("agents md 80 lines or more", func(t *testing.T) {
		tmp := seedMinimalFactory(t)
		writeFile(t, filepath.Join(tmp, "AGENTS.md"), strings.Repeat("line\n", 80))
		res := factory.Validate(factory.Options{Root: tmp, Strict: true})
		if res.OK(true) || !containsError(res.Errors, "must be strictly < 80") {
			t.Fatalf("expected AGENTS.md line cap error, got: %v", res.Errors)
		}
	})
}

func seedMinimalBundle(t *testing.T) string {
	t.Helper()
	tmp := seedMinimalFactory(t)
	if err := os.Remove(filepath.Join(tmp, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(tmp, "VERSION"), "v0.1.0\n")
	writeFile(t, filepath.Join(tmp, "plugin.json"), `{"name": "software-factory", "version": "0.1.0"}`+"\n")
	writeFile(t, filepath.Join(tmp, "skills/implement-slice/SKILL.md"), `---
name: implement-slice
description: Executes one atomic vertical-slice ticket. Use when implementing a scoped ticket.
license: FSL-1.1-ALv2
compatibility: Isolated git worktree
metadata:
  version: "1.0.0"
  category: "execution"
allowed-tools: Read Write Edit Bash
---
# Implement Slice
`)
	writeFile(t, filepath.Join(tmp, "skills/review-principles/SKILL.md"), `---
name: review-principles
description: Audits diffs against repository constraints. Use for code-quality review.
license: FSL-1.1-ALv2
compatibility: Read-only git workspace
metadata:
  version: "1.0.0"
  category: "review"
allowed-tools: Read Grep Glob
---
# Review Principles
`)
	writeFile(t, filepath.Join(tmp, ".trellis/model-routing.yaml"), `---
schema_version: "1.0.0"
approved_backends: ["codex-cli", "claude-code"]
roles:
  slice_implementer_frontier:
    backend: "codex-cli"
    model_family: "openai-gpt"
    model: "gpt-5"
    reasoning_effort: "high"
    verification_cadence: "final-gate"
  adversarial_reviewer:
    backend: "claude-code"
    model_family: "anthropic-claude"
    model: "claude-sonnet-4"
    reasoning_effort: "high"
    verification_cadence: "single-pass"
...
`)
	writeFile(t, filepath.Join(tmp, ".trellis/recipes/tier-1-direct.recipe.yaml"), `---
schema_version: "1.0.0"
recipe_id: "tier-1-direct"
tier: 1
door_type: "two-way"
stop_before_implementation: false
description: "Fast single-pass recipe."
sandbox:
  provider: "docker-microvm"
  network_egress: "deny"
  secrets_mounted: false
  git_worktree: true
stages:
  - id: "build"
    kind: "agent_skill"
    skill: "implement-slice"
    role: "slice_implementer_frontier"
  - id: "review"
    kind: "agent_skill"
    skill: "review-principles"
    role: "adversarial_reviewer"
...
`)
	return tmp
}

func TestValidateFactoryRepoModeRequiresAgentsMDEvenWithVersion(t *testing.T) {
	tmp := seedMinimalBundle(t)
	res := factory.Validate(factory.Options{Root: tmp, Strict: true})
	if res.OK(true) || !containsError(res.Errors, "AGENTS.md:") {
		t.Fatalf("expected repo mode to fail closed on missing AGENTS.md even when VERSION exists, got: %v", res.Errors)
	}
	if code := run([]string{"--root", tmp, "--strict"}); code != 1 {
		t.Fatalf("expected CLI repo mode exit 1 on missing AGENTS.md, got %d", code)
	}
}

func TestValidateFactoryBundleMode(t *testing.T) {
	t.Run("passes without AGENTS.md when VERSION is valid", func(t *testing.T) {
		tmp := seedMinimalBundle(t)
		res := factory.Validate(factory.Options{Root: tmp, Strict: true, Bundle: true})
		if !res.OK(true) {
			t.Fatalf("expected bundle mode to pass without AGENTS.md, got errors=%v warnings=%v", res.Errors, res.Warnings)
		}
		if code := run([]string{"--root", tmp, "--bundle", "--strict"}); code != 0 {
			t.Fatalf("expected CLI --bundle --strict exit 0, got %d", code)
		}
	})

	t.Run("fails when VERSION is missing", func(t *testing.T) {
		tmp := seedMinimalBundle(t)
		if err := os.Remove(filepath.Join(tmp, "VERSION")); err != nil {
			t.Fatal(err)
		}
		res := factory.Validate(factory.Options{Root: tmp, Strict: true, Bundle: true})
		if res.OK(true) || !containsError(res.Errors, "VERSION:") {
			t.Fatalf("expected VERSION missing error, got: %v", res.Errors)
		}
		if code := run([]string{"--root", tmp, "--bundle", "--strict"}); code != 1 {
			t.Fatalf("expected CLI --bundle exit 1 when VERSION missing, got %d", code)
		}
	})

	t.Run("fails when VERSION is empty or whitespace", func(t *testing.T) {
		for _, content := range []string{"", "   \n\t\n"} {
			tmp := seedMinimalBundle(t)
			writeFile(t, filepath.Join(tmp, "VERSION"), content)
			res := factory.Validate(factory.Options{Root: tmp, Strict: true, Bundle: true})
			if res.OK(true) || !containsError(res.Errors, "VERSION:") {
				t.Fatalf("expected VERSION empty error for %q, got: %v", content, res.Errors)
			}
			if code := run([]string{"--root", tmp, "--bundle", "--strict"}); code != 1 {
				t.Fatalf("expected CLI --bundle exit 1 for empty VERSION %q, got %d", content, code)
			}
		}
	})

	t.Run("passes with --bundle --strict --check-recipes", func(t *testing.T) {
		tmp := seedMinimalBundle(t)
		res := factory.Validate(factory.Options{Root: tmp, Strict: true, Bundle: true, CheckRecipes: true})
		if !res.OK(true) {
			t.Fatalf("expected bundle mode with recipes to pass, got errors=%v warnings=%v", res.Errors, res.Warnings)
		}
		if len(res.RecipesChecked) != 1 {
			t.Fatalf("expected 1 recipe checked, got %v", res.RecipesChecked)
		}
		if code := run([]string{"--root", tmp, "--bundle", "--strict", "--check-recipes"}); code != 0 {
			t.Fatalf("expected CLI --bundle --strict --check-recipes exit 0, got %d", code)
		}
	})
}

func containsError(errs []string, substr string) bool {
	for _, e := range errs {
		if strings.Contains(e, substr) {
			return true
		}
	}
	return false
}
