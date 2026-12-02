package factory

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BrianJOC/software-factory/internal/schema"
	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

const (
	MaxAgentsMDLines       = 80
	MaxSkillMDLines        = 200
	MaxSkillNameLen        = 64
	MaxSkillDescLen        = 1024
	MaxCatalogDescChars    = 8000
	MaxCompatibilityLength = 500
)

var (
	kebabCaseRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	mdLinkRE    = regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`)
)

var allowedFrontmatterKeys = map[string]bool{
	"name":          true,
	"description":   true,
	"license":       true,
	"compatibility": true,
	"metadata":      true,
	"allowed-tools": true,
}

var allowedSkillSubdirs = map[string]bool{
	"references": true,
	"assets":     true,
	"scripts":    true,
	"agents":     true,
}

var forbiddenRuntimeSubstrings = []string{
	"claude code",
	"openai codex",
	"codex cli",
	"hermes agent",
	"gemini cli",
	"antigravity",
	"cursor-agent",
	"${claude_skill_dir}",
}

var forbiddenRepoToolTokens = map[string]bool{
	"atlas":     true,
	"sqlc":      true,
	"terraform": true,
	"npm":       true,
	"npx":       true,
	"pytest":    true,
	"docker":    true,
	"kubectl":   true,
	"pip":       true,
	"pip3":      true,
}

// Options controls factory validation behavior.
type Options struct {
	Root          string
	Strict        bool
	RequireSkills []string
	CheckRecipes  bool
	Bundle        bool
}

// Result reports validation findings.
type Result struct {
	Errors         []string `json:"errors"`
	Warnings       []string `json:"warnings"`
	SkillsChecked  []string `json:"skills_checked"`
	SchemasChecked []string `json:"schemas_checked"`
	RecipesChecked []string `json:"recipes_checked"`
}

// OK returns true when there are no validation errors (and no warnings in strict mode).
func (r Result) OK(strict bool) bool {
	if len(r.Errors) > 0 {
		return false
	}
	if strict && len(r.Warnings) > 0 {
		return false
	}
	return true
}

// Validate runs all factory checks against opts.Root.
func Validate(opts Options) Result {
	res := Result{}
	root := opts.Root
	if root == "" {
		root = "."
	}

	validators := validateSchemas(root, opts.CheckRecipes, &res)
	if opts.Bundle {
		validateBundleVersion(root, &res)
	} else {
		validateAgentsMD(root, &res)
	}
	foundSkills := validateSkills(root, &res)
	for _, req := range opts.RequireSkills {
		req = strings.TrimSpace(req)
		if req == "" {
			continue
		}
		if !foundSkills[req] {
			res.Errors = append(res.Errors, fmt.Sprintf("required skill %q not found under skills/%s/SKILL.md", req, req))
		}
	}
	validateTrellisArtifacts(root, validators, &res)
	validatePluginManifests(root, &res)
	if opts.CheckRecipes {
		validateRecipesAndRouting(root, validators, foundSkills, &res)
	}

	sort.Strings(res.SkillsChecked)
	sort.Strings(res.SchemasChecked)
	sort.Strings(res.RecipesChecked)
	return res
}

func validateSchemas(root string, checkRecipes bool, res *Result) map[string]*schema.Validator {
	validators := make(map[string]*schema.Validator)
	requiredSchemas := []string{
		"handoff.schema.json",
		"ticket.schema.json",
		"verdict.schema.json",
		"postmortem.schema.json",
	}
	if checkRecipes {
		requiredSchemas = append(requiredSchemas, "model-routing.schema.json", "recipe.schema.json")
	}

	schemasDir := filepath.Join(root, "schemas")
	entries, err := os.ReadDir(schemasDir)
	if err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf("schemas/: %v", err))
		return validators
	}
	present := make(map[string]bool)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".schema.json") {
			continue
		}
		full := filepath.Join(schemasDir, e.Name())
		v, err := schema.LoadFile(full)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("schemas/%s: %v", e.Name(), err))
			continue
		}
		validators[e.Name()] = v
		present[e.Name()] = true
		res.SchemasChecked = append(res.SchemasChecked, e.Name())
	}
	for _, req := range requiredSchemas {
		if !present[req] {
			res.Errors = append(res.Errors, fmt.Sprintf("missing required schema schemas/%s", req))
		}
	}
	return validators
}

func validateAgentsMD(root string, res *Result) {
	path := filepath.Join(root, "AGENTS.md")
	data, err := os.ReadFile(path)
	if err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf("AGENTS.md: %v", err))
		return
	}
	lines := countLines(string(data))
	if lines >= MaxAgentsMDLines {
		res.Errors = append(res.Errors, fmt.Sprintf("AGENTS.md has %d lines; must be strictly < %d lines", lines, MaxAgentsMDLines))
	}
}

func validateBundleVersion(root string, res *Result) {
	path := filepath.Join(root, "VERSION")
	data, err := os.ReadFile(path)
	if err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf("VERSION: %v", err))
		return
	}
	if strings.TrimSpace(string(data)) == "" {
		res.Errors = append(res.Errors, "VERSION: file must not be empty")
	}
}

func validateSkills(root string, res *Result) map[string]bool {
	found := make(map[string]bool)
	skillsDir := filepath.Join(root, "skills")
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return found
		}
		res.Errors = append(res.Errors, fmt.Sprintf("skills/: %v", err))
		return found
	}

	var skillNames []string
	for _, e := range entries {
		if e.IsDir() {
			skillNames = append(skillNames, e.Name())
		}
	}
	sort.Strings(skillNames)

	totalDescChars := 0
	for _, dirName := range skillNames {
		skillDir := filepath.Join(skillsDir, dirName)
		skillPath := filepath.Join(skillDir, "SKILL.md")
		raw, err := os.ReadFile(skillPath)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s: missing SKILL.md (%v)", dirName, err))
			continue
		}
		found[dirName] = true
		res.SkillsChecked = append(res.SkillsChecked, dirName)

		content := string(raw)
		lineCount := countLines(content)
		if lineCount >= MaxSkillMDLines {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: %d lines (must be strictly < %d)", dirName, lineCount, MaxSkillMDLines))
		}

		fmRaw, body, hasFM, err := yamlparse.SplitFrontmatter(content)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: %v", dirName, err))
			continue
		}
		if !hasFM {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: missing YAML frontmatter", dirName))
			continue
		}
		parsed, err := yamlparse.Parse(fmRaw)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md frontmatter: %v", dirName, err))
			continue
		}
		fm, ok := parsed.(map[string]any)
		if !ok {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: frontmatter must be a YAML mapping", dirName))
			continue
		}

		for k := range fm {
			if !allowedFrontmatterKeys[k] {
				res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: forbidden non-spec frontmatter key %q (only the 6 agentskills.io fields are allowed)", dirName, k))
			}
		}

		nameVal, ok := fm["name"].(string)
		if !ok || strings.TrimSpace(nameVal) == "" {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: frontmatter 'name' must be a non-empty string", dirName))
		} else {
			if len(nameVal) > MaxSkillNameLen || !kebabCaseRE.MatchString(nameVal) {
				res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: invalid kebab-case name %q", dirName, nameVal))
			}
			if nameVal != dirName {
				res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: frontmatter name %q does not match folder name %q", dirName, nameVal, dirName))
			}
		}

		descVal, ok := fm["description"].(string)
		if !ok || strings.TrimSpace(descVal) == "" {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: frontmatter 'description' must be a non-empty string", dirName))
		} else {
			if len([]rune(descVal)) > MaxSkillDescLen {
				res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: description length %d exceeds %d", dirName, len([]rune(descVal)), MaxSkillDescLen))
			}
			totalDescChars += len([]rune(descVal))
		}

		if compat, exists := fm["compatibility"]; exists {
			cs, ok := compat.(string)
			if !ok || strings.TrimSpace(cs) == "" || len([]rune(cs)) > MaxCompatibilityLength {
				res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: compatibility must be a 1-%d char string", dirName, MaxCompatibilityLength))
			}
		}

		if meta, exists := fm["metadata"]; exists {
			mm, ok := meta.(map[string]any)
			if !ok {
				res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: metadata must be a string-to-string mapping", dirName))
			} else {
				for mk, mv := range mm {
					if _, isStr := mv.(string); !isStr {
						res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: metadata.%s must be a quoted string scalar", dirName, mk))
					}
				}
			}
		}

		if toolsRaw, exists := fm["allowed-tools"]; exists {
			validateAllowedTools(dirName, toolsRaw, res)
		}

		validateSkillDirectoryDepth(skillDir, dirName, res)
		validateRelativeLinks(skillDir, dirName, body, res)
		validatePassiveSkill(skillDir, dirName, content, skillNames, res)
	}

	if totalDescChars > MaxCatalogDescChars {
		res.Errors = append(res.Errors, fmt.Sprintf("skills/: catalog description budget %d chars exceeds %d char Tier-1 ceiling", totalDescChars, MaxCatalogDescChars))
	}

	return found
}

func validateAllowedTools(skillName string, raw any, res *Result) {
	s, ok := raw.(string)
	if !ok || strings.TrimSpace(s) == "" {
		res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: allowed-tools must be a non-empty space-separated string", skillName))
		return
	}
	isReadOnly := strings.HasPrefix(skillName, "review-") || skillName == "grill-and-size"
	tokens := splitToolTokens(s)
	for _, tok := range tokens {
		base := tok
		arg := ""
		if idx := strings.Index(tok, "("); idx != -1 {
			base = tok[:idx]
			arg = strings.TrimSuffix(tok[idx+1:], ")")
		}
		if isReadOnly {
			if base == "Write" || base == "Edit" || base == "Bash" {
				res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: read-only skill cannot declare mutating tool %q in allowed-tools", skillName, tok))
			}
		}
		for _, piece := range strings.Fields(strings.ToLower(base + " " + arg)) {
			clean := strings.Trim(piece, "./*:")
			if forbiddenRepoToolTokens[clean] {
				res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: allowed-tools leaks target-repo binary %q; keep canonical skills repo-agnostic", skillName, clean))
			}
		}
	}
}

func splitToolTokens(s string) []string {
	var tokens []string
	var cur strings.Builder
	depth := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '(' {
			depth++
			cur.WriteByte(ch)
		} else if ch == ')' && depth > 0 {
			depth--
			cur.WriteByte(ch)
		} else if (ch == ' ' || ch == '\t') && depth == 0 {
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
		} else {
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func validateSkillDirectoryDepth(skillDir, skillName string, res *Result) {
	entries, err := os.ReadDir(skillDir)
	if err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf("skills/%s: %v", skillName, err))
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if !allowedSkillSubdirs[e.Name()] {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/%s: unsupported subdirectory (allowed: references, assets, scripts)", skillName, e.Name()))
			continue
		}
		subPath := filepath.Join(skillDir, e.Name())
		subEntries, err := os.ReadDir(subPath)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/%s: %v", skillName, e.Name(), err))
			continue
		}
		for _, se := range subEntries {
			if se.IsDir() {
				res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/%s/%s: progressive disclosure forbids nesting deeper than 1 level", skillName, e.Name(), se.Name()))
				continue
			}
			if e.Name() == "agents" {
				if se.Name() != "openai.yaml" {
					res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/agents/%s: only openai.yaml sidecar is allowed under agents/", skillName, se.Name()))
					continue
				}
				rawSidecar, err := os.ReadFile(filepath.Join(subPath, se.Name()))
				if err != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/agents/openai.yaml: %v", skillName, err))
					continue
				}
				if _, err := yamlparse.Parse(string(rawSidecar)); err != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/agents/openai.yaml: invalid YAML: %v", skillName, err))
				}
			}
		}
	}
}

func validateRelativeLinks(skillDir, skillName, body string, res *Result) {
	matches := mdLinkRE.FindAllStringSubmatch(body, -1)
	for _, m := range matches {
		target := strings.TrimSpace(m[1])
		if target == "" || strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "mailto:") {
			continue
		}
		if idx := strings.Index(target, "#"); idx != -1 {
			target = target[:idx]
		}
		clean := filepath.ToSlash(filepath.Clean(target))
		if strings.HasPrefix(clean, "..") || strings.HasPrefix(clean, "/") {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: relative link %q escapes skill directory", skillName, target))
			continue
		}
		parts := strings.Split(clean, "/")
		if len(parts) != 2 || !allowedSkillSubdirs[parts[0]] {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: link %q must target references/<file>, assets/<file>, or scripts/<file> (max 1 level deep)", skillName, target))
			continue
		}
		resolved := filepath.Join(skillDir, filepath.FromSlash(clean))
		info, err := os.Stat(resolved)
		if err != nil || info.IsDir() {
			res.Errors = append(res.Errors, fmt.Sprintf("skills/%s/SKILL.md: broken relative link %q", skillName, target))
		}
	}
}

func validatePassiveSkill(skillDir, skillName, skillContent string, allSkills []string, res *Result) {
	filesToScan := map[string]string{
		filepath.ToSlash(filepath.Join("skills", skillName, "SKILL.md")): skillContent,
	}
	refsDir := filepath.Join(skillDir, "references")
	if entries, err := os.ReadDir(refsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			p := filepath.Join(refsDir, e.Name())
			if data, err := os.ReadFile(p); err == nil {
				filesToScan[filepath.ToSlash(filepath.Join("skills", skillName, "references", e.Name()))] = string(data)
			}
		}
	}

	seqVerbs := []string{"next, run ", "then run ", "then invoke ", "after running ", "before running ", "hand off to ", "invoke skill "}
	for relPath, text := range filesToScan {
		lower := strings.ToLower(text)
		for _, forbidden := range forbiddenRuntimeSubstrings {
			if strings.Contains(lower, forbidden) {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: passive skill mentions specific agent runtime %q", relPath, forbidden))
			}
		}
		for _, sibling := range allSkills {
			if sibling == skillName {
				continue
			}
			for _, verb := range seqVerbs {
				phrase := verb + sibling
				if strings.Contains(lower, phrase) {
					res.Errors = append(res.Errors, fmt.Sprintf("%s: passive skill hardcodes sequencing %q; sequencing belongs in .trellis/recipes/", relPath, phrase))
				}
			}
		}
	}
}

func validateTrellisArtifacts(root string, validators map[string]*schema.Validator, res *Result) {
	mapping := []struct {
		dir        string
		schemaName string
		mode       string
	}{
		{"handoffs", "handoff.schema.json", "yaml"},
		{"tickets", "ticket.schema.json", "ticket"},
		{"verdicts", "verdict.schema.json", "json"},
		{"postmortems", "postmortem.schema.json", "yaml"},
	}

	for _, item := range mapping {
		v := validators[item.schemaName]
		if v == nil {
			continue
		}
		dir := filepath.Join(root, ".trellis", item.dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			res.Errors = append(res.Errors, fmt.Sprintf(".trellis/%s: %v", item.dir, err))
			continue
		}
		for _, e := range entries {
			if e.IsDir() || e.Name() == ".gitkeep" || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			rel := filepath.ToSlash(filepath.Join(".trellis", item.dir, e.Name()))
			val, err := loadStructuredFile(p, item.mode)
			if err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", rel, err))
				continue
			}
			for _, verr := range v.Validate(val) {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %s", rel, verr))
			}
		}
	}
}

func validateRecipesAndRouting(root string, validators map[string]*schema.Validator, skills map[string]bool, res *Result) {
	routingPath := filepath.Join(root, ".trellis", "model-routing.yaml")
	routingVal, err := loadStructuredFile(routingPath, "yaml")
	if err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf(".trellis/model-routing.yaml: %v", err))
		return
	}
	if rv := validators["model-routing.schema.json"]; rv != nil {
		for _, verr := range rv.Validate(routingVal) {
			res.Errors = append(res.Errors, fmt.Sprintf(".trellis/model-routing.yaml: %s", verr))
		}
	}

	roleFamilies := make(map[string]string)
	if rm, ok := routingVal.(map[string]any); ok {
		if roles, ok := rm["roles"].(map[string]any); ok {
			for roleName, rawRole := range roles {
				if rMap, ok := rawRole.(map[string]any); ok {
					fam, _ := rMap["model_family"].(string)
					roleFamilies[roleName] = fam
				}
			}
		}
	}

	recipesDir := filepath.Join(root, ".trellis", "recipes")
	entries, err := os.ReadDir(recipesDir)
	if err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf(".trellis/recipes/: %v", err))
		return
	}
	recipeValidator := validators["recipe.schema.json"]
	recipeCount := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".recipe.yaml") {
			continue
		}
		recipeCount++
		res.RecipesChecked = append(res.RecipesChecked, e.Name())
		p := filepath.Join(recipesDir, e.Name())
		rel := filepath.ToSlash(filepath.Join(".trellis", "recipes", e.Name()))
		val, err := loadStructuredFile(p, "yaml")
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", rel, err))
			continue
		}
		if recipeValidator != nil {
			for _, verr := range recipeValidator.Validate(val) {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %s", rel, verr))
			}
		}
		checkRecipeReferences(rel, val, skills, roleFamilies, res)
	}
	if recipeCount == 0 {
		res.Errors = append(res.Errors, ".trellis/recipes/: no *.recipe.yaml files found")
	}
}

func checkRecipeReferences(rel string, val any, skills map[string]bool, roleFamilies map[string]string, res *Result) {
	rootMap, ok := val.(map[string]any)
	if !ok {
		return
	}
	stages, _ := rootMap["stages"].([]any)
	builderFamilies := make(map[string]bool)
	reviewerFamilies := make(map[string]bool)

	var inspectStage func(st map[string]any)
	inspectStage = func(st map[string]any) {
		kind, _ := st["kind"].(string)
		role, _ := st["role"].(string)
		if role != "" {
			fam, ok := roleFamilies[role]
			if !ok {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: unknown role %q (not in .trellis/model-routing.yaml)", rel, role))
			} else if strings.Contains(role, "implementer") {
				builderFamilies[fam] = true
			} else if strings.Contains(role, "reviewer") {
				reviewerFamilies[fam] = true
			}
		}
		if skillName, ok := st["skill"].(string); ok && skillName != "" {
			if !skills[skillName] {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: references unknown skill %q (missing skills/%s/SKILL.md)", rel, skillName, skillName))
			}
		}
		if skillList, ok := st["skills"].([]any); ok {
			for _, item := range skillList {
				if sn, ok := item.(string); ok {
					if !skills[sn] {
						res.Errors = append(res.Errors, fmt.Sprintf("%s: references unknown skill %q (missing skills/%s/SKILL.md)", rel, sn, sn))
					}
				}
			}
		}
		if kind == "parallel_ready_frontier" {
			if sub, ok := st["per_slice_pipeline"].([]any); ok {
				for _, s := range sub {
					if sm, ok := s.(map[string]any); ok {
						inspectStage(sm)
					}
				}
			}
		}
		if tasks, ok := st["tasks"].([]any); ok {
			for _, t := range tasks {
				if tm, ok := t.(map[string]any); ok {
					inspectStage(tm)
				}
			}
		}
	}

	for _, raw := range stages {
		if sm, ok := raw.(map[string]any); ok {
			inspectStage(sm)
		}
	}

	for rf := range reviewerFamilies {
		if builderFamilies[rf] {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: reviewer model_family %q matches builder model_family; adversarial review requires a distinct model family", rel, rf))
		}
	}
}

func loadStructuredFile(path, mode string) (any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if mode == "json" || ext == ".json" {
		var v any
		if err := json.Unmarshal(data, &v); err != nil {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
		return v, nil
	}
	if mode == "ticket" && ext == ".md" {
		fm, _, hasFM, err := yamlparse.SplitFrontmatter(string(data))
		if err != nil {
			return nil, err
		}
		if !hasFM {
			return nil, fmt.Errorf("markdown ticket missing YAML frontmatter")
		}
		return yamlparse.Parse(fm)
	}
	return yamlparse.Parse(string(data))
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

// ValidateTemplateFile validates a YAML, JSON, or Markdown-frontmatter template against a named schema.
func ValidateTemplateFile(repoRoot, templateRelPath, schemaFileName string) ([]string, error) {
	v, err := schema.LoadFile(filepath.Join(repoRoot, "schemas", schemaFileName))
	if err != nil {
		return nil, err
	}
	mode := "yaml"
	if strings.HasSuffix(templateRelPath, ".json") {
		mode = "json"
	} else if strings.HasSuffix(templateRelPath, ".md") {
		mode = "ticket"
	}
	val, err := loadStructuredFile(filepath.Join(repoRoot, templateRelPath), mode)
	if err != nil {
		return nil, err
	}
	return v.Validate(val), nil
}

// ListAllSkills returns sorted skill directory names under root/skills.
func ListAllSkills(root string) ([]string, error) {
	var names []string
	err := filepath.WalkDir(filepath.Join(root, "skills"), func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() && path != filepath.Join(root, "skills") {
			names = append(names, d.Name())
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	sort.Strings(names)
	return names, nil
}
