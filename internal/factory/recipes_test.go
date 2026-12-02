package factory_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/factory"
)

func TestAllRecipesAndRoutingPassStrictValidation(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	allSkills := []string{
		"grill-and-size",
		"draft-spec",
		"slice-tickets",
		"implement-slice",
		"verify-runtime",
		"run-postmortem",
		"weed-to-rule",
		"tend-garden",
		"review-skeptic",
		"review-principles",
		"review-north-star",
		"run-recipe",
		"run-retro",
		"add-to-retro",
	}

	res := factory.Validate(factory.Options{
		Root:          repoRoot,
		Strict:        true,
		RequireSkills: allSkills,
		CheckRecipes:  true,
	})
	if !res.OK(true) {
		t.Fatalf("expected full factory validation with recipes to pass, got errors=%v warnings=%v", res.Errors, res.Warnings)
	}
	if len(res.SkillsChecked) != len(allSkills) {
		t.Fatalf("expected %d skills checked, got %d (%v)", len(allSkills), len(res.SkillsChecked), res.SkillsChecked)
	}
	if len(res.RecipesChecked) < 3 {
		t.Fatalf("expected at least 3 recipes checked, got %v", res.RecipesChecked)
	}

	// Confirm every single canonical skill is referenced in at least one recipe.
	recipesDir := filepath.Join(repoRoot, ".trellis", "recipes")
	entries, err := os.ReadDir(recipesDir)
	if err != nil {
		t.Fatal(err)
	}
	var combined strings.Builder
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".recipe.yaml") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(recipesDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		combined.Write(data)
		combined.WriteByte('\n')
	}
	allRecipesText := combined.String()
	for _, skill := range allSkills {
		if skill == "run-recipe" || skill == "add-to-retro" {
			continue
		}
		if !strings.Contains(allRecipesText, `"`+skill+`"`) {
			t.Errorf("canonical skill %q is not referenced in any .trellis/recipes/*.recipe.yaml", skill)
		}
	}
}

func TestRecipeValidationCatchesDanglingSkillAndSameModelFamily(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()

	// Copy schemas and AGENTS.md
	if err := os.MkdirAll(filepath.Join(tmp, "schemas"), 0o755); err != nil {
		t.Fatal(err)
	}
	schemaEntries, err := os.ReadDir(filepath.Join(repoRoot, "schemas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range schemaEntries {
		if !strings.HasSuffix(e.Name(), ".schema.json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(repoRoot, "schemas", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "schemas", e.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, "AGENTS.md"), []byte("# AGENTS.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create 1 valid skill
	if err := os.MkdirAll(filepath.Join(tmp, "skills/implement-slice"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "skills/implement-slice/SKILL.md"), []byte("---\nname: implement-slice\ndescription: Builds slices.\n---\nBody\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Routing with identical model_family for builder and reviewer
	if err := os.MkdirAll(filepath.Join(tmp, ".trellis/recipes"), 0o755); err != nil {
		t.Fatal(err)
	}
	badRouting := `schema_version: "1.0.0"
approved_backends: ["codex-cli"]
roles:
  slice_implementer_frontier:
    backend: "codex-cli"
    model_family: "same-family"
    model: "model-x"
    reasoning_effort: "high"
    verification_cadence: "final-gate"
  adversarial_reviewer:
    backend: "codex-cli"
    model_family: "same-family"
    model: "model-x"
    reasoning_effort: "high"
    verification_cadence: "single-pass"
`
	if err := os.WriteFile(filepath.Join(tmp, ".trellis/model-routing.yaml"), []byte(badRouting), 0o644); err != nil {
		t.Fatal(err)
	}

	badRecipe := `schema_version: "1.0.0"
recipe_id: "bad-recipe"
tier: 1
door_type: "two-way"
stop_before_implementation: false
description: "Bad recipe for test."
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
    skill: "nonexistent-skill"
    role: "adversarial_reviewer"
`
	if err := os.WriteFile(filepath.Join(tmp, ".trellis/recipes/bad.recipe.yaml"), []byte(badRecipe), 0o644); err != nil {
		t.Fatal(err)
	}

	res := factory.Validate(factory.Options{Root: tmp, Strict: true, CheckRecipes: true})
	if res.OK(true) {
		t.Fatalf("expected recipe errors for dangling skill and identical model_family")
	}
	joined := strings.Join(res.Errors, "\n")
	if !strings.Contains(joined, "references unknown skill") {
		t.Errorf("expected unknown skill error, got: %s", joined)
	}
	if !strings.Contains(joined, "distinct model family") {
		t.Errorf("expected distinct model family error, got: %s", joined)
	}
}
