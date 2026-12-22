package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	singlePolicy = "  mode: single_reviewer\n"
	soloPolicy   = "  mode: solo\n  owner: alice\n"
	poolPolicy   = "  mode: multi_role\n  require_ci: true\n  roles:\n    codeowner: [author, bob, carol]\n    security: [bob, dave, erin]\n"
)

func policyGarden(t *testing.T, policy string) (gardenCLI, string, string) {
	t.Helper()
	raw := "schema_version: \"1.0.0\"\nmaturity: maintained\nreview_policy:\n" + policy
	g := freshGarden(t, raw)
	g.reviewed()
	file, data := prHost(t, g.root)
	return g, file, strings.Replace(data, `"baseRefOid":"`+gitTest(t, g.root, "rev-parse", "HEAD"), `"baseRefOid":"`+gitTest(t, g.root, "rev-parse", "origin/main"), 1)
}
func (g gardenCLI) checkPR(file, data string, done bool) {
	g.t.Helper()
	testFile(g.t, file, data)
	g.cli("resume", "--pr", "42")
	s := g.state()
	if done && s.Status != "COMPLETED" || !done && (s.Status != "WAITING_HITL" || s.CurrentStageID != "expert_merge_gate") {
		g.t.Fatalf("completion=%v got %s %s", done, s.Status, s.LastMessage)
	}
}
func reviewers(data string, names ...string) string {
	i := strings.LastIndex(data, `"nodes":[`) + len(`"nodes":[`)
	j := i + strings.Index(data[i:], "]")
	k := strings.Index(data, `"headRefOid":"`) + len(`"headRefOid":"`)
	var nodes []string
	for _, name := range names {
		nodes = append(nodes, fmt.Sprintf(`{"state":"APPROVED","author":{"__typename":"User","login":%q},"commit":{"oid":%q}}`, name, data[k:k+40]))
	}
	return data[:i] + strings.Join(nodes, ",") + data[j:]
}
func TestGardenPolicy(t *testing.T) {
	installTools(t)
	t.Run("solo", func(t *testing.T) {
		g, file, data := policyGarden(t, soloPolicy)
		clean := reviewers(data)
		head := gitTest(t, g.root, "rev-parse", "HEAD")
		for _, bad := range []string{
			strings.Replace(clean, "SUCCESS", "FAILURE", 1),
			strings.Replace(clean, `"isDraft":false`, `"isDraft":true`, 1),
			strings.Replace(clean, "CLEAN", "DIRTY", 1),
			strings.Replace(reviewers(data, "bob"), `"state":"APPROVED"`, `"state":"CHANGES_REQUESTED"`, 1),
		} {
			g.checkPR(file, bad, false)
			if g.next().ApproveCommand != "" {
				t.Fatal("offered approval while blocked")
			}
		}
		g.checkPR(file, clean, false)
		n := g.next()
		if n.Action != "human_approval" || !strings.Contains(n.ApproveCommand, head) {
			t.Fatal(n)
		}
		for _, args := range [][]string{{"--approver", "alice"}, {"--approver", "other", "--commit", head}, {"--approver", "alice", "--commit", strings.Repeat("a", 40)}} {
			g.cmd(1, "trellis-run", append([]string{"approve", "--run", "garden", "--stage", "expert_merge_gate"}, args...)...)
		}
		g.cli("approve", "--stage", "expert_merge_gate", "--approver", "alice", "--commit", head)
		if g.state().Approvals["expert_merge_gate"].CommitSHA != head {
			t.Fatal("missing commit binding")
		}
		g.checkPR(file, strings.Replace(clean, "SUCCESS", "PENDING", 1), false)
		g.checkPR(file, clean, true)
	})
	t.Run("peer", func(t *testing.T) {
		g, file, data := policyGarden(t, singlePolicy)
		g.checkPR(file, reviewers(data), false)
		g.checkPR(file, reviewers(data, "author"), false)
		g.checkPR(file, strings.Replace(reviewers(data, "bob"), "User", "Bot", 1), false)
		g.checkPR(file, strings.Replace(reviewers(data, "bob"), `"commit":{"oid":"`+gitTest(t, g.root, "rev-parse", "HEAD")+`"}`, `"commit":{"oid":"old"}`, 1), false)
		g.checkPR(file, reviewers(data, "bob"), true)
	})
	t.Run("pools", func(t *testing.T) {
		g, file, data := policyGarden(t, poolPolicy)
		for _, pair := range [][]string{{"author", "bob"}, {"bob", "BOB"}, {"bob", "unknown"}, {"owner", "security"}} {
			g.checkPR(file, reviewers(data, pair...), false)
		}
		g.checkPR(file, reviewers(data, "bob", "carol"), true)
	})
	t.Run("ssh-alias", func(t *testing.T) {
		g, file, data := policyGarden(t, poolPolicy)
		gitTest(t, g.root, "remote", "set-url", "origin", "git@work:org/garden.git")
		data = reviewers(data, "BOB", "dave")
		g.checkPR(file, data, false)
		t.Setenv("TRELLIS_GITHUB_SSH_ALIAS", "work")
		t.Setenv("TRELLIS_GITHUB_REPOSITORY", "another/garden")
		g.checkPR(file, data, false)
		t.Setenv("TRELLIS_GITHUB_REPOSITORY", "org/garden")
		g.checkPR(file, data, true)
	})
	t.Run("base-wins", func(t *testing.T) {
		g, file, data := policyGarden(t, singlePolicy)
		// The candidate allows one peer. The fetched base still requires two roles.
		path := ".trellis/garden.yaml"
		g.file(path, "schema_version: \"1.0.0\"\nmaturity: maintained\nreview_policy:\n"+poolPolicy)
		gitTest(t, g.root, "add", path)
		tree := gitTest(t, g.root, "write-tree")
		gitTest(t, g.root, "restore", "--source=HEAD", "--staged", "--worktree", path)
		newer := gitTest(t, g.root, "commit-tree", tree, "-m", "stricter trusted base")
		base := gitTest(t, g.root, "rev-parse", "origin/main")
		g.checkPR(file, strings.Replace(data, base, strings.Repeat("e", 40), 1), false)
		data = strings.Replace(data, base, newer, 1)
		g.checkPR(file, reviewers(data, "carol"), false)
		g.checkPR(file, reviewers(data, "carol", "erin"), true)
	})
	for name, policy := range map[string]string{"invalid": "  mode: unknown\n", "ci-required": singlePolicy + "  require_ci: false\n", "empty-pool": "  mode: multi_role\n  roles:\n    codeowner: []\n    security: [sam]\n"} {
		t.Run(name, func(t *testing.T) {
			g, file, data := policyGarden(t, policy)
			g.checkPR(file, data, false)
		})
	}
}

