package gate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
	"github.com/BrianJOC/software-factory/internal/schema"
	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

// BlastRadiusDetails summarizes Certance Gate G5 enforcement.
type BlastRadiusDetails struct {
	TicketID       string   `json:"ticket_id"`
	WriteAllowlist []string `json:"write_allowlist"`
	ChangedFiles   []string `json:"changed_files"`
	AllowedFiles   []string `json:"allowed_files"`
	Violations     []string `json:"violations"`
	ForbiddenHits  []string `json:"forbidden_hits"`
	ProtectedHits  []string `json:"protected_hits"`
	MaxFilesLimit  int      `json:"max_files_limit,omitempty"`
}

type blastRadiusConfig struct {
	extraForbiddenGlobs []string
	protectedPaths      []string
}

// CheckBlastRadius verifies that changedFiles stay within a ticket's scope.write_allowlist
// and (optionally) respect handoff.yaml forbidden_paths and max_files_per_slice.
func CheckBlastRadius(ticketPath, handoffPath, schemaDir string, changedFiles []string, baseSHA, headSHA string) Receipt {
	return checkBlastRadiusWithConfig(ticketPath, handoffPath, schemaDir, changedFiles, blastRadiusConfig{}, baseSHA, headSHA)
}

// checkBlastRadiusWithConfig verifies that changedFiles stay within a ticket's scope.write_allowlist
// while enforcing handoff.yaml forbidden_paths, garden.yaml forbidden_globs, and HITL-gated protected_paths.
func checkBlastRadiusWithConfig(ticketPath, handoffPath, schemaDir string, changedFiles []string, cfg blastRadiusConfig, baseSHA, headSHA string) Receipt {
	ticketMap, err := loadTicketMap(ticketPath, schemaDir)
	if err != nil {
		return inconclusiveReceipt("blast-radius", baseSHA, headSHA, err.Error())
	}

	ticketID, _ := ticketMap["id"].(string)
	executionMode, _ := ticketMap["execution_mode"].(string)
	scopeMap, _ := ticketMap["scope"].(map[string]any)
	allowlist := extractStringSlice(scopeMap["write_allowlist"])
	if len(allowlist) == 0 {
		return inconclusiveReceipt("blast-radius", baseSHA, headSHA, fmt.Sprintf("ticket %s has empty scope.write_allowlist", ticketPath))
	}

	var forbiddenPaths []string
	maxFiles := 0
	if handoffPath != "" {
		hm, err := loadHandoffMap(handoffPath, schemaDir)
		if err != nil {
			return inconclusiveReceipt("blast-radius", baseSHA, headSHA, err.Error())
		}
		if spec, ok := hm["specification"].(map[string]any); ok {
			if budget, ok := spec["blast_radius_budget"].(map[string]any); ok {
				forbiddenPaths = extractStringSlice(budget["forbidden_paths"])
				if mf, ok := budget["max_files_per_slice"].(float64); ok {
					maxFiles = int(mf)
				}
			}
		}
	}
	for _, g := range cfg.extraForbiddenGlobs {
		if s := strings.TrimSpace(g); s != "" {
			forbiddenPaths = append(forbiddenPaths, s)
		}
	}

	var protectedPaths []string
	for _, g := range cfg.protectedPaths {
		if s := strings.TrimSpace(g); s != "" {
			protectedPaths = append(protectedPaths, s)
		}
	}

	cleanChanged := make([]string, 0, len(changedFiles))
	for _, f := range changedFiles {
		if s := strings.TrimSpace(f); s != "" {
			cleanChanged = append(cleanChanged, filepath.ToSlash(s))
		}
	}
	sort.Strings(cleanChanged)

	details := BlastRadiusDetails{
		TicketID:       ticketID,
		WriteAllowlist: allowlist,
		ChangedFiles:   cleanChanged,
		AllowedFiles:   []string{},
		Violations:     []string{},
		ForbiddenHits:  []string{},
		ProtectedHits:  []string{},
		MaxFilesLimit:  maxFiles,
	}

	for _, f := range cleanChanged {
		isForbidden := false
		for _, fp := range forbiddenPaths {
			if gitdiff.MatchGlob(fp, f) {
				isForbidden = true
				details.ForbiddenHits = append(details.ForbiddenHits, f)
				break
			}
		}
		if isForbidden {
			continue
		}
		isProtected := false
		for _, pp := range protectedPaths {
			if gitdiff.MatchGlob(pp, f) {
				isProtected = true
				details.ProtectedHits = append(details.ProtectedHits, f)
				break
			}
		}
		if isProtected && executionMode != "HITL" {
			continue
		}
		matched := false
		for _, pat := range allowlist {
			if gitdiff.MatchGlob(pat, f) {
				matched = true
				break
			}
		}
		if matched {
			details.AllowedFiles = append(details.AllowedFiles, f)
		} else {
			details.Violations = append(details.Violations, f)
		}
	}

	var remediation []string
	if len(details.Violations) > 0 {
		remediation = append(remediation, fmt.Sprintf("Revert out-of-scope edits (%s) or update ticket %s scope.write_allowlist with approval.", strings.Join(details.Violations, ", "), ticketID))
	}
	if len(details.ForbiddenHits) > 0 {
		remediation = append(remediation, fmt.Sprintf("Revert edits to forbidden path(s): %s.", strings.Join(details.ForbiddenHits, ", ")))
	}
	if len(details.ProtectedHits) > 0 && executionMode != "HITL" {
		remediation = append(remediation, fmt.Sprintf("Revert edits to protected path(s) (%s) or move them to a HITL ticket with explicit scope.write_allowlist approval.", strings.Join(details.ProtectedHits, ", ")))
	}
	if maxFiles > 0 && len(cleanChanged) > maxFiles {
		remediation = append(remediation, fmt.Sprintf("Modified %d files, exceeding handoff max_files_per_slice (%d); split into smaller vertical slices.", len(cleanChanged), maxFiles))
	}

	status := StatusVerified
	exitCode := ExitVerified
	if len(remediation) > 0 {
		status = StatusFail
		exitCode = ExitFail
	}

	r := Receipt{
		Check:         "blast-radius",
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

func inconclusiveReceipt(check, baseSHA, headSHA, reason string) Receipt {
	r := Receipt{
		Check:         check,
		CommitSHA:     headSHA,
		BaseSHA:       baseSHA,
		OverallStatus: StatusInconclusive,
		ExitCode:      ExitInconclusive,
		Details:       map[string]string{"error": reason},
		Remediation:   []string{"INCONCLUSIVE is never a PASS; resolve input/schema error: " + reason},
	}
	_ = r.Finalize()
	return r
}

func loadTicketMap(path, schemaDir string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ticket %s: %w", path, err)
	}
	var parsed any
	if strings.HasSuffix(strings.ToLower(path), ".json") {
		if err := json.Unmarshal(data, &parsed); err != nil {
			return nil, fmt.Errorf("parse JSON ticket %s: %w", path, err)
		}
	} else {
		fm, _, hasFM, err := yamlparse.SplitFrontmatter(string(data))
		if err != nil {
			return nil, fmt.Errorf("parse ticket frontmatter %s: %w", path, err)
		}
		if !hasFM {
			return nil, fmt.Errorf("markdown ticket %s missing YAML frontmatter", path)
		}
		parsed, err = yamlparse.Parse(fm)
		if err != nil {
			return nil, fmt.Errorf("parse ticket YAML %s: %w", path, err)
		}
	}
	if schemaDir != "" {
		sp := filepath.Join(schemaDir, "ticket.schema.json")
		if _, err := os.Stat(sp); err == nil {
			v, err := schema.LoadFile(sp)
			if err != nil {
				return nil, err
			}
			if errs := v.Validate(parsed); len(errs) > 0 {
				return nil, fmt.Errorf("ticket %s schema errors: %s", path, strings.Join(errs, "; "))
			}
		}
	}
	m, ok := parsed.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("ticket %s root must be an object", path)
	}
	return m, nil
}

func loadHandoffMap(path, schemaDir string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read handoff %s: %w", path, err)
	}
	var parsed any
	if strings.HasSuffix(strings.ToLower(path), ".json") {
		if err := json.Unmarshal(data, &parsed); err != nil {
			return nil, fmt.Errorf("parse JSON handoff %s: %w", path, err)
		}
	} else {
		parsed, err = yamlparse.Parse(string(data))
		if err != nil {
			return nil, fmt.Errorf("parse YAML handoff %s: %w", path, err)
		}
	}
	if schemaDir != "" {
		sp := filepath.Join(schemaDir, "handoff.schema.json")
		if _, err := os.Stat(sp); err == nil {
			v, err := schema.LoadFile(sp)
			if err != nil {
				return nil, err
			}
			if errs := v.Validate(parsed); len(errs) > 0 {
				return nil, fmt.Errorf("handoff %s schema errors: %s", path, strings.Join(errs, "; "))
			}
		}
	}
	m, ok := parsed.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("handoff %s root must be an object", path)
	}
	return m, nil
}

func extractStringSlice(raw any) []string {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
