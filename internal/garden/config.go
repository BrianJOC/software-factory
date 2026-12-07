package garden

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

const (
	MaturityMVP        = "mvp"
	MaturityMaintained = "maintained"
	MaturityCritical   = "critical"
)

// GardenWaiver records a human-approved waiver for a specific rule and target path/address.
type GardenWaiver struct {
	ID         string `json:"id"`
	Rule       string `json:"rule"`
	Target     string `json:"target"`
	ApprovedBy string `json:"approved_by"`
	Reason     string `json:"reason"`
}

// GardenConfig defines repository-local maturity and guardrail settings in .trellis/garden.yaml.
type GardenConfig struct {
	SchemaVersion          string         `json:"schema_version"`
	Maturity               string         `json:"maturity"`
	ForbiddenGlobs         []string       `json:"forbidden_globs,omitempty"`
	ProtectedPaths         []string       `json:"protected_paths,omitempty"`
	ProtectedResourceTypes []string       `json:"protected_resource_types,omitempty"`
	Waivers                []GardenWaiver `json:"waivers,omitempty"`
}

// ValidateMaturity reports whether m is a supported maturity profile.
func ValidateMaturity(m string) bool {
	switch m {
	case MaturityMVP, MaturityMaintained, MaturityCritical:
		return true
	default:
		return false
	}
}

// LoadGardenConfig reads .trellis/garden.yaml when present.
func LoadGardenConfig(root string) (GardenConfig, bool, error) {
	cfgPath := filepath.Join(root, ".trellis", "garden.yaml")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return GardenConfig{SchemaVersion: "1.0.0", Maturity: MaturityMaintained}, false, nil
		}
		return GardenConfig{}, false, fmt.Errorf("read %s: %w", cfgPath, err)
	}
	parsed, err := yamlparse.Parse(string(raw))
	if err != nil {
		return GardenConfig{}, true, fmt.Errorf("parse %s: %w", cfgPath, err)
	}
	if err := validateProtectedPaths(parsed, cfgPath); err != nil {
		return GardenConfig{}, true, err
	}
	encoded, err := json.Marshal(parsed)
	if err != nil {
		return GardenConfig{}, true, fmt.Errorf("marshal %s: %w", cfgPath, err)
	}
	var cfg GardenConfig
	if err := json.Unmarshal(encoded, &cfg); err != nil {
		return GardenConfig{}, true, fmt.Errorf("decode %s: %w", cfgPath, err)
	}
	if cfg.Maturity == "" {
		cfg.Maturity = MaturityMaintained
	}
	if !ValidateMaturity(cfg.Maturity) {
		return GardenConfig{}, true, fmt.Errorf("invalid maturity %q in %s (expected mvp, maintained, or critical)", cfg.Maturity, cfgPath)
	}
	return cfg, true, nil
}

func validateProtectedPaths(parsed any, cfgPath string) error {
	doc, ok := parsed.(map[string]any)
	if !ok {
		return nil
	}
	raw, exists := doc["protected_paths"]
	if !exists {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("invalid protected_paths in %s: expected array of non-empty strings", cfgPath)
	}
	for i, item := range list {
		s, ok := item.(string)
		if !ok {
			return fmt.Errorf("invalid protected_paths[%d] in %s: expected non-empty string", i, cfgPath)
		}
		if strings.TrimSpace(s) == "" {
			return fmt.Errorf("invalid protected_paths[%d] in %s: must not be blank or whitespace-only", i, cfgPath)
		}
	}
	return nil
}
