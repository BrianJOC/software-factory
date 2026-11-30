# Greenfield vs. Brownfield Garden Ratcheting

## Greenfield Onboarding (Blank Repository)

Establish clean defaults from commit 1:
1. Pin toolchain (`bin/hermit`, `devbox.json`, or `flake.nix`).
2. Create strict forward-only directories (`cmd/` -> domain `internal/` -> leaf `internal/`).
3. Add a zero-violation Layer 2 boundary check (`internal/arch_test.go`, `tach.toml`, or `dependency-cruiser`) wired into CI.
4. Keep root `AGENTS.md` under 80 lines and codify repo invariants in `constraints.md`.

## Brownfield Ratcheting (Established Codebase)

Never block day-1 feature velocity by turning on strict lint rules over years of legacy debt. Freeze existing debt and force every new PR to stay at or below the ceiling:

| Stack | Recommended Boundary Tool | Shrink-Only Baseline Pattern |
| :--- | :--- | :--- |
| **Go** | `internal/arch_test.go` (`go/parser`) or `golangci-lint v2` (`depguard`, `go-arch-lint`) | Use `--new-from-rev` for diff-only enforcement and track total crossings in `.trellis/baseline.json` via `garden-init ratchet --tighten` |
| **Python** | `tach.toml` (`tach check --exact`) + `.semgrep/` | Freeze known legacy crossings in a baseline count and fail CI if crossings grow; lower ceiling as modules are cleaned |
| **TypeScript / JS** | `dependency-cruiser` + `.semgrep/` | Generate baseline with `--ignore-known`, reject unapproved baseline growth in CI, and tighten after cleanup PRs |
| **Multi-Language** | Diff-aware Semgrep rules with ADR-citing remediation messages | Enforce on changed files immediately while ratcheting repo-wide legacy count downward |
| **IaC / Containers** | `ansible-lint`, `yamllint`, `tflint`, `trivy config --exit-code 1`, `hadolint`, `squawk`, OPA/Conftest | Start with `.trellis/garden.yaml` (`maturity: mvp`), ban local `.tfstate`, and ratchet profiles (`basic` -> `safety` -> `production`) |

## Graduated Maturity Profiles (`.trellis/garden.yaml`)

Avoid disabling governance on quick one-off MVPs by matching rigor to lifecycle stage via `garden-init init --maturity <level>` and `garden-init audit --maturity <level>`:

| Profile | Setup Budget | Non-Negotiable Required Checks | Deferred Until Graduation |
| :--- | :--- | :--- | :--- |
| **`mvp`** | `< 10 min` | `AGENTS.md` `< 80` lines, stack-aware `.gitignore` (`.env`, `*.tfstate*`, `*.tfplan`), zero duplicate skills, human-executed live applies | CI workflows, full Layer 2 linters, ephemeral Molecule suites, remote state enforcement (`WARN` only) |
| **`maintained`** (default) | `~1–2 hrs` | All `mvp` checks + `constraints.md`, Layer 2 boundary/linter config, CI workflow, `.trellis/` dirs, zero local `.tfstate` | Toolchain pinning (`bin/hermit`, `uv.lock`, `.terraform.lock.hcl`), `feature-map.md` |
| **`critical`** | Full assurance | All `maintained` checks + pinned toolchain, `feature-map.md`, `.claude/settings.local.json` gitignored, isolated backups + restore proof | Enterprise platforms only if multi-team contention demands them |

> **State Backend Caveat:** Object stores without S3 Object Versioning (e.g., Cloudflare R2) work for `mvp` state or append-only SQLite WAL backups, but `maintained` and `critical` Terraform/OpenTofu state should use a versioned S3-compatible backend (`use_lockfile = true` with `s3:DeleteObject` scoped strictly to `*.tflock`) or scheduled immutable state snapshots.

## Sensor Hygiene Before Enabling Gates

1. Run the existing test suite twice consecutively; any non-deterministic test must be fixed or quarantined before entering automated merge gates.
2. Confirm test runs execute `> 0` assertions (guard against silent zero-test exit-0 runs).
3. Write `feature-map.md` entries from the user's perspective (routes, ARIA/role selectors, expected state, reset step)—omit internal file paths so runtime verification stays decoupled from refactors.
