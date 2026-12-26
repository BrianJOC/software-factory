package factory_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/factory"
)

func TestCodexMarketplacePointsToLocalFactory(t *testing.T) {
	data, err := os.ReadFile("../../.agents/plugins/marketplace.json")
	if err != nil {
		t.Fatal(err)
	}
	var marketplace struct {
		Plugins []struct {
			Name   string
			Source struct {
				Kind string `json:"source"`
				Path string
			}
		}
	}
	if err := json.Unmarshal(data, &marketplace); err != nil {
		t.Fatal(err)
	}
	for _, plugin := range marketplace.Plugins {
		if plugin.Name == "software-factory" {
			if plugin.Source.Kind != "local" || plugin.Source.Path != "." {
				t.Fatalf("expected local Codex plugin at repository root, got %+v", plugin.Source)
			}
			return
		}
	}
	t.Fatal("software-factory missing from Codex marketplace")
}

func TestMultiRuntimeManifestsPassOnRepo(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	requiredManifests := []string{
		"plugin.json",
		".claude-plugin/plugin.json",
		".antigravity-plugin/plugin.json",
		".codex-plugin/plugin.json",
		".agents/plugins/marketplace.json",
		"gemini-extension.json",
	}
	for _, rel := range requiredManifests {
		if _, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(rel))); err != nil {
			t.Errorf("missing required manifest %s: %v", rel, err)
		}
	}
	res := factory.Validate(factory.Options{Root: repoRoot, Strict: true, CheckRecipes: true})
	if !res.OK(true) {
		t.Fatalf("expected manifests + repo validation to pass, got errors=%v warnings=%v", res.Errors, res.Warnings)
	}
}

func TestManifestValidationRejectsClosedSchemaAndAntigravityViolations(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "schemas"), 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(repoRoot, "schemas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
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
	// Root plugin.json with forbidden displayName (violates Agent Plugins v1.0.0 closed schema)
	if err := os.WriteFile(filepath.Join(tmp, "plugin.json"), []byte(`{"name":"software-factory","displayName":"Bad"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// .antigravity-plugin/plugin.json with banned prefix "Gemini"
	if err := os.MkdirAll(filepath.Join(tmp, ".antigravity-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".antigravity-plugin/plugin.json"), []byte(`{"name":"software-factory","displayName":"Gemini Factory Plugin"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// .claude-plugin/ with extra forbidden file
	if err := os.MkdirAll(filepath.Join(tmp, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".claude-plugin/plugin.json"), []byte(`{"name":"software-factory"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".claude-plugin/extra.txt"), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := factory.Validate(factory.Options{Root: tmp, Strict: true})
	joined := strings.Join(res.Errors, "\n")
	for _, want := range []string{
		"violates Agent Plugins v1.0.0 closed schema",
		"must not start with",
		"must not end with",
		".claude-plugin/ must contain only plugin.json",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected error containing %q, got:\n%s", want, joined)
		}
	}
}
