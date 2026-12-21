package garden

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
)

const (
	AuditReady        = "READY"
	AuditGapsFound    = "GAPS_FOUND"
	AuditInconclusive = "INCONCLUSIVE"
)

// AuditOptions controls optional maturity profile overrides during audit.
type AuditOptions struct {
	Maturity string
}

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
	Maturity       string       `json:"maturity"`
	OverallStatus  string       `json:"overall_status"`
	ExitCode       int          `json:"exit_code"`
	ScorePct       int          `json:"score_pct"`
	Checks         []AuditCheck `json:"checks"`
}

// AuditGarden inspects targetDir using .trellis/garden.yaml (defaulting to maintained).
func AuditGarden(targetDir string) ReadinessReport {
	return AuditGardenWithOptions(targetDir, AuditOptions{})
}

// AuditGardenWithOptions inspects targetDir and returns a deterministic Garden Readiness Report.
func AuditGardenWithOptions(targetDir string, opts AuditOptions) ReadinessReport {
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return inconclusiveReport(targetDir, MaturityMaintained, "target_path", err.Error(), "Provide a valid target repository directory.")
	}
	info, err := os.Stat(absTarget)
	if err != nil || !info.IsDir() {
		return inconclusiveReport(absTarget, MaturityMaintained, "target_path", "target directory does not exist", "Create or clone the target repository first.")
	}

	cfg, _, err := LoadGardenConfig(absTarget)
	if err != nil {
		return inconclusiveReport(absTarget, MaturityMaintained, "garden_config", err.Error(), "Fix .trellis/garden.yaml so it conforms to schemas/garden-config.schema.json.")
	}

	maturity := cfg.Maturity
	if opts.Maturity != "" {
		if !ValidateMaturity(opts.Maturity) {
			return inconclusiveReport(absTarget, MaturityMaintained, "maturity_flag",
				fmt.Sprintf("invalid --maturity %q (expected mvp, maintained, or critical)", opts.Maturity),
				"Pass --maturity mvp, --maturity maintained, or --maturity critical.")
		}
		maturity = opts.Maturity
	}

	stacks, mode := detectStacksAndMode(absTarget)
	hasStack := func(name string) bool {
		for _, s := range stacks {
			if s == name {
				return true
			}
		}
		return false
	}

	reqOrRec := func(requiredFrom string) string {
		rank := map[string]int{MaturityMVP: 1, MaturityMaintained: 2, MaturityCritical: 3}
		if rank[maturity] >= rank[requiredFrom] {
			return "required"
		}
		return "recommended"
	}
	failStatus := func(severity string) string {
		if severity == "required" {
			return "FAIL"
		}
		return "WARN"
	}

	var checks []AuditCheck

	// 1. AGENTS.md exists and < 80 lines (required at all maturity levels)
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

	// 2. constraints.md (recommended in mvp, required in maintained/critical)
	sev := reqOrRec(MaturityMaintained)
	if fileExists(filepath.Join(absTarget, "constraints.md")) {
		checks = append(checks, AuditCheck{ID: "constraints_md", Status: "PASS", Severity: sev, Detail: "constraints.md present"})
	} else {
		checks = append(checks, AuditCheck{
			ID: "constraints_md", Status: failStatus(sev), Severity: sev,
			Detail: "constraints.md missing", Remediation: "Create constraints.md defining layering rules, infra invariants, and banned anti-patterns.",
		})
	}

	// 3. Layer 2 mechanical boundary/policy check (recommended in mvp, required in maintained/critical)
	sev = reqOrRec(MaturityMaintained)
	boundaryHit := findBoundaryConfig(absTarget)
	if boundaryHit != "" {
		checks = append(checks, AuditCheck{ID: "layer2_boundary", Status: "PASS", Severity: sev, Detail: "boundary config found: " + boundaryHit})
	} else {
		checks = append(checks, AuditCheck{
			ID: "layer2_boundary", Status: failStatus(sev), Severity: sev,
			Detail:      "no Layer 2 architectural boundary or IaC linter config detected",
			Remediation: "Add internal/arch_test.go (Go), tach.toml (Python), dependency-cruiser (TS), .ansible-lint/.yamllint (Ansible), .tflint.hcl/trivy.yaml (Terraform), or .semgrep/.",
		})
	}

	// 4. CI workflow (recommended in mvp, required in maintained/critical)
	sev = reqOrRec(MaturityMaintained)
	if hasCIWorkflow(absTarget) {
		checks = append(checks, AuditCheck{ID: "ci_workflow", Status: "PASS", Severity: sev, Detail: ".github/workflows CI gate present"})
	} else {
		checks = append(checks, AuditCheck{
			ID: "ci_workflow", Status: failStatus(sev), Severity: sev,
			Detail: "no .github/workflows/*.yml found", Remediation: "Add a 40-char SHA-pinned GitHub Actions workflow running tests and boundary checks.",
		})
	}

	// 5. Durable .trellis/ state directory (recommended in mvp, required in maintained/critical)
	sev = reqOrRec(MaturityMaintained)
	if dirExists(filepath.Join(absTarget, ".trellis/postmortems")) {
		checks = append(checks, AuditCheck{
			ID:       "trellis_dirs",
			Status:   "PASS",
			Severity: sev,
			Detail:   ".trellis/postmortems durable state directory present",
		})
	} else {
		checks = append(checks, AuditCheck{
			ID:          "trellis_dirs",
			Status:      failStatus(sev),
			Severity:    sev,
			Detail:      "missing durable .trellis/postmortems directory",
			Remediation: "Run `garden-init init --target <repo>` to scaffold .trellis/postmortems/.",
		})
	}

	// 6. Stack-aware .gitignore secret & state hygiene (required at all maturity levels)
	giRaw, giErr := os.ReadFile(filepath.Join(absTarget, ".gitignore"))
	giText := string(giRaw)
	var missingGI []string
	if giErr != nil || !strings.Contains(giText, ".env") {
		missingGI = append(missingGI, ".env")
	}
	if hasStack("terraform") {
		if giErr != nil || !strings.Contains(giText, ".tfstate") {
			missingGI = append(missingGI, "*.tfstate")
		}
		if giErr != nil || !strings.Contains(giText, ".tfplan") {
			missingGI = append(missingGI, "*.tfplan")
		}
	}
	if maturity == MaturityCritical && (giErr != nil || !strings.Contains(giText, ".claude/settings.local.json")) {
		missingGI = append(missingGI, ".claude/settings.local.json")
	}
	if len(missingGI) == 0 {
		detail := ".gitignore ignores .env secrets"
		if hasStack("terraform") {
			detail += " and Terraform state/plan files"
		}
		checks = append(checks, AuditCheck{ID: "gitignore_secrets", Status: "PASS", Severity: "required", Detail: detail})
	} else {
		checks = append(checks, AuditCheck{
			ID: "gitignore_secrets", Status: "FAIL", Severity: "required",
			Detail:      fmt.Sprintf(".gitignore missing required secret/state ignore rules: %s", strings.Join(missingGI, ", ")),
			Remediation: "Run `garden-init init --target <repo>` to add secret, agent-settings, and Terraform state/plan ignore rules.",
		})
	}

	// 6b. Ephemeral .trellis/ .gitignore hygiene (recommended in mvp, required in maintained/critical)
	sev = reqOrRec(MaturityMaintained)
	checks = append(checks, checkGitignoreEphemeralTrellis(giText, giErr, sev, failStatus(sev)))

	// 7. No duplicate skill discovery (.agents/skills + .claude/skills) (required at all levels)
	if dirExists(filepath.Join(absTarget, ".agents/skills")) && dirExists(filepath.Join(absTarget, ".claude/skills")) {
		checks = append(checks, AuditCheck{
			ID: "no_duplicate_skills", Status: "FAIL", Severity: "required",
			Detail:      "both .agents/skills and .claude/skills exist (triggers duplicate discovery in Cursor/VS Code)",
			Remediation: "Keep canonical skills in .agents/skills only and pass --add-dir .agents/skills to Claude Code.",
		})
	} else {
		checks = append(checks, AuditCheck{ID: "no_duplicate_skills", Status: "PASS", Severity: "required", Detail: "zero duplicate skill directory collisions"})
	}

	// 8. Terraform local state check (when terraform stack detected)
	if hasStack("terraform") {
		sev = reqOrRec(MaturityMaintained)
		localStates := findLocalTFStateFiles(absTarget)
		if len(localStates) == 0 {
			checks = append(checks, AuditCheck{
				ID: "no_local_tfstate", Status: "PASS", Severity: sev,
				Detail: "no local terraform.tfstate files found in working tree",
			})
		} else {
			checks = append(checks, AuditCheck{
				ID: "no_local_tfstate", Status: failStatus(sev), Severity: sev,
				Detail:      fmt.Sprintf("local Terraform state file(s) in workspace: %s", strings.Join(localStates, ", ")),
				Remediation: "Migrate to remote locked state (S3/versioned backend with use_lockfile = true) and remove local *.tfstate from the workspace.",
			})
		}
	}

	// 9. Toolchain pinning (recommended in mvp/maintained, required in critical)
	sev = reqOrRec(MaturityCritical)
	if toolPin := findToolchainPin(absTarget); toolPin != "" {
		checks = append(checks, AuditCheck{ID: "toolchain_pinned", Status: "PASS", Severity: sev, Detail: "pinned toolchain: " + toolPin})
	} else {
		checks = append(checks, AuditCheck{
			ID: "toolchain_pinned", Status: failStatus(sev), Severity: sev,
			Detail: "no pinned toolchain detected", Remediation: "Pin local & CI binaries via Hermit (bin/hermit), Devbox, Nix, uv.lock, or .terraform.lock.hcl.",
		})
	}

	// 10. feature-map.md (recommended in mvp/maintained, required in critical)
	sev = reqOrRec(MaturityCritical)
	if fileExists(filepath.Join(absTarget, "feature-map.md")) {
		checks = append(checks, AuditCheck{ID: "feature_map", Status: "PASS", Severity: sev, Detail: "feature-map.md present"})
	} else {
		checks = append(checks, AuditCheck{
			ID: "feature_map", Status: failStatus(sev), Severity: sev,
			Detail: "feature-map.md missing", Remediation: "Create feature-map.md mapping user/ops-visible flows and smoke checks for verify-runtime.",
		})
	}

	// 11. CODEOWNERS TCB ownership lock (recommended in mvp/maintained, required in critical)
	sev = reqOrRec(MaturityCritical)
	checks = append(checks, checkCodeownersTCB(absTarget, sev, failStatus(sev)))

	// 12. Optional lockfile check if present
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
		Maturity:       maturity,
		OverallStatus:  status,
		ExitCode:       exitCode,
		ScorePct:       scorePct,
		Checks:         checks,
	}
}

