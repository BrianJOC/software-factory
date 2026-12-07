package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/gate"
)

func writeDocFile(t *testing.T, root, relPath, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func TestAssumptionGraphValidDAGAndSkipping(t *testing.T) {
	repo := t.TempDir()
	writeDocFile(t, repo, "pkg/service.go", "package pkg\n")
	writeDocFile(t, repo, "pkg/helper.go", "package pkg\n")
	if err := os.Symlink(filepath.Join(repo, "pkg", "helper.go"), filepath.Join(repo, "pkg", "helper_link.go")); err != nil {
		t.Fatalf("create internal symlink: %v", err)
	}

	writeDocFile(t, repo, "docs/assumptions/ASSUMP-001.md", `---
id: ASSUMP-001
type: assumption
status: active
depends_on: []
code_refs:
  - pkg/service.go
---
# Empirical assumption
`)
	writeDocFile(t, repo, "docs/specs/SPEC-001.md", `---
id: SPEC-001
type: spec
status: active
depends_on:
  - ASSUMP-001
code_refs:
  - pkg/helper_link.go
---
# Spec depending on ASSUMP-001
`)
	// Non-frontmatter markdown file should be skipped.
	writeDocFile(t, repo, "docs/README.md", "# Plain guide without frontmatter\n")
	// Frontmatter without id key should be skipped.
	writeDocFile(t, repo, "docs/guide.md", "---\ntitle: \"Guide\"\nauthor: \"team\"\n---\n# Non-graph frontmatter\n")
	// Hidden directory should be skipped even with malformed markdown.
	writeDocFile(t, repo, "docs/.hidden/ignored.md", "---\nunterminated frontmatter\n")

	outPath := filepath.Join(repo, "out", "receipt.json")
	code := run([]string{
		"assumption-graph",
		"--repo", repo,
		"--dirs", "docs",
		"--schemas", schemasDir(t),
		"--require-nodes",
		"--out", outPath,
	})
	if code != gate.ExitVerified {
		t.Fatalf("expected exit 0 VERIFIED for valid DAG, got %d", code)
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read receipt: %v", err)
	}
	var rec gate.Receipt
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("unmarshal receipt: %v", err)
	}
	if rec.Check != "assumption-graph" || rec.OverallStatus != gate.StatusVerified || !strings.HasPrefix(rec.ReceiptSHA256, "sha256:") {
		t.Fatalf("unexpected receipt metadata: %+v", rec)
	}

	r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
		RepoDir:      repo,
		Dirs:         []string{"docs"},
		SchemaDir:    schemasDir(t),
		RequireNodes: true,
	})
	if r.ExitCode != gate.ExitVerified {
		t.Fatalf("expected VERIFIED, got %+v", r)
	}
	det := r.Details.(gate.AssumptionGraphDetails)
	if det.NodesChecked != 2 {
		t.Fatalf("expected nodes_checked=2, got %d (%+v)", det.NodesChecked, det)
	}
	if strings.Join(det.NodeIDs, ",") != "ASSUMP-001,SPEC-001" {
		t.Fatalf("expected sorted node_ids [ASSUMP-001, SPEC-001], got %v", det.NodeIDs)
	}
}

