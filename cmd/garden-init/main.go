package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BrianJOC/software-factory/internal/garden"
)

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
	case "init":
		fs := flag.NewFlagSet("init", flag.ContinueOnError)
		target := fs.String("target", ".", "target garden repository path")
		starters := fs.Bool("with-starters", false, "create starter constraints.md and feature-map.md if missing")
		maturity := fs.String("maturity", "", "optional initial maturity profile to write to .trellis/garden.yaml (mvp|maintained|critical)")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		res, err := garden.InitGarden(*target, garden.InitOptions{WithStarters: *starters, Maturity: *maturity})
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 2
		}
		writeJSON(res)
		return 0

	case "sync":
		fs := flag.NewFlagSet("sync", flag.ContinueOnError)
		target := fs.String("target", ".", "target garden repository path")
		factoryPath := fs.String("factory", ".", "canonical software-factory repository path")
		readOnly := fs.Bool("readonly", true, "apply OS read-only permissions (chmod a-w) to .agents/skills")
		allowDirty := fs.Bool("allow-dirty", false, "allow syncing from an uncommitted factory repo for local testing")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		lock, err := garden.SyncSkills(*target, *factoryPath, garden.SyncOptions{
			ReadOnly:   *readOnly,
			AllowDirty: *allowDirty,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 1
		}
		writeJSON(lock)
		return 0

	case "promote":
		fs := flag.NewFlagSet("promote", flag.ContinueOnError)
		from := fs.String("from", "", "path to staged candidate skill directory (e.g. ~/.hermes/factory-inbox/<skill>)")
		factoryPath := fs.String("factory", ".", "canonical software-factory repository path")
		overwrite := fs.Bool("overwrite", false, "allow updating an existing skill on a feature branch")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if *from == "" {
			fmt.Fprintln(os.Stderr, "promote requires --from <candidate-skill-dir>")
			return 2
		}
		res, err := garden.PromoteSkill(*from, *factoryPath, *overwrite)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 1
		}
		writeJSON(res)
		return 0

	case "audit":
		fs := flag.NewFlagSet("audit", flag.ContinueOnError)
		target := fs.String("target", ".", "target garden repository path")
		maturity := fs.String("maturity", "", "optional maturity override (mvp|maintained|critical)")
		jsonOut := fs.Bool("json", false, "emit JSON readiness report")
		out := fs.String("out", "", "optional path to write JSON readiness report")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		report := garden.AuditGardenWithOptions(*target, garden.AuditOptions{Maturity: *maturity})
		if *out != "" {
			if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
				fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
				return 2
			}
			data, _ := json.MarshalIndent(report, "", "  ")
			if err := os.WriteFile(*out, append(data, '\n'), 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
				return 2
			}
		}
		if *jsonOut {
			writeJSON(report)
		} else {
			fmt.Printf("garden-init audit: status=%s mode=%s maturity=%s stacks=%v score=%d%%\n",
				report.OverallStatus, report.Mode, report.Maturity, report.DetectedStacks, report.ScorePct)
			for _, c := range report.Checks {
				fmt.Printf("  [%s] %s (%s): %s\n", c.Status, c.ID, c.Severity, c.Detail)
				if c.Remediation != "" {
					fmt.Printf("         fix: %s\n", c.Remediation)
				}
			}
		}
		return report.ExitCode

	case "ratchet":
		fs := flag.NewFlagSet("ratchet", flag.ContinueOnError)
		target := fs.String("target", ".", "target garden repository path")
		tool := fs.String("tool", "", "static analyzer or boundary tool identifier")
		violations := fs.Int("violations", -1, "current observed violation count")
		tighten := fs.Bool("tighten", false, "initialize or lower frozen ceiling in .trellis/baseline.json")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if *tool == "" || *violations < 0 {
			fmt.Fprintln(os.Stderr, "ratchet requires --tool <name> and --violations <non-negative-int>")
			return 2
		}
		res, err := garden.CheckOrTightenRatchet(*target, *tool, *violations, *tighten)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 2
		}
		writeJSON(res)
		return res.ExitCode

	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", sub)
		printUsage()
		return 2
	}
}

func writeJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "Usage: garden-init <init|sync|promote|audit|ratchet> [flags]")
}
