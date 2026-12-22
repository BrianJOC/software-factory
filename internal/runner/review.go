package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
	"github.com/BrianJOC/software-factory/internal/schema"
)

const canonicalVerdict = "schemas/verdict.schema.json"

// ReviewPacket identifies all inputs consumed by one reviewer.
type ReviewPacket struct {
	RunID     string     `json:"run_id"`
	StageID   string     `json:"stage_id"`
	Cycle     int        `json:"cycle_index"`
	TicketID  string     `json:"ticket_id"`
	Attempt   int        `json:"attempt"`
	Commit    string     `json:"evaluated_commit_sha"`
	SpecHash  string     `json:"spec_hash"`
	Evidence  []Artifact `json:"evidence"`
	Gates     []string   `json:"required_gates"`
	Decisions []string   `json:"decision_ids"`
}
type ReviewRequest struct {
	Skill       string `json:"skill"`
	Role        string `json:"role"`
	TicketID    string `json:"ticket_id"`
	PacketPath  string `json:"packet_path"`
	Digest      string `json:"evidence_packet_sha256"`
	VerdictPath string `json:"verdict_path"`
}
type council struct {
	repo, dir, schemaPath string
	validators            []*schema.Validator
	packets               map[string]ReviewPacket
	requests              []ReviewRequest
	state                 *ReviewState
}

// InspectCheckout checks a ticket worktree, falling back to the coordinator
// when the assignment has no separate checkout.
func InspectCheckout(repo, worktree string) (gitdiff.Checkout, error) {
	if worktree != "" {
		return gitdiff.CleanCheckout(worktree, nil)
	}
	// Only the coordinator may have untracked Trellis run records.
	return gitdiff.CleanCheckout(repo, func(path string) bool {
		return strings.HasPrefix(path, ".trellis/runs/")
	})
}

func reviewHead(repo string) (string, error) {
	checkout, err := InspectCheckout(repo, "")
	if err != nil {
		return "", fmt.Errorf("review requires a clean committed target: %w", err)
	}
	if !commitID.MatchString(checkout.Head) {
		return "", fmt.Errorf("review requires a committed target")
	}
	return checkout.Head, nil
}

func reviewRoles(stage map[string]any) ([]string, map[string]string, error) {
	tasks, _ := stage["tasks"].([]any)
	if len(tasks) == 0 {
		return nil, nil, fmt.Errorf("empty review roster")
	}
	roles := map[string]string{}
	var names []string
	for _, v := range tasks {
		task, _ := v.(map[string]any)
		name, role := str(task, "skill"), str(task, "role")
		if !safeID(name) || name == "packet" || roles[name] != "" || role == "" {
			return nil, nil, fmt.Errorf("invalid or duplicate reviewer %q", name)
		}
		names = append(names, name)
		roles[name] = role
	}
	return names, roles, nil
}

func reviewFrontier(rec parsedRecipe, index int) int {
	for i := index - 1; i >= 0; i-- {
		if str(rec.Stages[i], "kind") == "parallel_ready_frontier" {
			return i
		}
	}
	return -1
}

