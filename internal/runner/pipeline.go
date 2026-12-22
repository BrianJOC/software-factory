package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BrianJOC/software-factory/internal/gitdiff"
)

var identifier = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$`)

func safeID(v string) bool                  { return identifier.MatchString(v) }
func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func number(m map[string]any, k string) int { v, _ := m[k].(float64); return int(v) }
func stringsOf(raw any) []string {
	vals, _ := raw.([]any)
	var ids []string
	for _, x := range vals {
		s, _ := x.(string)
		ids = append(ids, s)
	}
	return ids
}

type gateProof struct {
	Status string `json:"status"`
	SHA256 string `json:"sha256"`
}

// StepResult binds immutable evidence to one attempt, including executor results.
type StepResult struct {
	RunID      string               `json:"run_id"`
	StageID    string               `json:"stage_id"`
	TicketID   string               `json:"ticket_id"`
	Attempt    int                  `json:"attempt"`
	StepID     string               `json:"step_id"`
	SpecHash   string               `json:"spec_hash"`
	Status     string               `json:"status"`
	Artifacts  []Artifact           `json:"artifacts"`
	Worktree   string               `json:"worktree,omitempty"`
	Exit       *int                 `json:"exit,omitempty"`
	OutputSHA  string               `json:"output_sha256,omitempty"`
	CommandSHA string               `json:"command_sha256,omitempty"`
	Gates      map[string]gateProof `json:"gates,omitempty"`
}

type pipeline struct {
	uncovered map[string]bool
	repo      string
	st        *PhaseState
	ticket    TicketNode
	spec      string
	item      *TicketProgress
	steps     []map[string]any
	roles     map[string]RoleConfig
	executor  Executor
}

func newPipeline(repo string, st *PhaseState, stage map[string]any, t TicketNode, roles map[string]RoleConfig, executor Executor) (*pipeline, error) {
	if !safeID(t.ID) || !safeID(st.CurrentStageID) {
		return nil, fmt.Errorf("invalid ticket or stage ID")
	}
	p := &pipeline{repo: repo, st: st, ticket: t, roles: roles, executor: executor}
	raw, _ := stage["per_slice_pipeline"].([]any)
	if len(raw) == 0 {
		return nil, fmt.Errorf("missing per_slice_pipeline")
	}
	for _, v := range raw {
		step, _ := v.(map[string]any)
		id := str(step, "id")
		if !safeID(id) || findStageIndex(p.steps, id) >= 0 {
			return nil, fmt.Errorf("invalid or duplicate step %q", id)
		}
		if g, ok := step["required_gates"]; ok {
			list, valid := g.([]any)
			if !valid {
				return nil, fmt.Errorf("invalid gates for %s", id)
			}
			seen := map[string]bool{}
			for _, key := range stringsOf(list) {
				if !safeID(key) || seen[key] {
					return nil, fmt.Errorf("invalid gate %q", key)
				}
				seen[key] = true
			}
		}
		p.steps = append(p.steps, step)
	}
	data, err := parseTicketFile(t.Path)
	if err != nil {
		return nil, err
	}
	p.spec = str(data, "spec_hash")
	if p.spec == "" {
		p.spec = st.FrozenSpecHash
	}
	f := st.Frontiers[st.CurrentStageID]
	p.item = f.Items[t.ID]
	if p.item == nil {
		p.item = &TicketProgress{Ticket: t, Attempt: 1, Status: "ready"}
		f.Items[t.ID] = p.item
	}
	return p, nil
}

func (p *pipeline) expected() StepResult {
	return StepResult{RunID: p.st.RunID, StageID: p.st.CurrentStageID, TicketID: p.ticket.ID, Attempt: p.item.Attempt, StepID: str(p.steps[p.item.Step], "id"), SpecHash: p.spec, Artifacts: []Artifact{}}
}
func (r StepResult) path() string {
	return filepath.Join(".trellis", "runs", r.RunID, "evidence", r.StageID, r.TicketID, strconv.Itoa(r.Attempt), r.StepID+".json")
}

func readLocal(repo, path string) ([]byte, error) {
	if !filepath.IsLocal(path) {
		return nil, fmt.Errorf("invalid evidence path %q", path)
	}
	f, err := os.OpenInRoot(repo, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("unreadable evidence %s", path)
	}
	return io.ReadAll(f)
}
func writeEvidence(repo, path string, b []byte) (Artifact, error) {
	if !filepath.IsLocal(path) {
		return Artifact{}, fmt.Errorf("invalid evidence path %q", path)
	}
	root, err := os.OpenRoot(repo)
	if err != nil {
		return Artifact{}, err
	}
	defer root.Close()
	dir := "."
	for _, part := range strings.Split(filepath.Dir(path), string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		if err := root.Mkdir(dir, 0755); err != nil && !os.IsExist(err) {
			return Artifact{}, err
		}
	}
	f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return Artifact{}, err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return Artifact{path, digest(b)}, err
}

func shellWord(v string) string { return "'" + strings.ReplaceAll(v, "'", "'\"'\"'") + "'" }

const (
	ticketInput  = "$" + "{slice.path}"
	handoffInput = ".trellis/handoffs/handoff.yaml"
)

// These are data positions in supported tools. Never infer a safe operand
// from a space alone or try to enumerate all possible interpreter wrappers.
func argumentPosition(prefix, token string) bool {
	words := strings.FieldsFunc(prefix, func(c rune) bool { return c == ' ' || c == '\t' })
	if len(words) == 0 || strings.ContainsAny(prefix, "<>") {
		return false
	}
	switch words[0] {
	case "basename":
		return len(words) == 1
	case "printf":
		if len(words) != 2 {
			return false
		}
		format := strings.Trim(words[1], "'\"")
		return format == "%s" || format == "%s\\n"
	case "verify-gate":
		if len(words) < 3 {
			return false
		}
		flag := words[len(words)-1]
		return (token == ticketInput && flag == "--ticket") || (token == handoffInput && flag == "--handoff")
	}
	return false
}

// Bind paths in a single pass over the trusted template. Do not scan inserted values.
func (p *pipeline) command(step map[string]any) (string, error) {
	cmd := str(step, "command")
	if strings.TrimSpace(cmd) == "" {
		return "", fmt.Errorf("empty command")
	}
	if strings.Contains(strings.ReplaceAll(cmd, ticketInput, ""), "$"+"{") {
		return "", fmt.Errorf("unresolved gate input")
	}
	if !strings.Contains(cmd, ticketInput) && !strings.Contains(cmd, handoffInput) {
		return cmd, nil
	}
	var out strings.Builder
	var quote byte
	start := 0
	for i := 0; i < len(cmd); {
		rest := cmd[i:]
		token := ""
		switch {
		case strings.HasPrefix(rest, ticketInput):
			token = ticketInput
		case strings.HasPrefix(rest, handoffInput):
			token = handoffInput
		}
		if token != "" {
			end := i + len(token)
			if quote != 0 || !argumentPosition(cmd[start:i], token) || i == 0 || !strings.ContainsAny(cmd[i-1:i], " \t") || end < len(cmd) && !strings.ContainsAny(cmd[end:end+1], " \t") {
				return "", fmt.Errorf("path input must be a separate unquoted argument")
			}
			path := p.ticket.Path
			if token == ticketInput {
				info, err := os.Lstat(path)
				dir, dirErr := activeTicketDir(p.repo, p.ticket.Handoff)
				if err != nil || !info.Mode().IsRegular() || dirErr != nil || filepath.Dir(path) != dir {
					return "", fmt.Errorf("invalid ticket input")
				}
			} else {
				var err error
				_, path, err = loadLatestHandoff(p.repo)
				if err != nil {
					return "", err
				}
			}
			out.WriteString(shellWord(path))
			i = end
			continue
		}
		ch := cmd[i]
		switch {
		case ch == '\n' || ch == '\r' || ch == '$' || ch == '`' || ch == '#' || strings.HasPrefix(rest, "<<"):
			return "", fmt.Errorf("unsupported path template context")
		case ch == '\\' && quote == '"' && strings.HasPrefix(rest, "\\n"):
		case ch == '\\' && quote != '\'':
			return "", fmt.Errorf("unsupported escape in path template")
		case quote != 0:
			if ch == quote {
				quote = 0
			}
		case ch == '\'' || ch == '"':
			quote = ch
		case strings.ContainsRune(";&|()", rune(ch)):
			start = i + 1
		}
		out.WriteByte(ch)
		i++
	}
	if quote != 0 {
		return "", fmt.Errorf("unterminated path template")
	}
	return out.String(), nil
}

