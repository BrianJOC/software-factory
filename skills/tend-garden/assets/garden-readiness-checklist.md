# Garden Readiness Checklist

- [ ] `garden-init audit --target .` passes all `required` checks (`status: READY`).
- [ ] Root `AGENTS.md` is strictly `< 80` lines (repo map + exact build/test commands only).
- [ ] `constraints.md` defines concrete layering rules and banned anti-patterns.
- [ ] At least one deterministic Layer 2 boundary or static check runs in CI (using shrink-only `.trellis/baseline.json` for brownfield debt).
- [ ] `feature-map.md` documents at least one user-POV verification flow.
- [ ] `.trellis/{handoffs,tickets,verdicts,postmortems}` exist and `.gitignore` excludes secrets and local state.
- [ ] Canonical factory skills are pinned by 40-char SHA (`.trellis/factory-lock.json`) or installed via native plugin with zero duplicate skill directories.
