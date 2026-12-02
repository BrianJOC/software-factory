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

func TestParseDocumentMarkers(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantKey string
		wantVal any
	}{
		{
			name:    "leading --- only",
			input:   "---\nname: alpha\ncount: 2\n",
			wantKey: "name",
			wantVal: "alpha",
		},
		{
			name:    "trailing ... only",
			input:   "name: beta\n...\n",
			wantKey: "name",
			wantVal: "beta",
		},
		{
			name:    "both leading --- and trailing ...",
			input:   "---\nname: gamma\nenabled: true\n...\n",
			wantKey: "name",
			wantVal: "gamma",
		},
		{
			name: "comments and blank lines around markers",
			input: `
# leading comment
--- # doc start comment
# inner comment
name: delta
... # doc end comment

# trailing comment
`,
			wantKey: "name",
			wantVal: "delta",
		},
		{
			name:    "crlf with markers",
			input:   "---\r\nname: epsilon\r\n...\r\n",
			wantKey: "name",
			wantVal: "epsilon",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			val, err := Parse(tc.input)
			if err != nil {
				t.Fatalf("unexpected parse error: %v", err)
			}
			m, ok := val.(map[string]any)
			if !ok {
				t.Fatalf("expected map, got %T (%#v)", val, val)
			}
			if m[tc.wantKey] != tc.wantVal {
				t.Fatalf("expected %s=%v, got %#v", tc.wantKey, tc.wantVal, m[tc.wantKey])
			}
		})
	}
}

func TestParseDocumentMarkersWithSequenceRoot(t *testing.T) {
	input := "# header\n---\n- one\n- two\n...\n# footer\n"
	val, err := Parse(input)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	seq, ok := val.([]any)
	if !ok || len(seq) != 2 || seq[0] != "one" || seq[1] != "two" {
		t.Fatalf("unexpected sequence: %#v", val)
	}
}

func TestParseEmptyDocumentsWithMarkers(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{name: "leading --- only", input: "---\n"},
		{name: "leading --- and trailing ...", input: "---\n...\n"},
		{name: "trailing ... only", input: "...\n"},
		{name: "comments and both markers", input: "# top\n---\n# mid\n...\n# end\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			val, err := Parse(tc.input)
			if err != nil {
				t.Fatalf("unexpected parse error: %v", err)
			}
			m, ok := val.(map[string]any)
			if !ok {
				t.Fatalf("expected empty map[string]any, got %T (%#v)", val, val)
			}
			if len(m) != 0 {
				t.Fatalf("expected empty map, got %#v", m)
			}
		})
	}
}

func TestParsePreservesIndentedMarkersInBlockScalars(t *testing.T) {
	input := `---
literal: |
  first line
  ---
  middle line
  ...
  last line
literal_strip: |-
  ---
  ...
folded: >
  para one
  ---
  para two
folded_strip: >-
  alpha
  ...
  beta
...
`
	val, err := Parse(input)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	m, ok := val.(map[string]any)
	if !ok {
		t.Fatalf("expected map, got %T", val)
	}
	wantLiteral := "first line\n---\nmiddle line\n...\nlast line\n"
	if m["literal"] != wantLiteral {
		t.Fatalf("literal mismatch: got %q, want %q", m["literal"], wantLiteral)
	}
	wantLiteralStrip := "---\n..."
	if m["literal_strip"] != wantLiteralStrip {
		t.Fatalf("literal_strip mismatch: got %q, want %q", m["literal_strip"], wantLiteralStrip)
	}
	wantFolded := "para one --- para two\n"
	if m["folded"] != wantFolded {
		t.Fatalf("folded mismatch: got %q, want %q", m["folded"], wantFolded)
	}
	wantFoldedStrip := "alpha ... beta"
	if m["folded_strip"] != wantFoldedStrip {
		t.Fatalf("folded_strip mismatch: got %q, want %q", m["folded_strip"], wantFoldedStrip)
	}
}

func TestParseDocumentMarkersPreserveLineNumbers(t *testing.T) {
	input := "# comment on line 1\n---\nname: ok\n# comment on line 4\nbad: {k: v}\n...\n"
	_, err := Parse(input)
	if err == nil {
		t.Fatalf("expected error on inline flow mapping")
	}
	if !strings.Contains(err.Error(), "line 5:") {
		t.Fatalf("expected accurate line number 'line 5:', got: %v", err)
	}
}

func TestParseRejectsMultiDocumentAndTrailingContent(t *testing.T) {
	cases := []struct {
		name        string
		input       string
		wantSubstr  string
		wantLineStr string
	}{
		{
			name:        "second --- after content",
			input:       "---\na: 1\n---\nb: 2\n",
			wantSubstr:  "multi-document",
			wantLineStr: "line 3:",
		},
		{
			name:        "second --- immediately after first ---",
			input:       "---\n---\na: 1\n",
			wantSubstr:  "multi-document",
			wantLineStr: "line 2:",
		},
		{
			name:        "--- after content without leading ---",
			input:       "a: 1\n---\nb: 2\n",
			wantSubstr:  "multi-document",
			wantLineStr: "line 2:",
		},
		{
			name:        "--- after ...",
			input:       "---\na: 1\n...\n---\nb: 2\n",
			wantSubstr:  "multi-document",
			wantLineStr: "line 4:",
		},
		{
			name:        "non-comment content after ...",
			input:       "---\na: 1\n...\nb: 2\n",
			wantSubstr:  "after",
			wantLineStr: "line 4:",
		},
		{
			name:        "second ... after ...",
			input:       "a: 1\n...\n...\n",
			wantSubstr:  "after",
			wantLineStr: "line 3:",
		},
		{
			name:        "inline content on --- line",
			input:       "--- a: 1\n",
			wantSubstr:  "---",
			wantLineStr: "line 1:",
		},
		{
			name:        "inline content on ... line",
			input:       "a: 1\n... b: 2\n",
			wantSubstr:  "...",
			wantLineStr: "line 2:",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.input)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.wantSubstr) {
				t.Fatalf("expected error containing %q, got: %s", tc.wantSubstr, msg)
			}
			if !strings.Contains(msg, tc.wantLineStr) {
				t.Fatalf("expected error containing %q, got: %s", tc.wantLineStr, msg)
			}
		})
	}
}