func inconclusiveReport(target, maturity, id, detail, remediation string) ReadinessReport {
	return ReadinessReport{
		SchemaVersion:  "1.0.0",
		TargetPath:     target,
		DetectedStacks: []string{"unknown"},
		Mode:           "greenfield",
		Maturity:       maturity,
		OverallStatus:  AuditInconclusive,
		ExitCode:       2,
		Checks:         []AuditCheck{{ID: id, Status: "FAIL", Severity: "required", Detail: detail, Remediation: remediation}},
	}
}

var skipWalkDirs = map[string]bool{
	".git":          true,
	"node_modules":  true,
	".venv":         true,
	"venv":          true,
	".hermit":       true,
	"dist":          true,
	"vendor":        true,
	".trellis":      true,
	".collections":  true,
	".roles":        true,
	".ansible":      true,
	".pytest_cache": true,
	".terraform":    true,
}

func walkBounded(root string, maxDepth int, fn func(relPath string, d fs.DirEntry) error) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == root {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		depth := strings.Count(rel, "/")
		if d.IsDir() {
			if skipWalkDirs[d.Name()] {
				return filepath.SkipDir
			}
			if err := fn(rel, d); err != nil {
				return err
			}
			if depth >= maxDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if depth <= maxDepth {
			return fn(rel, d)
		}
		return nil
	})
}

