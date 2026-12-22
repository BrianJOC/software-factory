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

Start with **`/grill-and-size`**. For Tier 2 or 3, use **`/draft-spec`**, then review and approve the draft before **`/run-recipe`** (or `$run-recipe` / `/skill run-recipe`). The runner reads the recipe from the handoff, using a local recipe when available and the built-in recipe otherwise. Use `--recipe <name-or-path>` to select one explicitly.

### Interactive Tier 3

1. **Approve the handoff.** At startup the runner remembers a nonempty, repository-local spec if its bytes match the SHA-256 in the handoff. The runner still pauses for handoff approval.
2. **Review the architecture.** On resume the runner checks the file and its path again. A match satisfies the drafting step, even across separate CLI invocations. A person must still assess the spec and architecture decision record (ADR) and approve the architecture before slicing.
3. **Slice, implement and verify.** The host delegates ready tickets and independent reviews. Tickets marked for human approval still pause. Use `trellis-run complete-stage` for agent work and `trellis-run approve` only after explicit human sign-off.
4. **Prepare one PR.** After the automated council passes, the host checks for an existing PR at the reviewed commit. The `open_draft_pr` action prefers a draft when supported. Open a regular PR when drafts are unavailable, including private repositories on GitHub Free. Reuse the same PR throughout review.
5. **Review on the PR.** Link it with `resume --pr <number>`. Mark drafts ready before seeking the configured approval. Give the reviewer an observable before-and-after, a reproduction command and any remaining risk. Keep internal records local.

If no matching draft exists at startup, the runner requests drafting after handoff approval. If a previously matched draft or its declaration changes, inspect the run. Restore the approved inputs or start a new run with the revised spec. Use `--fresh` to repeat intake and drafting. Headless `--mode exec` does not use interactive reuse.

### Checking expert approval

