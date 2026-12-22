package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (g gardenCLI) direct() {
	g.t.Helper()
	if err := os.Rename(filepath.Join(g.root, ticketRel), filepath.Join(g.root, ".trellis/tickets/active.md")); err != nil {
		g.t.Fatal(err)
	}
	g.start("tier-1-direct")
	if g.state().CurrentStageID == "intake_check" {
		g.complete("intake_check")
	}
	g.complete("implement")
}
func (g gardenCLI) infra() {
	g.start("infra-change")
	g.approve("handoff_approval")
	if g.state().CurrentStageID == "spec_and_adr" {
		g.complete("spec_and_adr")
	}
	g.approve("architecture_approval")
	g.complete("slice_graph")
	g.work("build")
}
func (g gardenCLI) passCouncil() {
	g.t.Helper()
	n := g.next()
	if len(n.ReviewRequests) != 3 {
		g.t.Fatal("review requests", g.state().LastMessage)
	}
	for _, r := range n.ReviewRequests {
		v := makeVerdict(g.t, filepath.Join(g.root, r.PacketPath), r.Skill, "PASS")
		raw, err := json.Marshal(v)
		if err != nil {
			g.t.Fatal(err)
		}
		g.file(r.VerdictPath, string(raw))
	}
	g.complete(n.StageID)
}

func TestGardenDirectBase(t *testing.T) {
	installTools(t)
	for _, name := range []string{"default", "master", "stacked", "annotated-tag", "shell-ref"} {
		t.Run(name, func(t *testing.T) {
			g := freshGarden(t)
			want := gitTest(t, g.root, "rev-parse", "origin/main")
			switch name {
			case "master":
				gitTest(t, g.root, "update-ref", "refs/remotes/origin/master", want)
				gitTest(t, g.root, "update-ref", "-d", "refs/remotes/origin/main")
				t.Setenv("TRELLIS_SLICE_BASE", "origin/master")
			case "stacked", "annotated-tag", "shell-ref":
				want = gitTest(t, g.root, "rev-parse", "HEAD")
				ref := "origin/stack"
				if name == "shell-ref" {
					ref = "origin/stack;$(echo)"
				}
				if name == "annotated-tag" {
					ref = "stack-tag"
					gitTest(t, g.root, "tag", "-a", ref, "-m", "stack base")
				} else {
					gitTest(t, g.root, "update-ref", "refs/remotes/"+ref, want)
				}
				g.change("stacked change")
				t.Setenv("TRELLIS_SLICE_BASE", ref)
			}
			g.direct()
			g.stage("principles_review")
			n := g.next()
			t.Logf("selected %s, next %s %s", want, n.Action, n.StageID)
			if n.Action != "run_skill" {
				t.Fatal(n.Instructions)
			}
			for _, gate := range []string{"provenance", "diff-integrity", "blast-radius"} {
				raw, err := os.ReadFile(filepath.Join(g.root, ".trellis/tmp", gate+".receipt.json"))
				if err != nil {
					t.Fatal(err)
				}
				var receipt struct {
					Base string `json:"base_sha"`
				}
				if err := json.Unmarshal(raw, &receipt); err != nil {
					t.Fatal(err)
				}
				t.Logf("%s recorded %s", gate, receipt.Base)
				if receipt.Base != want {
					t.Errorf("%s recorded %s, want %s", gate, receipt.Base, want)
				}
			}
		})
	}
	for _, ref := range []string{"origin/missing", "--all", "HEAD^{tree}", "HEAD", "unrelated"} {
		t.Run(ref, func(t *testing.T) {
			g := freshGarden(t)
			if ref == "unrelated" {
				sha := gitTest(t, g.root, "commit-tree", "HEAD^{tree}", "-m", "unrelated")
				gitTest(t, g.root, "update-ref", "refs/heads/unrelated", sha)
			}
			t.Setenv("TRELLIS_SLICE_BASE", ref)
			g.direct()
			s := g.state()
			t.Logf("base %q, stage %s, next %s", ref, s.CurrentStageID, g.next().Action)
			if s.CurrentStageID != "verify_diff" || s.Status != "WAITING_HITL" || !strings.Contains(s.LastMessage, "INCONCLUSIVE") {
				t.Fatalf("expected inconclusive provenance, got %s", s.LastMessage)
			}
		})
	}
	t.Run("stale", func(t *testing.T) {
		g := freshGarden(t)
		g.change("second change")
		g.direct()
		g.stage("principles_review")
		t.Setenv("TRELLIS_SLICE_BASE", "HEAD^")
		g.cli("resume")
		if g.next().Action != "inspect" || !strings.Contains(g.state().LastMessage, "INCONCLUSIVE") {
			t.Fatal("accepted stale receipts", g.state().LastMessage)
		}
		g.cmd(1, "trellis-run", "complete-stage", "--run", "garden", "--stage", "principles_review")
	})
}

