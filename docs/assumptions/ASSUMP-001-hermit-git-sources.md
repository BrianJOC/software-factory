---
id: ASSUMP-001
type: assumption
status: active
depends_on: []
code_refs:
  - scripts/hermit-manifest/main.go
---
# ASSUMP-001: Hermit Git Sources Require `.git` Suffix Without `#branch` Fragments

- **Observed Against:** `hermit v0.50.0` (verified 2026-12-05 during `HND-2026-0002` live verification).
- **Empirical Claim:** `sources = [...]` in `bin/hermit.hcl` only accepts Git URIs ending literally with `.git` (cloning the repository's default branch) and rejects `#<branch>` fragments (e.g., `https://github.com/BrianJOC/software-factory.git#hermit-packages`) with `unsupported source`.
- **Consequence:** `software-factory.hcl` cannot be hosted on an orphan branch of `BrianJOC/software-factory`; it is hosted on the default `main` branch of the dedicated repository `https://github.com/BrianJOC/hermit-packages.git`.
- **Falsification Condition:** If a future supported Cash App Hermit release adds native support for `#<branch>` or subdirectory Git source URIs and we want to collapse `BrianJOC/hermit-packages` back into a branch, flip `status: invalidated` with `invalidated_by` referencing the verification PR or postmortem so downstream specs (`SPEC-2026-0002`) are reconciled.