// Prepare writes immutable packets once. Later reads reconstruct the same bytes
// from the frozen plan and the evidence before accepting a verdict.
func prepareCouncil(repo string, st *PhaseState, rec parsedRecipe, index int, create bool) (*council, error) {
	stage := rec.Stages[index]
	id := str(stage, "id")
	if !safeID(id) {
		return nil, fmt.Errorf("invalid review stage")
	}
	names, roles, err := reviewRoles(stage)
	if err != nil {
		return nil, err
	}
	prev := reviewFrontier(rec, index)
	if prev < 0 {
		return nil, fmt.Errorf("missing verified review targets")
	}
	build := rec.Stages[prev]
	buildID := str(build, "id")
	if err := checkFrozenPlan(repo, st, buildID); err != nil {
		return nil, err
	}
	f := st.Frontiers[buildID]
	head, err := reviewHead(repo)
	if err != nil {
		return nil, err
	}
	if st.Reviews == nil {
		st.Reviews = map[string]*ReviewState{}
	}
	state := st.Reviews[id]
	if state == nil && create {
		state = &ReviewState{Cycle: 1, Target: head}
		st.Reviews[id] = state
	}
	if state == nil || state.Cycle < 1 || state.Cycle > 3 {
		return nil, fmt.Errorf("missing or exhausted review cycle")
	}
	if state.Target != head {
		if !create || state.Target != "" {
			return nil, fmt.Errorf("review target changed")
		}
		state.Target = head
		state.Accepted = ""
		delete(st.StageCompletions, id)
	}
	dir := filepath.Join(".trellis", "runs", st.RunID, "evidence", id, strconv.Itoa(state.Cycle))
	c := &council{repo: repo, dir: dir, state: state, packets: map[string]ReviewPacket{}, schemaPath: canonicalVerdict}
	schemas := []string{canonicalVerdict}
	if path := str(stage, "output_schema"); path != "" && path != canonicalVerdict {
		c.schemaPath = path
		schemas = append(schemas, path)
	}
	for _, path := range schemas {
		data, err := readLocal(repo, path)
		if path == canonicalVerdict && defaultEmbeddedFS != nil {
			canonical, e := fs.ReadFile(defaultEmbeddedFS, canonicalVerdict)
			if e != nil {
				return nil, e
			}
			if err == nil && !bytes.Equal(data, canonical) {
				local, e := schema.Parse(data)
				if e != nil {
					return nil, e
				}
				c.validators = append(c.validators, local)
			} else if err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			data, err = canonical, nil
		}
		if err != nil {
			return nil, err
		}
		var contract map[string]any
		if err := json.Unmarshal(data, &contract); err != nil || str(contract, "type") != "object" || len(stringsOf(contract["required"])) == 0 {
			return nil, fmt.Errorf("unusable verdict schema %s", path)
		}
		if path == canonicalVerdict {
			for _, field := range []string{"reviewer", "verdict", "verdict_id", "ticket_id", "evaluated_commit_sha", "evidence_packet_sha256", "certance_gates", "decision_coverage", "findings", "expires_on_commit_change", "cycle_index", "spec_hash"} {
				if !slices.Contains(stringsOf(contract["required"]), field) {
					return nil, fmt.Errorf("verdict schema lacks %s", field)
				}
			}
		}
		v, err := schema.Parse(data)
		if err != nil {
			return nil, err
		}
		c.validators = append(c.validators, v)
	}

	var ids []string
	for key := range f.Plan {
		ids = append(ids, key)
	}
	slices.Sort(ids)
	snap := *st
	snap.CurrentStageID = buildID
	for _, key := range ids {
		tk, it := f.Plan[key], f.Items[key]
		if it == nil || it.Status != "verified" || st.TicketStates[key] != "closed" || tk.SpecHash == "" {
			return nil, fmt.Errorf("unverified review target %s", key)
		}
		p, err := newPipeline(repo, &snap, build, tk, nil, nil)
		if err != nil {
			return nil, err
		}
		if err = p.validateProgress(); err != nil {
			return nil, err
		}
		packet := ReviewPacket{RunID: st.RunID, StageID: id, Cycle: state.Cycle, TicketID: key, Attempt: it.Attempt, Commit: head, SpecHash: tk.SpecHash, Evidence: it.Results, Decisions: tk.Decisions}
		for _, step := range p.steps {
			packet.Gates = append(packet.Gates, stringsOf(step["required_gates"])...)
		}
		c.packets[key] = packet
		raw, err := json.MarshalIndent(packet, "", "  ")
		if err != nil {
			return nil, err
		}
		path := filepath.Join(dir, key, "packet.json")
		b, err := readLocal(repo, path)
		if create && os.IsNotExist(err) {
			if _, err = writeEvidence(repo, path, raw); err != nil {
				return nil, err
			}
		} else if err != nil || !bytes.Equal(b, raw) {
			return nil, fmt.Errorf("missing or stale packet %s", path)
		}
		for _, name := range names {
			c.requests = append(c.requests, ReviewRequest{name, roles[name], key, path, digest(raw), filepath.Join(dir, key, name+".json")})
		}
	}
	return c, nil
}