func TestAssumptionGraphDuplicateIDsAndDanglingDepends(t *testing.T) {
	t.Run("duplicate IDs", func(t *testing.T) {
		repo := t.TempDir()
		doc := "---\nid: ASSUMP-001\ntype: assumption\nstatus: active\ndepends_on: []\n---\n# A\n"
		writeDocFile(t, repo, "docs/a.md", doc)
		writeDocFile(t, repo, "docs/b.md", doc)

		r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:   repo,
			Dirs:      []string{"docs"},
			SchemaDir: schemasDir(t),
		})
		if r.ExitCode != gate.ExitFail || r.OverallStatus != gate.StatusFail {
			t.Fatalf("expected FAIL (exit 1) for duplicate IDs, got %+v", r)
		}
		det := r.Details.(gate.AssumptionGraphDetails)
		if len(det.DuplicateIDs) != 1 || !strings.Contains(det.DuplicateIDs[0], "ASSUMP-001") {
			t.Fatalf("expected duplicate_ids entry for ASSUMP-001, got %v", det.DuplicateIDs)
		}
	})

	t.Run("dangling depends_on", func(t *testing.T) {
		repo := t.TempDir()
		writeDocFile(t, repo, "docs/spec.md", "---\nid: SPEC-001\ntype: spec\nstatus: active\ndepends_on:\n  - ASSUMP-404\n---\n# Spec\n")

		r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:   repo,
			Dirs:      []string{"docs"},
			SchemaDir: schemasDir(t),
		})
		if r.ExitCode != gate.ExitFail {
			t.Fatalf("expected FAIL (exit 1) for dangling depends_on, got %+v", r)
		}
		det := r.Details.(gate.AssumptionGraphDetails)
		if len(det.DanglingDependsOn) != 1 || det.DanglingDependsOn[0] != "SPEC-001 -> ASSUMP-404" {
			t.Fatalf("expected dangling_depends_on [SPEC-001 -> ASSUMP-404], got %v", det.DanglingDependsOn)
		}
	})
}

func TestAssumptionGraphCyclesAndSelfLoop(t *testing.T) {
	t.Run("multi-node cycle", func(t *testing.T) {
		repo := t.TempDir()
		writeDocFile(t, repo, "docs/a.md", "---\nid: ADR-001\ntype: adr\nstatus: active\ndepends_on:\n  - ADR-002\n---\n# A\n")
		writeDocFile(t, repo, "docs/b.md", "---\nid: ADR-002\ntype: adr\nstatus: active\ndepends_on:\n  - ADR-001\n---\n# B\n")

		r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:   repo,
			Dirs:      []string{"docs"},
			SchemaDir: schemasDir(t),
		})
		if r.ExitCode != gate.ExitFail {
			t.Fatalf("expected FAIL on cycle, got %+v", r)
		}
		det := r.Details.(gate.AssumptionGraphDetails)
		if len(det.Cycles) == 0 || !strings.Contains(det.Cycles[0], "ADR-001 -> ADR-002 -> ADR-001") {
			t.Fatalf("expected cycle ADR-001 -> ADR-002 -> ADR-001, got %v", det.Cycles)
		}
	})

	t.Run("self-loop", func(t *testing.T) {
		repo := t.TempDir()
		writeDocFile(t, repo, "docs/self.md", "---\nid: ASSUMP-001\ntype: assumption\nstatus: active\ndepends_on:\n  - ASSUMP-001\n---\n# Self\n")

		r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:   repo,
			Dirs:      []string{"docs"},
			SchemaDir: schemasDir(t),
		})
		if r.ExitCode != gate.ExitFail {
			t.Fatalf("expected FAIL on self-loop, got %+v", r)
		}
		det := r.Details.(gate.AssumptionGraphDetails)
		if len(det.Cycles) != 1 || det.Cycles[0] != "ASSUMP-001 -> ASSUMP-001" {
			t.Fatalf("expected self-loop cycle ASSUMP-001 -> ASSUMP-001, got %v", det.Cycles)
		}
	})
}

func TestAssumptionGraphBrokenAndEscapingCodeRefs(t *testing.T) {
	parent := t.TempDir()
	outsideFile := filepath.Join(parent, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(parent, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(repo, "pkg", "escape.txt")
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Fatalf("symlink escape setup: %v", err)
	}

	writeDocFile(t, repo, "docs/a.md", fmt.Sprintf(`---
id: ASSUMP-001
type: assumption
status: active
depends_on: []
code_refs:
  - missing/file.go
  - ../secret.txt
  - .
  - %s
  - pkg/escape.txt
---
# Bad code refs
`, outsideFile))

	r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
		RepoDir:   repo,
		Dirs:      []string{"docs"},
		SchemaDir: schemasDir(t),
	})
	if r.ExitCode != gate.ExitFail {
		t.Fatalf("expected FAIL on broken/escaping code_refs, got %+v", r)
	}
	det := r.Details.(gate.AssumptionGraphDetails)
	if len(det.BrokenCodeRefs) != 5 {
		t.Fatalf("expected 5 broken code_refs (missing, .., ., absolute, symlink escape), got %d: %v", len(det.BrokenCodeRefs), det.BrokenCodeRefs)
	}
}

