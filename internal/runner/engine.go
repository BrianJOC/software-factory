package runner

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
	PRNumber     int
	Reverify     string
	ExecuteGates bool
	RepoDir      string
	RecipePath   string
	RunID        string
	Mode         string
	Fresh        bool
	SopsEnvFile  string
	Executor     Executor
}

type parsedRecipe struct {
	Digest                   string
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
	if !safeID(runID) {
		return PhaseState{}, fmt.Errorf("invalid run ID %q", runID)
	}
	if err := os.MkdirAll(filepath.Dir(RunDir(absRepo, runID)), 0755); err != nil {
		return PhaseState{}, err
	}
	if err := os.Mkdir(RunDir(absRepo, runID), 0755); err != nil {
		return PhaseState{}, fmt.Errorf("create new run: %w", err)
	}
	firstStageID := ""
	if len(rec.Stages) > 0 {
		firstStageID, _ = rec.Stages[0]["id"].(string)
	}

	st := PhaseState{
		SchemaVersion:     "1.0.0",
		RecipeSHA:         rec.Digest,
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
	return ApproveCommit(repoDir, runID, stageID, approver, note, "")
}

// ApproveCommit requires the exact revision for a pending solo decision.
func ApproveCommit(repoDir, runID, stageID, approver, note, commit string) (PhaseState, error) {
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
	rec, err := loadRecipe(absRepo, st.RecipePath)
	if err != nil {
		return st, err
	}
	if st.CurrentStageIndex >= len(rec.Stages) || st.RecipeSHA != rec.Digest {
		return st, fmt.Errorf("stale or missing recipe checkpoint")
	}
	stage := rec.Stages[st.CurrentStageIndex]
	if err := checkPriorSteps(absRepo, &st, rec); err != nil {
		return st, err
	}
	if i := expiredReview(absRepo, &st, rec); i >= 0 {
		return st, fmt.Errorf("expired review %s, resume before approving", str(rec.Stages[i], "id"))
	}
	allowed := str(stage, "kind") == "human_approval" && stageID == st.CurrentStageID
	if f := st.Frontiers[st.CurrentStageID]; str(stage, "kind") == "parallel_ready_frontier" && f != nil && f.PendingTicket != "" {
		if err := checkFrozenPlan(absRepo, &st, st.CurrentStageID); err != nil {
			return st, err
		}
		allowed = stageID == "ticket:"+f.PendingTicket && f.pendingReady()
	}
	base := ""
	if commit != "" {
		req := st.Solo
		if req == nil || str(stage, "kind") != "pull_request_review" || stageID != st.CurrentStageID || st.PullRequest == nil || req.Number != st.PullRequest.Number || req.Head != st.PullRequest.Head || !commitID.MatchString(req.Base) || commit != req.Head || !strings.EqualFold(req.Owner, approver) || !commitID.MatchString(commit) {
			return st, fmt.Errorf("no matching solo decision for this owner and commit")
		}
		allowed = true
		base = req.Base
	}
	if _, ok := st.Approvals[stageID]; !allowed || ok {
		return st, fmt.Errorf("no pending human approval for %q", stageID)
	}

	headSHA := gitdiff.ResolveCommitSHA(absRepo, "HEAD")
	if commit != "" {
		if commit != headSHA {
			return st, fmt.Errorf("solo approval revision changed")
		}
		st.Solo = nil
	}
	if st.Mode != ModeDryRun && slices.Contains(inputApprovalStages, stageID) {
		sum, err := approvalInput(absRepo, stageID)
		if err != nil {
			return st, err
		}
		if st.StageEvidence == nil {
			st.StageEvidence = map[string]string{}
		}
		st.StageEvidence[stageID] = sum
	}
	st.HeadCommitSHA = headSHA
	st.Approvals[stageID] = ApprovalRecord{
		BaseSHA:    base,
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
	if _, err := AppendAudit(absRepo, runID, "STAGE_APPROVED", stageID, st.Approvals[stageID].auditDetail()); err != nil {
		return PhaseState{}, err
	}
	return st, nil
}

// CompleteStage acknowledges standalone skills and review reports.
func CompleteStage(repoDir, runID, stageID, note string) (PhaseState, error) {
	return ReportStage(repoDir, runID, stageID, note, StepReport{})
}

type StepReport struct {
	TicketID, StepID string
	Attempt          int
}

func ReportStage(repoDir, runID, stageID, note string, report StepReport) (PhaseState, error) {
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
	if st.CurrentStageIndex >= len(rec.Stages) || rec.Digest != st.RecipeSHA {
		return st, fmt.Errorf("missing or changed recipe checkpoint")
	}
	if err := checkPriorSteps(absRepo, &st, rec); err != nil {
		return st, err
	}
	stage := rec.Stages[st.CurrentStageIndex]
	kind := str(stage, "kind")
	if kind == "human_approval" {
		return st, fmt.Errorf("HITL GUARD VIOLATION: stage %q requires a named human", stageID)
	}
	if st.Mode != ModeInteractive || str(stage, "id") != stageID {
		return st, fmt.Errorf("not an interactive stage")
	}
	if kind == "parallel_ready_frontier" {
		if err := checkFrozenPlan(absRepo, &st, stageID); err != nil {
			return st, err
		}
		f := st.Frontiers[stageID]
		if f.PendingTicket != "" && !f.pendingReady() {
			return st, fmt.Errorf("invalid pending approval for %s", f.PendingTicket)
		}
		return reportTicket(absRepo, &st, stage, report)
	}
	if report != (StepReport{}) || kind != "agent_skill" && kind != "parallel_review" {
		return st, fmt.Errorf("unexpected completion for stage %s", stageID)
	}
	if st.StageCompletions[stageID] != "" {
		return st, fmt.Errorf("duplicate completion")
	}
	if kind == "agent_skill" && hasKey(stage, "required_gates") {
		if err := recordStageEvidence(absRepo, &st, stage, nil); err != nil {
			return st, err
		}
	}
	if kind == "parallel_review" {
		c, err := prepareCouncil(absRepo, &st, rec, st.CurrentStageIndex, false)
		if err != nil {
			return st, err
		}
		outcome, set, err := c.validate()
		if err != nil {
			return st, err
		}
		if outcome == "BLOCK" {
			return failRun(absRepo, &st, stageID, "review council blocked release")
		}
		c.state.Accepted = set
		c.state.Outcome = outcome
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
		if opts.PRNumber != 0 || opts.Reverify != "" {
			return st, fmt.Errorf("run already ended, no PR review was performed")
		}
		return st, nil
	}

	rec, err := loadRecipe(absRepo, st.RecipePath)
	if err != nil {
		return PhaseState{}, err
	}
	if rec.Digest != st.RecipeSHA || st.CurrentStageIndex >= len(rec.Stages) || str(rec.Stages[st.CurrentStageIndex], "id") != st.CurrentStageID {
		return pauseInconclusive(absRepo, &st, st.CurrentStageID, "missing or changed checkpoint, inspect and start a fresh run")
	}
	if opts.PRNumber != 0 && (opts.PRNumber < 1 || st.Mode == ModeDryRun || str(rec.Stages[st.CurrentStageIndex], "kind") != "pull_request_review") {
		return st, fmt.Errorf("--pr requires a pending pull request review")
	}
	if st.Status == StatusWaitingHITL && str(rec.Stages[st.CurrentStageIndex], "kind") == "parallel_ready_frontier" && st.Frontiers[st.CurrentStageID] == nil {
		return pauseInconclusive(absRepo, &st, st.CurrentStageID, "missing frontier checkpoint, inspect and start a fresh run")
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
		if curHash := discoverHandoffSpecHash(absRepo); curHash != st.FrozenSpecHash {
			st.Status = StatusFailed
			st.LastMessage = fmt.Sprintf("SPEC_HASH_DRIFT: frozen %s != current %s", st.FrozenSpecHash, curHash)
			_ = SaveState(absRepo, st)
			_, _ = AppendAudit(absRepo, st.RunID, "SPEC_HASH_DRIFT", st.CurrentStageID, st.LastMessage)
			return st, fmt.Errorf("%s", st.LastMessage)
		}
	}

	if opts.Reverify != "" {
		if err := reverifyPR(absRepo, &st, rec, opts); err != nil {
			return st, err
		}
		opts.PRNumber = 0
	}
	for st.CurrentStageIndex < len(rec.Stages) {
		if err := checkPriorSteps(absRepo, &st, rec); err != nil {
			return pauseInconclusive(absRepo, &st, str(rec.Stages[st.CurrentStageIndex], "id"), err.Error())
		}
		if rewound, err := revisitReview(absRepo, &st, rec); err != nil {
			return pauseInconclusive(absRepo, &st, st.CurrentStageID, err.Error())
		} else if rewound {
			continue
		}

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
			if st.Mode == ModeExec && hasKey(stage, "required_gates") {
				head, err := reviewHead(absRepo)
				if err != nil {
					return pauseInconclusive(absRepo, &st, stageID, err.Error())
				}
				req.Prompt = fmt.Sprintf("Execute %s read-only. Return one JSON object on stdout with run_id=%q, stage_id=%q, spec_hash=%q, commit_sha=%q, gate_id=G3_behavioral_evidence, status and a nonempty observation. Use VERIFIED only after observing the expected result.", skillName, st.RunID, stageID, st.FrozenSpecHash, head)
			}
			spec, err := BuildBackendCommand(req)
			if err != nil {
				return failRun(absRepo, &st, stageID, err.Error())
			}

			if st.Mode == ModeInteractive {
				_, done := st.StageCompletions[stageID]
				if !done && st.PreparedSpec != nil && stageID == "spec_and_adr" && skillName == "draft-spec" {
					if st.Approvals["handoff_approval"].Approver == "" || st.FrozenSpecHash != st.PreparedSpec.SHA256 {
						return pauseInconclusive(absRepo, &st, stageID, "prepared spec requires matching handoff approval")
					}
					detail := fmt.Sprintf("pre-existing spec %s (%s)", st.PreparedSpec.Path, st.PreparedSpec.SHA256)
					if err := recordReviewOnce(absRepo, st.RunID, "PRE_EXISTING_ARTIFACT", stageID, detail); err != nil {
						return st, err
					}
					st.StageCompletions[stageID] = time.Now().UTC().Format(time.RFC3339)
					done = true
				}
				if !done {
					st.Status = StatusWaitingHITL
					st.LastMessage = fmt.Sprintf("Interactive stage %q: run skill %q (role=%s, backend=%s), then run complete-stage & resume.", stageID, skillName, roleName, roleCfg.Backend)
					if err := SaveState(absRepo, st); err != nil {
						return st, err
					}
					_, _ = AppendAudit(absRepo, st.RunID, "INTERACTIVE_WAIT", stageID, fmt.Sprintf("skill=%s backend=%s", skillName, roleCfg.Backend))
					return st, nil
				}
				if err := checkStageEvidence(absRepo, &st, stage); err != nil {
					return pauseInconclusive(absRepo, &st, stageID, err.Error())
				}
			} else if st.Mode == ModeExec {
				code, out, err := exec.RunSkill(req, spec)
				if err != nil || code == 2 {
					return pauseInconclusive(absRepo, &st, stageID, fmt.Sprintf("skill %s inconclusive (code=%d) diagnostic=%s", skillName, code, diagnosticDigest(out, err)))
				}
				if code != 0 {
					if jumped, jerr := handleRetryOrFail(absRepo, &st, rec, stage, stageID, fmt.Sprintf("skill %s exited %d", skillName, code)); jerr != nil {
						return st, jerr
					} else if jumped {
						continue
					}
				}
				if hasKey(stage, "required_gates") {
					if err := recordStageEvidence(absRepo, &st, stage, []byte(out)); err != nil {
						return pauseInconclusive(absRepo, &st, stageID, err.Error())
					}
				}
			}
			if raw, ok := stage["post_check"]; ok && st.Mode != ModeDryRun {
				cmd, ok := raw.(string)
				if !ok || strings.TrimSpace(cmd) == "" {
					return failRun(absRepo, &st, stageID, "invalid post_check")
				}
				st.PostCheck = stageID
				if err := SaveState(absRepo, st); err != nil {
					return st, err
				}
				code, out, err := exec.RunGate(absRepo, cmd)
				st.PostCheck = ""
				if err != nil || code == 2 {
					return pauseInconclusive(absRepo, &st, stageID, fmt.Sprintf("post_check inconclusive (exit %d) diagnostic=%s", code, diagnosticDigest(out, err)))
				}
				if code != 0 {
					return failRun(absRepo, &st, stageID, fmt.Sprintf("post_check exit %d diagnostic=%s", code, diagnosticDigest(out, err)))
				}
				if _, err := AppendAudit(absRepo, st.RunID, "POST_CHECK_VERIFIED", stageID, digest([]byte(cmd))); err != nil {
					return st, err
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
				return pauseInconclusive(absRepo, &st, stageID, fmt.Sprintf("gate %s returned INCONCLUSIVE (exit %d) diagnostic=%s", stageID, code, diagnosticDigest(out, err)))
			}
			if code != 0 {
				if jumped, jerr := handleRetryOrFail(absRepo, &st, rec, stage, stageID, fmt.Sprintf("gate %s failed (exit %d) diagnostic=%s", stageID, code, diagnosticDigest(out, err))); jerr != nil {
					return st, jerr
				} else if jumped {
					continue
				}
			}
			if hasKey(stage, "required_gates") {
				if err := recordStageEvidence(absRepo, &st, stage, []byte(out)); err != nil {
					return pauseInconclusive(absRepo, &st, stageID, err.Error())
				}
			}
			st.CompletedStages = append(st.CompletedStages, stageID)
			st.CurrentStageIndex++
			_, _ = AppendAudit(absRepo, st.RunID, "GATE_VERIFIED", stageID, "exit=0")

		case "parallel_ready_frontier":
			if st.Mode != ModeDryRun {
				if err := runFrontier(absRepo, &st, stage, roles, exec, opts.ExecuteGates); err != nil {
					return failRun(absRepo, &st, stageID, err.Error())
				}
				if st.Status == StatusWaitingHITL {
					return st, nil
				}
			}
			st.CompletedStages = append(st.CompletedStages, stageID)
			st.CurrentStageIndex++
			_, _ = AppendAudit(absRepo, st.RunID, "STAGE_COMPLETED", stageID, "frontier mode="+st.Mode)

		case "parallel_review":
			if st.Mode == ModeDryRun {
				st.CompletedStages = append(st.CompletedStages, stageID)
				st.CurrentStageIndex++
				continue
			}
			if err := runReview(absRepo, &st, rec, roles, exec); err != nil {
				return failRun(absRepo, &st, stageID, err.Error())
			}
			if st.Status == StatusWaitingHITL {
				return st, nil
			}
		case "pull_request_review":
			if st.Mode != ModeDryRun {
				if opts.PRNumber == 0 {
					return waitForPR(absRepo, &st, prInstructions(&st))
				}
				if err := checkPullRequest(absRepo, &st, rec, opts.PRNumber); err != nil {
					return waitForPR(absRepo, &st, err.Error())
				}
			}
			st.CompletedStages = append(st.CompletedStages, stageID)
			st.CurrentStageIndex++
		case "safe_output":
			// A repeated council must reuse its existing PR.
			next := st.CurrentStageIndex + 1
			linkedOutput := st.PullRequest != nil && next < len(rec.Stages) && str(rec.Stages[next], "kind") == "pull_request_review"
			if st.Mode == ModeExec && !linkedOutput {
				code, out, err := exec.RunSafeOutput(absRepo, stageID, opts.SopsEnvFile)
				if err != nil || code != 0 {
					return failRun(absRepo, &st, stageID, fmt.Sprintf("safe_output failed (code=%d): %v %s", code, err, out))
				}
			}
			st.CompletedStages = append(st.CompletedStages, stageID)
			st.CurrentStageIndex++
			if st.Mode != ModeDryRun {
				_, _ = AppendAudit(absRepo, st.RunID, "SAFE_OUTPUT_COMPLETED", stageID, "pr/output boundary cleared")
			}

		default:
			return failRun(absRepo, &st, stageID, fmt.Sprintf("unsupported stage kind %q", kind))
		}
	}

	st.Status = StatusCompleted
	st.CurrentStageID = ""
	st.LastMessage = fmt.Sprintf("recipe %s completed (%d stages)", rec.RecipeID, len(rec.Stages))
	if err := SaveState(absRepo, st); err != nil {
		return st, err
	}
	_, err = AppendAudit(absRepo, st.RunID, "RUN_COMPLETED", "", st.LastMessage)
	return st, err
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

// A backend error can repeat the command output. Retain only a digest for
// correlation with protected logs, even if starting the command failed.
func diagnosticDigest(out string, err error) string {
	if out == "" && err != nil {
		out = err.Error()
	}
	if out == "" {
		return ""
	}
	return digest([]byte(out))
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
	if err := SaveState(repoDir, *st); err != nil {
		return *st, err
	}
	_, err := AppendAudit(repoDir, st.RunID, "INCONCLUSIVE_PAUSED", stageID, reason)
	return *st, err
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
	rec := parsedRecipe{Digest: digest(raw)}
	rec.RecipeID, _ = m["recipe_id"].(string)
	rec.StopBeforeImplementation, _ = m["stop_before_implementation"].(bool)
	if rawStages, ok := m["stages"].([]any); ok {
		for _, rs := range rawStages {
			if sm, ok := rs.(map[string]any); ok {
				rec.Stages = append(rec.Stages, sm)
			}
		}
	}
	seen := map[string]bool{}
	for _, stage := range rec.Stages {
		id := str(stage, "id")
		if !safeID(id) || seen[id] {
			return parsedRecipe{}, fmt.Errorf("invalid or duplicate stage %q", id)
		}
		seen[id] = true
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

// The Tier 3 handoff gate separates intake from drafting. Remember only a
// draft that was present when the interactive run began. Fresh starts never
// enter this path, including when they resume in another process.
func preparedSpec(repo string, handoff map[string]any) *Artifact {
	spec, _ := handoff["specification"].(map[string]any)
	ref := Artifact{Path: str(spec, "spec_path"), SHA256: str(spec, "spec_hash")}
	if ref.Path == "" || ref.SHA256 == "" {
		return nil
	}
	data, err := verifiedBytes(repo, ref)
	if err != nil || len(data) == 0 {
		return nil
	}
	return &ref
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
		if (st.RecipeID == "tier-3-heavy" || st.RecipeID == "infra-change") && st.CurrentStageID == "handoff_approval" && st.CurrentStageIndex+1 < len(rec.Stages) {
			next := rec.Stages[st.CurrentStageIndex+1]
			if str(next, "kind") == "agent_skill" && str(next, "id") == "spec_and_adr" && str(next, "skill") == "draft-spec" {
				st.PreparedSpec = preparedSpec(repoDir, handoffMap)
			}
		}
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

func runFrontier(repo string, st *PhaseState, stage map[string]any, roles map[string]RoleConfig, exec Executor, executeGates bool) error {
	id := st.CurrentStageID
	f := st.Frontiers[id]
	if f == nil {
		if st.FrozenSpecHash != "" && discoverHandoffSpecHash(repo) != st.FrozenSpecHash {
			return fmt.Errorf("frozen spec changed before plan capture")
		}
		plan, err := currentPlan(repo)
		if err != nil {
			return err
		}
		if len(st.TicketStates) > 0 || st.StageCompletions[id] != "" {
			_, err := pauseInconclusive(repo, st, id, "missing frontier checkpoint, start a fresh run")
			return err
		}
		f = newFrontier()
		f.Plan = plan
		f.PlanSHA = planDigest(plan)
		st.Frontiers[id] = f
		if err := SaveState(repo, *st); err != nil {
			return err
		}
	}
	limit := number(stage, "max_concurrency")
	if limit < 1 {
		limit = 1
	}
	for {
		if err := checkFrozenPlan(repo, st, id); err != nil {
			return err
		}
		for key := range f.Items {
			p, err := newPipeline(repo, st, stage, f.Plan[key], roles, exec)
			if err == nil {
				err = p.validateProgress()
			}
			if err != nil {
				_, err = pauseInconclusive(repo, st, id, fmt.Sprintf("invalid progress for %s: %v", key, err))
				return err
			}
		}
		ready, blocked, open := f.ready()
		if open == 0 {
			return nil
		}
		if len(ready) == 0 {
			return fmt.Errorf("no ready tickets, blocked: %v", blocked)
		}
		if f.PendingTicket != "" {
			if !f.pendingReady() {
				return fmt.Errorf("invalid pending approval for %s", f.PendingTicket)
			}
			if st.Approvals["ticket:"+f.PendingTicket].Approver != "" {
				f.PendingTicket = ""
			}
		}
		waiting := 0
		progressed := false
		for _, tk := range ready {
			if waiting >= limit {
				break
			}
			if f.PendingTicket != "" && f.Items[tk.ID] == nil {
				break
			}
			if tk.ExecutionMode == "HITL" && st.Approvals["ticket:"+tk.ID].Approver == "" {
				f.PendingTicket = tk.ID
				break
			}
			fresh := f.Items[tk.ID] == nil
			p, err := newPipeline(repo, st, stage, tk, roles, exec)
			if fresh && err == nil {
				p.item.Attempt = max(1, st.RetryCounts["attempt:"+id+":"+tk.ID])
			}
			if err != nil {
				_, err = pauseInconclusive(repo, st, id, err.Error())
				return err
			}
			if err = p.drive(executeGates); err != nil {
				return err
			}
			if st.Status == StatusWaitingHITL {
				return nil
			}
			if p.item.Status == "verified" {
				progressed = true
				break
			}
			waiting++
		}
		if progressed {
			continue
		}
		st.Status = StatusWaitingHITL
		st.LastMessage = fmt.Sprintf("outstanding=%d blocked=%v pending_approval=%s", waiting, blocked, f.PendingTicket)
		if _, err := AppendAudit(repo, st.RunID, "FRONTIER_WAIT", id, st.LastMessage); err != nil {
			return err
		}
		return SaveState(repo, *st)
	}
}
