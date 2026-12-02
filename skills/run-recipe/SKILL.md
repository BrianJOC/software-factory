---
name: run-recipe
description: >-
  Drives a declarative .trellis/recipes/*.recipe.yaml workflow interactively
  using trellis-run as the deterministic state ledger and spawning isolated
  parallel subagents for ready slices and review councils. Use when executing
  a tiered factory recipe in your active session. Do not use for ad-hoc edits.
license: FSL-1.1-ALv2
compatibility: Workspace with trellis-run and verify-gate binaries on PATH.
metadata:
  version: "1.0.0"
  category: "orchestration"
  explicit_only: "true"
  tool_profile: "workspace-write"
allowed-tools: Read Glob Grep Bash(trellis-run *) Bash(verify-gate *)
---
# Run Recipe

Execute any `.trellis/recipes/*.recipe.yaml` workflow interactively inside your active session while letting `trellis-run` own durable state (`phase-state.json`), hash-chained `audit.jsonl`, `spec_hash` freezing, and HITL stops.

## Procedure

1. **Start or attach to a run.**
   - New run (auto-detecting recipe from `.trellis/handoffs/` and fast-forwarding past pre-existing `handoff.yaml` / `spec.md`): `trellis-run start --repo . --mode interactive`
   - Explicit recipe name or path (optional): `trellis-run start --repo . --recipe <name-or-path> --mode interactive` (pass `--fresh` only if re-running intake from scratch)
   - Existing run: skip `start` and query the active stage directly.
2. **Loop on `trellis-run next --repo . --run <id>`.** Follow the exact `action` returned in JSON (see [driver-loop.md](references/driver-loop.md)):
   - **`run_skill`:** Load the named skill in `skills[0]` and execute it using the requested `subagent_isolation` (`shared_interactive` in the active session; `fresh_subagent` or `fresh_subagent_strip_builder_reasoning` in a fresh subagent). When done, run `complete_command` (`trellis-run complete-stage`) followed by `resume_command` (`trellis-run resume`).
   - **`run_ready_frontier`:** Spawn **parallel isolated subagents** (each in its own git worktree) for every ticket in `ready_afk_tickets`, running its verification commands and `verify-gate`. Once all ready `AFK` tickets verify cleanly, run `complete_command` and `resume_command`.
   - **`run_parallel_review`:** Spawn **separate fresh-context subagents in parallel** for every skill in `skills[]`, passing **only** the git diff, frozen spec, and `verify-gate` receipts (zero builder chat history). Require valid `verdict.json` outputs; if any verdict is `BLOCK` or unresolved `CHALLENGE`, stop and surface findings rather than advancing. If all pass, run `complete_command` and `resume_command`.
   - **`human_approval`:** **STOP IMMEDIATELY.** Present the required artifact (or Evidence Packet + Explainability Bar) to the user and wait for explicit human sign-off. Once the human approves, run `approve_command` with their name, then `resume_command`.
   - **`resume`:** Run `resume_command` to execute deterministic gates or `safe_output`.
   - **`completed` / `failed`:** Run `trellis-run verify-audit --repo . --run <id>` and report the final status and receipts.

## Hard Boundaries

- **Never self-approve HITL gates:** Only a human may authorize `trellis-run approve`. Never call `complete-stage` on a `human_approval` stage.
- **Never contaminate isolated reviews:** When `subagent_isolation` is `fresh_subagent_strip_builder_reasoning`, omit all builder transcripts and PR narratives from subagent prompts.
- **Deterministic truth wins:** Never override a failing `verify-gate` or `INCONCLUSIVE` exit code (`2`).
