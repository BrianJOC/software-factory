# Interactive Model A Driver Loop (`trellis-run next`)

## Action Dispatch Table

| `next.action` | Subagent Behavior | Advance Command |
| :--- | :--- | :--- |
| `run_skill` (`shared_interactive`) | Execute skill directly in active conversation (e.g., interactive grilling) | `trellis-run complete-stage` → `trellis-run resume` |
| `run_skill` (`fresh_subagent*`) | Spawn 1 fresh-context subagent (strip builder chat if requested) | `trellis-run complete-stage` → `trellis-run resume` |
| `run_ready_frontier` | Use only `work_items[]` and the assigned worktrees. Keep one coordinator. | Run each item's `complete_command`, then the returned `resume_command` |
| `run_parallel_review` | Use one isolated reviewer per ticket and skill in `review_requests[]` | Submit all verdicts, check the outcome, then resume if permitted |
| `open_draft_pr` | Locate the reviewed commit's PR or have an authorized host open one PR, preferring a draft where available | Supply the PR number to `resume --pr` |
| `check_pr_review` | Keep the same PR and collect the reviews required by the trusted base | Recheck with the returned `resume --pr` after reviews or CI change |
| `human_approval` | **STOP.** Present artifact / Explainability Bar and wait for human response | After human confirms: `trellis-run approve` → `trellis-run resume` |
| `resume` | Deterministic gate or safe-output stage | `trellis-run resume` |
| `completed` / `failed` | Terminate loop and verify hash-chained audit trail | `trellis-run verify-audit` |

## Tier 3 PR review

PR creation follows the automated council. On private repositories on GitHub Free, use a regular PR. Branch protection is optional. Default to the two designated reviewers. The trusted PR base can instead require distinct role pools, one peer, or explicit commit-bound solo owner sign-off. CI is mandatory even when the aggregate review decision is null. Use the host's trusted review configuration. Never assign reviewer identities from a builder's suggestions. Reviewers should see a demonstration, how to check the change, and the operational risks. Keep all private factory records outside the PR. The PR check is read-only and never authorizes a merge. A missing or stale result remains pending. A changed commit needs fresh verification and council review. Only for an intentional update of the linked PR use `resume --run <id> --pr <number> --reverify <full-head-sha>`. Never automate the solo owner sign-off.

During reverification, rerun scoped checks for every ticket. A prior ticket commit is usable only for paths unchanged at the new head. Fresh scope receipts together must cover the entire feedback delta. Observe each ticket's behavior in the integrated coordinator checkout and include its full `commit_sha`, the frozen `spec_hash` and a nonempty `observation` in the G3 receipt.

## Subagent Context Quarantine Rule

For any stage with `subagent_isolation: fresh_subagent_strip_builder_reasoning`, pass ONLY:
1. Canonical `skills/<name>/SKILL.md` instructions.
2. Frozen `handoff.yaml` / `spec.md` (`spec_hash`) and target ticket.
3. Raw git diff, current packet and referenced JSON receipts.

Never include conversation history, builder reasoning, or self-authored summaries.

## Ticket results

Run `next` after each transition. For each request, write a JSON object at its coordinator-relative `evidence_path`. Use the exact identity returned by the runner. An example for a skill without required gates follows.

```json
{
  "run_id": "run-1",
  "stage_id": "build_frontier",
  "ticket_id": "tr-demo",
  "attempt": 1,
  "step_id": "code",
  "spec_hash": "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "worktree": "/absolute/path/to/assigned/checkout",
  "status": "VERIFIED",
  "artifacts": []
}
```

- Use the same Git common directory for linked worktrees. Include the absolute checkout path on the first isolated skill result and retain it. Keep the checkout available through review. Resolve ticket, handoff and evidence paths against the coordinator. Use `VERIFIED`, `FAIL` or `INCONCLUSIVE`.
- Use exact field names throughout. Repeated keys, case variants of reserved fields and unknown report or artifact reference fields invalidate the evidence. Gate producers may attach additional details.
- Each artifact has a local relative `path` and `sha256` with prefix `sha256:` and the full lowercase digest of its bytes. Both interactive reports and headless skill output must include a distinct JSON object for each required gate with gate_id, status, run_id, stage_id, ticket_id, step_id and integer attempt matching the issued request. Encode attempt as an integer token using digits only. If present, spec_hash must match. On shipped Tier 2, Tier 3 and infrastructure recipes a successful G3 ticket result must include the spec_hash, the verified ticket checkout commit_sha and a nonempty observation. On PR feedback use the integrated commit as described above. Include the complete set of required gates even for FAIL and INCONCLUSIVE reports. Keep supporting attachments free of gate_id. A failed gate makes the report FAIL. Otherwise any inconclusive result makes it INCONCLUSIVE. Only a complete set of verified gates permits VERIFIED. Keep prior attempts intact.
- Run `complete-stage --run <id> --stage <stage> --ticket <ticket> --step <step> --attempt <n>` for the requested skill only. The runner owns all deterministic checks. For an interactive pipeline starting with a deterministic gate, use the returned `resume --execute-gates` command. A plain resume leaves undispatched gates pending.
- A headless producer emits one JSON object per required gate on stdout. The shipped Tier 3 command supplies G1, G2, G4 and G5 together. Run the trusted verify-gate tier3 command and provide G3 separately. Custom recipes must supply their own complete set of required checks. Missing checks pause the run. Inspect the saved state even after a successful process exit.
- If a report is rejected, correct the rejected input before resubmitting. If execution is ambiguous, preserve the state and start a fresh run after inspection. Do not replay an unknown side effect.

## Review requests

Integrate all verified tickets into a clean commit. The runner includes the canonical verdict schema. Keep the runner and these instructions on compatible versions. Each reviewer reads the indicated `packet_path`, checks its exact byte digest, and writes one schema-valid result at `verdict_path`. Bind the ticket, reviewer skill, spec, commit, cycle and packet digest. Use unique verdict IDs and address every assigned decision and required gate. Submit the full set through `complete_command` and inspect state before continuing. A block stops delivery. A challenge can reopen implementation within the recipe's retry budget. A changed target or stale evidence requires fresh review, including after human approval.

## Deterministic path arguments

Use `${slice.path}` and the canonical handoff path as separate unquoted arguments. The runner quotes each resolved path once. Separate each input with spaces or tabs. The supported forms are verify-gate with the matching --ticket or --handoff flag, basename with one path, and printf with one %s or %s\n format and one path. Invoke each by its literal program name. Do not use a placeholder as a command, a redirection target or an interpreter input. The scanner rejects comments, extra dollar signs, backticks, here documents and multiline code even inside quotes. Use single quotes for literal backslashes. Double quotes permit only the newline escape `\n`. This limited syntax assumes trusted recipes. For other programs use a checked-in command that does its own input lookup without these placeholders. Failed commands and malformed receipts record a digest of the output. If a backend fails before writing anything, the runner hashes its error instead. Keep raw diagnostics in a protected local log.
