package factory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var allowedRootPluginV1Keys = map[string]bool{
	"$schema":     true,
	"name":        true,
	"version":     true,
	"description": true,
	"license":     true,
	"repository":  true,
	"keywords":    true,
	"author":      true,
	"homepage":    true,
	"extensions":  true,
}

var bannedAntigravityPrefixes = []string{"antigravity", "gemini", "claude", "cursor"}
var bannedAntigravitySuffixes = []string{"plugin", "mcp"}

func validatePluginManifests(root string, res *Result) {
	// Root plugin.json (Agent Plugins v1.0.0 closed schema)
	rootPluginPath := filepath.Join(root, "plugin.json")
	if m, exists, err := readJSONObjectIfExists(rootPluginPath); err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf("plugin.json: %v", err))
	} else if exists {
		for k := range m {
			if !allowedRootPluginV1Keys[k] {
				res.Errors = append(res.Errors, fmt.Sprintf("plugin.json: unknown top-level key %q violates Agent Plugins v1.0.0 closed schema (move vendor keys to extensions.<reverse-domain>)", k))
			}
		}
		if name, _ := m["name"].(string); name == "" {
			res.Errors = append(res.Errors, "plugin.json: missing required 'name'")
		}
	}

	// .claude-plugin/plugin.json must be the only file in .claude-plugin/
	claudeDir := filepath.Join(root, ".claude-plugin")
	if entries, err := os.ReadDir(claudeDir); err == nil {
		for _, e := range entries {
			if e.Name() != "plugin.json" {
				res.Errors = append(res.Errors, fmt.Sprintf(".claude-plugin/%s: .claude-plugin/ must contain only plugin.json", e.Name()))
			}
		}
		claudePath := filepath.Join(claudeDir, "plugin.json")
		if m, exists, err := readJSONObjectIfExists(claudePath); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf(".claude-plugin/plugin.json: %v", err))
		} else if exists {
			rawBytes, _ := os.ReadFile(claudePath)
			if strings.Contains(string(rawBytes), "../") {
				res.Errors = append(res.Errors, ".claude-plugin/plugin.json: must not contain '../' path escapes")
			}
			if name, _ := m["name"].(string); name == "" {
				res.Errors = append(res.Errors, ".claude-plugin/plugin.json: missing required 'name'")
			}
		}
	}

	// .antigravity-plugin/plugin.json
	agyPath := filepath.Join(root, ".antigravity-plugin", "plugin.json")
	if m, exists, err := readJSONObjectIfExists(agyPath); err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf(".antigravity-plugin/plugin.json: %v", err))
	} else if exists {
		dn, _ := m["displayName"].(string)
		if strings.TrimSpace(dn) == "" {
			res.Errors = append(res.Errors, ".antigravity-plugin/plugin.json: missing required 'displayName'")
		} else {
			lower := strings.ToLower(strings.TrimSpace(dn))
			for _, p := range bannedAntigravityPrefixes {
				if strings.HasPrefix(lower, p) {
					res.Errors = append(res.Errors, fmt.Sprintf(".antigravity-plugin/plugin.json: displayName %q must not start with %q", dn, p))
				}
			}
			for _, s := range bannedAntigravitySuffixes {
				if strings.HasSuffix(lower, s) {
					res.Errors = append(res.Errors, fmt.Sprintf(".antigravity-plugin/plugin.json: displayName %q must not end with %q", dn, s))
				}
			}
		}
	}

	// Optional secondary manifests (.codex-plugin/plugin.json, .agents/plugins/marketplace.json, gemini-extension.json)
	for _, rel := range []string{
		".codex-plugin/plugin.json",
		".agents/plugins/marketplace.json",
		"gemini-extension.json",
	} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if m, exists, err := readJSONObjectIfExists(full); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", rel, err))
		} else if exists {
			if name, _ := m["name"].(string); name == "" {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: missing required 'name'", rel))
			}
		}
	}
}

func readJSONObjectIfExists(path string) (map[string]any, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, true, fmt.Errorf("invalid JSON: %w", err)
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, true, fmt.Errorf("JSON root must be an object")
	}
	return m, true, nil
}