func detectStacksAndMode(root string) ([]string, string) {
	found := map[string]bool{}
	walkBounded(root, 2, func(rel string, d fs.DirEntry) error {
		base := d.Name()
		lower := strings.ToLower(base)
		depth := strings.Count(rel, "/")
		if d.IsDir() {
			if base == "molecule" || base == "playbooks" {
				found["ansible"] = true
			}
			if base == "migrations" && hasFilesWithExt(filepath.Join(root, filepath.FromSlash(rel)), ".sql") {
				found["sql-migrations"] = true
			}
			return nil
		}
		switch {
		case base == "go.mod" && depth <= 1:
			found["go"] = true
		case (base == "pyproject.toml" || base == "requirements.txt") && depth <= 1:
			found["python"] = true
		case (base == "package.json" || base == "tsconfig.json") && depth <= 1:
			found["typescript"] = true
		case base == "Cargo.toml" && depth <= 1:
			found["rust"] = true
		case strings.HasSuffix(lower, ".tf"):
			found["terraform"] = true
		case base == "ansible.cfg" || base == "galaxy.yml":
			found["ansible"] = true
		case base == "Dockerfile" || strings.HasPrefix(base, "Dockerfile.") ||
			base == "docker-compose.yml" || base == "docker-compose.yaml" ||
			base == "compose.yml" || base == "compose.yaml" ||
			strings.HasSuffix(lower, ".container"):
			found["docker"] = true
		case base == "Chart.yaml" || base == "kustomization.yaml" || base == "kustomization.yml":
			found["kubernetes"] = true
		case base == "atlas.hcl" || rel == "db/schema.sql":
			found["sql-migrations"] = true
		}
		return nil
	})

	if len(found) == 0 {
		return []string{"greenfield"}, "greenfield"
	}
	stacks := make([]string, 0, len(found))
	for k := range found {
		stacks = append(stacks, k)
	}
	sort.Strings(stacks)
	return stacks, "brownfield"
}

