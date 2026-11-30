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

## Sensor Hygiene Before Enabling Gates

1. Run the existing test suite twice consecutively; any non-deterministic test must be fixed or quarantined before entering automated merge gates.
2. Confirm test runs execute `> 0` assertions (guard against silent zero-test exit-0 runs).
3. Write `feature-map.md` entries from the user's perspective (routes, ARIA/role selectors, expected state, reset step)—omit internal file paths so runtime verification stays decoupled from refactors.