Tier 3 works with public and private repositories on GitHub Free without [branch protection](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches). Use an HTTPS or SSH GitHub.com `origin` and a PR into its default branch. [Draft availability](https://docs.github.com/en/rest/pulls/pulls#create-a-pull-request) varies by plan. Use a trusted host with the authenticated GitHub CLI on its path. Keep credentials out of the build sandbox. By default, set `TRELLIS_PR_CODEOWNER` and `TRELLIS_PR_SECURITY_REVIEWER` to the two designated login names without leading @ signs in trusted host configuration. The runner trusts this role mapping. Verify assignments against the repository's ownership and security policy.

For example, after the host opens PR 42, use the following commands.

```bash
trellis-run resume --run market-settlement --pr 42
trellis-run next --run market-settlement
```

When `next` reports `check_pr_review`, keep that PR. After a review or CI change, repeat the same resume command. Only explicit `--pr` invokes the read-only GitHub query. The runner never publishes, marks ready, sends a review or merges. Check the returned status even when the command exits successfully.

- The PR must be open and ready, with merge state `CLEAN` and successful CI on the council’s commit.
- A change request, incomplete review data, more than 100 latest reviews or unavailable CLI access keeps the gate pending. Only current human reviews count. The PR author and bots cannot count as peers.
- GitHub can return `null` for the overall review decision when no approval policy applies. Trellis still enforces the repository review policy. If GitHub reports a decision, it must be `APPROVED`. A missing field or API error keeps the run pending.
- Trellis checks the current revision and records a point-in-time result. Reverify changed commits through the council. Without repository enforcement, someone with merge permission can still merge outside Trellis.

### Review policy for different team sizes

The trusted host reads the committed `.trellis/garden.yaml` from the PR base revision returned by GitHub. Fetch that commit first. Missing objects, invalid configuration and disabling CI stop completion. A proposed policy edit cannot reduce the requirements of its own PR. The default remains the two designated logins above. Use a separate commit on the trusted base to opt into a different mode.

```yaml
review_policy:
  mode: multi_role
  require_ci: true
  roles:
    codeowner: [alice, bob, carol]
    security: [bob, dave, erin]
```

- **multi_role** needs two different eligible humans. An overlapping pool member can fill one role.
- **single_reviewer** needs one current human peer approval. Set only the mode and optionally `require_ci: true`.
- **solo** requires explicit local sign-off after the PR checks pass. Set `owner` under `review_policy` or supply the trusted code-owner login. Run `next`, have that person review the exact change and explicitly authorize the displayed `approve --commit` command. Then repeat `resume --pr`. A local name records an operator attestation. The trusted host is responsible for authenticating the operator. A changed base or head needs fresh sign-off.

Keep CI, the three independent reviews per ticket, runtime proof and checkout checks in every mode. To use an SSH alias, set both `TRELLIS_GITHUB_SSH_ALIAS` and `TRELLIS_GITHUB_REPOSITORY` (owner/repo) on the trusted host. Only use a verified alias pointing to GitHub.com.

### Address feedback on the linked PR

Keep the same PR. While review is pending, make a follow-up commit in the original checkout and push it to the linked branch. Confirm the working tree is clean and the PR head matches local `HEAD`. Use `trellis-run resume --run <id> --pr <number> --reverify <full-head-sha>`. For PR 42, Git supplies the full SHA.

```bash
trellis-run resume --run market-settlement --pr 42 --reverify "$(git rev-parse HEAD)"
trellis-run next --run market-settlement
```

| Change since review | `next` after the command | Recovery |
| --- | --- | --- |
| The new commit descends from the reviewed head, including through a merge | `run_ready_frontier` for ready automated tickets | Reverify every ticket in this run. |
| An amend or rebase removed the reviewed head from the new history | `inspect` after “expected the exact clean descendant” | Start a new run on the rewritten branch. |
| The checkout was recreated or its Git `HEAD` file was replaced, even with identical bytes | `inspect` after “receipt differs from the physical checkout” | Start a new run in the replacement checkout. |

Keep the frozen spec, ticket graph and verified checkouts intact. G1 uses Unix device and inode numbers for the checkout, Git directory and Git `HEAD` file, plus the file's modification time. This depends on stable filesystem metadata. A copy or remount can invalidate evidence even at the same path and commit. The current implementation requires platforms that expose these fields through Go's `syscall.Stat_t`.

1. Obtain any required human ticket clearance again. Rebuild each ticket and rerun provenance (G1), test integrity (G2), contract checks (G4) and scope checks (G5). Together the fresh G5 receipts must cover every changed file since the previous PR head.
2. Verify each ticket's own range. If A landed, then B, then a correction to A, check the correction from B to the new head and B from A to B. Paths verified at an earlier commit must still have identical content and file modes at the new head.
3. For each ticket, observe runtime behavior on the integrated PR head. Include its full `commit_sha`, the frozen `spec_hash` and a nonempty `observation` in fresh G3 evidence.
4. Repeat the three council reviews per ticket. At `check_pr_review`, run `trellis-run resume --run market-settlement --pr 42` again. CI and the configured approvals, including any solo sign-off, must cover the new revision.

**Starting a new run.** Preserve the old run and audit history. Use a new ID if ancestry or checkout identity was lost, inputs changed or retries ran out. The runner can reuse a matching spec draft. Add `--fresh` only to repeat intake and drafting.

```bash
trellis-run start --run-id market-settlement-retry --recipe tier-3-heavy
trellis-run next --run market-settlement-retry
```

Follow `next` through fresh approvals, ticket verification and council review. At `open_draft_pr`, confirm that PR 42's head matches the commit the council reviewed. Link that existing PR directly and keep it through CI and review.

```bash
trellis-run resume --run market-settlement-retry --pr 42
```

Stop for inspection if the checkout is dirty, a change is unexplained or the saved PR link, feedback range or owner approval disagrees with the run history.

Update both the runner and any vendored recipe together. Keep an existing run on its original recipe and binary. Start a new run for the revised approval flow.

### What reviewers should see

Show the behavior, how to check it and any remaining risks. A UI change might include a short recording or paired screenshots with sensitive data removed. For a CLI change, compare the prompts before and after. Keep handoffs, tickets, reviewer outputs, logs, hashes and receipts private and outside the PR.

---

## 5. Post-PR Observations & Batch Retro Weeding

Capture lightweight corrections right after PR reviews or external feedback—just say *"log this for the retro"* / *"add this to the postmortem"* (triggers passive **`/add-to-retro`**) or run directly:
```bash
trellis-retro capture --source human-pr-review --summary "Handler skipped tenant check" --ref "PR#42" --files "internal/server/handler.go" --tags "auth" --scope repo
```

Periodically run **`/run-retro`** (or `trellis-retro digest --target . --since 14d` / `/run-recipe retro-weeding`) to aggregate all 4 streams (observations, verdicts/audits, git churn/reverts, and guardrail retirement scorecards) and graduate approved weeds.

## Installed verification

The CLI includes canonical handoff, ticket and verdict schemas. For `blast-radius` and `decision-coverage`, pass `--schemas schemas` if you relied on the former implicit local directory. Those rules apply in addition to the compiled contracts. A factory target still checks its own schemas against tickets and handoffs supplied from other checkouts. Omit `--factory` for a standalone garden. An explicitly empty factory argument fails verification. Keep the supplied binaries and recipes together. Maintainers can regenerate compiled inputs with `./bin/go generate ./cmd/trellis-run` after editing schemas.

Tier 1 verifies a clean committed checkout and validates the declared integrity and scope receipts. Tier 2 and infrastructure use the four native checks below. The infrastructure recipe also binds a secret scan of the same revisions into G4. Its runtime step, apply approval and post-apply smoke test remain separate. Run plan checks where applicable.

On the first Tier 2, Tier 3 or infrastructure run, each successful G3 ticket receipt must include the frozen `spec_hash`, the full `commit_sha` from the verified ticket checkout and an `observation` describing the actual result. These fields accompany the run, stage, step, ticket, attempt, gate and status fields. On PR feedback, observe the integrated revision instead. A successful process exit or status alone cannot close a ticket.

The runner saves Tier 1 gate results with the run and checks them again before accepting review. Changing the checkout, head, base or saved results requires fresh proof.

For infrastructure, perform the authorized apply outside the runner. The runtime verifier must then report a read-only observation of the applied revision. For interactive runs, write one JSON object at the path shown by `next`. In exec mode return the same JSON on standard output. Replace each placeholder with the current run's values and the actual observation.

```json
{
  "run_id": "<run>",
  "stage_id": "post_apply_smoke",
  "spec_hash": "<frozen spec hash>",
  "commit_sha": "<approved full commit>",
  "gate_id": "G3_behavioral_evidence",
  "status": "VERIFIED",
  "observation": "<what was checked and the observed result>"
}
```

The runner checks the binding and preserves the digest. The verifier is responsible for observing the system and reporting failure when it cannot confirm the result.

For consecutive handoffs, store the entire active set under `.trellis/tickets/<handoff-id>/`. Existing flat layouts still work when no such directory exists. Keep each set complete. Mixed revisions, missing dependencies, duplicate IDs and stale members stop the run. Interactive infrastructure runs reuse a matching prepared draft at the same two planning gates as the heavy recipe.

## Tier 3 ticket verification

Put the trusted matching versions of verify-gate and validate-factory on PATH. The stock heavy recipe runs `verify-gate tier3 --ticket <ticket> --handoff <handoff>` in the ticket checkout. It emits four JSON receipts in order. G1 checks a clean committed checkout, the tracked spec bytes and ticket identity. G2 checks the diff. G4 validates the factory and recipe contracts, ticket schemas, decision coverage and dependencies. G5 enforces scope. The runtime skill must still supply G3 for this exact request. Keep the ordered JSON from the native tools intact. The producer hashes the compact object with the final receipt_sha256 value set to the empty string. Reordering fields or changing values invalidates that digest. The runner verifies each embedded digest, the assigned revision pair, and the ticket and handoff bytes. These hashes check consistency and do not authenticate the producer. Retain the project's own test suite and race checks as separate evidence.

The default base is `origin/main`. Use `--base` for a direct check. For a sequential stack, the trusted coordinator can set `TRELLIS_SLICE_BASE` and `TRELLIS_SLICE_HEAD` to the assigned base and head commit IDs for the duration of one ticket’s verification. Do not share one pair across concurrent tickets. The base must be a distinct ancestor of HEAD. Never derive it from the current branch tip alone. Use `TRELLIS_FACTORY_ROOT` or `--factory` for a separate trusted factory checkout containing schemas and recipes. Without an explicit root a garden uses the compiled contracts. For a factory change, G4 validates both the trusted contracts and the target checkout. A tracked plugin manifest and recipe schema together at either revision identify a factory. When supplied, a separate factory root must also pass strict validation. An invalid contract fails the gate. An unavailable validator leaves it inconclusive. G4 records whether the factory root was the target itself. Prefer a separate trusted checkout for factory changes.

### Keeping Tier 3 verification valid

Keep each checkout at the verified commit and keep the coordinator handoff unchanged until review ends. If the build omits a worktree, the coordinator is the verified checkout. Use separate linked worktrees when tickets advance to different commits. Changing the next ticket’s base and head does not change the earlier ticket’s assignment.

Trellis checks the commit and working tree when it receives the native verification results, before accepting runtime evidence (G3), and when replaying prior results. A new commit or a local edit stops progress. A stale ticket cannot unlock its dependents or clear PR review. The runner also rejects checkout states where Git can hide changes with `assume-unchanged` or `skip-worktree` flags. Use a clean, full checkout for verification. Initialize every recorded submodule at its pinned commit and keep it there until review ends. G1 records filesystem identities for the worktree, Git directory and submodules, including the Git HEAD file. Moving or recreating the checkout, redirecting a symlink or rewriting HEAD requires fresh verification even at the same commit. Run outside hooks that override the repository or index with variables such as GIT_DIR or GIT_INDEX_FILE. Use matching runner and gate versions. Start a fresh run for older receipts without this digest. Git-ignored inputs and external services still require separate controls.

If verification stops, inspect the checkout and preserve local work. Restore the verified revision and clean state, or verify the changed revision in a new run. Never copy earlier approvals. Keep the assigned ticket visible in the coverage directory as a Markdown or JSON file. A different file with the same ID cannot substitute for it.

Keep the active ticket set in one directory. Keep the matching spec tracked in every ticket checkout. A failed check stops the stream, and an unavailable check exits 2. Inspect the run before continuing. Existing unverified runs need their original binary and checkpoints preserved for recovery.