func hasFilesWithExt(dir, ext string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ext) {
			return true
		}
	}
	return false
}

func findBoundaryConfig(root string) string {
	rootCandidates := []string{
		"internal/arch_test.go",
		"tach.toml",
		".dependency-cruiser.js",
		".dependency-cruiser.cjs",
		".dependency-cruiser.json",
		".golangci.yml",
		".golangci.yaml",
		".semgrep/agent-guardrails.yaml",
		".semgrep",
		".ansible-lint",
		".yamllint",
		".yamllint.yml",
		".tflint.hcl",
		"trivy.yaml",
		".checkov.yaml",
		".checkov.yml",
		".hadolint.yaml",
		".squawk.toml",
		"policy",
		"scripts/lint-garden.mjs",
		"scripts/lint-garden.sh",
	}
	for _, rel := range rootCandidates {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			return rel
		}
	}
	nestedNames := map[string]bool{
		"tach.toml":                true,
		".golangci.yml":            true,
		".golangci.yaml":           true,
		".dependency-cruiser.js":   true,
		".dependency-cruiser.cjs":  true,
		".dependency-cruiser.json": true,
		".ansible-lint":            true,
		".yamllint":                true,
		".yamllint.yml":            true,
		".tflint.hcl":              true,
		"trivy.yaml":               true,
		".checkov.yaml":            true,
		".checkov.yml":             true,
		".hadolint.yaml":           true,
		".squawk.toml":             true,
	}
	var hits []string
	walkBounded(root, 3, func(rel string, d fs.DirEntry) error {
		if !d.IsDir() && (nestedNames[d.Name()] || strings.HasSuffix(rel, "/internal/arch_test.go")) {
			hits = append(hits, rel)
		}
		if d.IsDir() && d.Name() == "policy" && hasFilesWithExt(filepath.Join(root, filepath.FromSlash(rel)), ".rego") {
			hits = append(hits, rel)
		}
		return nil
	})
	if len(hits) > 0 {
		sort.Strings(hits)
		return hits[0]
	}
	return ""
}

