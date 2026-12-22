package gate

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DecisionCoverageDetails summarizes active DEC-xxx traceability and ticket DAG acyclicity.
type DecisionCoverageDetails struct {
	HandoffID        string   `json:"handoff_id"`
	TicketsChecked   []string `json:"tickets_checked"`
	ActiveDecisions  []string `json:"active_decisions"`
	CoveredDecisions []string `json:"covered_decisions"`
	MissingDecisions []string `json:"missing_decisions"`
	UnknownDecisions []string `json:"unknown_decisions"`
	MissingTargets   []string `json:"missing_dependency_targets"`
	DAGCycles        []string `json:"dag_cycles"`
}

var hardBlockingEdgeTypes = map[string]bool{
	"blocks":             true,
	"conditional-blocks": true,
	"waits-for":          true,
	"parent-child":       true,
}

// A handoff directory isolates prior runs. Never silently fall back when
// the selected directory is invalid, empty or contains a stale member.
func scopedTickets(root, id string) (string, error) {
	root = filepath.Clean(root)
	if filepath.Base(root) != "tickets" || id == "" {
		return root, nil
	}
	if !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." {
		return "", fmt.Errorf("invalid handoff ID")
	}
	dir := filepath.Join(root, id)
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return root, nil
	}
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("invalid ticket directory for %s", id)
	}
	return dir, nil
}

