# constraints.md — Software Factory Quality Bar

## 1. Go Package Layering (Enforced by `internal/arch_test.go`)
- **Zero external dependencies:** `go.mod` must remain pure Go stdlib (`CGO_ENABLED=0` static binaries).
- **Leaves (`internal/yamlparse`, `internal/schema`, `internal/gitdiff`):** May import Go stdlib only. Never import sibling leaves, domain packages, or `cmd/`.
- **Domains (`internal/factory`, `internal/gate`, `internal/garden`, `internal/runner`, `internal/retro`):** May import Go stdlib and allowed leaves only (`factory -> yamlparse, schema`; `gate|garden|runner|retro -> yamlparse, schema, gitdiff`). Never import each other or `cmd/`.
- **Entrypoints (`cmd/validate-factory`, `cmd/verify-gate`, `cmd/garden-init`, `cmd/trellis-run`, `cmd/trellis-retro`):** Flag parsing, I/O wiring, and exit codes only; business logic belongs in `internal/`.

## 2. Canonical Skill Invariants (Enforced by `bin/validate-factory`)
- **Strict 6-field frontmatter:** Only `name`, `description`, `license`, `compatibility`, `metadata`, `allowed-tools`. Zero vendor keys (`context`, `model`, `effort`, `disable-model-invocation`, `agent`, `hooks`, `paths`, `background`).
- **YAML portability:** Block-style mappings only (no inline `{...}` flow maps), string-quoted `metadata` values, no unquoted leading `*` globs, trailing newline after closing `---`.
- **Progressive disclosure:** `SKILL.md` strictly `< 200` lines; all relative links must resolve inside `references/`, `assets/`, or `scripts/` at most 1 directory level deep.
- **Passive skills:** Never mention specific agent runtimes (`Claude Code`, `Codex`, `Hermes`, `Cursor`, `Gemini CLI`, `Antigravity`, `${CLAUDE_SKILL_DIR}`) or hardcode sibling skill sequencing.
- **Baseline `allowed-tools` hygiene:** Read-only skills (`review-*`, `grill-and-size`) must never declare write tools (`Write`, `Edit`, unscoped `Bash`). Canonical skills must never name target-repo binaries (`atlas`, `sqlc`, `terraform`, `npm`, `pytest`, `docker`). Real write restrictions live in the target repo / sandbox.

## 3. Code & Prose Hygiene
- Keep root `AGENTS.md` strictly `< 80` lines.
- Do not write inline excuse comments justifying workarounds or skipped checks.
- Every deterministic gate must fail closed: `INCONCLUSIVE` exits `2` and never equals `PASS`.
