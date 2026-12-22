package runner

import (
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
)

// Top-level gates have no ticket pipeline. Verify the declared stream before advancing.
func verifyDirect(repo string, required []string, output string) error {
	dec := json.NewDecoder(strings.NewReader(output))
	// Re-resolve on resume, including peeling annotated tags to the commit the gates compared.
	rawBase, err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "--end-of-options", sliceBaseRef()+"^{commit}").Output()
	if err != nil {
		return fmt.Errorf("cannot resolve direct verification base")
	}
	base := strings.TrimSpace(string(rawBase))
	checkout, err := InspectCheckout(repo, "")
	if err != nil {
		return err
	}
	if base == "" || base == checkout.Head || len(required) == 0 {
		return fmt.Errorf("invalid direct verification inputs")
	}
	for _, id := range required {
		var raw json.RawMessage
		if dec.Decode(&raw) != nil || uniqueJSON(raw) != nil {
			return fmt.Errorf("missing or invalid receipt for %s", id)
		}
		m, e := gateObject(raw)
		if e != nil || nativeGates[str(m, "check")] != id || !validReceiptDigest(raw, m) || str(m, "overall_status") != "VERIFIED" || m["exit_code"] != json.Number("0") || str(m, "base_sha") != base || str(m, "commit_sha") != checkout.Head || !canonicalGateKeys(m) || hasKey(m, "gate_id") || hasKey(m, "status") {
			return fmt.Errorf("invalid or stale receipt for %s", id)
		}
		if id == "G1_provenance" {
			details, _ := m["details"].(map[string]any)
			if str(details, "checkout_sha256") != checkout.Identity {
				return fmt.Errorf("checkout identity changed")
			}
		}
	}
	if dec.Decode(new(json.RawMessage)) != io.EOF {
		return fmt.Errorf("unexpected gate result")
	}
	return nil
}

// Keep native streams private to the run. A retry may emit different receipts.
func stageProofPath(st *PhaseState, stage map[string]any, sum string) string {
	name := "result.json"
	if str(stage, "kind") == "deterministic_gate" {
		name = strings.TrimPrefix(sum, "sha256:") + ".jsonl"
	}
	return filepath.Join(".trellis", "runs", st.RunID, "evidence", str(stage, "id"), name)
}

func validateStageProof(repo string, st *PhaseState, stage map[string]any, b []byte) error {
	gates := stringsOf(stage["required_gates"])
	if str(stage, "kind") == "deterministic_gate" {
		return verifyDirect(repo, gates, string(b))
	}
	id := str(stage, "id")
	head, err := reviewHead(repo)
	if err != nil {
		return err
	}
	if id == "post_apply_smoke" && st.Approvals["apply_approval"].CommitSHA != head {
		return fmt.Errorf("post-apply check needs an approval for this commit")
	}
	m, err := gateObject(b)
	if len(gates) != 1 || gates[0] != "G3_behavioral_evidence" || err != nil || uniqueJSON(b) != nil || !canonicalGateKeys(m) ||
		str(m, "run_id") != st.RunID || str(m, "stage_id") != id || m["spec_hash"] != st.FrozenSpecHash ||
		str(m, "commit_sha") != head || str(m, "gate_id") != gates[0] || str(m, "status") != "VERIFIED" || strings.TrimSpace(str(m, "observation")) == "" {
		return fmt.Errorf("missing, invalid or stale G3 observation for %s", id)
	}
	return nil
}

func recordStageEvidence(repo string, st *PhaseState, stage map[string]any, b []byte) error {
	interactive := b == nil
	if interactive {
		var err error
		b, err = readLocal(repo, stageProofPath(st, stage, ""))
		if err != nil {
			return err
		}
	}
	if err := validateStageProof(repo, st, stage, b); err != nil {
		return err
	}
	sum := digest(b)
	if !interactive {
		path := stageProofPath(st, stage, sum)
		if _, err := writeEvidence(repo, path, b); err != nil {
			if existing, e := readLocal(repo, path); e != nil || digest(existing) != sum {
				return err
			}
		}
	}
	if st.StageEvidence == nil {
		st.StageEvidence = map[string]string{}
	}
	st.StageEvidence[str(stage, "id")] = sum
	return nil
}

func checkStageEvidence(repo string, st *PhaseState, stage map[string]any) error {
	if !hasKey(stage, "required_gates") {
		return nil
	}
	id := str(stage, "id")
	sum := st.StageEvidence[id]
	b, err := readLocal(repo, stageProofPath(st, stage, sum))
	if err != nil || digest(b) != sum {
		return fmt.Errorf("missing or changed evidence for %s", id)
	}
	return validateStageProof(repo, st, stage, b)
}
