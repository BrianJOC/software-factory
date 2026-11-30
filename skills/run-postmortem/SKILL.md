---
name: run-postmortem
description: >-
  Performs Pinpoint-Aggregate-Inject-Prove forensics on incidents, PR reverts,
  or repeated review bounces, routing permanent fixes up the Inverted Pyramid
  instead of bloating prose. Use after recurring failures or reverts. Do not
  use for routine feature development.
license: FSL-1.1-ALv2
compatibility: Workspace with read/write access to .trellis/postmortems/.
metadata:
  version: "1.0.0"
  category: "gardening"
  tool_profile: "workspace-write"
allowed-tools: Read Write Glob Grep
---
# Run Postmortem

Convert production incidents, PR reverts, eval regressions, or repeated substantive review comments into a structured postmortem routing record (`.trellis/postmortems/<id>.yaml`) conforming to `schemas/postmortem.schema.json`.

## Procedure

1. **Filter signal from noise.** Exclude one-off stylistic nits. Proceed only for substantive failures (broken contracts, hallucinated APIs, ignored boundaries, security defects, reverts, or >=2 repeated review bounces).
2. **Pinpoint causal edit and ghost nodes.** Trace each linked session/PR to:
   - The exact edit index (`fault_edit_index`) that introduced the defect.
   - `ghost_nodes`: existing ADRs, schemas, or contracts the session never read.
3. **Classify root cause.** Assign exactly one of the 6 taxonomy classes in [inverted-pyramid-router.md](references/inverted-pyramid-router.md): `missing_context`, `ignored_convention`, `lost_subagent_handoff`, `hallucinated_api`, `plan_drift`, or `tool_permission`.
4. **Route up the Inverted Pyramid.** Choose the highest-leverage deterministic layer (`code_api_redesign` > `static_analysis_and_hook` > `runtime_verification` > `prose_last_resort`). Explicitly document `prose_bloating_rejected_reason` explaining why adding prose to `AGENTS.md` is rejected (or why no deterministic check exists if `prose_last_resort` is chosen).
5. **Specify permanent artifacts and holdout scorecard.** Populate [postmortem-template.yaml](assets/postmortem-template.yaml) with:
   - Concrete `permanent_artifacts` (with remediation messages citing governing ADRs/constraints).
   - `holdout_split_pct: 20`, initial `scorecard_metrics`, `review_after_days`, and an explicit `retirement_rule`.

## Hard Boundaries

- **Reject prose reflex:** Never treat appending another rule to `AGENTS.md` as the default fix.
- **Evidence-backed clustering:** Cite exact PR URLs, session IDs, and ghost nodes—never invent forensic details.
- **Human promotion gate:** Leave `approved_by: null` until a human reviewer signs off on activating the permanent artifact.
