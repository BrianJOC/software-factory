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

func containsError(errs []string, substr string) bool {
	for _, e := range errs {
		if strings.Contains(e, substr) {
			return true
		}
	}
	return false
}
