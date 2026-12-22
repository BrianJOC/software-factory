package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/runner"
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

func TestGardenFeedbackRecoveryGuide(t *testing.T) {
	usage, err := os.ReadFile("../../docs/USAGE.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(usage), "### Address feedback on the linked PR\n")
	guide, _, _ := strings.Cut(rest, "\n### ")
	const reverify = `trellis-run resume --run market-settlement --pr 42 --reverify "$(git rev-parse HEAD)"`
	const start = "trellis-run start --run-id market-settlement-retry --recipe tier-3-heavy"
	const link = "trellis-run resume --run market-settlement-retry --pr 42"
	for _, command := range []string{reverify, "trellis-run next --run market-settlement", start, "trellis-run next --run market-settlement-retry", link} {
		if !strings.Contains(guide, "\n"+command+"\n") {
			t.Fatalf("missing runnable feedback example %q", command)
		}
	}

	installTools(t)
	for _, tc := range []struct{ name, reason string }{
		{"descendant", ""},
		{"amended", "expected the exact clean descendant"},
		{"replaced-checkout", "receipt differs from the physical checkout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, file, data := policyGarden(t, soloPolicy)
			old := gitTest(t, g.root, "rev-parse", "HEAD")
			g.checkPR(file, data, false)
			g.cli("approve", "--stage", "expert_merge_gate", "--approver", "alice", "--commit", old)
			const state = ".trellis/runs/garden/phase-state.json"
			const audit = ".trellis/runs/garden/audit.jsonl"
			before, history := g.readFile(state), g.readFile(audit)
			if tc.name == "amended" {
				g.file("check.py", "# correction\n")
				gitTest(t, g.root, "commit", "--amend", "-qam", "correction")
			} else {
				g.change("correction")
			}
			if tc.name == "replaced-checkout" {
				g.file(".git/replacement", g.readFile(".git/HEAD"))
				if err := os.Rename(filepath.Join(g.root, ".git/replacement"), filepath.Join(g.root, ".git/HEAD")); err != nil {
					t.Fatal(err)
				}
			}
			head := gitTest(t, g.root, "rev-parse", "HEAD")
			testFile(t, file, strings.ReplaceAll(data, old, head))
			// Supply the fixture ID and Git's actual result without passing Markdown to a shell.
			command := strings.NewReplacer("market-settlement", "garden", `"$(git rev-parse HEAD)"`, head).Replace(reverify)
			args := strings.Fields(command)[1:]
			wantHead := head
			if tc.reason != "" {
				out := g.cmd(1, "trellis-run", args...)
				n := g.next()
				if !strings.Contains(out, tc.reason) || n.Action != "inspect" || n.ResumeCommand != "" || n.ApproveCommand != "" {
					t.Fatalf("expected inspection for %q, got %s, %s", tc.reason, n.Action, out)
				}
				t.Logf("%s, next %s", tc.reason, n.Action)
				restartFeedbackRun(g, start, link, head)
				wantHead = old
				if g.readFile(state) != before || g.readFile(audit) != history {
					t.Fatal("blocked run's checkpoint or audit changed")
				}
			} else {
				g.cmd(0, "trellis-run", args...)
				checkFeedbackRetry(g, old, head)
			}
			if ref := g.state().PullRequest; ref == nil || ref.Number != 42 || ref.Head != wantHead || strings.Count(g.readFile(audit), `"event":"PR_LINKED"`) != 1 {
				t.Fatal("expected one link to PR 42 at", wantHead)
			}
			g.cli("verify-audit")
		})
	}
}

func (g gardenCLI) readFile(path string) string {
	g.t.Helper()
	raw, err := os.ReadFile(filepath.Join(g.root, path))
	if err != nil {
		g.t.Fatal(err)
	}
	return string(raw)
}

