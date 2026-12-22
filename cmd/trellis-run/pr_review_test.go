package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/runner"
)

const prFixture = `{"data":{"repository":{
"nameWithOwner":"org/garden","defaultBranchRef":{"name":"main"},
"pullRequest":{"number":42,"state":"OPEN","isDraft":false,"baseRefName":"main","baseRefOid":"HEAD",
"headRefOid":"HEAD","reviewDecision":"APPROVED","mergeStateStatus":"CLEAN",
"author":{"login":"author"},
"commits":{"nodes":[{"commit":{"oid":"HEAD","statusCheckRollup":{"state":"SUCCESS"}}}]},
"latestOpinionatedReviews":{"pageInfo":{"hasNextPage":false},"nodes":[
{"state":"APPROVED","author":{"__typename":"User","login":"owner"},"commit":{"oid":"HEAD"}},
{"state":"APPROVED","author":{"__typename":"User","login":"security"},"commit":{"oid":"HEAD"}}
]}}}}}`

func prHost(t *testing.T, root string) (string, string) {
	t.Helper()
	gitTest(t, root, "remote", "add", "origin", "git@github.com:org/garden.git")
	bin := t.TempDir()
	gh := filepath.Join(bin, "gh")
	testFile(t, gh, `#!/bin/sh
set -eu
test "$1" = api && test "$2" = graphql
printf '%s\n' "$@" >> "$PR_FIXTURE.calls"
test -z "${PR_UNAVAILABLE:-}"
cat "$PR_FIXTURE"
`)
	if err := os.Chmod(gh, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TRELLIS_PR_CODEOWNER", "owner")
	t.Setenv("TRELLIS_PR_SECURITY_REVIEWER", "security")
	t.Setenv("PR_UNAVAILABLE", "")
	file := filepath.Join(bin, "response")
	t.Setenv("PR_FIXTURE", file)
	data := strings.ReplaceAll(prFixture, "HEAD", gitTest(t, root, "rev-parse", "HEAD"))
	testFile(t, file, data)
	return file, data
}

func TestTier3PROrder(t *testing.T) {
	for _, kind := range []string{"embedded", "vendored"} {
		t.Run(kind, func(t *testing.T) {
			root := seedRunnerWorkspace(t)
			if kind == "embedded" {
				if err := os.Rename(filepath.Join(root, ".trellis/recipes"), filepath.Join(root, ".trellis/unused")); err != nil {
					t.Fatal(err)
				}
			}
			seedReviewTarget(t, root)
			t.Setenv("TRELLIS_SLICE_HEAD", "")
			t.Setenv("TRELLIS_SLICE_BASE", strings.Repeat("1", 40))
			m := &mockExecutor{reviewer: fixtureReviewer(t, "PASS")}
			opts := runner.RunOptions{RepoDir: root, RunID: "order", RecipePath: "tier-3-heavy", Mode: runner.ModeExec, Executor: m}
			st, err := runner.Start(opts)
			if err != nil {
				t.Fatal(err)
			}
			for _, gate := range []string{"handoff_approval", "architecture_approval", "ticket:tr-0002"} {
				if m.outputs != 0 {
					t.Fatal("draft before clearance")
				}
				if _, err = runner.Approve(root, opts.RunID, gate, "fixture", ""); err != nil {
					t.Fatal(err)
				}
				st, err = runner.Resume(opts)
				if err != nil {
					t.Fatal(err)
				}
			}
			if m.outputs != 1 || !slices.Equal(st.CompletedStages[len(st.CompletedStages)-2:], []string{"full_review_council", "emit_release_pr"}) {
				t.Errorf("expected draft immediately after council, got %v, outputs=%d", st.CompletedStages, m.outputs)
			}
			n, err := runner.ComputeNextAction(root, opts.RunID)
			if err != nil || n.Action != "open_draft_pr" || n.StageID != "expert_merge_gate" || n.ApproveCommand != "" || !strings.Contains(n.ResumeCommand, "--pr") {
				t.Errorf("expected draft request, got %+v %v", n, err)
			}
			if _, err = runner.CompleteStage(root, opts.RunID, "expert_merge_gate", ""); err == nil {
				t.Fatal("generic completion substituted for PR review")
			}
			if _, err = runner.Approve(root, opts.RunID, "expert_merge_gate", "owner", ""); err == nil {
				t.Fatal("local approval substituted for PR review")
			}
			st, err = runner.Resume(opts)
			if err != nil || st.Status != runner.StatusWaitingHITL || m.outputs != 1 {
				t.Fatal("ordinary resume approved or republished the PR")
			}
			if !strings.Contains(n.Instructions, "regular PR") {
				t.Errorf("host needs a regular PR option when drafts are unavailable, got %s", n.Instructions)
			}
			// Link a regular PR directly. An unprotected branch has no aggregate
			// review decision, but still has individual reviews and CI.
			file, data := prHost(t, root)
			testFile(t, file, strings.Replace(data, `"reviewDecision":"APPROVED"`, `"reviewDecision":null`, 1))
			opts.PRNumber = 42
			st, err = runner.Resume(opts)
			if err != nil || st.Status != runner.StatusCompleted || st.PullRequest == nil || st.PullRequest.Number != 42 || m.outputs != 1 {
				t.Fatalf("regular PR with two current approvals and passing CI: %s %v", st.LastMessage, err)
			}
		})
	}
}

// Exercise the host loop in separate processes after an interactive council.
func TestTier3PRReview(t *testing.T) {
	root := t.TempDir()
	raw, err := os.ReadFile("../../.trellis/recipes/tier-3-heavy.recipe.yaml")
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(raw), `  - id: "emit_release_pr"`)
	if i < 0 || !strings.Contains(string(raw[i:]), "draft: true") || strings.Contains(string(raw[i:]), ".trellis/verdicts/") {
		t.Fatal("expected a draft with no private review attachments")
	}
	if !strings.Contains(string(raw[i:]), "allow_ready_fallback: true") {
		t.Error("the draft preference must allow a regular PR on GitHub Free")
	}
	steps := probeHeader + strings.Replace(probeGate(0, true), "echo executed", "true", 1) + probeReview + `      - skill: review-principles
        role: principles_reviewer_fast
` + string(raw[i:])
	testFile(t, filepath.Join(root, "study.yaml"), steps)
	for _, key := range []string{ticketA, ticketB} {
		testFile(t, filepath.Join(root, ".trellis/tickets", key+".json"), fmt.Sprintf(`{"id":%q,"spec_hash":"sha256:%s","decision_ids":["DEC-001"]}`, key, strings.Repeat("b", 64)))
	}
	seedReviewTarget(t, root)
	file, data := prHost(t, root)
	opts := runner.RunOptions{RepoDir: root, RunID: "pr", Mode: runner.ModeInteractive, RecipePath: "study.yaml", Executor: &mockExecutor{}, ExecuteGates: true}
	if _, err = runner.Start(opts); err != nil {
		t.Fatal(err)
	}
	if _, err = runner.Resume(opts); err != nil {
		t.Fatal(err)
	}
	if err = submitCouncil(t, opts, "PASS"); err != nil {
		t.Fatal(err)
	}
	if _, err = runner.Resume(opts); err != nil {
		t.Fatal(err)
	}
	if _, err = runner.CompleteStage(root, "pr", "expert_merge_gate", ""); err == nil {
		t.Fatal("interactive completion passed")
	}
	cli := filepath.Join(t.TempDir(), "trellis-run")
	if out, e := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", cli, ".").CombinedOutput(); e != nil {
		t.Fatalf("build: %v %s", e, out)
	}
	resume := func(n string) runner.PhaseState {
		t.Helper()
		cmd := exec.Command(cli, "resume", "--repo", root, "--run", "pr", "--pr", n)
		out, e := cmd.CombinedOutput()
		var st runner.PhaseState
		if e != nil || json.Unmarshal(out, &st) != nil {
			t.Fatalf("resume: %v %s", e, out)
		}
		return st
	}
	pending := func(n string) {
		t.Helper()
		st := resume(n)
		if st.Status != runner.StatusWaitingHITL || st.CurrentStageID != "expert_merge_gate" || len(st.Approvals) != 0 || st.LastMessage == "" {
			t.Fatalf("unsafe result %+v", st)
		}
	}
	t.Run("zero-number", func(t *testing.T) {
		cmd := exec.Command(cli, "resume", "--repo", root, "--run", "pr", "--pr", "0")
		if err := cmd.Run(); err == nil {
			t.Fatal("accepted invalid PR number")
		}
	})
	t.Run("unavailable", func(t *testing.T) { t.Setenv("PR_UNAVAILABLE", "1"); pending("42") })
	for _, tc := range []struct{ name, old, new string }{
		{"wrong-repository", "org/garden", "org/other"},
		{"wrong-number", `"number":42`, `"number":40`},
		{"wrong-base", `"baseRefName":"main"`, `"baseRefName":"other"`},
		{"closed", `"OPEN"`, `"CLOSED"`},
		{"merged", `"OPEN"`, `"MERGED"`},
		{"wrong-head", `"headRefOid":"HEAD"`, `"headRefOid":"old"`},
		{"missing-draft-flag", `"isDraft":false,`, ""},
		{"draft", `"isDraft":false`, `"isDraft":true`},
		{"changes-requested", `"reviewDecision":"APPROVED"`, `"reviewDecision":"CHANGES_REQUESTED"`},
		{"missing-review-decision", `"reviewDecision":"APPROVED",`, ""},
		{"review-required", `"reviewDecision":"APPROVED"`, `"reviewDecision":"REVIEW_REQUIRED"`},
		{"invalid-decision", `"reviewDecision":"APPROVED"`, `"reviewDecision":""`},
		{"blocked", `"mergeStateStatus":"CLEAN"`, `"mergeStateStatus":"BLOCKED"`},
		{"missing-CI", `"statusCheckRollup":{"state":"SUCCESS"}`, `"statusCheckRollup":null`},
		{"pending-CI", "SUCCESS", "PENDING"},
		{"failing-CI", "SUCCESS", "FAILURE"},
		{"stale-CI", `"oid":"HEAD"`, `"oid":"old"`},
		{"missing-security", `"login":"security"`, `"login":"other"`},
		{"missing-owner", `"login":"owner"`, `"login":"other"`},
		{"author-review", `"login":"author"`, `"login":"OWNER"`},
		{"bot", `"User"`, `"Bot"`},
		{"stale-review", `"commit":{"oid":"HEAD"}`, `"commit":{"oid":"old"}`},
		{"requested-changes", `"state":"APPROVED"`, `"state":"CHANGES_REQUESTED"`},
		{"unknown-page", `"hasNextPage":false`, `"unrelated":false`},
		{"duplicate-decision", `"reviewDecision":"APPROVED"`, `"reviewDecision":"CHANGES_REQUESTED","reviewDecision":"APPROVED"`},
		{"dismissed", `"state":"APPROVED"`, `"state":"DISMISSED"`},
		{"incomplete", `"hasNextPage":false`, `"hasNextPage":true`},
		{"graphql-error", `{"data":`, `{"errors":[{"message":"partial"}],"data":`},
		{"bad-response", `{"data":`, `{"bad"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patch := strings.Replace(prFixture, tc.old, tc.new, 1)
			if patch == prFixture {
				t.Fatal("fixture substitution failed")
			}
			testFile(t, file, strings.ReplaceAll(patch, "HEAD", gitTest(t, root, "rev-parse", "HEAD")))
			pending("42")
		})
	}
	t.Run("unprotected", func(t *testing.T) {
		unprotected := strings.Replace(prFixture, `"reviewDecision":"APPROVED"`, `"reviewDecision":null`, 1)
		for _, tc := range []struct{ name, old, new string }{
			{"missing-reviewer", `"login":"security"`, `"login":"other"`},
			{"stale-review", `"commit":{"oid":"HEAD"}`, `"commit":{"oid":"old"}`},
			{"blocking-review", `"state":"APPROVED"`, `"state":"CHANGES_REQUESTED"`},
			{"draft", `"isDraft":false`, `"isDraft":true`},
			{"missing-checks", `"statusCheckRollup":{"state":"SUCCESS"}`, `"statusCheckRollup":null`},
			{"failed-checks", "SUCCESS", "FAILURE"},
			{"different-head", `"headRefOid":"HEAD"`, `"headRefOid":"other"`},
			{"merge-conflict", `"mergeStateStatus":"CLEAN"`, `"mergeStateStatus":"DIRTY"`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				patch := strings.Replace(unprotected, tc.old, tc.new, 1)
				if patch == unprotected {
					t.Fatal("fixture substitution failed")
				}
				testFile(t, file, strings.ReplaceAll(patch, "HEAD", gitTest(t, root, "rev-parse", "HEAD")))
				pending("42")
			})
		}
	})
	testFile(t, file, data)
	n, err := runner.ComputeNextAction(root, "pr")
	if err != nil || n.Action != "check_pr_review" || !strings.Contains(n.ResumeCommand, "--pr 42") || n.ApproveCommand != "" {
		t.Fatalf("PR binding lost %v %+v", err, n)
	}
	t.Run("unrecognized-origin", func(t *testing.T) {
		gitTest(t, root, "remote", "set-url", "origin", "https://example.invalid/org/garden.git")
		t.Cleanup(func() { gitTest(t, root, "remote", "set-url", "origin", "https://github.com/org/garden.git") })
		pending("42")
	})
	t.Run("dirty-checkout", func(t *testing.T) {
		path := filepath.Join(root, "study.yaml")
		testFile(t, path, steps+"# changed\n")
		t.Cleanup(func() { testFile(t, path, steps) })
		pending("42")
	})
	t.Run("missing-role", func(t *testing.T) { t.Setenv("TRELLIS_PR_CODEOWNER", ""); pending("42") })
	t.Run("same-person", func(t *testing.T) { t.Setenv("TRELLIS_PR_CODEOWNER", "SECURITY"); pending("42") })
	testFile(t, file, strings.Replace(data, `"number":42`, `"number":99`, 1))
	pending("99")
	testFile(t, file, data)
	st := resume("42")
	if st.Status != runner.StatusCompleted || !slices.Contains(st.CompletedStages, "expert_merge_gate") {
		t.Fatalf("expected verified PR, got %+v", st)
	}
	t.Run("completed-is-not-a-new-check", func(t *testing.T) {
		cmd := exec.Command(cli, "resume", "--repo", root, "--run", "pr", "--pr", "99")
		if err := cmd.Run(); err == nil {
			t.Fatal("completed run claimed to have checked a different PR")
		}
	})
	if _, err = runner.VerifyAuditChain(root, "pr"); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(runner.RunDir(root, "pr"), "audit.jsonl"))
	if err != nil || strings.Count(string(log), "PR_REVIEW_VERIFIED") != 1 || !strings.Contains(string(log), "org/garden/pull/42") || !strings.Contains(string(log), "security") {
		t.Fatalf("missing PR decision %v", err)
	}
	calls, err := os.ReadFile(file + ".calls")
	if err != nil || !strings.Contains(string(calls), "latestOpinionatedReviews") || strings.Contains(string(calls), "mutation") {
		t.Fatal("expected read-only review query")
	}
}
