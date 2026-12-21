package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/gate"
)

func TestTier3Native(t *testing.T) {
	t.Setenv("TRELLIS_SLICE_HEAD", "")
	recipe, err := os.ReadFile("../../.trellis/recipes/tier-3-heavy.recipe.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(recipe), "verify-gate tier3 --ticket") || !strings.Contains(string(recipe), "G3_behavioral_evidence") {
		t.Error("stock recipe lacks native checks or separate runtime gate")
	}
	root := t.TempDir()
	bin := t.TempDir()
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", filepath.Join(bin, "validate-factory"), "../validate-factory")
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("build validator: %s %v", out, e)
	}
	prior := os.Getenv("PATH")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+prior)
	repo := filepath.Join(root, "repo")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=fixture", "-c", "user.email=fixture@localhost", "-C", repo}, args...)...)
		b, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("%v %s", e, b)
		}
		return strings.TrimSpace(string(b))
	}
	write := func(name, val string) string {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(val), 0644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	handoff := write("handoff.yaml", sampleHandoffYAML)
	ticket := filepath.Join(root, "tickets", "tr-test.md")
	writeTicket(t, ticket, "tr-test", []string{"DEC-001", "DEC-002"}, " []")
	write("repo/docs/specs/HND-2026-0001.md", "test")
	git("init", "-q")
	// Put the submodule in the base so the ticket itself still changes just one file.
	source := filepath.Join(root, "source")
	git("init", "-q", source)
	write("source/input.txt", "original")
	git("-C", source, "add", ".")
	git("-C", source, "commit", "-qm", "input")
	git("-c", "protocol.file.allow=always", "submodule", "add", "-q", source, "vendor/input")
	git("add", ".")
	git("commit", "-qm", "base")
	base := git("rev-parse", "HEAD")
	write("repo/internal/exports/change.go", "package exports\n")
	git("add", ".")
	git("commit", "-qm", "ticket")
	check := func(t *testing.T, base string, expected int) {
		t.Helper()
		tmp, err := os.CreateTemp(t.TempDir(), "receipts")
		if err != nil {
			t.Fatal(err)
		}
		defer tmp.Close()
		saved := os.Stdout
		os.Stdout = tmp
		code := run([]string{"tier3", "--repo", repo, "--base", base, "--ticket", ticket, "--handoff", handoff, "--factory", "../.."})
		os.Stdout = saved
		if code != expected {
			t.Errorf("tier3 exit %d, expected %d", code, expected)
			return
		}
		if expected != 0 {
			return
		}
		if _, err = tmp.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		dec := json.NewDecoder(tmp)
		for _, name := range []string{"provenance", "diff-integrity", "contract-check", "blast-radius"} {
			var r gate.Receipt
			if err = dec.Decode(&r); err != nil || r.Check != name || r.OverallStatus != "VERIFIED" || r.ExitCode != 0 || r.BaseSHA != base || r.CommitSHA != git("rev-parse", "HEAD") || r.ReceiptSHA256 == "" {
				t.Fatalf("missing %s: %+v %v", name, r, err)
			}
			if name == "contract-check" && r.Details.(map[string]any)["target_validation"] != "garden" {
				t.Error("garden must be distinguished from a factory")
			}
		}
		if err := dec.Decode(new(any)); err != io.EOF {
			t.Fatal("unexpected extra receipt", err)
		}
	}
	check(t, base, 0)
	for _, flag := range []string{"assume-unchanged", "skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			const path = "internal/exports/change.go"
			git("update-index", "--"+flag, path)
			write("repo/"+path, "package modified\n")
			if status := git("status", "--porcelain"); status != "" {
				t.Fatal("expected a hidden edit", status)
			}
			check(t, base, 2)
			git("update-index", "--no-"+flag, path)
			write("repo/"+path, "package exports\n")
			check(t, base, 0)
		})
	}
	t.Run("alternate-index", func(t *testing.T) {
		const path = "internal/exports/change.go"
		git("update-index", "--skip-worktree", path)
		t.Cleanup(func() { git("update-index", "--no-skip-worktree", path) })
		t.Setenv("GIT_INDEX_FILE", filepath.Join(t.TempDir(), "alternate"))
		git("read-tree", "HEAD")
		if got := git("ls-files", "-v", path); got != "H "+path {
			t.Fatal("expected alternate index to omit hidden flag", got)
		}
		check(t, base, 2)
	})
	t.Run("literal-pathspec", func(t *testing.T) {
		t.Setenv("GIT_LITERAL_PATHSPECS", "1")
		const path = "internal/exports/change.go"
		git("update-index", "--assume-unchanged", path)
		write("repo/"+path, "package changed\n")
		if status := git("status", "--porcelain"); status != "" {
			t.Fatal("expected a hidden edit", status)
		}
		check(t, base, 2)
		git("update-index", "--no-assume-unchanged", path)
		write("repo/"+path, "package exports\n")
		check(t, base, 0)
	})
	t.Run("submodule-flag", func(t *testing.T) {
		git("-C", "vendor/input", "update-index", "--assume-unchanged", "input.txt")
		write("repo/vendor/input/input.txt", "modified")
		if status := git("status", "--porcelain", "--ignore-submodules=none"); status != "" {
			t.Fatal("expected a hidden submodule edit", status)
		}
		check(t, base, 2)
		git("-C", "vendor/input", "update-index", "--no-assume-unchanged", "input.txt")
		write("repo/vendor/input/input.txt", "original")
		check(t, base, 0)
	})
	t.Run("submodule-deinit", func(t *testing.T) {
		git("submodule", "deinit", "--", "vendor/input")
		check(t, base, 2)
		git("-c", "protocol.file.allow=always", "submodule", "update", "--init", "--", "vendor/input")
		check(t, base, 0)
	})
	t.Run("submodule-directory-replaced", func(t *testing.T) {
		dir := filepath.Join(repo, "vendor", "input")
		saved := filepath.Join(root, "saved-input")
		if err := os.Rename(dir, saved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(repo, dir); err != nil {
			t.Fatal(err)
		}
		check(t, base, 2)
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(saved, dir); err != nil {
			t.Fatal(err)
		}
		check(t, base, 0)
	})
	t.Run("symlinked-ticket-parent", func(t *testing.T) {
		visible := ticket
		real := filepath.Join(root, "assigned")
		child := filepath.Join(real, "nested")
		if err := os.MkdirAll(child, 0755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(filepath.Dir(visible), "link")
		if err := os.Symlink(child, link); err != nil {
			t.Fatal(err)
		}
		// The filesystem resolves link/.. to assigned, while Clean would select tickets.
		ticket = link + "/../tr-test.md"
		physical := filepath.Join(real, "tr-test.md")
		writeTicket(t, physical, "tr-test", []string{"DEC-001"}, " []")
		check(t, base, 1)
		writeTicket(t, physical, "tr-test", []string{"DEC-001", "DEC-002"}, " []")
		check(t, base, 0)
		ticket = visible
	})
	t.Run("omitted-assignment", func(t *testing.T) {
		visible := ticket
		ticket = filepath.Join(root, "tickets", ".hidden.md")
		writeTicket(t, ticket, "tr-test", []string{"DEC-001"}, " []")
		check(t, base, 2)
		ticket = visible
	})
	t.Setenv("TRELLIS_SLICE_HEAD", base)
	check(t, base, 2)
	t.Setenv("TRELLIS_SLICE_HEAD", "")
	check(t, "absent", 2)
	check(t, git("rev-parse", "HEAD"), 2)
	writeTicket(t, ticket, "tr-test", []string{"DEC-001"}, " []")
	check(t, base, 1)
	writeTicket(t, ticket, "tr-test", []string{"DEC-001", "DEC-002"}, " []")
	write("repo/outside.go", "package ignored")
	git("add", ".")
	git("commit", "-qm", "unexpected scope")
	check(t, base, 1)
	write("repo/docs/specs/HND-2026-0001.md", "changed")
	check(t, base, 2)
	git("commit", "-qam", "spec drift")
	check(t, base, 2)
}

func readTier3File(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTier3NativeShippedRecipe(t *testing.T) {
	command := func(dir, name string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return out
	}
	bin := t.TempDir()
	command(".", filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", bin, ".", "../trellis-run", "../validate-factory")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)

	// The active ticket and handoff exist only in the coordinator. Their paths
	// have to survive command binding and cross into a separate clean worktree.
	root := t.TempDir()
	repo, target := filepath.Join(root, "owner's repo"), filepath.Join(root, "ticket checkout")
	for _, name := range []string{"skills", "schemas", ".trellis/recipes"} {
		if err := os.CopyFS(filepath.Join(repo, name), os.DirFS(filepath.Join("../..", name))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"AGENTS.md", "plugin.json", ".gitignore", ".trellis/model-routing.yaml"} {
		writeDocFile(t, repo, name, string(readTier3File(t, filepath.Join("../..", name))))
	}
	writeDocFile(t, repo, "docs/specs/HND-2026-0001.md", "test")
	handoff := writeDocFile(t, repo, ".trellis/handoffs/handoff.yaml", strings.NewReplacer(
		"tier-2-standard", "tier-3-heavy", "two-way", "one-way", "internal/exports/**", ".trellis/recipes/**",
	).Replace(sampleHandoffYAML))
	const ticketPath = ".trellis/tickets/tr-test.md"
	ticket := filepath.Join(repo, ticketPath)
	writeTicket(t, ticket, "tr-test", []string{"DEC-001", "DEC-002"}, " []")
	writeDocFile(t, repo, ticketPath, strings.ReplaceAll(string(readTier3File(t, ticket)), "internal/exports/**", ".trellis/recipes/**"))
	commit := func(dir, message string) string {
		t.Helper()
		command(dir, "git", "add", ".")
		command(dir, "git", "-c", "user.name=fixture", "-c", "user.email=fixture@localhost", "commit", "-qm", message)
		return strings.TrimSpace(string(command(dir, "git", "rev-parse", "HEAD")))
	}
	command(repo, "git", "init", "-q")
	base := commit(repo, "base")
	command(repo, "git", "worktree", "add", "--detach", "-q", target)
	const fixture = ".trellis/recipes/fixture.recipe.yaml"
	template := string(readTier3File(t, filepath.Join(repo, ".trellis/recipes/tier-1-direct.recipe.yaml")))
	for _, dir := range []string{repo, target} {
		writeDocFile(t, dir, fixture, strings.ReplaceAll(template, "tier-1-direct", "fixture"))
	}
	control := commit(repo, "clean factory")
	head := commit(target, "candidate")
	t.Setenv("TRELLIS_SLICE_BASE", base)
	t.Setenv("TRELLIS_SLICE_HEAD", head)
	t.Setenv("TRELLIS_FACTORY_ROOT", repo)

	cli := func(args ...string) []byte {
		t.Helper()
		return command(repo, "trellis-run", args...)
	}
	cli("start", "--mode", "interactive", "--run-id", "native")
	// A matching draft must lead directly from one human pause to the next.
	for _, stage := range []string{"handoff_approval", "architecture_approval", "slice_graph"} {
		var pending struct {
			Stage  string `json:"stage_id"`
			Action string `json:"action"`
		}
		out := cli("next", "--run", "native")
		want := "human_approval"
		if stage == "slice_graph" {
			want = "run_skill"
		}
		if json.Unmarshal(out, &pending) != nil || pending.Stage != stage || pending.Action != want {
			t.Fatalf("expected %s at %s, got %s", want, stage, out)
		}
		if want == "human_approval" {
			cli("approve", "--run", "native", "--stage", stage, "--approver", "fixture")
		} else {
			cli("complete-stage", "--run", "native", "--stage", stage)
		}
		cli("resume", "--run", "native")
	}
	type workItem struct {
		Step     string `json:"step_id"`
		Skill    string
		Gates    []string `json:"required_gates"`
		SpecHash string   `json:"spec_hash"`
		Evidence string   `json:"evidence_path"`
	}
	next := func(step, skill string) workItem {
		t.Helper()
		var action struct {
			Recipe string     `json:"recipe_id"`
			Work   []workItem `json:"work_items"`
		}
		out := cli("next", "--run", "native")
		if json.Unmarshal(out, &action) != nil || action.Recipe != "tier-3-heavy" || len(action.Work) != 1 ||
			action.Work[0].Step != step || action.Work[0].Skill != skill {
			t.Fatalf("expected stock %s request, got %s", step, out)
		}
		return action.Work[0]
	}
	build := next("build", "implement-slice")
	report, err := json.Marshal(map[string]any{
		"run_id": "native", "stage_id": "implement_slices", "ticket_id": "tr-test", "step_id": "build", "attempt": 1,
		"status": "VERIFIED", "spec_hash": build.SpecHash, "worktree": target, "artifacts": []any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeDocFile(t, repo, build.Evidence, string(report))
	cli("complete-stage", "--run", "native", "--ticket", "tr-test", "--step", "build", "--attempt", "1")
	cli("resume", "--run", "native")
	if got := next("verify_live_runtime", "verify-runtime").Gates; !slices.Equal(got, []string{"G3_behavioral_evidence"}) {
		t.Fatalf("expected G3 separately, got %v", got)
	}
	result := filepath.Join(repo, filepath.Dir(build.Evidence), "verify_deterministic.json")
	t.Run("validation roots", func(t *testing.T) {
		checkTier3Result(t, repo, result, base, head, ticket, handoff)

		same := command(target, "verify-gate", "tier3", "--factory", target, "--ticket", ticket, "--handoff", handoff)
		var self gate.Receipt
		lines := bytes.Split(bytes.TrimSpace(same), []byte("\n"))
		if len(lines) != 4 || json.Unmarshal(lines[2], &self) != nil || self.Check != "contract-check" || self.Details.(map[string]any)["factory_root_is_target"] != true {
			t.Error("missing same-root disclosure")
		}

	})
	// Only the new fixture recipe changes. It is within the ticket's scope.
	writeDocFile(t, target, fixture, "recipe_id: fixture\nstages: []\n")
	broken := commit(target, "broken candidate recipe")
	t.Setenv("TRELLIS_FACTORY_ROOT", "")
	for _, tc := range []struct{ name, checkout, factory, head string }{
		{"broken target", target, repo, broken},
		{"broken factory", repo, target, control},
		{"default factory", target, "", broken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TRELLIS_SLICE_HEAD", tc.head)
			args := []string{"tier3", "--repo", tc.checkout, "--ticket", ticket, "--handoff", handoff}
			if tc.factory != "" {
				args = append(args, "--factory", tc.factory)
			}
			cmd := exec.Command("verify-gate", args...)
			cmd.Dir = repo
			out, err := cmd.CombinedOutput()
			exit, ok := err.(*exec.ExitError)
			lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
			var r gate.Receipt
			if !ok || exit.ExitCode() != gate.ExitFail || json.Unmarshal(lines[len(lines)-1], &r) != nil ||
				r.Check != "contract-check" || r.OverallStatus != gate.StatusFail || r.ExitCode != gate.ExitFail ||
				r.CommitSHA != tc.head || r.BaseSHA != base || len(r.Remediation) == 0 {
				t.Fatalf("expected G4 to reject the invalid recipe: %v\n%s", err, out)
			}
		})
	}
}

func checkTier3Result(t *testing.T, repo, path, base, head, ticket, handoff string) {
	t.Helper()
	var result struct {
		Status    string
		Exit      *int
		Artifacts []struct{ Path, SHA256 string }
		Gates     map[string]struct{ Status, SHA256 string }
	}
	want := map[string]string{
		"provenance": "G1_provenance", "diff-integrity": "G2_test_integrity",
		"contract-check": "G4_contract_check", "blast-radius": "G5_blast_radius",
	}
	raw := readTier3File(t, path)
	if err := json.Unmarshal(raw, &result); err != nil || result.Status != "VERIFIED" || result.Exit == nil || *result.Exit != 0 ||
		len(result.Artifacts) != len(want) || len(result.Gates) != len(want) {
		t.Fatalf("expected four verified deterministic gates: %v %s", err, raw)
	}
	for _, ref := range result.Artifacts {
		var r gate.Receipt
		if err := json.Unmarshal(readTier3File(t, filepath.Join(repo, ref.Path)), &r); err != nil {
			t.Fatal(err)
		}
		id, known := want[r.Check]
		proof := result.Gates[id]
		if !known || proof.Status != "VERIFIED" || proof.SHA256 == "" || proof.SHA256 != ref.SHA256 || r.OverallStatus != "VERIFIED" ||
			r.ExitCode != 0 || r.BaseSHA != base || r.CommitSHA != head || r.ReceiptSHA256 == "" {
			t.Fatalf("wrong native proof for %s: %+v %+v", r.Check, proof, r)
		}
		switch r.Check {
		case "provenance":
			details := receiptDetailsJSON(t, r)
			for key, input := range map[string]string{"ticket_sha256": ticket, "handoff_sha256": handoff} {
				if details[key] != fmt.Sprintf("sha256:%x", sha256.Sum256(readTier3File(t, input))) {
					t.Errorf("G1 did not bind %s", input)
				}
			}
		case "contract-check":
			details := receiptDetailsJSON(t, r)
			if details["factory_root_is_target"] != false {
				t.Errorf("missing evidence of distinct trusted root: %v", details)
			}
			if details["factory_validation"] != "strict" || details["target_validation"] != "strict" {
				t.Errorf("G4 must validate both factory and checkout: %v", details)
			}
		}
		delete(want, r.Check)
	}
}