func (c *council) verdict(req ReviewRequest, raw []byte, seen map[string]bool) (string, error) {
	var v map[string]any
	if err := uniqueJSON(raw); err != nil {
		return "", err
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	for _, schema := range c.validators {
		if issues := schema.Validate(v); len(issues) != 0 {
			return "", fmt.Errorf("invalid verdict: %s", issues[0])
		}
	}
	p := c.packets[req.TicketID]
	reviewer, _ := v["reviewer"].(map[string]any)
	id := str(v, "verdict_id")
	verdict := str(v, "verdict")
	if id == "" || seen[id] || str(reviewer, "skill") != req.Skill || reviewer["builder_reasoning_stripped"] != true || v["expires_on_commit_change"] != true ||
		str(v, "ticket_id") != req.TicketID || str(v, "spec_hash") != p.SpecHash || str(v, "evaluated_commit_sha") != p.Commit ||
		str(v, "evidence_packet_sha256") != req.Digest || number(v, "cycle_index") != p.Cycle || number(v, "max_cycles") < p.Cycle {
		return "", fmt.Errorf("duplicate or mismatched verdict %s", id)
	}
	seen[id] = true
	if verdict == "BLOCK" || verdict == "CHALLENGE" {
		return verdict, nil
	}
	if verdict != "PASS" {
		return "", fmt.Errorf("invalid verdict %q", verdict)
	}
	findings, _ := v["findings"].([]any)
	for _, f := range findings {
		finding, _ := f.(map[string]any)
		if str(finding, "severity") != "advisory" {
			return "", fmt.Errorf("unresolved finding in %s", id)
		}
	}
	gates, _ := v["certance_gates"].(map[string]any)
	for key, val := range gates {
		g, _ := val.(map[string]any)
		status := str(g, "status")
		if status != "PASS" && status != "NOT_APPLICABLE" {
			return "", fmt.Errorf("nonpassing gate %s", key)
		}
	}
	for _, key := range append([]string{"G1_provenance"}, p.Gates...) {
		g, _ := gates[key].(map[string]any)
		if str(g, "status") != "PASS" {
			return "", fmt.Errorf("missing required gate %s", key)
		}
	}
	coverage, _ := v["decision_coverage"].(map[string]any)
	for _, key := range p.Decisions {
		if str(coverage, key) != "VERIFIED" {
			return "", fmt.Errorf("unverified decision %s", key)
		}
	}
	return verdict, nil
}

func (c *council) validate() (string, string, error) {
	allowed := map[string]bool{}
	for _, r := range c.requests {
		allowed[r.VerdictPath] = true
		allowed[r.PacketPath] = true
	}
	err := fs.WalkDir(os.DirFS(c.repo), c.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && (!allowed[path] || !d.Type().IsRegular()) {
			return fmt.Errorf("unexpected review file %s", path)
		}
		return nil
	})
	if err != nil {
		return "", "", err
	}
	seen := map[string]bool{}
	var refs []Artifact
	outcome := "PASS"
	for _, r := range c.requests {
		if _, err := verifiedBytes(c.repo, Artifact{r.PacketPath, r.Digest}); err != nil {
			return "", "", err
		}
		data, err := readLocal(c.repo, r.VerdictPath)
		if err != nil {
			return "", "", err
		}
		if c.state.Confirmed != nil && c.state.Confirmed[r.VerdictPath] != digest(data) {
			return "", "", fmt.Errorf("unconfirmed review result %s", r.VerdictPath)
		}
		v, err := c.verdict(r, data, seen)
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", r.VerdictPath, err)
		}
		refs = append(refs, Artifact{r.VerdictPath, digest(data)})
		if v == "BLOCK" || v == "CHALLENGE" && outcome != "BLOCK" {
			outcome = v
		}
	}
	head, err := reviewHead(c.repo)
	if err != nil || head != c.state.Target {
		return "", "", fmt.Errorf("review target is stale")
	}
	return outcome, planDigest(refs), nil
}

