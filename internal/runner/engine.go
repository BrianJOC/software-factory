package runner

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

var defaultEmbeddedFS fs.FS

// SetDefaultEmbeddedFS registers a fallback embedded FS containing .trellis/recipes/*.recipe.yaml
// and .trellis/model-routing.yaml for target repos that do not vendor factory recipes locally.
func SetDefaultEmbeddedFS(fsys fs.FS) {
	defaultEmbeddedFS = fsys
}

// RunOptions controls trellis-run execution.
type RunOptions struct {
	RepoDir     string
	RecipePath  string
	RunID       string
	Mode        string
	Fresh       bool
	SopsEnvFile string
	Executor    Executor
}

type parsedRecipe struct {
	RecipeID                 string
	StopBeforeImplementation bool
	Stages                   []map[string]any
}

// Start initializes a new run directory and advances until the first HITL pause, failure, or completion.
func Start(opts RunOptions) (PhaseState, error) {
	if opts.Mode == "" {
		opts.Mode = ModeInteractive
	}
	if opts.Mode != ModeInteractive && opts.Mode != ModeDryRun && opts.Mode != ModeExec {
		return PhaseState{}, fmt.Errorf("invalid mode %q (allowed: interactive, dry-run, exec)", opts.Mode)
	}
	absRepo, err := filepath.Abs(opts.RepoDir)
	if err != nil {
		return PhaseState{}, err
	}
	recipePath := normalizeRecipePath(opts.RecipePath)
	if recipePath == "" {
		resolved, rerr := resolveRecipeFromHandoff(absRepo)
		if rerr != nil {
			return PhaseState{}, rerr
		}
		recipePath = resolved
	}
	rec, err := loadRecipe(absRepo, recipePath)
	if err != nil {
		return PhaseState{}, err
	}
	runID := opts.RunID
	if runID == "" {
		runID = fmt.Sprintf("%s-%s", rec.RecipeID, time.Now().UTC().Format("20060102T150405Z"))
	}
	firstStageID := ""
	if len(rec.Stages) > 0 {
		firstStageID, _ = rec.Stages[0]["id"].(string)
	}

	st := PhaseState{
		SchemaVersion:     "1.0.0",
		RunID:             runID,
		RecipeID:          rec.RecipeID,
		RecipePath:        recipePath,
		Mode:              opts.Mode,
		CurrentStageIndex: 0,
		CurrentStageID:    firstStageID,
		Status:            StatusPending,
		HeadCommitSHA:     gitdiff.ResolveCommitSHA(absRepo, "HEAD"),
		Approvals:         map[string]ApprovalRecord{},
		StageCompletions:  map[string]string{},
		RetryCounts:       map[string]int{},
		CompletedStages:   []string{},
		TicketStates:      map[string]string{},
	}
	if err := SaveState(absRepo, st); err != nil {
		return PhaseState{}, err
	}
	if _, err := AppendAudit(absRepo, runID, "RUN_STARTED", firstStageID, fmt.Sprintf("recipe=%s mode=%s", rec.RecipeID, opts.Mode)); err != nil {
		return PhaseState{}, err
	}
	if !opts.Fresh && opts.Mode == ModeInteractive {
		if err := fastForwardPreExistingStages(absRepo, rec, &st); err != nil {
			return PhaseState{}, err
		}
	}
	return Resume(RunOptions{
		RepoDir:     absRepo,
		RunID:       runID,
		SopsEnvFile: opts.SopsEnvFile,
		Executor:    opts.Executor,
	})
}

