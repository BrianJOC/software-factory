---
name: weed-to-rule
description: >-
  Graduates recurring review findings or approved postmortem artifacts into
  deterministic static analysis rules, boundary checks, fail-closed hooks, or
  safer APIs with remediation messages. Use when eliminating repeated failure
  patterns. Do not use for routine feature work.
license: FSL-1.1-ALv2
compatibility: Isolated git worktree with read/write access to linter configs, tests, and code.
metadata:
  version: "1.0.0"
  category: "gardening"
  tool_profile: "workspace-write"
allowed-tools: Read Write Edit Glob Grep Bash
---
# Weed to Rule

Convert an approved postmortem record (`.trellis/postmortems/<id>.yaml`) or recurring `candidate_rule` finding into a permanent, tested deterministic guardrail that stops the mistake automatically.

## Procedure

1. **Load the approved trigger.** Read the target `.trellis/postmortems/<id>.yaml` (or recurring `verdict.json` findings carrying `candidate_rule`) and `constraints.md`.
2. **Select the concrete guardrail mechanism.** Consult [deterministic-patterns.md](references/deterministic-patterns.md) and match the target repository's native stack:
   - API redesign: hide or remove the footgun signature behind a narrow typed facade.
   - Structural boundary: add an explicit dependency rule (`arch_test.go`, `tach.toml`, `dependency-cruiser`).
   - Pattern lint: add a custom rule (Semgrep, AST check) carrying a remediation message that states (a) root cause, (b) exact approved replacement, and (c) governing ADR/constraint link.
   - Fail-closed hook: trap errors and exit with the blocking exit code on any failure.
3. **Check in persistent negative-control mutant fixtures.** Commit permanent negative-control mutant fixture(s) executed in CI proving the graduated rule or boundary check **fails** on a known-bad mutant reproducing the original defect and **passes** on clean code.
4. **Clean up existing weeds.** Fix any pre-existing occurrences in the repository so the rule enforces a clean baseline without broad ignore lists.
5. **Verify against the graduation checklist.** Complete [rule-graduation-checklist.md](assets/rule-graduation-checklist.md) and run the repository's full check command.

## Hard Boundaries

- **Persistent negative control required:** Every graduated rule or boundary check must have a committed negative-control mutant fixture run in CI—never rely on ephemeral one-off manual checks that let rules rot silently.
- **Remediation-bearing diagnostics required:** Never add an opaque lint error like `Invalid import`; every diagnostic must tell the reader how to fix the root cause.
- **No prose bloat:** If the guardrail replaces an older prose warning in `AGENTS.md`, delete the redundant prose line in the same change.
- **Zero false-positive tolerance:** Confirm zero false positives on the existing clean codebase before proposing the rule for merge.
