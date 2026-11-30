# feature-map.md — Shared Runtime Verification Vocabulary

Map each user-visible feature ID referenced by tickets (`scope.feature_map_entries`) to a concrete runtime check.

| Feature ID | Entrypoint / Route | Driver Kind | Verification Command | Artifact Output |
| :--- | :--- | :--- | :--- | :--- |
| `example-health-check` | `GET /healthz` | `api-contract` | `<repo-test-cmd>` | `artifacts/healthz.json` |
| `example-core-flow` | `/app/main` | `browser-e2e` | `<repo-e2e-cmd>` | `artifacts/core-flow.zip` |
