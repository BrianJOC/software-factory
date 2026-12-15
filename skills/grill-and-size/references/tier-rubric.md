# Effort-Tier Sizing Rubric

Score incoming work across four risk dimensions rather than estimated line count.

## Four-Dimension Risk Profile

| Dimension | Low | Medium | High |
| :--- | :--- | :--- | :--- |
| **Consequence** | Cosmetic, internal helper, localized bug | Reversible feature touching 1–2 modules/schemas | Security, tenancy, billing, data migration, core contract, firewall/SSH/overlay access, or stateful cloud resources |
| **Uncertainty** | Clear cause and single known fix | Multiple valid approaches or unclear edge cases | Novel architecture, distributed state, unknown failure modes, or un-mockable cloud/edge API changes |
| **Reversibility** | Instant `git revert` or feature flag | Requires coordinated deploy or minor backfill | One-way door: irreversible schema, external API, destructive IaC replace/destroy, host lockout, or non-`git-revert`able live state |
| **Evidence Strength** | Weak or manual-only proof | Unit + integration tests | Deterministic contract, dual-tenant, ephemeral converge/idempotency, or plan-guard + recovery proof |

## Tier Routing Matrix

| Tier | Door Type | Qualifying Criteria | `stop_before_implementation` | Required Ceremony |
| :--- | :--- | :--- | :--- | :--- |
| **`tier-1-direct`** | `two-way` | Low consequence, low uncertainty, high reversibility, single-module blast radius | `false` | Compact handoff, single atomic change, deterministic final gate, single review |
| **`tier-2-standard`** | `two-way` | Reversible feature or non-trivial bugfix across 1–2 services/schemas | `true` | 1 HITL gate (`spec_approval_gate`), Decision Ledger, spec + `spec_hash`, HITL-aware vertical-slice tickets, 3-persona parallel review (`review-skeptic`, `review-principles`, `review-north-star`) |
| **`tier-3-heavy`** | `one-way` | Any high consequence, low reversibility, or security/tenancy/core architecture change | `true` | 3 HITL gates (`handoff_approval`, `architecture_approval`, `expert_merge_gate` + Explainability Bar), mandatory ADR + rollback proof, frontier builder & all-`xhigh` 3-persona council |

## Escalation Rule

If any single dimension scores **high consequence** or **low reversibility**, escalate automatically to `tier-3-heavy` regardless of estimated code size.