// Approve records explicit human approval for a paused WAITING_HITL stage (or HITL ticket).
func Approve(repoDir, runID, stageID, approver, note string) (PhaseState, error) {
	if strings.TrimSpace(approver) == "" {
		return PhaseState{}, fmt.Errorf("approver is required")
	}
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return PhaseState{}, err
	}
	st, err := LoadState(absRepo, runID)
	if err != nil {
		return PhaseState{}, err
	}
	if st.Status != StatusWaitingHITL {
		return PhaseState{}, fmt.Errorf("PHASE ORDER VIOLATION: run %s is in status %s (expected WAITING_HITL)", runID, st.Status)
	}
	if stageID == "" {
		stageID = st.CurrentStageID
	}
	if stageID != st.CurrentStageID && !strings.HasPrefix(stageID, "ticket:") {
		return PhaseState{}, fmt.Errorf("PHASE ORDER VIOLATION: run %s is paused at stage %q, cannot approve %q", runID, st.CurrentStageID, stageID)
	}

	headSHA := gitdiff.ResolveCommitSHA(absRepo, "HEAD")
	st.HeadCommitSHA = headSHA
	st.Approvals[stageID] = ApprovalRecord{
		StageID:    stageID,
		Approver:   approver,
		ApprovedAt: time.Now().UTC().Format(time.RFC3339),
		CommitSHA:  headSHA,
		Note:       note,
	}

	// Freeze spec_hash if handoff exists and not yet frozen
	if st.FrozenSpecHash == "" {
		if h := discoverHandoffSpecHash(absRepo); h != "" {
			st.FrozenSpecHash = h
		}
	}

	st.LastMessage = fmt.Sprintf("approved stage %s by %s", stageID, approver)
	if err := SaveState(absRepo, st); err != nil {
		return PhaseState{}, err
	}
	if _, err := AppendAudit(absRepo, runID, "STAGE_APPROVED", stageID, fmt.Sprintf("approver=%s commit=%s", approver, headSHA)); err != nil {
		return PhaseState{}, err
	}
	return st, nil
}

// CompleteStage marks a non-human interactive stage (agent_skill, parallel_ready_frontier, parallel_review) complete.
// It fails closed if invoked on a human_approval gate so agents cannot self-approve HITL gates.
func CompleteStage(repoDir, runID, stageID, note string) (PhaseState, error) {
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return PhaseState{}, err
	}
	st, err := LoadState(absRepo, runID)
	if err != nil {
		return PhaseState{}, err
	}
	if st.Status != StatusWaitingHITL {
		return PhaseState{}, fmt.Errorf("PHASE ORDER VIOLATION: run %s is in status %s (expected WAITING_HITL)", runID, st.Status)
	}
	if stageID == "" {
		stageID = st.CurrentStageID
	}
	if stageID != st.CurrentStageID {
		return PhaseState{}, fmt.Errorf("PHASE ORDER VIOLATION: run %s is paused at stage %q, cannot complete %q", runID, st.CurrentStageID, stageID)
	}
	rec, err := loadRecipe(absRepo, st.RecipePath)
	if err != nil {
		return PhaseState{}, err
	}
	if st.CurrentStageIndex < len(rec.Stages) {
		kind, _ := rec.Stages[st.CurrentStageIndex]["kind"].(string)
		if kind == "human_approval" {
			return PhaseState{}, fmt.Errorf("HITL GUARD VIOLATION: stage %q is a human_approval gate; agents cannot use complete-stage—use trellis-run approve with a named human approver", stageID)
		}
	}
	if st.StageCompletions == nil {
		st.StageCompletions = map[string]string{}
	}
	st.StageCompletions[stageID] = time.Now().UTC().Format(time.RFC3339)
	st.HeadCommitSHA = gitdiff.ResolveCommitSHA(absRepo, "HEAD")
	st.LastMessage = fmt.Sprintf("stage %s marked complete (%s)", stageID, note)
	if err := SaveState(absRepo, st); err != nil {
		return PhaseState{}, err
	}
	if _, err := AppendAudit(absRepo, runID, "STAGE_REPORTED_COMPLETE", stageID, note); err != nil {
		return PhaseState{}, err
	}
	return st, nil
}