func (c *council) dispatch(st *PhaseState, roles map[string]RoleConfig, executor Executor) error {
	// Persisting a confirmation only works when the council owns the active checkpoint.
	if st.Reviews[st.CurrentStageID] != c.state {
		return fmt.Errorf("detached review checkpoint")
	}
	if c.state.Confirmed == nil {
		c.state.Confirmed = map[string]string{}
	}
	seen := map[string]bool{}
	for _, r := range c.requests {
		if sum, ok := c.state.Confirmed[r.VerdictPath]; ok {
			raw, err := verifiedBytes(c.repo, Artifact{Path: r.VerdictPath, SHA256: sum})
			if err != nil {
				return err
			}
			if _, err = c.verdict(r, raw, seen); err != nil {
				return err
			}
			continue
		}
		if _, err := readLocal(c.repo, r.VerdictPath); !os.IsNotExist(err) {
			return fmt.Errorf("existing reviewer output %s has no confirmed dispatch, inspect it before starting a fresh run", r.VerdictPath)
		}
		cfg, ok := roles[r.Role]
		if !ok {
			return fmt.Errorf("unknown reviewer %s", r.Role)
		}
		req := DispatchRequest{RepoDir: c.repo, SkillName: r.Skill, RoleName: r.Role, Role: cfg, StripBuilderReasoning: true, SkillPath: filepath.Join(c.repo, "skills", r.Skill, "SKILL.md"), OutputSchema: c.schemaPath, OutputFile: filepath.Join(c.repo, r.VerdictPath),
			Prompt: fmt.Sprintf("Review ticket %s as %s. Use the frozen spec, diff and packet %s (digest %s). Return only the verdict JSON matching %s for %s.", r.TicketID, r.Skill, r.PacketPath, r.Digest, c.schemaPath, r.VerdictPath)}
		spec, err := BuildBackendCommand(req)
		if err != nil {
			return err
		}
		code, out, err := executor.RunSkill(req, spec)
		if err != nil || code != 0 {
			return fmt.Errorf("reviewer %s exit %d: %v", r.Skill, code, err)
		}
		if _, err := readLocal(c.repo, r.VerdictPath); os.IsNotExist(err) {
			raw, err := verdictOutput(out)
			if err != nil {
				return err
			}
			if _, err = writeEvidence(c.repo, r.VerdictPath, raw); err != nil {
				return err
			}
		}
		raw, err := readLocal(c.repo, r.VerdictPath)
		if err != nil {
			return err
		}
		if _, err = c.verdict(r, raw, seen); err != nil {
			return err
		}
		c.state.Confirmed[r.VerdictPath] = digest(raw)
		if err = SaveState(c.repo, *st); err != nil {
			return err
		}
	}
	return nil
}

// Check earlier councils without accepting an approval or writing a checkpoint.
func expiredReview(repo string, st *PhaseState, rec parsedRecipe) int {
	if st.Mode == ModeDryRun {
		return -1
	}
	for i, stage := range rec.Stages[:st.CurrentStageIndex] {
		if str(stage, "kind") != "parallel_review" {
			continue
		}
		c, err := prepareCouncil(repo, st, rec, i, false)
		if err != nil || c.state.Outcome != "PASS" {
			return i
		}
		verdict, set, err := c.validate()
		if err != nil || verdict != "PASS" || set != c.state.Accepted {
			return i
		}
	}
	return -1
}

// Invalidate approvals after the council when evidence changes during a later pause.
func revisitReview(repo string, st *PhaseState, rec parsedRecipe) (bool, error) {
	i := expiredReview(repo, st, rec)
	if i < 0 {
		return false, nil
	}
	id := str(rec.Stages[i], "id")
	state := st.Reviews[id]
	if state == nil || state.Cycle >= 3 {
		return false, fmt.Errorf("missing or expired review %s, start a fresh run", id)
	}
	head, headErr := reviewHead(repo)
	if headErr != nil {
		return false, headErr
	}
	detail := fmt.Sprintf("cycle=%d target=%s accepted=%s", state.Cycle, state.Target, state.Accepted)
	if head == state.Target {
		*state = ReviewState{Cycle: state.Cycle + 1}
	}
	for j := i; j <= st.CurrentStageIndex && j < len(rec.Stages); j++ {
		key := str(rec.Stages[j], "id")
		delete(st.Approvals, key)
		delete(st.StageCompletions, key)
	}
	st.CompletedStages = st.CompletedStages[:min(i, len(st.CompletedStages))]
	st.CurrentStageIndex = i
	st.CurrentStageID = id
	return true, recordReviewOnce(repo, st.RunID, "REVIEW_EXPIRED", id, detail)
}

