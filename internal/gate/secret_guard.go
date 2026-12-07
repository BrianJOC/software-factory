package gate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

var defaultForbiddenSecretGlobs = []string{
	"*.tfstate",
	"*.tfstate.*",
	"**/*.tfstate",
	"**/*.tfstate.*",
	"*.tfplan",
	"**/*.tfplan",
	"*.tfvars",
	"**/*.tfvars",
	".env",
	".env.*",
	"**/.env",
	"**/.env.*",
	".claude/settings.local.json",
	"**/.claude/settings.local.json",
	"*.key",
	"**/*.key",
	"*.pem",
	"**/*.pem",
	"id_rsa",
	"**/id_rsa",
	"id_ed25519",
	"**/id_ed25519",
}

var allowedExampleSuffixes = []string{
	".example",
	".example.yml",
	".example.yaml",
	".example.json",
	".tfvars.example",
	".env.example",
}

var secretLinePatterns = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"private_key_header", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
	{"aws_access_key_id", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"github_token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`)},
	{"pgpassword_literal", regexp.MustCompile(`\bPGPASSWORD\s*=\s*['"]?[^'"\s${}<>]{6,}`)},
	{"named_secret_env", regexp.MustCompile(`\b(AWS_SECRET_ACCESS_KEY|CLOUDFLARE_API_TOKEN|TELEGRAM_BOT_TOKEN|AKEYLESS_ACCESS_KEY|OPENAI_API_KEY|ANTHROPIC_API_KEY)\s*[:=]\s*['"]?[^'"\s${}<>]{8,}`)},
	{"bearer_token", regexp.MustCompile(`\bBearer\s+[A-Za-z0-9._-]{20,}`)},
}

