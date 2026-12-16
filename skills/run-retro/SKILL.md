---
name: run-retro
description: >-
  Runs a retrospective over .trellis/observations/, verdicts,
  git churn, and guardrail scorecards to cluster candidate weeds, get human
  triage approval, and coordinate gardening. Use before PR worktree cleanup,
  after PR milestones or weekly.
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

Run a periodic batch retrospective or review a single PR before cleanup. For a PR, work locally from its worktree root while the raw reviews are available.

## Procedure

1. **Generate the digest.** Run `trellis-retro digest --target . --since 14d --json --out .trellis/tmp/retro-digest.json`. Adjust `--since` for Git history. All direct `.trellis/verdicts/*.json` files remain in scope.
2. **Check the exit status and `verdict_scan` from this run.**
   - On exit 2 with `complete=false`, keep the usable partial results for diagnosis. Check `files_skipped` and investigate each `issues` entry using stderr. Rerun before triage or cleanup. On other errors, fix the failure and rerun. Never reuse a stale digest.
   - On exit 0, investigate unexpected zero `files_read` in the PR worktree and rerun. Successfully read files can yield zero `verdict_signals`.
3. **Inspect and cluster evidence.** Follow the [retro protocol](references/retro-protocol.md). Inspect linked observations, findings and revert or fixup diffs. Group related signals and churn hotspots. Review any `retirement_alerts` for retirement or escalation. Classify each lesson as `repo` for this repository or `factory` for shared tooling.
4. **Ask for explicit human decisions.** Fill in the [summary template](assets/retro-summary-template.md) at `.trellis/tmp/retro-summary.md`. Recommend `graduate`, `watch` or `dismiss` for each cluster. Present the table and wait for the human selection.
5. **Carry forward only approved, distilled actions.**
   - For a `repo` graduation, write a `.trellis/postmortems/PM-YYYY-XXXX.yaml` conforming to `schemas/postmortem.schema.json`. For an approved `factory` referral, draft a local upstream brief in `.trellis/tmp/upstream-factory-weeds.md`.
   - For a watch, agree on a review date. For a dismissal, record the reason. Use the protocol examples to update linked observations. Mark an observation `graduated` only with a linked postmortem via `--pm`. Leave a Factory referral open while it lacks one.
   - Before cleanup, have the human reviewer hand approved actions to an owner or backlog. A local draft disappears with the worktree.

## Hard Boundaries

- Keep raw reviews, the temporary digest and the decision table local and ephemeral. Never archive or upload them. Leave worktree cleanup to a separate manual decision. This skill deletes nothing.
- Never promote a rule or resolve an observation without explicit human approval.
- Prefer safer APIs and mechanical checks. Justify any `prose_last_resort` recommendation.
- Each graduated `repo` weed needs its own scoped ticket and failing-to-passing regression test.
