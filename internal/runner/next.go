package runner

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// WorkItem identifies a single admitted skill report.
type WorkItem struct {
	TicketID        string   `json:"ticket_id"`
	StepID          string   `json:"step_id"`
	Skill           string   `json:"skill"`
	Attempt         int      `json:"attempt"`
	TicketPath      string   `json:"ticket_path"`
	RequiredGates   []string `json:"required_gates"`
	EvidencePath    string   `json:"evidence_path"`
	CompleteCommand string   `json:"complete_command"`
	SpecHash        string   `json:"spec_hash"`
}
type NextAction struct {
	ReviewRequests    []ReviewRequest `json:"review_requests,omitempty"`
	WorkItems         []WorkItem      `json:"work_items,omitempty"`
	RunID             string          `json:"run_id"`
	RecipeID          string          `json:"recipe_id"`
	Status            string          `json:"status"`
	StageID           string          `json:"stage_id,omitempty"`
	StageKind         string          `json:"stage_kind,omitempty"`
	Action            string          `json:"action"`
	Skills            []string        `json:"skills,omitempty"`
	SubagentIsolation string          `json:"subagent_isolation,omitempty"`
	ReadyAFKTickets   []string        `json:"ready_afk_tickets,omitempty"`
	ReadyHITLTickets  []string        `json:"ready_hitl_tickets,omitempty"`
	Instructions      string          `json:"instructions"`
	CompleteCommand   string          `json:"complete_command,omitempty"`
	ApproveCommand    string          `json:"approve_command,omitempty"`
	ResumeCommand     string          `json:"resume_command,omitempty"`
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
		return na, fmt.Errorf("missing stage checkpoint")
	}

	stage := rec.Stages[st.CurrentStageIndex]
	kind, _ := stage["kind"].(string)
	stageID, _ := stage["id"].(string)
	na.StageID = stageID
	na.StageKind = kind
	na.ResumeCommand = fmt.Sprintf("trellis-run resume --run %s", st.RunID)

	if rec.Digest != st.RecipeSHA || stageID != st.CurrentStageID {
		na.Action = "inspect"
		na.Instructions = "Preserve the legacy or mismatched checkpoint and start a fresh run."
		na.ResumeCommand = ""
		return na, nil
	}
	if err := checkPriorSteps(absRepo, &st, rec); err != nil {
		na.Action = "inspect"
		na.Instructions = err.Error()
		na.ResumeCommand = ""
		return na, nil
	}
	if i := expiredReview(absRepo, &st, rec); i >= 0 {
		na.Action = "resume"
		na.Instructions = fmt.Sprintf("Review %s expired. Resume to recheck the target before approval.", str(rec.Stages[i], "id"))
		return na, nil
	}
	_, approved := st.Approvals[stageID]
	_, completed := st.StageCompletions[stageID]
	if approved && kind == "human_approval" || completed && (kind == "agent_skill" || kind == "parallel_review") {
		na.Action = "resume"
		na.Instructions = fmt.Sprintf("Stage %q is ready to advance; run %s.", stageID, na.ResumeCommand)
		return na, nil
	}

	switch kind {
	case "pull_request_review":
		na.Instructions = prInstructions(&st)
		if st.PullRequest == nil {
			na.Action = "open_draft_pr"
			na.ResumeCommand += " --pr <number>"
		} else {
			na.Action = "check_pr_review"
			na.ResumeCommand += fmt.Sprintf(" --pr %d", st.PullRequest.Number)
			if req := st.Solo; req != nil {
				na.Action = "human_approval"
				na.SubagentIsolation = "human_gate"
				na.ApproveCommand = fmt.Sprintf("trellis-run approve --run %s --stage %s --approver %s --commit %s", st.RunID, stageID, req.Owner, req.Head)
				na.Instructions = fmt.Sprintf("Stop for explicit owner sign-off on %s at %s. Then recheck this PR and CI.", st.PullRequest.url(), req.Head)
			}
		}
		if st.LastMessage != "" && st.LastMessage != na.Instructions {
			na.Instructions += " " + st.LastMessage
		}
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

		if hasKey(stage, "required_gates") {
			na.Instructions += fmt.Sprintf(" Save the verified G3 observation in %s before completion. Include run_id, stage_id, spec_hash, commit_sha, gate_id, status and observation.", stageProofPath(&st, stage, ""))
		}

	case "parallel_ready_frontier":
		na.SubagentIsolation = "isolated_worktree_per_slice"
		na.Action = "resume"
		na.Instructions = st.LastMessage
		f := st.Frontiers[stageID]
		if f == nil {
			return na, fmt.Errorf("missing frontier checkpoint")
		}
		if err := checkFrozenPlan(absRepo, &st, stageID); err != nil {
			na.Action = "inspect"
			na.Instructions = err.Error()
			na.ResumeCommand = ""
			return na, nil
		}
		if f.PendingTicket != "" && !f.pendingReady() {
			na.Action = "inspect"
			na.Instructions = fmt.Sprintf("invalid pending approval for %s", f.PendingTicket)
			na.ResumeCommand = ""
			return na, nil
		}
		if f.PendingTicket != "" && st.Approvals["ticket:"+f.PendingTicket].Approver == "" {
			na.ReadyHITLTickets = []string{f.PendingTicket}
			na.Action = "human_approval"
			na.ApproveCommand = fmt.Sprintf("trellis-run approve --run %s --stage ticket:%s --approver <human>", st.RunID, f.PendingTicket)
			na.Instructions = "Obtain human authorization for " + f.PendingTicket
		}
		for id, it := range f.Items {
			if it == nil {
				return na, fmt.Errorf("missing checkpoint for %s", id)
			}
			if it.Status == "dispatch" {
				if !strings.Contains(na.ResumeCommand, "--execute-gates") {
					na.ResumeCommand += " --execute-gates"
				}
				continue
			}
			if it.Status != "waiting" {
				continue
			}
			p, err := newPipeline(absRepo, &st, stage, it.Ticket, nil, nil)
			if err != nil {
				return na, err
			}
			if err = p.validateProgress(); err != nil {
				return na, err
			}
			r := p.expected()
			step := p.steps[it.Step]
			cmd := fmt.Sprintf("trellis-run complete-stage --run %s --stage %s --ticket %s --step %s --attempt %d", runID, stageID, id, r.StepID, r.Attempt)
			na.WorkItems = append(na.WorkItems, WorkItem{TicketID: id, StepID: r.StepID, Skill: str(step, "skill"), Attempt: r.Attempt, TicketPath: it.Ticket.Path, RequiredGates: stringsOf(step["required_gates"]), EvidencePath: r.path(), CompleteCommand: cmd, SpecHash: r.SpecHash})
			if it.Ticket.ExecutionMode == "AFK" {
				na.ReadyAFKTickets = append(na.ReadyAFKTickets, id)
			}
		}
		if len(na.WorkItems) > 0 && na.Action != "human_approval" {
			na.Action = "run_ready_frontier"
			na.Instructions = "Execute only the requested skills. Write each result to its evidence_path and serialize completion commands before resuming."
			if st.FeedbackHead != "" {
				na.Instructions += fmt.Sprintf(" For G3 verify the integrated PR in the coordinator. Include commit_sha=%s, spec_hash and a nonempty observation.", st.FeedbackHead)
			} else {
				na.Instructions += " For G3 include the verified checkout commit_sha, spec_hash and a nonempty observation."
			}
			sort.Slice(na.WorkItems, func(i, j int) bool { return na.WorkItems[i].TicketID < na.WorkItems[j].TicketID })
			slices.Sort(na.ReadyAFKTickets)
		}
	case "parallel_review":
		na.Action = "run_parallel_review"
		na.SubagentIsolation = "fresh_subagent_strip_builder_reasoning"
		na.CompleteCommand = fmt.Sprintf("trellis-run complete-stage --run %s --stage %s", st.RunID, stageID)
		names, _, err := reviewRoles(stage)
		if err != nil {
			return na, err
		}
		na.Skills = names
		c, err := prepareCouncil(absRepo, &st, rec, st.CurrentStageIndex, false)
		if err != nil {
			na.Instructions = err.Error() + ". Resolve the missing input and resume."
			na.CompleteCommand = ""
			return na, nil
		}
		na.ReviewRequests = c.requests
		na.Instructions = "Use fresh read-only reviewers with the diff, spec and requested packets. Write one verdict per request before submitting the council."
	default:
		na.Action = "resume"
		na.Instructions = fmt.Sprintf("Run %s to execute deterministic stage %q (%s).", na.ResumeCommand, stageID, kind)
	}
	return na, nil
}
