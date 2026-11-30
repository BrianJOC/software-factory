---
name: review-north-star
description: >-
  Verifies implementation aligns strictly with the top-level project goal,
  handoff.yaml, and active DEC-xxx decisions while ignoring builder chat
  history. Outputs verdict.json (PASS, CHALLENGE, BLOCK). Use to catch goal
  drift and yak-shaving. Do not use for writing code.
license: FSL-1.1-ALv2
compatibility: Read-only ephemeral workspace with handoff.yaml, spec, diff, and receipts.
metadata:
  version: "1.0.0"
  category: "review-council"
  explicit_only: "true"
  tool_profile: "read-only"
  isolation_intent: "read_only_ephemeral_fresh_context"
allowed-tools: Read
---
# Review North Star

Verify that the delivered diff satisfies the original top-level goal and active `DEC-xxx` decisions—ignoring all intermediate builder chat logs, justifications, and sunk-cost explanations.

## Strict Input Quarantine

Read **ONLY** these four artifacts:
1. Top-level intake `handoff.yaml` (including `decision_ledger` and `blast_radius_budget`) and frozen `spec.md` (`spec_hash`).
2. Target ticket (`acceptance_criteria` and `decision_ids`).
3. Raw git diff for `evaluated_commit_sha`.
4. Out-of-band `verify-gate` receipt and Evidence Packet.

**Ignore completely:** builder conversation transcripts, intermediate scratch notes, and persuasive PR narratives.

## Procedure

1. **Verify `spec_hash` and scope alignment.** Confirm the ticket and Evidence Packet match the approved `handoff.yaml` `spec_hash` and touch only paths justified by the requested outcome.
2. **Audit every active `DEC-xxx` constraint.** Apply [alignment-rubric.md](references/alignment-rubric.md) to grade each relevant decision strictly as `VERIFIED`, `NOT_VERIFIED`, or `INCONCLUSIVE`.
3. **Detect drift and yak-shaving.** Flag speculative abstractions, unrequested refactors, renamed symbols outside scope, or "gold-plating" that expands maintenance surface without serving the stated goal.
4. **Emit `verdict.json`.** Populate [verdict-template.json](assets/verdict-template.json) conforming to `schemas/verdict.schema.json` with `reviewer.builder_reasoning_stripped: true` and `expires_on_commit_change: true`.

## Verdict Semantics

- **`PASS`:** Every relevant `DEC-xxx` is `VERIFIED`, diff directly fulfills the top-level goal, and zero unrequested drift exists.
- **`CHALLENGE`:** Scope creep, yak-shaving, or any `INCONCLUSIVE` decision lacking proof.
- **`BLOCK`:** Violated or omitted active `DEC-xxx` decision, mismatched `spec_hash`, or implementation solving a different problem than requested.