// Resume advances a run through deterministic recipe stages until WAITING_HITL, FAILED, or COMPLETED.
func Resume(opts RunOptions) (PhaseState, error) {
	absRepo, err := filepath.Abs(opts.RepoDir)
	if err != nil {
		return PhaseState{}, err
	}
	st, err := LoadState(absRepo, opts.RunID)
	if err != nil {
		return PhaseState{}, err
	}
	if st.Status == StatusCompleted || st.Status == StatusFailed {
		return st, nil
	}

	rec, err := loadRecipe(absRepo, st.RecipePath)
	if err != nil {
		return PhaseState{}, err
	}
	roles, err := loadModelRouting(absRepo)
	if err != nil {
		return PhaseState{}, err
	}
	exec := opts.Executor
	if exec == nil {
		exec = OSExecutor{}
	}

	// Enforce frozen spec_hash invariant across transitions
	if st.FrozenSpecHash != "" {
		if curHash := discoverHandoffSpecHash(absRepo); curHash != "" && curHash != st.FrozenSpecHash {
			st.Status = StatusFailed
			st.LastMessage = fmt.Sprintf("SPEC_HASH_DRIFT: frozen %s != current %s", st.FrozenSpecHash, curHash)
			_ = SaveState(absRepo, st)
			_, _ = AppendAudit(absRepo, st.RunID, "SPEC_HASH_DRIFT", st.CurrentStageID, st.LastMessage)
			return st, fmt.Errorf("%s", st.LastMessage)
		}
	}

	for st.CurrentStageIndex < len(rec.Stages) {
		stage := rec.Stages[st.CurrentStageIndex]
		stageID, _ := stage["id"].(string)
		kind, _ := stage["kind"].(string)
		st.CurrentStageID = stageID
		st.Status = StatusRunning

		switch kind {
		case "human_approval":
			app, approved := st.Approvals[stageID]
			curHead := gitdiff.ResolveCommitSHA(absRepo, "HEAD")
			if approved {
				// Enforce commit-bound expiration when requested
				if exp, _ := stage["expires_on_commit_change"].(bool); exp && curHead != "" && app.CommitSHA != "" && app.CommitSHA != curHead {
					delete(st.Approvals, stageID)
					approved = false
					_, _ = AppendAudit(absRepo, st.RunID, "APPROVAL_EXPIRED", stageID, fmt.Sprintf("commit changed %s -> %s", app.CommitSHA, curHead))
				}
			}
			if !approved {
				st.Status = StatusWaitingHITL
				st.LastMessage = fmt.Sprintf("HITL pause at %q; review required artifact and run: ./bin/trellis-run approve --run %s --stage %s --approver <you>", stageID, st.RunID, stageID)
				if err := SaveState(absRepo, st); err != nil {
					return st, err
				}
				_, _ = AppendAudit(absRepo, st.RunID, "HITL_PAUSED", stageID, st.LastMessage)
				return st, nil
			}
			st.CompletedStages = append(st.CompletedStages, stageID)
			st.CurrentStageIndex++
			_, _ = AppendAudit(absRepo, st.RunID, "STAGE_COMPLETED", stageID, "human_approval cleared")

		case "agent_skill":
			skillName, _ := stage["skill"].(string)
			roleName, _ := stage["role"].(string)
			roleCfg, ok := roles[roleName]
			if !ok {
				return failRun(absRepo, &st, stageID, fmt.Sprintf("unknown role %q in model-routing.yaml", roleName))
			}
			strip, _ := stage["strip_builder_reasoning"].(bool)
			outSchema, _ := stage["output_schema"].(string)
			req := DispatchRequest{
				RepoDir:               absRepo,
				SkillName:             skillName,
				SkillPath:             filepath.Join(absRepo, "skills", skillName, "SKILL.md"),
				RoleName:              roleName,
				Role:                  roleCfg,
				StripBuilderReasoning: strip,
				OutputSchema:          outSchema,
			}
			spec, err := BuildBackendCommand(req)
			if err != nil {
				return failRun(absRepo, &st, stageID, err.Error())
			}

			if st.Mode == ModeInteractive {
				_, done := st.StageCompletions[stageID]
				_, approved := st.Approvals[stageID]
				if !done && !approved {
					st.Status = StatusWaitingHITL
					st.LastMessage = fmt.Sprintf("Interactive stage %q: run skill %q (role=%s, backend=%s), then run complete-stage & resume.", stageID, skillName, roleName, roleCfg.Backend)
					if err := SaveState(absRepo, st); err != nil {
						return st, err
					}
					_, _ = AppendAudit(absRepo, st.RunID, "INTERACTIVE_WAIT", stageID, fmt.Sprintf("skill=%s backend=%s", skillName, roleCfg.Backend))
					return st, nil
				}
			} else if st.Mode == ModeExec {
				code, out, err := exec.RunSkill(req, spec)
				if err != nil || code == 2 {
					return pauseInconclusive(absRepo, &st, stageID, fmt.Sprintf("skill %s inconclusive (code=%d): %v %s", skillName, code, err, out))
				}
				if code != 0 {
					if jumped, jerr := handleRetryOrFail(absRepo, &st, rec, stage, stageID, fmt.Sprintf("skill %s exited %d", skillName, code)); jerr != nil {
						return st, jerr
					} else if jumped {
						continue
					}
				}
			}
			st.CompletedStages = append(st.CompletedStages, stageID)
			st.CurrentStageIndex++
			_, _ = AppendAudit(absRepo, st.RunID, "STAGE_COMPLETED", stageID, fmt.Sprintf("skill=%s mode=%s", skillName, st.Mode))

		case "deterministic_gate":
			cmdStr, _ := stage["command"].(string)
			if st.Mode == ModeDryRun {
				st.CompletedStages = append(st.CompletedStages, stageID)
				st.CurrentStageIndex++
				_, _ = AppendAudit(absRepo, st.RunID, "GATE_DRY_RUN", stageID, cmdStr)
				continue
			}
			code, out, err := exec.RunGate(absRepo, cmdStr)
			if err != nil || code == 2 {
				return pauseInconclusive(absRepo, &st, stageID, fmt.Sprintf("gate %s returned INCONCLUSIVE (exit %d): %s", stageID, code, out))
			}
			if code != 0 {
				if jumped, jerr := handleRetryOrFail(absRepo, &st, rec, stage, stageID, fmt.Sprintf("gate %s failed (exit %d): %s", stageID, code, out)); jerr != nil {
					return st, jerr
				} else if jumped {
					continue
				}
			}
			st.CompletedStages = append(st.CompletedStages, stageID)
			st.CurrentStageIndex++
			_, _ = AppendAudit(absRepo, st.RunID, "GATE_VERIFIED", stageID, "exit=0")

		case "parallel_ready_frontier":
			frontier, err := ComputeReadyFrontier(filepath.Join(absRepo, ".trellis", "tickets"), st.TicketStates)
			if err != nil {
				return failRun(absRepo, &st, stageID, err.Error())
			}
			respectMode, _ := stage["respect_execution_mode"].(bool)
			if respectMode && len(frontier.ReadyHITL) > 0 {
				for _, ht := range frontier.ReadyHITL {
					approvalKey := "ticket:" + ht.ID
					if _, ok := st.Approvals[approvalKey]; !ok {
						st.Status = StatusWaitingHITL
						st.LastMessage = fmt.Sprintf("HITL ticket %s ready in frontier; approve via --stage %s before executing", ht.ID, approvalKey)
						_ = SaveState(absRepo, st)
						_, _ = AppendAudit(absRepo, st.RunID, "HITL_TICKET_PAUSED", stageID, ht.ID)
						return st, nil
					}
					st.TicketStates[ht.ID] = "closed"
				}
			}
			if st.Mode == ModeInteractive && len(frontier.ReadyAFK) > 0 {
				_, done := st.StageCompletions[stageID]
				_, approved := st.Approvals[stageID]
				if !done && !approved {
					var ids []string
					for _, t := range frontier.ReadyAFK {
						ids = append(ids, t.ID)
					}
					st.Status = StatusWaitingHITL
					st.LastMessage = fmt.Sprintf("Interactive ready frontier %q: ready AFK tickets=[%s]; execute slices then run complete-stage & resume.", stageID, strings.Join(ids, ", "))
					_ = SaveState(absRepo, st)
					_, _ = AppendAudit(absRepo, st.RunID, "FRONTIER_WAIT", stageID, strings.Join(ids, ","))
					return st, nil
				}
			}
			for _, tk := range frontier.ReadyAFK {
				st.TicketStates[tk.ID] = "closed"
			}
			st.CompletedStages = append(st.CompletedStages, stageID)
			st.CurrentStageIndex++
			_, _ = AppendAudit(absRepo, st.RunID, "STAGE_COMPLETED", stageID, fmt.Sprintf("ready_afk=%d ready_hitl=%d", len(frontier.ReadyAFK), len(frontier.ReadyHITL)))

		case "parallel_review":
			tasks, _ := stage["tasks"].([]any)
			if st.Mode == ModeInteractive {
				_, done := st.StageCompletions[stageID]
				_, approved := st.Approvals[stageID]
				if !done && !approved {
					var names []string
					for _, raw := range tasks {
						if tm, ok := raw.(map[string]any); ok {
							if s, ok := tm["skill"].(string); ok {
								names = append(names, s)
							}
						}
					}
					st.Status = StatusWaitingHITL
					st.LastMessage = fmt.Sprintf("Interactive review council %q: run fresh-context [%s], then run complete-stage & resume.", stageID, strings.Join(names, ", "))
					_ = SaveState(absRepo, st)
					_, _ = AppendAudit(absRepo, st.RunID, "REVIEW_WAIT", stageID, strings.Join(names, ","))
					return st, nil
				}
			} else if st.Mode == ModeExec {
				for _, raw := range tasks {
					tm, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					skillName, _ := tm["skill"].(string)
					roleName, _ := tm["role"].(string)
					roleCfg, ok := roles[roleName]
					if !ok {
						return failRun(absRepo, &st, stageID, fmt.Sprintf("unknown review role %q", roleName))
					}
					req := DispatchRequest{
						RepoDir:               absRepo,
						SkillName:             skillName,
						SkillPath:             filepath.Join(absRepo, "skills", skillName, "SKILL.md"),
						RoleName:              roleName,
						Role:                  roleCfg,
						StripBuilderReasoning: true,
						OutputSchema:          "schemas/verdict.schema.json",
					}
					spec, err := BuildBackendCommand(req)
					if err != nil {
						return failRun(absRepo, &st, stageID, err.Error())
					}
					code, out, err := exec.RunSkill(req, spec)
					if err != nil || code == 2 {
						return pauseInconclusive(absRepo, &st, stageID, fmt.Sprintf("reviewer %s inconclusive (exit %d): %s", skillName, code, out))
					}
					if code != 0 {
						if jumped, jerr := handleRetryOrFail(absRepo, &st, rec, stage, stageID, fmt.Sprintf("reviewer %s returned challenge/block (exit %d)", skillName, code)); jerr != nil {
							return st, jerr
						} else if jumped {
							goto nextLoop
						}
					}
				}
			}
			st.CompletedStages = append(st.CompletedStages, stageID)
			st.CurrentStageIndex++
			_, _ = AppendAudit(absRepo, st.RunID, "REVIEW_COUNCIL_PASSED", stageID, fmt.Sprintf("reviewers=%d", len(tasks)))

		case "safe_output":
			if st.Mode == ModeExec {
				code, out, err := exec.RunSafeOutput(absRepo, stageID, opts.SopsEnvFile)
				if err != nil || code != 0 {
					return failRun(absRepo, &st, stageID, fmt.Sprintf("safe_output failed (code=%d): %v %s", code, err, out))
				}
			}
			st.CompletedStages = append(st.CompletedStages, stageID)
			st.CurrentStageIndex++
			_, _ = AppendAudit(absRepo, st.RunID, "SAFE_OUTPUT_COMPLETED", stageID, "pr/output boundary cleared")

		default:
			return failRun(absRepo, &st, stageID, fmt.Sprintf("unsupported stage kind %q", kind))
		}
	nextLoop:
	}

	st.Status = StatusCompleted
	st.CurrentStageID = ""
	st.LastMessage = fmt.Sprintf("recipe %s completed (%d stages)", rec.RecipeID, len(rec.Stages))
	if err := SaveState(absRepo, st); err != nil {
		return st, err
	}
	_, _ = AppendAudit(absRepo, st.RunID, "RUN_COMPLETED", "", st.LastMessage)
	return st, nil
}

