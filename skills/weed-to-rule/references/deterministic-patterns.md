# Deterministic Guardrail Patterns

## Remediation-Bearing Diagnostic Format

Every custom static check or architectural test must emit three fields in its failure output:
1. **Violated invariant:** Exact rule or layer boundary broken.
2. **Approved fix:** Concrete replacement API, directory, or pattern.
3. **Reference pointer:** Governing file or ADR anchor (e.g., `constraints.md#1-go-package-layering`).

## Stack-Matched Mechanisms

| Stack / Invariant | Preferred Deterministic Check |
| :--- | :--- |
| **Go package layering** | `go/parser` import-boundary test (`internal/arch_test.go`) |
| **Python module boundaries** | `tach.toml` (`tach check --exact`) |
| **TypeScript / JS boundaries** | `dependency-cruiser` with custom `forbidden[].message` |
| **Forbidden API / unsafe pattern** | Custom Semgrep or `ast-grep` rule with `severity: ERROR` |
| **Secret / dangerous shell guard** | Fail-closed pre-tool hook trapping all errors to blocking exit code |

## Paired Regression Proof

Every graduated rule ships with:
- **Negative fixture:** Reproduces the exact historical mistake and asserts the rule catches it.
- **Positive fixture:** Exercises the approved replacement and asserts zero findings.
