package runner

import (
	"fmt"
	"os/exec"
	"strings"
)

// Reverification is an explicit transition, never a fallback for stale evidence.
func reverifyPR(repo string, st *PhaseState, rec parsedRecipe, opts RunOptions) error {
	old := st.PullRequest
	i := st.CurrentStageIndex
	if old == nil || old.Number != opts.PRNumber || i < 2 || st.Status != StatusWaitingHITL ||
		str(rec.Stages[i], "kind") != "pull_request_review" || str(rec.Stages[i-1], "kind") != "safe_output" || str(rec.Stages[i-2], "kind") != "parallel_review" {
		return fmt.Errorf("--reverify needs the same linked PR at its pending review stage")
	}
	councilID := str(rec.Stages[i-2], "id")
	council := st.Reviews[councilID]
	if council == nil || council.Target != old.Head || council.Outcome != "PASS" || council.Accepted == "" || council.Cycle >= 3 {
		return fmt.Errorf("missing or exhausted council, start a fresh run")
	}
	origin, err := originRepository(repo)
	if err != nil || !strings.EqualFold(origin, old.Repository) {
		return fmt.Errorf("linked repository changed")
	}
	head, err := reviewHead(repo)
	if err != nil || head == old.Head || head != opts.Reverify || !commitID.MatchString(old.Head) ||
		exec.Command("git", "--no-replace-objects", "-C", repo, "merge-base", "--is-ancestor", old.Head, head).Run() != nil {
		return fmt.Errorf("expected the exact clean descendant of the reviewed PR head")
	}
	remote, err := fetchPR(origin, old.Number)
	if err != nil {
		return err
	}
	if remote.HeadRefOID != head || remote.BaseRefName != old.Base {
		return fmt.Errorf("changed PR base or unexpected remote head")
	}

	// Keep the normal plan, handoff, checkout identity and evidence checks.
	// Only the coordinator's old revision may differ while retiring its proofs.
	snapshot := *st
	snapshot.retiringHead = old.Head
	snapshot.FeedbackHead = head
	if err := checkPriorSteps(repo, &snapshot, rec); err != nil {
		return err
	}
	detail := fmt.Sprintf("PR=%d prior=%s next=%s", old.Number, old.Head, head)
	if err := recordReviewOnce(repo, st.RunID, "PR_REVERIFY", st.CurrentStageID, detail); err != nil {
		return err
	}
	for _, stage := range rec.Stages[i-1 : i+1] {
		key := str(stage, "id")
		delete(st.Approvals, key)
		delete(st.StageCompletions, key)
	}
	st.Solo = nil
	old.Head = head
	st.FeedbackHead = head
	st.CurrentStageIndex = i - 2
	st.CurrentStageID = councilID
	return restartReview(repo, st, rec, council, false)
}
