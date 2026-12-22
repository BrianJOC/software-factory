package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PullRequestRef pins the publication across separate host invocations.
// Review decisions and CI must be read together from the host on the final check.
type PullRequestRef struct {
	Repository string `json:"repository"`
	Number     int    `json:"number"`
	Base       string `json:"base"`
	Head       string `json:"head"`
}

func (ref PullRequestRef) url() string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", ref.Repository, ref.Number)
}

func prInstructions(st *PhaseState) string {
	if st.PullRequest == nil {
		return "Find the PR for the reviewed commit or open one. Prefer a draft when supported. Use a regular PR when drafts are unavailable. Show the behavior, verification steps and risks. Supply its number with resume --pr."
	}
	return "Check " + st.PullRequest.url() + " after the required reviews and checks change."
}

func waitForPR(repo string, st *PhaseState, message string) (PhaseState, error) {
	st.Status = StatusWaitingHITL
	st.LastMessage = message
	if err := SaveState(repo, *st); err != nil {
		return *st, err
	}
	return *st, recordReviewOnce(repo, st.RunID, "PR_REVIEW_PENDING", st.CurrentStageID, message)
}

const prQuery = `query($owner:String!, $name:String!, $number:Int!) {
  repository(owner:$owner, name:$name) {
    nameWithOwner defaultBranchRef { name }
    pullRequest(number:$number) {
      number state isDraft baseRefName baseRefOid headRefOid reviewDecision mergeStateStatus
      author { login }
      commits(last:1) { nodes { commit { oid statusCheckRollup { state } } } }
      latestOpinionatedReviews(first:100) {
        pageInfo { hasNextPage }
        nodes { state author { __typename login } commit { oid } }
      }
    }
  }
}`

type githubReview struct {
	State  string
	Author struct {
		Type  string `json:"__typename"`
		Login string
	}
	Commit struct{ OID string }
}

type githubPullRequest struct {
	Number           int
	State            string
	BaseRefName      string
	BaseRefOID       string
	HeadRefOID       string
	ReviewDecision   json.RawMessage
	MergeStateStatus string
	IsDraft          *bool
	Author           struct{ Login string }
	Commits          struct {
		Nodes []struct {
			Commit struct {
				OID               string
				StatusCheckRollup struct{ State string }
			}
		}
	}
	LatestOpinionatedReviews struct {
		PageInfo struct{ HasNextPage *bool }
		Nodes    []githubReview
	}
}

var githubOrigin = regexp.MustCompile(`^(https://github\.com/|git@github\.com:|ssh://git@github\.com/)([a-zA-Z0-9-]+)/([a-zA-Z0-9_.-]+?)(\.git)?/?$`)

func originRepository(repo string) (string, error) {
	raw, err := exec.Command("git", "-C", repo, "remote", "get-url", "origin").Output()
	remote := strings.TrimSpace(string(raw))
	match := githubOrigin.FindStringSubmatch(remote)
	if alias := os.Getenv("TRELLIS_GITHUB_SSH_ALIAS"); match == nil && alias != "" && regexp.MustCompile("^[a-zA-Z0-9._-]+$").MatchString(alias) {
		for _, prefix := range []string{"git@" + alias + ":", "ssh://git@" + alias + "/"} {
			if path, ok := strings.CutPrefix(remote, prefix); ok && strings.EqualFold(strings.TrimSuffix(path, ".git"), os.Getenv("TRELLIS_GITHUB_REPOSITORY")) {
				match = githubOrigin.FindStringSubmatch("https://github.com/" + path)
			}
		}
	}
	if err != nil || match == nil {
		return "", fmt.Errorf("PR review requires a GitHub.com origin with an owner and repository")
	}
	return match[2] + "/" + match[3], nil
}

// The only remote operation is a read-only query explicitly requested by the host.
// Local attestations never replace the host's CI, PR or review state.
func fetchPR(repository string, number int) (githubPullRequest, error) {
	var result struct {
		Errors []json.RawMessage
		Data   struct {
			Repository struct {
				NameWithOwner    string
				DefaultBranchRef struct{ Name string }
				PullRequest      githubPullRequest
			}
		}
	}
	owner, name, _ := strings.Cut(repository, "/")
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "api", "graphql", "--hostname", "github.com", "-f", "query="+prQuery, "-f", "owner="+owner, "-f", "name="+name, "-F", "number="+strconv.Itoa(number))
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1")
	raw, err := cmd.Output()
	if err != nil || uniqueJSON(raw) != nil || json.Unmarshal(raw, &result) != nil || len(result.Errors) > 0 {
		return githubPullRequest{}, fmt.Errorf("could not verify GitHub PR data, check CLI access and retry")
	}
	r := result.Data.Repository
	p := r.PullRequest
	if !strings.EqualFold(r.NameWithOwner, repository) || p.Number != number || p.State != "OPEN" || p.IsDraft == nil || p.BaseRefName == "" || p.BaseRefName != r.DefaultBranchRef.Name || p.Author.Login == "" {
		return p, fmt.Errorf("expected an open PR for this repository's default branch")
	}
	return p, nil
}

