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
   - New run using the recipe from the handoff — `trellis-run start --repo . --mode interactive`
   - For Tier 3, stop at handoff approval. On resume the runner can reuse a spec that matched its recorded path and digest at startup and still matches. Follow `next` if drafting is requested. Require separate architecture approval before slicing.
   - Explicit recipe name or path (optional): `trellis-run start --repo . --recipe <name-or-path> --mode interactive` (pass `--fresh` only if re-running intake from scratch)
   - Existing run: skip `start` and query the active stage directly.
2. **Loop on `trellis-run next --repo . --run <id>`.** Follow the exact `action` returned in JSON (see [driver-loop.md](references/driver-loop.md)):
   - **`run_skill`:** Load the named skill in `skills[0]` and execute it using the requested `subagent_isolation` (`shared_interactive` in the active session; `fresh_subagent` or `fresh_subagent_strip_builder_reasoning` in a fresh subagent). When done, run `complete_command` (`trellis-run complete-stage`) followed by `resume_command` (`trellis-run resume`).
   - **`run_ready_frontier`** — For each admitted `work_items[]` entry, run only its requested skill in the assigned worktree. Save the bound evidence and serialize the per-item `complete_command` calls. Use `resume_command` to let the runner perform its checks and compute the next wave. Human clearance authorizes execution only.
   - **`run_parallel_review`** — Assign each `review_requests[]` entry to a separate fresh, read-only reviewer. Provide only the diff, spec, ticket, packet and receipts. Collect each verdict at its exact path and submit the set for validation. Surface blocks and challenges. When required inputs are missing, resolve the diagnostic before resuming.
   - **`open_draft_pr`** — After the council passes, find the matching PR or have an authorized host open one PR for the reviewed commit. Prefer a draft when supported. Use a regular PR when drafts are unavailable. Include only human-facing evidence. Supply its number in the returned resume command.
   - **`check_pr_review`** — Keep the linked PR. If it is a draft, have the host mark it ready. Follow the trusted base review policy even when branch protection is absent. After review or CI changes, use the returned `resume --pr` command. Check the resulting status. Only an explicit solo human stop permits owner sign-off tied to the displayed commit. Always recheck the PR afterward.
   - **`human_approval`:** **STOP IMMEDIATELY.** Present the required artifact (or Evidence Packet + Explainability Bar) to the user and wait for explicit human sign-off. Once the human approves, run `approve_command` with their name, then `resume_command`.
   - **`resume`:** Run `resume_command` to execute deterministic gates or `safe_output`.
   - **`inspect`** — Preserve the mismatched or legacy state for inspection. Restart from approved inputs.
   - **`completed` / `failed`:** Run `trellis-run verify-audit --repo . --run <id>` and report the final status and receipts.

If a run predates the evidence checkpoints, preserve its state for inspection and start a new run from approved inputs. Stop on a missing producer, ambiguous execution or stale worktree. Never issue a stage-wide ticket acknowledgment.

## Hard Boundaries

- **Never self-approve HITL gates:** Only a human may authorize `trellis-run approve`. Never call `complete-stage` on a `human_approval` stage.
- **Never contaminate isolated reviews:** When `subagent_isolation` is `fresh_subagent_strip_builder_reasoning`, omit all builder transcripts and PR narratives from subagent prompts.
- **Deterministic truth wins:** Never override a failing `verify-gate` or `INCONCLUSIVE` exit code (`2`).
- **Keep factory records private.** Never commit ephemeral `.trellis/` state. Keep handoffs, tickets, review verdicts, internal evidence packets, hashes, receipts and logs out of PR descriptions, comments and attachments. Treat recipe evidence sources as internal inputs.
- **Show the observable change.** Describe what changed, how to check it and any remaining risks. Use a sanitized recording or before-and-after screenshots for a UI, or a short behavior comparison for a CLI or API. Check sharing permissions before linking a demo.
