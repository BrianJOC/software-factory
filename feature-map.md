# feature-map.md — Software Factory Verification Flows

| Feature ID | Entrypoint / Surface | Driver Kind | Verification Command | Artifact Output |
| :--- | :--- | :--- | :--- | :--- |
| `factory-validation` | `./bin/validate-factory --strict --check-recipes` & `assumption-node` graph gate | `cli-contract` | `make check` | stdout exit 0 |
| `verify-gate-suite` | `./bin/verify-gate {tier3,provenance,diff-integrity,blast-radius,decision-coverage,secret-guard,redact,plan-guard,assumption-graph}` | `cli-contract` | `./bin/go test -count=1 ./cmd/verify-gate/...` | JSON SHA-256 receipt |
| `garden-onboarding` | `./bin/garden-init {init,sync,audit,ratchet,promote}` (`--maturity mvp\|maintained\|critical`) | `cli-contract` | `./bin/garden-init audit --target . --json` | `.trellis/readiness-report.json` |
| `trellis-state-machine` | `./bin/trellis-run {start,status,next,complete-stage,approve,resume,verify-audit}` | `cli-contract` | `./bin/go test -count=1 ./cmd/trellis-run/...` | `.trellis/runs/<id>/phase-state.json` |
| `trellis-retro-loop` | `./bin/trellis-retro {capture,list,resolve,digest}` | `cli-contract` | `./bin/go test -count=1 ./cmd/trellis-retro/...` | `.trellis/tmp/retro-digest.json` |