func TestGardenPolicyStablePeer(t *testing.T) {
	installTools(t)
	const state = ".trellis/runs/garden/phase-state.json"
	const audit = ".trellis/runs/garden/audit.jsonl"
	for _, names := range [][]string{
		{"Zoe", "BOB", "Carol", "aLiCe"},
		{"ALICE", "carol", "Bob", "zoe"},
	} {
		t.Run(strings.Join(names, "-"), func(t *testing.T) {
			g, file, data := policyGarden(t, singlePolicy)
			head := gitTest(t, g.root, "rev-parse", "HEAD")
			base := gitTest(t, g.root, "rev-parse", "origin/main")
			ineligible := reviewers(data, "Ada", "Aaron", "AUTHOR")
			ineligible = strings.Replace(ineligible, `"__typename":"User"`, `"__typename":"Bot"`, 1)
			ineligible = strings.Replace(ineligible, `"login":"Aaron"},"commit":{"oid":"`+head, `"login":"Aaron"},"commit":{"oid":"`+base, 1)
			g.checkPR(file, ineligible, false)
			current := reviewers(data, names...)
			g.checkPR(file, strings.Replace(current, "SUCCESS", "FAILURE", 1), false)
			g.checkPR(file, strings.Replace(current, `"state":"APPROVED"`, `"state":"CHANGES_REQUESTED"`, 1), false)

			pending, history := g.readFile(state), g.readFile(audit)
			g.checkPR(file, current, true)
			line, _, _ := strings.Cut(strings.TrimPrefix(g.readFile(audit), history), "\n")
			var decision struct{ Event, Detail string }
			if err := json.Unmarshal([]byte(line), &decision); err != nil {
				t.Fatal(err)
			}
			if decision.Event != "PR_REVIEW_VERIFIED" || !strings.HasSuffix(decision.Detail, " policy=single_reviewer peer=alice") {
				t.Fatalf("expected verified peer=alice, got %+v", decision)
			}

			// Retry after the decision was appended but before completion was saved.
			recorded := history + line + "\n"
			g.file(audit, recorded)
			g.file(state, pending)
			g.checkPR(file, current, true)
			after := g.readFile(audit)
			if !strings.HasPrefix(after, recorded) || strings.Count(after, `"event":"PR_REVIEW_VERIFIED"`) != 1 {
				t.Fatal("retry changed or duplicated the verified review")
			}
			g.cli("verify-audit")
			t.Log("peer=alice, one verified review after retry")
		})
	}
}

