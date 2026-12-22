# Verification and review in an installed repository

A garden is an application repository using the installed factory tools. Its own source tree may contain no factory schemas. A run must enforce the same declared checks there as in the factory repository. A successful process exit can mean the runner is waiting. Check the stage, next action and evidence before relying on completion.

## Acceptance contract

| Decision | Observable result | Regression |
| --- | --- | --- |
| DEC-001 | The installed tools validate tickets and handoffs against canonical schemas. A valid garden reaches the three review requests. A missing required field, unusable explicit root or invalid factory contract stops verification. | TestGardenInstalled |
| DEC-002 | Tier 1 checks provenance, integrity and scope. Tier 2 and infrastructure additionally verify contract coverage and require behavioral evidence. Infrastructure also requires the secret scan and preserves apply approval. Missing evidence never passes. | TestGardenRecipes |
| DEC-003 | A handoff can isolate its own ticket set without accepting stale members. Prepared infrastructure specs follow the same matching and approval rules as Tier 3. Checkout diagnostics explain the reason for stopping. | TestGardenPlanning |
| DEC-004 | An explicit request for a clean descendant commit on the linked PR can start verification again. The runner retains PR identity and audit history, discards prior proof for completion and obtains current verdicts. A change without the request still stops the run. | TestGardenFeedback |
| DEC-005 | A ready, clean PR for the reviewed revision needs successful CI and no requested changes. Select reviewers from trusted base policy. A new commit needs new approvals. | TestGardenPolicy |

## Architecture decision

Use canonical contracts distributed with the tools. Continue checking explicit contract roots and actual factory targets. Local custom contracts may add requirements. A garden should never need a copy of the factory to run a standard recipe.

Keep the current requirement for two designated human reviewers when no policy is configured. Read explicit policy from the trusted base of the PR so a candidate cannot weaken its own review. Solo requires recorded owner approval of the exact commit. Single reviewer requires one eligible human other than the author. Multi-role requires two distinct eligible people covering both roles. Every mode keeps the council, CI, checkout and PR requirements. A repository setting cannot authorize deployment.

A feedback commit does not inherit old evidence. Use an explicit transition tied to the same PR instead of treating all checkout changes as a request to restart. Preserve prior evidence for inspection. Reject unknown identities, invalid policy, missing prerequisites or conflicting state. No automatic merging, production changes or publishing of internal reports.

## Upgrade and recovery

Install the matching runner, gates and recipes together. Preserve local work and run history. Roll back to matching tools and recipes as a set and start a clean run from an approved revision. Never import a success claim from a newer state format. A repository owner must separately approve any change in the number of required reviewers.
