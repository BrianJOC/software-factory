# Out-of-Band Runtime Drivers

## Driver Selection Matrix

| Change Surface | Required Sensor | Pass Proof |
| :--- | :--- | :--- |
| **Web UI / Interactive Flow** | Live browser driver (Playwright / CDP) or LTL property explorer | Zero console/5xx errors, visible target DOM state, trace/screenshot attached |
| **HTTP / RPC API Contract** | Contract test suite or schema fuzzer against booted local service | Status codes, headers, and response payloads match declared contract |
| **Background Worker / Persistence** | Live integration + recovery/down-migration check | Expected state persisted; rollback leaves zero orphan rows |
| **Observability / Performance** | Structured log / metric / trace query against ephemeral local stack | Zero unhandled error spans; latency within declared SLO budget |

## Sensor Hygiene Invariants

1. **Out-of-band execution:** Verification commands must evaluate the target commit SHA from outside the builder's write path.
2. **Flaky tests are broken sensors:** Do not retry blindly until a fluke pass; flag nondeterministic checks as `INCONCLUSIVE` and open a stabilization task.
3. **Commit binding:** Every receipt must record `commit_sha` and `receipt_sha256`; any subsequent edit invalidates prior runtime proof.
