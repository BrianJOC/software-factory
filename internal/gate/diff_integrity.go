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
	}
)

// DiffFinding captures one test-integrity or suppression violation.
type DiffFinding struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Kind   string `json:"kind"`
	Sample string `json:"sample"`
}

// DiffIntegrityDetails summarizes Certance Gate G2 checks.
type DiffIntegrityDetails struct {
	FilesInspected    int           `json:"files_inspected"`
	DeletedAssertions []DiffFinding `json:"deleted_assertions"`
	NewSkips          []DiffFinding `json:"new_skips"`
	NewSuppressions   []DiffFinding `json:"new_suppressions"`
	CoEditedTestFiles []string      `json:"co_edited_test_files"`
}

// CheckDiffIntegrity inspects a unified diff for weakened tests, skip markers, or linter suppressions.
func CheckDiffIntegrity(diffText, baseSHA, headSHA string) Receipt {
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

	for _, f := range files {
		isTest := isTestFile(f.Path)
		if isTest {
			testFiles = append(testFiles, f.Path)
		} else if f.Path != "" {
			hasProdChanges = true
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
		}
	}

	if hasProdChanges && len(testFiles) > 0 {
		sort.Strings(testFiles)
		details.CoEditedTestFiles = testFiles
	}

	var remediation []string
	if len(details.DeletedAssertions) > 0 {
		remediation = append(remediation, fmt.Sprintf("Restore %d deleted test assertion(s) or open a human-approved waiver for Certance Gate G2.", len(details.DeletedAssertions)))
	}
	if len(details.NewSkips) > 0 {
		remediation = append(remediation, fmt.Sprintf("Remove %d newly added test skip/xfail marker(s); fix or quarantine tests outside the slice.", len(details.NewSkips)))
	}
	if len(details.NewSuppressions) > 0 {
		remediation = append(remediation, fmt.Sprintf("Remove %d lint/security suppression directive(s) and fix the underlying violation.", len(details.NewSuppressions)))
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
		strings.Contains(base, ".spec.") {
		return true
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == "tests" || seg == "__tests__" || seg == "spec" {
			return true
		}
	}
	return false
}

func matchesAny(line string, patterns []*regexp.Regexp) bool {
	for _, re := range patterns {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}
