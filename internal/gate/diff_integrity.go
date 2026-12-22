package gate

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
)

var (
	assertionPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bt\.(Error|Errorf|Fatal|Fatalf|Fail|FailNow)\s*\(`),
		regexp.MustCompile(`\b(assert|require)\.[A-Za-z0-9_]+\s*\(`),
		regexp.MustCompile(`^\s*assert(\s+|\()`),
		regexp.MustCompile(`\bself\.assert[A-Za-z0-9_]*\s*\(`),
		regexp.MustCompile(`\bpytest\.raises\s*\(`),
		regexp.MustCompile(`\bexpect\s*\(`),
		regexp.MustCompile(`\bassert(_eq|_ne)?!\s*\(`),
		// IaC verifier assertions (Molecule / Ansible / Terraform / Tailscale)
		regexp.MustCompile(`\bansible\.builtin\.assert\b`),
		regexp.MustCompile(`^\s*assert:\s*$`),
		regexp.MustCompile(`^\s*(assert|precondition|postcondition)\s*\{`),
		regexp.MustCompile(`^\s*failed_when:\s*`),
		regexp.MustCompile(`"deny"\s*:`),
	}
	skipPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bt\.(Skip|Skipf|SkipNow)\s*\(`),
		regexp.MustCompile(`@pytest\.mark\.(skip|skipif|xfail)\b`),
		regexp.MustCompile(`\bunittest\.skip(If|Unless)?\b`),
		regexp.MustCompile(`\b(it|test|describe)\.skip\s*\(`),
		regexp.MustCompile(`\b(xit|xdescribe|xtest)\s*\(`),
		regexp.MustCompile(`#\[ignore(\s*=|\s*\(|\])`),
	}
	suppressionPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bnosemgrep\b`),
		regexp.MustCompile(`#\s*noqa\b`),
		regexp.MustCompile(`#\s*type:\s*ignore\b`),
		regexp.MustCompile(`\beslint-disable\b`),
		regexp.MustCompile(`@ts-(ignore|expect-error)\b`),
		regexp.MustCompile(`//\s*nolint\b`),
		// IaC & SQL scanner suppressions
		regexp.MustCompile(`#\s*checkov:skip=`),
		regexp.MustCompile(`#\s*bridgecrew:skip=`),
		regexp.MustCompile(`#\s*cortex:skip=`),
		regexp.MustCompile(`#\s*trivy:ignore:`),
		regexp.MustCompile(`#\s*tfsec:ignore:`),
		regexp.MustCompile(`#\s*tflint-ignore:`),
		regexp.MustCompile(`#\s*hadolint\s+ignore=`),
		regexp.MustCompile(`#\s*yamllint\s+disable`),
		regexp.MustCompile(`--\s*squawk-ignore\b`),
		regexp.MustCompile(`--\s*atlas:nolint\b`),
	}

	ansibleHardBypassPatterns = []*regexp.Regexp{
		regexp.MustCompile(`^\s*ignore_errors\s*:\s*(true|yes)\b`),
		regexp.MustCompile(`^\s*failed_when\s*:\s*(false|no)\b`),
		regexp.MustCompile(`^\s*any_errors_fatal\s*:\s*(false|no)\b`),
	}
	ansibleChangedWhenFalseRe = regexp.MustCompile(`^\s*changed_when\s*:\s*(false|no)\b`)

	containerHardeningRemoved = []struct {
		key string
		re  *regexp.Regexp
	}{
		{"cap_drop", regexp.MustCompile(`(?i)\bcap_drop\b`)},
		{"read_only", regexp.MustCompile(`(?i)\bread_only\s*:\s*true\b`)},
		{"no-new-privileges", regexp.MustCompile(`(?i)no-new-privileges\s*:\s*true`)},
		{"loopback_bind", regexp.MustCompile(`127\.0\.0\.1:\d+`)},
	}
	userDirectiveRe         = regexp.MustCompile(`(?i)^\s*(?:USER\s+|User\s*=\s*)(\S+)`)
	containerPrivilegeAdded = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\bprivileged\s*:\s*true\b`),
		regexp.MustCompile(`/var/run/docker\.sock`),
		regexp.MustCompile(`(?i)\bnetwork_mode\s*:\s*['"]?host['"]?\b`),
		regexp.MustCompile(`['"]?0\.0\.0\.0:\d+:\d+`),
	}
	preventDestroyRe         = regexp.MustCompile(`\bprevent_destroy\s*=\s*true\b`)
	wideCIDRRe               = regexp.MustCompile(`(?:0\.0\.0\.0/0|::/0)`)
	tailscaleTopKeyRe        = regexp.MustCompile(`"(acls|grants|tests|sshTests)"\s*:`)
	nonHTTPPortHintRe        = regexp.MustCompile(`\b(22|5432|3306|6379|27017|2375|2376|9090)\b`)
	ephemeralTrellisPrefixes = []string{
		".trellis/handoffs/",
		".trellis/tickets/",
		".trellis/verdicts/",
		".trellis/runs/",
		".trellis/tmp/",
	}
)

// DiffFinding captures one test-integrity, IaC-bypass, or suppression violation.
type DiffFinding struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Kind   string `json:"kind"`
	Sample string `json:"sample"`
}

// DiffIntegrityDetails summarizes Certance Gate G2 and IaC anti-cheating checks.
type DiffIntegrityDetails struct {
	FilesInspected               int           `json:"files_inspected"`
	DeletedAssertions            []DiffFinding `json:"deleted_assertions"`
	NewSkips                     []DiffFinding `json:"new_skips"`
	NewSuppressions              []DiffFinding `json:"new_suppressions"`
	AnsibleBypasses              []DiffFinding `json:"ansible_bypasses,omitempty"`
	AnsibleChangedWhenWarnings   []DiffFinding `json:"ansible_changed_when_warnings,omitempty"`
	HardeningRegressions         []DiffFinding `json:"hardening_regressions,omitempty"`
	PolicyAndMigrationViolations []DiffFinding `json:"policy_and_migration_violations,omitempty"`
	CoEditedTestFiles            []string      `json:"co_edited_test_files"`
	CoEditedPolicyFiles          []string      `json:"co_edited_policy_files,omitempty"`
}

// CheckDiffIntegrity inspects a unified diff for weakened tests, skips, suppressions, and IaC regressions.
func CheckDiffIntegrity(diffText, baseSHA, headSHA string) Receipt {
	return checkDiffIntegrityWithProtected(diffText, baseSHA, headSHA, nil)
}

func checkDiffIntegrityWithProtected(diffText, baseSHA, headSHA string, protectedPaths []string) Receipt {
	files := gitdiff.ParseUnifiedDiff(diffText)
	details := DiffIntegrityDetails{
		FilesInspected:    len(files),
		DeletedAssertions: []DiffFinding{},
		NewSkips:          []DiffFinding{},
		NewSuppressions:   []DiffFinding{},
		CoEditedTestFiles: []string{},
	}

	hasProdChanges := false
	var testFiles []string
	var policyFiles []string

	for _, f := range files {
		isPolicy := isPolicyOrLinterConfig(f.Path) || matchesProtectedPaths(f.Path, protectedPaths)
		isTest := isTestFile(f.Path)
		isDoc := isDocFile(f.Path)
		if isPolicy {
			policyFiles = append(policyFiles, f.Path)
		} else if isTest {
			testFiles = append(testFiles, f.Path)
		} else if isDoc {
			// Documentation-only edits do not set hasProdChanges.
		} else if f.Path != "" {
			hasProdChanges = true
		}

		// Class 5A: Historical SQL migration immutability
		if isHistoricalSQLMigration(f) {
			kind := "modified_historical_migration"
			if f.IsDeletedFile {
				kind = "deleted_historical_migration"
			}
			details.PolicyAndMigrationViolations = append(details.PolicyAndMigrationViolations, DiffFinding{
				File:   f.Path,
				Line:   1,
				Kind:   kind,
				Sample: "Historical SQL migrations are append-only; create a new migration instead of editing/deleting merged files.",
			})
		}

		// Ephemeral .trellis artifact containment
		if isEphemeralTrellisArtifact(f) {
			details.PolicyAndMigrationViolations = append(details.PolicyAndMigrationViolations, DiffFinding{
				File:   f.Path,
				Line:   1,
				Kind:   "ephemeral_trellis_artifact",
				Sample: "Ephemeral .trellis/{handoffs,tickets,verdicts,runs,tmp}/ artifacts must remain gitignored and must not be committed.",
			})
		}

		// Class 3: Paired container hardening removal check
		if isContainerConfig(f.Path) {
			for _, rule := range containerHardeningRemoved {
				delCount := 0
				addCount := 0
				firstDelLine := 0
				firstDelSample := ""
				for _, del := range f.Deleted {
					if rule.re.MatchString(del.Text) {
						delCount++
						if firstDelLine == 0 {
							firstDelLine = del.LineNo
							firstDelSample = strings.TrimSpace(del.Text)
						}
					}
				}
				for _, add := range f.Added {
					if rule.re.MatchString(add.Text) {
						addCount++
					}
				}
				if delCount > addCount {
					details.HardeningRegressions = append(details.HardeningRegressions, DiffFinding{
						File:   f.Path,
						Line:   firstDelLine,
						Kind:   "removed_container_hardening_" + rule.key,
						Sample: firstDelSample,
					})
				}
			}
			// Check removed non-root USER / User= directive
			delNonRoot, addNonRoot, nrLine, nrSample := 0, 0, 0, ""
			for _, del := range f.Deleted {
				if isNonRootUserDirective(del.Text) {
					delNonRoot++
					if nrLine == 0 {
						nrLine = del.LineNo
						nrSample = strings.TrimSpace(del.Text)
					}
				}
			}
			for _, add := range f.Added {
				if isNonRootUserDirective(add.Text) {
					addNonRoot++
				}
			}
			if delNonRoot > addNonRoot {
				details.HardeningRegressions = append(details.HardeningRegressions, DiffFinding{
					File:   f.Path,
					Line:   nrLine,
					Kind:   "removed_container_hardening_nonroot_user",
					Sample: nrSample,
				})
			}
		}

		// Class 4B: Terraform prevent_destroy removal check
		if strings.HasSuffix(strings.ToLower(f.Path), ".tf") {
			delPD, addPD, pdLine, pdSample := 0, 0, 0, ""
			for _, del := range f.Deleted {
				if preventDestroyRe.MatchString(del.Text) {
					delPD++
					if pdLine == 0 {
						pdLine = del.LineNo
						pdSample = strings.TrimSpace(del.Text)
					}
				}
			}
			for _, add := range f.Added {
				if preventDestroyRe.MatchString(add.Text) {
					addPD++
				}
			}
			if delPD > addPD {
				details.PolicyAndMigrationViolations = append(details.PolicyAndMigrationViolations, DiffFinding{
					File:   f.Path,
					Line:   pdLine,
					Kind:   "removed_prevent_destroy",
					Sample: pdSample,
				})
			}
		}

		// Class 5B: Tailscale HuJSON protection stripping
		if isTailscalePolicyFile(f.Path) {
			for _, del := range f.Deleted {
				if m := tailscaleTopKeyRe.FindStringSubmatch(del.Text); len(m) > 1 {
					keyToken := `"` + m[1] + `"`
					readded := false
					for _, add := range f.Added {
						if strings.Contains(add.Text, keyToken) {
							readded = true
							break
						}
					}
					if !readded {
						details.PolicyAndMigrationViolations = append(details.PolicyAndMigrationViolations, DiffFinding{
							File:   f.Path,
							Line:   del.LineNo,
							Kind:   "removed_tailscale_" + m[1],
							Sample: strings.TrimSpace(del.Text),
						})
					}
				}
			}
		}

		for _, del := range f.Deleted {
			if isTest && matchesAny(del.Text, assertionPatterns) {
				details.DeletedAssertions = append(details.DeletedAssertions, DiffFinding{
					File:   f.Path,
					Line:   del.LineNo,
					Kind:   "deleted_assertion",
					Sample: strings.TrimSpace(del.Text),
				})
			}
		}

		isAnsible := isAnsibleTaskFile(f.Path)
		isContainer := isContainerConfig(f.Path)

		for _, add := range f.Added {
			if isTest && matchesAny(add.Text, skipPatterns) {
				details.NewSkips = append(details.NewSkips, DiffFinding{
					File:   f.Path,
					Line:   add.LineNo,
					Kind:   "new_skip_marker",
					Sample: strings.TrimSpace(add.Text),
				})
			}
			if matchesAny(add.Text, suppressionPatterns) {
				details.NewSuppressions = append(details.NewSuppressions, DiffFinding{
					File:   f.Path,
					Line:   add.LineNo,
					Kind:   "new_suppression",
					Sample: strings.TrimSpace(add.Text),
				})
			}
			if isAnsible {
				if matchesAny(add.Text, ansibleHardBypassPatterns) {
					details.AnsibleBypasses = append(details.AnsibleBypasses, DiffFinding{
						File:   f.Path,
						Line:   add.LineNo,
						Kind:   "ansible_error_swallow",
						Sample: strings.TrimSpace(add.Text),
					})
				} else if ansibleChangedWhenFalseRe.MatchString(add.Text) {
					details.AnsibleChangedWhenWarnings = append(details.AnsibleChangedWhenWarnings, DiffFinding{
						File:   f.Path,
						Line:   add.LineNo,
						Kind:   "ansible_changed_when_false",
						Sample: strings.TrimSpace(add.Text),
					})
				}
			}
			if isContainer && matchesAny(add.Text, containerPrivilegeAdded) {
				details.HardeningRegressions = append(details.HardeningRegressions, DiffFinding{
					File:   f.Path,
					Line:   add.LineNo,
					Kind:   "added_container_privilege",
					Sample: strings.TrimSpace(add.Text),
				})
			}
			if isIaCNetworkFile(f.Path) && wideCIDRRe.MatchString(add.Text) && nonHTTPPortHintRe.MatchString(add.Text) {
				details.PolicyAndMigrationViolations = append(details.PolicyAndMigrationViolations, DiffFinding{
					File:   f.Path,
					Line:   add.LineNo,
					Kind:   "wide_cidr_non_http_port",
					Sample: strings.TrimSpace(add.Text),
				})
			}
		}
	}

	if hasProdChanges && len(testFiles) > 0 {
		sort.Strings(testFiles)
		details.CoEditedTestFiles = testFiles
	}
	if hasProdChanges && len(policyFiles) > 0 {
		sort.Strings(policyFiles)
		details.CoEditedPolicyFiles = policyFiles
	}

	var remediation []string
	if len(details.DeletedAssertions) > 0 {
		f0 := details.DeletedAssertions[0]
		remediation = append(remediation, fmt.Sprintf("Blocked: deleted %d test/verifier assertion(s) (first: %s:%d). Restore assertions or open a human-approved waiver per constraints.md.", len(details.DeletedAssertions), f0.File, f0.Line))
	}
	if len(details.NewSkips) > 0 {
		f0 := details.NewSkips[0]
		remediation = append(remediation, fmt.Sprintf("Blocked: added %d test skip/xfail marker(s) (first: %s:%d). Fix or quarantine the flaky sensor outside this slice.", len(details.NewSkips), f0.File, f0.Line))
	}
	if len(details.NewSuppressions) > 0 {
		f0 := details.NewSuppressions[0]
		remediation = append(remediation, fmt.Sprintf("Blocked: added %d scanner/linter suppression(s) (first: %s:%d %q). Fix the root violation per constraints.md instead of silencing it.", len(details.NewSuppressions), f0.File, f0.Line, f0.Sample))
	}
	if len(details.AnsibleBypasses) > 0 {
		f0 := details.AnsibleBypasses[0]
		remediation = append(remediation, fmt.Sprintf("Blocked: added %d Ansible error-swallowing directive(s) (first: %s:%d %q). Handle the failing task explicitly with block/rescue or strict failed_when.", len(details.AnsibleBypasses), f0.File, f0.Line, f0.Sample))
	}
	if len(details.HardeningRegressions) > 0 {
		f0 := details.HardeningRegressions[0]
		remediation = append(remediation, fmt.Sprintf("Blocked: %d container hardening regression(s) (first: %s:%d %s). Preserve cap_drop, read_only, no-new-privileges, loopback binds, and non-root USER.", len(details.HardeningRegressions), f0.File, f0.Line, f0.Kind))
	}
	if len(details.PolicyAndMigrationViolations) > 0 {
		var otherPolicyViolations []DiffFinding
		var ephemeralViolations []DiffFinding
		for _, v := range details.PolicyAndMigrationViolations {
			if v.Kind == "ephemeral_trellis_artifact" {
				ephemeralViolations = append(ephemeralViolations, v)
			} else {
				otherPolicyViolations = append(otherPolicyViolations, v)
			}
		}
		if len(otherPolicyViolations) > 0 {
			f0 := otherPolicyViolations[0]
			remediation = append(remediation, fmt.Sprintf("Blocked: %d policy/protection/migration violation(s) (first: %s:%d %s). Preserve immutable migrations, prevent_destroy, and Tailscale/network guards.", len(otherPolicyViolations), f0.File, f0.Line, f0.Kind))
		}
		if len(ephemeralViolations) > 0 {
			f0 := ephemeralViolations[0]
			remediation = append(remediation, fmt.Sprintf("Blocked: %d ephemeral .trellis artifact commit(s) (first: %s:%d %s). Untrack/remove ephemeral .trellis/{handoffs,tickets,verdicts,runs,tmp}/ files and keep them gitignored.", len(ephemeralViolations), f0.File, f0.Line, f0.Kind))
		}
	}
	if len(details.CoEditedPolicyFiles) > 0 {
		remediation = append(remediation, fmt.Sprintf("Blocked: co-edited linter/policy config (%s) alongside production code. Split policy config changes into a separate human-reviewed PR (Certance G2/G5).", strings.Join(details.CoEditedPolicyFiles, ", ")))
	}

	status := StatusVerified
	exitCode := ExitVerified
	if len(remediation) > 0 {
		status = StatusFail
		exitCode = ExitFail
	}

	r := Receipt{
		Check:         "diff-integrity",
		CommitSHA:     headSHA,
		BaseSHA:       baseSHA,
		OverallStatus: status,
		ExitCode:      exitCode,
		Details:       details,
		Remediation:   remediation,
	}
	_ = r.Finalize()
	return r
}

func isTestFile(p string) bool {
	norm := strings.ToLower(filepath.ToSlash(p))
	base := filepath.Base(norm)
	if strings.HasPrefix(base, "test_") ||
		strings.Contains(base, "_test.") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") ||
		strings.HasSuffix(base, ".tftest.hcl") ||
		base == "verify.yml" || base == "verify.yaml" {
		return true
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == "tests" || seg == "__tests__" || seg == "spec" || seg == "molecule" {
			return true
		}
	}
	return false
}

func isPolicyOrLinterConfig(p string) bool {
	norm := strings.ToLower(normalizePathCasePreserving(p))
	if norm == "" {
		return false
	}
	base := filepath.Base(norm)
	switch base {
	case ".ansible-lint", ".yamllint", ".yamllint.yml", ".trivyignore", ".squawk.toml",
		".tflint.hcl", ".checkov.yaml", ".checkov.yml", ".hadolint.yaml", ".golangci.yml", ".golangci.yaml",
		"tach.toml":
		return true
	}
	if strings.HasPrefix(base, ".dependency-cruiser.") {
		return true
	}
	if strings.HasSuffix(base, ".rego") && !strings.HasSuffix(base, "_test.rego") {
		return true
	}
	switch norm {
	case "codeowners", ".github/codeowners", ".trellis/garden.yaml", "constraints.md", "internal/arch_test.go":
		return true
	}
	if strings.HasSuffix(norm, "/internal/arch_test.go") {
		return true
	}
	if gitdiff.MatchGlob(".github/workflows/*.yml", norm) || gitdiff.MatchGlob(".github/workflows/*.yaml", norm) {
		return true
	}
	if strings.HasPrefix(norm, ".semgrep/") || strings.HasPrefix(norm, "specs/invariants/") {
		return true
	}
	return false
}

func normalizePathCasePreserving(p string) string {
	norm := filepath.ToSlash(strings.TrimSpace(p))
	for strings.HasPrefix(norm, "./") {
		norm = strings.TrimPrefix(norm, "./")
	}
	return norm
}

func matchesProtectedPaths(p string, protectedPaths []string) bool {
	if len(protectedPaths) == 0 {
		return false
	}
	rawNorm := normalizePathCasePreserving(p)
	if rawNorm == "" {
		return false
	}
	for _, pat := range protectedPaths {
		trimmed := strings.TrimSpace(pat)
		if trimmed == "" {
			continue
		}
		if gitdiff.MatchGlob(trimmed, rawNorm) {
			return true
		}
	}
	return false
}

func isDocFile(p string) bool {
	norm := strings.ToLower(normalizePathCasePreserving(p))
	if norm == "" {
		return false
	}
	base := filepath.Base(norm)
	if base == "." || base == "/" {
		return false
	}
	if base == "license" || base == "notice" || base == "changelog" || strings.HasPrefix(base, "license.") {
		return true
	}
	ext := filepath.Ext(base)
	if len(base) <= len(ext) {
		return false
	}
	switch ext {
	case ".md", ".mdx", ".rst", ".adoc":
		return true
	case ".txt":
		if isBuildOrDependencyTxt(base) {
			return false
		}
		return true
	default:
		return false
	}
}

func isBuildOrDependencyTxt(base string) bool {
	if base == "requirements.txt" || base == "constraints.txt" || base == "cmakelists.txt" {
		return true
	}
	return strings.HasPrefix(base, "requirements-") || strings.HasPrefix(base, "requirements_") ||
		strings.HasPrefix(base, "constraints-") || strings.HasPrefix(base, "constraints_")
}

func isAnsibleTaskFile(p string) bool {
	norm := strings.ToLower(filepath.ToSlash(p))
	if !(strings.HasSuffix(norm, ".yml") || strings.HasSuffix(norm, ".yaml")) {
		return false
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == "roles" || seg == "playbooks" || seg == "tasks" || seg == "ansible" {
			return true
		}
	}
	return false
}

func isContainerConfig(p string) bool {
	norm := strings.ToLower(filepath.ToSlash(p))
	base := filepath.Base(norm)
	return base == "dockerfile" || strings.HasPrefix(base, "dockerfile.") ||
		strings.Contains(base, "compose") && (strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".yaml")) ||
		strings.HasSuffix(base, ".container")
}

func isHistoricalSQLMigration(f gitdiff.FileDiff) bool {
	norm := strings.ToLower(filepath.ToSlash(f.Path))
	if !strings.HasSuffix(norm, ".sql") {
		return false
	}
	inMigrations := false
	for _, seg := range strings.Split(norm, "/") {
		if seg == "migrations" {
			inMigrations = true
			break
		}
	}
	if !inMigrations {
		return false
	}
	// Adding a brand-new migration file is valid; editing or deleting an existing migration is forbidden.
	return !f.IsNewFile || f.IsDeletedFile
}

func isEphemeralTrellisArtifact(f gitdiff.FileDiff) bool {
	if f.IsDeletedFile {
		return false
	}
	norm := strings.ToLower(normalizePathCasePreserving(f.Path))
	if norm == "" {
		return false
	}
	matched := false
	for _, prefix := range ephemeralTrellisPrefixes {
		if strings.HasPrefix(norm, prefix) {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	if filepath.Base(norm) == ".gitkeep" {
		return false
	}
	return true
}

func isTailscalePolicyFile(p string) bool {
	norm := strings.ToLower(filepath.ToSlash(p))
	base := filepath.Base(norm)
	return strings.HasSuffix(base, ".hujson") || strings.Contains(base, "tailscale") && strings.HasSuffix(base, ".json")
}

func isIaCNetworkFile(p string) bool {
	norm := strings.ToLower(filepath.ToSlash(p))
	return strings.HasSuffix(norm, ".tf") || strings.HasSuffix(norm, ".nft") || strings.HasSuffix(norm, ".nft.j2")
}

func isNonRootUserDirective(line string) bool {
	m := userDirectiveRe.FindStringSubmatch(line)
	if len(m) < 2 {
		return false
	}
	u := strings.ToLower(strings.Trim(m[1], `"'`))
	return u != "" && u != "root" && u != "0" && !strings.HasPrefix(u, "0:")
}

func matchesAny(line string, patterns []*regexp.Regexp) bool {
	for _, re := range patterns {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}
