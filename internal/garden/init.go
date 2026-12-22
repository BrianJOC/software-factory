package garden

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// InitOptions configures non-destructive garden repository scaffolding.
type InitOptions struct {
	WithStarters bool
	Maturity     string
}

// InitResult reports created and preserved paths.
type InitResult struct {
	TargetPath string   `json:"target_path"`
	Created    []string `json:"created"`
	Preserved  []string `json:"preserved"`
}

func defaultGitignoreEntries() []string {
	entries := []string{
		".hermit/",
		".env",
		".env.*",
		"!.env.example",
		"*.tfstate",
		"*.tfstate.*",
		"*.tfplan",
		".claude/settings.local.json",
	}
	for _, dir := range requiredEphemeralTrellisDirs {
		entries = append(entries, dir+"/")
	}
	entries = append(entries,
		".trellis/readiness-report.json",
		"artifacts/",
	)
	return entries
}

const starterConstraintsMD = `# constraints.md — Repository Quality Bar

## 1. Architectural Boundaries
- Define forward-only module layers and enforce them deterministically in CI.

## 2. Code & Test Hygiene
- Keep root AGENTS.md under 80 lines (repo map + exact verification commands only).
- Do not add inline excuse comments or linter suppressions to bypass checks.
- Do not delete assertions or add test skip markers to turn CI green.
`

const starterFeatureMapMD = `# feature-map.md — User-POV Verification Vocabulary

| Feature ID | Entrypoint / Route | Driver Kind | Verification Command | Artifact Output |
| :--- | :--- | :--- | :--- | :--- |
| ` + "`core-health`" + ` | ` + "`GET /healthz`" + ` | ` + "`api-contract`" + ` | ` + "`<command>`" + ` | ` + "`artifacts/healthz.json`" + ` |
`

// InitGarden scaffolds .trellis/ directories and .gitignore hygiene without overwriting existing files.
func InitGarden(targetDir string, opts InitOptions) (InitResult, error) {
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return InitResult{}, err
	}
	res := InitResult{
		TargetPath: absTarget,
		Created:    []string{},
		Preserved:  []string{},
	}

	durableTrellisDirs := []string{
		".trellis/postmortems",
	}
	for _, relDir := range durableTrellisDirs {
		keepPath := filepath.Join(absTarget, filepath.FromSlash(relDir), ".gitkeep")
		relKeep := relDir + "/.gitkeep"
		if _, err := os.Stat(keepPath); err == nil {
			res.Preserved = append(res.Preserved, relKeep)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(keepPath), 0o755); err != nil {
			return res, fmt.Errorf("create %s: %w", relDir, err)
		}
		if err := os.WriteFile(keepPath, nil, 0o644); err != nil {
			return res, fmt.Errorf("write %s: %w", relKeep, err)
		}
		res.Created = append(res.Created, relKeep)
	}

	ephemeralTrellisDirs := []string{
		".trellis/handoffs",
		".trellis/tickets",
		".trellis/verdicts",
		".trellis/observations",
	}
	for _, relDir := range ephemeralTrellisDirs {
		dirPath := filepath.Join(absTarget, filepath.FromSlash(relDir))
		relEntry := relDir + "/"
		if info, err := os.Stat(dirPath); err == nil && info.IsDir() {
			res.Preserved = append(res.Preserved, relEntry)
			continue
		}
		if err := os.MkdirAll(dirPath, 0o755); err != nil {
			return res, fmt.Errorf("create %s: %w", relDir, err)
		}
		res.Created = append(res.Created, relEntry)
	}

	giPath := filepath.Join(absTarget, ".gitignore")
	existingGI := ""
	if raw, err := os.ReadFile(giPath); err == nil {
		existingGI = string(raw)
	}
	missingEphemeral := make(map[string]bool)
	for _, entry := range missingEphemeralTrellisGitignore(existingGI, nil) {
		missingEphemeral[entry] = true
	}
	var toAppend []string
	for _, entry := range defaultGitignoreEntries() {
		if missingEphemeral[entry] || !containsLine(existingGI, entry) {
			toAppend = append(toAppend, entry)
		}
	}
	if len(toAppend) > 0 {
		var b strings.Builder
		b.WriteString(existingGI)
		if existingGI != "" && !strings.HasSuffix(existingGI, "\n") {
			b.WriteByte('\n')
		}
		if existingGI != "" {
			b.WriteByte('\n')
		}
		b.WriteString("# Software Factory / Garden hygiene\n")
		for _, e := range toAppend {
			b.WriteString(e + "\n")
		}
		if err := os.WriteFile(giPath, []byte(b.String()), 0o644); err != nil {
			return res, fmt.Errorf("update .gitignore: %w", err)
		}
		res.Created = append(res.Created, ".gitignore (appended hygiene rules)")
	} else {
		res.Preserved = append(res.Preserved, ".gitignore")
	}

	if opts.WithStarters {
		starters := []struct {
			rel     string
			content string
		}{
			{"constraints.md", starterConstraintsMD},
			{"feature-map.md", starterFeatureMapMD},
		}
		for _, st := range starters {
			full := filepath.Join(absTarget, st.rel)
			if _, err := os.Stat(full); err == nil {
				res.Preserved = append(res.Preserved, st.rel)
				continue
			}
			if err := os.WriteFile(full, []byte(st.content), 0o644); err != nil {
				return res, fmt.Errorf("write %s: %w", st.rel, err)
			}
			res.Created = append(res.Created, st.rel)
		}
	}

	if opts.Maturity != "" {
		if !ValidateMaturity(opts.Maturity) {
			return res, fmt.Errorf("invalid maturity %q (expected mvp, maintained, or critical)", opts.Maturity)
		}
		cfgPath := filepath.Join(absTarget, ".trellis", "garden.yaml")
		if _, err := os.Stat(cfgPath); err == nil {
			res.Preserved = append(res.Preserved, ".trellis/garden.yaml")
		} else {
			content := fmt.Sprintf("schema_version: \"1.0.0\"\nmaturity: %s\n", opts.Maturity)
			if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
				return res, fmt.Errorf("write .trellis/garden.yaml: %w", err)
			}
			res.Created = append(res.Created, ".trellis/garden.yaml")
		}
	}

	return res, nil
}

func containsLine(content, target string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == target {
			return true
		}
	}
	return false
}