func TestAssumptionGraphInvalidationProvenanceAndTransitiveChains(t *testing.T) {
	t.Run("missing or blank invalidated_by fails with exit 1", func(t *testing.T) {
		repo := t.TempDir()
		writeDocFile(t, repo, "docs/a.md", "---\nid: ASSUMP-001\ntype: assumption\nstatus: invalidated\ndepends_on: []\n---\n# Missing\n")
		writeDocFile(t, repo, "docs/b.md", "---\nid: ASSUMP-002\ntype: assumption\nstatus: invalidated\ndepends_on: []\ninvalidated_by: null\n---\n# Null\n")
		writeDocFile(t, repo, "docs/c.md", "---\nid: ASSUMP-003\ntype: assumption\nstatus: invalidated\ndepends_on: []\ninvalidated_by: \"   \"\n---\n# Blank\n")

		r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:   repo,
			Dirs:      []string{"docs"},
			SchemaDir: schemasDir(t),
		})
		if r.ExitCode != gate.ExitFail || r.OverallStatus != gate.StatusFail {
			t.Fatalf("expected FAIL (exit 1) for missing/blank invalidated_by, got %+v", r)
		}
		det := r.Details.(gate.AssumptionGraphDetails)
		if len(det.MissingInvalidatedBy) != 3 {
			t.Fatalf("expected 3 missing_invalidated_by entries, got %v", det.MissingInvalidatedBy)
		}
	})

	t.Run("transitive reverse-BFS including through superseded intermediate", func(t *testing.T) {
		repo := t.TempDir()
		writeDocFile(t, repo, "pkg/code.go", "package pkg\n")
		writeDocFile(t, repo, "docs/assump.md", `---
id: ASSUMP-001
type: assumption
status: invalidated
depends_on: []
invalidated_by: "PM-2026-0001"
---
# Falsified assumption
`)
		writeDocFile(t, repo, "docs/adr.md", `---
id: ADR-001
type: adr
status: superseded
depends_on:
  - ASSUMP-001
---
# Intermediate superseded ADR
`)
		writeDocFile(t, repo, "docs/spec.md", `---
id: SPEC-001
type: spec
status: active
depends_on:
  - ADR-001
code_refs:
  - pkg/code.go
---
# Active spec still depending on retired chain
`)
		writeDocFile(t, repo, "docs/retired.md", `---
id: SPEC-002
type: spec
status: invalidated
depends_on:
  - ASSUMP-001
invalidated_by: "PM-2026-0001"
---
# Already invalidated downstream spec
`)

		r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:   repo,
			Dirs:      []string{"docs"},
			SchemaDir: schemasDir(t),
		})
		if r.ExitCode != gate.ExitFail {
			t.Fatalf("expected FAIL on transitive invalidated chain, got %+v", r)
		}
		det := r.Details.(gate.AssumptionGraphDetails)
		want := "ASSUMP-001 (invalidated) -> ADR-001 (superseded) -> SPEC-001 (active) [code: pkg/code.go]"
		if len(det.InvalidatedChains) != 1 || det.InvalidatedChains[0] != want {
			t.Fatalf("expected invalidated_chains=[%q], got %v", want, det.InvalidatedChains)
		}
	})

	t.Run("fully reconciled invalidated subtree passes", func(t *testing.T) {
		repo := t.TempDir()
		writeDocFile(t, repo, "docs/assump.md", "---\nid: ASSUMP-001\ntype: assumption\nstatus: invalidated\ndepends_on: []\ninvalidated_by: \"PM-1\"\n---\n# A\n")
		writeDocFile(t, repo, "docs/spec.md", "---\nid: SPEC-001\ntype: spec\nstatus: superseded\ndepends_on:\n  - ASSUMP-001\n---\n# S\n")

		r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:   repo,
			Dirs:      []string{"docs"},
			SchemaDir: schemasDir(t),
		})
		if r.ExitCode != gate.ExitVerified {
			t.Fatalf("expected VERIFIED when no active node depends on invalidated node, got %+v", r)
		}
	})
}

