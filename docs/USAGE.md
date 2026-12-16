# Software Factory — Usage & Multi-Runtime Guide

## 1. Install the 5 Deterministic Go CLIs

### Via Hermit (Per-Repo Version-Pinned — Zero Go Toolchain)
Add the `BrianJOC/hermit-packages` source alongside the default Cash App source in your repository's `bin/hermit.hcl`:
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
Installing `software-factory` via Hermit:
- Verifies release tarball SHA-256 checksums automatically (stable releases `v0.1.1+`; prerelease tags are excluded).
- Exposes all 5 static CLIs (`validate-factory`, `verify-gate`, `garden-init`, `trellis-run`, `trellis-retro`) on `PATH` when the Hermit environment is active.
- Exports `$SOFTWARE_FACTORY_ROOT` pointing to the unpacked release bundle for version-pinned access to canonical skills (`$SOFTWARE_FACTORY_ROOT/skills`), schemas (`$SOFTWARE_FACTORY_ROOT/schemas`), and plugin manifests.

### Local Workstation (from this clone)
```bash
make install   # installs validate-factory, verify-gate, garden-init, trellis-run, trellis-retro into /opt/homebrew/bin (if writable) or ~/bin
```

### Hardened Linux Hosts / CI (GitHub Release Tarball — Zero Go Toolchain)
Tagged releases (`v*`) publish self-contained `software-factory-<ver>-<os>-<arch>.tar.gz` bundles (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `darwin/amd64`) containing all 5 static Go binaries (`bin/`), `skills/`, `schemas/`, `.trellis/` recipes, and plugin manifests, plus `SHA256SUMS.txt`:
```bash
curl -fsSLO "https://github.com/BrianJOC/software-factory/releases/download/v0.1.0/software-factory-v0.1.0-linux-amd64.tar.gz"
curl -fsSLO "https://github.com/BrianJOC/software-factory/releases/download/v0.1.0/SHA256SUMS.txt"
sha256sum --ignore-missing -c SHA256SUMS.txt
mkdir -p /opt/software-factory
tar -C /opt/software-factory --strip-components=1 -xzf software-factory-v0.1.0-linux-amd64.tar.gz
```

### Any Other Machine (via Go)
```bash
go install github.com/BrianJOC/software-factory/cmd/...@latest
```

---

## 2. Load `software-factory` Into Your Agent Runtime

- **Antigravity (`agy`):** Install as a plugin using `.antigravity-plugin/plugin.json` (or sync SHA-pinned skills into `<garden>/.agents/skills/` via `garden-init sync`). Invoke skills explicitly via `/tend-garden`, `/grill-and-size`, `/review-skeptic`, etc.
- **Claude Code:** Install via `.claude-plugin/plugin.json` (or pass `--add-dir <garden>/.agents/skills`). Never mirror skills into both `.agents/skills/` and `.claude/skills/` if Cursor/VS Code is also used.
- **OpenAI Codex CLI:** Install via root `plugin.json` / `.agents/plugins/marketplace.json`, or use `<garden>/.agents/skills/` (explicit-only review/gardening skills ship `agents/openai.yaml` sidecars with `allow_implicit_invocation: false`).
- **Gemini CLI:** Install via `gemini-extension.json` (`--ref <40-char-sha>`) or vendor into `<garden>/.agents/skills/` for container sandboxes.
- **Hermes Agent (Read-Only Canonical + Staged Promotion Inbox):**
  ```yaml
  # ~/.hermes/config.yaml
  memory:
    write_approval: true
  skills:
    write_approval: true
    create_dir: ~/.hermes/factory-inbox
    external_dirs:
      - ~/.hermes/factory-inbox                          # Workaround for hermes-agent#108157
      - ~/.local/share/software-factory/pinned/skills    # OS read-only (chmod -R a-w)
  ```
  Promote a vetted skill from your Hermes inbox onto a feature branch of `software-factory`:
  ```bash
  garden-init promote --from ~/.hermes/factory-inbox/<skill> --factory /path/to/software-factory
  make check
  ```

---

## 3. Onboard a New or Brownfield Repository (Garden Tending)

Pick a graduated maturity level (`mvp` for a <10 min Day-1 Safe Floor, `maintained` default, or `critical` for high-assurance production):

