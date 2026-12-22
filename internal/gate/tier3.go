package gate

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
)

// Tier3Inputs pins the same revision pair for all four deterministic gates.
// An external coordinator may supply an expected head for a linked worktree.
type Tier3Inputs struct {
	Secrets                                            bool
	Repo, Ticket, Handoff, Schemas, Base, ExpectedHead string
	Factory                                            string
	ValidateContracts                                  func(root string) int
}

func (v Tier3Inputs) git(args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = v.Repo
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func fileDigest(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(b)), nil
}
func (v Tier3Inputs) provenance(base, head string) (map[string]string, error) {
	if base == "" || head == "" || base == head || v.git("merge-base", base, head) != base {
		return nil, fmt.Errorf("need a distinct ancestor base and committed HEAD")
	}
	checkout, err := gitdiff.CleanCheckout(v.Repo, nil)
	if err != nil {
		return nil, fmt.Errorf("checkout verification: %w", err)
	}
	if checkout.Head != head || v.ExpectedHead != "" && v.ExpectedHead != head {
		return nil, fmt.Errorf("expected a clean checkout at the assigned commit")
	}
	h, err := loadHandoffMap(v.Handoff, v.Schemas)
	if err != nil {
		return nil, err
	}
	t, err := loadTicketMap(v.Ticket, v.Schemas)
	if err != nil {
		return nil, err
	}
	spec, _ := h["specification"].(map[string]any)
	name, _ := spec["spec_path"].(string)
	if !filepath.IsLocal(name) {
		return nil, fmt.Errorf("invalid spec path")
	}
	b, err := os.ReadFile(filepath.Join(v.Repo, name))
	if err != nil {
		return nil, err
	}
	// Require the actual committed bytes, including when a local file is ignored.
	obj := v.git("rev-parse", "--verify", head+":"+filepath.ToSlash(filepath.Clean(name)))
	if obj == "" || obj != v.git("hash-object", "--no-filters", "--", name) {
		return nil, fmt.Errorf("spec differs from commit")
	}
	hash := fmt.Sprintf("sha256:%x", sha256.Sum256(b))
	if spec["spec_hash"] != hash || t["spec_hash"] != hash || t["parent_handoff_id"] != h["handoff_id"] {
		return nil, fmt.Errorf("ticket, handoff and committed spec disagree")
	}
	tid, _ := t["id"].(string)
	parent, _ := t["parent_handoff_id"].(string)
	td, err := fileDigest(v.Ticket)
	if err != nil {
		return nil, err
	}
	hd, err := fileDigest(v.Handoff)
	if err != nil {
		return nil, err
	}
	return map[string]string{"checkout_sha256": checkout.Identity, "handoff_id": parent, "ticket_id": tid, "ticket_sha256": td, "handoff_sha256": hd, "spec_hash": hash, "tree": v.git("rev-parse", head+"^{tree}")}, nil
}

// Look at both ends so deleting a factory marker cannot downgrade a factory
// change to garden validation. Ordinary gardens use the external factory.
func (v Tier3Inputs) factoryTarget(base, head string) (bool, error) {
	for _, rev := range []string{base, head} {
		cmd := exec.Command("git", "ls-tree", "--name-only", rev, "--", "plugin.json", "schemas/recipe.schema.json")
		cmd.Dir = v.Repo
		b, err := cmd.Output()
		if err != nil {
			return false, err
		}
		if strings.TrimSpace(string(b)) == "plugin.json\nschemas/recipe.schema.json" {
			return true, nil
		}
	}
	return false, nil
}

