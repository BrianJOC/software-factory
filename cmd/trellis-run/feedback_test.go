package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func (g gardenCLI) council() {
	g.t.Helper()
	g.passCouncil()
	g.stage("expert_merge_gate")
}

func (g gardenCLI) reviewed() {
	g.build("tier-3-heavy")
	g.work("verify_live_runtime")
	g.council()
}

func TestGardenFeedback(t *testing.T) {
	installTools(t)
	g := freshGarden(t)
	g.reviewed()
	file, data := prHost(t, g.root)
	old := gitTest(t, g.root, "rev-parse", "HEAD")
	testFile(t, file, strings.Replace(data, `"isDraft":false`, `"isDraft":true`, 1))
	g.cli("resume", "--pr", "42")
	if ref := g.state().PullRequest; ref == nil || ref.Head != old {
		t.Fatal("PR not linked")
	}
	g.change("review correction")
	head := gitTest(t, g.root, "rev-parse", "HEAD")
	if n := g.next(); n.Action != "inspect" || n.ResumeCommand != "" {
		t.Fatal("implicit recovery", n)
	}
	reject := func(pr, sha string) {
		t.Helper()
		g.cmd(1, "trellis-run", "resume", "--run", "garden", "--pr", pr, "--reverify", sha)
		g.stage("expert_merge_gate")
	}
	reject("42", head)
	testFile(t, file, strings.ReplaceAll(data, old, head))
	reject("41", head)
	reject("42", old)
	g.file("check.py", "dirty")
	reject("42", head)
	g.file("check.py", "# review correction\n")
	g.file(handRel, gardenHandoff+"\n")
	reject("42", head)
	g.file(handRel, gardenHandoff)
	g.cli("resume", "--pr", "42", "--reverify", head)
	n := g.next()
	if len(n.WorkItems) != 1 || n.WorkItems[0].StepID != "build" || n.WorkItems[0].Attempt != 2 || g.state().TicketStates["tr-demo01"] == "closed" {
		t.Fatal("missing fresh build", n)
	}
	g.work("build")
	g.work("verify_live_runtime")
	if g.state().Reviews["full_review_council"].Cycle != 2 {
		t.Fatal("stale review")
	}
	g.council()
	if g.next().Action != "check_pr_review" || g.state().PullRequest.Number != 42 {
		t.Fatal("PR not reused")
	}
	g.cli("resume", "--pr", "42")
	if g.state().Status != "COMPLETED" {
		t.Fatal(g.state().LastMessage)
	}
	g.cli("verify-audit")
}

func TestGardenFeedbackRevisions(t *testing.T) {
	installTools(t)
	for _, name := range []string{"linked", "graft", "twice", "stale-slice"} {
		t.Run(name, func(t *testing.T) {
			g := freshGarden(t)
			old := gitTest(t, g.root, "rev-parse", "HEAD")
			dir := filepath.Join(t.TempDir(), "slice")
			gitTest(t, g.root, "worktree", "add", "--detach", dir, "HEAD")
			if name == "linked" {
				g.start("tier-3-heavy")
				g.approve("handoff_approval")
				g.approve("architecture_approval")
				g.complete("slice_graph")
				g.workIn("build", dir)
				g.workIn("verify_live_runtime", dir)
				g.council()
			} else {
				g.reviewed()
			}
			file, data := prHost(t, g.root)
			testFile(t, file, strings.Replace(data, `"isDraft":false`, `"isDraft":true`, 1))
			g.cli("resume", "--pr", "42")
			if name == "graft" {
				gitTest(t, g.root, "checkout", "--detach", "origin/main")
			}
			g.change("new feedback")
			head := gitTest(t, g.root, "rev-parse", "HEAD")
			if name == "linked" {
				if g.next().Action != "inspect" {
					t.Error("implicit rewind offered")
				}
				g.cli("resume")
				g.stage("expert_merge_gate")
			}
			testFile(t, file, strings.ReplaceAll(data, old, head))
			if name == "graft" {
				gitTest(t, g.root, "replace", "--graft", head, old)
				g.cmd(1, "trellis-run", "resume", "--run", "garden", "--pr", "42", "--reverify", head)
				return
			}
			g.cli("resume", "--pr", "42", "--reverify", head)
			if name == "stale-slice" {
				g.workIn("build", dir)
				if n := g.next(); len(n.WorkItems) > 0 && n.WorkItems[0].StepID == "verify_live_runtime" {
					t.Fatal("accepted a slice at the previous revision")
				}
				return
			}
			g.work("build")
			g.work("verify_live_runtime")
			g.council()
			if name == "twice" {
				g.change("second revision before next poll")
				head = gitTest(t, g.root, "rev-parse", "HEAD")
				testFile(t, file, strings.ReplaceAll(data, old, head))
				g.cli("resume", "--pr", "42", "--reverify", head)
				g.work("build")
				g.work("verify_live_runtime")
				g.council()
			}
			g.cli("resume", "--pr", "42")
			if g.state().Status != "COMPLETED" || g.state().PullRequest.Head != head {
				t.Fatal(g.state().LastMessage)
			}
			g.cli("verify-audit")
		})
	}
}
