package garden

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	AuditReady        = "READY"
	AuditGapsFound    = "GAPS_FOUND"
	AuditInconclusive = "INCONCLUSIVE"
)

// AuditCheck captures one deterministic readiness check result.
type AuditCheck struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Severity    string `json:"severity"`
	Detail      string `json:"detail"`
	Remediation string `json:"remediation"`
}

// ReadinessReport summarizes whether a target repository is ready for autonomous factory execution.
type ReadinessReport struct {
	SchemaVersion  string       `json:"schema_version"`
	TargetPath     string       `json:"target_path"`
	DetectedStacks []string     `json:"detected_stacks"`
	Mode           string       `json:"mode"`
	OverallStatus  string       `json:"overall_status"`
	ExitCode       int          `json:"exit_code"`
	ScorePct       int          `json:"score_pct"`
	Checks         []AuditCheck `json:"checks"`
}

// AuditGarden inspects targetDir and returns a deterministic Garden Readiness Report.
func AuditGarden(targetDir string) ReadinessReport {
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return ReadinessReport{
			SchemaVersion:  "1.0.0",
			TargetPath:     targetDir,
			DetectedStacks: []string{"unknown"},
			Mode:           "greenfield",
			OverallStatus:  AuditInconclusive,
			ExitCode:       2,
			Checks:         []AuditCheck{{ID: "target_path", Status: "FAIL", Severity: "required", Detail: err.Error(), Remediation: "Provide a valid target repository directory."}},
		}
	}
	info, err := os.Stat(absTarget)
	if err != nil || !info.IsDir() {
		return ReadinessReport{
			SchemaVersion:  "1.0.0",
			TargetPath:     absTarget,
			DetectedStacks: []string{"unknown"},
			Mode:           "greenfield",
			OverallStatus:  AuditInconclusive,
			ExitCode:       2,
			Checks:         []AuditCheck{{ID: "target_path", Status: "FAIL", Severity: "required", Detail: "target directory does not exist", Remediation: "Create or clone the target repository first."}},
		}
	}

	stacks, mode := detectStacksAndMode(absTarget)
	var checks []AuditCheck

	// 1. AGENTS.md exists and < 80 lines
	agentsPath := filepath.Join(absTarget, "AGENTS.md")
	if raw, err := os.ReadFile(agentsPath); err != nil {
		checks = append(checks, AuditCheck{
			ID: "agents_md_concise", Status: "FAIL", Severity: "required",
			Detail: "AGENTS.md missing", Remediation: "Create root AGENTS.md (<80 lines) with repo map and exact build/test commands.",
		})
	} else {
		lines := countLines(string(raw))
		if lines >= 80 {
			checks = append(checks, AuditCheck{
				ID: "agents_md_concise", Status: "FAIL", Severity: "required",
				Detail:      fmt.Sprintf("AGENTS.md has %d lines (cap < 80)", lines),
				Remediation: "Prune bloated AGENTS.md below 80 lines; move detailed rules into constraints.md or linters.",
			})
		} else {
			checks = append(checks, AuditCheck{
				ID: "agents_md_concise", Status: "PASS", Severity: "required",
				Detail: fmt.Sprintf("AGENTS.md present (%d lines)", lines),
			})
		}
	}

	// 2. constraints.md
	if fileExists(filepath.Join(absTarget, "constraints.md")) {
		checks = append(checks, AuditCheck{ID: "constraints_md", Status: "PASS", Severity: "required", Detail: "constraints.md present"})
	} else {
		checks = append(checks, AuditCheck{
			ID: "constraints_md", Status: "FAIL", Severity: "required",
			Detail: "constraints.md missing", Remediation: "Create constraints.md defining layering rules and banned anti-patterns.",
		})
	}

	// 3. Layer 2 mechanical boundary check
	boundaryHit := findBoundaryConfig(absTarget)
	if boundaryHit != "" {
		checks = append(checks, AuditCheck{ID: "layer2_boundary", Status: "PASS", Severity: "required", Detail: "boundary config found: " + boundaryHit})
	} else {
		checks = append(checks, AuditCheck{
			ID: "layer2_boundary", Status: "FAIL", Severity: "required",
			Detail:      "no Layer 2 architectural boundary check detected",
			Remediation: "Add internal/arch_test.go (Go), tach.toml (Python), dependency-cruiser (TS), or .semgrep/ with shrink-only baseline.",
		})
	}

	// 4. CI workflow
	if hasCIWorkflow(absTarget) {
		checks = append(checks, AuditCheck{ID: "ci_workflow", Status: "PASS", Severity: "required", Detail: ".github/workflows CI gate present"})
	} else {
		checks = append(checks, AuditCheck{
			ID: "ci_workflow", Status: "FAIL", Severity: "required",
			Detail: "no .github/workflows/*.yml found", Remediation: "Add a SHA-pinned GitHub Actions workflow running tests and boundary checks.",
		})
	}

	// 5. .trellis/ state directories
	if dirExists(filepath.Join(absTarget, ".trellis/handoffs")) &&
		dirExists(filepath.Join(absTarget, ".trellis/tickets")) &&
		dirExists(filepath.Join(absTarget, ".trellis/verdicts")) &&
		dirExists(filepath.Join(absTarget, ".trellis/postmortems")) {
		checks = append(checks, AuditCheck{ID: "trellis_dirs", Status: "PASS", Severity: "required", Detail: ".trellis state directories present"})
	} else {
		checks = append(checks, AuditCheck{
			ID: "trellis_dirs", Status: "FAIL", Severity: "required",
			Detail: "missing .trellis/{handoffs,tickets,verdicts,postmortems}", Remediation: "Run `garden-init init --target <repo>` to scaffold .trellis/.",
		})
	}

	// 6. .gitignore secret hygiene
	if raw, err := os.ReadFile(filepath.Join(absTarget, ".gitignore")); err == nil && strings.Contains(string(raw), ".env") {
		checks = append(checks, AuditCheck{ID: "gitignore_secrets", Status: "PASS", Severity: "required", Detail: ".gitignore ignores .env secrets"})
	} else {
		checks = append(checks, AuditCheck{
			ID: "gitignore_secrets", Status: "FAIL", Severity: "required",
			Detail: ".gitignore missing or does not exclude .env", Remediation: "Run `garden-init init --target <repo>` to add secret and local-state ignore rules.",
		})
	}

	// 7. No duplicate skill discovery (.agents/skills + .claude/skills)
	if dirExists(filepath.Join(absTarget, ".agents/skills")) && dirExists(filepath.Join(absTarget, ".claude/skills")) {
		checks = append(checks, AuditCheck{
			ID: "no_duplicate_skills", Status: "FAIL", Severity: "required",
			Detail:      "both .agents/skills and .claude/skills exist (triggers duplicate discovery in Cursor/VS Code)",
			Remediation: "Keep canonical skills in .agents/skills only and pass --add-dir .agents/skills to Claude Code.",
		})
	} else {
		checks = append(checks, AuditCheck{ID: "no_duplicate_skills", Status: "PASS", Severity: "required", Detail: "zero duplicate skill directory collisions"})
	}

	// 8. Recommended: toolchain pinning (Hermit / Devbox / Nix)
	if toolPin := findToolchainPin(absTarget); toolPin != "" {
		checks = append(checks, AuditCheck{ID: "toolchain_pinned", Status: "PASS", Severity: "recommended", Detail: "pinned toolchain: " + toolPin})
	} else {
		checks = append(checks, AuditCheck{
			ID: "toolchain_pinned", Status: "WARN", Severity: "recommended",
			Detail: "no pinned toolchain detected", Remediation: "Pin local & CI binaries via Hermit (bin/hermit), Devbox, or Nix.",
		})
	}

	// 9. Recommended: feature-map.md
	if fileExists(filepath.Join(absTarget, "feature-map.md")) {
		checks = append(checks, AuditCheck{ID: "feature_map", Status: "PASS", Severity: "recommended", Detail: "feature-map.md present"})
	} else {
		checks = append(checks, AuditCheck{
			ID: "feature_map", Status: "WARN", Severity: "recommended",
			Detail: "feature-map.md missing", Remediation: "Create feature-map.md mapping user-visible flows for verify-runtime.",
		})
	}

	// 10. Optional lockfile check if present
	lockPath := filepath.Join(absTarget, ".trellis", "factory-lock.json")
	if raw, err := os.ReadFile(lockPath); err == nil {
		var lk FactoryLock
		if err := json.Unmarshal(raw, &lk); err != nil || len(lk.FactoryCommitSHA) != 40 {
			checks = append(checks, AuditCheck{
				ID: "factory_lock_sha", Status: "FAIL", Severity: "required",
				Detail:      "factory-lock.json missing valid 40-char commit SHA pin",
				Remediation: "Re-run `garden-init sync --target <repo> --factory <path> --readonly` from a committed factory SHA.",
			})
		} else {
			checks = append(checks, AuditCheck{ID: "factory_lock_sha", Status: "PASS", Severity: "required", Detail: "factory pinned to SHA " + lk.FactoryCommitSHA[:12]})
		}
	}

	passed := 0
	requiredFails := 0
	for _, c := range checks {
		if c.Status == "PASS" {
			passed++
		} else if c.Status == "FAIL" && c.Severity == "required" {
			requiredFails++
		}
	}
	scorePct := 0
	if len(checks) > 0 {
		scorePct = (passed * 100) / len(checks)
	}
	status := AuditReady
	exitCode := 0
	if requiredFails > 0 {
		status = AuditGapsFound
		exitCode = 1
	}

	return ReadinessReport{
		SchemaVersion:  "1.0.0",
		TargetPath:     absTarget,
		DetectedStacks: stacks,
		Mode:           mode,
		OverallStatus:  status,
		ExitCode:       exitCode,
		ScorePct:       scorePct,
		Checks:         checks,
	}
}