var nativeGates = map[string]string{
	"provenance":     "G1_provenance",
	"diff-integrity": "G2_test_integrity",
	"contract-check": "G4_contract_check",
	"blast-radius":   "G5_blast_radius",
}

// Receipt.Finalize hashes the ordered compact JSON with its final digest
// value empty. Preserve producer ordering, including nested details.
func validReceiptDigest(raw []byte, m map[string]any) bool {
	sum := str(m, "receipt_sha256")
	var compact bytes.Buffer
	if len(sum) != len("sha256:")+64 || json.Compact(&compact, raw) != nil {
		return false
	}
	suffix := `,"receipt_sha256":"` + sum + `"}`
	prefix, ok := strings.CutSuffix(compact.String(), suffix)
	return ok && digest([]byte(prefix+`,"receipt_sha256":""}`)) == sum
}

var commitID = regexp.MustCompile("^[0-9a-f]{40}$")

// A later ticket can have entirely different ambient pins. Recheck the
// immutable ticket and the checkout used by the gate, never the next assignment.
func (p *pipeline) checkReceiptInputs(r StepResult, m map[string]any) error {
	details, _ := m["details"].(map[string]any)
	switch str(m, "check") {
	case "contract-check":
		idx := findStageIndex(p.steps, r.StepID)
		if idx < 0 {
			return fmt.Errorf("unknown contract step")
		}
		if p.st.RecipeID == "infra-change" || slices.Contains(strings.Fields(str(p.steps[idx], "command")), "--secrets") {
			guard, _ := details["secret_guard"].(map[string]any)
			if str(guard, "check") != "secret-guard" || str(guard, "overall_status") != "VERIFIED" || guard["exit_code"] != json.Number("0") || str(guard, "commit_sha") != str(m, "commit_sha") || str(guard, "base_sha") != str(m, "base_sha") || str(guard, "receipt_sha256") == "" {
				return fmt.Errorf("missing or stale secret scan")
			}
		}
	case "blast-radius":
		if str(details, "ticket_id") != r.TicketID {
			return fmt.Errorf("scope ticket differs from assigned ticket")
		}
		return p.checkFeedbackScope(str(m, "commit_sha"), stringsOf(details["changed_files"]))
	case "provenance":
		if str(details, "spec_hash") != r.SpecHash || str(details, "ticket_id") != r.TicketID || str(details, "ticket_sha256") != p.ticket.SHA {
			return fmt.Errorf("provenance differs from frozen ticket")
		}
		_, path, err := loadLatestHandoff(p.repo)
		if err != nil {
			return fmt.Errorf("missing provenance handoff")
		}
		data, err := os.ReadFile(path)
		if err != nil || str(details, "handoff_sha256") != digest(data) {
			return fmt.Errorf("handoff differs from provenance")
		}
		if r.Worktree != p.item.Worktree {
			return fmt.Errorf("changed receipt checkout")
		}
		checkout, err := InspectCheckout(p.repo, r.Worktree)
		if err != nil {
			return fmt.Errorf("invalid receipt checkout: %w", err)
		}
		// A retiring result is checked only to discard the old attempt on
		// explicit PR feedback. Never use it to complete a ticket.
		expected := str(m, "commit_sha")
		if p.st.nextHead != "" && expected == p.st.PullRequest.Head {
			// The coordinator may be named explicitly in a work item.
			if r.Worktree == "" || filepath.Clean(r.Worktree) == filepath.Clean(p.repo) {
				expected = p.st.nextHead
			}
		}
		if checkout.Head != expected {
			return fmt.Errorf("receipt differs from assigned head of checkout")
		}
		if checkout.Identity != str(details, "checkout_sha256") {
			return fmt.Errorf("receipt differs from the physical checkout")
		}
	}
	return nil
}

