package retro

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// VerdictScan counts files independently of the number of selected findings.
type VerdictScan struct {
	FilesRead    int            `json:"files_read"`
	FilesSkipped int            `json:"files_skipped"`
	Complete     bool           `json:"complete"`
	Issues       []VerdictIssue `json:"issues"`
}

// VerdictIssue exposes only the relative path and a fixed reason code.
type VerdictIssue struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
}

func collectVerdictSignals(root string) ([]VerdictSignal, VerdictScan) {
	const dir = ".trellis/verdicts"
	signals := []VerdictSignal{}
	scan := VerdictScan{Issues: []VerdictIssue{}}
	entries, err := os.ReadDir(filepath.Join(root, dir))
	if err != nil && !os.IsNotExist(err) {
		scan.Issues = append(scan.Issues, VerdictIssue{dir, "directory_error"})
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		file := dir + "/" + entry.Name()
		found, reason := readVerdict(root, file, entry)
		if reason != "" {
			scan.FilesSkipped++
			scan.Issues = append(scan.Issues, VerdictIssue{file, reason})
			continue
		}
		scan.FilesRead++
		signals = append(signals, found...)
	}
	scan.Complete = len(scan.Issues) == 0
	return signals, scan
}

func readVerdict(root, file string, entry os.DirEntry) ([]VerdictSignal, string) {
	if !entry.Type().IsRegular() {
		return nil, "read_error"
	}
	raw, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return nil, "read_error"
	}
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, "invalid_json"
	}
	found, ok := verdictSignals(file, raw)
	if !ok {
		return nil, "invalid_verdict"
	}
	return found, ""
}

// Only publish signals once all findings, including unselected ones, have been checked.
func verdictSignals(file string, raw []byte) ([]VerdictSignal, bool) {
	var v map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&v); err != nil {
		return nil, false
	}
	verdict := asString(v["verdict"])
	if verdict != "PASS" && verdict != "CHALLENGE" && verdict != "BLOCK" {
		return nil, false
	}
	findings, ok := v["findings"].([]any)
	if !ok {
		return nil, false
	}

	reviewer := asString(v["reviewer"])
	path, message := "path", "message"
	obj, current := v["reviewer"].(map[string]any)
	if current {
		reviewer = asString(obj["skill"])
		path, message = "location", "claim"
	}
	if strings.TrimSpace(reviewer) == "" {
		return nil, false
	}
	base := VerdictSignal{File: file, Reviewer: reviewer, Verdict: verdict}
	if len(findings) == 0 && verdict != "PASS" {
		return []VerdictSignal{base}, true
	}

	var signals []VerdictSignal
	for _, rawFinding := range findings {
		f, ok := rawFinding.(map[string]any)
		if !ok {
			return nil, false
		}
		for _, key := range []string{"id", "category", "severity", path, message} {
			value, present := f[key]
			if _, ok := value.(string); present && !ok {
				return nil, false
			}
		}
		rule, ok := f["candidate_rule"].(string)
		if !ok && f["candidate_rule"] != nil {
			return nil, false
		}
		signal := base
		signal.FindingID = asString(f["id"])
		signal.Path = asString(f[path])
		signal.Message = asString(f[message])
		if current && (signal.FindingID == "" || signal.Path == "" || signal.Message == "") {
			return nil, false
		}
		signal.Category = asString(f["category"])
		signal.Severity = asString(f["severity"])
		signal.CandidateRule = rule
		if verdict != "PASS" || signal.CandidateRule != "" {
			signals = append(signals, signal)
		}
	}
	return signals, true
}
