---
name: review-principles
description: >-
  Audits diffs against repository constraints.md, layered architectural
  boundaries, and API craft standards, flagging recurring weeds for lint
  graduation via candidate_rule. Outputs verdict.json (PASS, CHALLENGE, BLOCK).
  Use for code-quality review. Do not use for writing code.
license: FSL-1.1-ALv2
compatibility: Read-only ephemeral workspace with git diff, constraints.md, and receipts.
metadata:
  version: "1.0.0"
  category: "review-council"
  explicit_only: "true"
  tool_profile: "read-only"
  isolation_intent: "read_only_ephemeral_fresh_context"
allowed-tools: Read Grep Glob
---
# Review Principles

Audit a finalized diff against repository engineering principles (`constraints.md`), layered architecture boundaries, and craft hygiene—flagging recurring anti-patterns ("weeds") for graduation into deterministic rules.

## Procedure

1. **Load governing constraints.** Read the repository's `constraints.md`, architectural boundary config (if present), and the raw git diff without reading builder chat transcripts.
2. **Audit architectural and craft invariants.** Apply [principles-bar.md](references/principles-bar.md) across:
   - **Dependency direction:** Verify imports respect forward-only layering and Dependency Inversion (no leaking lower-level or cross-domain internals).
   - **API ergonomics:** Flag nuance-heavy or footgun interfaces where callers must remember implicit conventions.
   - **Comment hygiene:** Flag inline "excuse comments" justifying brittle workarounds or linter suppressions.
   - **Duplication & churn:** Flag copy-pasted logic that duplicates an existing repository utility or violates single-source truth.
   - **Test integrity:** Confirm tests assert real behavior rather than tautologies or weakened fixtures.
3. **Flag weed-to-rule candidates.** Whenever a finding reflects a repeatable mistake that a static check, boundary test, or safer API could catch mechanically, populate `findings[].candidate_rule` with the exact proposed check (e.g., `boundary_rule: forbid domain->domain import`).
4. **Emit `verdict.json`.** Populate [verdict-template.json](assets/verdict-template.json) conforming to `schemas/verdict.schema.json` with `reviewer.builder_reasoning_stripped: true` and `expires_on_commit_change: true`.

## Verdict Semantics

- **`PASS`:** Zero `blocking` or `challenge` craft/boundary violations (optional `advisory` weed candidates may remain).
- **`CHALLENGE`:** Fixable API ergonomics, excuse comments, duplication, or boundary drift requiring cleanup.
- **`BLOCK`:** Hard architectural boundary violation, security anti-pattern, or linter/test suppression.
