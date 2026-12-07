---
name: draft-spec
description: >-
  Transforms an approved handoff.yaml into a concrete specification document
  with content-addressed spec_hash and optional ADR. Use when formalizing
  Tier 2 or Tier 3 designs. Do not use for writing implementation code.
license: FSL-1.1-ALv2
compatibility: Workspace with read/write access to docs/specs/ and .trellis/handoffs/.
metadata:
  version: "1.0.0"
  category: "intake"
  tool_profile: "workspace-write"
allowed-tools: Read Write Glob Grep
---
# Draft Spec

Produce a concise, verifiable technical specification (and ADR when required) anchored to every active `DEC-xxx` decision in an approved `handoff.yaml`, then record its content-addressed `spec_hash`.

## Procedure

1. **Load the intake contract.** Read the target `.trellis/handoffs/<id>.yaml`, `AGENTS.md`, `constraints.md`, and affected source boundaries.
2. **Draft the specification.** Populate [spec-template.md](assets/spec-template.md) at `specification.spec_path` with:
   - Problem statement, explicit non-goals, and glossary terms.
   - Exact interface contracts (schemas, CLI flags, HTTP status codes, error cases).
   - Traceability table mapping every `active` `DEC-xxx` ID to a concrete acceptance check.
   - Rollback and recovery path (mandatory for one-way doors and out-of-git state changes).
3. **Evaluate ADR requirement.** Consult [adr-criteria.md](references/adr-criteria.md). If `door_type: one-way` or an architectural boundary changes, include the ADR section with rejected alternatives and reversal cost.
4. **Link load-bearing empirical assumptions (only when needed).** If the spec or ADR relies on a falsifiable empirical claim, reference `docs/assumptions/ASSUMP-*.md` via YAML frontmatter conforming to `schemas/assumption-node.schema.json` (`id`, `type`, `status`, `depends_on`, `code_refs`) rather than duplicating assumption prose. Omit graph frontmatter when no genuine load-bearing empirical assumption exists.
5. **Compute and record `spec_hash`.** Hash the finalized specification file using SHA-256 (`sha256:<64-hex>`) and update `specification.spec_hash` in the corresponding `handoff.yaml`.
6. **Verify boundary consistency.** Confirm every file or module referenced by the spec stays inside `specification.blast_radius_budget.allowed_paths` and never touches `forbidden_paths`.

## Hard Boundaries

- **Zero dropped decisions:** Every `active` `DEC-xxx` entry from `handoff.yaml` must appear verbatim by ID in the specification traceability table.
- **No implementation edits:** Write only documentation/specification artifacts and update `specification.spec_hash`; never edit production code or tests.
- **No speculative graph bloat:** Only attach `assumption-node.schema.json` frontmatter and `docs/assumptions/ASSUMP-*.md` links for load-bearing empirical assumptions, and never duplicate assumption prose across dependent specs.
- **Flag ambiguity, never invent:** If a contract gap surfaces while drafting, stop and record an open question rather than inventing an unapproved requirement.