func TestGardenPolicyIncomplete(t *testing.T) {
	installTools(t)
	for _, bad := range []string{"null", "missing-state", "missing-author", "missing-commit", "unknown-state", "unknown-actor"} {
		t.Run(bad, func(t *testing.T) {
			g, file, data := policyGarden(t, singlePolicy)
			two := reviewers(data, "carol", "bob")
			switch bad {
			case "null":
				two = strings.Replace(two, `"nodes":[{"state":`, `"nodes":[null,{"state":`, 1)
			case "missing-state":
				two = strings.Replace(two, `"state":"APPROVED",`, "", 1)
			case "missing-author":
				two = strings.Replace(two, `"login":"carol"`, `"login":null`, 1)
			case "missing-commit":
				two = strings.Replace(two, `"login":"carol"},"commit"`, `"login":"carol"},"missing"`, 1)
			case "unknown-actor":
				two = strings.Replace(two, `"__typename":"User"`, `"__typename":"Unknown"`, 1)
			case "unknown-state":
				two = strings.Replace(two, `"state":"APPROVED"`, `"state":"UNKNOWN"`, 1)
			}
			g.checkPR(file, two, false)
			g.checkPR(file, reviewers(data, "bob"), true)
		})
	}
}

func TestGardenPolicySoloBaseChange(t *testing.T) {
	installTools(t)
	g, file, data := policyGarden(t, soloPolicy)
	data = reviewers(data)
	head := gitTest(t, g.root, "rev-parse", "HEAD")
	g.checkPR(file, data, false)
	approve := func() { g.cli("approve", "--stage", "expert_merge_gate", "--approver", "alice", "--commit", head) }
	approve()
	base := gitTest(t, g.root, "rev-parse", "origin/main")
	next := gitTest(t, g.root, "commit-tree", "origin/main^{tree}", "-p", base, "-m", "base update")
	data = strings.Replace(data, base, next, 1)
	g.checkPR(file, data, false)
	if g.next().Action != "human_approval" {
		t.Fatal(g.state().LastMessage)
	}
	approve()
	g.checkPR(file, data, true)
}

func TestGardenPolicyEarlierReview(t *testing.T) {
	installTools(t)
	for _, tc := range []struct {
		name, policy string
		reviewers    []string
	}{
		{"peer", singlePolicy, []string{"bob"}},
		{"roles", poolPolicy, []string{"bob", "dave"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, file, data := policyGarden(t, tc.policy)
			current := reviewers(data, tc.reviewers...)
			head := gitTest(t, g.root, "rev-parse", "HEAD")
			earlier := gitTest(t, g.root, "rev-parse", "origin/main")
			stale := strings.Replace(current, `"commit":{"oid":"`+head+`"}`, `"commit":{"oid":"`+earlier+`"}`, 1)
			if stale == current {
				t.Fatal("expected one earlier opinion on the unchanged PR head")
			}
			g.checkPR(file, stale, false)
			g.checkPR(file, current, true)
		})
	}
}

