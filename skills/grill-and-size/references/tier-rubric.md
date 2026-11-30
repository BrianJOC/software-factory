# Effort-Tier Sizing Rubric

Score incoming work across four risk dimensions rather than estimated line count.

## Four-Dimension Risk Profile

| Dimension | Low | Medium | High |
| :--- | :--- | :--- | :--- |
| **Consequence** | Cosmetic, internal helper, localized bug | Reversible feature touching 1–2 modules/schemas | Security, tenancy, billing, data migration, core contract |
| **Uncertainty** | Clear cause and single known fix | Multiple valid approaches or unclear edge cases | Novel architecture, distributed state, unknown failure modes |
| **Reversibility** | Instant `git revert` or feature flag | Requires coordinated deploy or minor backfill | One-way door: irreversible schema, external API, or data loss risk |
| **Evidence Strength** | Weak or manual-only proof | Unit + integration tests | Deterministic contract, dual-tenant, or formal verification proof |

## Tier Routing Matrix

| Tier | Door Type | Qualifying Criteria | `stop_before_implementation` | Required Ceremony |
| :--- | :--- | :--- | :--- | :--- |
| **`tier-1-direct`** | `two-way` | Low consequence, low uncertainty, high reversibility, single-module blast radius | `false` | Compact handoff, single atomic change, deterministic final gate, single review |
| **`tier-2-standard`** | `two-way` | Reversible feature or non-trivial bugfix across 1–2 services/schemas | `true` | Full Decision Ledger, spec + `spec_hash`, vertical-slice tickets, 2-persona review |
| **`tier-3-heavy`** | `one-way` | Any high consequence, low reversibility, or security/tenancy/core architecture change | `true` | Full Decision Ledger, ADR + `spec_hash`, AFK/HITL ticket DAG, full 3-persona council + Explainability Bar |

## Escalation Rule

If any single dimension scores **high consequence** or **low reversibility**, escalate automatically to `tier-3-heavy` regardless of estimated code size.
