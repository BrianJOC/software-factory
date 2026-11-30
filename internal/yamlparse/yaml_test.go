package yamlparse

import (
	"strings"
	"testing"
)

func TestSplitFrontmatter(t *testing.T) {
	input := "---\nname: sample\ndescription: hello\n---\n# Body\n"
	fm, body, ok, err := SplitFrontmatter(input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Fatalf("expected frontmatter")
	}
	if !strings.Contains(fm, "name: sample") {
		t.Fatalf("unexpected frontmatter: %q", fm)
	}
	if strings.TrimSpace(body) != "# Body" {
		t.Fatalf("unexpected body: %q", body)
	}
}

func TestSplitFrontmatterRequiresTrailingNewline(t *testing.T) {
	input := "---\nname: sample\n---"
	_, _, _, err := SplitFrontmatter(input)
	if err == nil {
		t.Fatalf("expected error when closing --- lacks trailing newline")
	}
}

func TestParseRejectsFlowMapping(t *testing.T) {
	input := "name: test\nmetadata: {\"version\": \"1.0\"}\n"
	_, err := Parse(input)
	if err == nil {
		t.Fatalf("expected error on inline flow mapping")
	}
}

func TestParseRejectsUnquotedLeadingGlob(t *testing.T) {
	input := "paths: *.go\n"
	_, err := Parse(input)
	if err == nil {
		t.Fatalf("expected error on unquoted leading '*'")
	}
}

func TestParseNestedMappingsAndSequences(t *testing.T) {
	input := `
schema_version: "1.0.0"
handoff_id: "HND-001"
description: >-
  Audits diffs for regressions.
  Use before merge.
decision_ledger:
  - id: "DEC-001"
    status: "active"
    tags: ["auth", "rls"]
  - id: "DEC-002"
    status: "deferred"
    tags: []
external_refs: {}
count: 3
enabled: true
approver: null
`
	val, err := Parse(input)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	m, ok := val.(map[string]any)
	if !ok {
		t.Fatalf("expected map, got %T", val)
	}
	if m["handoff_id"] != "HND-001" {
		t.Fatalf("unexpected handoff_id: %v", m["handoff_id"])
	}
	if m["description"] != "Audits diffs for regressions. Use before merge." {
		t.Fatalf("unexpected folded description: %q", m["description"])
	}
	ledger, ok := m["decision_ledger"].([]any)
	if !ok || len(ledger) != 2 {
		t.Fatalf("expected 2 ledger entries, got %#v", m["decision_ledger"])
	}
	first := ledger[0].(map[string]any)
	if first["id"] != "DEC-001" {
		t.Fatalf("unexpected first id: %v", first["id"])
	}
	if m["enabled"] != true || m["approver"] != nil || m["count"] != float64(3) {
		t.Fatalf("unexpected scalar types: %#v", m)
	}
}