// Shipped runtime steps observe the verified ticket checkout. After feedback
// every verifier observes the integrated PR instead of its individual slice.
func (p *pipeline) runtimeTarget() (string, string) {
	if p.st.FeedbackHead != "" {
		return p.repo, p.st.FeedbackHead
	}
	// The work item owns the checkout assignment even when a later report omits it.
	dir := p.item.Worktree
	if dir == "" {
		dir = p.repo
	}
	if p.st.nextHead != "" && filepath.Clean(dir) == filepath.Clean(p.repo) {
		return dir, p.st.PullRequest.Head
	}
	return dir, gitdiff.ResolveCommitSHA(dir, "HEAD")
}

func (p *pipeline) requiresObservation() bool {
	return p.st.FeedbackHead != "" || p.st.RecipeID == "tier-2-standard" || p.st.RecipeID == "infra-change" || p.st.RecipeID == "tier-3-heavy"
}

func (p *pipeline) checkObservation(r StepResult, id string, g map[string]any) error {
	if id != "G3_behavioral_evidence" || str(g, "status") != "VERIFIED" || !p.requiresObservation() {
		return nil
	}
	_, head := p.runtimeTarget()
	if !commitID.MatchString(head) || str(g, "commit_sha") != head || str(g, "spec_hash") != r.SpecHash || strings.TrimSpace(str(g, "observation")) == "" {
		return fmt.Errorf("missing or stale behavioral observation for the verified commit")
	}
	return nil
}