func TestGardenRecipes(t *testing.T) {
	installTools(t)
	t.Run("direct", func(t *testing.T) {
		g := freshGarden(t)
		g.direct()
		g.stage("principles_review")
		if raw, err := os.ReadFile(filepath.Join(g.root, ".trellis/tmp/provenance.receipt.json")); err != nil || !strings.Contains(string(raw), "checkout_sha256") {
			t.Fatal("no checkout proof", err)
		}
	})
	t.Run("missing", func(t *testing.T) {
		g := freshGarden(t)
		recipe := "only.yaml"
		g.file(recipe, probeHeader+`  - id: "missing"
    kind: "deterministic_gate"
    command: "true"
    required_gates: ["G1_provenance"]
`)
		gitTest(t, g.root, "add", recipe)
		gitTest(t, g.root, "commit", "-qm", "missing proof")
		g.start(recipe)
		if g.state().Status != "WAITING_HITL" || !strings.Contains(g.state().LastMessage, "INCONCLUSIVE") {
			t.Fatal("zero exit accepted missing proof", g.state().LastMessage)
		}
	})
	t.Run("standard", func(t *testing.T) {
		g := freshGarden(t)
		g.start("tier-2-standard")
		g.approve("spec_approval_gate")
		g.complete("slice_graph")
		g.work("code")
		g.work("runtime_proof")
		if len(g.next().ReviewRequests) != 3 {
			t.Fatal(g.state().LastMessage)
		}
	})
	t.Run("infra", func(t *testing.T) {
		g := freshGarden(t)
		g.infra()
		g.work("verify_pre_apply")
		if len(g.next().ReviewRequests) != 3 {
			t.Fatal(g.state().LastMessage)
		}
		dir := filepath.Join(g.root, ".trellis/runs/garden/evidence/implement_slices/tr-demo01/1")
		paths, _ := filepath.Glob(filepath.Join(dir, "*G4*.receipt"))
		if len(paths) != 1 {
			t.Fatal(paths)
		}
		b, err := os.ReadFile(paths[0])
		if err != nil || !strings.Contains(string(b), "secret-guard") {
			t.Fatal("missing secret check", err)
		}
	})
	t.Run("state-file", func(t *testing.T) {
		g := freshGarden(t)
		g.file("sample.tfstate", "{}")
		gitTest(t, g.root, "add", "-f", "sample.tfstate")
		gitTest(t, g.root, "commit", "-qm", "synthetic state")
		g.file(ticketRel, strings.Replace(gardenTicket, `- "check.py"`, `- "check.py"
    - "sample.tfstate"`, 1))
		g.file(handRel, strings.Replace(gardenHandoff, "max_files_per_slice: 1", "max_files_per_slice: 2", 1))
		g.infra()
		n := g.next()
		if len(n.WorkItems) != 1 || n.WorkItems[0].StepID != "build" || n.WorkItems[0].Attempt != 2 {
			t.Fatal("expected retry after forbidden file", g.state().LastMessage)
		}
		out := g.cmd(1, "verify-gate", "tier3", "--secrets", "--ticket", ticketRel, "--handoff", handRel)
		if !strings.Contains(out, "secret-guard") {
			t.Fatal(out)
		}
	})
}