func handleRetryOrFail(repoDir string, st *PhaseState, rec parsedRecipe, stage map[string]any, stageID, reason string) (bool, error) {
	retryMap, _ := stage["on_fail"].(map[string]any)
	if retryMap == nil {
		retryMap, _ = stage["on_challenge"].(map[string]any)
	}
	if retryMap == nil {
		_, err := failRun(repoDir, st, stageID, reason)
		return false, err
	}
	targetID, _ := retryMap["retry_target"].(string)
	maxRetries := 0
	if mr, ok := retryMap["max_retries"].(float64); ok {
		maxRetries = int(mr)
	}
	st.RetryCounts[stageID]++
	if st.RetryCounts[stageID] > maxRetries {
		_, err := failRun(repoDir, st, stageID, fmt.Sprintf("ANDON STOP: %s exceeded max_retries=%d (%s)", stageID, maxRetries, reason))
		return false, err
	}
	targetIdx := findStageIndex(rec.Stages, targetID)
	if targetIdx < 0 {
		_, err := failRun(repoDir, st, stageID, fmt.Sprintf("retry_target %q not found", targetID))
		return false, err
	}
	st.CurrentStageIndex = targetIdx
	st.CurrentStageID = targetID
	_, _ = AppendAudit(repoDir, st.RunID, "RETRY_LOOP", stageID, fmt.Sprintf("attempt=%d/%d -> %s (%s)", st.RetryCounts[stageID], maxRetries, targetID, reason))
	return true, nil
}