func findToolchainPin(root string) string {
	for _, rel := range []string{"bin/hermit", "devbox.json", "flake.nix", ".tool-versions", "uv.lock", ".terraform.lock.hcl", "requirements.yml"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			return rel
		}
	}
	var hits []string
	walkBounded(root, 2, func(rel string, d fs.DirEntry) error {
		if !d.IsDir() && (d.Name() == ".terraform.lock.hcl" || d.Name() == "requirements.yml" || d.Name() == "uv.lock") {
			hits = append(hits, rel)
		}
		return nil
	})
	if len(hits) > 0 {
		sort.Strings(hits)
		return hits[0]
	}
	return ""
}

func findLocalTFStateFiles(root string) []string {
	var found []string
	walkBounded(root, 3, func(rel string, d fs.DirEntry) error {
		if d.IsDir() {
			return nil
		}
		lower := strings.ToLower(d.Name())
		if strings.HasSuffix(lower, ".tfstate") || strings.Contains(lower, ".tfstate.") {
			found = append(found, rel)
		}
		return nil
	})
	sort.Strings(found)
	return found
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

type codeownersTarget struct {
	label  string
	sample string
}

func checkCodeownersTCB(root, severity, nonPassStatus string) AuditCheck {
	relPath := discoverCodeowners(root)
	if relPath == "" {
		return AuditCheck{
			ID:          "codeowners_tcb",
			Status:      nonPassStatus,
			Severity:    severity,
			Detail:      "neither .github/CODEOWNERS nor CODEOWNERS found",
			Remediation: "Add .github/CODEOWNERS or root CODEOWNERS with explicit non-wildcard owner rules covering .github/workflows, .trellis/garden.yaml, and specs/invariants (when present).",
		}
	}

	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relPath)))
	if err != nil {
		return AuditCheck{
			ID:          "codeowners_tcb",
			Status:      nonPassStatus,
			Severity:    severity,
			Detail:      fmt.Sprintf("unable to read %s: %v", relPath, err),
			Remediation: "Ensure .github/CODEOWNERS or root CODEOWNERS is readable and defines explicit owner rules for .github/workflows, .trellis/garden.yaml, and specs/invariants (when present).",
		}
	}

	patterns := parseCodeownersPatterns(string(raw))
	targets := []codeownersTarget{
		{label: ".github/workflows", sample: ".github/workflows/ci.yml"},
		{label: ".trellis/garden.yaml", sample: ".trellis/garden.yaml"},
	}
	if dirExists(filepath.Join(root, "specs", "invariants")) {
		targets = append(targets, codeownersTarget{
			label:  "specs/invariants",
			sample: "specs/invariants/safety.qnt",
		})
	}

	var covered []string
	var missing []string
	for _, t := range targets {
		ok := false
		for _, pat := range patterns {
			if codeownersPatternCovers(pat, t.label, t.sample) {
				ok = true
				break
			}
		}
		if ok {
			covered = append(covered, t.label)
		} else {
			missing = append(missing, t.label)
		}
	}

	if len(missing) == 0 {
		return AuditCheck{
			ID:       "codeowners_tcb",
			Status:   "PASS",
			Severity: severity,
			Detail:   fmt.Sprintf("%s covers required TCB paths (%s)", relPath, strings.Join(covered, ", ")),
		}
	}

	return AuditCheck{
		ID:          "codeowners_tcb",
		Status:      nonPassStatus,
		Severity:    severity,
		Detail:      fmt.Sprintf("%s missing explicit ownership rules for TCB path(s): %s", relPath, strings.Join(missing, ", ")),
		Remediation: fmt.Sprintf("Add explicit non-wildcard owner rules in %s covering: %s.", relPath, strings.Join(missing, ", ")),
	}
}

func discoverCodeowners(root string) string {
	for _, rel := range []string{".github/CODEOWNERS", "CODEOWNERS"} {
		if fileExists(filepath.Join(root, filepath.FromSlash(rel))) {
			return rel
		}
	}
	return ""
}

func parseCodeownersPatterns(content string) []string {
	var patterns []string
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	for _, line := range strings.Split(norm, "\n") {
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		patterns = append(patterns, fields[0])
	}
	return patterns
}