func sliceBaseRef() string {
	if ref := os.Getenv("TRELLIS_SLICE_BASE"); ref != "" {
		return ref
	}
	return "origin/main"
}

func (p *pipeline) checkRevisionPair(base, head string) error {
	dir := p.item.Worktree
	if dir == "" {
		dir = p.repo
	}
	wantHead := os.Getenv("TRELLIS_SLICE_HEAD")
	if wantHead == "" {
		wantHead = gitdiff.ResolveCommitSHA(dir, "HEAD")
	}
	if !commitID.MatchString(head) || head != wantHead {
		return fmt.Errorf("receipt differs from assigned head")
	}
	wantBase := sliceBaseRef()
	if !commitID.MatchString(wantBase) {
		wantBase = gitdiff.ResolveCommitSHA(dir, wantBase)
	}
	if !commitID.MatchString(base) || base == head || base != wantBase {
		return fmt.Errorf("receipt differs from assigned base")
	}
	return nil
}

// Other recipes can require the same gate IDs from custom producers.
func nativeCommand(step map[string]any) bool {
	fields := strings.Fields(str(step, "command"))
	return len(fields) >= 2 && filepath.Base(fields[0]) == "verify-gate" && fields[1] == "tier3"
}

// Include JSON whitespace after a receipt, leaving indentation after the
// last newline for the next object. Never include an unparsed non-space byte.
func receiptEnd(out string, offset int) int {
	end, line := offset, offset
	for end < len(out) && strings.ContainsRune(" \t\r\n", rune(out[end])) {
		end++
		if out[end-1] == '\n' {
			line = end
		}
	}
	if end < len(out) && line > offset {
		return line
	}
	return end
}

// Decode the executor's stream of JSON receipts. Only the named native
// checks have implicit gate IDs. Other producers must identify their gate.
func (p *pipeline) receipts(r *StepResult, required []string, out string) error {
	r.Gates = map[string]gateProof{}
	var base, head string
	tier3 := slices.Contains(required, "G1_provenance") && str(p.steps[p.item.Step], "kind") == "deterministic_gate"
	nativeCount := 0
	dec := json.NewDecoder(strings.NewReader(out))
	dec.UseNumber()
	start := 0
	for {
		var m map[string]any
		err := dec.Decode(&m)
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("invalid gate output for %v", required)
		}
		end := receiptEnd(out, int(dec.InputOffset()))
		raw := []byte(out[start:end])
		start = end
		if err := uniqueJSON(raw); err != nil {
			return fmt.Errorf("invalid or repeated field in gate output")
		}
		if !canonicalGateKeys(m) {
			return fmt.Errorf("inconsistent gate evidence")
		}
		id, status := str(m, "gate_id"), str(m, "status")
		if check := str(m, "check"); check != "" {
			if nativeGates[check] == "" {
				return fmt.Errorf("unexpected native check")
			}
			if !validReceiptDigest(raw, m) {
				return fmt.Errorf("invalid %s receipt digest", check)
			}
			if id != "" || hasKey(m, "status") {
				return fmt.Errorf("ambiguous native receipt")
			}
			nativeCount++
			id = nativeGates[check]
			if tier3 {
				if base == "" {
					base, head = str(m, "base_sha"), str(m, "commit_sha")
				}
				if base == "" || head == "" || str(m, "base_sha") != base || str(m, "commit_sha") != head {
					return fmt.Errorf("inconsistent gate revisions")
				}
				if err := p.checkReceiptInputs(*r, m); err != nil {
					return err
				}
			}
			status = str(m, "overall_status")
			if m["exit_code"] != json.Number("0") || str(m, "receipt_sha256") == "" {
				return fmt.Errorf("invalid %s receipt", check)
			}
		}
		if !slices.Contains(required, id) {
			return fmt.Errorf("unexpected gate identifier")
		}
		if _, ok := r.Gates[id]; ok || status != "VERIFIED" {
			return fmt.Errorf("duplicate or unsuccessful gate %s", id)
		}
		if str(p.steps[p.item.Step], "kind") == "agent_skill" && !matchesArtifact(*r, m) {
			return fmt.Errorf("misaddressed gate %s", id)
		}
		if err := p.checkObservation(*r, id, m); err != nil {
			return err
		}
		ref, err := writeEvidence(p.repo, r.path()+"."+id+".receipt", raw)
		if err != nil {
			return err
		}
		r.Artifacts = append(r.Artifacts, ref)
		r.Gates[id] = gateProof{status, ref.SHA256}
	}
	var missing []string
	for _, id := range required {
		if _, ok := r.Gates[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing gate results %v", missing)
	}
	if tier3 && (nativeCount > 0 || nativeCommand(p.steps[p.item.Step])) {
		if nativeCount != len(required) {
			return fmt.Errorf("expected native receipts for Tier 3")
		}
		return p.checkRevisionPair(base, head)
	}
	return nil
}

