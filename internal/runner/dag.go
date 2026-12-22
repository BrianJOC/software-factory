package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

// TicketNode represents a parsed local ticket in the dependency DAG.
type TicketNode struct {
	SHA           string   `json:"sha256"`
	Handoff       string   `json:"parent_handoff_id"`
	SpecHash      string   `json:"spec_hash"`
	Decisions     []string `json:"decision_ids"`
	ID            string   `json:"id"`
	Path          string   `json:"path"`
	ExecutionMode string   `json:"execution_mode"`
	Status        string   `json:"status"`
	BlockedBy     []string `json:"blocked_by"`
}

// ReadyFrontier partitions unclosed tickets into ready AFK, ready HITL, and blocked sets.
type ReadyFrontier struct {
	ReadyAFK  []TicketNode `json:"ready_afk"`
	ReadyHITL []TicketNode `json:"ready_hitl"`
	Blocked   []TicketNode `json:"blocked"`
	TotalOpen int          `json:"total_open"`
}

var blockingEdges = map[string]bool{
	"blocks":             true,
	"conditional-blocks": true,
	"waits-for":          true,
	"parent-child":       true,
}

// ComputeReadyFrontier evaluates .trellis/tickets/*.{md,json} and returns unblocked slices.
func ComputeReadyFrontier(ticketsDir string, completedOverride map[string]string) (ReadyFrontier, error) {
	nodes, err := readPlan(ticketsDir)
	if err != nil {
		return ReadyFrontier{}, err
	}
	return partition(nodes, completedOverride), nil
}

func readPlan(ticketsDir string) (map[string]TicketNode, error) {
	entries, err := os.ReadDir(ticketsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read tickets dir %s: %w", ticketsDir, err)
	}

	nodes := make(map[string]TicketNode)
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".md" && ext != ".json" {
			continue
		}
		full := filepath.Join(ticketsDir, e.Name())
		if e.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("invalid ticket symlink %s", full)
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			return nil, err
		}
		m, err := parseTicket(full, raw)
		if err != nil {
			return nil, err
		}
		id, _ := m["id"].(string)
		if !safeID(id) {
			return nil, fmt.Errorf("invalid ticket id in %s", full)
		}
		if _, dup := nodes[id]; dup {
			return nil, fmt.Errorf("duplicate ticket %s", id)
		}
		mode := str(m, "execution_mode")
		if _, present := m["execution_mode"]; !present {
			mode = "AFK"
		}
		if mode != "AFK" && mode != "HITL" {
			return nil, fmt.Errorf("invalid execution mode for %s", id)
		}
		var blockers []string
		if deps, ok := m["dependencies"].([]any); ok {
			for _, v := range deps {
				d, _ := v.(map[string]any)
				edge, target := str(d, "type"), str(d, "target_id")
				if !safeID(target) {
					return nil, fmt.Errorf("invalid dependency for %s", id)
				}
				if blockingEdges[edge] {
					blockers = append(blockers, target)
				} else if edge != "related" && edge != "supersedes" && edge != "discovered-from" {
					return nil, fmt.Errorf("unknown dependency %s for %s", edge, id)
				}
			}
		} else if _, exists := m["dependencies"]; exists {
			return nil, fmt.Errorf("invalid dependencies for %s", id)
		}
		sort.Strings(blockers)
		nodes[id] = TicketNode{ID: id, Path: full, ExecutionMode: mode, BlockedBy: blockers, Status: "open", SHA: digest(raw), Handoff: str(m, "parent_handoff_id"), SpecHash: str(m, "spec_hash"), Decisions: stringsOf(m["decision_ids"])}
	}
	for _, node := range nodes {
		for _, target := range node.BlockedBy {
			if _, ok := nodes[target]; !ok {
				return nil, fmt.Errorf("ticket %s missing dependency %s", node.ID, target)
			}
		}
	}
	return nodes, checkBlockingCycles(nodes)
}

func partition(nodes map[string]TicketNode, completed map[string]string) ReadyFrontier {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var frontier ReadyFrontier
	for _, id := range ids {
		n := nodes[id]
		if completed[id] == "closed" {
			continue
		}
		frontier.TotalOpen++
		isBlocked := false
		for _, depID := range n.BlockedBy {
			if completed[depID] != "closed" {
				isBlocked = true
				break
			}
		}
		if isBlocked {
			frontier.Blocked = append(frontier.Blocked, n)
			continue
		}
		if n.ExecutionMode == "HITL" {
			frontier.ReadyHITL = append(frontier.ReadyHITL, n)
		} else {
			frontier.ReadyAFK = append(frontier.ReadyAFK, n)
		}
	}
	return frontier
}