func detectStacksAndMode(root string) ([]string, string) {
	var stacks []string
	if fileExists(filepath.Join(root, "go.mod")) {
		stacks = append(stacks, "go")
	}
	if fileExists(filepath.Join(root, "pyproject.toml")) || fileExists(filepath.Join(root, "requirements.txt")) {
		stacks = append(stacks, "python")
	}
	if fileExists(filepath.Join(root, "package.json")) || fileExists(filepath.Join(root, "tsconfig.json")) {
		stacks = append(stacks, "typescript")
	}
	if fileExists(filepath.Join(root, "Cargo.toml")) {
		stacks = append(stacks, "rust")
	}
	if len(stacks) == 0 {
		return []string{"greenfield"}, "greenfield"
	}
	return stacks, "brownfield"
}

func findBoundaryConfig(root string) string {
	candidates := []string{
		"internal/arch_test.go",
		"tach.toml",
		".dependency-cruiser.js",
		".dependency-cruiser.cjs",
		".dependency-cruiser.json",
		".golangci.yml",
		".golangci.yaml",
		".semgrep/agent-guardrails.yaml",
		".semgrep",
	}
	for _, rel := range candidates {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			return rel
		}
	}
	return ""
}

func findToolchainPin(root string) string {
	for _, rel := range []string{"bin/hermit", "devbox.json", "flake.nix", ".tool-versions"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			return rel
		}
	}
	return ""
}

func hasCIWorkflow(root string) bool {
	entries, err := os.ReadDir(filepath.Join(root, ".github", "workflows"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && (strings.HasSuffix(e.Name(), ".yml") || strings.HasSuffix(e.Name(), ".yaml")) {
			return true
		}
	}
	return false
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	norm := strings.ReplaceAll(s, "\r\n", "\n")
	n := strings.Count(norm, "\n")
	if !strings.HasSuffix(norm, "\n") {
		n++
	}
	return n
}
