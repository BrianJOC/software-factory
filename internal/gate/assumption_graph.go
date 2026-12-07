package gate

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
	"github.com/BrianJOC/software-factory/internal/schema"
	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

// AssumptionGraphOptions controls scanning and strictness for verify-gate assumption-graph.
type AssumptionGraphOptions struct {
	RepoDir          string
	Dirs             []string
	SchemaDir        string
	RequireNodes     bool
	StrictSuperseded bool
	WarnOrphans      bool
}

// AssumptionGraphDetails summarizes assumption-graph integrity and invalidation propagation checks.
type AssumptionGraphDetails struct {
	DirsScanned          []string `json:"dirs_scanned"`
	NodesChecked         int      `json:"nodes_checked"`
	NodeIDs              []string `json:"node_ids"`
	DuplicateIDs         []string `json:"duplicate_ids"`
	DanglingDependsOn    []string `json:"dangling_depends_on"`
	Cycles               []string `json:"cycles"`
	BrokenCodeRefs       []string `json:"broken_code_refs"`
	MissingInvalidatedBy []string `json:"missing_invalidated_by"`
	InvalidatedChains    []string `json:"invalidated_chains"`
	SupersededChains     []string `json:"superseded_chains,omitempty"`
	OrphanRequirements   []string `json:"orphan_requirements,omitempty"`
}

type assumptionNode struct {
	ID            string
	Type          string
	Status        string
	DependsOn     []string
	CodeRefs      []string
	InvalidatedBy string
	RelPath       string
}

type discoveredMarkdown struct {
	AbsPath string
	RelPath string
}

