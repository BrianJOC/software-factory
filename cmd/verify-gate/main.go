package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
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
		schemas := fs.String("schemas", "schemas", "path to schemas directory")
		base := fs.String("base", "", "base git ref")
		head := fs.String("head", "", "head git ref")
		changed := fs.String("changed-files", "", "comma-separated changed file paths (overrides git diff)")
		out := fs.String("out", "", "optional path to write JSON receipt")
		if err := fs.Parse(rest); err != nil {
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
		schemas := fs.String("schemas", "schemas", "path to schemas directory")
		out := fs.String("out", "", "optional path to write JSON receipt")
		if err := fs.Parse(rest); err != nil {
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
	fmt.Fprintln(os.Stderr, "Usage: verify-gate <diff-integrity|blast-radius|decision-coverage> [flags]")
}
