package gate

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
	"github.com/BrianJOC/software-factory/internal/yamlparse"
)

var defaultProtectedResourceTypes = []string{
	"*_db_instance",
	"*_rds_*",
	"*_s3_bucket",
	"*_r2_bucket",
	"*_volume",
	"*_ebs_volume",
	"*_vpc",
	"aws_instance",
	"cloudflare_zero_trust_tunnel_*",
	"cloudflare_zero_trust_access_*",
	"cloudflare_d1_database",
	"digitalocean_droplet",
	"hcloud_server",
}

// PlanGuardOptions controls optional waivers and targeted-run enforcement.
type PlanGuardOptions struct {
	AllowTargeted       bool
	WaiverFile          string
	ExtraProtectedTypes []string
	RepoDir             string
}

// PlanWaiver authorizes a specific destructive resource address with an explicit human approver.
type PlanWaiver struct {
	ID         string `json:"id"`
	Address    string `json:"address"`
	ApprovedBy string `json:"approved_by"`
	Reason     string `json:"reason"`
}

// PlanFinding captures a destructive delete, stateful replacement, or policy breach in plan.json.
type PlanFinding struct {
	Address      string   `json:"address"`
	ResourceType string   `json:"type"`
	Actions      []string `json:"actions"`
	ActionReason string   `json:"action_reason,omitempty"`
	Kind         string   `json:"kind"`
	Detail       string   `json:"detail"`
}

// PlanGuardDetails summarizes Terraform/OpenTofu plan-JSON destructive diff checks.
type PlanGuardDetails struct {
	ResourcesInspected   int           `json:"resources_inspected"`
	PureDeletes          []PlanFinding `json:"pure_deletes"`
	StatefulReplacements []PlanFinding `json:"stateful_replacements"`
	WaivedAddresses      []string      `json:"waived_addresses,omitempty"`
	DriftAddresses       []string      `json:"drift_addresses,omitempty"`
	TargetAddrs          []string      `json:"target_addrs,omitempty"`
	TargetedRunBlocked   bool          `json:"targeted_run_blocked"`
}

type tfPlanJSON struct {
	FormatVersion   string             `json:"format_version"`
	ResourceChanges []tfResourceChange `json:"resource_changes"`
	ResourceDrift   []tfResourceChange `json:"resource_drift"`
	TargetAddrs     []string           `json:"target_addrs"`
}

type tfResourceChange struct {
	Address      string     `json:"address"`
	Type         string     `json:"type"`
	ActionReason string     `json:"action_reason"`
	Change       tfChangeOp `json:"change"`
}

type tfChangeOp struct {
	Actions []string `json:"actions"`
}

// CheckPlanGuardFromFile loads a saved Terraform/OpenTofu plan.json and evaluates destructive invariants.
func CheckPlanGuardFromFile(planPath string, opts PlanGuardOptions) Receipt {
	raw, err := os.ReadFile(planPath)
	if err != nil {
		return inconclusiveReceipt("plan-guard", "", "", fmt.Sprintf("read plan JSON %s: %v", planPath, err))
	}
	var waivers []PlanWaiver
	if opts.WaiverFile != "" {
		waivers, err = loadPlanWaivers(opts.WaiverFile)
		if err != nil {
			return inconclusiveReceipt("plan-guard", "", "", err.Error())
		}
	}
	extraTypes := append([]string{}, opts.ExtraProtectedTypes...)
	if opts.RepoDir != "" {
		cfg, cfgErr := loadGardenGateConfig(opts.RepoDir)
		if cfgErr != nil {
			return inconclusiveReceipt("plan-guard", "", "", cfgErr.Error())
		}
		extraTypes = append(extraTypes, cfg.ProtectedResourceTypes...)
	}
	headSHA := ""
	if opts.RepoDir != "" {
		headSHA = gitdiff.ResolveCommitSHA(opts.RepoDir, "HEAD")
	}
	return CheckPlanGuard(raw, extraTypes, waivers, opts.AllowTargeted, headSHA)
}