// Resolve before cleaning so parent traversal follows the filesystem.
// Use the absolute location only for discovery. Check membership using the
// original input, including the original filename and any symlink.
func ticketLocation(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

// A standalone handoff can live outside .trellis. Discover any selected
// ticket set from both the handoff location and the supplied ticket paths.
func checkActiveMembership(handoff, id string, inputs, files []string, assignment bool) error {
	roots := map[string]bool{}
	abs, err := filepath.Abs(handoff)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(abs); filepath.Base(dir) == "handoffs" {
		roots[filepath.Join(filepath.Dir(dir), "tickets")] = true
	}
	for _, input := range inputs {
		dir, err := ticketLocation(input)
		if err != nil {
			return err
		}
		// A nested archive can have any depth. Include the spelling the
		// caller supplied so a symlink cannot hide its enclosing ticket set.
		original, err := filepath.Abs(input)
		if err != nil {
			return err
		}
		for _, path := range []string{original, dir} {
			for at := path; at != filepath.Dir(at); at = filepath.Dir(at) {
				if filepath.Base(at) == "tickets" {
					roots[at] = true
				}
				if filepath.Base(at) == ".trellis" {
					break
				}
			}
		}
	}
	for root := range roots {
		active, err := scopedTickets(root, id)
		if err != nil {
			return err
		}
		// A legacy Tier 3 assignment outside .trellis may deliberately
		// traverse a symlink to its physical sibling set. Coverage checks
		// that set separately. Never relax a scoped or managed directory.
		if assignment && active == root && filepath.Base(filepath.Dir(root)) != ".trellis" {
			continue
		}
		selected, err := os.Stat(active)
		// An external handoff may have no sibling ticket directory.
		if active == root && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		members, err := expandTicketInputs([]string{active})
		if err != nil {
			return err
		}
		visible := map[string]string{}
		for _, name := range members {
			visible[filepath.Base(name)] = name
		}
		for _, name := range files {
			// Split without lexical cleaning so a symlink followed by ".."
			// resolves to the parent actually used to read the file.
			parent, base := filepath.Split(name)
			if parent == "" {
				parent = "."
			}
			dir, dirErr := os.Stat(parent)
			actual, fileErr := os.Lstat(name)
			expected, memberErr := os.Lstat(visible[base])
			if dirErr != nil || fileErr != nil || memberErr != nil || !actual.Mode().IsRegular() ||
				!os.SameFile(dir, selected) || !os.SameFile(actual, expected) {
				return fmt.Errorf("ticket outside active handoff directory")
			}
		}
	}
	return nil
}

// CheckDecisionCoverage proves 100% of active DEC-xxx entries in handoffPath appear in ticketPaths
// and verifies there are no blocking dependency cycles.
func CheckDecisionCoverage(handoffPath string, ticketInputs []string, schemaDir, headSHA string) Receipt {
	handoffMap, err := loadHandoffMap(handoffPath, schemaDir)
	if err != nil {
		return inconclusiveReceipt("decision-coverage", "", headSHA, err.Error())
	}
	handoffID, _ := handoffMap["handoff_id"].(string)

	activeSet := make(map[string]bool)
	allKnownDecisions := make(map[string]bool)
	if ledger, ok := handoffMap["decision_ledger"].([]any); ok {
		for _, item := range ledger {
			dm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id, _ := dm["id"].(string)
			status, _ := dm["status"].(string)
			if id == "" {
				continue
			}
			allKnownDecisions[id] = true
			if status == "active" {
				activeSet[id] = true
			}
		}
	}

	spec, _ := handoffMap["specification"].(map[string]any)
	originalInputs := ticketInputs
	if len(ticketInputs) == 1 {
		location, e := ticketLocation(ticketInputs[0])
		if e != nil {
			return inconclusiveReceipt("decision-coverage", "", headSHA, e.Error())
		}
		path, e := scopedTickets(location, handoffID)
		if e != nil {
			return inconclusiveReceipt("decision-coverage", "", headSHA, e.Error())
		}
		if path != location {
			ticketInputs = []string{path}
		}
	}
	ticketFiles, err := expandTicketInputs(ticketInputs)
	if err != nil {
		return inconclusiveReceipt("decision-coverage", "", headSHA, err.Error())
	}
	if err := checkActiveMembership(handoffPath, handoffID, originalInputs, ticketFiles, false); err != nil {
		return inconclusiveReceipt("decision-coverage", "", headSHA, err.Error())
	}
	if len(ticketFiles) == 0 {
		return inconclusiveReceipt("decision-coverage", "", headSHA, "no ticket files found under provided --tickets paths")
	}

	coveredSet := make(map[string]bool)
	unknownDecSet := make(map[string]bool)
	ticketIDs := make(map[string]bool)
	blockingGraph := make(map[string][]string)
	var checkedIDs []string

	type depRef struct {
		from   string
		target string
		edge   string
	}
	var allDeps []depRef

	for _, tf := range ticketFiles {
		tm, err := loadTicketMap(tf, schemaDir)
		if err != nil {
			return inconclusiveReceipt("decision-coverage", "", headSHA, err.Error())
		}
		tid, _ := tm["id"].(string)
		if ticketIDs[tid] || tm["parent_handoff_id"] != handoffID || tm["spec_hash"] != spec["spec_hash"] {
			return inconclusiveReceipt("decision-coverage", "", headSHA, "duplicate or stale ticket "+tid)
		}
		ticketIDs[tid] = true
		checkedIDs = append(checkedIDs, tid)

		for _, did := range extractStringSlice(tm["decision_ids"]) {
			if activeSet[did] {
				coveredSet[did] = true
			} else if !allKnownDecisions[did] {
				unknownDecSet[did] = true
			}
		}

		if deps, ok := tm["dependencies"].([]any); ok {
			for _, rawDep := range deps {
				dm, ok := rawDep.(map[string]any)
				if !ok {
					continue
				}
				target, _ := dm["target_id"].(string)
				edgeType, _ := dm["type"].(string)
				allDeps = append(allDeps, depRef{from: tid, target: target, edge: edgeType})
				if hardBlockingEdgeTypes[edgeType] {
					blockingGraph[tid] = append(blockingGraph[tid], target)
				}
			}
		}
	}

	missingTargetSet := make(map[string]bool)
	for _, d := range allDeps {
		if hardBlockingEdgeTypes[d.edge] && !ticketIDs[d.target] {
			missingTargetSet[fmt.Sprintf("%s -[%s]-> %s", d.from, d.edge, d.target)] = true
		}
	}

	cycles := detectCycles(blockingGraph)

	activeList := sortedKeys(activeSet)
	coveredList := sortedKeys(coveredSet)
	var missingList []string
	for _, id := range activeList {
		if !coveredSet[id] {
			missingList = append(missingList, id)
		}
	}
	unknownList := sortedKeys(unknownDecSet)
	missingTargets := sortedKeys(missingTargetSet)
	sort.Strings(checkedIDs)

	details := DecisionCoverageDetails{
		HandoffID:        handoffID,
		TicketsChecked:   checkedIDs,
		ActiveDecisions:  activeList,
		CoveredDecisions: coveredList,
		MissingDecisions: missingList,
		UnknownDecisions: unknownList,
		MissingTargets:   missingTargets,
		DAGCycles:        cycles,
	}

	var remediation []string
	if len(missingList) > 0 {
		remediation = append(remediation, fmt.Sprintf("Add missing active decision ID(s) (%s) to ticket decision_ids so 100%% of active decisions are traced.", strings.Join(missingList, ", ")))
	}
	if len(unknownList) > 0 {
		remediation = append(remediation, fmt.Sprintf("Remove or register unknown decision ID(s) not present in handoff %s: %s.", handoffID, strings.Join(unknownList, ", ")))
	}
	if len(missingTargets) > 0 {
		remediation = append(remediation, fmt.Sprintf("Fix dangling blocking dependency target(s): %s.", strings.Join(missingTargets, "; ")))
	}
	if len(cycles) > 0 {
		remediation = append(remediation, fmt.Sprintf("Break blocking ticket DAG cycle(s): %s.", strings.Join(cycles, "; ")))
	}

	status := StatusVerified
	exitCode := ExitVerified
	if len(remediation) > 0 {
		status = StatusFail
		exitCode = ExitFail
	}

	r := Receipt{
		Check:         "decision-coverage",
		CommitSHA:     headSHA,
		OverallStatus: status,
		ExitCode:      exitCode,
		Details:       details,
		Remediation:   remediation,
	}
	_ = r.Finalize()
	return r
}

func expandTicketInputs(inputs []string) ([]string, error) {
	var files []string
	for _, in := range inputs {
		in = strings.TrimSpace(in)
		if in == "" {
			continue
		}
		info, err := os.Stat(in)
		if err != nil {
			return nil, fmt.Errorf("stat tickets path %s: %w", in, err)
		}
		if !info.IsDir() {
			files = append(files, in)
			continue
		}
		entries, err := os.ReadDir(in)
		if err != nil {
			return nil, fmt.Errorf("read tickets dir %s: %w", in, err)
		}
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext == ".md" || ext == ".json" {
				if e.Type()&os.ModeSymlink != 0 {
					return nil, fmt.Errorf("symlink in ticket directory %s", in)
				}
				files = append(files, filepath.Join(in, e.Name()))
			}
		}
	}
	sort.Strings(files)
	return files, nil
}

func detectCycles(graph map[string][]string) []string {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int)
	var stack []string
	cycleSet := make(map[string]bool)

	nodes := make([]string, 0, len(graph))
	for n := range graph {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)

	var dfs func(u string)
	dfs = func(u string) {
		state[u] = visiting
		stack = append(stack, u)
		neighbors := append([]string(nil), graph[u]...)
		sort.Strings(neighbors)
		for _, v := range neighbors {
			if state[v] == visiting {
				idx := 0
				for i, s := range stack {
					if s == v {
						idx = i
						break
					}
				}
				cycle := append(append([]string(nil), stack[idx:]...), v)
				cycleSet[strings.Join(cycle, " -> ")] = true
			} else if state[v] == unvisited {
				dfs(v)
			}
		}
		stack = stack[:len(stack)-1]
		state[u] = visited
	}

	for _, n := range nodes {
		if state[n] == unvisited {
			dfs(n)
		}
	}
	return sortedKeys(cycleSet)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