func (p *pipeline) execute(r *StepResult) error {
	step := p.steps[p.item.Step]
	required := stringsOf(step["required_gates"])
	dir := p.repo
	if p.item.Worktree != "" {
		dir = p.item.Worktree
	}
	r.Worktree = p.item.Worktree
	var code int
	var out string
	var err error
	switch str(step, "kind") {
	case "deterministic_gate":
		if nativeCommand(step) && (len(required) > 0 || p.st.RecipeID == "tier-3-heavy") {
			for _, gate := range nativeGates {
				if !slices.Contains(required, gate) {
					return fmt.Errorf("missing native requirement %s", gate)
				}
			}
		}
		cmd, e := p.command(step)
		if e != nil {
			return e
		}
		r.CommandSHA = digest([]byte(cmd))
		code, out, err = p.executor.RunGate(dir, cmd)
	case "agent_skill":
		skill, role := str(step, "skill"), str(step, "role")
		cfg, ok := p.roles[role]
		if !ok || !safeID(skill) {
			return fmt.Errorf("unsupported skill %q or role %q", skill, role)
		}
		identity, _ := json.Marshal(map[string]any{"run_id": r.RunID, "stage_id": r.StageID, "step_id": r.StepID, "ticket_id": r.TicketID, "spec_hash": r.SpecHash, "attempt": r.Attempt})
		req := DispatchRequest{RepoDir: dir, Role: cfg, RoleName: role, SkillName: skill, SkillPath: filepath.Join(p.repo, "skills", skill, "SKILL.md"),
			Prompt: fmt.Sprintf("Execute %s for ticket %s at %s, stage %s, step %s, attempt %d. Return JSON gate receipts with gate_id and status for %v. Include these fields in each receipt: %s", skill, r.TicketID, p.ticket.Path, r.StageID, r.StepID, r.Attempt, required, identity)}
		if p.requiresObservation() && slices.Contains(required, "G3_behavioral_evidence") {
			target, head := p.runtimeTarget()
			req.RepoDir = target
			req.Prompt = fmt.Sprintf("Observe this checkout. Include commit_sha=%s and a nonempty observation describing the result. ", head) + req.Prompt
		}
		spec, e := BuildBackendCommand(req)
		if e != nil {
			return e
		}
		b, _ := json.Marshal(spec)
		r.CommandSHA = digest(b)
		code, out, err = p.executor.RunSkill(req, spec)
	default:
		return fmt.Errorf("unsupported pipeline step %s", r.StepID)
	}
	r.Exit = &code
	if code != 0 || err != nil {
		r.OutputSHA = diagnosticDigest(out, err)
	}
	if err != nil || code != 0 && code != 1 {
		// Backends may include unredacted output in the error text.
		return fmt.Errorf("executor exit %d", code)
	}
	if code == 1 {
		r.Status = "FAIL"
		return nil
	}
	if len(required) > 0 {
		if err := p.receipts(r, required, out); err != nil {
			r.OutputSHA = diagnosticDigest(out, nil)
			return err
		}
	}
	r.Status = "VERIFIED"
	return nil
}

func (p *pipeline) checkpoint(event, detail string) error {
	if _, err := AppendAudit(p.repo, p.st.RunID, event, p.st.CurrentStageID, p.ticket.ID+" "+detail); err != nil {
		return err
	}
	return SaveState(p.repo, *p.st)
}