// CheckPlanGuard inspects Terraform/OpenTofu show -json plan bytes for unwaived deletes and stateful replacements.
func CheckPlanGuard(planJSON []byte, extraProtectedTypes []string, waivers []PlanWaiver, allowTargeted bool, headSHA string) Receipt {
	trimmed := strings.TrimSpace(string(planJSON))
	if trimmed == "" {
		return inconclusiveReceipt("plan-guard", "", headSHA, "plan JSON input is empty")
	}
	var plan tfPlanJSON
	if err := json.Unmarshal(planJSON, &plan); err != nil {
		return inconclusiveReceipt("plan-guard", "", headSHA, fmt.Sprintf("parse plan JSON: %v", err))
	}
	if plan.FormatVersion == "" && len(plan.ResourceChanges) == 0 && len(plan.ResourceDrift) == 0 {
		return inconclusiveReceipt("plan-guard", "", headSHA, "input JSON does not look like a Terraform/OpenTofu plan (missing format_version)")
	}

	protectedTypes := append([]string{}, defaultProtectedResourceTypes...)
	protectedTypes = append(protectedTypes, extraProtectedTypes...)

	waiverMap := map[string]PlanWaiver{}
	for _, w := range waivers {
		if strings.TrimSpace(w.Address) != "" && strings.TrimSpace(w.ApprovedBy) != "" {
			waiverMap[w.Address] = w
		}
	}

	details := PlanGuardDetails{
		ResourcesInspected:   len(plan.ResourceChanges),
		PureDeletes:          []PlanFinding{},
		StatefulReplacements: []PlanFinding{},
	}

	if len(plan.TargetAddrs) > 0 {
		details.TargetAddrs = append([]string{}, plan.TargetAddrs...)
		if !allowTargeted {
			details.TargetedRunBlocked = true
		}
	}

	for _, d := range plan.ResourceDrift {
		if d.Address != "" {
			details.DriftAddresses = append(details.DriftAddresses, d.Address)
		}
	}
	sort.Strings(details.DriftAddresses)

	waivedSet := map[string]bool{}
	for _, rc := range plan.ResourceChanges {
		acts := rc.Change.Actions
		isPureDelete := len(acts) == 1 && acts[0] == "delete"
		isReplace := isReplaceActions(acts)

		if isPureDelete {
			if _, ok := waiverMap[rc.Address]; ok {
				waivedSet[rc.Address] = true
				continue
			}
			detail := "pure resource destroy blocked without explicit human waiver"
			if rc.ActionReason == "delete_because_no_resource_config" {
				detail = "delete_because_no_resource_config detected (stale state or unmerged branch risk); verify remote state and branch alignment"
			}
			details.PureDeletes = append(details.PureDeletes, PlanFinding{
				Address:      rc.Address,
				ResourceType: rc.Type,
				Actions:      acts,
				ActionReason: rc.ActionReason,
				Kind:         "pure_delete",
				Detail:       detail,
			})
			continue
		}

		if isReplace && matchesAnyTypePattern(rc.Type, protectedTypes) {
			if _, ok := waiverMap[rc.Address]; ok {
				waivedSet[rc.Address] = true
				continue
			}
			detail := fmt.Sprintf("stateful replacement (%v) on protected resource type %q blocked without explicit human waiver", acts, rc.Type)
			details.StatefulReplacements = append(details.StatefulReplacements, PlanFinding{
				Address:      rc.Address,
				ResourceType: rc.Type,
				Actions:      acts,
				ActionReason: rc.ActionReason,
				Kind:         "stateful_replacement",
				Detail:       detail,
			})
		}
	}

	for addr := range waivedSet {
		details.WaivedAddresses = append(details.WaivedAddresses, addr)
	}
	sort.Strings(details.WaivedAddresses)

	var remediation []string
	if details.TargetedRunBlocked {
		remediation = append(remediation, fmt.Sprintf("Blocked: targeted Terraform/OpenTofu plan detected (%v). Run a full root-module plan in CI or pass --allow-targeted with human approval.", details.TargetAddrs))
	}
	if len(details.PureDeletes) > 0 {
		f0 := details.PureDeletes[0]
		remediation = append(remediation, fmt.Sprintf("Blocked: %d unwaived pure destroy action(s) (first: %s — %s). Use moved/removed blocks for refactors or supply a human-approved --waiver file.", len(details.PureDeletes), f0.Address, f0.Detail))
	}
	if len(details.StatefulReplacements) > 0 {
		f0 := details.StatefulReplacements[0]
		remediation = append(remediation, fmt.Sprintf("Blocked: %d unwaived stateful replacement(s) (first: %s actions=%v). Verify recovery proof (backup/state Version ID) and supply a human-approved --waiver file.", len(details.StatefulReplacements), f0.Address, f0.Actions))
	}

	status := StatusVerified
	exitCode := ExitVerified
	if len(remediation) > 0 {
		status = StatusFail
		exitCode = ExitFail
	}

	r := Receipt{
		Check:         "plan-guard",
		CommitSHA:     headSHA,
		OverallStatus: status,
		ExitCode:      exitCode,
		Details:       details,
		Remediation:   remediation,
	}
	_ = r.Finalize()
	return r
}

// isReplaceActions returns true for BOTH ["delete","create"] and ["create","delete"] (create_before_destroy)
// as well as forget-based replacement permutations.
func isReplaceActions(actions []string) bool {
	if len(actions) != 2 {
		return false
	}
	a, b := actions[0], actions[1]
	return (a == "delete" && b == "create") ||
		(a == "create" && b == "delete") ||
		(a == "forget" && b == "create") ||
		(a == "create" && b == "forget")
}

func matchesAnyTypePattern(resType string, patterns []string) bool {
	for _, pat := range patterns {
		if ok, err := path.Match(pat, resType); err == nil && ok {
			return true
		}
	}
	return false
}

func loadPlanWaivers(waiverPath string) ([]PlanWaiver, error) {
	raw, err := os.ReadFile(waiverPath)
	if err != nil {
		return nil, fmt.Errorf("read waiver file %s: %w", waiverPath, err)
	}
	var payload []byte
	if strings.HasSuffix(strings.ToLower(waiverPath), ".json") {
		payload = raw
	} else {
		parsed, perr := yamlparse.Parse(string(raw))
		if perr != nil {
			return nil, fmt.Errorf("parse waiver YAML %s: %w", waiverPath, perr)
		}
		payload, err = json.Marshal(parsed)
		if err != nil {
			return nil, err
		}
	}
	// Support either top-level array or {"waivers": [...]} wrapper
	var wrapped struct {
		Waivers []PlanWaiver `json:"waivers"`
	}
	if err := json.Unmarshal(payload, &wrapped); err == nil && len(wrapped.Waivers) > 0 {
		return wrapped.Waivers, nil
	}
	var list []PlanWaiver
	if err := json.Unmarshal(payload, &list); err != nil {
		return nil, fmt.Errorf("decode waiver file %s: %w", waiverPath, err)
	}
	return list, nil
}
