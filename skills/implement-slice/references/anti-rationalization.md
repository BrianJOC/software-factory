# Anti-Rationalization Table

Reject these recurring failure rationalizations before finalizing any implementation slice.

| Rationalization | Why It Fails | Required Action |
| :--- | :--- | :--- |
| *"This existing test was already flaky, so I skipped it."* | Flaky tests are broken sensors; adding skips violates Certance Gate G2 and hides real regressions. | Keep assertions intact; fix or report the flake explicitly without skip markers. |
| *"I noticed an unrelated bug in a shared utility, so I fixed it too."* | Violates Certance Gate G5 (`write_allowlist`), inflates diff size, and triggers merge-queue conflicts. | Revert the out-of-scope edit and log a separate `discovered-from` ticket. |
| *"I'll add a `nolint` / `nosemgrep` comment because this case is safe."* | Suppression comments bypass Layer 2 guardrails and spread as house style in future sessions. | Fix the underlying API or architectural boundary instead of suppressing the linter. |
| *"The implementation is obvious; I'll skip running the red-on-old test."* | Without observing failure first, a test can pass vacuously (`tests_passed=true` with zero assertions executed). | Run the test before code changes and record the failure output in the Evidence Packet. |
| *"A quick inline comment explains why this workaround is needed."* | Inline comments act as an excuse ledger that subsequent sessions copy as precedent. | Redesign the code or surface the constraint deterministically; delete excuse comments. |
| *"CI failed once; I'll tweak random lines until it turns green."* | Retry thrashing compounds unverified state and degrades code quality. | Pull the Andon cord after 2 failed attempts and isolate the exact root cause. |