// CheckAssumptionGraph scans Markdown assumption-graph nodes, validates their frontmatter
// against assumption-node.schema.json, checks structural DAG & code_refs integrity, and
// propagates invalidation (and optionally superseded status) to active downstream nodes.
func CheckAssumptionGraph(opts AssumptionGraphOptions) Receipt {
	repoDir := strings.TrimSpace(opts.RepoDir)
	if repoDir == "" {
		repoDir = "."
	}
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return inconclusiveReceipt("assumption-graph", "", "", fmt.Sprintf("resolve repo path %s: %v", repoDir, err))
	}
	realRepo, err := filepath.EvalSymlinks(absRepo)
	if err != nil {
		return inconclusiveReceipt("assumption-graph", "", "", fmt.Sprintf("resolve repo symlinks %s: %v", absRepo, err))
	}
	headSHA := gitdiff.ResolveCommitSHA(absRepo, "HEAD")

	var cleanDirs []string
	for _, d := range opts.Dirs {
		if s := strings.TrimSpace(d); s != "" {
			cleanDirs = append(cleanDirs, s)
		}
	}
	if len(cleanDirs) == 0 {
		return inconclusiveReceipt("assumption-graph", "", headSHA, "at least one scan directory is required (--dirs)")
	}

	var validator *schema.Validator
	if strings.TrimSpace(opts.SchemaDir) != "" {
		sp := filepath.Join(opts.SchemaDir, "assumption-node.schema.json")
		v, err := schema.LoadFile(sp)
		if err != nil {
			return inconclusiveReceipt("assumption-graph", "", headSHA, fmt.Sprintf("load assumption-node schema %s: %v", sp, err))
		}
		validator = v
	}

	var dirsScanned []string
	seenFiles := make(map[string]bool)
	var mdFiles []discoveredMarkdown

	for _, dir := range cleanDirs {
		resolved := dir
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(absRepo, resolved)
		}
		resolved = filepath.Clean(resolved)
		info, err := os.Stat(resolved)
		if err != nil {
			return inconclusiveReceipt("assumption-graph", "", headSHA, fmt.Sprintf("stat scan directory %s: %v", dir, err))
		}
		if !info.IsDir() {
			return inconclusiveReceipt("assumption-graph", "", headSHA, fmt.Sprintf("scan path %s is not a directory", dir))
		}

		displayDir := filepath.ToSlash(dir)
		if relDir, relErr := filepath.Rel(absRepo, resolved); relErr == nil && relDir != ".." && !strings.HasPrefix(relDir, ".."+string(filepath.Separator)) {
			displayDir = filepath.ToSlash(relDir)
		}
		dirsScanned = append(dirsScanned, displayDir)

		walkErr := filepath.WalkDir(resolved, func(path string, d fs.DirEntry, wErr error) error {
			if wErr != nil {
				return wErr
			}
			if d.IsDir() {
				if path != resolved && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.EqualFold(filepath.Ext(d.Name()), ".md") {
				return nil
			}
			cleanPath := filepath.Clean(path)
			if seenFiles[cleanPath] {
				return nil
			}
			seenFiles[cleanPath] = true

			relPath := filepath.ToSlash(cleanPath)
			if rel, rErr := filepath.Rel(absRepo, cleanPath); rErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				relPath = filepath.ToSlash(rel)
			}
			mdFiles = append(mdFiles, discoveredMarkdown{
				AbsPath: cleanPath,
				RelPath: relPath,
			})
			return nil
		})
		if walkErr != nil {
			return inconclusiveReceipt("assumption-graph", "", headSHA, fmt.Sprintf("walk scan directory %s: %v", dir, walkErr))
		}
	}

	sort.Strings(dirsScanned)
	sort.Slice(mdFiles, func(i, j int) bool {
		return mdFiles[i].RelPath < mdFiles[j].RelPath
	})

	var parsedNodes []assumptionNode
	for _, mf := range mdFiles {
		raw, err := os.ReadFile(mf.AbsPath)
		if err != nil {
			return inconclusiveReceipt("assumption-graph", "", headSHA, fmt.Sprintf("read %s: %v", mf.RelPath, err))
		}
		fm, _, hasFM, err := yamlparse.SplitFrontmatter(string(raw))
		if err != nil {
			return inconclusiveReceipt("assumption-graph", "", headSHA, fmt.Sprintf("parse frontmatter in %s: %v", mf.RelPath, err))
		}
		if !hasFM {
			continue
		}
		parsed, err := yamlparse.Parse(fm)
		if err != nil {
			return inconclusiveReceipt("assumption-graph", "", headSHA, fmt.Sprintf("parse YAML frontmatter in %s: %v", mf.RelPath, err))
		}
		m, ok := parsed.(map[string]any)
		if !ok {
			return inconclusiveReceipt("assumption-graph", "", headSHA, fmt.Sprintf("frontmatter in %s must be a YAML mapping", mf.RelPath))
		}
		if _, hasID := m["id"]; !hasID {
			continue
		}
		if validator != nil {
			if errs := validator.Validate(m); len(errs) > 0 {
				return inconclusiveReceipt("assumption-graph", "", headSHA, fmt.Sprintf("%s schema errors: %s", mf.RelPath, strings.Join(errs, "; ")))
			}
		}

		id, _ := m["id"].(string)
		nodeType, _ := m["type"].(string)
		status, _ := m["status"].(string)
		if strings.TrimSpace(id) == "" || strings.TrimSpace(nodeType) == "" || strings.TrimSpace(status) == "" {
			return inconclusiveReceipt("assumption-graph", "", headSHA, fmt.Sprintf("%s missing required string fields (id, type, status)", mf.RelPath))
		}
		invalidatedBy, _ := m["invalidated_by"].(string)

		parsedNodes = append(parsedNodes, assumptionNode{
			ID:            id,
			Type:          nodeType,
			Status:        status,
			DependsOn:     extractStringSlice(m["depends_on"]),
			CodeRefs:      extractStringSlice(m["code_refs"]),
			InvalidatedBy: invalidatedBy,
			RelPath:       mf.RelPath,
		})
	}

	if opts.RequireNodes && len(parsedNodes) == 0 {
		return inconclusiveReceipt("assumption-graph", "", headSHA, "no assumption graph nodes discovered under scanned directories (--require-nodes)")
	}

	nodesByID := make(map[string]assumptionNode, len(parsedNodes))
	filesByID := make(map[string][]string, len(parsedNodes))
	for _, n := range parsedNodes {
		filesByID[n.ID] = append(filesByID[n.ID], n.RelPath)
		if _, exists := nodesByID[n.ID]; !exists {
			nodesByID[n.ID] = n
		}
	}

	nodeIDSet := make(map[string]bool, len(nodesByID))
	for id := range nodesByID {
		nodeIDSet[id] = true
	}
	nodeIDs := sortedKeys(nodeIDSet)

	dupSet := make(map[string]bool)
	for id, files := range filesByID {
		if len(files) > 1 {
			dupSet[fmt.Sprintf("%s (%s)", id, strings.Join(files, ", "))] = true
		}
	}
	duplicateIDs := sortedKeys(dupSet)

	danglingSet := make(map[string]bool)
	depSets := make(map[string]map[string]bool, len(nodesByID))
	dependentSets := make(map[string]map[string]bool, len(nodesByID))
	brokenRefSet := make(map[string]bool)
	missingInvSet := make(map[string]bool)

	for _, n := range parsedNodes {
		if n.Status == "invalidated" && strings.TrimSpace(n.InvalidatedBy) == "" {
			missingInvSet[fmt.Sprintf("%s (%s)", n.ID, n.RelPath)] = true
		}
		for _, ref := range n.CodeRefs {
			if reason := validateCodeRef(absRepo, realRepo, ref); reason != "" {
				brokenRefSet[fmt.Sprintf("%s: %s (%s)", n.ID, ref, reason)] = true
			}
		}
		for _, dep := range n.DependsOn {
			if _, exists := nodesByID[dep]; !exists {
				danglingSet[fmt.Sprintf("%s -> %s", n.ID, dep)] = true
				continue
			}
			if depSets[n.ID] == nil {
				depSets[n.ID] = make(map[string]bool)
			}
			depSets[n.ID][dep] = true

			if dependentSets[dep] == nil {
				dependentSets[dep] = make(map[string]bool)
			}
			dependentSets[dep][n.ID] = true
		}
	}

	depGraph := make(map[string][]string, len(depSets))
	for id, set := range depSets {
		depGraph[id] = sortedKeys(set)
	}
	dependents := make(map[string][]string, len(dependentSets))
	for id, set := range dependentSets {
		dependents[id] = sortedKeys(set)
	}

	danglingDependsOn := sortedKeys(danglingSet)
	cycles := detectCycles(depGraph)
	brokenCodeRefs := sortedKeys(brokenRefSet)
	missingInvalidatedBy := sortedKeys(missingInvSet)
	invalidatedChains := traceActiveChains("invalidated", nodeIDs, nodesByID, dependents)
	supersededChains := traceActiveChains("superseded", nodeIDs, nodesByID, dependents)

	var orphanRequirements []string
	if opts.WarnOrphans {
		for _, id := range nodeIDs {
			n := nodesByID[id]
			if n.Status == "active" && n.Type == "requirement" && len(dependents[id]) == 0 && len(n.CodeRefs) == 0 {
				orphanRequirements = append(orphanRequirements, fmt.Sprintf("%s (%s)", n.ID, n.RelPath))
			}
		}
	}

	details := AssumptionGraphDetails{
		DirsScanned:          dirsScanned,
		NodesChecked:         len(parsedNodes),
		NodeIDs:              nodeIDs,
		DuplicateIDs:         duplicateIDs,
		DanglingDependsOn:    danglingDependsOn,
		Cycles:               cycles,
		BrokenCodeRefs:       brokenCodeRefs,
		MissingInvalidatedBy: missingInvalidatedBy,
		InvalidatedChains:    invalidatedChains,
		SupersededChains:     supersededChains,
		OrphanRequirements:   orphanRequirements,
	}

	var remediation []string
	if len(duplicateIDs) > 0 {
		remediation = append(remediation, fmt.Sprintf("Resolve duplicate assumption-graph node ID(s): %s.", strings.Join(duplicateIDs, "; ")))
	}
	if len(danglingDependsOn) > 0 {
		remediation = append(remediation, fmt.Sprintf("Fix dangling depends_on reference(s) to unknown node IDs: %s.", strings.Join(danglingDependsOn, "; ")))
	}
	if len(cycles) > 0 {
		remediation = append(remediation, fmt.Sprintf("Break cycle(s) in assumption dependency graph: %s.", strings.Join(cycles, "; ")))
	}
	if len(brokenCodeRefs) > 0 {
		remediation = append(remediation, fmt.Sprintf("Fix missing or out-of-repo code_refs: %s.", strings.Join(brokenCodeRefs, "; ")))
	}
	if len(missingInvalidatedBy) > 0 {
		remediation = append(remediation, fmt.Sprintf("Set non-empty invalidated_by provenance on invalidated node(s): %s.", strings.Join(missingInvalidatedBy, "; ")))
	}
	if len(invalidatedChains) > 0 {
		remediation = append(remediation, fmt.Sprintf("Reconcile active artifact(s) depending on invalidated node(s) (update/supersede or remove stale dependency): %s.", strings.Join(invalidatedChains, "; ")))
	}
	if opts.StrictSuperseded && len(supersededChains) > 0 {
		remediation = append(remediation, fmt.Sprintf("Reconcile active artifact(s) depending on superseded node(s) (--strict-superseded): %s.", strings.Join(supersededChains, "; ")))
	}

	status := StatusVerified
	exitCode := ExitVerified
	if len(remediation) > 0 {
		status = StatusFail
		exitCode = ExitFail
	}

	r := Receipt{
		Check:         "assumption-graph",
		CommitSHA:     headSHA,
		OverallStatus: status,
		ExitCode:      exitCode,
		Details:       details,
		Remediation:   remediation,
	}
	_ = r.Finalize()
	return r
}

