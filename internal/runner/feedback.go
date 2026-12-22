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
	snapshot.nextHead = head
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
	st.FeedbackBase = old.Head
	old.Head = head
	st.FeedbackHead = head
	st.CurrentStageIndex = i - 2
	st.CurrentStageID = councilID
	return restartReview(repo, st, rec, council, false)
}

// Static checks belong to a ticket's scoped range. The integrated PR may also
// contain other tickets. Before council review, account for every changed path
// since the previous PR revision with a fresh G5 receipt.
func feedbackFiles(repo, base, head string) (map[string]bool, error) {
	if base == "" && head == "" {
		return nil, nil
	}
	if !commitID.MatchString(base) || !commitID.MatchString(head) || base == head {
		return nil, fmt.Errorf("invalid feedback range")
	}
	data, err := exec.Command("git", "--no-replace-objects", "-C", repo, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=none", "--name-only", "-z", base, head, "--").Output()
	if err != nil {
		return nil, fmt.Errorf("cannot inspect feedback scope")
	}
	pending := map[string]bool{}
	for _, file := range strings.Split(string(data), "\x00") {
		if file != "" {
			pending[file] = true
		}
	}
	return pending, nil
}

func (p *pipeline) checkFeedbackScope(head string, paths []string) error {
	target := p.st.FeedbackHead
	if target == "" {
		return nil
	}
	if head != target {
		// A previous ticket commit can be checked again only if every file
		// verified by this ticket still has that exact content and mode.
		if !commitID.MatchString(head) || len(paths) == 0 || exec.Command("git", "--no-replace-objects", "-C", p.repo, "merge-base", "--is-ancestor", head, target).Run() != nil {
			return fmt.Errorf("ticket outside feedback history")
		}
		args := []string{"--no-replace-objects", "--literal-pathspecs", "-C", p.repo, "diff", "--quiet", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none", head, target, "--"}
		if exec.Command("git", append(args, paths...)...).Run() != nil {
			return fmt.Errorf("scope differs from integrated feedback revision")
		}
	}
	for _, name := range paths {
		delete(p.uncovered, name)
	}
	return nil
}

// The phase checkpoint and the audit record must describe the same PR and
// sequence of updates. Never infer a new publication from an incomplete link.
func checkPRHistory(repo string, st *PhaseState) error {
	entries, err := verifiedAudit(repo, st.RunID)
	if err != nil {
		return err
	}
	ref := st.PullRequest
	conflict := fmt.Errorf("linked PR or feedback range differs from audit history")
	var linked, prior, current, signed string
	for _, e := range entries {
		switch e.Event {
		case "STAGE_APPROVED":
			if e.StageID == st.CurrentStageID && linked != "" {
				signed = e.Detail
			}
		case "PR_LINKED":
			if ref == nil || linked != "" || ref.Number <= 0 || ref.Base == "" || ref.Repository == "" {
				return conflict
			}
			prefix := fmt.Sprintf("%s base=%s head=", ref.url(), ref.Base)
			linked = strings.TrimPrefix(e.Detail, prefix)
			if !commitID.MatchString(linked) || e.Detail != prefix+linked {
				return conflict
			}
			current = linked
		case "PR_REVERIFY":
			if ref == nil || linked == "" {
				return conflict
			}
			prefix := fmt.Sprintf("PR=%d prior=%s next=", ref.Number, current)
			next, ok := strings.CutPrefix(e.Detail, prefix)
			if !ok || !commitID.MatchString(next) || next == current {
				return conflict
			}
			prior, current = current, next
			signed = ""
		}
	}
	if (ref == nil) != (linked == "") || ref != nil && ref.Head != current {
		return conflict
	}
	if st.CurrentStageID == "expert_merge_gate" {
		if sign, ok := st.Approvals[st.CurrentStageID]; ok {
			if st.Solo != nil || sign.StageID != st.CurrentStageID || sign.ApprovedAt == "" || !commitID.MatchString(sign.BaseSHA) || sign.CommitSHA != current || sign.auditDetail() != signed {
				return fmt.Errorf("owner approval conflicts with the recorded PR decision")
			}
		}
	}
	if prior == "" {
		current = ""
	}
	if st.FeedbackHead != current || st.FeedbackBase != prior {
		return conflict
	}
	return nil
}
