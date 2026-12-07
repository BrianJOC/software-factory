package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/retro"
)

func TestCaptureResolveAndFourStreamDigest(t *testing.T) {
	tmp := t.TempDir()

	// Initialize a real git repo with churn + fixup + revert commits
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit("init", "-b", "main")
	mustWrite(t, filepath.Join(tmp, "internal/server/handler.go"), "package server\n// v1\n")
	runGit("add", ".")
	runGit("commit", "-m", "feat: initial handler")
	mustWrite(t, filepath.Join(tmp, "internal/server/handler.go"), "package server\n// v2\n")
	runGit("add", ".")
	runGit("commit", "-m", "fix: address PR review feedback on tenant check")
	mustWrite(t, filepath.Join(tmp, "internal/server/handler.go"), "package server\n// v3\n")
	runGit("add", ".")
	runGit("commit", "-m", `Revert "feat: broken patch"`)

	// 1. Capture two observations (one repo-scoped, one factory-scoped, with multiline excerpt)
	c1, err := retro.CaptureObservation(tmp, retro.CaptureOptions{
		Source:  "human-pr-review",
		Summary: "PATCH handler missed tenant check",
		Scope:   retro.ScopeRepo,
		Ref:     "PR#42",
		Files:   []string{"internal/server/handler.go"},
		Tags:    []string{"auth"},
		Excerpt: "Reviewer noted:\nPATCH /items/:id bypassed tenant_id guard.",
	})
	if err != nil {
		t.Fatalf("CaptureObservation c1 failed: %v", err)
	}
	c2, err := retro.CaptureObservation(tmp, retro.CaptureOptions{
		Source:  "external-review",
		Summary: "Factory audit missed custom linter config",
		Scope:   retro.ScopeFactory,
		Ref:     "external-audit-1",
		Tags:    []string{"auth", "factory-gate"},
	})
	if err != nil {
		t.Fatalf("CaptureObservation c2 failed: %v", err)
	}
	c3, err := retro.CaptureObservation(tmp, retro.CaptureOptions{
		Source:  "agent-friction",
		Summary: "One-off typo in comment",
		Scope:   retro.ScopeRepo,
		Tags:    []string{"typo"},
	})
	if err != nil {
		t.Fatalf("CaptureObservation c3 failed: %v", err)
	}

	// Resolve c3 as dismissed so it drops from open digest
	if _, err := retro.ResolveObservation(tmp, retro.ResolveOptions{
		ObsID:  c3.ObsID,
		Status: retro.StatusDismissed,
		Reason: "One-off typo; does not warrant a rule",
	}); err != nil {
		t.Fatalf("ResolveObservation dismissed failed: %v", err)
	}
	// Graduated without --pm must fail
	if _, err := retro.ResolveObservation(tmp, retro.ResolveOptions{
		ObsID:  c1.ObsID,
		Status: retro.StatusGraduated,
		Reason: "missing pm",
	}); err == nil {
		t.Fatalf("expected error resolving graduated without postmortem_id")
	}

	// 2. Seed verdict with candidate_rule
	verdictJSON := `{
  "reviewer": "review-principles",
  "verdict": "CHALLENGE",
  "findings": [
    {
      "id": "F-1",
      "category": "auth",
      "severity": "high",
      "path": "internal/server/handler.go",
      "message": "Tenant check missing",
      "candidate_rule": "Require tenant helper on all mutating handlers"
    }
  ]
}`
	mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/pr42.json"), verdictJSON)

	// 3. Seed run audit retry signal
	mustWrite(t, filepath.Join(tmp, ".trellis/runs/run-1/audit.jsonl"),
		`{"event":"GATE_FAILED_RETRY","stage_id":"verify_gates","detail":"diff-integrity failed","timestamp":"2026-12-01T00:00:00Z"}`+"\n")

	// 4. Seed postmortem exceeding 15% recurrence threshold
	pmYAML := `schema_version: "1.0.0"
postmortem_id: "PM-2026-0001"
trigger_source: "repeated_review_comment"
recurrence_count: 4
linked_traces:
  - session_id: "s1"
    pr_url: "https://example.invalid/pull/1"
    fault_edit_index: 5
    ghost_nodes:
      - "constraints.md"
root_cause_class: "ignored_convention"
pyramid_routing:
  target_layer: "prose_last_resort"
  prose_bloating_rejected_reason: "Initially prose."
  permanent_artifacts:
    - kind: "minimal_prose"
      path: "constraints.md"
      remediation_message: "Always check tenant."
proof_and_retirement:
  holdout_split_pct: 20
  scorecard_metrics:
    triggered_count: 10
    recurred_count: 3
    prevented_count: 7
  review_after_days: 30
  retirement_rule: "Escalate if > 15%."
  approved_by: "brian"
`
	mustWrite(t, filepath.Join(tmp, ".trellis/postmortems/PM-2026-0001.yaml"), pmYAML)

	// Build full 4-stream digest via CLI
	digestOut := filepath.Join(tmp, ".trellis/tmp/retro-digest.json")
	if code := run([]string{"digest", "--target", tmp, "--since", "14d", "--out", digestOut}); code != 0 {
		t.Fatalf("digest CLI exited %d", code)
	}
	raw, err := os.ReadFile(digestOut)
	if err != nil {
		t.Fatal(err)
	}
	var d retro.RetroDigest
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}

	if len(d.OpenObservations) != 2 {
		t.Fatalf("expected 2 open observations (dismissed excluded), got %d", len(d.OpenObservations))
	}
	if len(d.VerdictSignals) != 1 || len(d.RunAuditSignals) != 1 {
		t.Fatalf("expected 1 verdict signal and 1 run audit signal, got verdicts=%d runs=%d", len(d.VerdictSignals), len(d.RunAuditSignals))
	}
	if len(d.GitSignals) != 2 || len(d.HighChurnFiles) != 1 || d.HighChurnFiles[0].Touches != 3 {
		t.Fatalf("expected 2 git signals (fixup+revert) and 1 high-churn file (3 touches), got git=%+v churn=%+v", d.GitSignals, d.HighChurnFiles)
	}
	if len(d.RetirementAlerts) != 1 || d.RetirementAlerts[0].PostmortemID != "PM-2026-0001" {
		t.Fatalf("expected 1 retirement alert for PM-2026-0001, got %+v", d.RetirementAlerts)
	}
	// Top cluster should be tag:auth with 3 signals (c1 + c2 + verdict) and mixed scope
	if len(d.CandidateClusters) == 0 || d.CandidateClusters[0].ClusterKey != "tag:auth" || d.CandidateClusters[0].SignalCount != 3 || d.CandidateClusters[0].ScopeHint != "mixed" {
		t.Fatalf("expected top cluster tag:auth (signals=3, scope=mixed), got %+v", d.CandidateClusters)
	}

	// Graduate c1 with PM-2026-0002 and verify list filtering
	if _, err := retro.ResolveObservation(tmp, retro.ResolveOptions{
		ObsID:        c1.ObsID,
		Status:       retro.StatusGraduated,
		PostmortemID: "PM-2026-0002",
		Reason:       "Graduated to arch/handler lint rule",
	}); err != nil {
		t.Fatalf("ResolveObservation graduated failed: %v", err)
	}
	if _, err := retro.ResolveObservation(tmp, retro.ResolveOptions{
		ObsID:       c2.ObsID,
		Status:      retro.StatusWatching,
		ReviewAfter: "14d",
		Reason:      "Watch for second occurrence before upstreaming",
	}); err != nil {
		t.Fatalf("ResolveObservation watching failed: %v", err)
	}
	d2, err := retro.BuildRetroDigest(tmp, retro.DigestOptions{Since: "14d"})
	if err != nil {
		t.Fatal(err)
	}
	if len(d2.OpenObservations) != 0 || len(d2.WatchObservations) != 1 {
		t.Fatalf("expected 0 open and 1 watching after triage, got open=%d watching=%d", len(d2.OpenObservations), len(d2.WatchObservations))
	}
}