func (p *pipeline) accept(r StepResult, ref Artifact, reason error) error {
	it := p.item
	detail := fmt.Sprintf("attempt=%d step=%s status=%s path=%s digest=%s", r.Attempt, r.StepID, r.Status, ref.Path, ref.SHA256)
	switch r.Status {
	case "VERIFIED":
		it.Results = append(it.Results, ref)
		it.Step++
		it.Status = "ready"
		if it.Step == len(p.steps) {
			it.Status = "verified"
			p.st.TicketStates[r.TicketID] = "closed"
		}
	case "FAIL":
		retry, _ := p.steps[it.Step]["on_fail"].(map[string]any)
		target := findStageIndex(p.steps, str(retry, "retry_target"))
		if it.Retries == nil {
			it.Retries = map[string]int{}
		}
		if target < 0 || target > it.Step || it.Retries[r.StepID] >= number(retry, "max_retries") {
			it.Status = "failed"
			return fmt.Errorf("ticket %s failed %s", r.TicketID, detail)
		}
		it.Retries[r.StepID]++
		it.Attempt++
		it.Step = target
		it.Results = it.Results[:target]
		it.Status = "ready"
		return p.checkpoint("TICKET_RETRY", detail+" -> "+str(p.steps[target], "id"))
	default:
		it.Status = "inconclusive"
		if reason != nil {
			detail += " " + reason.Error()
		}
		_, err := pauseInconclusive(p.repo, p.st, r.StageID, detail)
		return err
	}
	return p.checkpoint("TICKET_STEP", detail)
}

func (p *pipeline) drive(executeGates bool) error {
	it := p.item
	if err := p.validateProgress(); err != nil {
		_, err = pauseInconclusive(p.repo, p.st, p.st.CurrentStageID, err.Error())
		return err
	}
	if it.Status == "waiting" {
		return nil
	}
	if it.Status == "dispatch" {
		if !executeGates {
			return nil
		}
		it.Status = "ready"
	}
	for it.Status == "ready" {
		if p.st.Mode == ModeInteractive {
			kind := str(p.steps[it.Step], "kind")
			if kind == "agent_skill" {
				it.Status = "waiting"
				return p.checkpoint("TICKET_WAIT", p.expected().StepID)
			}
			if kind == "deterministic_gate" && it.Step == 0 && !executeGates {
				it.Status = "dispatch"
				return p.checkpoint("GATE_WAIT", p.expected().StepID)
			}
		}
		r := p.expected()
		it.Status = "running"
		if err := p.checkpoint("TICKET_STEP_STARTED", fmt.Sprintf("attempt=%d step=%s", r.Attempt, r.StepID)); err != nil {
			return err
		}
		err := p.execute(&r)
		// The executor may have changed the checkout while producing its result.
		// Recheck earlier proof before recording success or closing the ticket.
		if err == nil && r.Status == "VERIFIED" && it.Step > 0 {
			err = p.validateProgress()
		}
		if err != nil {
			r.Status = "INCONCLUSIVE"
		}
		b, _ := json.Marshal(r)
		ref, werr := writeEvidence(p.repo, r.path(), b)
		if werr != nil {
			_, err = pauseInconclusive(p.repo, p.st, r.StageID, werr.Error())
			return err
		}
		if e := p.accept(r, ref, err); e != nil {
			return e
		}
	}
	if it.Status != "verified" && p.st.Status != StatusWaitingHITL {
		_, err := pauseInconclusive(p.repo, p.st, p.st.CurrentStageID, "unknown outcome for "+p.ticket.ID+" requires inspection")
		return err
	}
	return nil
}

func checkWorktree(repo, path string) error {
	if path == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("worktree must be absolute")
	}
	var common string
	for _, dir := range []string{repo, path} {
		b, err := exec.Command("git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel").Output()
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if err != nil || len(lines) != 2 {
			return fmt.Errorf("unavailable worktree %q", dir)
		}
		top, err := filepath.EvalSymlinks(dir)
		if err != nil || top != lines[1] || common != "" && common != lines[0] {
			return fmt.Errorf("unrelated worktree %q", dir)
		}
		common = lines[0]
	}
	return nil
}

func verifiedBytes(repo string, a Artifact) ([]byte, error) {
	b, err := readLocal(repo, a.Path)
	if err != nil {
		return nil, err
	}
	if a.SHA256 != digest(b) {
		return nil, fmt.Errorf("digest mismatch for %s", a.Path)
	}
	return b, nil
}