func failRun(repoDir string, st *PhaseState, stageID, reason string) (PhaseState, error) {
	st.Status = StatusFailed
	st.LastMessage = reason
	_ = SaveState(repoDir, *st)
	_, _ = AppendAudit(repoDir, st.RunID, "RUN_FAILED", stageID, reason)
	return *st, fmt.Errorf("%s", reason)
}

func pauseInconclusive(repoDir string, st *PhaseState, stageID, reason string) (PhaseState, error) {
	st.Status = StatusWaitingHITL
	st.LastMessage = "INCONCLUSIVE != PASS: " + reason
	_ = SaveState(repoDir, *st)
	_, _ = AppendAudit(repoDir, st.RunID, "INCONCLUSIVE_PAUSED", stageID, reason)
	return *st, nil
}

func findStageIndex(stages []map[string]any, id string) int {
	for i, s := range stages {
		if sid, _ := s["id"].(string); sid == id {
			return i
		}
	}
	return -1
}

func loadRecipe(repoDir, recipePath string) (parsedRecipe, error) {
	norm := normalizeRecipePath(recipePath)
	full := norm
	if !filepath.IsAbs(full) {
		full = filepath.Join(repoDir, norm)
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		if os.IsNotExist(err) && defaultEmbeddedFS != nil && !filepath.IsAbs(norm) {
			embedPath := strings.TrimPrefix(filepath.ToSlash(norm), "./")
			if eraw, eerr := fs.ReadFile(defaultEmbeddedFS, embedPath); eerr == nil {
				raw = eraw
				err = nil
			}
		}
	}
	if err != nil {
		return parsedRecipe{}, fmt.Errorf("read recipe %s: %w", full, err)
	}
	val, err := yamlparse.Parse(string(raw))
	if err != nil {
		return parsedRecipe{}, fmt.Errorf("parse recipe %s: %w", full, err)
	}
	m, ok := val.(map[string]any)
	if !ok {
		return parsedRecipe{}, fmt.Errorf("recipe %s root must be a mapping", full)
	}
	rec := parsedRecipe{}
	rec.RecipeID, _ = m["recipe_id"].(string)
	rec.StopBeforeImplementation, _ = m["stop_before_implementation"].(bool)
	if rawStages, ok := m["stages"].([]any); ok {
		for _, rs := range rawStages {
			if sm, ok := rs.(map[string]any); ok {
				rec.Stages = append(rec.Stages, sm)
			}
		}
	}
	if rec.RecipeID == "" || len(rec.Stages) == 0 {
		return parsedRecipe{}, fmt.Errorf("recipe %s missing recipe_id or stages", full)
	}
	return rec, nil
}