func parseTicketFile(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseTicket(path, raw)
}
func parseTicket(path string, raw []byte) (map[string]any, error) {
	var parsed any
	if strings.HasSuffix(strings.ToLower(path), ".json") {
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, fmt.Errorf("parse JSON ticket %s: %w", path, err)
		}
	} else {
		fm, _, hasFM, err := yamlparse.SplitFrontmatter(string(raw))
		if err != nil {
			return nil, fmt.Errorf("ticket %s: %w", path, err)
		}
		if !hasFM {
			return nil, fmt.Errorf("ticket %s missing YAML frontmatter", path)
		}
		parsed, err = yamlparse.Parse(fm)
		if err != nil {
			return nil, fmt.Errorf("ticket %s YAML: %w", path, err)
		}
	}
	m, ok := parsed.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("ticket %s root must be an object", path)
	}
	return m, nil
}

func checkBlockingCycles(nodes map[string]TicketNode) error {
	state := make(map[string]int)
	var dfs func(id string) error
	dfs = func(id string) error {
		state[id] = 1
		for _, dep := range nodes[id].BlockedBy {
			if _, exists := nodes[dep]; !exists {
				continue
			}
			if state[dep] == 1 {
				return fmt.Errorf("blocking dependency cycle detected involving %s -> %s", id, dep)
			}
			if state[dep] == 0 {
				if err := dfs(dep); err != nil {
					return err
				}
			}
		}
		state[id] = 2
		return nil
	}
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if state[id] == 0 {
			if err := dfs(id); err != nil {
				return err
			}
		}
	}
	return nil
}

func planDigest(v any) string { b, _ := json.Marshal(v); return digest(b) }

