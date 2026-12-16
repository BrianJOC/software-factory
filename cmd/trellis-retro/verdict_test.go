package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BrianJOC/software-factory/internal/retro"
)

const verdictDir = ".trellis/verdicts/"

func TestDigestVerdictCLI(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "trellis-retro")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	runDigest := func(t *testing.T, root string, wantCode int, args ...string) (string, string) {
		t.Helper()
		cmd := exec.Command(binary, append([]string{"digest", "--target", root, "--since", "HEAD"}, args...)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != wantCode {
			t.Errorf("digest %v: expected exit %d, got %v, stderr %q", args, wantCode, err, stderr.String())
		}
		if strings.Contains(stdout.String()+stderr.String(), "REJECTED") {
			t.Fatal("rejected payload leaked")
		}
		return stdout.String(), stderr.String()
	}

	// Check the wire contract independently of RetroDigest's field types and zero values.
	type issue struct {
		File   string `json:"file"`
		Reason string `json:"reason"`
	}
	checkScan := func(t *testing.T, root string, read, skipped, count int, issues ...issue) retro.RetroDigest {
		t.Helper()
		code := 0
		var diagnostics string
		if len(issues) != 0 {
			code = 2
			for _, i := range issues {
				diagnostics += fmt.Sprintf("verdict scan: %q: %s\n", i.File, i.Reason)
			}
		}
		out := filepath.Join(t.TempDir(), "digest.json")
		stdout, stderr := runDigest(t, root, code, "--json", "--out", out)
		data, err := os.ReadFile(out)
		if err != nil || string(data) != stdout {
			t.Fatalf("--out differs from stdout: %v", err)
		}
		var d retro.RetroDigest
		if err := json.Unmarshal(data, &d); err != nil {
			t.Fatal(err)
		}
		if len(d.VerdictSignals) != count {
			t.Errorf("want %d signals, got %v", count, d.VerdictSignals)
		}
		var wire map[string]any
		if err := json.Unmarshal(data, &wire); err != nil {
			t.Fatal(err)
		}
		wantIssues := []any{}
		for _, i := range issues {
			wantIssues = append(wantIssues, map[string]any{"file": i.File, "reason": i.Reason})
		}
		want := map[string]any{"files_read": float64(read), "files_skipped": float64(skipped), "complete": code == 0, "issues": wantIssues}
		if !reflect.DeepEqual(wire["verdict_scan"], want) {
			t.Errorf("verdict_scan = %v, want %v", wire["verdict_scan"], want)
		}
		text, textErr := runDigest(t, root, code)
		if stderr != diagnostics || textErr != diagnostics {
			t.Errorf("stderr = %q (json), %q (text), want %q", stderr, textErr, diagnostics)
		}
		summary := fmt.Sprintf("verdicts=%d verdict_files_read=%d verdict_files_skipped=%d verdict_scan_complete=%t", count, read, skipped, code == 0)
		if !strings.Contains(text, summary) {
			t.Errorf("expected %q in %q", summary, text)
		}
		return d
	}

	t.Run("current and legacy PASS", func(t *testing.T) {
		root := t.TempDir()
		fixture, err := os.ReadFile("../../internal/retro/testdata/current-pass.json")
		if err != nil {
			t.Fatal(err)
		}
		const legacy = `{"reviewer":"old","verdict":"PASS","findings":[{},{"candidate_rule":null},{"candidate_rule":""},
            {"id":"A","category":"OUTPUT","severity":"advisory","path":"a.go","message":"Extra spaces","candidate_rule":"Trim"}]}`
		const a, b = verdictDir + "a.json", verdictDir + "b.json"
		mustWrite(t, filepath.Join(root, b), legacy)
		mustWrite(t, filepath.Join(root, a), string(fixture))
		mustWrite(t, filepath.Join(root, verdictDir, "nested/test.json"), "ignored")
		mustWrite(t, filepath.Join(root, verdictDir, "test.txt"), "ignored")
		d := checkScan(t, root, 2, 0, 3)
		want := []retro.VerdictSignal{
			{File: a, Reviewer: "review-example", Verdict: "PASS", FindingID: "FND-02", Severity: "advisory", Category: "Output", Path: "report/render.go:7", Message: "Labels vary", CandidateRule: "Check labels"},
			{File: a, Reviewer: "review-example", Verdict: "PASS", FindingID: "FND-01", Severity: "advisory", Category: "Output", Path: "report/text.go:9", Message: "Order varies", CandidateRule: "Check order"},
			{File: b, Reviewer: "old", Verdict: "PASS", FindingID: "A", Severity: "advisory", Category: "OUTPUT", Path: "a.go", Message: "Extra spaces", CandidateRule: "Trim"},
		}
		if !slices.Equal(d.VerdictSignals, want) {
			t.Errorf("signals = %+v", d.VerdictSignals)
		}
		if len(d.CandidateClusters) != 1 || d.CandidateClusters[0].ClusterKey != "tag:output" || d.CandidateClusters[0].SignalCount != 3 ||
			!slices.Equal(d.CandidateClusters[0].VerdictRefs, []string{a + "#FND-01", a + "#FND-02", b + "#A"}) {
			t.Errorf("clusters = %+v", d.CandidateClusters)
		}
		for path, original := range map[string]string{a: string(fixture), b: legacy} {
			if data, err := os.ReadFile(filepath.Join(root, path)); err != nil || string(data) != original {
				t.Errorf("source changed: %s", path)
			}
		}
	})

	for _, verdict := range []string{"CHALLENGE", "BLOCK"} {
		t.Run(verdict, func(t *testing.T) {
			root := t.TempDir()
			const a, b = verdictDir + "a.json", verdictDir + "b.json"
			for _, empty := range []bool{true, false} {
				current := `{"id":"B","location":"x","claim":"b"},{"id":"A","location":"y","claim":"a","candidate_rule":"check"}`
				legacy := `{"id":"C","candidate_rule":"check"},{"id":"D"}`
				ids := []string{"B", "A", "C", "D"}
				if empty {
					current, legacy = "", ""
					ids = []string{"", ""}
				}
				mustWrite(t, filepath.Join(root, a), fmt.Sprintf(`{"reviewer":{"skill":"new"},"verdict":%q,"findings":[%s]}`, verdict, current))
				mustWrite(t, filepath.Join(root, b), fmt.Sprintf(`{"reviewer":"old","verdict":%q,"findings":[%s]}`, verdict, legacy))
				d := checkScan(t, root, 2, 0, len(ids))
				for n, id := range ids {
					file, reviewer := a, "new"
					if n >= len(ids)/2 {
						file, reviewer = b, "old"
					}
					if n >= len(d.VerdictSignals) {
						t.Fatal("missing signal")
					}
					s := d.VerdictSignals[n]
					if s.File != file || s.Reviewer != reviewer || s.Verdict != verdict || s.FindingID != id {
						t.Errorf("signal %d = %+v", n, s)
					}
				}
			}
		})
	}

	t.Run("zero signals", func(t *testing.T) {
		root := t.TempDir()
		checkScan(t, root, 0, 0, 0)
		dir := filepath.Join(root, verdictDir)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		checkScan(t, root, 0, 0, 0)
		mustWrite(t, filepath.Join(dir, "quiet.json"), `{"reviewer":{"skill":"new"},"verdict":"PASS","findings":[
            {"id":"A","location":"x","claim":"y"},{"id":"B","location":"x","claim":"y","candidate_rule":""}]}`)
		checkScan(t, root, 1, 0, 0)
	})

	t.Run("all skipped then mixed", func(t *testing.T) {
		root := t.TempDir()
		const a, b, c, e = verdictDir + "a\n\t.json", verdictDir + "b.json", verdictDir + "c.json", verdictDir + "e.json"
		mustWrite(t, filepath.Join(root, a), `{"REJECTED":`)
		mustWrite(t, filepath.Join(root, b), `{"reviewer":"REJECTED","verdict":"UNKNOWN","findings":[]}`)
		if err := os.Symlink("missing", filepath.Join(root, c)); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(root, e), `{"reviewer":{"skill":"new"},"verdict":"PASS","findings":[
            {"id":"A","location":"x","claim":"REJECTED","candidate_rule":"REJECTED"},{"id":"B","location":"x","claim":2}]}`)
		problems := []issue{{a, "invalid_json"}, {b, "invalid_verdict"}, {c, "read_error"}, {e, "invalid_verdict"}}
		checkScan(t, root, 0, 4, 0, problems...)
		const valid = verdictDir + "d.json"
		mustWrite(t, filepath.Join(root, valid), `{"reviewer":"ok","verdict":"BLOCK","findings":[{"id":"X","path":"dir/file"}]}`)
		mustWrite(t, filepath.Join(root, ".trellis/runs/sample/audit.jsonl"), `{"event":"BLOCK"}`)
		d := checkScan(t, root, 1, 4, 1, problems...)
		if len(d.RunAuditSignals) != 1 || len(d.CandidateClusters) != 1 || d.CandidateClusters[0].ClusterKey != "area:dir/file" ||
			!slices.Equal(d.CandidateClusters[0].VerdictRefs, []string{valid + "#X"}) {
			t.Error("lost run signal or valid cluster")
		}
	})

	t.Run("control characters in selected verdicts", func(t *testing.T) {
		root := t.TempDir()
		const file = verdictDir + "valid\nfile.json"
		mustWrite(t, filepath.Join(root, file), `{"reviewer":"old","verdict":"BLOCK","findings":[{"id":"X","category":"line\nbreak"}]}`)
		d := checkScan(t, root, 1, 0, 1)
		if len(d.CandidateClusters) != 1 || !slices.Equal(d.CandidateClusters[0].VerdictRefs, []string{file + "#X"}) {
			t.Fatal("JSON must preserve the original filename")
		}
		text, _ := runDigest(t, root, 0)
		if strings.Count(text, "\n") != 2 || !strings.Contains(text, `valid\nfile.json#X`) || !strings.Contains(text, `line\nbreak`) {
			t.Fatalf("expected one summary line and one escaped cluster line, got %q", text)
		}
	})

	t.Run("invalid UTF-8 inside a rule", func(t *testing.T) {
		root := t.TempDir()
		const bad = verdictDir + "bad.json"
		const valid = `{"reviewer":"old","verdict":"PASS","findings":[{"candidate_rule":"check"}]}`
		mustWrite(t, filepath.Join(root, bad), strings.Replace(valid, "check", "\xff", 1))
		mustWrite(t, filepath.Join(root, verdictDir, "good.json"), valid)
		d := checkScan(t, root, 1, 1, 1, issue{bad, "invalid_json"})
		if len(d.VerdictSignals) != 1 || d.VerdictSignals[0].CandidateRule != "check" {
			t.Error("expected only the intact rule")
		}
	})

	t.Run("invalid consumed fields", func(t *testing.T) {
		root := t.TempDir()
		var problems []issue
		invalid := func(reviewer, findings string) {
			file := fmt.Sprintf("%s%02d.json", verdictDir, len(problems))
			mustWrite(t, filepath.Join(root, file), fmt.Sprintf(`{"reviewer":%s,"verdict":"PASS","findings":%s}`, reviewer, findings))
			problems = append(problems, issue{file, "invalid_verdict"})
		}
		const legacy = `"old"`
		const current = `{"skill":"new"}`
		for _, reviewer := range []string{`" "`, `{}`, `{"skill":" "}`, `{"skill":1}`, `null`} {
			invalid(reviewer, "[]")
		}
		for _, reviewer := range []string{current, legacy} {
			for _, findings := range []string{"null", "{}", "[null]", "[1]"} {
				invalid(reviewer, findings)
			}
		}
		for _, key := range []string{"id", "severity", "category", "path", "message", "candidate_rule"} {
			invalid(legacy, fmt.Sprintf(`[{%q:false}]`, key))
		}
		for _, finding := range []string{
			`{"location":"x","claim":"y"}`,
			`{"id":"A","location":"","claim":"y"}`,
			`{"id":"A","location":"x","claim":null}`,
			`{"id":"A","location":"x","claim":"y","candidate_rule":[]}`,
		} {
			invalid(current, "["+finding+"]")
		}
		checkScan(t, root, 0, len(problems), 0, problems...)
	})

	t.Run("directory error", func(t *testing.T) {
		root := t.TempDir()
		mustWrite(t, filepath.Join(root, verdictDir), "REJECTED")
		checkScan(t, root, 0, 0, 0, issue{".trellis/verdicts", "directory_error"})
	})

	t.Run("flag build and write errors", func(t *testing.T) {
		root := t.TempDir()
		runDigest(t, root, 2, "--unknown")
		runDigest(t, root, 2, "--out", root)
		mustWrite(t, filepath.Join(root, ".trellis/observations"), "")
		runDigest(t, root, 2)
	})
}