func loadModelRouting(repoDir string) (map[string]RoleConfig, error) {
	path := filepath.Join(repoDir, ".trellis", "model-routing.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) && defaultEmbeddedFS != nil {
			if eraw, eerr := fs.ReadFile(defaultEmbeddedFS, ".trellis/model-routing.yaml"); eerr == nil {
				raw = eraw
				err = nil
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read model-routing.yaml: %w", err)
	}
	val, err := yamlparse.Parse(string(raw))
	if err != nil {
		return nil, fmt.Errorf("parse model-routing.yaml: %w", err)
	}
	m, _ := val.(map[string]any)
	rolesRaw, _ := m["roles"].(map[string]any)
	out := make(map[string]RoleConfig, len(rolesRaw))
	for name, rv := range rolesRaw {
		rm, ok := rv.(map[string]any)
		if !ok {
			continue
		}
		rc := RoleConfig{}
		rc.Backend, _ = rm["backend"].(string)
		rc.ModelFamily, _ = rm["model_family"].(string)
		rc.Model, _ = rm["model"].(string)
		rc.ReasoningEffort, _ = rm["reasoning_effort"].(string)
		rc.VerificationCadence, _ = rm["verification_cadence"].(string)
		rc.Isolation, _ = rm["isolation"].(string)
		out[name] = rc
	}
	return out, nil
}

func normalizeRecipePath(p string) string {
	s := strings.TrimSpace(p)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "/") && !strings.HasSuffix(s, ".yaml") && !strings.HasSuffix(s, ".yml") {
		return ".trellis/recipes/" + s + ".recipe.yaml"
	}
	return s
}

