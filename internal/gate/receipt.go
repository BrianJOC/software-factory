package gate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	StatusVerified     = "VERIFIED"
	StatusFail         = "FAIL"
	StatusInconclusive = "INCONCLUSIVE"

	ExitVerified     = 0
	ExitFail         = 1
	ExitInconclusive = 2
)

// Receipt is a tamper-evident JSON verification artifact emitted by verify-gate.
type Receipt struct {
	SchemaVersion string   `json:"schema_version"`
	ReceiptID     string   `json:"receipt_id"`
	Check         string   `json:"check"`
	CommitSHA     string   `json:"commit_sha,omitempty"`
	BaseSHA       string   `json:"base_sha,omitempty"`
	OverallStatus string   `json:"overall_status"`
	ExitCode      int      `json:"exit_code"`
	Details       any      `json:"details"`
	Remediation   []string `json:"remediation,omitempty"`
	ReceiptSHA256 string   `json:"receipt_sha256"`
}

// Finalize stamps a receipt ID and deterministic SHA-256 hash over the receipt payload.
func (r *Receipt) Finalize() error {
	r.SchemaVersion = "1.0.0"
	if r.ReceiptID == "" {
		r.ReceiptID = fmt.Sprintf("VGR-%s-%s", time.Now().UTC().Format("20060102T150405Z"), r.Check)
	}
	r.ReceiptSHA256 = ""
	payload, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(payload)
	r.ReceiptSHA256 = "sha256:" + hex.EncodeToString(sum[:])
	return nil
}

// WriteFile writes the formatted JSON receipt to path, creating parent directories if needed.
func (r *Receipt) WriteFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