// CheckCheckout binds a direct change to a clean checkout without a spec.
func CheckCheckout(repo, ref string) Receipt {
	repo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return inconclusiveReceipt("provenance", "", "", err.Error())
	}
	v := Tier3Inputs{Repo: repo}
	base := v.git("rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	c, err := gitdiff.CleanCheckout(repo, nil)
	if err != nil {
		return inconclusiveReceipt("provenance", base, "", err.Error())
	}
	if base == "" || base == c.Head || v.git("merge-base", base, c.Head) != base {
		return inconclusiveReceipt("provenance", base, c.Head, "need a distinct ancestor")
	}
	r := Receipt{Check: "provenance", BaseSHA: base, CommitSHA: c.Head, OverallStatus: StatusVerified, Details: map[string]string{"checkout_sha256": c.Identity}}
	if err := r.Finalize(); err != nil {
		return inconclusiveReceipt("provenance", base, c.Head, err.Error())
	}
	return r
}

// CheckTier3 stops the stream at the first unavailable or unsuccessful check.
func CheckTier3(v Tier3Inputs) []Receipt {
	// Git's working directory and every joined path (spec, contracts and
	// submodules) must refer to the same physical checkout.
	repo, err := filepath.EvalSymlinks(v.Repo)
	if err != nil {
		return []Receipt{inconclusiveReceipt("provenance", "", "", err.Error())}
	}
	v.Repo = repo
	base := v.git("rev-parse", "--verify", "--end-of-options", v.Base+"^{commit}")
	head := v.git("rev-parse", "--verify", "HEAD^{commit}")
	stop := func(check string, err error) []Receipt {
		return []Receipt{inconclusiveReceipt(check, base, head, err.Error())}
	}
	// Resolve the supplied path before Join can discard a missing component
	// or change the meaning of a symlink followed by a parent traversal.
	if v.Factory != "" {
		root, err := filepath.EvalSymlinks(v.Factory)
		if err != nil {
			return stop("provenance", err)
		}
		v.Factory = root
		v.Schemas = filepath.Join(root, "schemas")
	} else if v.Schemas == "" {
		v.Schemas = BundledContracts
	}
	details, err := v.provenance(base, head)
	if err != nil {
		return stop("provenance", err)
	}
	g1 := Receipt{Check: "provenance", BaseSHA: base, CommitSHA: head, OverallStatus: StatusVerified, Details: details}
	if err := g1.Finalize(); err != nil {
		return stop("provenance", err)
	}
	g2 := CheckDiffIntegrityFromInputs(v.Repo, base, head, "")
	if g2.ExitCode != 0 {
		return []Receipt{g1, g2}
	}
	if v.ValidateContracts == nil {
		return stop("contract-check", fmt.Errorf("missing factory contract validator"))
	}
	isFactory, err := v.factoryTarget(base, head)
	if err != nil {
		return stop("contract-check", err)
	}
	targetMode := "garden"
	validation := "embedded"
	var roots []string
	if v.Factory != "" {
		roots = append(roots, v.Factory)
	}
	if isFactory && v.Factory == "" {
		targetMode = "strict"
		roots = append(roots, v.Repo)
	} else if isFactory {
		targetMode = "strict"
		source, e1 := os.Stat(v.Factory)
		target, e2 := os.Stat(v.Repo)
		if e1 != nil || e2 != nil {
			return stop("contract-check", fmt.Errorf("missing factory or target checkout"))
		}
		if !os.SameFile(source, target) {
			roots = append(roots, v.Repo)
		}
	}
	for i, root := range roots {
		validation = "strict"
		name := "factory"
		if i > 0 {
			name = "target"
		}
		switch v.ValidateContracts(root) {
		case ExitVerified:
		case ExitFail:
			failure := Receipt{Check: "contract-check", BaseSHA: base, CommitSHA: head, OverallStatus: StatusFail, ExitCode: ExitFail, Details: map[string]string{"invalid_root": name}, Remediation: []string{"Repair " + name + " contracts using validate-factory --strict --check-recipes at that root."}}
			if err := failure.Finalize(); err != nil {
				return stop("contract-check", err)
			}
			return []Receipt{g1, g2, failure}
		default:
			return stop("contract-check", fmt.Errorf("%s validation unavailable", name))
		}
	}
	// Retain the assignment path for scope discovery. Expanding only its
	// resolved parent would lose the active root on a directory redirect.
	if err := checkActiveMembership(v.Handoff, details["handoff_id"], []string{v.Ticket}, []string{v.Ticket}, true); err != nil {
		return stop("contract-check", err)
	}
	// Resolve the parent before cleaning it. A symlink followed by ".." can
	// otherwise select a different directory from the one read for provenance.
	parent, name := filepath.Split(v.Ticket)
	if parent == "" {
		parent = "."
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return stop("contract-check", err)
	}
	original, err := os.Stat(v.Ticket)
	if err != nil {
		return stop("contract-check", err)
	}
	selected, e := scopedTickets(parent, details["handoff_id"])
	if e != nil {
		return stop("contract-check", e)
	}
	if selected != filepath.Clean(parent) {
		return stop("contract-check", fmt.Errorf("assigned ticket outside active handoff directory"))
	}
	files, err := expandTicketInputs([]string{parent})
	if err != nil {
		return stop("contract-check", err)
	}
	// A coordinator can supply inputs outside this checkout. Strict factory
	// validation cannot discover those files by walking the target alone.
	targetSchemas := filepath.Join(v.Repo, "schemas")
	checkTarget := isFactory && targetSchemas != v.Schemas
	if checkTarget {
		if _, err := loadHandoffMap(v.Handoff, targetSchemas); err != nil {
			return stop("contract-check", err)
		}
	}
	seen := map[string]bool{}
	assigned := false
	for _, path := range files {
		if checkTarget {
			if _, err := loadTicketMap(path, targetSchemas); err != nil {
				return stop("contract-check", err)
			}
		}
		t, err := loadTicketMap(path, v.Schemas)
		if err != nil {
			return stop("contract-check", err)
		}
		id, _ := t["id"].(string)
		if seen[id] || t["spec_hash"] != details["spec_hash"] || t["parent_handoff_id"] != details["handoff_id"] {
			return stop("contract-check", fmt.Errorf("duplicate or stale ticket %s", id))
		}
		seen[id] = true
		if id == details["ticket_id"] && filepath.Base(path) == name {
			covered, err := os.Stat(path)
			if err != nil {
				return stop("contract-check", err)
			}
			assigned = os.SameFile(original, covered)
		}
	}
	if !assigned {
		return stop("contract-check", fmt.Errorf("assigned ticket absent from coverage"))
	}
	g4 := CheckDecisionCoverage(v.Handoff, files, v.Schemas, head)
	g4.Check = "contract-check"
	g4.BaseSHA = base
	g4.ReceiptID = ""
	g4.Details = map[string]any{"factory_validation": validation, "target_validation": targetMode, "factory_root_is_target": isFactory && len(roots) == 1, "decision_coverage": g4.Details}
	if v.Secrets && g4.ExitCode == 0 {
		scan := CheckSecretGuardFromInputs(v.Repo, base, head, "", false)
		if scan.ExitCode != 0 {
			return []Receipt{g1, g2, scan}
		}
		g4.Details.(map[string]any)["secret_guard"] = scan
	}
	if err := g4.Finalize(); err != nil {
		return stop("contract-check", err)
	}
	if g4.ExitCode != 0 {
		return []Receipt{g1, g2, g4}
	}
	g5 := CheckBlastRadiusFromInputs(v.Repo, v.Ticket, v.Handoff, v.Schemas, base, head, nil)
	td, e1 := fileDigest(v.Ticket)
	hd, e2 := fileDigest(v.Handoff)
	checkout, checkoutErr := gitdiff.CleanCheckout(v.Repo, nil)
	if checkoutErr != nil {
		return stop("provenance", fmt.Errorf("checkout verification: %w", checkoutErr))
	}
	if e1 != nil || e2 != nil || td != details["ticket_sha256"] || hd != details["handoff_sha256"] || checkout.Head != head || checkout.Identity != details["checkout_sha256"] {
		return stop("provenance", fmt.Errorf("inputs changed during verification"))
	}
	return []Receipt{g1, g2, g4, g5}
}