func loadLatestHandoff(repoDir string) (map[string]any, string, error) {
	dir := filepath.Join(repoDir, ".trellis", "handoffs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if strings.HasSuffix(e.Name(), ".yaml") || strings.HasSuffix(e.Name(), ".yml") {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return nil, "", os.ErrNotExist
	}
	sort.Strings(names)
	// Prefer handoff.yaml if present, else newest lexicographically
	chosen := names[len(names)-1]
	for _, n := range names {
		if n == "handoff.yaml" {
			chosen = n
			break
		}
	}
	full := filepath.Join(dir, chosen)
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil, "", err
	}
	val, err := yamlparse.Parse(string(raw))
	if err != nil {
		return nil, "", fmt.Errorf("parse handoff %s: %w", full, err)
	}
	m, ok := val.(map[string]any)
	if !ok {
		return nil, "", fmt.Errorf("handoff %s root must be a mapping", full)
	}
	return m, full, nil
}

func resolveRecipeFromHandoff(repoDir string) (string, error) {
	m, path, err := loadLatestHandoff(repoDir)
	if err != nil {
		return "", fmt.Errorf("no --recipe provided and no handoff found in .trellis/handoffs/ (%v); run /grill-and-size first or pass --recipe <name-or-path>", err)
	}
	if hc, ok := m["handoff_contract"].(map[string]any); ok {
		if nextRec, ok := hc["next_recipe"].(string); ok && strings.TrimSpace(nextRec) != "" {
			return normalizeRecipePath(nextRec), nil
		}
	}
	if es, ok := m["effort_sizing"].(map[string]any); ok {
		if tier, ok := es["tier"].(string); ok && strings.TrimSpace(tier) != "" {
			return normalizeRecipePath(tier), nil
		}
	}
	return "", fmt.Errorf("handoff %s missing handoff_contract.next_recipe and effort_sizing.tier; pass --recipe explicitly", path)
}

func fastForwardPreExistingStages(repoDir string, rec parsedRecipe, st *PhaseState) error {
	handoffMap, handoffPath, handoffErr := loadLatestHandoff(repoDir)
	advanced := false
	now := time.Now().UTC().Format(time.RFC3339)

	for st.CurrentStageIndex < len(rec.Stages) {
		stage := rec.Stages[st.CurrentStageIndex]
		kind, _ := stage["kind"].(string)
		if kind != "agent_skill" {
			break
		}
		stageID, _ := stage["id"].(string)
		skillName, _ := stage["skill"].(string)
		reason := ""

		switch skillName {
		case "grill-and-size":
			if handoffErr == nil && handoffPath != "" {
				reason = "pre-existing handoff " + filepath.Base(handoffPath)
			}
		case "draft-spec":
			if handoffErr == nil {
				if spec, ok := handoffMap["specification"].(map[string]any); ok {
					sp, _ := spec["spec_path"].(string)
					sh, _ := spec["spec_hash"].(string)
					if sp != "" && sh != "" {
						if _, err := os.Stat(filepath.Join(repoDir, filepath.FromSlash(sp))); err == nil {
							reason = fmt.Sprintf("pre-existing spec %s (%s)", sp, sh)
						}
					}
				}
			}
		}
		if reason == "" {
			break
		}

		st.CompletedStages = append(st.CompletedStages, stageID)
		st.StageCompletions[stageID] = now
		st.CurrentStageIndex++
		if st.CurrentStageIndex < len(rec.Stages) {
			st.CurrentStageID, _ = rec.Stages[st.CurrentStageIndex]["id"].(string)
		} else {
			st.CurrentStageID = ""
		}
		advanced = true
		if _, err := AppendAudit(repoDir, st.RunID, "PRE_EXISTING_ARTIFACT", stageID, reason); err != nil {
			return err
		}
	}

	if advanced {
		return SaveState(repoDir, *st)
	}
	return nil
}

func discoverHandoffSpecHash(repoDir string) string {
	m, _, err := loadLatestHandoff(repoDir)
	if err != nil {
		return ""
	}
	if spec, ok := m["specification"].(map[string]any); ok {
		if h, ok := spec["spec_hash"].(string); ok && h != "" {
			return h
		}
	}
	return ""
}