func TestGardenRecipesCheckpoints(t *testing.T) {
	installTools(t)
	t.Run("direct-drift", func(t *testing.T) {
		g := freshGarden(t)
		g.direct()
		g.stage("principles_review")
		g.change("new version after gates")
		if g.next().Action != "inspect" {
			t.Error("stale gate stream accepted")
		}
		g.cmd(1, "trellis-run", "complete-stage", "--run", "garden", "--stage", "principles_review")
		g.cli("resume")
		if g.state().Status == "COMPLETED" {
			t.Fatal("unverified change completed")
		}
	})
	t.Run("smoke", func(t *testing.T) {
		g := freshGarden(t)
		g.infra()
		g.work("verify_pre_apply")
		g.passCouncil()
		g.approve("apply_approval")
		g.stage("post_apply_smoke")
		reject := func() {
			t.Helper()
			g.cmd(1, "trellis-run", "complete-stage", "--run", "garden", "--stage", "post_apply_smoke")
		}
		reject()
		const path = ".trellis/runs/garden/evidence/post_apply_smoke/result.json"
		smoke := func(head string) {
			g.file(path, fmt.Sprintf(`{"gate_id":"G3_behavioral_evidence","status":"VERIFIED","run_id":"garden","stage_id":"post_apply_smoke","spec_hash":%q,"commit_sha":%q,"observation":"read-only check returned fixture version"}`, g.state().FrozenSpecHash, head))
		}
		smoke(strings.Repeat("0", 40))
		reject()
		smoke(gitTest(t, g.root, "rev-parse", "HEAD"))
		g.cli("complete-stage", "--stage", "post_apply_smoke")
		raw, err := os.ReadFile(filepath.Join(g.root, path))
		if err != nil {
			t.Fatal(err)
		}
		g.file(path, "{}")
		g.cli("resume")
		if g.state().Status == "COMPLETED" {
			t.Fatal("replaced evidence completed")
		}
		g.file(path, string(raw))
		g.cli("resume")
		if g.state().Status != "COMPLETED" {
			t.Fatal(g.state().LastMessage)
		}
	})
}

func TestGardenRecipesExec(t *testing.T) {
	installTools(t)
	for _, mode := range []string{"valid", "diagnostic-only", "shadow", "missing"} {
		t.Run(mode, func(t *testing.T) {
			g := freshGarden(t)
			g.file("smoke.yaml", probeHeader+`  - id: "smoke"
    kind: "agent_skill"
    skill: "verify-runtime"
    role: "runtime_verifier"
    required_gates: ["G3_behavioral_evidence"]
`)
			gitTest(t, g.root, "add", "smoke.yaml")
			gitTest(t, g.root, "commit", "-qm", "smoke recipe")
			head := gitTest(t, g.root, "rev-parse", "HEAD")
			raw := fmt.Sprintf(`{"run_id":"garden","stage_id":"smoke","spec_hash":"","commit_sha":%q,"status":"VERIFIED","gate_id":"G3_behavioral_evidence","observation":"local version matches"}`, head)
			if mode == "shadow" {
				raw = strings.Replace(raw, `"status":`, `"STATUS":"FAIL","status":`, 1)
			}
			if mode == "missing" {
				raw = ""
			}
			dir := t.TempDir()
			stub := filepath.Join(dir, "codex")
			redirect := ""
			if mode == "diagnostic-only" {
				redirect = " >&2"
			}
			testFile(t, stub, `#!/bin/sh
printf '%s' "$*" > "$ARGS_OUT"
if test "$MODE" = valid;then echo progress >&2;fi
printf '%s\n' "$RESULT"`+redirect+"\n")
			if err := os.Chmod(stub, 0755); err != nil {
				t.Fatal(err)
			}
			log := filepath.Join(dir, "args")
			t.Setenv("ARGS_OUT", log)
			t.Setenv("MODE", mode)
			t.Setenv("RESULT", raw)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			g.cmd(0, "trellis-run", "start", "--recipe", "smoke.yaml", "--run-id", "garden", "--mode", "exec")
			s := g.state()
			if mode == "valid" {
				if s.Status != "COMPLETED" {
					t.Fatal(s.LastMessage)
				}
				prompt, err := os.ReadFile(log)
				for _, v := range []string{"garden", "smoke", "G3_behavioral_evidence", head, "observation", "spec_hash"} {
					if err != nil || !strings.Contains(string(prompt), v) {
						t.Fatalf("missing %s from verifier request", v)
					}
				}
			} else if s.Status != "WAITING_HITL" || !strings.Contains(s.LastMessage, "INCONCLUSIVE") {
				t.Fatal(s.Status, s.LastMessage)
			}
		})
	}
}

