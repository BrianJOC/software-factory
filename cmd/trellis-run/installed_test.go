package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/runner"
)

const gardenHandoff = `schema_version: "1.0.0"
handoff_id: "HND-2026-0042"
created_at: "2026-12-21T20:33:34Z"
origin_ref: "local-fixture/markets"
owner: "demo"

effort_sizing:
  tier: "tier-3-heavy"
  door_type: "one-way"
  risk_profile:
    consequence: "high"
    uncertainty: "medium"
    reversibility: "medium"
    evidence_strength: "high"
  rationale: "This is a local walk-through of the Tier 3 policy."

specification:
  spec_path: "docs/specs/spec.md"
  spec_hash: "sha256:1ce67a832907daf48c391f889681d29e45e128a88a804e5c103440dff75993b9"
  glossary_refs:
    - "constraints.md"
    - "feature-map.md"
  blast_radius_budget:
    allowed_paths:
      - "check.py"
    forbidden_paths:
      - "docs/**"
    max_files_per_slice: 1

decision_ledger:
  - id: "DEC-001"
    status: "active"
    question: "What must be checked?"
    raw_answer: "Require decimal text for a release threshold"
    normalized_constraint: "Require decimal text for a release threshold"
    verification_ref: "python3 check.py"

handoff_contract:
  stop_before_implementation: true
  required_approvals:
    - role: "spec-reviewer"
      approved_by: null
      approved_at: null
    - role: "domain-owner"
      approved_by: null
      approved_at: null
    - role: "named-codeowner"
      approved_by: null
      approved_at: null
    - role: "security-reviewer"
      approved_by: null
      approved_at: null
  next_recipe: ".trellis/recipes/tier-3-heavy.recipe.yaml"
`
const gardenTicket = `---
schema_version: "1.0.0"
id: "tr-demo01"
parent_handoff_id: "HND-2026-0042"
spec_hash: "sha256:1ce67a832907daf48c391f889681d29e45e128a88a804e5c103440dff75993b9"
title: "Require decimal text for a release threshold"
issue_type: "slice"
execution_mode: "AFK"
priority: 1
status: "open"
claimed_by: null
decision_ids:
  - "DEC-001"
dependencies: []
scope:
  write_allowlist:
    - "check.py"
  feature_map_entries:
    - "local-check"
acceptance_criteria:
  - "Require decimal text for a release threshold"
verification_commands:
  - "python3 check.py"
external_refs: {}
---
# Local example
`

