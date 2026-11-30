---
name: slice-tickets
description: >-
  Decomposes a specification and handoff.yaml into vertical-slice tracer-bullet
  tickets with AFK/HITL modes, typed DAG dependencies, write_allowlists, and
  100% active DEC-xxx coverage. Use when planning work into atomic tickets.
  Do not use for writing implementation code.
license: FSL-1.1-ALv2
compatibility: Workspace with read/write access to .trellis/tickets/ and bin/verify-gate.
metadata:
  version: "1.0.0"
  category: "intake"
  tool_profile: "workspace-write"
allowed-tools: Read Write Glob Grep Bash(verify-gate *)
---
# Slice Tickets

Break an approved specification and `handoff.yaml` into narrow, end-to-end vertical-slice tickets stored in `.trellis/tickets/<id>.md` conforming to `schemas/ticket.schema.json`.

## Procedure

1. **Read canonical inputs.** Load `.trellis/handoffs/<id>.yaml` and its referenced `specification.spec_path` (verifying `spec_hash` matches).
2. **Design vertical tracer-bullet slices.** Consult [slicing-heuristics.md](references/slicing-heuristics.md) to cut thin end-to-end slices (2–6 slices for Tier 2, phased graph for Tier 3) rather than horizontal layer-only tickets.
3. **Assign collision-free IDs and execution modes.**
   - Generate unique slug/hash IDs matching `^[a-z]{2,4}-[a-z0-9]{4,12}$` (e.g., `tr-7c4e91`).
   - Tag each slice `AFK` (unattended autonomous execution) or `HITL` (requires human judgment, credentials, or external provisioning).
4. **Declare strict scope and dependencies.**
   - Populate `scope.write_allowlist` strictly within the handoff's `blast_radius_budget.allowed_paths` and disjoint from `forbidden_paths`.
   - Model prerequisites with typed `dependencies` (`blocks`, `conditional-blocks`, `waits-for`, `parent-child`, `discovered-from`, `related`, `supersedes`) with zero cycles.
   - Keep external issue tracker IDs isolated inside `external_refs`.
5. **Write tickets from template.** Create `.trellis/tickets/<id>.md` using [ticket-template.md](assets/ticket-template.md) with explicit `acceptance_criteria` and runnable `verification_commands`.
6. **Prove 100% active decision coverage.** Run `verify-gate decision-coverage --handoff <handoff.yaml> --tickets .trellis/tickets/` and resolve any missing `DEC-xxx` ID or DAG cycle until exit code `0` (`VERIFIED`).

## Hard Boundaries

- **100% active `DEC-xxx` coverage:** Every `status: active` decision in `handoff.yaml` must appear in at least one ticket's `decision_ids`.
- **No overlapping write allowlists across concurrent slices:** Parallel ready slices must own disjoint files to prevent merge collisions.
- **No monolithic tickets:** Keep each slice bounded within `blast_radius_budget.max_files_per_slice`.