func TestAssumptionGraphStrictSupersededAndWarnOrphans(t *testing.T) {
	t.Run("strict-superseded default warns without failing vs strict fails", func(t *testing.T) {
		repo := t.TempDir()
		writeDocFile(t, repo, "docs/opt.md", "---\nid: OPT-001\ntype: option\nstatus: superseded\ndepends_on: []\n---\n# Old option\n")
		writeDocFile(t, repo, "docs/adr.md", "---\nid: ADR-001\ntype: adr\nstatus: superseded\ndepends_on:\n  - OPT-001\n---\n# Intermediate superseded\n")
		writeDocFile(t, repo, "docs/spec.md", "---\nid: SPEC-001\ntype: spec\nstatus: active\ndepends_on:\n  - ADR-001\n---\n# Active spec\n")

		// Default: warn (populates superseded_chains, stays VERIFIED exit 0)
		rWarn := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:          repo,
			Dirs:             []string{"docs"},
			SchemaDir:        schemasDir(t),
			StrictSuperseded: false,
		})
		if rWarn.ExitCode != gate.ExitVerified {
			t.Fatalf("expected default mode VERIFIED (exit 0) for superseded dependency, got %+v", rWarn)
		}
		detWarn := rWarn.Details.(gate.AssumptionGraphDetails)
		if len(detWarn.SupersededChains) == 0 {
			t.Fatalf("expected default mode to report warning in superseded_chains, got empty")
		}

		// Strict: FAIL (exit 1)
		rStrict := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:          repo,
			Dirs:             []string{"docs"},
			SchemaDir:        schemasDir(t),
			StrictSuperseded: true,
		})
		if rStrict.ExitCode != gate.ExitFail || rStrict.OverallStatus != gate.StatusFail {
			t.Fatalf("expected --strict-superseded FAIL (exit 1), got %+v", rStrict)
		}
		detStrict := rStrict.Details.(gate.AssumptionGraphDetails)
		if len(detStrict.SupersededChains) < 2 {
			t.Fatalf("expected both direct and transitive superseded_chains, got %v", detStrict.SupersededChains)
		}

		// CLI flag --strict-superseded
		cliCode := run([]string{"assumption-graph", "--repo", repo, "--dirs", "docs", "--schemas", schemasDir(t), "--strict-superseded"})
		if cliCode != gate.ExitFail {
			t.Fatalf("expected CLI --strict-superseded exit 1, got %d", cliCode)
		}
	})

	t.Run("warn-orphans reports non-blocking orphan requirements", func(t *testing.T) {
		repo := t.TempDir()
		writeDocFile(t, repo, "pkg/impl.go", "package pkg\n")
		writeDocFile(t, repo, "docs/req-orphan.md", "---\nid: REQ-001\ntype: requirement\nstatus: active\ndepends_on: []\n---\n# Orphan req\n")
		writeDocFile(t, repo, "docs/req-coded.md", "---\nid: REQ-002\ntype: requirement\nstatus: active\ndepends_on: []\ncode_refs:\n  - pkg/impl.go\n---\n# Req with code_refs\n")
		writeDocFile(t, repo, "docs/req-dep.md", "---\nid: REQ-003\ntype: requirement\nstatus: active\ndepends_on: []\n---\n# Req with downstream dependent\n")
		writeDocFile(t, repo, "docs/spec.md", "---\nid: SPEC-001\ntype: spec\nstatus: active\ndepends_on:\n  - REQ-003\n---\n# Spec\n")
		writeDocFile(t, repo, "docs/assump.md", "---\nid: ASSUMP-001\ntype: assumption\nstatus: active\ndepends_on: []\n---\n# Assumption without dependents is not a requirement\n")

		r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:     repo,
			Dirs:        []string{"docs"},
			SchemaDir:   schemasDir(t),
			WarnOrphans: true,
		})
		if r.ExitCode != gate.ExitVerified {
			t.Fatalf("expected --warn-orphans to remain non-blocking VERIFIED (exit 0), got %+v", r)
		}
		det := r.Details.(gate.AssumptionGraphDetails)
		if len(det.OrphanRequirements) != 1 || !strings.HasPrefix(det.OrphanRequirements[0], "REQ-001 ") {
			t.Fatalf("expected only REQ-001 in orphan_requirements, got %v", det.OrphanRequirements)
		}

		// Without --warn-orphans, orphan_requirements is empty.
		rNoWarn := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:   repo,
			Dirs:      []string{"docs"},
			SchemaDir: schemasDir(t),
		})
		detNoWarn := rNoWarn.Details.(gate.AssumptionGraphDetails)
		if len(detNoWarn.OrphanRequirements) != 0 {
			t.Fatalf("expected empty orphan_requirements when --warn-orphans is false, got %v", detNoWarn.OrphanRequirements)
		}
	})
}

