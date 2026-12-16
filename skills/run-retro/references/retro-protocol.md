# Batch Retrospective & Weeding Protocol

Use this protocol for periodic batches and before PR worktree cleanup.

## Pre-cleanup check

Run `trellis-retro digest --target . --json` locally in the PR worktree while raw reviews are available. Check the exit status and `verdict_scan` from this invocation.

| Result | Next step |
| --- | --- |
| Exit 2 with `complete=false` | Use the surviving results for diagnosis. Check `files_skipped` and each file and reason in `issues` and stderr. A directory error can leave the skipped count at zero. Investigate and rerun before triage or cleanup. |
| Other exit 2 | Check flags, digest generation and output permissions. Fix the error and rerun. |
| Exit 0 with `files_read=0` | An empty or missing verdict directory counts as complete. If you expected reviews, check the worktree and direct `.trellis/verdicts/*.json` files and rerun. |
| Exit 0 with files read | Inspect `verdict_signals`. PASS contributes only findings with a nonempty `candidate_rule`. A successful read can yield zero signals. CHALLENGE and BLOCK each contribute every finding or one signal when there are no findings. |

Classify each selected lesson as `repo` or `factory` and ask a human to graduate, watch or dismiss it. The matrix below offers recommendations only. For example, a repeated gap in a shared gate could merit a `factory` graduation. After approval, draft only the distilled fix and regression case for upstream review. Have a human hand off the approved action to an owner or backlog before cleanup.

Keep raw reviews and the temporary digest local and ephemeral. Never archive or upload them. Carry forward only approved, distilled actions. No automatic promotion or deletion. Worktree cleanup is a separate manual decision.

## 1. Four Deterministic Evidence Streams

1. **Explicit observations (`.trellis/observations/OBS-*.yaml`):** Human PR corrections, external review feedback, post-merge fixes, and agent friction notes (`open` and `watching`).
2. **Verdicts & run audits (`.trellis/verdicts/*.json`, `.trellis/runs/*/audit.jsonl`):** Recurring `candidate_rule`, `CHALLENGE`, `BLOCK`, retry, and escalation events.
3. **Git history signals:** `Revert` commits, review/fixup commits, and high-churn files edited repeatedly within the retro window.
4. **Guardrail retirement alerts (`.trellis/postmortems/PM-*.yaml`):** Existing rules whose `review_after_days` elapsed, whose recurrence rate exceeds `15%`, or that prevented `0` defects across `30+` triggers.

## 2. Triage Decision Matrix

Apply commands only to existing observations after approval. Replace the sample ID and reason with the actual values. Mark an observation `graduated` only with a linked postmortem (`--pm`). Leave a Factory referral open until it has one.

| Signal Strength | Recommended Disposition | Next Artifact |
| :--- | :--- | :--- |
| `>= 2` independent occurrences OR `1` high-consequence security/data-loss defect | **`graduate`** | `repo` postmortem and scoped ticket or `factory` brief |
| `1` substantive occurrence with plausible recurrence | **`watch`** | `trellis-retro resolve --id OBS-20261201-a1b2c3d4 --status watching --review-after 14d --reason "Check for recurrence"` |
| One-off typo, style nit, or already fixed by an unrelated refactor | **`dismiss`** | `trellis-retro resolve --id OBS-20261201-a1b2c3d4 --status dismissed --reason "Fixed in refactor"` |
| Existing guardrail with recurrence `> 15%` or `0` prevents after `30` triggers | **`retire` / `escalate`** | Delete dead prose/lint OR escalate up to `code_api_redesign` |

## 3. Scope Split (`repo` vs. `factory`)

- **`repo` scope:** Missing module boundary, repo-specific API footgun, domain invariant, or target-stack linter rule. Graduate inside this repository.
- **`factory` scope:** Generic blind spot in shared verification gates, stack detection, recipe orchestration, or canonical skill references. Draft a local upstream brief for an approved graduation.

## 4. Inverted Pyramid Priority

Always propose the widest deterministic layer that prevents recurrence:
1. `code_api_redesign` (eliminate the footgun API or isolate by package structure)
2. `static_analysis_and_hook` (boundary test, custom lint with remediation message, fail-closed hook)
3. `runtime_verification` (out-of-band contract, smoke, or convergence check)
4. `prose_last_resort` (only when no deterministic check is feasible; must record `prose_bloating_rejected_reason` and a retirement window)
