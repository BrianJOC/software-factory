# Software Factory

A runtime-agnostic, composable software factory built on passive [`agentskills.io`](https://agentskills.io) skills, four zero-dependency Go verification CLIs (`CGO_ENABLED=0`), and declarative Human-in-the-Loop (HITL) recipes.

Designed to enforce safety and quality through **deterministic, out-of-band mechanical gates** rather than long prose prompts—spanning application repositories, hardened Linux hosts, and hybrid App + Infrastructure-as-Code (IaC) monorepos.

---

## Core Design Principles

- **Mechanical boundaries over prose:** Verification (`diff-integrity`, `blast-radius`, `decision-coverage`, `secret-guard`, `plan-guard`, `redact`) and recipe state transitions (`trellis-run`) live in pure Go stdlib binaries—never in agent self-grading.
- **Model A by default (zero extra API keys):** Drive recipes interactively inside your existing agent runtime (Antigravity, Claude Code, Codex, Hermes, Gemini CLI) using `/run-recipe` with native parallel subagents, while `trellis-run` owns `phase-state.json`, hash-chained `audit.jsonl`, `spec_hash` freezing, and hard HITL stops. Headless `--mode exec` remains available for CI.
- **Graduated rigor (`mvp` → `maintained` → `critical`):** Quick one-off MVPs get a `< 10 min` Day-1 Safe Floor via `.trellis/garden.yaml` and ratchet up cleanly into full production hardening without rewrites.
- **Portable passive skills:** Exactly 12 canonical skills strictly conforming to the 6-field `agentskills.io` frontmatter (`SKILL.md < 200` lines, lazy-loaded `references/` and `assets/`, zero hardcoded runtime names).

```mermaid
flowchart LR
  subgraph Z1["1. Agent Mutation Sandbox"]
    S["12 Passive Skills<br/>(grill, spec, slice, build, tend)"]
    I["Fast Inner Loop<br/>fmt, vet, unit/mock tests"]
  end

  subgraph Z2["2. Deterministic Go Gates & Council"]
    G["verify-gate<br/>diff-integrity · secret-guard<br/>blast-radius · plan-guard · redact"]
    R["Fresh-Context 3-Persona Review<br/>skeptic · principles · north-star"]
  end

  subgraph Z3["3. HITL Gate & Verification"]
    T["trellis-run<br/>phase-state + hash-chained audit"]
    H["Human Approval<br/>merge / live infra apply"]
    V["verify-runtime<br/>live smoke & convergence proof"]
  end

  Z1 --> Z2 --> Z3
  S --> I
  G --> R
  T --> H --> V
```

---

## Quickstart

### 1. Install the 4 Static Go CLIs

From GitHub (requires Go):
```bash
go install github.com/BrianJOC/software-factory/cmd/...@latest
```

Or from a local clone (uses the repo's Hermit-pinned Go toolchain; installs to `/opt/homebrew/bin` if writable, otherwise `~/bin`):
```bash
git clone https://github.com/BrianJOC/software-factory.git
cd software-factory
make check
make install
```

### 2. Load the Skills Into Your Agent Runtime

| Runtime | Setup | Invoke |
| :--- | :--- | :--- |
| **Antigravity** | Install via `.antigravity-plugin/plugin.json` or register in `~/.gemini/config/plugins.json` | `/run-recipe`, `/tend-garden`, `/grill-and-size` |
| **Claude Code** | Install via `.claude-plugin/plugin.json` (or `--add-dir <repo>/.agents/skills`) | `/software-factory:run-recipe` |
| **OpenAI Codex CLI** | Install via `plugin.json` / `.agents/plugins/marketplace.json` | `$run-recipe`, `$tend-garden` |
| **Hermes Agent** | Mount `skills/` read-only in `skills.external_dirs` + separate writable `create_dir` inbox | `/skill run-recipe`, `/skill tend-garden` |
| **Gemini CLI** | Install via `gemini-extension.json` (`--ref <40-char-sha>`) | `/run-recipe`, `/tend-garden` |

See [docs/USAGE.md](docs/USAGE.md) for full multi-runtime configuration details, including read-only Hermes setup and SHA-pinned per-repo syncing (`garden-init sync`).

### 3. Onboard a Repository ("Garden Tending")

```bash
# Pick a maturity floor: mvp (<10 min safe floor), maintained (default), or critical
garden-init init --target /path/to/repo --with-starters --maturity mvp
garden-init audit --target /path/to/repo
```

Then run **`/tend-garden`** inside your agent to craft a concise `< 80`-line `AGENTS.md`, `constraints.md`, `feature-map.md`, and a shrink-only boundary ratchet (`garden-init ratchet --tool <name> --violations <n> --tighten`).

### 4. Run a Declarative Recipe

Invoke **`/run-recipe`** inside your agent and point it at a recipe in `.trellis/recipes/` (for example, `tier-2-standard.recipe.yaml` or `infra-change.recipe.yaml`). Your host agent loops on `trellis-run next`, fans out parallel subagents for unblocked `AFK` tickets and review councils, records agent completions via `trellis-run complete-stage`, and pauses for explicit human `trellis-run approve` at every HITL gate.

---

## The 4 Deterministic Go CLIs

All four binaries compile with `CGO_ENABLED=0` and zero third-party Go modules.

| Binary | Purpose | Key Subcommands |
| :--- | :--- | :--- |
| `validate-factory` | Validates schemas, strict 6-field `agentskills.io` frontmatter, multi-runtime plugin manifests, and recipes | `--strict --check-recipes` |
| `verify-gate` | Out-of-band verification gates emitting SHA-256 signed JSON receipts (`0` VERIFIED, `1` FAIL, `2` INCONCLUSIVE) | `diff-integrity`, `blast-radius`, `decision-coverage`, `secret-guard`, `redact`, `plan-guard` |
| `garden-init` | Non-destructive repo onboarding, depth-2 multi-stack readiness auditing, SHA-pinned skill sync, and shrink-only ratchets | `init`, `audit [--maturity ...]`, `sync`, `ratchet`, `promote` |
| `trellis-run` | Deterministic recipe state machine with hash-chained `audit.jsonl`, `spec_hash` freeze checks, and hard HITL guards | `start`, `status`, `next`, `complete-stage`, `approve`, `resume`, `verify-audit` |

---

## Graduated Maturity Profiles (`.trellis/garden.yaml`)

| Profile | Goal | Non-Negotiable Required Checks |
| :--- | :--- | :--- |
| `mvp` | `< 10 min` Day-1 Safe Floor for quick/one-off repos | `AGENTS.md` `< 80` lines, stack-aware `.gitignore` (`.env`, `*.tfstate*`, `*.tfplan`), zero duplicate skill dirs, human-executed live applies |
| `maintained` | Default for active apps, hosts, and hybrid monorepos | All `mvp` checks + `constraints.md`, Layer 2 boundary/IaC linter config, CI workflow, `.trellis/` dirs, zero local `*.tfstate` files |
| `critical` | High-assurance production services & security-critical infra | All `maintained` checks + pinned toolchain (`bin/hermit`, `uv.lock`, `.terraform.lock.hcl`), `feature-map.md`, `.claude/settings.local.json` gitignored |

---

## Canonical Skills (12) & Recipes (6)

**Skills (`skills/`):**
- **Intake & Planning:** `grill-and-size`, `draft-spec`, `slice-tickets`
- **Execution & Verification:** `implement-slice`, `verify-runtime`, `run-recipe`
- **Adversarial Review (Read-Only, Fresh Context):** `review-skeptic`, `review-principles`, `review-north-star`
- **Gardening & Learning:** `tend-garden`, `run-postmortem`, `weed-to-rule`

**Recipes (`.trellis/recipes/`):**
- `tier-1-direct.recipe.yaml` — Low-risk, two-way-door atomic fix
- `tier-2-standard.recipe.yaml` — Reversible feature with `spec_hash` freeze and 2-persona review
- `tier-3-heavy.recipe.yaml` — One-way-door architecture/security change with ADR, HITL DAG, and 3-persona council
- `infra-change.recipe.yaml` — Two-stage IaC workflow (zero-secret sandbox → `diff-integrity` + `secret-guard` + `plan-guard` → HITL apply approval → post-apply smoke verify)
- `garden-onboarding.recipe.yaml` — Guided repository audit, scaffolding, and boundary ratcheting
- `postmortem-gardening.recipe.yaml` — Incident forensics and deterministic rule graduation

---

## Development & Verification

This repository dogfoods its own guardrails (Hermit-pinned Go toolchain, strict forward-only Go package layers enforced by `internal/arch_test.go`, and strict factory self-validation):

```bash
make check                                      # CGO_ENABLED=0 builds, go vet, all tests, validate-factory --strict --check-recipes
./bin/garden-init audit --target .              # Verify factory repo readiness (100% READY)
make build-linux-amd64                          # Cross-compile static Linux binaries for hardened hosts / CI
```

- [docs/USAGE.md](docs/USAGE.md) — Multi-runtime installation, Hermes read-only setup, Model A workflow, and IaC gates
- [docs/templates/github-actions-iac-two-stage.yml](docs/templates/github-actions-iac-two-stage.yml) — Reusable 40-char SHA-pinned two-stage OIDC PR-plan → Environment-approved apply template
- [constraints.md](constraints.md) — Go package layers, skill invariants, and fail-closed gate rules
- [CONTRIBUTING.md](CONTRIBUTING.md) — Issues, CLA policy, and verification requirements

---

## License

Licensed under **FSL-1.1-ALv2** ([LICENSE](LICENSE)) — free to use, copy, modify, and run internally (including at commercial companies); competing commercial products/services require permission, and each release automatically converts to **Apache-2.0** after two years.