```bash
garden-init init --target /path/to/repo --with-starters --maturity mvp
garden-init audit --target /path/to/repo --json --out /path/to/repo/.trellis/readiness-report.json
garden-init sync --target /path/to/repo --factory /path/to/software-factory --readonly
```
Then invoke **`/tend-garden`** inside your agent to craft `<80`-line `AGENTS.md`, `constraints.md`, `feature-map.md`, and a shrink-only Layer 2 boundary (`garden-init ratchet --tool <name> --violations <n> --tighten`).

### Infrastructure-as-Code & Hybrid Monorepo Gates

```bash
verify-gate diff-integrity --base origin/main --head HEAD   # catches IaC suppressions, Ansible bypasses, container regressions, edited migrations
verify-gate secret-guard --staged                           # blocks *.tfstate*, *.tfvars, .claude/settings.local.json, custom forbidden_globs, & leaked tokens
verify-gate plan-guard --plan plan.json --repo .            # blocks unwaived pure deletes, create_before_destroy stateful replacements, & -target plans
verify-gate redact --in raw-evidence.md --out evidence.md   # scrubs secrets and writes mode 0600
```
Use `.trellis/recipes/infra-change.recipe.yaml` (and the reusable SHA-pinned CI template in [docs/templates/github-actions-iac-two-stage.yml](templates/github-actions-iac-two-stage.yml)) for two-stage Plan → HITL Approve → Apply workflows.

---

## 4. Run Recipes in Model A (Inside Your Agent — Zero Extra API Keys)

Run **`/grill-and-size`** (and **`/draft-spec`** for Tier 2/3), then invoke bare **`/run-recipe`** (or `$run-recipe` / `/skill run-recipe`). `trellis-run` automatically resolves the recipe from `.trellis/handoffs/` (using built-in embedded recipes if the target repo does not vendor `.trellis/recipes/`) and fast-forwards past already-completed intake/spec stages:

- Spawns parallel isolated subagents for unblocked `AFK` tickets and 3-persona fresh-context reviews using your existing subscription.
- Uses `trellis-run complete-stage` for completed agent stages (mechanically blocked from bypassing `human_approval` gates).
- Stops and waits for your explicit sign-off (`trellis-run approve`) only on `human_approval` gates and `HITL`-tagged tickets.

*(Pass `--recipe <name-or-path>` to select a specific recipe explicitly, `--fresh` to disable artifact fast-forward, or `--mode exec` for unattended headless CI runs.)*

---

## 5. Post-PR Observations & Batch Retro Weeding

Capture lightweight corrections right after PR reviews or external feedback—just say *"log this for the retro"* / *"add this to the postmortem"* (triggers passive **`/add-to-retro`**) or run directly:
```bash
trellis-retro capture --source human-pr-review --summary "Handler skipped tenant check" --ref "PR#42" --files "internal/server/handler.go" --tags "auth" --scope repo
```

Periodically run **`/run-retro`** (or `trellis-retro digest --target . --since 14d` / `/run-recipe retro-weeding`) to aggregate all 4 streams (observations, verdicts/audits, git churn/reverts, and guardrail retirement scorecards) and graduate approved weeds.

### Before removing a PR worktree

Run `/run-retro` locally from the PR worktree root while the raw reviews are still available. You can also inspect the digest directly.

```bash
trellis-retro digest --target . --json
```

Check the exit status and `verdict_scan` before drawing conclusions. The Git window leaves all direct `.trellis/verdicts/*.json` files in scope. The text summary’s `verdicts=` counts selected signals.

- **Incomplete scan** (`complete=false`, exit 2). Use any valid signals and other streams for diagnosis. Check `files_skipped`, then investigate each file or directory in `issues` and stderr. Rerun before triage or cleanup. For other errors, fix the command or output problem and rerun.
- **Complete scan** (exit 0). If `files_read` is zero and you expected reviews, check the worktree and verdict directory and rerun. A positive count with empty `verdict_signals` means the reader found no qualifying signals in those files.

Classify each selected lesson as `repo` for a local fix or `factory` for shared tooling. Ask a human to **graduate**, **watch** or **dismiss** each one. Before cleanup, have the reviewer hand only approved, distilled actions to an owner or backlog. Keep raw reviews and temporary digests local and ephemeral. Never archive or upload them, promote suggestions automatically or delete the worktree as part of the retro. Cleanup is a separate manual decision.