func activeTicketDir(repo, id string) (string, error) {
	root := filepath.Join(repo, ".trellis", "tickets")
	if !safeID(id) {
		return root, nil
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

func currentPlan(repo string) (map[string]TicketNode, error) {
	h, _, err := loadLatestHandoff(repo)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	dir, err := activeTicketDir(repo, str(h, "handoff_id"))
	if err != nil {
		return nil, err
	}
	nodes, err := readPlan(dir)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		return nil, fmt.Errorf("empty ticket plan")
	}
	if h == nil {
		return nodes, nil
	}
	spec, _ := h["specification"].(map[string]any)
	for id, tk := range nodes {
		if tk.Handoff == "" || tk.Handoff != str(h, "handoff_id") || tk.SpecHash == "" || tk.SpecHash != str(spec, "spec_hash") {
			return nil, fmt.Errorf("ticket %s does not match parent handoff or spec hash", id)
		}
	}
	return nodes, nil
}

func checkFrozenPlan(repo string, st *PhaseState, id string) error {
	f := st.Frontiers[id]
	if f == nil || f.Items == nil || len(f.Plan) == 0 || f.PlanSHA != planDigest(f.Plan) {
		return fmt.Errorf("invalid plan checkpoint for %s", id)
	}
	nodes, err := currentPlan(repo)
	if err != nil {
		return err
	}
	if planDigest(nodes) != f.PlanSHA {
		return fmt.Errorf("ticket plan changed during %s", id)
	}
	if st.FrozenSpecHash != "" && discoverHandoffSpecHash(repo) != st.FrozenSpecHash {
		return fmt.Errorf("frozen spec changed")
	}
	for key, status := range st.TicketStates {
		if status != "closed" || f.Items[key] == nil || f.Items[key].Status != "verified" {
			return fmt.Errorf("missing verified progress for %s", key)
		}
	}
	for key, it := range f.Items {
		tk, ok := nodes[key]
		if !ok || it == nil || planDigest(it.Ticket) != planDigest(tk) {
			return fmt.Errorf("unexpected ticket checkpoint %s", key)
		}
		if (it.Status == "verified") != (st.TicketStates[key] == "closed") {
			return fmt.Errorf("invalid closure for %s", key)
		}
		if tk.ExecutionMode == "HITL" && st.Approvals["ticket:"+key].Approver == "" {
			return fmt.Errorf("missing human clearance for %s", key)
		}
		for _, dep := range tk.BlockedBy {
			if f.Items[dep] == nil || f.Items[dep].Status != "verified" {
				return fmt.Errorf("unverified prerequisite %s for %s", dep, key)
			}
		}
	}
	return nil
}

// Block every transition on interrupted post-checks or invalid completed frontiers.
var inputApprovalStages = []string{"handoff_approval", "architecture_approval", "spec_approval_gate"}

// The initial approval allows the specification to be drafted. Architecture
// approval pins the whole document, including the final specification.
func approvalInput(repo, stage string) (string, error) {
	h, path, err := loadLatestHandoff(repo)
	if err != nil {
		return "", err
	}
	if stage == "handoff_approval" {
		spec, _ := h["specification"].(map[string]any)
		delete(spec, "spec_hash")
		delete(spec, "spec_path")
		if len(spec) == 0 {
			delete(h, "specification")
		}
	}
	return planDigest([]any{filepath.Base(path), h}), nil
}

func checkPriorSteps(repo string, st *PhaseState, rec parsedRecipe) error {
	if st.PostCheck != "" {
		return fmt.Errorf("unknown post-check outcome for %s, inspect before starting a new run", st.PostCheck)
	}
	if st.Mode == ModeDryRun {
		return nil
	}
	for _, id := range inputApprovalStages {
		if _, approved := st.Approvals[id]; approved {
			current, err := approvalInput(repo, id)
			if err != nil || st.StageEvidence[id] != current {
				return fmt.Errorf("approved handoff changed since %s", id)
			}
		}
	}
	// A checkpoint can lose every PR field. Reconcile the audit before
	// dispatching work or publishing, even when the link appears absent.
	checkHistory := st.PullRequest != nil || st.FeedbackHead != "" || st.FeedbackBase != ""
	var reviewStage string
	for i, stage := range rec.Stages {
		if str(stage, "kind") == "pull_request_review" {
			checkHistory = true
			if i == st.CurrentStageIndex {
				reviewStage = str(stage, "id")
			}
		}
	}
	if checkHistory {
		if err := checkPRHistory(repo, st, reviewStage); err != nil {
			return err
		}
	}
	// Ticket worktrees can remain intact while the coordinator moves.
	// Only an explicit reverify transition may retire a linked revision.
	if st.PullRequest != nil || st.FeedbackHead != "" {
		expected := st.FeedbackHead
		if st.PullRequest != nil {
			if expected != "" && expected != st.PullRequest.Head {
				return fmt.Errorf("feedback and linked PR revisions disagree")
			}
			expected = st.PullRequest.Head
		}
		if st.nextHead != "" {
			expected = st.nextHead
		}
		head, e := reviewHead(repo)
		if e != nil || head != expected {
			return fmt.Errorf("linked PR revision changed, inspect before explicit reverification")
		}
	}
	if st.PreparedSpec != nil {
		handoff, _, err := loadLatestHandoff(repo)
		current := preparedSpec(repo, handoff)
		if err != nil || current == nil || *current != *st.PreparedSpec {
			return fmt.Errorf("prepared specification changed or missing, inspect the handoff and spec before continuing")
		}
	}
	for _, stage := range rec.Stages[:st.CurrentStageIndex] {
		if err := checkStageEvidence(repo, st, stage); err != nil {
			return err
		}
		if str(stage, "kind") != "parallel_ready_frontier" {
			continue
		}
		id := str(stage, "id")
		if err := checkFrozenPlan(repo, st, id); err != nil {
			return err
		}
		f := st.Frontiers[id]
		snap := *st
		snap.CurrentStageID = id
		uncovered, err := feedbackFiles(repo, st.FeedbackBase, st.FeedbackHead)
		if err != nil {
			return err
		}
		for key, tk := range f.Plan {
			if f.Items[key] == nil || f.Items[key].Status != "verified" {
				return fmt.Errorf("missing completed ticket %s", key)
			}
			p, err := newPipeline(repo, &snap, stage, tk, nil, nil)
			if err != nil {
				return err
			}
			p.uncovered = uncovered
			if err = p.validateProgress(); err != nil {
				return err
			}
		}
		if len(uncovered) > 0 {
			return fmt.Errorf("feedback outside verified ticket scope (%d paths)", len(uncovered))
		}
	}
	return nil
}

func (f *FrontierState) pendingReady() bool {
	ready, _, _ := f.ready()
	for _, tk := range ready {
		if tk.ID == f.PendingTicket {
			return tk.ExecutionMode == "HITL" && f.Items[tk.ID] == nil
		}
	}
	return false
}

// ready returns existing admissions before new work, then orders new tickets by ID.
func (f *FrontierState) ready() (ready []TicketNode, blocked []string, open int) {
	done := map[string]string{}
	for id, it := range f.Items {
		if it.Status == "verified" {
			done[id] = "closed"
		}
	}
	frontier := partition(f.Plan, done)
	for _, tk := range frontier.Blocked {
		blocked = append(blocked, tk.ID)
	}
	ready = append(frontier.ReadyAFK, frontier.ReadyHITL...)
	sort.Slice(ready, func(i, j int) bool {
		a, b := f.Items[ready[i].ID] != nil, f.Items[ready[j].ID] != nil
		if a != b {
			return a
		}
		return ready[i].ID < ready[j].ID
	})
	return ready, blocked, frontier.TotalOpen
}