func TestAssumptionGraphInconclusiveExit2Paths(t *testing.T) {
	t.Run("require-nodes fails closed on 0 nodes", func(t *testing.T) {
		repo := t.TempDir()
		writeDocFile(t, repo, "docs/plain.md", "# Plain doc\n")
		writeDocFile(t, repo, "docs/meta.md", "---\ntitle: \"No ID\"\n---\n# Meta doc\n")

		rOptional := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:      repo,
			Dirs:         []string{"docs"},
			SchemaDir:    schemasDir(t),
			RequireNodes: false,
		})
		if rOptional.ExitCode != gate.ExitVerified {
			t.Fatalf("expected VERIFIED when --require-nodes=false on 0 nodes, got %+v", rOptional)
		}

		rReq := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:      repo,
			Dirs:         []string{"docs"},
			SchemaDir:    schemasDir(t),
			RequireNodes: true,
		})
		if rReq.ExitCode != gate.ExitInconclusive || rReq.OverallStatus != gate.StatusInconclusive {
			t.Fatalf("expected INCONCLUSIVE (exit 2) when --require-nodes=true on 0 nodes, got %+v", rReq)
		}
	})

	t.Run("malformed frontmatter and schema violations", func(t *testing.T) {
		cases := []struct {
			name    string
			content string
		}{
			{"unterminated frontmatter", "---\nid: ASSUMP-001\ntype: assumption\n"},
			{"missing trailing newline after closing ---", "---\nid: ASSUMP-001\ntype: assumption\nstatus: active\ndepends_on: []\n---"},
			{"invalid YAML syntax (tabs)", "---\n\tid: ASSUMP-001\n---\n# body\n"},
			{"non-mapping YAML root", "---\n- ASSUMP-001\n---\n# body\n"},
			{"schema violation invalid enum", "---\nid: ASSUMP-001\ntype: bogus\nstatus: active\ndepends_on: []\n---\n# body\n"},
			{"schema violation additional property", "---\nid: ASSUMP-001\ntype: assumption\nstatus: active\ndepends_on: []\nextra: nope\n---\n# body\n"},
			{"schema violation bad id pattern", "---\nid: lowercase-1\ntype: assumption\nstatus: active\ndepends_on: []\n---\n# body\n"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				repo := t.TempDir()
				writeDocFile(t, repo, "docs/bad.md", tc.content)
				r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
					RepoDir:   repo,
					Dirs:      []string{"docs"},
					SchemaDir: schemasDir(t),
				})
				if r.ExitCode != gate.ExitInconclusive || r.OverallStatus != gate.StatusInconclusive {
					t.Fatalf("case %q: expected INCONCLUSIVE (exit 2), got %+v", tc.name, r)
				}
			})
		}
	})

	t.Run("missing dirs and missing schema", func(t *testing.T) {
		repo := t.TempDir()
		rMissingDir := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:   repo,
			Dirs:      []string{"does-not-exist"},
			SchemaDir: schemasDir(t),
		})
		if rMissingDir.ExitCode != gate.ExitInconclusive {
			t.Fatalf("expected INCONCLUSIVE for missing dir, got %+v", rMissingDir)
		}

		writeDocFile(t, repo, "docs/ok.md", "---\nid: ASSUMP-001\ntype: assumption\nstatus: active\ndepends_on: []\n---\n# ok\n")
		rMissingSchema := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:   repo,
			Dirs:      []string{"docs"},
			SchemaDir: filepath.Join(repo, "no-schemas"),
		})
		if rMissingSchema.ExitCode != gate.ExitInconclusive {
			t.Fatalf("expected INCONCLUSIVE for missing schema, got %+v", rMissingSchema)
		}

		rEmptyDirs := run([]string{"assumption-graph", "--repo", repo, "--dirs", "  ", "--schemas", schemasDir(t)})
		if rEmptyDirs != gate.ExitInconclusive {
			t.Fatalf("expected CLI exit 2 for empty --dirs, got %d", rEmptyDirs)
		}
	})
}

