# Garden Readiness Checklist

- [ ] `garden-init audit --target .` passes all `required` checks for the repo's `.trellis/garden.yaml` maturity profile (`mvp`, `maintained`, or `critical`) (`status: READY`).
- [ ] Root `AGENTS.md` is strictly `< 80` lines (repo map + exact build/test commands only).
- [ ] `constraints.md` defines concrete layering rules, host/infra invariants, and banned anti-patterns (`maintained`/`critical`).
- [ ] At least one deterministic Layer 2 boundary or static/IaC linter runs in CI (using shrink-only `.trellis/baseline.json` for brownfield debt; 40-char SHA-pinned CI actions).
- [ ] `feature-map.md` documents user/ops-POV verification flows and read-only smoke probes (`maintained`/`critical`).
- [ ] `.trellis/{handoffs,tickets,verdicts,postmortems}` exist and `.gitignore` excludes secrets, agent local settings, and IaC state/plan files (`verify-gate secret-guard` clean).
- [ ] Canonical factory skills are pinned by 40-char SHA (`.trellis/factory-lock.json`) or installed via native plugin with zero duplicate skill directories.
