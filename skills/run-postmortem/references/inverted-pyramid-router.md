# Inverted Pyramid Failure-to-Guardrail Router

Route every recurring defect to the widest (highest-leverage) layer that prevents it mechanically.

## 1. Inverted Pyramid Layers (Highest to Lowest ROI)

1. **`code_api_redesign` (Widest):** Eliminate nuance-heavy APIs, narrow exports behind typed facades, or separate boundaries by directory/package structure.
2. **`static_analysis_and_hook`:** Custom lint rules (Semgrep, AST checks, `tach.toml`, Go `arch_test.go`) with ADR-citing remediation messages, plus fail-closed pre-edit hooks.
3. **`runtime_verification`:** Out-of-band `verify-gate` checks, contract fuzzers, live browser/API journeys, or property/state-machine checks.
4. **`prose_last_resort` (Thinnest):** Reserved strictly for judgment calls that cannot be checked mechanically. Keep concise and schedule retirement on model upgrades.

## 2. Six Root-Cause Classes & Default Routing

| Root Cause Class | Default Target Layer | Concrete Artifact Example |
| :--- | :--- | :--- |
| `hallucinated_api` | `code_api_redesign` / `static_analysis_and_hook` | Narrow typed facade + lint rule naming approved replacement |
| `ignored_convention` | `static_analysis_and_hook` | Package boundary check (`arch_test.go` / `tach.toml`) or Semgrep rule |
| `lost_subagent_handoff` | `static_analysis_and_hook` | Machine-validated schema preflight (`handoff.yaml` / `ticket.md`) |
| `missing_context` | `runtime_verification` / `static_analysis_and_hook` | Contract test or path-triggered rule pointing to ghost-node ADR |
| `plan_drift` | `runtime_verification` | `spec_hash` pinning + `decision-coverage` gate + fresh-context alignment review |
| `tool_permission` | `static_analysis_and_hook` | Fail-closed pre-tool hook or read-only sandbox boundary |

## 3. Holdout Proof & Retirement Rule

- Measure active guardrails against a 20% holdout or longitudinal revert/recurrence scorecard (`triggered_count`, `recurred_count`, `prevented_count`).
- Retire or escalate to `code_api_redesign` if `recurred_count / triggered_count > 0.15` or `prevented_count == 0` after 30 triggers or two major model releases.
