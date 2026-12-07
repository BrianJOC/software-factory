---
name: grill-and-size
description: >-
  Interrogates task intent, surfaces irreversibility, builds a DEC-xxx Decision
  Ledger, and routes work to Tier 1, 2, or 3. Use when scoping new features,
  bugfixes, or architecture changes. Do not use for writing production code.
license: FSL-1.1-ALv2
compatibility: Read-only repository workspace with handoff artifact output.
metadata:
  version: "1.0.0"
  category: "intake"
  tool_profile: "read-only"
allowed-tools: Read Glob Grep
---
# Grill and Size

Convert an ambiguous engineering request into a machine-validated intake handoff (`.trellis/handoffs/<handoff_id>.yaml`) with an explicit Decision Ledger and effort tier before any code is modified.

## Procedure

1. **Inspect existing context first.** Read the repository's `AGENTS.md`, `constraints.md`, and directly affected modules so questions target real gaps instead of facts already in code.
2. **Surface unknowns and irreversibility.** Interrogate the requester on:
   - Exact user-visible outcome and non-goals.
   - Data, schema, security, tenancy, or public-contract boundaries (one-way vs. two-way doors).
   - Edge cases, failure modes, and rollback paths.
   - Concrete verification proof that distinguishes pass from failure.
3. **Classify the Effort Tier.** Consult [tier-rubric.md](references/tier-rubric.md) to score `consequence`, `uncertainty`, `reversibility`, and `evidence_strength`, then assign `tier-1-direct`, `tier-2-standard`, or `tier-3-heavy`.
4. **Record the Decision Ledger (`DEC-xxx`).** Assign every materially resolved answer a sequential ID (`DEC-001`, `DEC-002`, ...) with:
   - `status`: `active` (or `revised`, `deferred`, `superseded` when updating an existing handoff).
   - `question`: exact question asked.
   - `raw_answer`: requester's unedited decision.
   - `normalized_constraint`: single testable requirement derived from the answer.
   - `verification_ref`: planned test path, contract check, or verification command.
5. **Separate empirical assumptions (`ASSUMP-xxx`) from decisions (`DEC-xxx`).** Keep human engineering choices in `DEC-xxx`. Only when the design depends on a falsifiable empirical claim about an external system, toolchain, latency, or API whose falsification would invalidate downstream specs or ADRs, record a load-bearing `ASSUMP-xxx` candidate (Anti-Weed Rule #1: never create speculative `ASSUMP-xxx` entries).
6. **Define the Blast-Radius Budget.** List explicit `allowed_paths`, `forbidden_paths`, and `max_files_per_slice` to bound downstream edits.
7. **Emit the Handoff Artifact.** Populate [handoff-template.yaml](assets/handoff-template.yaml) conforming to `schemas/handoff.schema.json`.

## Hard Boundaries

- **Stop before implementation:** Set `handoff_contract.stop_before_implementation: true` for all `tier-2-standard` and `tier-3-heavy` handoffs. Never modify production code, tests, or migrations during intake.
- **No silent compression:** Preserve negative requirements ("never return 503", "no raw SQL") verbatim in `decision_ledger`.
- **Single-source truth:** Record unresolved questions explicitly as blockers rather than guessing defaults on one-way doors.
- **Anti-Weed Rule #1:** Never conflate design choices (`DEC-xxx`) with empirical facts (`ASSUMP-xxx`), and never manufacture speculative `ASSUMP-xxx` entries without a genuine load-bearing dependency.
