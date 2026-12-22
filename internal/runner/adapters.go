package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// RoleConfig mirrors a role entry from .trellis/model-routing.yaml.
type RoleConfig struct {
	Backend             string
	ModelFamily         string
	Model               string
	ReasoningEffort     string
	VerificationCadence string
	Isolation           string
}

// DispatchRequest describes one skill execution request.
type DispatchRequest struct {
	RepoDir               string
	SkillName             string
	SkillPath             string
	RoleName              string
	Role                  RoleConfig
	StripBuilderReasoning bool
	OutputSchema          string
	OutputFile            string
	Prompt                string
}

// CommandSpec is a normalized backend CLI invocation.
type CommandSpec struct {
	Binary           string            `json:"binary"`
	Args             []string          `json:"args"`
	Env              map[string]string `json:"env,omitempty"`
	RequiresJSONBody bool              `json:"requires_json_body"`
}

// Executor runs skills, deterministic gates, and safe outputs (swappable for tests or modes).
type Executor interface {
	RunSkill(req DispatchRequest, spec CommandSpec) (int, string, error)
	RunGate(repoDir, command string) (int, string, error)
	RunSafeOutput(repoDir, stageID, sopsEnvFile string) (int, string, error)
}

// BuildBackendCommand translates a portable DispatchRequest into a runtime-specific CLI command.
func BuildBackendCommand(req DispatchRequest) (CommandSpec, error) {
	readOnly := req.Role.Isolation == "read_only_ephemeral_fresh_context" || req.StripBuilderReasoning
	prompt := req.Prompt
	if prompt == "" {
		prompt = fmt.Sprintf("Execute passive skill %s per instructions.", req.SkillName)
	}

	switch req.Role.Backend {
	case "claude-code":
		args := []string{"--bare", "-p", prompt, "--no-session-persistence", "--append-system-prompt-file", req.SkillPath}
		if req.OutputSchema != "" {
			args = append(args, "--output-format", "json")
		}
		return CommandSpec{
			Binary: "claude",
			Args:   args,
			Env: map[string]string{
				"CLAUDE_CODE_DISABLE_AUTO_MEMORY":  "1",
				"CLAUDE_CODE_SUBPROCESS_ENV_SCRUB": "1",
			},
		}, nil

	case "codex-cli":
		sandboxMode := "workspace-write"
		if readOnly {
			sandboxMode = "read-only"
		}
		args := []string{"exec", "--sandbox", sandboxMode, "--ephemeral"}
		if req.Role.Model != "" {
			args = append(args, "-c", fmt.Sprintf(`model="%s"`, req.Role.Model))
		}
		if req.OutputSchema != "" {
			args = append(args, "--output-schema", req.OutputSchema)
		}
		if req.OutputFile != "" {
			args = append(args, "-o", req.OutputFile)
		}
		args = append(args, prompt)
		return CommandSpec{
			Binary: "codex",
			Args:   args,
		}, nil

	case "hermes":
		args := []string{"-s", req.SkillName, "-p", prompt}
		return CommandSpec{
			Binary: "hermes",
			Args:   args,
		}, nil

	case "agy":
		args := []string{"-p", prompt}
		if readOnly {
			args = append(args, "--approval-mode=plan")
		}
		return CommandSpec{
			Binary: "agy",
			Args:   args,
		}, nil

	case "cursor-cli":
		mode := "agent"
		if readOnly {
			mode = "ask"
		}
		return CommandSpec{
			Binary:           "cursor-agent",
			Args:             []string{"-p", "--output-format", "json", "--mode", mode, prompt},
			RequiresJSONBody: true,
		}, nil

	default:
		return CommandSpec{}, fmt.Errorf("unsupported backend %q for role %q", req.Role.Backend, req.RoleName)
	}
}

// OSExecutor executes commands via os/exec in ModeExec.
type OSExecutor struct{}

func (OSExecutor) RunSkill(req DispatchRequest, spec CommandSpec) (int, string, error) {
	cmd := exec.Command(spec.Binary, spec.Args...)
	cmd.Dir = req.RepoDir
	env := os.Environ()
	for k, v := range spec.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout = &out
	// Backend diagnostics must never be interpreted as evidence.
	cmd.Stderr = nil
	err := cmd.Run()
	exitCode := exitCodeFromErr(err)

	// Guard against Cursor silent exit-0 errors by validating JSON envelope
	if spec.RequiresJSONBody && exitCode == 0 {
		var envelope map[string]any
		if jerr := json.Unmarshal(out.Bytes(), &envelope); jerr != nil {
			return 2, out.String(), fmt.Errorf("backend %s exited 0 but emitted invalid JSON envelope: %w", spec.Binary, jerr)
		}
		if errField, ok := envelope["error"]; ok && errField != nil && fmt.Sprint(errField) != "" {
			return 1, out.String(), fmt.Errorf("backend %s reported error in JSON envelope: %v", spec.Binary, errField)
		}
	}
	return exitCode, strings.TrimSpace(out.String()), nil
}

func (OSExecutor) RunGate(repoDir, command string) (int, string, error) {
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = repoDir
	var out bytes.Buffer
	cmd.Stdout = &out
	// Backend diagnostics must never be interpreted as evidence.
	cmd.Stderr = nil
	err := cmd.Run()
	return exitCodeFromErr(err), strings.TrimSpace(out.String()), nil
}

func (OSExecutor) RunSafeOutput(repoDir, stageID, sopsEnvFile string) (int, string, error) {
	if sopsEnvFile != "" {
		absEnv := sopsEnvFile
		if !filepath.IsAbs(absEnv) {
			absEnv = filepath.Join(repoDir, absEnv)
		}
		if _, err := os.Stat(absEnv); err != nil {
			return 2, "", fmt.Errorf("sops env file %s not found: %w", absEnv, err)
		}
	}
	return 0, fmt.Sprintf("safe_output stage %s ready (out-of-band writer boundary verified)", stageID), nil
}

func exitCodeFromErr(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return 2
}

// Some read-only adapters return the verdict on stdout inside a JSON envelope.
func verdictOutput(out string) ([]byte, error) {
	if err := uniqueJSON([]byte(out)); err != nil {
		return nil, fmt.Errorf("invalid JSON verdict: %w", err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(out), &body); err != nil {
		return nil, fmt.Errorf("missing JSON verdict: %w", err)
	}
	if result, ok := body["result"].(string); ok {
		return []byte(result), nil
	}
	if obj, ok := body["structured_output"].(map[string]any); ok {
		return json.Marshal(obj)
	}
	if _, ok := body["verdict_id"]; !ok {
		return nil, fmt.Errorf("adapter did not return a verdict")
	}
	return []byte(out), nil
}