func TestAssumptionGraphPropertyReachabilityAndCycleInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(20261206))
	statuses := []string{"active", "superseded", "invalidated"}
	types := []string{"assumption", "requirement", "option", "adr", "spec"}

	for trial := 0; trial < 25; trial++ {
		repo := t.TempDir()
		n := 3 + rng.Intn(6)
		nodeStatus := make([]string, n)
		// Forward edges: i depends on j where j < i (strictly acyclic DAG)
		deps := make([][]int, n)
		for i := 0; i < n; i++ {
			nodeStatus[i] = statuses[rng.Intn(len(statuses))]
			for j := 0; j < i; j++ {
				if rng.Intn(100) < 40 {
					deps[i] = append(deps[i], j)
				}
			}
			id := fmt.Sprintf("NODE-%03d", i)
			var sb strings.Builder
			fmt.Fprintf(&sb, "---\nid: %s\ntype: %s\nstatus: %s\n", id, types[i%len(types)], nodeStatus[i])
			if len(deps[i]) == 0 {
				sb.WriteString("depends_on: []\n")
			} else {
				sb.WriteString("depends_on:\n")
				for _, j := range deps[i] {
					fmt.Fprintf(&sb, "  - NODE-%03d\n", j)
				}
			}
			if nodeStatus[i] == "invalidated" {
				sb.WriteString("invalidated_by: \"PM-GEN-1\"\n")
			}
			sb.WriteString("---\n# generated\n")
			writeDocFile(t, repo, fmt.Sprintf("docs/%s.md", id), sb.String())
		}

		// Independent brute-force reachability oracle: does any active node transitively depend on an invalidated node?
		reach := make([][]bool, n)
		for i := 0; i < n; i++ {
			reach[i] = make([]bool, n)
			for _, j := range deps[i] {
				reach[i][j] = true
			}
		}
		for k := 0; k < n; k++ {
			for i := 0; i < n; i++ {
				if !reach[i][k] {
					continue
				}
				for j := 0; j < n; j++ {
					if reach[k][j] {
						reach[i][j] = true
					}
				}
			}
		}
		wantFail := false
		for i := 0; i < n; i++ {
			if nodeStatus[i] != "active" {
				continue
			}
			for j := 0; j < n; j++ {
				if reach[i][j] && nodeStatus[j] == "invalidated" {
					wantFail = true
				}
			}
		}

		r := gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:      repo,
			Dirs:         []string{"docs"},
			SchemaDir:    schemasDir(t),
			RequireNodes: true,
		})
		if wantFail && r.ExitCode != gate.ExitFail {
			t.Fatalf("trial %d: oracle expected FAIL, got %+v", trial, r)
		}
		if !wantFail && r.ExitCode != gate.ExitVerified {
			t.Fatalf("trial %d: oracle expected VERIFIED, got %+v", trial, r)
		}
		det := r.Details.(gate.AssumptionGraphDetails)
		if len(det.Cycles) != 0 || len(det.DanglingDependsOn) != 0 || len(det.DuplicateIDs) != 0 {
			t.Fatalf("trial %d: unexpected structural errors on valid DAG: %+v", trial, det)
		}
	}
}
