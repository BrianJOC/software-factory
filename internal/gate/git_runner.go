package gate

import (
	"fmt"
	"os"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
)

// CheckDiffIntegrityFromInputs loads diff text from diffFile or git diff and runs Certance G2.
func CheckDiffIntegrityFromInputs(repoDir, baseRef, headRef, diffFile string) Receipt {
	var diffText string
	var err error
	baseSHA := ""
	headSHA := ""

	if diffFile != "" {
		raw, rerr := os.ReadFile(diffFile)
		if rerr != nil {
			return inconclusiveReceipt("diff-integrity", "", "", fmt.Sprintf("read diff file %s: %v", diffFile, rerr))
		}
		diffText = string(raw)
	} else {
		diffText, err = gitdiff.RunGitDiff(repoDir, baseRef, headRef)
		if err != nil {
			return inconclusiveReceipt("diff-integrity", "", "", err.Error())
		}
		if baseRef != "" {
			baseSHA = gitdiff.ResolveCommitSHA(repoDir, baseRef)
		}
		headSHA = gitdiff.ResolveCommitSHA(repoDir, headRef)
	}
	return CheckDiffIntegrity(diffText, baseSHA, headSHA)
}

// CheckBlastRadiusFromInputs resolves changed files from explicit list or git diff and runs Certance G5.
func CheckBlastRadiusFromInputs(repoDir, ticketPath, handoffPath, schemaDir, baseRef, headRef string, explicitFiles []string) Receipt {
	extraForbidden, err := loadGardenForbiddenGlobs(repoDir)
	if err != nil {
		return inconclusiveReceipt("blast-radius", "", "", err.Error())
	}

	files := explicitFiles
	baseSHA := ""
	headSHA := ""
	if len(files) == 0 {
		files, err = gitdiff.RunGitChangedFiles(repoDir, baseRef, headRef)
		if err != nil {
			return inconclusiveReceipt("blast-radius", "", "", err.Error())
		}
		if baseRef != "" {
			baseSHA = gitdiff.ResolveCommitSHA(repoDir, baseRef)
		}
		headSHA = gitdiff.ResolveCommitSHA(repoDir, headRef)
	}
	return checkBlastRadiusWithForbidden(ticketPath, handoffPath, schemaDir, files, extraForbidden, baseSHA, headSHA)
}

// CheckDecisionCoverageWithGit resolves HEAD SHA if available and runs active DEC-xxx coverage.
func CheckDecisionCoverageWithGit(repoDir, handoffPath string, ticketInputs []string, schemaDir string) Receipt {
	headSHA := gitdiff.ResolveCommitSHA(repoDir, "HEAD")
	return CheckDecisionCoverage(handoffPath, ticketInputs, schemaDir, headSHA)
}
