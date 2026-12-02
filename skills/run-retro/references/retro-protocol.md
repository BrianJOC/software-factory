# Batch Retrospective & Weeding Protocol

Use this protocol when triaging `.trellis/tmp/retro-digest.json` across accumulated PRs, external reviews, and milestones.

## 1. Four Deterministic Evidence Streams

1. **Explicit observations (`.trellis/observations/OBS-*.yaml`):** Human PR corrections, external review feedback, post-merge fixes, and agent friction notes (`open` and `watching`).
2. **Verdicts & run audits (`.trellis/verdicts/*.json`, `.trellis/runs/*/audit.jsonl`):** Recurring `candidate_rule`, `CHALLENGE`, `BLOCK`, retry, and escalation events.
3. **Git history signals:** `Revert` commits, review/fixup commits, and high-churn files edited repeatedly within the retro window.
4. **Guardrail retirement alerts (`.trellis/postmortems/PM-*.yaml`):** Existing rules whose `review_after_days` elapsed, whose recurrence rate exceeds `15%`, or that prevented `0` defects across `30+` triggers.

## 2. Triage Decision Matrix

| Signal Strength | Recommended Disposition | Next Artifact |
| :--- | :--- | :--- |
| `>= 2` independent occurrences OR `1` high-consequence security/data-loss defect | **`graduate`** | `.trellis/postmortems/PM-YYYY-XXXX.yaml` + scoped ticket for deterministic guardrail |
| `1` substantive occurrence with plausible recurrence | **`watch`** | `trellis-retro resolve --status watching --review-after 14d` |
| One-off typo, style nit, or already fixed by an unrelated refactor | **`dismiss`** | `trellis-retro resolve --status dismissed --reason "..."` |
| Existing guardrail with recurrence `> 15%` or `0` prevents after `30` triggers | **`retire` / `escalate`** | Delete dead prose/lint OR escalate up to `code_api_redesign` |

## 3. Scope Split (`repo` vs. `factory`)

- **`repo` scope:** Missing module boundary, repo-specific API footgun, domain invariant, or target-stack linter rule. Graduate inside this repository.
- **`factory` scope:** Generic blind spot in shared verification gates, stack detection, recipe orchestration, or canonical skill references. Do **not** work around it with repo prose; log an upstream brief for the shared software factory.

## 4. Inverted Pyramid Priority

Always propose the widest deterministic layer that prevents recurrence:
1. `code_api_redesign` (eliminate the footgun API or isolate by package structure)
2. `static_analysis_and_hook` (boundary test, custom lint with remediation message, fail-closed hook)
3. `runtime_verification` (out-of-band contract, smoke, or convergence check)
4. `prose_last_resort` (only when no deterministic check is feasible; must record `prose_bloating_rejected_reason` and a retirement window)