// SecretFinding captures one forbidden path or leaked credential signature.
type SecretFinding struct {
	File   string `json:"file"`
	Line   int    `json:"line,omitempty"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

// SecretGuardDetails summarizes runtime-agnostic secret & state-file containment checks.
type SecretGuardDetails struct {
	FilesInspected       int             `json:"files_inspected"`
	ForbiddenPaths       []SecretFinding `json:"forbidden_paths"`
	CredentialSignatures []SecretFinding `json:"credential_signatures"`
}

// CheckSecretGuard inspects changed paths and unified diff lines for forbidden state/secret files and leaked tokens.
func CheckSecretGuard(diffText string, changedFiles []string, extraForbiddenGlobs []string, baseSHA, headSHA string) Receipt {
	parsed := gitdiff.ParseUnifiedDiff(diffText)
	fileSet := map[string]bool{}
	for _, f := range changedFiles {
		if norm := strings.TrimSpace(filepath.ToSlash(f)); norm != "" {
			fileSet[norm] = true
		}
	}
	for _, pf := range parsed {
		if pf.Path != "" {
			fileSet[filepath.ToSlash(pf.Path)] = true
		}
	}

	allFiles := make([]string, 0, len(fileSet))
	for f := range fileSet {
		allFiles = append(allFiles, f)
	}
	sort.Strings(allFiles)

	globs := append([]string{}, defaultForbiddenSecretGlobs...)
	globs = append(globs, extraForbiddenGlobs...)

	details := SecretGuardDetails{
		FilesInspected:       len(allFiles),
		ForbiddenPaths:       []SecretFinding{},
		CredentialSignatures: []SecretFinding{},
	}

	for _, f := range allFiles {
		if isAllowedExampleFile(f) {
			continue
		}
		for _, g := range globs {
			if gitdiff.MatchGlob(g, f) {
				details.ForbiddenPaths = append(details.ForbiddenPaths, SecretFinding{
					File:   f,
					Kind:   "forbidden_secret_or_state_path",
					Detail: fmt.Sprintf("matched forbidden pattern %q", g),
				})
				break
			}
		}
	}

	for _, pf := range parsed {
		for _, add := range pf.Added {
			for _, pat := range secretLinePatterns {
				if pat.re.MatchString(add.Text) {
					details.CredentialSignatures = append(details.CredentialSignatures, SecretFinding{
						File:   pf.Path,
						Line:   add.LineNo,
						Kind:   pat.kind,
						Detail: "matched high-confidence credential pattern (value redacted)",
					})
					break
				}
			}
		}
	}

	var remediation []string
	if len(details.ForbiddenPaths) > 0 {
		f0 := details.ForbiddenPaths[0]
		remediation = append(remediation, fmt.Sprintf("Blocked: %d forbidden secret/state path(s) in diff (first: %s, %s). Remove from git staging, ensure .gitignore excludes it, and use remote state / external secret injection.", len(details.ForbiddenPaths), f0.File, f0.Detail))
	}
	if len(details.CredentialSignatures) > 0 {
		f0 := details.CredentialSignatures[0]
		remediation = append(remediation, fmt.Sprintf("Blocked: %d credential signature(s) in added lines (first: %s:%d %s). Rotate the exposed credential and inject secrets out-of-band via SOPS/secret broker.", len(details.CredentialSignatures), f0.File, f0.Line, f0.Kind))
	}

	status := StatusVerified
	exitCode := ExitVerified
	if len(remediation) > 0 {
		status = StatusFail
		exitCode = ExitFail
	}

	r := Receipt{
		Check:         "secret-guard",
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

// CheckSecretGuardFromInputs runs secret-guard against staged changes, a diff file, or git base..head.
func CheckSecretGuardFromInputs(repoDir, baseRef, headRef, diffFile string, staged bool) Receipt {
	extraGlobs, err := loadGardenForbiddenGlobs(repoDir)
	if err != nil {
		return inconclusiveReceipt("secret-guard", "", "", err.Error())
	}

	var diffText string
	var files []string
	baseSHA, headSHA := "", ""

	switch {
	case diffFile != "":
		raw, rerr := os.ReadFile(diffFile)
		if rerr != nil {
			return inconclusiveReceipt("secret-guard", "", "", fmt.Sprintf("read diff file %s: %v", diffFile, rerr))
		}
		diffText = string(raw)
	case staged:
		diffText, err = gitdiff.RunGitStagedDiff(repoDir)
		if err != nil {
			return inconclusiveReceipt("secret-guard", "", "", err.Error())
		}
		files, err = gitdiff.RunGitStagedFiles(repoDir)
		if err != nil {
			return inconclusiveReceipt("secret-guard", "", "", err.Error())
		}
		headSHA = gitdiff.ResolveCommitSHA(repoDir, "HEAD")
	default:
		diffText, err = gitdiff.RunGitDiff(repoDir, baseRef, headRef)
		if err != nil {
			return inconclusiveReceipt("secret-guard", "", "", err.Error())
		}
		files, err = gitdiff.RunGitChangedFiles(repoDir, baseRef, headRef)
		if err != nil {
			return inconclusiveReceipt("secret-guard", "", "", err.Error())
		}
		if baseRef != "" {
			baseSHA = gitdiff.ResolveCommitSHA(repoDir, baseRef)
		}
		headSHA = gitdiff.ResolveCommitSHA(repoDir, headRef)
	}

	return CheckSecretGuard(diffText, files, extraGlobs, baseSHA, headSHA)
}

func isAllowedExampleFile(p string) bool {
	lower := strings.ToLower(filepath.ToSlash(p))
	for _, suf := range allowedExampleSuffixes {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

type gardenGateConfig struct {
	ForbiddenGlobs         []string `json:"forbidden_globs"`
	ProtectedPaths         []string `json:"protected_paths"`
	ProtectedResourceTypes []string `json:"protected_resource_types"`
}

func validateGardenProtectedPaths(parsed any, cfgPath string) error {
	m, ok := parsed.(map[string]any)
	if !ok {
		return nil
	}
	raw, exists := m["protected_paths"]
	if !exists {
		return nil
	}
	if raw == nil {
		return fmt.Errorf("invalid protected_paths in %s: expected array of non-empty strings, got null", cfgPath)
	}
	items, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("invalid protected_paths in %s: expected array of non-empty strings, got %T", cfgPath, raw)
	}
	for i, item := range items {
		s, ok := item.(string)
		if !ok {
			return fmt.Errorf("invalid protected_paths[%d] in %s: expected non-empty string, got %T", i, cfgPath, item)
		}
		if strings.TrimSpace(s) == "" {
			return fmt.Errorf("invalid protected_paths[%d] in %s: entry must not be blank", i, cfgPath)
		}
	}
	return nil
}

func loadGardenGateConfig(repoDir string) (gardenGateConfig, error) {
	if repoDir == "" {
		return gardenGateConfig{}, nil
	}
	cfgPath := filepath.Join(repoDir, ".trellis", "garden.yaml")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return gardenGateConfig{}, nil
		}
		return gardenGateConfig{}, fmt.Errorf("read %s: %w", cfgPath, err)
	}
	parsed, err := yamlparse.Parse(string(raw))
	if err != nil {
		return gardenGateConfig{}, fmt.Errorf("parse %s: %w", cfgPath, err)
	}
	if err := validateGardenProtectedPaths(parsed, cfgPath); err != nil {
		return gardenGateConfig{}, err
	}
	encoded, err := json.Marshal(parsed)
	if err != nil {
		return gardenGateConfig{}, err
	}
	var cfg gardenGateConfig
	if err := json.Unmarshal(encoded, &cfg); err != nil {
		return gardenGateConfig{}, fmt.Errorf("decode %s: %w", cfgPath, err)
	}
	return cfg, nil
}

func loadGardenForbiddenGlobs(repoDir string) ([]string, error) {
	cfg, err := loadGardenGateConfig(repoDir)
	if err != nil {
		return nil, err
	}
	return cfg.ForbiddenGlobs, nil
}
