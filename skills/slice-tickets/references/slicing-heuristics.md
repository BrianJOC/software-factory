# Vertical-Slice Ticket Slicing Heuristics

## Tracer-Bullet Principle

Each ticket must cut a narrow vertical path from boundary to verification so it can be tested, verified, and merged independently. Avoid horizontal tickets ("build all models", "wire all UI later") that leave unverified partial state across sessions.

## Execution Mode Classification

| Mode | Use When |
| :--- | :--- |
| **`AFK`** | Fully deterministic acceptance criteria, local/sandbox verification commands exist, zero external credentials or design ambiguity |
| **`HITL`** | Requires human architecture sign-off, production credentials, external vendor provisioning, or irreversible cutover |

## Typed Dependency Semantics

- **Hard blocking (gates readiness; must be acyclic):** `blocks`, `conditional-blocks`, `waits-for`, `parent-child`.
- **Provenance / informational (never stalls readiness):** `discovered-from`, `related`, `supersedes`.

## Concurrency & Blast-Radius Rules

1. Concurrent unblocked slices must have disjoint `scope.write_allowlist` paths so parallel worktrees merge cleanly.
2. Target 1–8 modified files per slice and stay strictly within `handoff.specification.blast_radius_budget.max_files_per_slice`.
3. Every ticket must include at least one deterministic `verification_commands` entry that fails before implementation and passes after.
4. Keep backend IDs (`beads_id`, `github_issue`, `linear_id`) exclusively in `external_refs` so skills stay tracker-agnostic.
