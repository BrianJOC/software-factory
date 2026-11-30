package runner

import (
	"fmt"
	"path/filepath"
	"strings"
)

// NextAction describes the exact deterministic step a host agent (Model A) or human must take next.
type NextAction struct {
	RunID             string   `json:"run_id"`
	RecipeID          string   `json:"recipe_id"`
	Status            string   `json:"status"`
	StageID           string   `json:"stage_id,omitempty"`
	StageKind         string   `json:"stage_kind,omitempty"`
	Action            string   `json:"action"`
	Skills            []string `json:"skills,omitempty"`
	SubagentIsolation string   `json:"subagent_isolation,omitempty"`
	ReadyAFKTickets   []string `json:"ready_afk_tickets,omitempty"`
	ReadyHITLTickets  []string `json:"ready_hitl_tickets,omitempty"`
	Instructions      string   `json:"instructions"`
	CompleteCommand   string   `json:"complete_command,omitempty"`
	ApproveCommand    string   `json:"approve_command,omitempty"`
	ResumeCommand     string   `json:"resume_command,omitempty"`
}

// ComputeNextAction inspects phase-state.json and returns structured Model A guidance for the host agent.
func ComputeNextAction(repoDir, runID string) (NextAction, error) {
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return NextAction{}, err
	}
	st, err := LoadState(absRepo, runID)
	if err != nil {
		return NextAction{}, err
	}
	na := NextAction{
		RunID:    st.RunID,
		RecipeID: st.RecipeID,
		Status:   st.Status,
		StageID:  st.CurrentStageID,
	}
	if st.Status == StatusCompleted {
		na.Action = "completed"
		na.Instructions = st.LastMessage
		return na, nil
	}
	if st.Status == StatusFailed {
		na.Action = "failed"
		na.Instructions = st.LastMessage
		return na, nil
	}

	rec, err := loadRecipe(absRepo, st.RecipePath)
	if err != nil {
		return NextAction{}, err
	}
	if st.CurrentStageIndex < 0 || st.CurrentStageIndex >= len(rec.Stages) {
		na.Action = "completed"
		return na, nil
	}

	stage := rec.Stages[st.CurrentStageIndex]
	kind, _ := stage["kind"].(string)
	stageID, _ := stage["id"].(string)
	na.StageID = stageID
	na.StageKind = kind
	na.ResumeCommand = fmt.Sprintf("trellis-run resume --run %s", st.RunID)

	_, approved := st.Approvals[stageID]
	_, completed := st.StageCompletions[stageID]
	if approved || (completed && kind != "human_approval") {
		na.Action = "resume"
		na.Instructions = fmt.Sprintf("Stage %q is ready to advance; run %s.", stageID, na.ResumeCommand)
		return na, nil
	}

	switch kind {
	case "human_approval":
		na.Action = "human_approval"
		na.SubagentIsolation = "human_gate"
		na.ApproveCommand = fmt.Sprintf("trellis-run approve --run %s --stage %s --approver <human>", st.RunID, stageID)
		reqArt, _ := stage["requires_artifact"].(string)
		na.Instructions = fmt.Sprintf("STOP for human approval on stage %q (artifact: %s). Do not self-approve; wait for explicit human sign-off, then run approve and resume.", stageID, reqArt)

	case "agent_skill":
		skill, _ := stage["skill"].(string)
		strip, _ := stage["strip_builder_reasoning"].(bool)
		na.Action = "run_skill"
		na.Skills = []string{skill}
		na.CompleteCommand = fmt.Sprintf("trellis-run complete-stage --run %s --stage %s", st.RunID, stageID)
		if strip {
			na.SubagentIsolation = "fresh_subagent_strip_builder_reasoning"
		} else if ctxIso, _ := stage["context_isolation"].(string); ctxIso == "fresh" {
			na.SubagentIsolation = "fresh_subagent"
		} else {
			na.SubagentIsolation = "shared_interactive"
		}
		na.Instructions = fmt.Sprintf("Execute skill %q using isolation=%s. When finished, run complete-stage and resume.", skill, na.SubagentIsolation)

	case "parallel_ready_frontier":
		na.Action = "run_ready_frontier"
		na.SubagentIsolation = "isolated_worktree_per_slice"
		frontier, err := ComputeReadyFrontier(filepath.Join(absRepo, ".trellis", "tickets"), st.TicketStates)
		if err == nil {
			for _, t := range frontier.ReadyAFK {
				na.ReadyAFKTickets = append(na.ReadyAFKTickets, t.ID)
			}
			for _, t := range frontier.ReadyHITL {
				na.ReadyHITLTickets = append(na.ReadyHITLTickets, t.ID)
			}
		}
		if len(na.ReadyHITLTickets) > 0 {
			na.Action = "human_approval"
			na.ApproveCommand = fmt.Sprintf("trellis-run approve --run %s --stage ticket:%s --approver <human>", st.RunID, na.ReadyHITLTickets[0])
			na.Instructions = fmt.Sprintf("STOP for human approval on ready HITL ticket(s) [%s] before execution.", strings.Join(na.ReadyHITLTickets, ", "))
		} else {
			na.CompleteCommand = fmt.Sprintf("trellis-run complete-stage --run %s --stage %s", st.RunID, stageID)
			na.Instructions = fmt.Sprintf("Spawn parallel isolated subagents/worktrees for ready AFK tickets [%s], verify each with verify-gate, then run complete-stage and resume.", strings.Join(na.ReadyAFKTickets, ", "))
		}

	case "parallel_review":
		na.Action = "run_parallel_review"
		na.SubagentIsolation = "fresh_subagent_strip_builder_reasoning"
		na.CompleteCommand = fmt.Sprintf("trellis-run complete-stage --run %s --stage %s", st.RunID, stageID)
		if tasks, ok := stage["tasks"].([]any); ok {
			for _, raw := range tasks {
				if tm, ok := raw.(map[string]any); ok {
					if s, ok := tm["skill"].(string); ok {
						na.Skills = append(na.Skills, s)
					}
				}
			}
		}
		na.Instructions = fmt.Sprintf("Spawn separate fresh-context subagents in parallel for [%s] passing ONLY git diff, spec, and verify-gate receipts (no builder chat). Collect verdict.json outputs, then run complete-stage and resume.", strings.Join(na.Skills, ", "))

	default:
		na.Action = "resume"
		na.Instructions = fmt.Sprintf("Run %s to execute deterministic stage %q (%s).", na.ResumeCommand, stageID, kind)
	}
	return na, nil
}
