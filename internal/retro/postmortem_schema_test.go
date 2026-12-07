package retro_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/schema"
	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

func loadPostmortemValidator(t *testing.T) *schema.Validator {
	t.Helper()
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	v, err := schema.LoadFile(filepath.Join(repoRoot, "schemas", "postmortem.schema.json"))
	if err != nil {
		t.Fatalf("load postmortem.schema.json: %v", err)
	}
	return v
}

func parseYAMLDoc(t *testing.T, raw string) any {
	t.Helper()
	doc, err := yamlparse.Parse(raw)
	if err != nil {
		t.Fatalf("parse YAML: %v", err)
	}
	return doc
}

func TestPostmortemSchemaFalsifiedAssumptionAndInvalidatedAssumptions(t *testing.T) {
	v := loadPostmortemValidator(t)

	basePrefix := `schema_version: "1.0.0"
postmortem_id: "PM-2026-0002"
trigger_source: "prod_incident"
recurrence_count: 1
linked_traces:
  - session_id: "sess-001"
    pr_url: "https://example.invalid/pull/42"
    fault_edit_index: 3
    ghost_nodes:
      - "docs/assumptions/ASSUMP-001-hermit-git-sources.md"
`
	baseSuffix := `pyramid_routing:
  target_layer: "runtime_verification"
  prose_bloating_rejected_reason: "Stale prose fails silently; mechanical assumption graph forces downstream reconciliation."
  permanent_artifacts:
    - kind: "regression_test"
      path: "internal/gate/assumption_graph.go"
      remediation_message: "Reconcile downstream artifacts depending on invalidated ASSUMP-001."
      fail_closed_exit_code: 1
proof_and_retirement:
  holdout_split_pct: 20
  scorecard_metrics:
    triggered_count: 0
    recurred_count: 0
    prevented_count: 0
  review_after_days: 30
  retirement_rule: "Review after 30 days."
  approved_by: null
`

	t.Run("accepts falsified_assumption with valid invalidated_assumptions", func(t *testing.T) {
		raw := basePrefix +
			"root_cause_class: \"falsified_assumption\"\n" +
			"invalidated_assumptions:\n" +
			"  - \"ASSUMP-001\"\n" +
			"  - \"ASSUMP-HERMIT-2\"\n" +
			baseSuffix
		errs := v.Validate(parseYAMLDoc(t, raw))
		if len(errs) > 0 {
			t.Fatalf("expected valid postmortem, got errors: %v", errs)
		}
	})

	t.Run("accepts falsified_assumption when optional invalidated_assumptions is omitted", func(t *testing.T) {
		raw := basePrefix +
			"root_cause_class: \"falsified_assumption\"\n" +
			baseSuffix
		errs := v.Validate(parseYAMLDoc(t, raw))
		if len(errs) > 0 {
			t.Fatalf("expected valid postmortem without invalidated_assumptions, got errors: %v", errs)
		}
	})

	t.Run("accepts empty invalidated_assumptions array", func(t *testing.T) {
		raw := basePrefix +
			"root_cause_class: \"falsified_assumption\"\n" +
			"invalidated_assumptions: []\n" +
			baseSuffix
		errs := v.Validate(parseYAMLDoc(t, raw))
		if len(errs) > 0 {
			t.Fatalf("expected valid postmortem with empty invalidated_assumptions, got errors: %v", errs)
		}
	})

	t.Run("rejects malformed assumption IDs by pattern", func(t *testing.T) {
		badIDs := []string{"BAD-1", "DEC-001", "assump-001", "ASSUMP-"}
		for _, badID := range badIDs {
			raw := basePrefix +
				"root_cause_class: \"falsified_assumption\"\n" +
				"invalidated_assumptions:\n" +
				"  - \"" + badID + "\"\n" +
				baseSuffix
			errs := v.Validate(parseYAMLDoc(t, raw))
			if len(errs) == 0 {
				t.Errorf("expected pattern validation error for %q, got none", badID)
				continue
			}
			matchedPatternErr := false
			for _, e := range errs {
				if strings.Contains(e, "invalidated_assumptions[0]") && strings.Contains(e, "does not match pattern") {
					matchedPatternErr = true
					break
				}
			}
			if !matchedPatternErr {
				t.Errorf("for %q, expected invalidated_assumptions[0] pattern error, got: %v", badID, errs)
			}
		}
	})

	t.Run("rejects non-array invalidated_assumptions", func(t *testing.T) {
		raw := basePrefix +
			"root_cause_class: \"falsified_assumption\"\n" +
			"invalidated_assumptions: \"ASSUMP-001\"\n" +
			baseSuffix
		errs := v.Validate(parseYAMLDoc(t, raw))
		if len(errs) == 0 {
			t.Fatalf("expected type error for non-array invalidated_assumptions, got none")
		}
		matchedTypeErr := false
		for _, e := range errs {
			if strings.Contains(e, "$.invalidated_assumptions") && strings.Contains(e, "expected type array") {
				matchedTypeErr = true
				break
			}
		}
		if !matchedTypeErr {
			t.Fatalf("expected array type error on $.invalidated_assumptions, got: %v", errs)
		}
	})

	t.Run("preserves backward compatibility with postmortem-template.yaml", func(t *testing.T) {
		repoRoot, err := filepath.Abs("../..")
		if err != nil {
			t.Fatalf("resolve repo root: %v", err)
		}
		raw, err := os.ReadFile(filepath.Join(repoRoot, "skills", "run-postmortem", "assets", "postmortem-template.yaml"))
		if err != nil {
			t.Fatalf("read postmortem-template.yaml: %v", err)
		}
		errs := v.Validate(parseYAMLDoc(t, string(raw)))
		if len(errs) > 0 {
			t.Fatalf("existing postmortem-template.yaml failed validation: %v", errs)
		}
	})
}
