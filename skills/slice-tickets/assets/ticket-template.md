---
schema_version: "1.0.0"
id: "tr-7c4e91"
parent_handoff_id: "HND-2026-0001"
spec_hash: "sha256:0000000000000000000000000000000000000000000000000000000000000000"
title: "Tracer bullet: vertical slice implementing DEC-001"
issue_type: "slice"
execution_mode: "AFK"
priority: 1
status: "open"
claimed_by: null
decision_ids: ["DEC-001"]
dependencies: []
scope:
  write_allowlist:
    - "src/module/**"
  feature_map_entries: []
acceptance_criteria:
  - "AC-1: Failing input returns non-zero exit code with structured error."
verification_commands:
  - "verify-gate blast-radius --ticket .trellis/tickets/tr-7c4e91.md"
external_refs: {}
---
## Context

Narrow vertical slice implementing `DEC-001` within declared `scope.write_allowlist`.

## Verification Notes

Attach command receipts and red-on-old test proof prior to handoff.