// Build the actual entrypoints. All CLI calls below run outside the source
// tree, with no vendored recipes, schemas, runner mocks or live services.
func installTools(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", dir, "./cmd/garden-init", "./cmd/trellis-run", "./cmd/verify-gate", "./cmd/validate-factory")
	cmd.Dir = "../.."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, k := range []string{"TRELLIS_SLICE_HEAD", "TRELLIS_SLICE_BASE", "TRELLIS_FACTORY_ROOT", "TRELLIS_PR_CODEOWNER", "TRELLIS_PR_SECURITY_REVIEWER", "TRELLIS_GITHUB_REPOSITORY", "TRELLIS_GITHUB_SSH_ALIAS"} {
		t.Setenv(k, "")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
}

type gardenCLI struct {
	t    *testing.T
	root string
}

const ticketRel = ".trellis/tickets/tr-demo01.md"
const handRel = ".trellis/handoffs/handoff.yaml"

func freshGarden(t *testing.T, policies ...string) gardenCLI {
	t.Helper()
	g := gardenCLI{t, t.TempDir()}
	gitTest(t, g.root, "init", "-q", "-b", "main")
	g.cmd(0, "garden-init", "init", "--target", ".", "--with-starters", "--maturity", "maintained")
	g.file("docs/specs/spec.md", `# Release input

Require decimal text for a release threshold. Use only local fixtures.
`)
	g.file(handRel, gardenHandoff)
	g.file(ticketRel, gardenTicket)
	if len(policies) > 0 {
		g.file(".trellis/garden.yaml", policies[0])
	}
	gitTest(t, g.root, "add", ".")
	gitTest(t, g.root, "commit", "-qm", "garden")
	gitTest(t, g.root, "update-ref", "refs/remotes/origin/main", "HEAD")
	g.change("first change")
	return g
}
func (g gardenCLI) change(s string) {
	g.file("check.py", "# "+s+"\n")
	gitTest(g.t, g.root, "add", "check.py")
	gitTest(g.t, g.root, "commit", "-qm", s)
}
func (g gardenCLI) file(path, data string) { testFile(g.t, filepath.Join(g.root, path), data) }
func (g gardenCLI) cmd(code int, name string, args ...string) string {
	g.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = g.root
	b, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
		g.t.Fatalf("%s %v: wanted %d got %v %.450s", name, args, code, err, b)
	}
	return string(b)
}
func (g gardenCLI) cli(verb string, args ...string) string {
	g.t.Helper()
	return g.cmd(0, "trellis-run", append([]string{verb, "--run", "garden"}, args...)...)
}
func (g gardenCLI) next() runner.NextAction {
	g.t.Helper()
	var n runner.NextAction
	if err := json.Unmarshal([]byte(g.cli("next")), &n); err != nil {
		g.t.Fatal(err)
	}
	return n
}
func (g gardenCLI) state() runner.PhaseState {
	g.t.Helper()
	st, err := runner.LoadState(g.root, "garden")
	if err != nil {
		g.t.Fatal(err)
	}
	return st
}
func (g gardenCLI) start(recipe string) {
	g.t.Helper()
	g.cmd(0, "trellis-run", "start", "--recipe", recipe, "--run-id", "garden", "--mode", "interactive")
}
func (g gardenCLI) stage(want string) {
	g.t.Helper()
	s := g.state()
	if s.CurrentStageID != want {
		g.t.Fatalf("wanted stage %s, got %s %s", want, s.CurrentStageID, s.LastMessage)
	}
}
func (g gardenCLI) approve(stage string) {
	g.stage(stage)
	g.cli("approve", "--stage", stage, "--approver", "fixture")
	g.cli("resume")
}
func (g gardenCLI) complete(stage string) {
	g.stage(stage)
	g.cli("complete-stage", "--stage", stage)
	g.cli("resume")
}
func (g gardenCLI) build(recipe string) {
	g.start(recipe)
	g.approve("handoff_approval")
	g.approve("architecture_approval")
	g.complete("slice_graph")
	g.work("build")
}
func (g gardenCLI) work(step string) { g.t.Helper(); g.workIn(step, "") }
func (g gardenCLI) workIn(step, dir string) {
	g.t.Helper()
	n := g.next()
	if len(n.WorkItems) != 1 || n.WorkItems[0].StepID != step {
		g.t.Fatalf("want %s, got %s %s", step, n.Action, g.state().LastMessage)
	}
	w := n.WorkItems[0]
	if w.Skill == "verify-runtime" {
		target := dir
		if target == "" || g.state().FeedbackHead != "" {
			target = g.root
		}
		head := gitTest(g.t, target, "rev-parse", "HEAD")
		text := gitTest(g.t, target, "show", "HEAD:check.py")
		if text == "" {
			g.t.Fatal("missing fixture change")
		}
		g.runtimeResult(w, dir, head, "check.py contains "+text)
	} else {
		writeResult(g.t, g.root, g.state(), w, dir)
	}
	g.cli("complete-stage", "--stage", n.StageID, "--ticket", w.TicketID, "--step", step, "--attempt", strconv.Itoa(w.Attempt))
	g.cli("resume")
}
func TestGardenInstalled(t *testing.T) {
	installTools(t)
	for _, gate := range []string{"decision-coverage", "blast-radius"} {
		t.Run(gate, func(t *testing.T) {
			g := freshGarden(t)
			args := []string{gate, "--handoff", handRel, "--tickets", ".trellis/tickets"}
			if gate == "blast-radius" {
				args = []string{gate, "--ticket", ticketRel, "--base", "origin/main", "--head", "HEAD"}
			}
			g.cmd(0, "verify-gate", args...)
			g.file(ticketRel, strings.Replace(gardenTicket, "title:", "extra:", 1))
			if out := g.cmd(2, "verify-gate", args...); !strings.Contains(out, "title") {
				t.Fatal(out)
			}
			g.file(ticketRel, gardenTicket)
			g.cmd(2, "verify-gate", append(args, "--schemas", "absent")...)
		})
	}
	t.Run("council", func(t *testing.T) {
		g := freshGarden(t)
		g.build("tier-3-heavy")
		g.work("verify_live_runtime")
		if n := g.next(); len(n.ReviewRequests) != 3 {
			t.Fatalf("missing review requests: %s", g.state().LastMessage)
		}
	})
	t.Run("invalid-root", func(t *testing.T) {
		g := freshGarden(t)
		out := g.cmd(2, "verify-gate", "tier3", "--ticket", ticketRel, "--handoff", handRel, "--factory", "missing")
		if !strings.Contains(out, "INCONCLUSIVE") {
			t.Fatal(fmt.Errorf("bad explicit root accepted: %s", out))
		}
	})
}

//go:generate go test -run ^TestGardenInstalledContracts -update-contracts

var updateContracts = flag.Bool("update-contracts", false, "refresh compiled input schemas")

// The gate domain imports the schema leaf, never the root plugin package.
func TestGardenInstalledContracts(t *testing.T) {
	const dst = "../../internal/schema/schema.go"
	var s strings.Builder
	s.WriteString("// Code generated by go generate ./cmd/trellis-run. DO NOT EDIT.\n\npackage schema\n\n// CanonicalContract supplies immutable input schemas to standalone binaries.\nfunc CanonicalContract(name string) (string, bool) {\n\tswitch name {\n")
	for _, name := range []string{"handoff.schema.json", "ticket.schema.json"} {
		raw, err := os.ReadFile("../../schemas/" + name)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&s, "\tcase %q:\n\t\treturn %s, true\n", name, strconv.Quote(string(raw)))
	}
	s.WriteString("\t}\n\treturn \"\", false\n}\n")
	if *updateContracts {
		testFile(t, dst, s.String())
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != s.String() {
		t.Fatal("run go generate ./cmd/trellis-run to refresh installed input contracts")
	}
}

