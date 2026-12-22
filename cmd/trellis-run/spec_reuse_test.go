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

func TestTier3SpecReuse(t *testing.T) {
	const spec = "# Settlement\n\n## ADR\nRetain one credit per position.\n"
	const path = "docs/specs/market.md"
	for _, name := range []string{"prepared", "vendored", "fresh", "headless", "no-draft", "no-hash", "missing-file", "wrong-hash", "empty-file", "directory", "outside", "late-file", "edited-before-approval", "edited-after-approval", "changed-path", "edited-at-architecture", "tier-2"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			recipe := "tier-3-heavy"
			if name == "tier-2" {
				recipe = "tier-2-standard"
			}
			if name == "vendored" {
				file := ".trellis/recipes/tier-3-heavy.recipe.yaml"
				data, err := os.ReadFile(filepath.Join("../..", file))
				if err != nil {
					t.Fatal(err)
				}
				testFile(t, filepath.Join(root, file), string(data))
				recipe = file
			}
			body := spec
			if name == "empty-file" {
				body = ""
			}
			sp := path
			if name == "outside" {
				sp = filepath.Join(t.TempDir(), "external.md")
				testFile(t, sp, body)
			}
			hash := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))
			if name == "no-hash" {
				hash = ""
			}
			if name == "wrong-hash" {
				hash = "sha256:" + strings.Repeat("0", 64)
			}
			if name == "directory" {
				sp = "docs/specs"
			}
			if name != "missing-file" && name != "no-draft" && name != "late-file" {
				testFile(t, filepath.Join(root, path), body)
			}
			handoff := filepath.Join(root, ".trellis/handoffs/handoff.yaml")
			input := fmt.Sprintf("handoff_id: HND-2026-0008\nhandoff_contract:\n  next_recipe: %q\n", recipe)
			if name != "no-draft" {
				input += fmt.Sprintf("specification:\n  spec_path: %q\n  spec_hash: %q\n", sp, hash)
			}
			testFile(t, handoff, input)
			m := &mockExecutor{}
			opts := runner.RunOptions{RepoDir: root, RunID: "reuse", Mode: runner.ModeInteractive, Fresh: name == "fresh", Executor: m}
			if name == "headless" {
				opts.Mode = runner.ModeExec
			}
			st, err := runner.Start(opts)
			if err != nil {
				t.Fatal(err)
			}
			resume := func() runner.PhaseState {
				t.Helper()
				s, e := runner.Resume(runner.RunOptions{RepoDir: root, RunID: opts.RunID, Executor: m})
				if e != nil {
					t.Fatal(e)
				}
				return s
			}
			expect := func(id, action string) {
				t.Helper()
				n, e := runner.ComputeNextAction(root, opts.RunID)
				if e != nil || n.StageID != id || n.Action != action {
					t.Fatalf("expected %s at %s, got %+v %v", action, id, n, e)
				}
			}
			approve := func(id string) {
				t.Helper()
				if _, e := runner.Approve(root, opts.RunID, id, "fixture-only", ""); e != nil {
					t.Fatal(e)
				}
			}
			if name == "tier-2" {
				expect("spec_approval_gate", "human_approval")
				return
			}
			if name == "fresh" {
				expect("intake", "run_skill")
				if _, err = runner.CompleteStage(root, opts.RunID, "intake", "fixture"); err != nil {
					t.Fatal(err)
				}
				st = resume()
			}
			if st.CurrentStageID != "handoff_approval" || len(st.Approvals) != 0 || st.StageCompletions["spec_and_adr"] != "" {
				t.Fatalf("premature advancement %+v", st)
			}
			expect("handoff_approval", "human_approval")
			if _, e := runner.CompleteStage(root, opts.RunID, "handoff_approval", ""); e == nil {
				t.Fatal("ordinary completion granted handoff approval")
			}
			if name == "edited-before-approval" {
				testFile(t, filepath.Join(root, path), "changed")
				if _, e := runner.Approve(root, opts.RunID, "handoff_approval", "fixture-only", ""); e == nil {
					t.Fatal("accepted edited draft")
				}
				expect("handoff_approval", "inspect")
				return
			}
			approve("handoff_approval")
			switch name {
			case "edited-after-approval":
				testFile(t, filepath.Join(root, path), "changed")
			case "changed-path":
				testFile(t, filepath.Join(root, "copy.md"), body)
				testFile(t, handoff, strings.Replace(input, path, "copy.md", 1))
			case "late-file":
				testFile(t, filepath.Join(root, path), body)
			}
			st = resume()
			switch name {
			case "edited-after-approval", "changed-path":
				if st.Status != "WAITING_HITL" || st.StageCompletions["spec_and_adr"] != "" {
					t.Fatal("accepted changed input")
				}
				expect("handoff_approval", "inspect")
				return
			case "headless":
				if !strings.Contains(strings.Join(m.skillCalls, ","), "draft-spec:") {
					t.Fatal("headless draft was skipped")
				}
				return
			case "prepared", "vendored", "edited-at-architecture":
			default:
				expect("spec_and_adr", "run_skill")
				return
			}
			expect("architecture_approval", "human_approval")
			if name == "edited-at-architecture" {
				testFile(t, filepath.Join(root, path), "changed")
				if _, e := runner.Approve(root, opts.RunID, "architecture_approval", "fixture-only", ""); e == nil {
					t.Fatal("accepted changed spec at architecture approval")
				}
				expect("architecture_approval", "inspect")
				return
			}
			if _, e := runner.CompleteStage(root, opts.RunID, "architecture_approval", ""); e == nil {
				t.Fatal("ordinary completion granted architecture approval")
			}
			st = resume()
			if len(st.Approvals) != 1 || st.Approvals["handoff_approval"].Approver == "" || st.FrozenSpecHash != hash || st.StageCompletions["spec_and_adr"] == "" || strings.Join(st.CompletedStages, ",") != "intake,handoff_approval,spec_and_adr" {
				t.Fatalf("wrong approval, hash or completion %+v", st)
			}
			expect("architecture_approval", "human_approval")
			raw, e := os.ReadFile(filepath.Join(root, ".trellis/runs/reuse/audit.jsonl"))
			if e != nil {
				t.Fatal(e)
			}
			count := 0
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				var entry runner.AuditEntry
				if e = json.Unmarshal([]byte(line), &entry); e != nil {
					t.Fatal(e)
				}
				if entry.StageID == "spec_and_adr" && entry.Event == "PRE_EXISTING_ARTIFACT" {
					count++
				}
				if entry.StageID == "spec_and_adr" && entry.Event == "INTERACTIVE_WAIT" {
					t.Fatal("a second draft was requested")
				}
			}
			if _, e = runner.VerifyAuditChain(root, opts.RunID); e != nil || count != 1 {
				t.Fatalf("reuse audit entries %d, err %v", count, e)
			}
			approve("architecture_approval")
			st = resume()
			if len(st.Approvals) != 2 || m.gateCalls != 0 {
				t.Fatal("unexpected approval or gate execution")
			}
			expect("slice_graph", "run_skill")
		})
	}
}
