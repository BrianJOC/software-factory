package gate

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	pemBlockRe  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	envSecretRe = regexp.MustCompile(`(?m)(\b(?:PGPASSWORD|[A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|API_KEY|ACCESS_KEY|AUTH_KEY))\s*[:=]\s*['"]?)([^'"\s\n]+)(['"]?)`)
	bearerRe    = regexp.MustCompile(`(\bBearer\s+)([A-Za-z0-9._-]{12,})`)
	awsKeyRe    = regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)
	ghTokenRe   = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`)
)

// RedactText scrubs high-confidence secrets from Evidence Packets, plan text, and diff logs.
func RedactText(input string) (string, int) {
	count := 0
	out := pemBlockRe.ReplaceAllStringFunc(input, func(_ string) string {
		count++
		return "[REDACTED_PRIVATE_KEY]"
	})
	out = envSecretRe.ReplaceAllStringFunc(out, func(m string) string {
		parts := envSecretRe.FindStringSubmatch(m)
		if len(parts) != 4 {
			return m
		}
		val := parts[2]
		if isPlaceholderValue(val) {
			return m
		}
		count++
		return parts[1] + "[REDACTED]" + parts[3]
	})
	out = bearerRe.ReplaceAllStringFunc(out, func(m string) string {
		parts := bearerRe.FindStringSubmatch(m)
		if len(parts) != 3 {
			return m
		}
		if isPlaceholderValue(parts[2]) {
			return m
		}
		count++
		return parts[1] + "[REDACTED]"
	})
	out = awsKeyRe.ReplaceAllStringFunc(out, func(_ string) string {
		count++
		return "[REDACTED_AWS_KEY]"
	})
	out = ghTokenRe.ReplaceAllStringFunc(out, func(_ string) string {
		count++
		return "[REDACTED_GH_TOKEN]"
	})
	return out, count
}

// WriteRedactedFile writes redacted output with strict 0600 permissions.
func WriteRedactedFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o600)
}

func isPlaceholderValue(v string) bool {
	if v == "" || v == "[REDACTED]" || v == "REDACTED" {
		return true
	}
	if strings.HasPrefix(v, "$") || strings.HasPrefix(v, "<") || strings.HasPrefix(v, "{{") {
		return true
	}
	return false
}
