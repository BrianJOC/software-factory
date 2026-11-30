# North Star Goal-Alignment Rubric

## Decision Coverage Grading Rules

Grade every `DEC-xxx` ID tied to the ticket using the three-state rule:
- **`VERIFIED`:** The raw git diff implements the normalized constraint AND a concrete test or `verify-gate` receipt proves it.
- **`NOT_VERIFIED`:** The diff contradicts, omits, or partially drops the normalized constraint. Triggers **`BLOCK`**.
- **`INCONCLUSIVE`:** The diff appears plausible, but no deterministic test or runtime evidence proves the constraint holds. **`INCONCLUSIVE` is never a `PASS`**—triggers at least **`CHALLENGE`**.

## Drift & Yak-Shaving Signals

Flag as `category: "goal_drift"` when the diff introduces:
1. Unrequested helper frameworks, config knobs, or generalizations beyond the ticket's `acceptance_criteria`.
2. Refactors, formatting sweeps, or renames in files unrelated to the stated goal.
3. Silent relaxation of negative requirements ("never return 503", "fail closed", "read-only").
4. `spec_hash` mismatch between `handoff.yaml`, ticket, and reviewed work.