func (p githubPullRequest) verifiedReviewers() (map[string]bool, error) {
	if *p.IsDraft {
		return nil, fmt.Errorf("draft PR linked, mark it ready for review when the change is ready")
	}
	// GitHub may return null when the branch has no review policy. A missing
	// field is an incomplete response. The trusted review policy still applies.
	switch string(p.ReviewDecision) {
	case "null", `"APPROVED"`:
	default:
		return nil, fmt.Errorf("GitHub review decision is missing or still requires action")
	}
	if p.MergeStateStatus != "CLEAN" {
		return nil, fmt.Errorf("GitHub must report a clean merge status")
	}
	if len(p.Commits.Nodes) != 1 || p.Commits.Nodes[0].Commit.OID != p.HeadRefOID || p.Commits.Nodes[0].Commit.StatusCheckRollup.State != "SUCCESS" {
		return nil, fmt.Errorf("successful CI on the reviewed PR head is required")
	}
	reviews := p.LatestOpinionatedReviews
	if reviews.Nodes == nil || reviews.PageInfo.HasNextPage == nil || *reviews.PageInfo.HasNextPage {
		return nil, fmt.Errorf("incomplete PR review results")
	}
	approved := map[string]bool{}
	for _, r := range reviews.Nodes {
		if r.State == "CHANGES_REQUESTED" {
			return nil, fmt.Errorf("PR still has requested changes")
		}
		if r.State != "APPROVED" || !commitID.MatchString(r.Commit.OID) || strings.TrimSpace(r.Author.Login) == "" || r.Author.Type == "" {
			return nil, fmt.Errorf("incomplete or unknown PR review")
		}
		if r.Author.Type == "Bot" {
			continue
		}
		if r.Author.Type != "User" {
			return nil, fmt.Errorf("unknown PR review author type")
		}
		if !loginPattern.MatchString(r.Author.Login) {
			return nil, fmt.Errorf("invalid PR reviewer login")
		}
		if !strings.EqualFold(r.Author.Login, p.Author.Login) && r.Commit.OID == p.HeadRefOID {
			approved[strings.ToLower(r.Author.Login)] = true
		}
	}
	return approved, nil
}

func checkPullRequest(repo string, st *PhaseState, rec parsedRecipe, number int) error {
	st.Solo = nil
	i := st.CurrentStageIndex
	if i < 2 || str(rec.Stages[i-1], "kind") != "safe_output" || str(rec.Stages[i-2], "kind") != "parallel_review" {
		return fmt.Errorf("PR review requires a council and PR output first")
	}
	council := st.Reviews[str(rec.Stages[i-2], "id")]
	if council == nil || council.Outcome != "PASS" || council.Accepted == "" || council.Target == "" {
		return fmt.Errorf("missing accepted council for this PR")
	}
	repository, err := originRepository(repo)
	if err != nil {
		return err
	}
	old := st.PullRequest
	if old != nil && (old.Number != number || !strings.EqualFold(old.Repository, repository)) {
		return fmt.Errorf("this run is already linked to a different PR")
	}
	if old != nil {
		// GitHub treats case variants as the same repository. Keep the
		// spelling already recorded in the audit log.
		repository = old.Repository
	}
	p, err := fetchPR(repository, number)
	if err != nil {
		return err
	}
	if p.HeadRefOID != council.Target || (old != nil && p.BaseRefName != old.Base) {
		return fmt.Errorf("PR base or revision differs from the reviewed change")
	}
	ref := PullRequestRef{Repository: repository, Number: number, Base: p.BaseRefName, Head: p.HeadRefOID}
	if old == nil {
		detail := fmt.Sprintf("%s base=%s head=%s", ref.url(), ref.Base, ref.Head)
		if err := recordReviewOnce(repo, st.RunID, "PR_LINKED", st.CurrentStageID, detail); err != nil {
			return err
		}
	}
	st.PullRequest = &ref
	approved, err := p.verifiedReviewers()
	if err != nil {
		return err
	}
	rule, err := basePolicy(repo, p.BaseRefOID)
	if err != nil {
		return err
	}
	signoff, err := rule.evaluate(st, p, approved)
	if err != nil {
		return err
	}
	// Local proof may have changed while the host was reading remote state.
	if err = checkPriorSteps(repo, st, rec); err != nil {
		return err
	}
	if expiredReview(repo, st, rec) >= 0 {
		return fmt.Errorf("council expired during PR verification")
	}
	detail := fmt.Sprintf("%s head=%s base=%s policy=%s %s", ref.url(), ref.Head, ref.Base, rule.mode, signoff)
	return recordReviewOnce(repo, st.RunID, "PR_REVIEW_VERIFIED", st.CurrentStageID, detail)
}
