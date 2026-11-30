package garden

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// BaselineEntry tracks the shrink-only ceiling for one static analyzer or boundary checker.
type BaselineEntry struct {
	MaxViolations int    `json:"max_violations"`
	UpdatedAt     string `json:"updated_at"`
}

// BaselineFile stores per-tool shrink-only brownfield baselines in .trellis/baseline.json.
type BaselineFile struct {
	SchemaVersion string                   `json:"schema_version"`
	Tools         map[string]BaselineEntry `json:"tools"`
}

// RatchetResult reports the outcome of a shrink-only baseline check or tighten operation.
type RatchetResult struct {
	Tool              string `json:"tool"`
	Action            string `json:"action"`
	PreviousCeiling   int    `json:"previous_ceiling"`
	CurrentViolations int    `json:"current_violations"`
	NewCeiling        int    `json:"new_ceiling"`
	Status            string `json:"status"`
	ExitCode          int    `json:"exit_code"`
	Message           string `json:"message"`
}

// CheckOrTightenRatchet enforces shrink-only legacy violation baselines in .trellis/baseline.json.
func CheckOrTightenRatchet(targetDir, tool string, currentViolations int, tighten bool) (RatchetResult, error) {
	if tool == "" {
		return RatchetResult{}, fmt.Errorf("tool name is required")
	}
	if currentViolations < 0 {
		return RatchetResult{}, fmt.Errorf("currentViolations must be >= 0")
	}
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return RatchetResult{}, err
	}
	baselinePath := filepath.Join(absTarget, ".trellis", "baseline.json")

	bf := BaselineFile{
		SchemaVersion: "1.0.0",
		Tools:         map[string]BaselineEntry{},
	}
	if raw, err := os.ReadFile(baselinePath); err == nil {
		if err := json.Unmarshal(raw, &bf); err != nil {
			return RatchetResult{}, fmt.Errorf("parse %s: %w", baselinePath, err)
		}
		if bf.Tools == nil {
			bf.Tools = map[string]BaselineEntry{}
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	existing, exists := bf.Tools[tool]

	if !exists {
		if !tighten {
			return RatchetResult{
				Tool:              tool,
				Action:            "check",
				PreviousCeiling:   -1,
				CurrentViolations: currentViolations,
				NewCeiling:        -1,
				Status:            "FAIL",
				ExitCode:          1,
				Message:           fmt.Sprintf("no baseline registered for %q; run ratchet --tighten to freeze initial brownfield ceiling", tool),
			}, nil
		}
		bf.Tools[tool] = BaselineEntry{MaxViolations: currentViolations, UpdatedAt: now}
		if err := writeBaseline(baselinePath, bf); err != nil {
			return RatchetResult{}, err
		}
		return RatchetResult{
			Tool:              tool,
			Action:            "tighten",
			PreviousCeiling:   currentViolations,
			CurrentViolations: currentViolations,
			NewCeiling:        currentViolations,
			Status:            "PASS",
			ExitCode:          0,
			Message:           fmt.Sprintf("initialized shrink-only baseline for %q at %d violation(s)", tool, currentViolations),
		}, nil
	}

	if currentViolations > existing.MaxViolations {
		return RatchetResult{
			Tool:              tool,
			Action:            actionName(tighten),
			PreviousCeiling:   existing.MaxViolations,
			CurrentViolations: currentViolations,
			NewCeiling:        existing.MaxViolations,
			Status:            "FAIL",
			ExitCode:          1,
			Message:           fmt.Sprintf("ratchet regression for %q: %d violations exceed frozen ceiling %d", tool, currentViolations, existing.MaxViolations),
		}, nil
	}

	if tighten && currentViolations < existing.MaxViolations {
		bf.Tools[tool] = BaselineEntry{MaxViolations: currentViolations, UpdatedAt: now}
		if err := writeBaseline(baselinePath, bf); err != nil {
			return RatchetResult{}, err
		}
		return RatchetResult{
			Tool:              tool,
			Action:            "tighten",
			PreviousCeiling:   existing.MaxViolations,
			CurrentViolations: currentViolations,
			NewCeiling:        currentViolations,
			Status:            "PASS",
			ExitCode:          0,
			Message:           fmt.Sprintf("tightened baseline for %q from %d down to %d", tool, existing.MaxViolations, currentViolations),
		}, nil
	}

	return RatchetResult{
		Tool:              tool,
		Action:            actionName(tighten),
		PreviousCeiling:   existing.MaxViolations,
		CurrentViolations: currentViolations,
		NewCeiling:        existing.MaxViolations,
		Status:            "PASS",
		ExitCode:          0,
		Message:           fmt.Sprintf("%q within frozen ceiling (%d <= %d)", tool, currentViolations, existing.MaxViolations),
	}, nil
}

func actionName(tighten bool) string {
	if tighten {
		return "tighten"
	}
	return "check"
}

func writeBaseline(path string, bf BaselineFile) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(bf, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
