# Software Factory

A runtime-agnostic, composable software factory built on passive [`agentskills.io`](https://agentskills.io) skills, five zero-dependency Go verification & workflow CLIs (`CGO_ENABLED=0`), and declarative Human-in-the-Loop (HITL) recipes.

Designed to enforce safety and quality through **deterministic, out-of-band mechanical gates** rather than long prose prompts—spanning application repositories, hardened Linux hosts, and hybrid App + Infrastructure-as-Code (IaC) monorepos.

---

## Core Design Principles

- **Mechanical boundaries over prose:** Verification (`diff-integrity`, `blast-radius`, `decision-coverage`, `secret-guard`, `plan-guard`, `redact`) and recipe state transitions (`trellis-run`) live in pure Go stdlib binaries—never in agent self-grading.
- **Model A by default (zero extra API keys):** Drive recipes interactively inside your existing agent runtime (Antigravity, Claude Code, Codex, Hermes, Gemini CLI) using `/run-recipe` with native parallel subagents, while `trellis-run` owns `phase-state.json`, hash-chained `audit.jsonl`, `spec_hash` freezing, and hard HITL stops. Headless `--mode exec` remains available for CI.
- **Graduated rigor (`mvp` → `maintained` → `critical`):** Quick one-off MVPs get a `< 10 min` Day-1 Safe Floor via `.trellis/garden.yaml` and ratchet up cleanly into full production hardening without rewrites.
- **Portable passive skills:** 14 canonical skills strictly conforming to the 6-field `agentskills.io` frontmatter (`SKILL.md < 200` lines, lazy-loaded `references/` and `assets/`, zero hardcoded runtime names; explicit-only skills guarded with `agents/openai.yaml`).

```mermaid
flowchart LR
  subgraph Z1["1. Agent Mutation Sandbox"]
    S["14 Passive Skills<br/>(grill, spec, slice, build, tend)"]
    I["Fast Inner Loop<br/>fmt, vet, unit/mock tests"]
  end

  subgraph Z2["2. Deterministic Go Gates & Council"]
    G["verify-gate<br/>diff-integrity · secret-guard<br/>blast-radius · plan-guard · redact"]
    V["verify-runtime<br/>live smoke & convergence proof"]
    R["Fresh-Context 3-Persona Review<br/>skeptic · principles · north-star"]
  end

  subgraph Z3["3. Tier 3 PR review"]
    T["trellis-run<br/>phase-state + hash-chained audit"]
    D["Authorized host opens PR"]
    H["Trusted review policy on the current PR"]
    C["Verify current approvals and CI"]
  end

  S --> I --> G --> V --> R --> T --> D --> H --> C
```

---

## Quickstart

### 1. Install the 5 Static Go CLIs & Skills

Via [Hermit](https://cashapp.github.io/hermit/) (recommended for version-pinned, SHA-256-verified per-repo toolchains — zero Go toolchain required):

Add the package source to `bin/hermit.hcl`:
```hcl
sources = [
  "https://github.com/cashapp/hermit-packages.git",
  "https://github.com/BrianJOC/hermit-packages.git",
]
```
Install and verify:
```bash
hermit install software-factory
hermit test software-factory
```
This exposes all 5 static CLIs (`validate-factory`, `verify-gate`, `garden-init`, `trellis-run`, `trellis-retro`) in `bin/` and sets `$SOFTWARE_FACTORY_ROOT` so you can reference version-pinned skills (`$SOFTWARE_FACTORY_ROOT/skills`) and schemas (`$SOFTWARE_FACTORY_ROOT/schemas`).

Or from a GitHub Release tarball (zero Go toolchain required; includes `bin/`, `skills/`, `schemas/`, and plugin manifests, plus `SHA256SUMS.txt`):
```bash
# Example for Linux amd64 (also published for linux-arm64, darwin-arm64, darwin-amd64)
curl -fsSLO "https://github.com/BrianJOC/software-factory/releases/download/v0.1.0/software-factory-v0.1.0-linux-amd64.tar.gz"
curl -fsSLO "https://github.com/BrianJOC/software-factory/releases/download/v0.1.0/SHA256SUMS.txt"
sha256sum --ignore-missing -c SHA256SUMS.txt
```

Or via `go install`:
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

**Before your first Tier 3 PR**, choose a [review policy for your team](docs/USAGE.md#review-policy-for-different-team-sizes). Without `review_policy`, two people must approve (the designated code owner and security reviewer). Set `review_policy.mode` in `.trellis/garden.yaml` to `solo` for explicit local owner sign-off, `single_reviewer` for one peer approval, or `multi_role` for two people, one from each role pool. CI is mandatory in every mode.

Commit the approved policy to the PR’s base branch first (for example, `trunk` if that’s your default branch). In the verifier’s local checkout, fetch the exact base commit GitHub reports for the PR. A policy change in the PR cannot lower its own requirements.

### 4. Run a Feature Workflow (Natural Flow)

1. Run **`/grill-and-size`** (writes `.trellis/handoffs/handoff.yaml` with the selected tier) and **`/draft-spec`** (for Tier 2/3).
2. Review and approve the spec, then simply run **`/run-recipe`** (no arguments needed): `trellis-run` auto-detects the tier from `.trellis/handoffs/`, loads built-in embedded recipes (overridable by repo-local `.trellis/recipes/`), fast-forwards past already-completed intake/spec stages, spawns parallel isolated subagents for unblocked `AFK` slices and review councils, and pauses for required human decisions. After the Tier 3 council, the authorized host opens one PR, using a draft when supported. [Expert review and CI](docs/USAGE.md#checking-expert-approval) happen on that PR. Branch protection is optional on public and private repositories.
3. After PR reviews, say *"log this for the retro"* (or invoke **`/add-to-retro`**) and periodically run **`/run-retro`** to sweep accumulated observations, verdicts, git churn, and retiring rules.

---

## The 5 Deterministic Go CLIs

All five binaries compile with `CGO_ENABLED=0` and zero third-party Go modules.

| Binary | Purpose | Key Subcommands |
| :--- | :--- | :--- |
| `validate-factory` | Validates schemas, strict 6-field `agentskills.io` frontmatter, multi-runtime plugin manifests, and recipes | `--strict --check-recipes` |
| `verify-gate` | Out-of-band verification gates emitting SHA-256 signed JSON receipts (`0` VERIFIED, `1` FAIL, `2` INCONCLUSIVE) | `diff-integrity`, `blast-radius`, `decision-coverage`, `secret-guard`, `redact`, `plan-guard` |
| `garden-init` | Non-destructive repo onboarding, depth-2 multi-stack readiness auditing, SHA-pinned skill sync, and shrink-only ratchets | `init`, `audit [--maturity ...]`, `sync`, `ratchet`, `promote` |
| `trellis-run` | Deterministic recipe state machine with hash-chained `audit.jsonl`, `spec_hash` freeze checks, and hard HITL guards | `start`, `status`, `next`, `complete-stage`, `approve`, `resume`, `verify-audit` |
| `trellis-retro` | Post-PR observation capture, 4-stream deterministic retro digest (observations, verdicts/runs, git churn/reverts, retirement scorecards), and lifecycle resolution | `capture`, `list`, `resolve`, `digest` |

---

## Graduated Maturity Profiles (`.trellis/garden.yaml`)

| Profile | Goal | Non-Negotiable Required Checks |
| :--- | :--- | :--- |
| `mvp` | `< 10 min` Day-1 Safe Floor for quick/one-off repos | `AGENTS.md` `< 80` lines, stack-aware `.gitignore` (`.env`, `*.tfstate*`, `*.tfplan`), zero duplicate skill dirs, human-executed live applies |
| `maintained` | Default for active apps, hosts, and hybrid monorepos | All `mvp` checks + `constraints.md`, Layer 2 boundary/IaC linter config, CI workflow, `.trellis/` dirs, zero local `*.tfstate` files |
| `critical` | High-assurance production services & security-critical infra | All `maintained` checks + pinned toolchain (`bin/hermit`, `uv.lock`, `.terraform.lock.hcl`), `feature-map.md`, `.claude/settings.local.json` gitignored |

---

## Canonical Skills (14) & Recipes (7)

**Skills (`skills/`):**
- **Intake & Planning:** `grill-and-size`, `draft-spec`, `slice-tickets`
- **Execution & Verification:** `implement-slice`, `verify-runtime`, `run-recipe`
- **Adversarial Review (Read-Only, Fresh Context):** `review-skeptic`, `review-principles`, `review-north-star`
- **Gardening & Learning:** `tend-garden`, `add-to-retro`, `run-retro`, `run-postmortem`, `weed-to-rule`

**Recipes (`.trellis/recipes/`):**
- `tier-1-direct.recipe.yaml` — Low-risk, two-way-door atomic fix
- `tier-2-standard.recipe.yaml` — Reversible feature with 1 HITL `spec_hash` freeze gate, HITL-aware slices, and 3-persona review (`review-skeptic`, `review-principles`, `review-north-star`)
- `tier-3-heavy.recipe.yaml` — One-way-door architecture/security change with handoff and architecture approval, mandatory ADR, ticket clearance, a three-persona council and [configurable human approval on the PR](docs/USAGE.md#review-policy-for-different-team-sizes)
- `infra-change.recipe.yaml` — Two-stage IaC workflow (zero-secret sandbox → `diff-integrity` + `secret-guard` + `plan-guard` → HITL apply approval → post-apply smoke verify)
- `garden-onboarding.recipe.yaml` — Guided repository audit, scaffolding, and boundary ratcheting
- `retro-weeding.recipe.yaml` — Periodic 4-stream batch retrospective, human weeding selection, and parallel per-weed rule graduation
- `postmortem-gardening.recipe.yaml` — Single-incident forensics and deterministic rule graduation

---

## Development & Verification

This repository dogfoods its own guardrails (Hermit-pinned Go toolchain, strict forward-only Go package layers enforced by `internal/arch_test.go`, and strict factory self-validation):

```bash
make check                                      # CGO_ENABLED=0 builds, go vet, all tests, validate-factory --strict --check-recipes
./bin/garden-init audit --target .              # Verify factory repo readiness (100% READY)
make release-bundle VERSION=v0.1.0              # Build linux/{amd64,arm64} & darwin/{amd64,arm64} tarballs + SHA256SUMS.txt
```

- [docs/USAGE.md](docs/USAGE.md) — Multi-runtime installation, Hermes read-only setup, Model A workflow, and IaC gates
- [docs/templates/github-actions-iac-two-stage.yml](docs/templates/github-actions-iac-two-stage.yml) — Reusable 40-char SHA-pinned two-stage OIDC PR-plan → Environment-approved apply template
- [constraints.md](constraints.md) — Go package layers, skill invariants, and fail-closed gate rules
- [CONTRIBUTING.md](CONTRIBUTING.md) — Issues, CLA policy, and verification requirements

---

## License

Licensed under **FSL-1.1-ALv2** ([LICENSE](LICENSE)) — free to use, copy, modify, and run internally (including at commercial companies); competing commercial products/services require permission, and each release automatically converts to **Apache-2.0** after two years.