func isCatchAllWildcard(norm string) bool {
	if norm == "" {
		return true
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == "" {
			continue
		}
		if seg != "*" && seg != "**" {
			return false
		}
	}
	return true
}

func codeownersPatternCovers(pattern, target, sample string) bool {
	norm := filepath.ToSlash(strings.TrimSpace(pattern))
	norm = strings.TrimLeft(norm, "/")
	norm = strings.TrimPrefix(norm, "./")
	norm = strings.TrimLeft(norm, "/")
	if isCatchAllWildcard(norm) {
		return false
	}

	hasGlobMeta := strings.ContainsAny(norm, "*?[")
	if strings.HasSuffix(norm, "/") {
		trimmed := strings.TrimRight(norm, "/")
		if isCatchAllWildcard(trimmed) {
			return false
		}
		if !hasGlobMeta {
			return strings.HasPrefix(sample, trimmed+"/")
		}
		return gitdiff.MatchGlob(trimmed+"/*", sample) || gitdiff.MatchGlob(trimmed+"/*/**", sample)
	}

	if !hasGlobMeta {
		return norm == target || norm == sample || strings.HasPrefix(sample, norm+"/")
	}

	return gitdiff.MatchGlob(norm, sample)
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

var requiredEphemeralTrellisDirs = []string{
	".trellis/handoffs",
	".trellis/tickets",
	".trellis/verdicts",
	".trellis/observations",
	".trellis/runs",
	".trellis/tmp",
}

func checkGitignoreEphemeralTrellis(giText string, giErr error, severity, nonPassStatus string) AuditCheck {
	missing := missingEphemeralTrellisGitignore(giText, giErr)
	if len(missing) == 0 {
		return AuditCheck{
			ID:       "gitignore_ephemeral_trellis",
			Status:   "PASS",
			Severity: severity,
			Detail:   ".gitignore ignores ephemeral .trellis directories",
		}
	}
	return AuditCheck{
		ID:          "gitignore_ephemeral_trellis",
		Status:      nonPassStatus,
		Severity:    severity,
		Detail:      fmt.Sprintf(".gitignore missing ephemeral .trellis ignore rules: %s", strings.Join(missing, ", ")),
		Remediation: "Run `garden-init init --target <repo>` to add ephemeral .trellis/ ignore rules to .gitignore.",
	}
}

func missingEphemeralTrellisGitignore(giText string, giErr error) []string {
	covered := make(map[string]bool, len(requiredEphemeralTrellisDirs))
	if giErr == nil {
		normText := strings.ReplaceAll(giText, "\r\n", "\n")
		for _, rawLine := range strings.Split(normText, "\n") {
			if rawLine == "" || strings.HasPrefix(rawLine, "#") {
				continue
			}
			line := stripUnescapedTrailingSpaces(rawLine)
			if line == "" {
				continue
			}
			negated := strings.HasPrefix(line, "!")
			if negated {
				line = strings.TrimPrefix(line, "!")
			}
			norm := normalizeGitignorePattern(line)
			for _, dir := range requiredEphemeralTrellisDirs {
				if matchesEphemeralDirRule(norm, dir) {
					covered[dir] = !negated
				}
			}
		}
	}
	var missing []string
	for _, dir := range requiredEphemeralTrellisDirs {
		if !covered[dir] {
			missing = append(missing, dir+"/")
		}
	}
	return missing
}

// stripUnescapedTrailingSpaces removes trailing ASCII spaces (0x20) per gitignore(5),
// preserving escaped trailing spaces ("\ "), leading whitespace, and tabs.
func stripUnescapedTrailingSpaces(line string) string {
	end := len(line)
	for end > 0 && line[end-1] == ' ' {
		backslashes := 0
		for i := end - 2; i >= 0 && line[i] == '\\'; i-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			break
		}
		end--
	}
	return line[:end]
}

func normalizeGitignorePattern(pattern string) string {
	if strings.HasPrefix(pattern, "/") {
		return pattern[1:]
	}
	return pattern
}

func matchesEphemeralDirRule(norm, dir string) bool {
	return norm == dir || norm == dir+"/" || norm == dir+"/*" || norm == dir+"/**"
}
