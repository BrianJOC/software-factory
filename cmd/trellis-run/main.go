package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"

	softwarefactory "github.com/BrianJOC/software-factory"
	"github.com/BrianJOC/software-factory/internal/runner"
)

func init() {
	runner.SetDefaultEmbeddedFS(softwarefactory.EmbeddedTrellisFS)
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		printUsage()
		return 2
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "start":
		fs := flag.NewFlagSet("start", flag.ContinueOnError)
		repo := fs.String("repo", ".", "repository root path")
		recipe := fs.String("recipe", "", "optional recipe name or path (defaults to handoff_contract.next_recipe from .trellis/handoffs/)")
		runID := fs.String("run-id", "", "optional run identifier")
		mode := fs.String("mode", runner.ModeInteractive, "execution mode: interactive | dry-run | exec")
		fresh := fs.Bool("fresh", false, "disable automatic fast-forwarding past pre-existing handoff/spec artifacts")
		sopsEnv := fs.String("sops-env", "", "optional encrypted secrets file for safe_output")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		st, err := runner.Start(runner.RunOptions{
			RepoDir:     *repo,
			RecipePath:  *recipe,
			RunID:       *runID,
			Mode:        *mode,
			Fresh:       *fresh,
			SopsEnvFile: *sopsEnv,
		})
		writeJSON(st)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 1
		}
		return exitForStatus(st.Status)

	case "status":
		fs := flag.NewFlagSet("status", flag.ContinueOnError)
		repo := fs.String("repo", ".", "repository root path")
		runID := fs.String("run", "", "run identifier")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if *runID == "" {
			fmt.Fprintln(os.Stderr, "status requires --run <id>")
			return 2
		}
		st, err := runner.LoadState(*repo, *runID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 2
		}
		writeJSON(st)
		return 0

	case "complete-stage":
		fs := flag.NewFlagSet("complete-stage", flag.ContinueOnError)
		repo := fs.String("repo", ".", "repository root path")
		runID := fs.String("run", "", "run identifier")
		stage := fs.String("stage", "", "stage ID (defaults to current paused stage)")
		ticket := fs.String("ticket", "", "admitted ticket ID")
		step := fs.String("step", "", "requested skill step")
		attempt := fs.Int("attempt", 0, "ticket attempt")
		note := fs.String("note", "", "optional completion summary")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if *runID == "" {
			fmt.Fprintln(os.Stderr, "complete-stage requires --run <id>")
			return 2
		}
		st, err := runner.ReportStage(*repo, *runID, *stage, *note, runner.StepReport{TicketID: *ticket, StepID: *step, Attempt: *attempt})
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 1
		}
		writeJSON(st)
		return 0

	case "approve":
		fs := flag.NewFlagSet("approve", flag.ContinueOnError)
		repo := fs.String("repo", ".", "repository root path")
		runID := fs.String("run", "", "run identifier")
		stage := fs.String("stage", "", "stage ID (defaults to current paused stage)")
		commit := fs.String("commit", "", "exact revision of a pending solo PR decision")
		approver := fs.String("approver", "", "named human approver")
		note := fs.String("note", "", "optional Explainability Bar attestation or approval note")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if *runID == "" || *approver == "" {
			fmt.Fprintln(os.Stderr, "approve requires --run <id> and --approver <name>")
			return 2
		}
		st, err := runner.ApproveCommit(*repo, *runID, *stage, *approver, *note, *commit)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 1
		}
		writeJSON(st)
		return 0

	case "resume":
		fs := flag.NewFlagSet("resume", flag.ContinueOnError)
		reverify := fs.String("reverify", "", "restart verification for an intentional new head on the linked PR")
		var number int
		fs.Func("pr", "read GitHub pull request reviews and checks for this number", func(raw string) error {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 || number != 0 {
				return fmt.Errorf("expected one positive PR number")
			}
			number = n
			return nil
		})
		gates := fs.Bool("execute-gates", false, "dispatch an interactive gate-only ticket")
		repo := fs.String("repo", ".", "repository root path")
		runID := fs.String("run", "", "run identifier")
		sopsEnv := fs.String("sops-env", "", "optional encrypted secrets file for safe_output")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if *runID == "" || fs.NArg() != 0 {
			fmt.Fprintln(os.Stderr, "resume requires --run <id> and an optional positive --pr <number>")
			return 2
		}
		st, err := runner.Resume(runner.RunOptions{
			PRNumber: number, Reverify: *reverify,
			ExecuteGates: *gates,
			RepoDir:      *repo,
			RunID:        *runID,
			SopsEnvFile:  *sopsEnv,
		})
		writeJSON(st)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 1
		}
		return exitForStatus(st.Status)

	case "next":
		fs := flag.NewFlagSet("next", flag.ContinueOnError)
		repo := fs.String("repo", ".", "repository root path")
		runID := fs.String("run", "", "run identifier")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if *runID == "" {
			fmt.Fprintln(os.Stderr, "next requires --run <id>")
			return 2
		}
		na, err := runner.ComputeNextAction(*repo, *runID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 2
		}
		writeJSON(na)
		return 0

	case "verify-audit":
		fs := flag.NewFlagSet("verify-audit", flag.ContinueOnError)
		repo := fs.String("repo", ".", "repository root path")
		runID := fs.String("run", "", "run identifier")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if *runID == "" {
			fmt.Fprintln(os.Stderr, "verify-audit requires --run <id>")
			return 2
		}
		count, err := runner.VerifyAuditChain(*repo, *runID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "AUDIT CHAIN INVALID: %v\n", err)
			return 1
		}
		writeJSON(map[string]any{
			"run_id":          *runID,
			"audit_chain":     "VERIFIED",
			"entries_checked": count,
		})
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", sub)
		printUsage()
		return 2
	}
}

func exitForStatus(status string) int {
	switch status {
	case runner.StatusCompleted, runner.StatusWaitingHITL:
		return 0
	default:
		return 1
	}
}

func writeJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "Usage: trellis-run <start|status|next|complete-stage|approve|resume|verify-audit> [flags]")
}
