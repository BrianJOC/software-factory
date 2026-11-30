---
name: tend-garden
description: >-
  Audits and hardens a greenfield or brownfield repository's architectural
  boundaries, verification maps, shrink-only baselines, and root legibility
  using a deterministic garden-init readiness report. Use when onboarding a
  repository or running garbage collection. Do not use for product features.
license: FSL-1.1-ALv2
compatibility: Workspace with garden-init and verify-gate binaries on PATH.
metadata:
  version: "1.0.0"
  category: "gardening"
  explicit_only: "true"
  tool_profile: "workspace-write"
allowed-tools: Read Write Edit Glob Grep Bash(garden-init *)
---
# Tend Garden

Prepare a blank greenfield repository or harden an established brownfield codebase so autonomous workflows can operate reliably without prose bloat or big-bang rewrites.

## Procedure

1. **Ground strictly on deterministic facts.** Run `garden-init audit --target . --json --out .trellis/readiness-report.json` and read the report. Never fabricate repo maps or assume test reliability without measuring it.
2. **Scaffold missing Trellis primitives.** Run `garden-init init --target . --with-starters` if `.trellis/` directories or `.gitignore` hygiene entries are missing.
3. **Route gaps up the Inverted Pyramid.** Consult [brownfield-ratcheting.md](references/brownfield-ratcheting.md) and prioritize the top 3–5 findings in strict leverage order:
   - **Layer 1 (Code & Directory Layout):** Separate incompatible domains cleanly and pin local toolchains (Hermit / Devbox / Nix).
   - **Layer 2 (Mechanical Boundaries + Shrink-Only Baselines):** Install one stack-native boundary check (`arch_test.go` / `golangci-lint`, `tach.toml`, `dependency-cruiser`, or `.semgrep/` with ADR-citing fix messages). For brownfield repos, freeze legacy debt via `garden-init ratchet --tool <name> --violations <n> --tighten` so new PRs cannot expand debt while existing code stays unblocked.
   - **Layer 3 (Runtime Verification):** Author `feature-map.md` entries using stable user-POV selectors and reset steps; quarantine flaky tests before wiring gates.
   - **Layer 4 (Minimal Prose):** Prune bloated `AGENTS.md` below 80 lines (repo map + exact verification commands only); move non-obvious invariants into `constraints.md`.
4. **Slice atomic ratchet PRs.** Never perform big-bang legacy rewrites. Resolve one boundary cluster or flaky sensor per small PR and lock in gains with `garden-init ratchet --tighten`.
5. **Verify readiness before handoff.** Complete [garden-readiness-checklist.md](assets/garden-readiness-checklist.md) and re-run `garden-init audit --target .`.

## Hard Boundaries

- **No big-bang brownfield rewrites:** Freeze legacy debt with a shrink-only baseline instead of modifying unrelated business logic.
- **No auto-generated context bloat:** Keep `AGENTS.md` strictly `< 80` lines; never dump directory listings or prose tutorials into root context files.
- **No silent suppressions:** Do not add blanket `nolint`, `nosemgrep`, or test skips to turn an onboarding audit green.
