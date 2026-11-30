---
name: verify-runtime
description: >-
  Proves live runtime behavior outside mocked unit tests using a repository's
  feature-map.md, runtime drivers (browser/API/telemetry), and out-of-band
  verify-gate receipts. Use when validating end-to-end behavior on a worktree.
  Do not use for editing application code.
license: FSL-1.1-ALv2
compatibility: Isolated worktree with out-of-band verify-gate and live runtime driver access.
metadata:
  version: "1.0.0"
  category: "execution"
  tool_profile: "verify-only"
allowed-tools: Read Glob Grep Bash(verify-gate *)
---
# Verify Runtime

Prove that a built change behaves correctly in a running system and capture inspectable artifacts for the Evidence Packet.

## Procedure

1. **Resolve declared user journeys.** Read the ticket's `scope.feature_map_entries` and look up each entry in the target repository's `feature-map.md` (see [feature-map-template.md](assets/feature-map-template.md) for the expected format).
2. **Select the matching runtime driver.** Consult [runtime-drivers.md](references/runtime-drivers.md) to pick the appropriate verification sensor:
   - Browser/UI journeys: live DOM assertions, console/network error checks, and trace/screenshot capture.
   - HTTP/API contracts: schema conformance checks against the running service.
   - Observability SLOs: log/metric/trace assertions (zero unhandled errors, startup/latency thresholds).
   - State-transition / recovery checks: down-migration or rollback verification when persistent state changed.
3. **Execute out-of-band verification gates.** Run `verify-gate diff-integrity` and `verify-gate blast-radius --ticket <ticket_path>`, saving tamper-evident JSON receipts.
4. **Enforce sensor hygiene.** If any runtime check is flaky, times out, or fails to execute a single assertion, classify the result as `INCONCLUSIVE`—never `PASS`.
5. **Attach concrete artifacts.** Record receipt paths, SHA-256 hashes, screenshots/traces, and exact observed metrics for inclusion in the Evidence Packet.

## Hard Boundaries

- **Read-only toward application code:** Never modify product code or weaken tests during verification; report failures back with reproducible artifacts.
- **Zero-test trap prevention:** Confirm every executed check actually ran >0 assertions against the target commit SHA.
- **`INCONCLUSIVE != PASS`:** Missing drivers, skipped journeys, or stale commit receipts block verification.
