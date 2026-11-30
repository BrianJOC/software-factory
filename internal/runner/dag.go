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
	entries, err := os.ReadDir(ticketsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return ReadyFrontier{}, nil
		}
		return ReadyFrontier{}, fmt.Errorf("read tickets dir %s: %w", ticketsDir, err)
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
		m, err := parseTicketFile(full)
		if err != nil {
			return ReadyFrontier{}, err
		}
		id, _ := m["id"].(string)
		if id == "" {
			continue
		}
		mode, _ := m["execution_mode"].(string)
		if mode == "" {
			mode = "AFK"
		}
		status, _ := m["status"].(string)
		if ov, ok := completedOverride[id]; ok && ov != "" {
			status = ov
		}
		var blockers []string
		if deps, ok := m["dependencies"].([]any); ok {
			for _, d := range deps {
				dm, ok := d.(map[string]any)
				if !ok {
					continue
				}
				edge, _ := dm["type"].(string)
				target, _ := dm["target_id"].(string)
				if blockingEdges[edge] && target != "" {
					blockers = append(blockers, target)
				}
			}
		}
		sort.Strings(blockers)
		nodes[id] = TicketNode{
			ID:            id,
			Path:          filepath.ToSlash(full),
			ExecutionMode: mode,
			Status:        status,
			BlockedBy:     blockers,
		}
	}

	if err := checkBlockingCycles(nodes); err != nil {
		return ReadyFrontier{}, err
	}

	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var frontier ReadyFrontier
	for _, id := range ids {
		n := nodes[id]
		if n.Status == "closed" {
			continue
		}
		frontier.TotalOpen++
		isBlocked := false
		for _, depID := range n.BlockedBy {
			dep, exists := nodes[depID]
			if !exists || dep.Status != "closed" {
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
	return frontier, nil
}

func parseTicketFile(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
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
