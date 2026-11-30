# Interactive Model A Driver Loop (`trellis-run next`)

## Action Dispatch Table

| `next.action` | Subagent Behavior | Advance Command |
| :--- | :--- | :--- |
| `run_skill` (`shared_interactive`) | Execute skill directly in active conversation (e.g., interactive grilling) | `trellis-run complete-stage` → `trellis-run resume` |
| `run_skill` (`fresh_subagent*`) | Spawn 1 fresh-context subagent (strip builder chat if requested) | `trellis-run complete-stage` → `trellis-run resume` |
| `run_ready_frontier` | Spawn N parallel subagents in isolated git worktrees for `ready_afk_tickets` | `trellis-run complete-stage` → `trellis-run resume` |
| `run_parallel_review` | Spawn N parallel read-only fresh subagents (diff + spec + receipts only) | Only if all `verdict.json` pass: `complete-stage` → `resume` |
| `human_approval` | **STOP.** Present artifact / Explainability Bar and wait for human response | After human confirms: `trellis-run approve` → `trellis-run resume` |
| `resume` | Deterministic gate or safe-output stage | `trellis-run resume` |
| `completed` / `failed` | Terminate loop and verify hash-chained audit trail | `trellis-run verify-audit` |

## Subagent Context Quarantine Rule

For any stage with `subagent_isolation: fresh_subagent_strip_builder_reasoning`, pass ONLY:
1. Canonical `skills/<name>/SKILL.md` instructions.
2. Frozen `handoff.yaml` / `spec.md` (`spec_hash`) and target ticket.
3. Raw git diff and `verify-gate` JSON receipts.

Never include conversation history, builder reasoning, or self-authored summaries.