// encoding/json accepts case-insensitive struct keys. Check the wire format
// before converting it, both on submission and on checkpoint replay.
func wireFields[T any]() map[string]bool {
	fields := map[string]bool{}
	typ := reflect.TypeFor[T]()
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			fields[name] = true
		}
	}
	return fields
}

var (
	reportFields    = wireFields[StepResult]()
	referenceFields = wireFields[Artifact]()
	proofFields     = wireFields[gateProof]()
)

func exactFields(obj map[string]any, allowed map[string]bool) error {
	for key := range obj {
		if !allowed[key] {
			return fmt.Errorf("unexpected report field %q", key)
		}
	}
	return nil
}

func decodeResult(b []byte, r *StepResult) error {
	if err := uniqueJSON(b); err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	if err := exactFields(m, reportFields); err != nil {
		return err
	}
	arts, _ := m["artifacts"].([]any)
	for _, v := range arts {
		a, _ := v.(map[string]any)
		if err := exactFields(a, referenceFields); err != nil {
			return err
		}
	}
	proofs, _ := m["gates"].(map[string]any)
	for _, v := range proofs {
		g, _ := v.(map[string]any)
		if err := exactFields(g, proofFields); err != nil {
			return err
		}
	}
	return json.Unmarshal(b, r)
}

// Preserve numeric tokens. Rounding an attempt through float64 can turn
// non-integer input into a matching request number.
func gateObject(b []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var g map[string]any
	if err := dec.Decode(&g); err != nil {
		return nil, err
	}
	return g, nil
}

func hasGateMarker(g map[string]any) bool {
	for k := range g {
		if strings.EqualFold(k, "gate_id") {
			return true
		}
	}
	return false
}

// Gate producers can attach details, but cannot shadow reserved keys.
func canonicalGateKeys(g map[string]any) bool {
	for k := range g {
		for _, name := range []string{"gate_id", "status", "run_id", "stage_id", "ticket_id", "step_id", "attempt", "spec_hash", "commit_sha", "observation", "overall_status", "base_sha", "exit_code"} {
			if k != name && strings.EqualFold(k, name) {
				return false
			}
		}
	}
	return true
}

func matchesArtifact(r StepResult, g map[string]any) bool {
	return str(g, "run_id") == r.RunID && str(g, "stage_id") == r.StageID && str(g, "ticket_id") == r.TicketID && str(g, "step_id") == r.StepID && g["attempt"] == json.Number(strconv.Itoa(r.Attempt)) && (g["spec_hash"] == r.SpecHash || !hasKey(g, "spec_hash"))
}
func hasKey(m map[string]any, k string) bool { _, ok := m[k]; return ok }

func (p *pipeline) checkArtifacts(r StepResult, step map[string]any) error {
	if r.Artifacts == nil {
		return fmt.Errorf("artifacts array required")
	}
	required := stringsOf(step["required_gates"])
	aggregate := "VERIFIED"
	seen := map[string]bool{}
	for _, ref := range r.Artifacts {
		b, err := verifiedBytes(p.repo, ref)
		if err != nil {
			return err
		}
		g, err := gateObject(b)
		if err != nil {
			continue
		}
		marked := hasGateMarker(g)
		if !marked && (r.Exit == nil || nativeGates[str(g, "check")] == "") {
			// Opaque attachments have already passed their byte digest check.
			continue
		}
		id := str(g, "gate_id")
		if !canonicalGateKeys(g) || (marked && id == "") {
			return fmt.Errorf("inconsistent gate evidence")
		}
		if nativeCommand(step) && (id != "" || r.Exit == nil) {
			return fmt.Errorf("expected native receipt")
		}
		if id == "" && r.Exit != nil {
			id = nativeGates[str(g, "check")]
			if id != "" {
				if !validReceiptDigest(b, g) {
					return fmt.Errorf("invalid %s receipt digest", id)
				}
				if slices.Contains(required, "G1_provenance") {
					if err := p.checkReceiptInputs(r, g); err != nil {
						return err
					}
				}
				g["status"] = g["overall_status"]
			}
		}
		if id == "" {
			continue
		}
		if uniqueJSON(b) != nil || seen[id] || !slices.Contains(required, id) || (str(step, "kind") == "agent_skill" && !matchesArtifact(r, g)) {
			return fmt.Errorf("inconsistent gate evidence %s", id)
		}
		if err := p.checkObservation(r, id, g); err != nil {
			return err
		}
		switch str(g, "status") {
		case "FAIL":
			aggregate = "FAIL"
		case "INCONCLUSIVE":
			if aggregate != "FAIL" {
				aggregate = "INCONCLUSIVE"
			}
		case "VERIFIED":
		default:
			return fmt.Errorf("invalid status for %s", id)
		}
		seen[id] = true
	}
	if len(required) > 0 && aggregate != r.Status {
		return fmt.Errorf("gate outcome differs from report")
	}
	for _, id := range required {
		if !seen[id] {
			return fmt.Errorf("missing evidence for %s", id)
		}
	}
	return nil
}

