package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BrianJOC/software-factory/internal/retro"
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
	case "capture":
		fs := flag.NewFlagSet("capture", flag.ContinueOnError)
		target := fs.String("target", ".", "target repository path")
		source := fs.String("source", "human-pr-review", "observation source (human-pr-review|external-review|post-merge-fix|agent-friction|prod-incident)")
		summary := fs.String("summary", "", "concise summary of the correction or friction")
		scope := fs.String("scope", retro.ScopeUnknown, "scope hint (repo|factory|unknown)")
		ref := fs.String("ref", "", "PR URL/number, issue ID, or external review reference")
		files := fs.String("files", "", "comma-separated affected file paths")
		tags := fs.String("tags", "", "comma-separated topic tags (e.g. auth,ansible,migrations)")
		excerpt := fs.String("excerpt", "", "optional quote or snippet from review feedback")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		res, err := retro.CaptureObservation(*target, retro.CaptureOptions{
			Source:  *source,
			Summary: *summary,
			Scope:   *scope,
			Ref:     *ref,
			Files:   splitCSV(*files),
			Tags:    splitCSV(*tags),
			Excerpt: *excerpt,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 2
		}
		writeJSON(res)
		return 0

	case "list":
		fs := flag.NewFlagSet("list", flag.ContinueOnError)
		target := fs.String("target", ".", "target repository path")
		status := fs.String("status", "open", "filter by status (open|watching|graduated|dismissed|all)")
		jsonOut := fs.Bool("json", false, "emit JSON list")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		obs, err := retro.LoadObservations(*target)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 2
		}
		filtered := []retro.Observation{}
		for _, o := range obs {
			if *status == "all" || o.Status == *status {
				filtered = append(filtered, o)
			}
		}
		if *jsonOut {
			writeJSON(filtered)
			return 0
		}
		if len(filtered) == 0 {
			fmt.Printf("No observations matching status=%s\n", *status)
			return 0
		}
		for _, o := range filtered {
			fmt.Printf("%s [%s | %s | scope=%s] %s\n", o.ObsID, o.Status, o.Source, o.Scope, o.Summary)
		}
		return 0

	case "resolve":
		fs := flag.NewFlagSet("resolve", flag.ContinueOnError)
		target := fs.String("target", ".", "target repository path")
		id := fs.String("id", "", "observation ID (e.g. OBS-20261201-a1b2c3d4)")
		status := fs.String("status", "", "new status (watching|graduated|dismissed)")
		scope := fs.String("scope", "", "optional updated scope (repo|factory|unknown)")
		pm := fs.String("pm", "", "linked postmortem ID (required when status=graduated)")
		reviewAfter := fs.String("review-after", "", "optional re-check window when status=watching (e.g. 14d)")
		reason := fs.String("reason", "", "one-line rationale for this triage decision")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		obs, err := retro.ResolveObservation(*target, retro.ResolveOptions{
			ObsID:        *id,
			Status:       *status,
			Scope:        *scope,
			PostmortemID: *pm,
			ReviewAfter:  *reviewAfter,
			Reason:       *reason,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 2
		}
		writeJSON(obs)
		return 0

	case "digest":
		fs := flag.NewFlagSet("digest", flag.ContinueOnError)
		target := fs.String("target", ".", "target repository path")
		since := fs.String("since", "14d", "git lookback window (e.g. 14d or commit/tag)")
		churn := fs.Int("churn-threshold", 3, "minimum touches in window to flag high-churn file")
		jsonOut := fs.Bool("json", false, "emit JSON digest")
		out := fs.String("out", "", "optional path to write JSON digest")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		d, err := retro.BuildRetroDigest(*target, retro.DigestOptions{
			Since:          *since,
			ChurnThreshold: *churn,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			return 2
		}
		for _, issue := range d.VerdictScan.Issues {
			fmt.Fprintf(os.Stderr, "verdict scan: %q: %s\n", issue.File, issue.Reason)
		}
		if *out != "" {
			if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
				fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
				return 2
			}
			data, _ := json.MarshalIndent(d, "", "  ")
			if err := os.WriteFile(*out, append(data, '\n'), 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
				return 2
			}
		}
		if *jsonOut {
			writeJSON(d)
		} else {
			printDigest(d)
		}
		if !d.VerdictScan.Complete {
			return 2
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", sub)
		printUsage()
		return 2
	}
}

func printDigest(d retro.RetroDigest) {
	fmt.Printf("trellis-retro digest (window=%s): open_obs=%d watching=%d verdicts=%d verdict_files_read=%d verdict_files_skipped=%d verdict_scan_complete=%t run_signals=%d git_signals=%d high_churn=%d retirement_alerts=%d invalidated_assumptions=%d clusters=%d\n",
		d.Window, len(d.OpenObservations), len(d.WatchObservations), len(d.VerdictSignals),
		d.VerdictScan.FilesRead, d.VerdictScan.FilesSkipped, d.VerdictScan.Complete,
		len(d.RunAuditSignals), len(d.GitSignals), len(d.HighChurnFiles), len(d.RetirementAlerts),
		len(d.InvalidatedAssumptions), len(d.CandidateClusters))
	for _, c := range d.CandidateClusters {
		fmt.Printf("  - %q (signals=%d, scope=%s) obs=%v verdicts=%q\n",
			c.ClusterKey, c.SignalCount, c.ScopeHint, c.ObservationIDs, c.VerdictRefs)
	}
	for _, a := range d.RetirementAlerts {
		fmt.Printf("  ! RETIRE/ESCALATE %s (%s): %s\n", a.PostmortemID, a.TargetLayer, a.Reason)
	}
	for _, inv := range d.InvalidatedAssumptions {
		fmt.Printf("  ! INVALIDATED %s (%s): invalidated_by=%s\n", inv.ID, inv.Path, inv.InvalidatedBy)
	}
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func writeJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "Usage: trellis-retro <capture|list|resolve|digest> [flags]")
}
