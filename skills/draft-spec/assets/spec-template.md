# Specification — HND-YYYY-NNNN

- **Handoff ID:** `HND-YYYY-NNNN`
- **Effort Tier:** `tier-2-standard` | `tier-3-heavy`
- **Door Type:** `two-way` | `one-way`

## 1. Objective & Non-Goals

- **Requested Outcome:** <single concise statement of user-visible outcome>
- **Non-Goals:** <explicitly excluded behavior or refactors>

## 2. Interfaces & Invariants

- **Inputs / Outputs:** <exact schemas, CLI flags, or API contracts>
- **Failure Modes:** <explicit fail-closed behaviors and exit/status codes>
- **Blast Radius:** <allowed modules and forbidden paths>

## 3. Decision Traceability Matrix

| Decision ID | Normalized Constraint | Verification Mechanism |
| :--- | :--- | :--- |
| `DEC-001` | <constraint from handoff.yaml> | <test or verify-gate command> |

## 4. Architecture Decision Record (Required for One-Way Doors)

- **Decision:** <chosen design>
- **Alternatives Rejected:** <option A — why rejected; option B — why rejected>
- **Recovery / Rollback Path:** <tested revert, feature flag, or down-migration>
