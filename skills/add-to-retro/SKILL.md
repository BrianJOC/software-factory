---
name: add-to-retro
description: >-
  Captures a lightweight post-PR review correction, external review finding, or
  friction note into .trellis/observations/ via trellis-retro capture. Use when
  the user asks to log, note, or add something to the retro or postmortem. Do
  not use for running a full batch retro or modifying application code.
license: FSL-1.1-ALv2
compatibility: Workspace with trellis-retro on PATH and write access to .trellis/observations/.
metadata:
  version: "1.0.0"
  category: "gardening"
  tool_profile: "workspace-write"
allowed-tools: Read Glob Grep Bash(trellis-retro *)
---
# Add to Retro

Quickly record a PR correction, external review comment, post-merge fix, or workflow friction point as a single YAML observation file in `.trellis/observations/` so it accumulates cleanly for the next retrospective.

## Procedure

1. **Extract the essentials from the conversation.** Identify:
   - `--source`: `human-pr-review`, `external-review`, `post-merge-fix`, `agent-friction`, or `prod-incident` (default `human-pr-review`).
   - `--summary`: one crisp sentence describing what went wrong or had to be corrected.
   - `--scope`: `repo` (belongs in this repository), `factory` (generic blind spot in shared verification/tooling), or `unknown`.
   - Optional metadata when known: `--ref` (PR/issue/review link), `--files` (comma-separated paths), `--tags` (comma-separated topic tags like `auth,ansible`), and `--excerpt` (verbatim quote or snippet).
2. **Capture deterministically.** Run:
   `trellis-retro capture --target . --source <source> --summary "<summary>" --scope <scope> [--ref "<ref>"] [--files "<files>"] [--tags "<tags>"] [--excerpt "<excerpt>"]`
   Ensure the resulting record matches [observation-template.yaml](assets/observation-template.yaml).
3. **Confirm and stop.** Print the created `.trellis/observations/OBS-*.yaml` path and captured fields, then stop immediately.

## Hard Boundaries

- **Append-only capture:** Never edit production code, `AGENTS.md`, or linter configs during observation capture.
- **No premature rules:** Do not draft a full postmortem or lint rule from a single capture; defer triage to the batch retro.
- **No secrets in excerpts:** Never store credentials, tokens, or raw `.env` values inside `--excerpt` or `--summary`.
