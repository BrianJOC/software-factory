package factory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BrianJOC/software-factory/internal/factory"
)

func TestSkillAssetTemplatesConformToSchemas(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		templatePath string
		schemaFile   string
		required     bool
	}{
		{"skills/grill-and-size/assets/handoff-template.yaml", "handoff.schema.json", true},
		{"skills/slice-tickets/assets/ticket-template.md", "ticket.schema.json", true},
		{"skills/run-postmortem/assets/postmortem-template.yaml", "postmortem.schema.json", true},
		{"skills/add-to-retro/assets/observation-template.yaml", "observation.schema.json", true},
		{"skills/review-skeptic/assets/verdict-template.json", "verdict.schema.json", true},
		{"skills/review-principles/assets/verdict-template.json", "verdict.schema.json", true},
		{"skills/review-north-star/assets/verdict-template.json", "verdict.schema.json", true},
	}

	for _, tc := range cases {
		fullPath := filepath.Join(repoRoot, tc.templatePath)
		if _, err := os.Stat(fullPath); os.IsNotExist(err) {
			if tc.required {
				t.Errorf("missing required template %s", tc.templatePath)
			}
			continue
		}
		errs, err := factory.ValidateTemplateFile(repoRoot, tc.templatePath, tc.schemaFile)
		if err != nil {
			t.Errorf("%s: failed to validate against %s: %v", tc.templatePath, tc.schemaFile, err)
			continue
		}
		if len(errs) > 0 {
			t.Errorf("%s failed schema %s: %v", tc.templatePath, tc.schemaFile, errs)
		}
	}
}
