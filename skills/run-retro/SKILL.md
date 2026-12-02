---
name: run-retro
description: >-
  Runs a periodic batch retrospective over .trellis/observations/, verdicts,
  git churn, and guardrail scorecards to cluster candidate weeds, get human
  triage approval, and coordinate gardening. Use after PR milestones or weekly.
  Do not use for single-note capture or routine feature coding.
license: FSL-1.1-ALv2
compatibility: Workspace with trellis-retro on PATH and read/write access to .trellis/.
metadata:
  version: "1.0.0"
  category: "gardening"
  explicit_only: "true"
  tool_profile: "workspace-write"
allowed-tools: Read Write Edit Glob Grep Bash(trellis-retro *)
---
# Run Retro

Run a periodic 4-stream batch retrospective to identify recurring weeds across PRs, retire or escalate stale guardrails, and route approved fixes up the Inverted Pyramid—directly in your active session without needing to remember recipe paths.

## Procedure

1. **Generate the 4-stream deterministic digest.** Run `trellis-retro digest --target . --since 14d --json --out .trellis/tmp/retro-digest.json` (adjust `--since` if the user specifies a milestone, tag, or window).
2. **Inspect evidence before clustering.** Read `.trellis/tmp/retro-digest.json` and inspect linked observations, verdict findings (`candidate_rule`, `CHALLENGE`, `BLOCK`), git revert/fixup diffs, and any `retirement_alerts`.
3. **Cluster and classify every candidate weed.** Follow [retro-protocol.md](references/retro-protocol.md):
   - Group related observations, verdicts, and churn hotspots into concrete weed clusters.
   - Classify each cluster's **scope**: `repo` (belongs in this repository) vs. `factory` (belongs upstream in the shared software factory).
   - Recommend an action per cluster: `graduate` (highest-leverage Inverted Pyramid layer: `code_api_redesign` > `static_analysis_and_hook` > `runtime_verification` > `prose_last_resort`), `watch` (single occurrence worth tracking), or `dismiss` (one-off noise).
4. **Emit the human decision table and stop.** Populate [retro-summary-template.md](assets/retro-summary-template.md) at `.trellis/tmp/retro-summary.md` and wait for explicit human selection of which clusters to graduate, watch, or dismiss.
5. **Record triage decisions after approval.**
   - For each approved `repo` weed to graduate, write a structured `.trellis/postmortems/PM-YYYY-XXXX.yaml` conforming to `schemas/postmortem.schema.json`.
   - For each approved `factory` weed, write a concise upstream issue brief in `.trellis/tmp/upstream-factory-weeds.md` instead of hacking around it locally.
   - Run `trellis-retro resolve --target . --id <OBS-id> --status <graduated|watching|dismissed> ...` on every triaged observation so it never re-surfaces as stale noise.

## Hard Boundaries

- **Never auto-graduate without human sign-off:** Always present `.trellis/tmp/retro-summary.md` and wait for human triage before creating permanent rules or resolving observations.
- **Reject prose reflex:** Default to mechanical checks or safer APIs; justify any `prose_last_resort` recommendation explicitly.
- **No giant mixed diffs:** Each graduated `repo` weed must map to its own scoped ticket and paired failing-to-passing regression test.