func TestGardenPolicyApprovalHistory(t *testing.T) {
	installTools(t)
	g, file, data := policyGarden(t, soloPolicy)
	clean := reviewers(data)
	g.checkPR(file, clean, false)
	pending := g.state().Solo
	const stage = "expert_merge_gate"
	const path = ".trellis/runs/garden/phase-state.json"
	g.cli("approve", "--stage", stage, "--approver", "alice", "--commit", gitTest(t, g.root, "rev-parse", "HEAD"))
	valid, err := os.ReadFile(filepath.Join(g.root, path))
	if err != nil {
		t.Fatal(err)
	}
	for _, damage := range []string{"stage", "missing-time", "changed-time", "also-pending", "missing-base"} {
		st := g.state()
		sign := st.Approvals[stage]
		switch damage {
		case "stage":
			sign.StageID = "architecture_approval"
		case "missing-time":
			sign.ApprovedAt = ""
		case "changed-time":
			sign.ApprovedAt = "2001-01-01T00:00:00Z"
		case "also-pending":
			st.Solo = pending
		case "missing-base":
			sign.BaseSHA = ""
		}
		st.Approvals[stage] = sign
		raw, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		g.file(path, string(raw))
		g.cli("resume", "--pr", "42")
		if g.state().Status != "WAITING_HITL" || g.next().Action != "inspect" {
			t.Errorf("%s accepted or actionable", damage)
		}
		g.file(path, string(valid))
	}
	g.checkPR(file, clean, true)
	g.cli("verify-audit")
}

func TestGardenPolicyRenamedStage(t *testing.T) {
	installTools(t)
	const stage = "release_review"
	g := freshGarden(t, "schema_version: \"1.0.0\"\nmaturity: maintained\nreview_policy:\n"+soloPolicy)
	recipe, err := os.ReadFile("../../.trellis/recipes/tier-3-heavy.recipe.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const renamed = ".trellis/tmp/renamed.yaml"
	g.file(renamed, strings.ReplaceAll(string(recipe), "expert_merge_gate", stage))
	g.build(renamed)
	g.work("verify_live_runtime")
	g.passCouncil()
	g.stage(stage)
	file, data := prHost(t, g.root)
	head := gitTest(t, g.root, "rev-parse", "HEAD")
	base := gitTest(t, g.root, "rev-parse", "origin/main")
	data = strings.Replace(data, `"baseRefOid":"`+head, `"baseRefOid":"`+base, 1)
	testFile(t, file, reviewers(data))
	g.cli("resume", "--pr", "42")
	g.stage(stage)
	const dir = ".trellis/runs/garden/"
	const state = dir + "phase-state.json"
	const audit = dir + "audit.jsonl"
	read := func(path string) string {
		data, err := os.ReadFile(filepath.Join(g.root, path))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := read(audit)
	g.cli("approve", "--stage", stage, "--approver", "alice", "--commit", head)
	approved, recorded := read(state), read(audit)
	for _, bad := range []string{"no-event", "wrong-time"} {
		if bad == "no-event" {
			g.file(audit, before)
		} else {
			checkpoint := g.state()
			sign := checkpoint.Approvals[stage]
			sign.ApprovedAt = "2001-01-01T00:00:00Z"
			checkpoint.Approvals[stage] = sign
			b, err := json.Marshal(checkpoint)
			if err != nil {
				t.Fatal(err)
			}
			g.file(state, string(b))
		}
		g.cli("resume", "--pr", "42")
		if g.state().Status != "WAITING_HITL" || g.next().Action != "inspect" {
			t.Errorf("%s allowed a conflicting %s decision", bad, stage)
		}
		g.file(audit, recorded)
		g.file(state, approved)
	}
	g.cli("resume", "--pr", "42")
	if g.state().Status != "COMPLETED" {
		t.Fatal(g.state().LastMessage)
	}
	g.cli("verify-audit")
}