func TestDigestInvalidatedAssumptions(t *testing.T) {
	t.Run("missing docs dir returns empty slice", func(t *testing.T) {
		tmp := t.TempDir()

		d, err := retro.BuildRetroDigest(tmp, retro.DigestOptions{Since: "14d"})
		if err != nil {
			t.Fatalf("BuildRetroDigest failed: %v", err)
		}
		if d.InvalidatedAssumptions == nil {
			t.Fatalf("expected non-nil empty InvalidatedAssumptions slice, got nil")
		}
		if len(d.InvalidatedAssumptions) != 0 {
			t.Fatalf("expected 0 invalidated assumptions, got %+v", d.InvalidatedAssumptions)
		}

		digestOut := filepath.Join(tmp, "digest.json")
		stdout, code := captureStdout(t, func() int {
			return run([]string{"digest", "--target", tmp, "--out", digestOut})
		})
		if code != 0 {
			t.Fatalf("digest CLI exited %d", code)
		}
		raw, err := os.ReadFile(digestOut)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"invalidated_assumptions": []`) {
			t.Fatalf("expected JSON output to serialize empty invalidated_assumptions array, got:\n%s", string(raw))
		}
		if !strings.Contains(stdout, "invalidated_assumptions=0") {
			t.Fatalf("expected summary line to contain invalidated_assumptions=0, got:\n%s", stdout)
		}
		if strings.Contains(stdout, "! INVALIDATED") {
			t.Fatalf("did not expect ! INVALIDATED lines when empty, got:\n%s", stdout)
		}
	})

	t.Run("collects sorted invalidated nodes and skips non-matching or malformed docs", func(t *testing.T) {
		tmp := t.TempDir()

		// Out-of-order invalidated nodes (including same ID at two paths) to test ID then Path sorting.
		mustWrite(t, filepath.Join(tmp, "docs/assumptions/ASSUMP-002-b.md"), `---
id: ASSUMP-002
type: assumption
status: invalidated
depends_on: []
code_refs:
  - internal/foo.go
invalidated_by: PM-2026-0002
---
# Falsified assumption 2
`)
		mustWrite(t, filepath.Join(tmp, "docs/assumptions/nested/ASSUMP-001-z.md"), `---
id: ASSUMP-001
type: assumption
status: invalidated
depends_on: []
code_refs:
  - cmd/bar/main.go
  - Makefile
invalidated_by: PM-2026-0001
---
# Falsified assumption 1 (nested)
`)
		mustWrite(t, filepath.Join(tmp, "docs/assumptions/ASSUMP-001-a.md"), `---
id: ASSUMP-001
type: assumption
status: invalidated
depends_on: []
invalidated_by: PM-2026-0000
---
# Falsified assumption 1 (root)
`)

		// Non-invalidated, missing-id, non-frontmatter, malformed, and non-.md files must be skipped gracefully.
		mustWrite(t, filepath.Join(tmp, "docs/assumptions/ASSUMP-003-active.md"), `---
id: ASSUMP-003
type: assumption
status: active
depends_on: []
---
# Active assumption
`)
		mustWrite(t, filepath.Join(tmp, "docs/assumptions/ASSUMP-004-superseded.md"), `---
id: ASSUMP-004
type: assumption
status: superseded
depends_on: []
---
# Superseded assumption
`)
		mustWrite(t, filepath.Join(tmp, "docs/specs/no-frontmatter.md"), "# Plain doc without frontmatter\n")
		mustWrite(t, filepath.Join(tmp, "docs/specs/no-id.md"), `---
type: assumption
status: invalidated
invalidated_by: PM-2026-9999
---
# Missing id
`)
		mustWrite(t, filepath.Join(tmp, "docs/specs/unterminated.md"), "---\nid: ASSUMP-999\nstatus: invalidated\n")
		mustWrite(t, filepath.Join(tmp, "docs/specs/bad-yaml.md"), "---\n\tbad: [unterminated\n---\n")
		mustWrite(t, filepath.Join(tmp, "docs/specs/seq-root.md"), "---\n- item1\n- item2\n---\n")
		mustWrite(t, filepath.Join(tmp, "docs/assumptions/ignored.txt"), "---\nid: ASSUMP-888\nstatus: invalidated\n---\n")

		// Check JSON output via --json CLI flag
		jsonStdout, code := captureStdout(t, func() int {
			return run([]string{"digest", "--target", tmp, "--json"})
		})
		if code != 0 {
			t.Fatalf("digest --json exited %d", code)
		}
		var d retro.RetroDigest
		if err := json.Unmarshal([]byte(jsonStdout), &d); err != nil {
			t.Fatalf("unmarshal digest JSON: %v\nraw:\n%s", err, jsonStdout)
		}

		want := []retro.InvalidatedAssumption{
			{
				ID:            "ASSUMP-001",
				Type:          "assumption",
				Path:          "docs/assumptions/ASSUMP-001-a.md",
				InvalidatedBy: "PM-2026-0000",
			},
			{
				ID:            "ASSUMP-001",
				Type:          "assumption",
				Path:          "docs/assumptions/nested/ASSUMP-001-z.md",
				InvalidatedBy: "PM-2026-0001",
				CodeRefs:      []string{"cmd/bar/main.go", "Makefile"},
			},
			{
				ID:            "ASSUMP-002",
				Type:          "assumption",
				Path:          "docs/assumptions/ASSUMP-002-b.md",
				InvalidatedBy: "PM-2026-0002",
				CodeRefs:      []string{"internal/foo.go"},
			},
		}
		if !reflect.DeepEqual(d.InvalidatedAssumptions, want) {
			t.Fatalf("InvalidatedAssumptions mismatch:\ngot:  %+v\nwant: %+v", d.InvalidatedAssumptions, want)
		}

		// Check human-readable CLI output
		humanOut, code := captureStdout(t, func() int {
			return run([]string{"digest", "--target", tmp})
		})
		if code != 0 {
			t.Fatalf("digest CLI exited %d", code)
		}
		for _, expected := range []string{
			"invalidated_assumptions=3",
			"! INVALIDATED ASSUMP-001 (docs/assumptions/ASSUMP-001-a.md): invalidated_by=PM-2026-0000",
			"! INVALIDATED ASSUMP-001 (docs/assumptions/nested/ASSUMP-001-z.md): invalidated_by=PM-2026-0001",
			"! INVALIDATED ASSUMP-002 (docs/assumptions/ASSUMP-002-b.md): invalidated_by=PM-2026-0002",
		} {
			if !strings.Contains(humanOut, expected) {
				t.Errorf("expected human output to contain %q, got:\n%s", expected, humanOut)
			}
		}
		for _, unexpected := range []string{"ASSUMP-003", "ASSUMP-004", "ASSUMP-888", "ASSUMP-999"} {
			if strings.Contains(humanOut, unexpected) {
				t.Errorf("did not expect human output to contain %q, got:\n%s", unexpected, humanOut)
			}
		}
	})
}

func captureStdout(t *testing.T, fn func() int) (string, int) {
	t.Helper()
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	code := fn()
	_ = w.Close()
	os.Stdout = origStdout
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatalf("read captured stdout: %v", err)
	}
	_ = r.Close()
	return buf.String(), code
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