func restartReview(repo string, st *PhaseState, rec parsedRecipe, state *ReviewState, challenged bool) error {
	id := st.CurrentStageID
	stage := rec.Stages[st.CurrentStageIndex]
	rule, _ := stage["on_challenge"].(map[string]any)
	target := str(rule, "retry_target")
	idx := reviewFrontier(rec, st.CurrentStageIndex)
	if idx < 0 || state.Cycle >= 3 {
		return fmt.Errorf("review retry limit reached")
	}
	build := str(rec.Stages[idx], "id")
	if err := checkFrozenPlan(repo, st, build); err != nil {
		return err
	}
	event := "REVIEW_TARGET_CHANGED"
	if challenged {
		if target != build || st.RetryCounts[id] >= number(rule, "max_retries") {
			return fmt.Errorf("review challenged, no further permitted retry")
		}
		st.RetryCounts[id]++
		event = "REVIEW_CHALLENGE"
	}
	detail := fmt.Sprintf("cycle=%d target=%s commit=%s accepted=%s", state.Cycle, build, state.Target, state.Accepted)
	target = build
	*state = ReviewState{Cycle: state.Cycle + 1}
	f := st.Frontiers[target]
	// Recheck the integrated plan and all dependents on the next attempt.
	for key, it := range f.Items {
		st.RetryCounts["attempt:"+target+":"+key] = it.Attempt + 1
		delete(st.TicketStates, key)
		delete(st.Approvals, "ticket:"+key)
	}
	f.Items = map[string]*TicketProgress{}
	for j := idx; j <= st.CurrentStageIndex; j++ {
		k := str(rec.Stages[j], "id")
		delete(st.StageCompletions, k)
		delete(st.Approvals, k)
	}
	st.CompletedStages = st.CompletedStages[:min(idx, len(st.CompletedStages))]
	st.CurrentStageID = target
	st.CurrentStageIndex = idx
	if err := recordReviewOnce(repo, st.RunID, event, id, detail); err != nil {
		return err
	}
	return SaveState(repo, *st)
}

func runReview(repo string, st *PhaseState, rec parsedRecipe, roles map[string]RoleConfig, executor Executor) error {
	id := st.CurrentStageID
	pause := func(reason string) error {
		delete(st.StageCompletions, id)
		if state := st.Reviews[id]; state != nil {
			state.Accepted = ""
		}
		_, err := pauseInconclusive(repo, st, id, reason)
		return err
	}
	if state := st.Reviews[id]; state != nil {
		// A submitted challenge is a durable decision, even if the files later change.
		if state.Outcome == "CHALLENGE" {
			return restartReview(repo, st, rec, state, true)
		}
		if state.Accepted != "" && state.Outcome == "" {
			return fmt.Errorf("legacy decision lacks an outcome, start a new run")
		}
		if head, e := reviewHead(repo); e == nil && state.Target != "" && head != state.Target {
			return restartReview(repo, st, rec, state, false)
		}
	}
	c, err := prepareCouncil(repo, st, rec, st.CurrentStageIndex, true)
	if err != nil {
		return pause(err.Error())
	}
	if st.Mode == ModeInteractive && st.StageCompletions[id] == "" {
		st.Status = StatusWaitingHITL
		st.LastMessage = fmt.Sprintf("waiting for %d verdicts, cycle %d", len(c.requests), c.state.Cycle)
		if _, err := AppendAudit(repo, st.RunID, "REVIEW_WAIT", id, st.LastMessage); err != nil {
			return err
		}
		return SaveState(repo, *st)
	}
	if st.Mode == ModeExec {
		if err := SaveState(repo, *st); err != nil {
			return err
		}
		if err := c.dispatch(st, roles, executor); err != nil {
			return pause(err.Error())
		}
		c, err = prepareCouncil(repo, st, rec, st.CurrentStageIndex, false)
		if err != nil {
			return pause(err.Error())
		}
	}
	outcome, set, err := c.validate()
	if err != nil {
		return pause(err.Error())
	}
	if st.Mode == ModeInteractive && c.state.Accepted != set {
		return pause("verdict set changed since submission")
	}
	switch outcome {
	case "BLOCK":
		return fmt.Errorf("review council blocked release")
	case "CHALLENGE":
		return restartReview(repo, st, rec, c.state, true)
	case "PASS":
		c.state.Accepted = set
		c.state.Outcome = "PASS"
		st.HeadCommitSHA = c.state.Target
		st.CompletedStages = append(st.CompletedStages, id)
		st.CurrentStageIndex++
		detail := fmt.Sprintf("cycle=%d verdicts=%d digest=%s", c.state.Cycle, len(c.requests), set)
		return recordReviewOnce(repo, st.RunID, "REVIEW_COUNCIL_PASSED", id, detail)
	default:
		return fmt.Errorf("invalid review outcome")
	}
}
