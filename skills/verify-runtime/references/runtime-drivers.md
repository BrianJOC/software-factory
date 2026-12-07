# Out-of-Band Runtime Drivers

## Driver Selection Matrix

| Change Surface | Required Sensor | Pass Proof |
| :--- | :--- | :--- |
| **Web UI / Interactive Flow** | Live browser driver (Playwright / CDP) or LTL property explorer | Zero console/5xx errors, visible target DOM state, trace/screenshot attached |
| **HTTP / RPC API Contract** | Contract test suite or schema fuzzer against booted local service | Status codes, headers, and response payloads match declared contract |
| **Background Worker / Persistence** | Live integration + recovery/down-migration check | Expected state persisted; rollback leaves zero orphan rows |
| **Observability / Performance** | Structured log / metric / trace query against ephemeral local stack | Zero unhandled error spans; latency within declared SLO budget |
| **Host / Container Convergence** | Ephemeral converge -> 2nd-run idempotency (`changed=0`) -> live state assert (`verify.yml` / container smoke) | Second converge reports zero changes; effective firewall, unit, and socket states match spec |
| **Cloud / Edge IaC (Un-Mockable APIs)** | Offline mock tests + `verify-gate plan-guard --plan plan.json` + post-apply read-only smoke probe | Zero unwaived deletes or stateful replacements (both `["delete","create"]` and `["create","delete"]`); post-apply drift exit code `0` |

## Inner Loop vs. Outer Loop Cadence

- **Fast Inner Loop (`< 30s`, zero secrets):** Run syntax, formatting, schema lint, offline unit/mock tests, `verify-gate diff-integrity`, and `verify-gate secret-guard`. Cap automated inner-loop repair retries at **2–3 attempts** before stopping to diagnose root cause.
- **Slow Outer Loop (`1–5 min`, out-of-band):** Run ephemeral convergence/idempotency harnesses, scratch-DB migration lock checks, read-only saved plans (`plan-guard`, deleting unencrypted `plan.json` immediately after evaluation), and post-apply read-only smoke verification.

## Sensor Hygiene Invariants

1. **Out-of-band execution:** Verification commands must evaluate the target commit SHA from outside the builder's write path.
2. **Flaky tests are broken sensors:** Do not retry blindly until a fluke pass; flag nondeterministic checks as `INCONCLUSIVE` and open a stabilization task.
3. **Commit binding:** Every receipt must record `commit_sha` and `receipt_sha256`; any subsequent edit invalidates prior runtime proof.

### Verification Soundness Controls

4. **Planted-Mutant Negative Controls:** Deliberately inject at least one known defect into the target artifact and observe every new verifier, contract check, or invariant fail on the broken behavior before trusting a passing run.
5. **Reachability Witnesses:** Capture at least one concrete positive execution trace proving each guarded state or transition is actually reachable, ruling out vacuous satisfaction of a safety invariant.
