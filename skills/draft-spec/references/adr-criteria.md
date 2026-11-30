# ADR & Specification Completeness Criteria

## When an ADR Section Is Mandatory

Include an Architecture Decision Record whenever any of the following apply:
1. `effort_sizing.door_type` is `one-way`.
2. A new persistent data schema, migration, or external API contract is introduced or altered.
3. Security, authentication, authorization, or tenant isolation boundaries change.
4. A new external dependency, runtime boundary, or cross-layer import exception is proposed.

## Required ADR Elements

- **Context:** Concrete constraint or problem forcing a decision now.
- **Decision:** Exact architecture chosen and invariants it enforces.
- **Alternatives Considered:** At least two viable options and the specific evidence that ruled them out.
- **Consequences & Recovery:** Blast radius, failure modes, and tested rollback or down-migration path.

## Spec Completeness Checklist

- Every `active` `DEC-xxx` ID from `handoff.yaml` appears in the Traceability Matrix with a named verification check.
- Negative requirements ("never", "must reject", "fail closed") are stated as falsifiable assertions.
- Out-of-scope paths and explicit non-goals are listed so downstream implementation slices cannot drift.