func TestGardenRecipesInitialObservation(t *testing.T) {
	installTools(t)
	for _, recipe := range []string{"tier-2-standard", "infra-change", "tier-3-heavy"} {
		t.Run(recipe, func(t *testing.T) {
			g := freshGarden(t)
			switch recipe {
			case "tier-2-standard":
				g.start(recipe)
				g.approve("spec_approval_gate")
				g.complete("slice_graph")
				g.work("code")
			case "infra-change":
				g.infra()
			default:
				g.build(recipe)
			}
			n := g.next()
			w := n.WorkItems[0]
			reject := func() {
				t.Helper()
				g.cmd(1, "trellis-run", "complete-stage", "--run", "garden", "--stage", n.StageID, "--ticket", w.TicketID, "--step", w.StepID, "--attempt", "1")
			}
			writeResult(t, g.root, g.state(), w, "")
			reject()
			g.runtimeResult(w, "", gitTest(t, g.root, "rev-parse", "origin/main"), "prior checkout")
			reject()
			g.runtimeResult(w, "", gitTest(t, g.root, "rev-parse", "HEAD"), "  ")
			reject()
			g.work(w.StepID)
			if len(g.next().ReviewRequests) != 3 {
				t.Fatal(g.state().LastMessage)
			}
		})
	}
}

func TestGardenRecipesAssignedRuntime(t *testing.T) {
	installTools(t)
	g := freshGarden(t)
	dir := filepath.Join(t.TempDir(), "ticket")
	gitTest(t, g.root, "worktree", "add", "--detach", dir, "HEAD")
	g.change("coordinator integration")
	g.start("tier-3-heavy")
	g.approve("handoff_approval")
	g.approve("architecture_approval")
	g.complete("slice_graph")
	g.workIn("build", dir)
	n := g.next()
	if len(n.WorkItems) != 1 || n.WorkItems[0].StepID != "verify_live_runtime" {
		t.Fatal(g.state().LastMessage)
	}
	w := n.WorkItems[0]
	// Omitting the optional worktree must retain the original assignment.
	g.runtimeResult(w, "", gitTest(t, g.root, "rev-parse", "HEAD"), "observed coordinator")
	complete := []string{"complete-stage", "--run", "garden", "--stage", n.StageID, "--ticket", w.TicketID, "--step", w.StepID, "--attempt", "1"}
	g.cmd(1, "trellis-run", complete...)
	assigned := gitTest(t, dir, "rev-parse", "HEAD")
	g.runtimeResult(w, "", assigned, "check.py contains "+gitTest(t, dir, "show", "HEAD:check.py"))
	g.cmd(0, "trellis-run", complete...)
	g.cli("resume")
	if len(g.next().ReviewRequests) != 3 {
		t.Fatal(g.state().LastMessage)
	}
}
