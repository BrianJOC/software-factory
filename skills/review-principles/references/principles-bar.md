# Principles, Craft & Weed-to-Rule Rubric

## Core Craft Checks

1. **Layered Dependency Boundaries (Dependency Inversion):** Lower-level leaf packages must never import domain or entrypoint packages; cross-cutting concerns enter through explicit interfaces or providers.
2. **Poka-Yoke API Design:** Prefer narrow, typed functions that make illegal states unrepresentable over flag-heavy APIs relying on caller discipline.
3. **Zero Excuse Comments:** Reject inline comments rationalizing hacks, timing patches, or skipped validations. Only non-obvious domain invariants belong in comments.
4. **No Copy-Paste Drift:** Reuse existing shared helpers instead of duplicating parsers, validators, or error envelopes across modules.
5. **Deterministic Test Clarity:** Tests must fail when the targeted invariant breaks; reject tests that mock away the behavior under test.

## Weed-to-Rule Flagging Criteria

Set `findings[].candidate_rule` (non-null string) whenever a defect meets **any** of these criteria:
- It violates a rule already stated in `constraints.md` or `AGENTS.md` (proving prose alone is insufficient).
- It involves a forbidden API, unsafe import direction, or suppression marker detectable by static analysis.
- It could recur silently in future sessions if left as a one-off review comment.

Format `candidate_rule` as `<mechanism>: <rule-summary>` (e.g., `semgrep_rule: ban raw SQL outside repository layer` or `boundary_rule: forbid leaf importing domain`).
