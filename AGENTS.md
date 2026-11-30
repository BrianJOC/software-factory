# AGENTS.md — Software Factory

Runtime-agnostic, composable software factory conforming to `agentskills.io`.

## Repository Map
- `AGENTS.md` — Repo map and exact commands (<80 lines).
- `constraints.md` & `feature-map.md` — Quality bar, Go layers, and CLI verification map.
- `plugin.json`, `.claude-plugin/`, `.antigravity-plugin/`, `.codex-plugin/`, `.agents/plugins/`, `gemini-extension.json` — Multi-runtime plugin manifests.
- `bin/` — Hermit toolchain (`hermit`, `go`, `gofmt`) + CLI shims (`validate-factory`, `verify-gate`, `garden-init`, `trellis-run`).
- `cmd/` — Thin Go CLI entrypoints (`validate-factory`, `verify-gate`, `garden-init`, `trellis-run`).
- `internal/` — Layered Go stdlib packages (`yamlparse`, `schema`, `gitdiff` leaves; `factory`, `gate`, `garden`, `runner` domains; `arch_test.go`).
- `schemas/` — Draft 2020-12 JSON Schemas (`handoff`, `ticket`, `verdict`, `postmortem`, `model-routing`, `recipe`, `readiness-report`, `factory-lock`, `phase-state`, `garden-config`).
- `skills/` — 12 canonical passive `agentskills.io` skills (`SKILL.md` <200 lines; `references/`, `assets/`, `agents/openai.yaml`).
- `.trellis/` — Declarative recipes (`recipes/`), `model-routing.yaml`, and local state dirs (`handoffs/`, `tickets/`, `verdicts/`, `postmortems/`).
- `docs/USAGE.md`, `docs/templates/`, & `docs/reference/` — Multi-runtime setup, IaC CI templates, and architecture references.

## Commands (Hermit)
Run `. bin/activate-hermit` first, or invoke tools via `./bin/` and `make`:
- Build / install static CLIs (`dist/` → `/opt/homebrew/bin` or `~/bin`): `make build` / `make install`
- Cross-compile Linux binaries: `make build-linux-amd64` / `make build-linux-arm64`
- Validate factory, manifests, & recipes: `./bin/validate-factory --strict --check-recipes`
- Run deterministic gates: `./bin/verify-gate <diff-integrity|blast-radius|decision-coverage|secret-guard|redact|plan-guard>`
- Onboard / audit / ratchet a garden repo: `./bin/garden-init <init|sync|audit|ratchet|promote>` (`--maturity mvp|maintained|critical`)
- Run declarative recipe state machine: `./bin/trellis-run <start|status|next|complete-stage|approve|resume|verify-audit>`
- Run all Go vet, unit & architecture tests: `make check`