func (p *pipeline) validateProgress() error {
	it := p.item
	if it.Attempt < 1 || it.Step != len(it.Results) || it.Step > len(p.steps) || (it.Step == len(p.steps)) != (it.Status == "verified") {
		return fmt.Errorf("contradictory checkpoint for %s", p.ticket.ID)
	}
	if err := checkWorktree(p.repo, it.Worktree); err != nil {
		return err
	}
	for i, ref := range it.Results {
		b, err := verifiedBytes(p.repo, ref)
		if err != nil {
			return err
		}
		var r StepResult
		if decodeResult(b, &r) != nil || r.Status != "VERIFIED" || r.RunID != p.st.RunID || r.StageID != p.st.CurrentStageID || r.StepID != str(p.steps[i], "id") || r.TicketID != p.ticket.ID || r.SpecHash != p.spec || r.Attempt < 1 || r.Attempt > it.Attempt || ref.Path != r.path() {
			return fmt.Errorf("invalid checkpoint for %s", p.ticket.ID)
		}
		if err := p.checkArtifacts(r, p.steps[i]); err != nil {
			return err
		}
	}
	return nil
}

func reportTicket(repo string, st *PhaseState, stage map[string]any, report StepReport) (PhaseState, error) {
	f := st.Frontiers[st.CurrentStageID]
	if f == nil || f.Items[report.TicketID] == nil {
		return *st, fmt.Errorf("expected --ticket, --step and --attempt for an admitted ticket")
	}
	it := f.Items[report.TicketID]
	if it.Status != "waiting" || report.Attempt != it.Attempt || report.TicketID != it.Ticket.ID {
		return *st, fmt.Errorf("unexpected or stale ticket report")
	}
	p, err := newPipeline(repo, st, stage, it.Ticket, nil, nil)
	if err != nil {
		return *st, err
	}
	if err = p.validateProgress(); err != nil {
		return *st, err
	}
	step := p.steps[it.Step]
	want := p.expected()
	if report.StepID != want.StepID || str(step, "kind") != "agent_skill" {
		return *st, fmt.Errorf("expected skill step %s", want.StepID)
	}
	b, err := readLocal(repo, want.path())
	if err != nil {
		return *st, err
	}
	var r StepResult
	if err = decodeResult(b, &r); err != nil {
		return *st, err
	}
	if r.RunID != want.RunID || r.StageID != want.StageID || r.TicketID != want.TicketID || r.StepID != want.StepID || r.Attempt != want.Attempt || r.SpecHash == "" || r.SpecHash != want.SpecHash || r.Exit != nil || r.Status != "VERIFIED" && r.Status != "FAIL" && r.Status != "INCONCLUSIVE" {
		return *st, fmt.Errorf("report does not match requested skill result")
	}
	if err = p.checkArtifacts(r, step); err != nil {
		return *st, err
	}
	if r.Worktree != "" {
		if it.Worktree != "" && it.Worktree != r.Worktree {
			return *st, fmt.Errorf("worktree changed during attempt")
		}
		if it.Worktree == "" {
			// Validate the proposed assignment against the saved receipts before
			// accepting it. Only native provenance binds an empty worktree.
			proposed := *it
			proposed.Worktree = r.Worktree
			probe := *p
			probe.item = &proposed
			if err := probe.validateProgress(); err != nil {
				return *st, fmt.Errorf("invalid reported worktree: %w", err)
			}
			it.Worktree = r.Worktree
		}
	}
	if err := p.accept(r, Artifact{want.path(), digest(b)}, nil); err != nil {
		return failRun(repo, st, st.CurrentStageID, err.Error())
	}
	return *st, nil
}
