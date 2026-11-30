# Doubt-Driven Development & Chesterton's Fence Protocol

## Five-Step Adversarial Loop (Max 3 Cycles)

1. **CLAIM:** Identify the exact behavioral claims made by the diff against the ticket's `acceptance_criteria` and `DEC-xxx` constraints.
2. **EXTRACT:** Extract only the smallest reviewable diff slice, surrounding callers/callees, contract schemas, and raw test receipts—stripping all builder commentary.
3. **DOUBT:** Attack each claim with concrete failure hypotheses:
   - Null/empty/boundary inputs, concurrency races, partial failure, retry idempotency, timeout behavior.
   - Multi-tenant or privilege-boundary leakage.
   - "Consistent changes" where production code and tests moved in lockstep around a broken contract.
   - IaC & container regressions: weakened `cap_drop`/`read_only`/loopback binds, `ignore_errors`/`failed_when: false`, co-edited linter or policy configs, missing `create_before_destroy` stateful replacement guards, or backups sharing write credentials with the target workload.
4. **RECONCILE:** Verify every hypothesis directly against the actual diff and code symbols (`Read`/`Grep`). Discard hypotheses disproven by code; retain only grounded, falsifiable failures.
5. **STOP:** Emit `verdict.json` and terminate. Never exceed `cycle_index == max_cycles` (`<= 3`); escalate unresolved cycle-3 challenges to human decision.

## Chesterton's Fence Checklist

Whenever code, a guard clause, a lock, a migration check, or a test assertion is removed or relaxed:
- What invariant did the original code protect?
- Is that invariant now enforced elsewhere deterministically, or was it silently dropped?
- Could an edge case, legacy caller, or rollback path still depend on the old behavior?

## Certance Stop Signals

- Bare approval without grounded evidence is invalid.
- `G1_provenance` is strictly non-waivable (`waivable: false`).
- Any `NOT_VERIFIED` or `INCONCLUSIVE` entry in `decision_coverage` prevents `verdict: "PASS"`.
