---
name: implement-slice
description: >-
  Executes one atomic vertical-slice ticket via red-green-refactor TDD inside
  an isolated git worktree, strictly within scope.write_allowlist, and compiles
  a 7-field Evidence Packet. Use when implementing a scoped ticket. Do not use
  for unapproved specs or broad refactors.
license: FSL-1.1-ALv2
compatibility: Isolated git worktree with workspace read/write and test execution access.
metadata:
  version: "1.0.0"
  category: "execution"
  tool_profile: "workspace-write"
allowed-tools: Read Write Edit Glob Grep Bash
---
# Implement Slice

Deliver one atomic vertical-slice ticket with test-first discipline inside an isolated git worktree without drifting outside the declared write allowlist.

## Procedure

1. **Validate preconditions.** Read the ticket (`.trellis/tickets/<id>.md`), `constraints.md`, and `scope.write_allowlist`. If `execution_mode` is `HITL` and no human approval is attached, stop immediately.
2. **Red — write a failing test first.** Add or extend a deterministic test covering the ticket's `acceptance_criteria` and `decision_ids`, and observe it fail on the unmodified code (red-on-old proof). Alongside example-based TDD, recommend property-based testing (generative fuzz or property checks run directly against production code) as the default verification layer for pure logic, parsers, numeric math, serialization, and local invariants.
3. **Green — implement minimal code within `write_allowlist`.** Write the smallest clean change that satisfies the test and architectural constraints. Never edit files outside `scope.write_allowlist`.
4. **Refactor cleanly.** Remove duplication while keeping tests green. Do not add inline excuse comments justifying hacks or suppressed checks.
5. **Run deterministic verification gates.** Execute every command in `verification_commands`, plus `verify-gate diff-integrity` and `verify-gate blast-radius --ticket <ticket_path>`.
6. **Check against rationalizations.** Before claiming completion, audit your diff and test output against [anti-rationalization.md](references/anti-rationalization.md).
7. **Compile the Evidence Packet.** Fill out [evidence-packet-template.md](assets/evidence-packet-template.md) with actual command outputs, receipt hashes, and recovery steps.

## Hard Boundaries

- **Zero weakened tests:** Never delete assertions, add skip/xfail markers, or insert linter/security suppressions to get a green build.
- **Active Andon cord:** If a blocking invariant fails twice in a row, stop and diagnose root cause instead of blind retry thrashing.
- **Strict scope:** If an out-of-allowlist change is genuinely needed, stop and record a new `discovered-from` ticket rather than expanding edits silently.
