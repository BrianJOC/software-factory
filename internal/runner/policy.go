package runner

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/BrianJOC/software-factory/internal/schema"
	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

const gardenPath = ".trellis/garden.yaml"

type reviewPolicy struct {
	mode, owner          string
	codeowners, security []string
}

var loginPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$`)

// Look up the exact base object returned for this PR. Local branch names,
// the worktree, and replacement refs must never supply the candidate's policy.
func basePolicy(repo, oid string) (reviewPolicy, error) {
	if !commitID.MatchString(oid) {
		return reviewPolicy{}, fmt.Errorf("missing PR base commit")
	}
	git := func(args ...string) ([]byte, error) {
		return exec.Command("git", append([]string{"--no-replace-objects", "-C", repo}, args...)...).Output()
	}
	entry, err := git("ls-tree", oid, "--", gardenPath)
	if err != nil {
		return reviewPolicy{}, fmt.Errorf("fetch the PR base commit before checking review policy")
	}
	fallback := func() (reviewPolicy, error) {
		return pools([]string{os.Getenv("TRELLIS_PR_CODEOWNER")}, []string{os.Getenv("TRELLIS_PR_SECURITY_REVIEWER")})
	}
	if len(entry) == 0 {
		return fallback()
	}
	if !strings.HasPrefix(string(entry), "100644 blob ") && !strings.HasPrefix(string(entry), "100755 blob ") {
		return reviewPolicy{}, fmt.Errorf("garden configuration must be a regular file")
	}
	raw, err := git("cat-file", "blob", oid+":"+gardenPath)
	if err != nil {
		return reviewPolicy{}, fmt.Errorf("cannot read base garden configuration")
	}
	value, err := yamlparse.Parse(string(raw))
	if err != nil {
		return reviewPolicy{}, fmt.Errorf("invalid garden configuration on the PR base")
	}
	config, ok := value.(map[string]any)
	if !ok || defaultEmbeddedFS == nil {
		return reviewPolicy{}, fmt.Errorf("missing garden configuration or canonical contracts")
	}
	data, err := fs.ReadFile(defaultEmbeddedFS, "schemas/garden-config.schema.json")
	if err != nil {
		return reviewPolicy{}, err
	}
	validator, err := schema.Parse(data)
	if err != nil || len(validator.Validate(value)) > 0 {
		return reviewPolicy{}, fmt.Errorf("base garden configuration fails validation")
	}
	option, found := config["review_policy"]
	if !found {
		return fallback()
	}
	m, _ := option.(map[string]any)
	mode := str(m, "mode")
	if hasKey(m, "require_ci") && m["require_ci"] != true {
		return reviewPolicy{}, fmt.Errorf("review policy cannot disable CI")
	}
	switch mode {
	case "solo":
		owner := str(m, "owner")
		if !hasKey(m, "owner") {
			owner = os.Getenv("TRELLIS_PR_CODEOWNER")
		}
		if hasKey(m, "roles") || !loginPattern.MatchString(owner) {
			return reviewPolicy{}, fmt.Errorf("solo review needs a designated owner")
		}
		return reviewPolicy{mode: mode, owner: owner}, nil
	case "single_reviewer":
		if hasKey(m, "roles") || hasKey(m, "owner") {
			return reviewPolicy{}, fmt.Errorf("single reviewer does not use role pools")
		}
		return reviewPolicy{mode: mode}, nil
	case "multi_role":
		if hasKey(m, "owner") {
			return reviewPolicy{}, fmt.Errorf("multi-role review needs two role pools")
		}
		roles, _ := m["roles"].(map[string]any)
		return pools(stringsOf(roles["codeowner"]), stringsOf(roles["security"]))
	}
	return reviewPolicy{}, fmt.Errorf("unknown review policy")
}

func pools(owners, security []string) (reviewPolicy, error) {
	for _, pool := range [][]string{owners, security} {
		seen := map[string]bool{}
		for i, s := range pool {
			login := strings.ToLower(s)
			if !loginPattern.MatchString(login) || seen[login] {
				return reviewPolicy{}, fmt.Errorf("configure valid unique reviewer logins for each role")
			}
			pool[i] = login
			seen[login] = true
		}
		if len(pool) == 0 {
			return reviewPolicy{}, fmt.Errorf("empty reviewer pool")
		}
	}
	if len(owners) == 1 && len(security) == 1 && owners[0] == security[0] {
		return reviewPolicy{}, fmt.Errorf("reviewer pools cannot be satisfied by one person")
	}
	return reviewPolicy{mode: "multi_role", codeowners: owners, security: security}, nil
}

type soloRequest struct {
	Owner  string `json:"owner"`
	Base   string `json:"base"`
	Head   string `json:"head"`
	Number int    `json:"number"`
}

func (rule reviewPolicy) evaluate(st *PhaseState, p githubPullRequest, approved map[string]bool) (string, error) {
	switch rule.mode {
	case "solo":
		sign := st.Approvals[st.CurrentStageID]
		if sign.StageID == st.CurrentStageID && sign.ApprovedAt != "" && sign.CommitSHA == p.HeadRefOID && sign.BaseSHA == p.BaseRefOID && strings.EqualFold(sign.Approver, rule.owner) {
			return "owner=" + rule.owner, nil
		}
		delete(st.Approvals, st.CurrentStageID)
		st.Solo = &soloRequest{Owner: rule.owner, Base: p.BaseRefOID, Head: p.HeadRefOID, Number: p.Number}
		return "", fmt.Errorf("owner sign-off required for PR #%d at %s", p.Number, p.HeadRefOID)
	case "single_reviewer":
		var peer string
		for login := range approved {
			if peer == "" || login < peer {
				peer = login
			}
		}
		if peer == "" {
			return "", fmt.Errorf("one human peer must approve the current PR revision")
		}
		return "peer=" + peer, nil
	case "multi_role":
		for _, owner := range rule.codeowners {
			for _, security := range rule.security {
				if owner != security && approved[owner] && approved[security] {
					return "codeowner=" + owner + " security=" + security, nil
				}
			}
		}
	}
	return "", fmt.Errorf("two distinct eligible humans must approve the current revision on the PR")
}
