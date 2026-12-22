package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/BrianJOC/software-factory/internal/gate"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		printUsage()
		return gate.ExitInconclusive
	}
	sub := args[0]
	rest := args[1:]

	var receipt gate.Receipt
	var outPath string

	switch sub {
	case "tier3":
		fs := flag.NewFlagSet("tier3", flag.ContinueOnError)
		repo := fs.String("repo", ".", "clean ticket checkout")
		base := fs.String("base", os.Getenv("TRELLIS_SLICE_BASE"), "trusted slice base, defaults to origin/main")
		secrets := fs.Bool("secrets", false, "include secret-guard in the contract check")
		root := os.Getenv("TRELLIS_FACTORY_ROOT")
		fs.Func("factory", "factory root containing contracts and schemas", func(value string) error {
			if strings.TrimSpace(value) == "" {
				return fmt.Errorf("explicit factory root must be nonempty")
			}
			root = value
			return nil
		})
		ticket := fs.String("ticket", "", "assigned ticket path")
		handoff := fs.String("handoff", "", "active handoff path")
		if fs.Parse(rest) != nil || fs.NArg() != 0 || *handoff == "" || *ticket == "" {
			return gate.ExitInconclusive
		}
		schemas := gate.BundledContracts
		if root != "" {
			schemas = filepath.Join(root, "schemas")
		}
		if *base == "" {
			*base = "origin/main"
		}
		checks := gate.CheckTier3(gate.Tier3Inputs{
			Repo: *repo, Ticket: *ticket, Handoff: *handoff, Base: *base,
			ExpectedHead: os.Getenv("TRELLIS_SLICE_HEAD"), Schemas: schemas, Factory: root, Secrets: *secrets,
			ValidateContracts: func(dir string) int {
				cmd := exec.Command("validate-factory", "--root", dir, "--strict", "--check-recipes")
				if err := cmd.Run(); err != nil {
					if failure, ok := err.(*exec.ExitError); ok && failure.ExitCode() == gate.ExitFail {
						return gate.ExitFail
					}
					return gate.ExitInconclusive
				}
				return gate.ExitVerified
			},
		})
		enc := json.NewEncoder(os.Stdout)
		for _, check := range checks {
			if err := enc.Encode(check); err != nil {
				return gate.ExitInconclusive
			}
			if check.ExitCode != 0 {
				return check.ExitCode
			}
		}
		if len(checks) != 4 {
			return gate.ExitInconclusive
		}
		return gate.ExitVerified
	case "provenance":
		fs := flag.NewFlagSet("provenance", flag.ContinueOnError)
		repo := fs.String("repo", ".", "repository checkout")
		base := fs.String("base", "origin/main", "ancestor commit")
		out := fs.String("out", "", "output receipt")
		if fs.Parse(rest) != nil || fs.NArg() != 0 {
			return gate.ExitInconclusive
		}
		outPath = *out
		receipt = gate.CheckCheckout(*repo, *base)
	case "diff-integrity":
		fs := flag.NewFlagSet("diff-integrity", flag.ContinueOnError)
		repo := fs.String("repo", ".", "git repository directory")
		base := fs.String("base", "", "base git ref")
		head := fs.String("head", "", "head git ref")
		diffFile := fs.String("diff-file", "", "path to unified diff file (overrides git diff)")
		out := fs.String("out", "", "optional path to write JSON receipt")
		if err := fs.Parse(rest); err != nil {
			return gate.ExitInconclusive
		}
		outPath = *out
		receipt = gate.CheckDiffIntegrityFromInputs(*repo, *base, *head, *diffFile)

	case "blast-radius":
		fs := flag.NewFlagSet("blast-radius", flag.ContinueOnError)
		repo := fs.String("repo", ".", "git repository directory")
		ticket := fs.String("ticket", "", "path to ticket (.md or .json)")
		handoff := fs.String("handoff", "", "optional path to handoff.yaml")
		schemas := fs.String("schemas", gate.BundledContracts, "additional schema directory (canonical schemas are built in)")
		base := fs.String("base", "", "base git ref")
		head := fs.String("head", "", "head git ref")
		changed := fs.String("changed-files", "", "comma-separated changed file paths (overrides git diff)")
		out := fs.String("out", "", "optional path to write JSON receipt")
		if err := fs.Parse(rest); err != nil {
			return gate.ExitInconclusive
		}
		if *schemas == "" {
			return gate.ExitInconclusive
		}
		if *ticket == "" {
			fmt.Fprintln(os.Stderr, "blast-radius requires --ticket <path>")
			return gate.ExitInconclusive
		}
		var explicit []string
		if strings.TrimSpace(*changed) != "" {
			for _, part := range strings.Split(*changed, ",") {
				if s := strings.TrimSpace(part); s != "" {
					explicit = append(explicit, s)
				}
			}
		}
		outPath = *out
		receipt = gate.CheckBlastRadiusFromInputs(*repo, *ticket, *handoff, *schemas, *base, *head, explicit)

	case "decision-coverage":
		fs := flag.NewFlagSet("decision-coverage", flag.ContinueOnError)
		repo := fs.String("repo", ".", "git repository directory")
		handoff := fs.String("handoff", "", "path to handoff.yaml")
		tickets := fs.String("tickets", "", "comma-separated ticket files or directories")
		schemas := fs.String("schemas", gate.BundledContracts, "additional schema directory (canonical schemas are built in)")
		out := fs.String("out", "", "optional path to write JSON receipt")
		if err := fs.Parse(rest); err != nil {
			return gate.ExitInconclusive
		}
		if *schemas == "" {
			return gate.ExitInconclusive
		}
		if *handoff == "" || *tickets == "" {
			fmt.Fprintln(os.Stderr, "decision-coverage requires --handoff <path> and --tickets <dir-or-files>")
			return gate.ExitInconclusive
		}
		var inputs []string
		for _, part := range strings.Split(*tickets, ",") {
			if s := strings.TrimSpace(part); s != "" {
				inputs = append(inputs, s)
			}
		}
		outPath = *out
		receipt = gate.CheckDecisionCoverageWithGit(*repo, *handoff, inputs, *schemas)

	case "secret-guard":
		fs := flag.NewFlagSet("secret-guard", flag.ContinueOnError)
		repo := fs.String("repo", ".", "git repository directory")
		base := fs.String("base", "", "base git ref")
		head := fs.String("head", "", "head git ref")
		diffFile := fs.String("diff-file", "", "path to unified diff file (overrides git diff)")
		staged := fs.Bool("staged", false, "inspect git staged changes (--cached)")
		out := fs.String("out", "", "optional path to write JSON receipt")
		if err := fs.Parse(rest); err != nil {
			return gate.ExitInconclusive
		}
		outPath = *out
		receipt = gate.CheckSecretGuardFromInputs(*repo, *base, *head, *diffFile, *staged)

	case "redact":
		fs := flag.NewFlagSet("redact", flag.ContinueOnError)
		inPath := fs.String("in", "", "input file to redact (defaults to stdin when omitted)")
		out := fs.String("out", "", "optional output file path (written mode 0600; defaults to stdout)")
		if err := fs.Parse(rest); err != nil {
			return gate.ExitInconclusive
		}
		var raw []byte
		var err error
		if *inPath != "" {
			raw, err = os.ReadFile(*inPath)
		} else {
			raw, err = io.ReadAll(os.Stdin)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "redact read error: %v\n", err)
			return gate.ExitInconclusive
		}
		redacted, _ := gate.RedactText(string(raw))
		if *out != "" {
			if err := gate.WriteRedactedFile(*out, redacted); err != nil {
				fmt.Fprintf(os.Stderr, "redact write error: %v\n", err)
				return gate.ExitInconclusive
			}
			return gate.ExitVerified
		}
		_, _ = io.WriteString(os.Stdout, redacted)
		return gate.ExitVerified

	case "plan-guard":
		fs := flag.NewFlagSet("plan-guard", flag.ContinueOnError)
		planPath := fs.String("plan", "", "path to Terraform/OpenTofu plan.json (from show -json)")
		repo := fs.String("repo", ".", "optional repository root for .trellis/garden.yaml protected types and git SHA")
		waiver := fs.String("waiver", "", "optional YAML/JSON file listing human-approved destructive resource addresses")
		allowTargeted := fs.Bool("allow-targeted", false, "allow plans generated with -target")
		out := fs.String("out", "", "optional path to write JSON receipt")
		if err := fs.Parse(rest); err != nil {
			return gate.ExitInconclusive
		}
		if *planPath == "" {
			fmt.Fprintln(os.Stderr, "plan-guard requires --plan <plan.json>")
			return gate.ExitInconclusive
		}
		outPath = *out
		receipt = gate.CheckPlanGuardFromFile(*planPath, gate.PlanGuardOptions{
			AllowTargeted: *allowTargeted,
			WaiverFile:    *waiver,
			RepoDir:       *repo,
		})

	case "assumption-graph":
		fs := flag.NewFlagSet("assumption-graph", flag.ContinueOnError)
		repo := fs.String("repo", ".", "repository root for resolving --dirs, validating code_refs, and resolving git HEAD")
		dirs := fs.String("dirs", "docs", "comma-separated directories to walk recursively for *.md assumption nodes")
		schemas := fs.String("schemas", "schemas", "path to schemas directory containing assumption-node.schema.json")
		requireNodes := fs.Bool("require-nodes", false, "fail closed (INCONCLUSIVE exit 2) if zero graph nodes are discovered")
		strictSuperseded := fs.Bool("strict-superseded", false, "fail (exit 1) when active nodes depend directly or transitively on superseded nodes")
		warnOrphans := fs.Bool("warn-orphans", false, "report non-blocking orphan active requirements in details.orphan_requirements")
		out := fs.String("out", "", "optional path to write JSON receipt")
		if err := fs.Parse(rest); err != nil {
			return gate.ExitInconclusive
		}
		var dirList []string
		for _, part := range strings.Split(*dirs, ",") {
			if s := strings.TrimSpace(part); s != "" {
				dirList = append(dirList, s)
			}
		}
		outPath = *out
		receipt = gate.CheckAssumptionGraph(gate.AssumptionGraphOptions{
			RepoDir:          *repo,
			Dirs:             dirList,
			SchemaDir:        *schemas,
			RequireNodes:     *requireNodes,
			StrictSuperseded: *strictSuperseded,
			WarnOrphans:      *warnOrphans,
		})

	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", sub)
		printUsage()
		return gate.ExitInconclusive
	}

	if outPath != "" {
		if err := receipt.WriteFile(outPath); err != nil {
			fmt.Fprintf(os.Stderr, "failed to write receipt %s: %v\n", outPath, err)
			return gate.ExitInconclusive
		}
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(receipt)
	return receipt.ExitCode
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "Usage: verify-gate <tier3|provenance|diff-integrity|blast-radius|decision-coverage|secret-guard|redact|plan-guard|assumption-graph> [flags]")
}