func TestGardenInstalledExplicitInputs(t *testing.T) {
	installTools(t)
	t.Run("empty-factory", func(t *testing.T) {
		g := freshGarden(t)
		t.Setenv("TRELLIS_FACTORY_ROOT", "unavailable")
		g.cmd(2, "verify-gate", "tier3", "--ticket", ticketRel, "--handoff", handRel, "--factory=")
	})
	t.Run("bad-handoff", func(t *testing.T) {
		g := freshGarden(t)
		g.file(handRel, strings.Replace(gardenHandoff, "owner:", "missing:", 1))
		g.cmd(2, "verify-gate", "tier3", "--ticket", ticketRel, "--handoff", handRel)
		g.cmd(2, "verify-gate", "decision-coverage", "--tickets", ".trellis/tickets", "--handoff", handRel)
	})
}

func TestGardenInstalledFactoryScope(t *testing.T) {
	installTools(t)
	g := freshGarden(t)
	for _, name := range []string{"skills", "schemas", ".trellis/recipes"} {
		if err := os.CopyFS(filepath.Join(g.root, name), os.DirFS(filepath.Join("../..", name))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"plugin.json", "AGENTS.md", ".trellis/model-routing.yaml", ".gitignore"} {
		b, err := os.ReadFile(filepath.Join("../..", name))
		if err != nil {
			t.Fatal(err)
		}
		g.file(name, string(b))
	}
	schema := "schemas/ticket.schema.json"
	b, err := os.ReadFile(filepath.Join(g.root, schema))
	if err != nil {
		t.Fatal(err)
	}
	g.file(schema, strings.Replace(string(b), `"required": [`, `"required": ["content_hash",`, 1))
	gitTest(t, g.root, "add", ".")
	gitTest(t, g.root, "commit", "-qm", "factory requiring ticket content hash")
	gitTest(t, g.root, "update-ref", "refs/remotes/origin/main", "HEAD")
	g.change("next release")
	dir := filepath.Join(t.TempDir(), "target")
	gitTest(t, g.root, "worktree", "add", "--detach", dir, "HEAD")
	// Handoff and ticket live outside the factory checkout being verified.
	external := gardenCLI{t, dir}
	external.cmd(0, "validate-factory", "--strict", "--check-recipes")
	// The coordinator and the target share a spec. Only the physical target
	// requires content_hash. Git and schema loading must select the same one.
	g.file(schema, string(b))
	link := filepath.Join(g.root, "target-schemas")
	if err := os.Symlink(filepath.Join(dir, "schemas"), link); err != nil {
		t.Fatal(err)
	}
	for _, factory := range []string{"", "../.."} {
		args := []string{"tier3", "--ticket", filepath.Join(g.root, ticketRel), "--handoff", filepath.Join(g.root, handRel)}
		if factory != "" {
			abs, err := filepath.Abs(factory)
			if err != nil {
				t.Fatal(err)
			}
			args = append(args, "--factory", abs)
		}
		g.file(ticketRel, gardenTicket)
		out := external.cmd(2, "verify-gate", args...)
		if !strings.Contains(out, "content_hash") {
			t.Fatal(out)
		}
		redirected := external.cmd(2, "verify-gate", append(args, "--repo", link+"/..")...)
		if !strings.Contains(redirected, "content_hash") {
			t.Fatalf("target schema lost through repo path: %s", redirected)
		}
		g.file(ticketRel, strings.Replace(gardenTicket, "external_refs:", "content_hash: \"sha256:"+strings.Repeat("a", 64)+"\"\nexternal_refs:", 1))
		external.cmd(0, "verify-gate", args...)
		external.cmd(0, "verify-gate", append(args, "--repo", link+"/..")...)
	}
}

func TestGardenInstalledRootTraversal(t *testing.T) {
	installTools(t)
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"factory", "schemas"} {
		for _, missing := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/missing-%t", kind, missing), func(t *testing.T) {
				g := freshGarden(t)
				args := []string{"tier3", "--handoff", handRel, "--ticket", ticketRel, "--factory"}
				dir := root
				if kind == "schemas" {
					args = []string{"decision-coverage", "--handoff", handRel, "--tickets", ticketRel, "--schemas"}
					dir = filepath.Join(root, "schemas")
				}
				if missing {
					g.cmd(2, "verify-gate", append(args, dir+"/absent-component/..")...)
					return
				}
				// The real parent of the link target contains the contracts.
				// The lexical parent of the link is a new empty directory.
				link := filepath.Join(t.TempDir(), "child")
				if err := os.Symlink(filepath.Join(root, "schemas"), link); err != nil {
					t.Fatal(err)
				}
				path := link + "/.."
				if kind == "schemas" {
					path += "/schemas"
				}
				g.cmd(0, "verify-gate", append(args, path)...)
			})
		}
	}
}
