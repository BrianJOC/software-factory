# AGENTS.md — Software Factory

Runtime-agnostic, composable software factory conforming to `agentskills.io`.

## Repository Map
- `AGENTS.md` — Repo map and exact commands (<80 lines).
- `constraints.md` & `feature-map.md` — Quality bar, Go layers, and CLI verification map.
- `plugin.json`, `.claude-plugin/`, `.antigravity-plugin/`, `.codex-plugin/`, `.agents/plugins/`, `gemini-extension.json` — Multi-runtime plugin manifests.
- `bin/` — Hermit toolchain (`hermit`, `go`, `gofmt`) + CLI shims (`validate-factory`, `verify-gate`, `garden-init`, `trellis-run`, `trellis-retro`).
- `cmd/` — Thin Go CLI entrypoints (`validate-factory`, `verify-gate`, `garden-init`, `trellis-run`, `trellis-retro`).
- `internal/` — Layered Go stdlib packages (`yamlparse`, `schema`, `gitdiff` leaves; `factory`, `gate`, `garden`, `runner`, `retro` domains; `arch_test.go`).
- `schemas/` — Draft 2020-12 JSON Schemas (`handoff`, `ticket`, `verdict`, `postmortem`, `observation`, `model-routing`, `recipe`, `readiness-report`, `factory-lock`, `phase-state`, `garden-config`, `assumption-node`).
- `skills/` — 14 canonical passive `agentskills.io` skills (`SKILL.md` <200 lines; `references/`, `assets/`, `agents/openai.yaml`).
- `.trellis/` — Tracked durable state (`recipes/`, `model-routing.yaml`, `postmortems/`) and gitignored ephemeral local dirs (`handoffs/`, `tickets/`, `verdicts/`, `observations/`, `runs/`, `tmp/`).
- `docs/` — Multi-runtime `USAGE.md`, IaC CI `templates/`, load-bearing `assumptions/` (`assumption-node`), and `specs/`.

## Commands (Hermit)
Run `. bin/activate-hermit` first, or invoke tools via `./bin/` and `make`:
- Build / install static CLIs (`dist/` → `/opt/homebrew/bin` or `~/bin`): `make build` / `make install`
- Cross-compile Linux binaries: `make build-linux-amd64` / `make build-linux-arm64`
- Validate factory, manifests, & recipes: `./bin/validate-factory --strict --check-recipes`
- Run deterministic gates: `./bin/verify-gate <diff-integrity|blast-radius|decision-coverage|secret-guard|redact|plan-guard|assumption-graph>`
- Onboard / audit / ratchet a garden repo: `./bin/garden-init <init|sync|audit|ratchet|promote>` (`--maturity mvp|maintained|critical`)
- Run declarative recipe state machine: `./bin/trellis-run <start|status|next|complete-stage|approve|resume|verify-audit>`
- Capture PR observations & build 4-stream retro digest: `./bin/trellis-retro <capture|list|resolve|digest>`
- Run all Go vet, unit & architecture tests: `make check`