func checkFeedbackRetry(g gardenCLI, old, head string) {
	t := g.t
	t.Helper()
	n := g.next()
	if n.Action != "run_ready_frontier" || len(n.WorkItems) != 1 || n.WorkItems[0].Attempt != 2 {
		t.Fatal("expected a fresh attempt", n)
	}
	g.work("build")
	w := oneWork(t, g.root, "garden")
	g.runtimeResult(w, "", old, "old revision")
	if out := g.cmd(1, "trellis-run", strings.Fields(w.CompleteCommand)[1:]...); !strings.Contains(out, "stale behavioral observation") {
		t.Fatal(out)
	}
	g.work("verify_live_runtime")
	g.council()
	if g.next().Action != "check_pr_review" {
		t.Fatal("expected the linked PR after fresh review")
	}
	g.cli("resume", "--pr", "42")
	if n := g.next(); n.Action != "human_approval" || !strings.Contains(n.ApproveCommand, head) {
		t.Fatal("missing fresh sign-off", n)
	}
	t.Log("run_ready_frontier, fresh G3 and council, check_pr_review on PR 42, new sign-off required")
}

func restartFeedbackRun(g gardenCLI, start, link, head string) {
	t := g.t
	t.Helper()
	const id = "market-settlement-retry"
	next := func() runner.NextAction {
		t.Helper()
		var n runner.NextAction
		if err := json.Unmarshal([]byte(g.cmd(0, "trellis-run", "next", "--run", id)), &n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	var st runner.PhaseState
	if err := json.Unmarshal([]byte(g.cmd(0, "trellis-run", strings.Fields(start)[1:]...)), &st); err != nil ||
		st.RunID != id || st.CurrentStageID != "handoff_approval" || len(st.Approvals) != 0 || st.PullRequest != nil {
		t.Fatal("expected fresh handoff approval", err, st)
	}
	for _, stage := range []string{"handoff_approval", "architecture_approval"} {
		g.cmd(0, "trellis-run", "approve", "--run", id, "--stage", stage, "--approver", "fixture")
		g.cmd(0, "trellis-run", "resume", "--run", id)
	}
	g.cmd(0, "trellis-run", "complete-stage", "--run", id, "--stage", "slice_graph")
	for _, step := range []string{"build", "verify_live_runtime"} {
		if err := json.Unmarshal([]byte(g.cmd(0, "trellis-run", "resume", "--run", id)), &st); err != nil {
			t.Fatal(err)
		}
		w := oneWork(t, g.root, id)
		if w.StepID != step || w.Attempt != 1 {
			t.Fatal("expected fresh work", w)
		}
		if step == "build" {
			writeResult(t, g.root, st, w, "")
		} else {
			g.observedResult(st, w, "", head, gitTest(t, g.root, "show", "HEAD:check.py"))
		}
		g.cmd(0, "trellis-run", strings.Fields(w.CompleteCommand)[1:]...)
	}
	g.cmd(0, "trellis-run", "resume", "--run", id)
	n := next()
	if len(n.ReviewRequests) != 3 {
		t.Fatal("missing fresh council", n)
	}
	for _, req := range n.ReviewRequests {
		raw, err := json.Marshal(makeVerdict(t, filepath.Join(g.root, req.PacketPath), req.Skill, "PASS"))
		if err != nil {
			t.Fatal(err)
		}
		g.file(req.VerdictPath, string(raw))
	}
	g.cmd(0, "trellis-run", strings.Fields(n.CompleteCommand)[1:]...)
	g.cmd(0, "trellis-run", "resume", "--run", id)
	if n := next(); n.Action != "open_draft_pr" {
		t.Fatal("expected the first PR prompt for the new run", n)
	}
	var linked runner.PhaseState
	if err := json.Unmarshal([]byte(g.cmd(0, "trellis-run", strings.Fields(link)[1:]...)), &linked); err != nil ||
		linked.PullRequest == nil || linked.PullRequest.Number != 42 || linked.PullRequest.Head != head || linked.Solo == nil {
		t.Fatal("expected PR 42 awaiting new sign-off", err, linked)
	}
	g.cmd(0, "trellis-run", "verify-audit", "--run", id)
	t.Log("new run linked PR 42, new sign-off required")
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
	w := g.next().WorkItems[0]
	for _, bad := range [][2]string{{old, "old revision"}, {"", "missing revision"}, {head, ""}} {
		g.runtimeResult(w, "", bad[0], bad[1])
		g.cmd(1, "trellis-run", "complete-stage", "--run", "garden", "--stage", "implement_slices", "--ticket", w.TicketID, "--step", w.StepID, "--attempt", "2")
	}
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
				state := ".trellis/runs/garden/phase-state.json"
				raw, err := os.ReadFile(filepath.Join(g.root, state))
				if err != nil {
					t.Fatal(err)
				}
				checkpoint := g.state()
				checkpoint.FeedbackHead = old
				changed, err := json.Marshal(checkpoint)
				if err != nil {
					t.Fatal(err)
				}
				g.file(state, string(changed))
				g.cmd(1, "trellis-run", "resume", "--run", "garden", "--pr", "42", "--reverify", head)
				g.file(state, string(raw))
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

func (g gardenCLI) runtimeResult(w runner.WorkItem, dir, head, observation string) {
	g.observedResult(g.state(), w, dir, head, observation)
}
func (g gardenCLI) observedResult(st runner.PhaseState, w runner.WorkItem, dir, head, observation string) {
	r := runner.StepResult{RunID: st.RunID, StageID: st.CurrentStageID, StepID: w.StepID, TicketID: w.TicketID, Attempt: w.Attempt, Status: "VERIFIED", SpecHash: w.SpecHash, Worktree: dir}
	proof := map[string]any{"run_id": r.RunID, "ticket_id": r.TicketID, "stage_id": r.StageID, "step_id": r.StepID, "attempt": r.Attempt, "spec_hash": r.SpecHash, "gate_id": "G3_behavioral_evidence", "status": "VERIFIED", "observation": observation}
	if head != "" {
		proof["commit_sha"] = head
	}
	raw, err := json.Marshal(proof)
	if err != nil {
		g.t.Fatal(err)
	}
	path := w.EvidencePath + ".g3"
	g.file(path, string(raw))
	r.Artifacts = []runner.Artifact{{Path: path, SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(raw))}}
	raw, err = json.Marshal(r)
	if err != nil {
		g.t.Fatal(err)
	}
	g.file(w.EvidencePath, string(raw))
}

func TestGardenFeedbackScopes(t *testing.T) {
	installTools(t)
	for _, extra := range []bool{false, true} {
		t.Run(fmt.Sprintf("outside-scope-%v", extra), func(t *testing.T) {
			g := freshGarden(t)
			g.file(handRel, strings.Replace(gardenHandoff, `- "check.py"`, "- \"check.py\"\n      - \"b.py\"", 1))
			second := strings.NewReplacer("tr-demo01", "tr-demo02", "check.py", "b.py", "dependencies: []", "dependencies:\n  - target_id: tr-demo01\n    type: blocks").Replace(gardenTicket)
			g.file(".trellis/tickets/tr-demo02.md", second)
			a := gitTest(t, g.root, "rev-parse", "HEAD")
			ad := filepath.Join(t.TempDir(), "original-a")
			gitTest(t, g.root, "worktree", "add", "--detach", ad, a)
			g.file("b.py", "# second feature\n")
			gitTest(t, g.root, "add", "b.py")
			gitTest(t, g.root, "commit", "-qm", "second")
			b := gitTest(t, g.root, "rev-parse", "HEAD")
			bd := filepath.Join(t.TempDir(), "second")
			gitTest(t, g.root, "worktree", "add", "--detach", bd, b)
			g.start("tier-3-heavy")
			g.approve("handoff_approval")
			g.approve("architecture_approval")
			g.complete("slice_graph")
			slice := func(dir, base string) {
				t.Helper()
				t.Setenv("TRELLIS_SLICE_BASE", base)
				g.workIn("build", dir)
				g.workIn("verify_live_runtime", dir)
			}
			council := func() {
				t.Helper()
				n := g.next()
				if len(n.ReviewRequests) != 6 {
					t.Fatal(g.state().LastMessage)
				}
				for _, r := range n.ReviewRequests {
					v := makeVerdict(t, filepath.Join(g.root, r.PacketPath), r.Skill, "PASS")
					raw, err := json.Marshal(v)
					if err != nil {
						t.Fatal(err)
					}
					g.file(r.VerdictPath, string(raw))
				}
				g.complete(n.StageID)
				g.stage("expert_merge_gate")
			}
			slice(ad, "origin/main")
			slice(bd, a)
			council()
			file, data := prHost(t, g.root)
			testFile(t, file, strings.Replace(data, `"isDraft":false`, `"isDraft":true`, 1))
			g.cli("resume", "--pr", "42")
			if extra {
				g.file("unrelated.py", "# outside both scopes\n")
				gitTest(t, g.root, "add", "unrelated.py")
				gitTest(t, g.root, "commit", "-qm", "out of scope")
			}
			base := gitTest(t, g.root, "rev-parse", "HEAD")
			g.change("only a")
			head := gitTest(t, g.root, "rev-parse", "HEAD")
			testFile(t, file, strings.ReplaceAll(data, b, head))
			g.cli("resume", "--pr", "42", "--reverify", head)
			slice("", base)
			slice(bd, a)
			if extra {
				if len(g.next().ReviewRequests) != 0 || !strings.Contains(g.state().LastMessage, "scope") {
					t.Fatal("uncovered correction admitted", g.state().LastMessage)
				}
				return
			}
			council()
			g.cli("resume", "--pr", "42")
			if g.state().Status != "COMPLETED" {
				t.Fatal(g.state().LastMessage)
			}
		})
	}
}

func TestGardenFeedbackDamagedState(t *testing.T) {
	installTools(t)
	g := freshGarden(t)
	g.reviewed()
	file, data := prHost(t, g.root)
	old := gitTest(t, g.root, "rev-parse", "HEAD")
	testFile(t, file, strings.Replace(data, `"isDraft":false`, `"isDraft":true`, 1))
	g.cli("resume", "--pr", "42")
	g.change("first edit")
	middle := gitTest(t, g.root, "rev-parse", "HEAD")
	g.change("second edit")
	head := gitTest(t, g.root, "rev-parse", "HEAD")
	testFile(t, file, strings.ReplaceAll(data, old, head))
	g.cli("resume", "--pr", "42", "--reverify", head)
	g.work("build")
	g.work("verify_live_runtime")
	g.council()
	const path = ".trellis/runs/garden/phase-state.json"
	raw, err := os.ReadFile(filepath.Join(g.root, path))
	if err != nil {
		t.Fatal(err)
	}
	for _, damage := range []string{"missing-link", "different-pr", "different-base", "missing-range", "partial-range"} {
		st := g.state()
		switch damage {
		case "missing-link":
			st.PullRequest = nil
		case "different-pr":
			st.PullRequest.Number++
		case "different-base":
			st.PullRequest.Base = "other"
		case "missing-range":
			st.FeedbackHead = ""
			st.FeedbackBase = ""
		case "partial-range":
			st.FeedbackBase = middle
		}
		changed, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		g.file(path, string(changed))
		if n := g.next(); n.Action != "inspect" || n.ResumeCommand != "" {
			t.Errorf("%s offered %s", damage, n.Action)
		}
		g.file(path, string(raw))
	}
	g.cli("resume", "--pr", "42")
	if g.state().Status != "COMPLETED" {
		t.Fatal(g.state().LastMessage)
	}
}

func TestGardenFeedbackOriginCase(t *testing.T) {
	installTools(t)
	g := freshGarden(t)
	g.reviewed()
	file, data := prHost(t, g.root)
	old := gitTest(t, g.root, "rev-parse", "HEAD")
	testFile(t, file, strings.Replace(data, `"isDraft":false`, `"isDraft":true`, 1))
	g.cli("resume", "--pr", "42")
	gitTest(t, g.root, "remote", "set-url", "origin", "git@github.com:Org/Garden.git")
	g.change("same repository after feedback")
	head := gitTest(t, g.root, "rev-parse", "HEAD")
	testFile(t, file, strings.ReplaceAll(data, old, head))
	g.cli("resume", "--pr", "42", "--reverify", head)
	g.work("build")
	g.work("verify_live_runtime")
	g.council()
	g.cli("resume", "--pr", "42")
	if g.state().Status != "COMPLETED" || g.state().PullRequest.Repository != "org/garden" {
		t.Fatal(g.state().LastMessage)
	}
	g.cli("verify-audit")
}

func losePRFields(t *testing.T, root string, st runner.PhaseState) {
	t.Helper()
	st.PullRequest, st.FeedbackBase, st.FeedbackHead = nil, "", ""
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	testFile(t, filepath.Join(root, ".trellis/runs", st.RunID, "phase-state.json"), string(data))
}

func TestGardenFeedbackLostCheckpoint(t *testing.T) {
	installTools(t)
	g := freshGarden(t)
	g.reviewed()
	file, data := prHost(t, g.root)
	old := gitTest(t, g.root, "rev-parse", "HEAD")
	testFile(t, file, strings.Replace(data, `"isDraft":false`, `"isDraft":true`, 1))
	g.cli("resume", "--pr", "42")
	g.change("feedback correction")
	head := gitTest(t, g.root, "rev-parse", "HEAD")
	testFile(t, file, strings.ReplaceAll(data, old, head))
	g.cli("resume", "--pr", "42", "--reverify", head)
	if g.next().Action != "run_ready_frontier" {
		t.Fatal("expected fresh work on feedback")
	}
	losePRFields(t, g.root, g.state())
	if n := g.next(); n.Action != "inspect" || len(n.WorkItems) != 0 {
		t.Fatalf("issued %s after checkpoint lost the PR link", n.Action)
	}
	g.cli("verify-audit")
}

// The shipped safe output is a no-op. Count real callback invocations at the
// executor boundary so a publishing implementation cannot be called twice.
func TestFeedbackExecWriter(t *testing.T) {
	t.Run("normal", func(t *testing.T) { checkFeedbackWriter(t, false) })
	t.Run("lost-link", func(t *testing.T) { checkFeedbackWriter(t, true) })
}

func checkFeedbackWriter(t *testing.T, damaged bool) {
	root := seedRunnerWorkspace(t)
	recipe := filepath.Join(root, ".trellis/recipes/tier-3-heavy.recipe.yaml")
	raw, err := os.ReadFile(recipe)
	if err != nil {
		t.Fatal(err)
	}
	testFile(t, recipe, strings.ReplaceAll(string(raw), "emit_release_pr", "publish_revision"))
	seedReviewTarget(t, root)
	t.Setenv("TRELLIS_SLICE_HEAD", "")
	t.Setenv("TRELLIS_SLICE_BASE", strings.Repeat("1", 40))
	m := &mockExecutor{reviewer: fixtureReviewer(t, "PASS")}
	opts := runner.RunOptions{RepoDir: root, RunID: "writer", RecipePath: "tier-3-heavy", Mode: runner.ModeExec, Executor: m}
	st, err := runner.Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	resume := func() {
		t.Helper()
		st, err = runner.Resume(opts)
		if err != nil {
			t.Fatal(err, st.LastMessage)
		}
	}
	approve := func(gate string) {
		t.Helper()
		if _, err = runner.Approve(root, opts.RunID, gate, "fixture", ""); err != nil {
			t.Fatal(err, st.LastMessage)
		}
		resume()
	}
	for _, s := range []string{"handoff_approval", "architecture_approval", "ticket:tr-0002"} {
		approve(s)
	}
	if m.outputs != 1 || st.CurrentStageID != "expert_merge_gate" {
		t.Fatal(m.outputs, st.LastMessage)
	}
	file, data := prHost(t, root)
	old := gitTest(t, root, "rev-parse", "HEAD")
	testFile(t, file, strings.Replace(data, `"isDraft":false`, `"isDraft":true`, 1))
	opts.PRNumber = 42
	resume()
	gitTest(t, root, "commit", "--allow-empty", "-qm", "feedback")
	opts.Reverify = gitTest(t, root, "rev-parse", "HEAD")
	testFile(t, file, strings.ReplaceAll(data, old, opts.Reverify))
	resume()
	opts.PRNumber = 0
	opts.Reverify = ""
	if damaged {
		st, err = runner.Approve(root, opts.RunID, "ticket:tr-0002", "fixture", "")
		if err != nil {
			t.Fatal(err)
		}
		losePRFields(t, root, st)
		st, err = runner.Resume(opts)
		if err != nil || !strings.Contains(st.LastMessage, "differs from audit history") || m.outputs != 1 {
			t.Fatalf("writer calls %d, err %v, %s", m.outputs, err, st.LastMessage)
		}
		return
	}
	approve("ticket:tr-0002")
	if st.CurrentStageID != "expert_merge_gate" || m.outputs != 1 {
		t.Fatalf("writer calls %d, %s", m.outputs, st.LastMessage)
	}
}
