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

func TestDigestCanonicalAndLegacyVerdicts(t *testing.T) {
	canonicalVerdict := func(verdictID, skill, verdict, findingsJSON string) string {
		return `{
  "schema_version": "1.0.0",
  "verdict_id": "` + verdictID + `",
  "ticket_id": "tkt-0003",
  "spec_hash": "sha256:58ec53293e446853ad9cdd8e85f823c2cb367e18da499c03a6a060e3dbceb6fe",
  "evaluated_commit_sha": "abcdef1234567",
  "evidence_packet_sha256": "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "reviewer": {
    "skill": "` + skill + `",
    "kind": "cross_model_agent",
    "model": "test-model",
    "isolation_mode": "read_only_ephemeral_fresh_context",
    "builder_reasoning_stripped": true,
    "review_axis": ["correctness"]
  },
  "verdict": "` + verdict + `",
  "cycle_index": 1,
  "max_cycles": 3,
  "certance_gates": {
    "G1_provenance": {"status": "PASS", "waivable": false, "detail": "ok"},
    "G2_test_integrity": {"status": "PASS", "detail": "ok"},
    "G3_behavioral_evidence": {"status": "PASS", "detail": "ok"},
    "G4_contract_check": {"status": "PASS", "detail": "ok"},
    "G5_blast_radius": {"status": "PASS", "detail": "ok"}
  },
  "decision_coverage": {"DEC-005": "VERIFIED"},
  "findings": ` + findingsJSON + `,
  "expires_on_commit_change": true
}`
	}

	t.Run("canonical CHALLENGE and BLOCK findings decode reviewer.skill, location, claim, and candidate_rule", func(t *testing.T) {
		tmp := t.TempDir()
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/01-challenge.json"), canonicalVerdict(
			"VRD-0001",
			"review-skeptic",
			"CHALLENGE",
			`[
    {
      "id": "FND-01",
      "severity": "challenge",
      "category": "boundaries",
      "location": "internal/gate/diff_integrity.go:42",
      "grounded_by": "diff hunk",
      "claim": "Prefix match skipped leading dot-slash",
      "remediation": "Normalize diff paths before prefix check",
      "candidate_rule": "Require path normalization helper in gate checks"
    }
  ]`,
		))
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/02-block.json"), canonicalVerdict(
			"VRD-0002",
			"review-principles",
			"BLOCK",
			`[
    {
      "id": "FND-02",
      "severity": "blocking",
      "category": "schema-compat",
      "location": "internal/retro/digest.go:181",
      "grounded_by": "schemas/verdict.schema.json",
      "claim": "Flat string reviewer drops canonical verdicts",
      "remediation": "Decode reviewer via json.RawMessage",
      "candidate_rule": null
    }
  ]`,
		))

		d, err := retro.BuildRetroDigest(tmp, retro.DigestOptions{Since: "14d"})
		if err != nil {
			t.Fatalf("BuildRetroDigest failed: %v", err)
		}
		want := []retro.VerdictSignal{
			{
				File:          ".trellis/verdicts/01-challenge.json",
				Reviewer:      "review-skeptic",
				Verdict:       "CHALLENGE",
				FindingID:     "FND-01",
				Category:      "boundaries",
				Severity:      "challenge",
				Path:          "internal/gate/diff_integrity.go:42",
				Message:       "Prefix match skipped leading dot-slash",
				CandidateRule: "Require path normalization helper in gate checks",
			},
			{
				File:          ".trellis/verdicts/02-block.json",
				Reviewer:      "review-principles",
				Verdict:       "BLOCK",
				FindingID:     "FND-02",
				Category:      "schema-compat",
				Severity:      "blocking",
				Path:          "internal/retro/digest.go:181",
				Message:       "Flat string reviewer drops canonical verdicts",
				CandidateRule: "",
			},
		}
		if !reflect.DeepEqual(d.VerdictSignals, want) {
			t.Fatalf("VerdictSignals mismatch:\ngot:  %+v\nwant: %+v", d.VerdictSignals, want)
		}
	})

	t.Run("canonical PASS verdicts emit only findings with non-empty candidate_rule", func(t *testing.T) {
		tmp := t.TempDir()
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/01-pass-with-rule.json"), canonicalVerdict(
			"VRD-0003",
			"review-principles",
			"PASS",
			`[
    {
      "id": "FND-01",
      "severity": "advisory",
      "category": "hygiene",
      "location": "internal/retro/digest.go:200",
      "grounded_by": "code review",
      "claim": "Advisory note with candidate rule",
      "remediation": "Add lint check",
      "candidate_rule": "Enforce canonical verdict decoding"
    },
    {
      "id": "FND-02",
      "severity": "advisory",
      "category": "hygiene",
      "location": "internal/retro/digest.go:210",
      "grounded_by": "code review",
      "claim": "Advisory note without candidate rule",
      "remediation": "None",
      "candidate_rule": null
    }
  ]`,
		))
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/02-pass-null-rule.json"), canonicalVerdict(
			"VRD-0004",
			"review-skeptic",
			"PASS",
			`[
    {
      "id": "FND-03",
      "severity": "advisory",
      "category": "hygiene",
      "location": "internal/retro/digest.go:215",
      "grounded_by": "code review",
      "claim": "Purely informational",
      "remediation": "None",
      "candidate_rule": null
    }
  ]`,
		))
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/03-pass-empty.json"), canonicalVerdict(
			"VRD-0005",
			"review-north-star",
			"PASS",
			`[]`,
		))

		d, err := retro.BuildRetroDigest(tmp, retro.DigestOptions{Since: "14d"})
		if err != nil {
			t.Fatalf("BuildRetroDigest failed: %v", err)
		}
		want := []retro.VerdictSignal{
			{
				File:          ".trellis/verdicts/01-pass-with-rule.json",
				Reviewer:      "review-principles",
				Verdict:       "PASS",
				FindingID:     "FND-01",
				Category:      "hygiene",
				Severity:      "advisory",
				Path:          "internal/retro/digest.go:200",
				Message:       "Advisory note with candidate rule",
				CandidateRule: "Enforce canonical verdict decoding",
			},
		}
		if !reflect.DeepEqual(d.VerdictSignals, want) {
			t.Fatalf("VerdictSignals mismatch:\ngot:  %+v\nwant: %+v", d.VerdictSignals, want)
		}
	})

	t.Run("canonical BLOCK and CHALLENGE with empty findings emit top-level verdict signal", func(t *testing.T) {
		tmp := t.TempDir()
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/01-block-empty.json"), canonicalVerdict(
			"VRD-0006",
			"review-north-star",
			"BLOCK",
			`[]`,
		))
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/02-challenge-empty.json"), canonicalVerdict(
			"VRD-0007",
			"review-skeptic",
			"CHALLENGE",
			`[]`,
		))

		d, err := retro.BuildRetroDigest(tmp, retro.DigestOptions{Since: "14d"})
		if err != nil {
			t.Fatalf("BuildRetroDigest failed: %v", err)
		}
		want := []retro.VerdictSignal{
			{
				File:     ".trellis/verdicts/01-block-empty.json",
				Reviewer: "review-north-star",
				Verdict:  "BLOCK",
			},
			{
				File:     ".trellis/verdicts/02-challenge-empty.json",
				Reviewer: "review-skeptic",
				Verdict:  "CHALLENGE",
			},
		}
		if !reflect.DeepEqual(d.VerdictSignals, want) {
			t.Fatalf("VerdictSignals mismatch:\ngot:  %+v\nwant: %+v", d.VerdictSignals, want)
		}
		clusterKeys := map[string]bool{}
		for _, c := range d.CandidateClusters {
			clusterKeys[c.ClusterKey] = true
		}
		if !clusterKeys["verdict:review-north-star"] || !clusterKeys["verdict:review-skeptic"] {
			t.Fatalf("expected verdict clusters for review-north-star and review-skeptic, got %+v", d.CandidateClusters)
		}
	})

	t.Run("mixed canonical and legacy directory, field precedence, fallback reviewer, and malformed files", func(t *testing.T) {
		tmp := t.TempDir()
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/01-legacy.json"), `{
  "reviewer": "review-principles",
  "verdict": "CHALLENGE",
  "findings": [
    {
      "id": "F-LEGACY",
      "category": "auth",
      "severity": "high",
      "path": "internal/server/handler.go",
      "message": "Legacy message",
      "candidate_rule": "Legacy rule"
    }
  ]
}`)
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/02-canonical.json"), canonicalVerdict(
			"VRD-0008",
			"review-skeptic",
			"CHALLENGE",
			`[
    {
      "id": "FND-08",
      "severity": "challenge",
      "category": "auth",
      "location": "internal/server/handler.go:99",
      "grounded_by": "diff",
      "claim": "Canonical claim",
      "remediation": "Add check",
      "candidate_rule": "Canonical rule"
    }
  ]`,
		))
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/03-precedence.json"), `{
  "reviewer": {"skill": "  review-principles  "},
  "verdict": "CHALLENGE",
  "findings": [
    {
      "id": "F-PREC",
      "category": "precedence",
      "severity": "challenge",
      "path": "legacy/path.go",
      "location": "canonical/location.go:10",
      "message": "legacy message wins",
      "claim": "canonical claim loses",
      "candidate_rule": ""
    }
  ]
}`)
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/04-null-reviewer.json"), `{
  "reviewer": null,
  "verdict": "BLOCK",
  "findings": []
}`)
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/05-numeric-reviewer.json"), `{
  "reviewer": 42,
  "verdict": "BLOCK",
  "findings": []
}`)
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/06-missing-reviewer.json"), `{
  "verdict": "BLOCK",
  "findings": []
}`)
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/07-malformed.json"), `{not valid json`)
		mustWrite(t, filepath.Join(tmp, ".trellis/verdicts/08-empty-verdict.json"), `{"reviewer": "review-skeptic", "verdict": "   ", "findings": []}`)

		d, err := retro.BuildRetroDigest(tmp, retro.DigestOptions{Since: "14d"})
		if err != nil {
			t.Fatalf("BuildRetroDigest failed: %v", err)
		}
		want := []retro.VerdictSignal{
			{
				File:          ".trellis/verdicts/01-legacy.json",
				Reviewer:      "review-principles",
				Verdict:       "CHALLENGE",
				FindingID:     "F-LEGACY",
				Category:      "auth",
				Severity:      "high",
				Path:          "internal/server/handler.go",
				Message:       "Legacy message",
				CandidateRule: "Legacy rule",
			},
			{
				File:          ".trellis/verdicts/02-canonical.json",
				Reviewer:      "review-skeptic",
				Verdict:       "CHALLENGE",
				FindingID:     "FND-08",
				Category:      "auth",
				Severity:      "challenge",
				Path:          "internal/server/handler.go:99",
				Message:       "Canonical claim",
				CandidateRule: "Canonical rule",
			},
			{
				File:          ".trellis/verdicts/03-precedence.json",
				Reviewer:      "review-principles",
				Verdict:       "CHALLENGE",
				FindingID:     "F-PREC",
				Category:      "precedence",
				Severity:      "challenge",
				Path:          "legacy/path.go",
				Message:       "legacy message wins",
				CandidateRule: "",
			},
			{
				File:     ".trellis/verdicts/04-null-reviewer.json",
				Reviewer: "",
				Verdict:  "BLOCK",
			},
			{
				File:     ".trellis/verdicts/05-numeric-reviewer.json",
				Reviewer: "",
				Verdict:  "BLOCK",
			},
			{
				File:     ".trellis/verdicts/06-missing-reviewer.json",
				Reviewer: "",
				Verdict:  "BLOCK",
			},
		}
		if !reflect.DeepEqual(d.VerdictSignals, want) {
			t.Fatalf("VerdictSignals mismatch:\ngot:  %+v\nwant: %+v", d.VerdictSignals, want)
		}
		var authCluster *retro.WeedCluster
		for i := range d.CandidateClusters {
			if d.CandidateClusters[i].ClusterKey == "tag:auth" {
				authCluster = &d.CandidateClusters[i]
				break
			}
		}
		if authCluster == nil || authCluster.SignalCount != 2 || !reflect.DeepEqual(authCluster.VerdictRefs, []string{".trellis/verdicts/01-legacy.json#F-LEGACY", ".trellis/verdicts/02-canonical.json#FND-08"}) {
			t.Fatalf("expected cluster tag:auth with 2 signals (legacy+canonical), got %+v", d.CandidateClusters)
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