func validateCodeRef(absRepo, realRepo, ref string) string {
	if strings.TrimSpace(ref) == "" {
		return "empty path"
	}
	if strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "\\") || filepath.IsAbs(ref) || filepath.IsAbs(filepath.FromSlash(ref)) {
		return "absolute path not allowed"
	}
	cleaned := filepath.Clean(filepath.FromSlash(ref))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || filepath.IsAbs(cleaned) {
		return "path escapes repository root"
	}
	target := filepath.Join(absRepo, cleaned)
	relCheck, err := filepath.Rel(absRepo, target)
	if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "path escapes repository root"
	}
	if _, err := os.Stat(target); err != nil {
		return "missing file"
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "symlink resolution failed"
	}
	relReal, err := filepath.Rel(realRepo, realTarget)
	if err != nil || relReal == "." || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) {
		return "symlink escapes repository root"
	}
	return ""
}

func traceActiveChains(startStatus string, nodeIDs []string, nodesByID map[string]assumptionNode, dependents map[string][]string) []string {
	chainSet := make(map[string]bool)
	for _, rootID := range nodeIDs {
		if nodesByID[rootID].Status != startStatus {
			continue
		}
		visited := map[string]bool{rootID: true}
		queue := [][]string{{rootID}}
		for len(queue) > 0 {
			path := queue[0]
			queue = queue[1:]
			cur := path[len(path)-1]
			for _, next := range dependents[cur] {
				if visited[next] {
					continue
				}
				visited[next] = true
				nextPath := make([]string, len(path)+1)
				copy(nextPath, path)
				nextPath[len(path)] = next
				nextNode := nodesByID[next]
				if nextNode.Status == "active" {
					chainSet[formatChain(nextPath, nodesByID)] = true
				}
				queue = append(queue, nextPath)
			}
		}
	}
	return sortedKeys(chainSet)
}

func formatChain(path []string, nodesByID map[string]assumptionNode) string {
	parts := make([]string, len(path))
	for i, id := range path {
		parts[i] = fmt.Sprintf("%s (%s)", id, nodesByID[id].Status)
	}
	line := strings.Join(parts, " -> ")
	leaf := nodesByID[path[len(path)-1]]
	if len(leaf.CodeRefs) > 0 {
		line += fmt.Sprintf(" [code: %s]", strings.Join(leaf.CodeRefs, ", "))
	}
	return line
}
