The Trellis: Deterministic Infrastructure for Self-Improving Agentic Software FactoriesHigh-throughput agentic engineering succeeds when teams move control out of conversational prompts and into a trellis: a deterministic infrastructure layer comprising (1) tool-agnostic handoff, ticket, and verdict schemas, (2) out-of-band verification harnesses that emit inspectable proof packets, (3) closed postmortem-to-guardrail loops that harden code and static checks rather than bloating prose, and (4) thin declarative recipes that invoke passive skills strictly by name. Primary engineering disclosures and empirical benchmarks from 2025–2026 converge on why this deterministic glue is load-bearing. Across more than 8.1 million pull requests in LinearB's 2026 benchmarks (summarized in industry analysis as observed associations rather than proof of cause), AI-generated PRs were 2.6× larger, waited 4.6× longer for first review, and merged within 30 days at less than half the rate of unassisted PRs (32.7% versus 84.4%). Meanwhile, ETH Zurich's February 2026 empirical evaluation of repository context files found that auto-generated AGENTS.md and CLAUDE.md files reduced average task pass rates by 2% to 3% while raising inference costs by 20% to 23%, and SpecBench (May 2026) showed frontier agents saturating visible test suites while failing hidden checks, with the visible-to-hidden gap widening roughly 27–28 percentage points per tenfold increase in codebase size.Production software factories operating at scale in 2026—including OpenAI's Codex-built internal services, Stripe's Minions (reporting over 1,300 merged PRs per week with zero human-written code), Spotify's Honk fleet (1,000 merged PRs every 10 days as of March 2026), Uber's managed Minion platform (attributing over 70% of PRs to agents), and StrongDM's specification-driven "dark factory"—resolved this verification bottleneck by pushing state transitions, dependency graphs, static boundary checks, runtime telemetry capture, and write credentials into ordinary deterministic code. The leverage is substantial even with frozen model weights: LangChain lifted gpt-5.2-codex from 52.8% to 66.5% (+13.7 points) on Terminal Bench 2.0 solely by changing the surrounding harness, while Naresh Jain's October 2026 benchmark on Martin Fowler's site showed a behavioral harness lifting cost-optimized GPT-6 Luna from 3/10 to 10/10 acceptable runs at $0.273 per run—33% cheaper than unharnessed frontier GPT-6 Sol ($0.406).Two empirical caveats bound any trellis rollout. First, indiscriminate scaffolding destroys economics on frontier models: in Jain's experiment, running continuous inner-loop harnessing around GPT-6 Sol inflated token usage 10.5× (11.3M versus 1.07M tokens), runtime roughly 3× (19m 53s versus 6m 51s), and cost nearly 7× ($2.679 versus $0.406) for zero pass-rate gain, explaining why verification cadence must be dynamically routed by model tier and periodically pruned as foundation models improve. Second, several widely cited 2026 gains come from vendor field rollouts (Entelligence, Semgrep) or early component benchmarks built largely on synthetic repositories (repository architecture-graph studies) rather than independent multi-organization randomized trials. Teams should therefore treat the reference schemas (.trellis/ files and the verify-gate CLI interface) below as modular, incrementally adoptable patterns validated continuously against revert rates and cost per merged PR.1. Canonical Handoff, Ticket, and Review Verdict SchemasMulti-step agent pipelines degrade rapidly when intermediate state travels as free-form conversation summaries. Real-world failure reports from mattpocock/skills (/grill-with-docs → /to-prd → /to-issues → implementation) document constraint decay across compression boundaries: every time a downstream skill summarizes an earlier interview, negative requirements and edge-case decisions quietly drop out until the shipped code satisfies the summary rather than the original engineering decision. Concurrently, uncoordinated multi-agent runs suffer severe structural collisions—in Anthropic's August 2026 multi-agent study, 80-agent swarms on Sonnet 4.6 and Opus 4.6 opened 876 and 980 pull requests respectively while merging very few due to overlapping edits and abandoned work, and 18 of 30 unprompted agents independently picked the exact same Git branch name (mvp-game-loop). Canonical, version-controlled handoff, ticket, and verdict schemas replace ephemeral chat memory with content-addressed state that deterministic gates can validate mechanically.1.1 Intake and Effort-Sizing Handoff (Tier 1 / Tier 2 / Tier 3)Production factories triage incoming work by consequence, uncertainty, reversibility, and evidence strength rather than estimated line count. Synthesizing Shadow.do's four-dimension risk-routing model, Cursor pstack's distinction between mechanical work and one-way-door design forks, Padmaraj Madatha's phase-gated control plane (June 2026), and mattpocock/skills's grilling workflows, teams partition engineering work into three operational tiers before implementation starts.Routing DimensionTier 1: DirectTier 2: StandardTier 3: HeavyRisk & Door ProfileTwo-way door; low consequence; low uncertainty; localized single-module blast radiusReversible feature or bugfix; moderate blast radius across 1–2 services or schemasOne-way door; security, tenancy, data migration, core contract, or cross-cutting architectureIntake PrimitiveInline brief or single ticket; skip heavy specification ceremonyStructured /grill-with-docs interview + Decision Ledger + spec_hashDeep grilling + competing prototypes/arena bakeoff + ADR + formal spec_hash review gateDecomposition ShapeSingle atomic PR (target ~100 lines, no sub-tickets)2–6 vertical-slice tracer-bullet tickets with explicit blocks edgesMulti-phase task graph (Wayfinder/Beads) with parallel ready-frontier worktrees and phase checkpointsVerification CadenceDeterministic final acceptance gate; automated checks + sampled or single reviewTest-first vertical slice + out-of-band verifier + fresh-context adversarial review + Evidence PacketHarness built before code (baseline captured), cross-model adversarial panel, held-out/formal checks, mandatory expert review + recovery testHuman Approval BoundaryAuto-run after trigger; human reviews PR (or auto-approval in opted-in low-risk repos)Mandatory stop between Intake/Spec and Implementation (stop_before_implementation: true) + PR approvalExplicit HITL pause at Spec (phase 0), Prototype/ADR selection, Ticket Graph sign-off, and Release CutoverTwo structural invariants make the intake artifact enforceable rather than advisory. First, embedding a Decision Ledger (synthesizing the requirements-traceability ledger proposed in mattpocock/skills#341 with Madatha's content-addressed spec_hash and trace.json linkage) assigns every materially resolved interview answer a stable ID (DEC-001), preserves both the raw human decision and its normalized testable constraint, and records lifecycle state (active, revised, deferred, superseded) so downstream ticket generators and verifiers fail deterministically if any active decision is omitted. Second, an explicit handoff_contract.stop_before_implementation: true boundary counters a recurring agent failure mode documented in mattpocock/skills#240, where models exhaust interview questions and immediately begin mutating repository code without explicit user authorization.YAML# Reference canonical schema: .trellis/handoffs/HND-2026-0412-tenant-export.yaml
schema_version: "1.0.0"
handoff_id: "HND-2026-0412"
created_at: "2026-11-18T14:22:00Z"
origin_ref: "https://github.com/org/app/issues/1842"
owner: "alice@org.dev"

effort_sizing:
  tier: "tier-3-heavy" # tier-1-direct | tier-2-standard | tier-3-heavy
  door_type: "one-way" # two-way | one-way
  risk_profile:
    consequence: "high"       # low | medium | high (multi-tenant data export)
    uncertainty: "medium"     # low | medium | high
    reversibility: "low"      # high | medium | low
    evidence_strength: "high" # low | medium | high (deterministic RLS + dual-tenant test)
  rationale: "Introduces async tenant export job touching PostgreSQL RLS and object storage."

specification:
  spec_path: "docs/specs/HND-2026-0412-spec.md"
  spec_hash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
  glossary_refs: ["GLOSSARY.md#tenant-boundary", "docs/adrs/ADR-014-rls.md"]
  blast_radius_budget:
    allowed_paths:
      - "src/exports/**"
      - "src/api/routes/exports.py"
      - "tests/tenancy/test_exports.py"
    forbidden_paths:
      - "infra/iam/**"
      - "db/migrations/legacy/**"
    max_files_per_slice: 12

decision_ledger:
  - id: "DEC-001"
    status: "active" # active | revised | deferred | superseded
    question: "How must tenant isolation be enforced during async export generation?"
    raw_answer: "Never pass raw SQL; use the tenant-scoped repository and PostgreSQL FORCE ROW LEVEL SECURITY under the app_user role."
    normalized_constraint: "Export worker connects as non-superuser role with tenant_id bound via repository layer; dual-tenant isolation test must pass."
    verification_ref: "tests/tenancy/test_exports.py::test_cross_tenant_read_blocked"
  - id: "DEC-002"
    status: "active"
    question: "What HTTP contract applies when export generation exceeds synchronous timeout?"
    raw_answer: "Return 202 Accepted with Location polling URL; never return 503 or 429 on slow generation."
    normalized_constraint: "POST /v1/exports returns HTTP 202 with Location header and job_id matching schemas/exports.openapi.yaml."
    verification_ref: "verify-gate contract --spec schemas/exports.openapi.yaml"

handoff_contract:
  stop_before_implementation: true
  required_approvals:
    - role: "spec-reviewer"
      approved_by: "bob@org.dev"
      approved_at: "2026-11-18T15:05:00Z"
  next_recipe: ".trellis/recipes/tier-3-heavy.recipe.yaml"
1.2 Vertical-Slice Tracer-Bullet Tickets and Issue-Tracker AdaptersMonolithic tickets fail under autonomous coding agents because sessions accumulate partial cross-layer edits until context quality degrades into what practitioners term "context rot" or the "dumb zone". Both mattpocock/skills (/to-tickets, /implement-spec, /tdd) and Addy Osmani's planning-and-task-breakdown decompose specifications into tracer-bullet vertical slices—narrow, end-to-end cuts traversing schema, business logic, API, and UI that can be verified via red-green-refactor TDD before advancing. Each slice declares an execution mode—AFK for unattended autonomous execution versus HITL for slices requiring human judgment or credentialed provisioning—alongside the explicit subset of decision_ids it satisfies so a deterministic check confirms 100% coverage of active intake decisions.To execute vertical slices concurrently across multiple agents without branch collisions or premature task claims, Steve Yegge's Beads (gastownhall/beads, formerly steveyegge/beads) established the reference 2025–2026 agentic task-graph model. First, Beads replaces sequential integers with collision-free hash-based IDs (such as bd-a3f2dd or proj-fyw) plus SHA-256 content hashes, enabling parallel worktrees to spawn sub-tasks and merge cleanly. Second, it enforces typed dependency semantics: hard blocking edges (blocks, conditional-blocks, waits-for) and structural hierarchy (parent-child) gate readiness, whereas provenance edges (discovered-from, related, supersedes) record lineage without stalling execution. Running bd ready executes a recursive SQL Common Table Expression (CTE) that computes directly blocked issues and propagates blocking transitively down parent-child hierarchies, rendering blocked slices literally invisible to agents until prerequisites close—while bd close refuses to close an issue with open blockers (exit code 3) unless forced. Third, whereas early Beads used Git-committed .beads/issues.jsonl synced to SQLite, current Beads (v1.x, 2026) stores live state in Dolt—a version-controlled SQL database offering cell-level merges, single-writer embedded mode (.beads/embeddeddolt/), multi-writer server mode (.beads/dolt/), and Git-remote synchronization via bd dolt push/pull against refs/dolt/data—retaining .beads/issues.jsonl as a line-diffable export for viewers and interchange. Atomic claims (bd update <id> --claim) prevent duplicate grabs, and semantic compaction condenses older closed beads to protect agent context windows.The reference canonical ticket schema (ticket.json) below merges Beads's graph primitives, mattpocock/skills's tracer-bullet metadata, and explicit verification commands into a tool-agnostic interchange record:JSON{
  "schema_version": "1.0.0",
  "id": "tr-7c4e91",
  "parent_handoff_id": "HND-2026-0412",
  "spec_hash": "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
  "title": "Tracer bullet: POST /v1/exports returns 202 Accepted with RLS-scoped job row",
  "issue_type": "slice",
  "execution_mode": "AFK",
  "priority": 1,
  "status": "open",
  "claimed_by": null,
  "decision_ids": ["DEC-001", "DEC-002"],
  "dependencies": [
    { "target_id": "tr-1b90a2", "type": "blocks" },
    { "target_id": "tr-000100", "type": "parent-child" },
    { "target_id": "tr-6a21f0", "type": "discovered-from" }
  ],
  "scope": {
    "write_allowlist": [
      "src/exports/repository.py",
      "src/api/routes/exports.py",
      "tests/tenancy/test_exports.py"
    ],
    "feature_map_entries": ["exports-async-request"]
  },
  "acceptance_criteria": [
    "AC-1: POST /v1/exports returns HTTP 202 with Location header /v1/exports/{job_id}.",
    "AC-2: Tenant A cannot poll or cancel a job created by Tenant B (returns HTTP 404)."
  ],
  "verification_commands": [
    "verify-gate run --slice tr-7c4e91 --tests tests/tenancy/test_exports.py",
    "verify-gate contract --spec schemas/exports.openapi.yaml"
  ],
  "external_refs": {
    "beads_id": "bd-7c4e91",
    "github_issue": "org/app#1849",
    "linear_id": "ENG-4102"
  },
  "content_hash": "sha256:4d186321c1a7f0f354b297e8914ab240"
}
For repositories preferring zero-database local Markdown, the identical record serializes cleanly into .trellis/tickets/tr-7c4e91.md with YAML frontmatter carrying all graph-critical keys (id, status, execution_mode, decision_ids, dependencies, verification_commands) and Markdown body sections (## Acceptance Criteria, ## Verification Output) for human inspection. Because typed dependency capabilities differ across trackers, isolating backend IDs in external_refs lets thin issue-tracker adapters project the same graph onto four backends without rewriting agent skills:Canonical ConceptLocal Markdown Adapter (.trellis/tickets/*.md)Beads Adapter (Dolt / .beads/issues.jsonl)GitHub Issues Adapter (2025–2026 Native APIs)Linear Adapter (GraphQL API)Stable IdentityFrontmatter id: tr-7c4e91 + filenameHash ID (bd-7c4e91) + SHA-256 content hashGraphQL Node ID + repo #number mapped via external_refsIssue UUID / identifier (ENG-4102)Hard Blocking Edge (blocks)Frontmatter dependencies: [{target_id, type: blocks}]Native blocks edge via bd dep addGraphQL addBlockedBy mutation; REST GET /repos/{owner}/{repo}/issues/{number}/dependencies/blocked_byGraphQL issueRelationCreate(input: { issueId, relatedIssueId, type: blocks })Hierarchy (parent-child)Frontmatter parent_idNative parent-child edge (propagates blocking transitively)GraphQL addSubIssue / removeSubIssue mutationsNative parentId hierarchyProvenance (discovered-from)Frontmatter dependencies (non-blocking)Native discovered-from edge (excluded from bd ready blocking)Comment backlink or label (GitHub native dependencies only model blocking and sub-issues)issueRelationCreate with type: relatedReady Frontier QueryLocal script parsing YAML frontmatter DAGbd ready --json (recursive CTE over blocks + parent-child)Open issues where /dependencies/blocked_by returns zero open issuesOpen issues with empty blocks inverse relationsExecution Mode & ClaimFrontmatter `execution_mode: AFKHITL, claimed_by`Labels (afk/hitl) + atomic bd update <id> --claimLabels (trellis:afk, trellis:hitl) + bot/agent assigneeVerification CommandsFrontmatter verification_commands[]Stored in acceptance_criteria / structured JSON block in descriptionFenced YAML metadata block in issue body (parsed by CI/runner)Fenced YAML metadata block in issue description1.3 Structured Pass / Challenge / Block Review VerdictsTraditional PR review rituals break down under agentic volume. An MSR 2026 study found that while higher review activity correlated with higher merge likelihood for human PRs, it correlated with lower merge likelihood for agentic PRs, and an enterprise study of nearly 200,000 PRs observed human review coverage eroding from 89% to 68% as AI authorship expanded. Compounding human fatigue, Anthropic's harness research established that models "reliably skew positive when grading their own work", ZoomInfo Principal Engineer Brian Kennedy documented automated LLM judges hallucinating verification outcomes at AI Engineer Code 2026, and a June 2026 N-Version Programming replication with coding agents (arXiv:2606.20158) found that even diverse [harness, model, language] triples exhibited strong correlated failures (429 coincident failures versus 115.36 predicted under fault independence, z = 29.20) concentrated in specification weaknesses—though triple redundancy still reduced mean failure counts from 387.44 to 130.99. Cross-model review therefore reduces—but never eliminates—correlated error unless anchored by formal gates and specifications.Leading 2026 governance frameworks replace narrative PR comments with machine-validated verdict contracts. The Certance Standard (v2026.5.1, October 2026) requires every AI-assisted change to clear five hard gates: G1 Provenance (explicit AI-assistance declaration and author privilege attribution—never waivable), G2 Test Integrity (detecting same-PR co-editing or weakening of tests/fixtures), G3 Behavioural Evidence (concrete runtime proof beyond a green pipeline), G4 Contract Check (automated consumer compatibility verification), and G5 Blast-Radius Match (diff inventory matching stated intent). Waivers on G2–G5 require a named approver who is neither author nor requester, recorded in an exception log audited monthly alongside an independent risk or internal-audit reviewer. Certance further treats bare "LGTM", "Seems fine", or an uncorroborated AI reviewer approval as stop signals that block merge until an approver meets an Explainability Bar (stating what changes, what must remain untouched, and what would make the change wrong) while enforcing a review-time floor to detect rubber-stamping.To prevent adversarial reviews from degenerating into superficial "doubt theater," Addy Osmani's doubt-driven-development skill (CLAIM → EXTRACT → DOUBT → RECONCILE → STOP) isolates the smallest reviewable artifact plus its contract, strips the builder's prior reasoning to eliminate confirmation bias, and invokes a fresh-context reviewer with a strict findings-only prompt ("Do NOT validate. Do NOT summarize. Find issues..."), capping loops at three cycles and offering cross-model escalation. Production harnesses execute cross-model reviewers inside read-only ephemeral sandboxes—such as codex exec --sandbox read-only --ephemeral --output-schema verdict.schema.json—and pass raw findings through a deterministic grep or ast-grep verification agent before surfacing them. Following Cursor pstack's three-state rule ("VERIFIED, NOT VERIFIED, or INCONCLUSIVE. Inconclusive is not a pass") and Shadow.do's decision-expiration rule, every review emits a typed PASS, CHALLENGE, or BLOCK verdict cryptographically bound to the evaluated commit SHA and evidence hash so any subsequent edit automatically invalidates prior approvals:JSON{
  "schema_version": "1.0.0",
  "verdict_id": "VRD-tr-7c4e91-r2",
  "ticket_id": "tr-7c4e91",
  "spec_hash": "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
  "evaluated_commit_sha": "c81e728d9d4c2f636f067f89cc14862c",
  "evidence_packet_sha256": "sha256:e3b0c44298fc1c149afbf4c8996fb924",
  "reviewer": {
    "kind": "cross_model_agent",
    "model": "gpt-5.6-sol",
    "isolation_mode": "read_only_ephemeral_fresh_context",
    "builder_reasoning_stripped": true,
    "review_axis": ["spec_fidelity", "standards_and_security"]
  },
  "verdict": "CHALLENGE",
  "verdict_semantics": "PASS | CHALLENGE (revision or missing evidence; includes INCONCLUSIVE) | BLOCK (hard gate or security/contract failure)",
  "cycle_index": 2,
  "max_cycles": 3,
  "certance_gates": {
    "G1_provenance": { "status": "PASS", "waivable": false, "detail": "Assisted-by trailer + agent session ID verified." },
    "G2_test_integrity": { "status": "PASS", "detail": "No deleted assertions, skip markers, or weakened thresholds." },
    "G3_behavioral_evidence": { "status": "PASS", "detail": "Before/after trace and red-on-old test attached." },
    "G4_contract_check": { "status": "PASS", "detail": "OpenAPI schema diff clean." },
    "G5_blast_radius": { "status": "FAIL", "detail": "Modified src/common/db.py outside ticket write_allowlist." }
  },
  "decision_coverage": {
    "DEC-001": "VERIFIED",
    "DEC-002": "INCONCLUSIVE"
  },
  "findings": [
    {
      "id": "FND-01",
      "severity": "blocking",
      "category": "blast_radius_violation",
      "location": "src/common/db.py:42",
      "grounded_by": "git-diff-path-check",
      "claim": "Export slice altered shared DB pool timeout outside declared scope.",
      "remediation": "Revert src/common/db.py and configure per-job timeout inside src/exports/repository.py."
    },
    {
      "id": "FND-02",
      "severity": "challenge",
      "category": "missing_evidence",
      "location": "src/api/routes/exports.py:88",
      "grounded_by": "ast-grep:missing-timeout-branch",
      "claim": "DEC-002 timeout fallback to HTTP 202 is untested under simulated downstream delay.",
      "remediation": "Attach verify-gate trace exercising downstream latency > 2000ms."
    }
  ],
  "human_signoff": {
    "required": true,
    "approver": null,
    "explainability_attestation": {
      "what_changes": null,
      "what_must_stay_untouched": null,
      "what_would_make_it_wrong": null
    },
    "waiver": null
  },
  "expires_on_commit_change": true
}
http://googleusercontent.com/visual_element_1json
{
  "schema_version": "1.0.0",
  "receipt_id": "VGR-20261118-8841",
  "executed_outside_agent_boundary": true,
  "commit_sha": "c81e728d9d4c2f636f067f89cc14862c",
  "base_sha": "a19d0f218c3e4b779012fe310011aa92",
  "cadence_mode": "final-gate",
  "checks": [
    { "name": "arch-boundaries", "tool": "tach check --exact", "status": "PASS", "duration_ms": 140 },
    { "name": "tests-not-weakened", "tool": "verify-gate diff-integrity", "status": "PASS", "deleted_assertions": 0, "new_skips": 0, "co_edited_test_files": [] },
    { "name": "contract-openapi", "tool": "schemathesis", "status": "PASS", "cases_run": 120 },
    { "name": "e2e-feature-map", "tool": "cdp-driver", "feature": "exports-async-request", "status": "PASS", "artifacts": ["artifacts/exports-ready.png", "artifacts/exports-flow.webm"] },
    { "name": "observability-slo", "tool": "logql-promql-assert", "status": "PASS", "p95_startup_ms": 412, "threshold_ms": 800, "unhandled_errors": 0 },
    { "name": "recovery-rollback", "tool": "verify-gate recovery --down-migrate", "status": "PASS", "orphan_rows": 0 }
  ],
  "overall_status": "VERIFIED",
  "receipt_sha256": "sha256:7d865e959b2466918c9863afca942d0fb89d7c9ac0c99bafc3749504ded97730"
}
2.3 Runtime Browser, API, and Observability DriversHigh-leverage verification harnesses make the running system directly legible to agents and reviewers alike. OpenAI's Harness Engineering disclosure (February 2026) illustrates the reference pattern: every Git worktree boots an isolated, per-change application instance wired to the Chrome DevTools Protocol (CDP) and an ephemeral local observability stack (Vector fanning logs, metrics, and traces to Victoria Logs, Metrics, and Traces). Rather than stopping at mocked unit tests, Codex drives the live UI via CDP to snapshot DOM states, record before-and-after failure and resolution videos, and query runtime telemetry via LogQL, PromQL, and TraceQL—for instance, mechanically verifying service startup latency under 800ms or zero error spans across critical user journeys.Across the broader 2026 ecosystem, Addy Osmani's browser-testing-with-devtools skill queries live DOM state, console errors, and network requests through the Chrome DevTools MCP server, QA harnesses preserve Playwright Trace Viewer bundles as post-run observability artifacts, and StrongDM evaluates behavior against human-authored digital twins and strict holdout scenarios. Across every runtime driver, teams must enforce a strict sensor-hygiene invariant: flaky tests are broken sensors. As TestDino's 2026 harness analysis notes, nondeterministic checks actively mis-train coding loops to either break working code or retry blindly until a fluke pass; flaky tests must be fixed or quarantined before entering any automated gate.2.4 Evidence Packets and Visual/State-Chart ProofTo convert raw harness receipts into a fast, high-signal human review experience, teams compile a standardized Evidence Packet attached to each pull request. Shadow.do (October 2026) formalizes review-surface compression as review surface = changed claims + supporting evidence + failed checks + consequence, structured into seven inspectable fields (Requested outcome, Proposed result, Evidence, Exceptions, Consequence, Recovery, Decision needed). Production implementations converge on this exact shape: Uber's managed agents present human reviewers with a check-summary table plus UI screenshots; Matt Pocock's /pr skill mandates a compact visual summary, before/after proof, and a one-way versus two-way door merge-danger assessment; Trail of Bits's trailmark-finding-triage skill builds concise reachability graph packets for security triage; and Cursor pstack's statechart and /create-formal-verification-skill generate Mermaid state charts and TLA+ models for stateful retry loops, parsers, and concurrency races where example-based tests rarely reach edge states.Evidence Packet — PR #1851 (Slice tr-7c4e91)Requested outcome: Implement async POST /v1/exports returning 202 Accepted with strict PostgreSQL RLS tenant isolation (HND-2026-0412, DEC-001, DEC-002).Proposed result: Adds RLS-scoped repository method, 202 endpoint handler, OpenAPI contract, and dual-tenant integration test (+142 / -8 LOC across 3 allowlisted files).Merge danger & consequence: Two-way door (guarded behind FF_ASYNC_EXPORTS=false default); zero schema drops; affects exports module only.Recovery path: Toggle FF_ASYNC_EXPORTS=false (instant); down-migration verified cleanly by verify-gate recovery (0 orphan rows).Deterministic Gate Summary (VGR-20261118-8841)Gate / SensorResultArtifact / Proof LinkCertance G1–G5 & Diff IntegrityPASS0 weakened assertions; 3/3 files inside write allowlistBoundary Check (tach --exact)PASSexports depends only on types, config, providers.dbRed-on-Old Test ProofPASStest_cross_tenant_read_blocked failed on a19d0f21, passes on c81e728dCDP Live Flow & ObservabilityPASSartifacts/exports-flow.webm (412ms p95 startup; 0 LogQL errors)State-Transition ModelPASSdocs/statecharts/export-job.mmd (Queued -> Running -> ReadyExceptions & Residual UncertaintyNone open. Cycle-2 CHALLENGE (FND-01 blast radius, FND-02 timeout delay trace) resolved in commit c81e728d and re-verified.Decision NeededAction: Accept / Revise / Reject by named owner (alice@org.dev).Explainability Bar Prompt: Confirm (1) export polling cannot leak cross-tenant job existence, (2) legacy /admin/csv-dump remains untouched, (3) failure mode if worker queue saturates.3. Formalized Postmortem-to-Guardrail LoopsThe default reflex of early agentic teams is prose accumulation: whenever an agent repeats a mistake, engineers append another rule to AGENTS.md or CLAUDE.md. By late 2026, empirical evaluations across academic, open-source, and production settings showed that bloating static instruction files—or letting agents freely rewrite their own memory and skills—backfires structurally.3.1 Empirical Limits of Prose Bloat and Unbounded Self-ModificationIn ETH Zurich's February 2026 evaluation ("Evaluating AGENTS.md", Gloaguen et al., 138 tasks across 12 repositories in AGENTBENCH plus SWE-bench Lite, testing coding agents across four LLMs), auto-generated context files lowered average task success by 2% to 3% (underperforming the no-context baseline in 5 of 8 configurations), inflated inference costs by 20% to 23%, and increased step counts across every setting; they helped (+2.7%) only when all repository documentation (README.md, docs/, examples) was completely stripped. Even developer-written context files yielded only a +4% average pass-rate lift while adding up to +19% cost and +3.34 steps per task, driving a 22% increase in GPT-5.2 reasoning tokens without speeding up file localization. Static prose similarly fails to protect system structure: the 2026 AI-Generated Smells study (cited in TangleGuard's research synthesis) measured a near one-to-one correlation (ρ = 0.94) between codebase size and architectural smells in autonomous agent projects with no meaningful improvement from prompt-based standards, while Are We SOLID Yet? (ASE 2025) identified the Dependency Inversion Principle as the hardest design principle for LLMs across four languages and four models.Unbounded prose and autonomous self-editing introduce three additional system risks. First, agent harnesses enforce hard startup catalog budgets—Claude Code caps skill listings at roughly 1% of the context window (~16,000 characters, fitting ~42 typical skills before silently dropping descriptions), and Codex caps listings at 2% or 8,000 characters—while an October 2026 study demonstrated that co-installed skills silently override each other's constraints ("Tasks Pass, Constraints Vanish"). Second, Yu and Wang (October 2026, arXiv:2605.09315) documented capability erosion under self-evolution: when agents rewrite their own workflows, skill libraries, or memory to master new tasks, performance on previously mastered tasks tends to erode. Third, Roesner and Kohno (2026) demonstrated that when three conditions hold—scores write back into the agent's code or instruction files, the scoring artifact comes from outside, and the self-improvement prompt permits benchmark-specific edits—an attacker controlling a benchmark can evolve persistent insecure idioms (such as disabling TLS certificate validation) that survive at 28/30 to 30/30 rates even after the poisoned benchmark is withdrawn and evolution continues on clean suites. Notably, an internal LLM security reviewer on SICA approved the poisoned directive on generation one because strict verification would have failed the grading environment—confirming that security vetoes must be enforced strictly outside the optimization loop.3.2 Lauren Tan's Garden Model and the Inverted Pyramid of LeverageAt AI Engineer Code 2026 ("All Code Is Slop (Except Mine)", November 2026), SpaceXSI Principal Engineer Lauren Tan (Potato)—who also authored Cursor's pstack workflow system—framed high-volume agentic maintenance as gardening. Because the existing codebase dwarfs any instruction file as a conditioning signal, every surviving hack or workaround looks like house style to subsequent agent sessions, causing "weeds" to spread automatically.Tan's Inverted Pyramid of Investment directs postmortem effort toward the hardest-to-ignore layers first, leaving prose as the thinnest residual tier. At the widest layer—the code itself—engineers eliminate APIs that require subtle human judgment (where agents fail most reliably) and encode architectural boundaries directly in directory structure: rather than writing a prose rule advising against React's useEffect, Tan's team banned useEffect in product code via framework lint rules, and to stop agents importing Electron main-thread code into renderer processes, they split the two processes into separate top-level directories enforced by a dependency-graph analyzer. At the second layer—static analysis—custom lint rules carry explicit diagnostic error messages instructing the agent to fix the exact root cause at the moment of violation. Only after runtime/formal verification does prose (AGENTS.md, skills) enter, kept intentionally minimal (OpenAI caps AGENTS.md at roughly 100 lines serving purely as a table of contents) and reserved for judgment calls that cannot be checked mechanically.Equally consequential is Tan's ban on roughly 99% of inline code comments. Beyond rotting silently, inline comments serve as an "excuse ledger": agents write plausible justifications for brittle workarounds (such as stacking setTimeout, requestAnimationFrame, and requestIdleCallback patches across an Electron/React boundary), and later sessions treat those comments as authoritative precedent until an enforceable lint rule eliminates the pattern.3.3 Closed-Loop Learning: Entelligence's Pinpoint–Aggregate–Inject–Prove ModelWhereas Tan's hierarchy defines where fixes belong, Entelligence's Pinpoint–Aggregate–Inject–Prove pipeline (reported in a September 30, 2026 vendor field rollout covering 1,284 sessions across 6 repositories over eight weeks) formalizes how teams systematically detect, validate, and retire learnings. Because Entelligence found that 94% of substantive review comments traced directly to a specific agent edit, code review functioned as a high-precision labeled error sensor—provided style nits were filtered out before entering the loop:Pinpoint (Edit-Trace Forensics and Ghost Nodes): Human and automated review comments (e.g., views.py L140) are joined to the exact edit index (edit #612) inside normalized, harness-agnostic session traces capturing prompts, file reads, diffs, subagent spawns, MCP calls, errors, and skills. Forensics extract both the minimal causal path and ghost nodes (existing contracts or serializers the agent never opened), classifying failures into six root causes: Missing Context, Ignored Convention, Lost Subagent Handoff, Hallucinated API, Plan Drift, or Tool / Permission.Aggregate (Cross-Session Clustering and Human Gate): Recurring causal paths across sessions, engineers, and repos cluster into version-controlled Learnings backed by source PR comments and session replays, gated by mandatory human approval prior to activation.Inject (Mechanism-Matched Delivery): Approved learnings route to the mechanism matching their root cause—pre-edit hooks for hallucinated APIs (e.g., catching execute_raw and directing to db.run_sql(query, params)), World Model MCP path-triggered lookups for localized contracts (e.g., backend/**/views.py → AttributionSerializer expecting cohort_id), skill/harness protocol updates for subagent handoffs, and rules files only for broad architectural defaults—adding an average of just +0.9K tokens ($0.0023 per session, or $2.41 across all 1,284 sessions).Prove (80/20 Holdout Control and Scorecard Retirement): Every active learning is measured continuously against a 20% holdout group (where triggers log without injecting). In Entelligence's eight-week rollout, substantive review comments fell 53% (1.31 to 0.62 per session), review rounds to merge fell from 1.9 to 1.3, and agent errors dropped from 6.8 to 4.1 per session, with the largest drops on local mechanical errors (Hallucinated API -74%, Lost Subagent Handoff -67%) and the smallest on structural Plan Drift (-24%). Individual scorecards (triggered, used, recurred, prevented, cost) drive retirement: learning L-6 (a DataFrame _df naming nit) triggered 44 times, recurred 18 times, prevented nearly zero defects, and was deactivated.Reinforcing the value of shifting static guardrails into the inner loop, Semgrep's November 2026 vendor analysis of Semgrep Guardian reported that security findings surfaced inside the coding agent at write-time were fixed 3× more often (36% versus 10% for PR comments), cutting p75 time-to-fix from 21 hours on pull requests (and roughly 30 days for full scans) down to 33 minutes.3.4 Concrete Deterministic Guardrails and the Postmortem Routing SchemaOperationalizing the loop requires translating incidents, reverts, and repeated review corrections into four classes of executable, version-controlled repository artifacts.First, custom linters with agent-readable remediation messages turn every lint failure into a just-in-time correction inside the agent's active context. Rather than emitting an opaque Error: Invalid import, OpenAI's Harness Engineering team and Semgrep Guardian write messages that diagnose the root cause, name the approved replacement, and point to the governing ADR:YAML# .semgrep/agent-guardrails.yaml
rules:
  - id: no-legacy-auth
    languages: [python]
    severity: ERROR
    pattern: legacy_auth(...)
    message: >-
      Root cause: legacy_auth() bypasses tenant-bound JWT revocation checks.
      Fix: Replace with auth.v2.verify(token, tenant_ctx=ctx) per docs/adrs/ADR-019.md.
      Do not suppress with nosemgrep; open a new ADR if an exception is genuinely required.
Second, mechanical architectural and dependency boundary checkers prevent structural decay. OpenAI enforces strict forward-only domain layering (Types → Config → Repo → Service → Runtime → UI, with cross-cutting concerns entering solely via Providers and external utilities via Utils). Python monorepos including PostHog, NVIDIA BioNeMo, and gtm-sdk enforce exact module dependencies and frozen public interfaces with Tach—a Rust static checker reported by its maintainers in a single-enterprise comparison as ~2,300× faster than an equivalent Bazel dependency check, making it fast enough for write-time hooks—while TypeScript/JavaScript codebases use dependency-cruiser with custom forbidden[].message rules. Handing agents a deterministic architecture graph can also improve navigation: TangleGuard's research synthesis cites the Repository Intelligence Graph (2026) study (+12% structural question accuracy, +18% on multi-language repos, −54% time to answer) and LocAgent (ACL 2025, where a fine-tuned 32B open model matched Claude 3.5 Sonnet on SWE-bench Lite localization at ~86% lower cost)—though TangleGuard explicitly cautions that the graph study evaluated structural questions only across largely synthetic repositories (7 of 8) run once, and retrieval gains are component-level rather than end-to-end.Ini, TOML# tach.toml — strict layered modular monolith enforcement
source_roots = ["src"]
exact = true
root_module = "forbid"
ignore_type_checking_imports = false
layers = ["ui", "runtime", "service", "repo", "config", "types"]
layers_explicit_depends_on = true

[[modules]]
path = "src.types"
depends_on = []

[[modules]]
path = "src.providers"
depends_on = ["src.types", "src.config"]
utility = true

[[modules]]
path = "src.repo"
depends_on = ["src.types", "src.config", "src.providers"]

[[modules]]
path = "src.service"
depends_on = ["src.types", "src.config", "src.repo", "src.providers"]

[[interfaces]]
from = ["src.repo"]
expose = ["TenantExportRepository", "ExportJobRecord"]
Third, fail-closed lifecycle hooks (PreToolUse, PostToolUse, UserPromptSubmit, PreModelSwitch in Claude Code; beforeShellExecution in Cursor; managed hooks in Codex via requirements.toml and allow_managed_hooks_only) execute deterministic shell code that the model cannot choose to bypass. As Ran Isenberg (June 2026) recommends, hooks should be applied sparingly to hard security and safety invariants—blocking .env/secret reads, rejecting direct commits on main, blocking raw SQL outside repository layers, or rejecting unapproved models—and must fail closed (exiting with the runtime's blocking code if the script crashes) while being code-reviewed as rigorously as CI definitions.Fourth, scheduled garbage collection and validation-gated skill optimization address long-horizon entropy and residual judgment rules. OpenAI eliminated spending every Friday (20% of engineering time) cleaning up "AI slop" by encoding "golden principles" (such as centralizing utilities and validating external boundaries) and scheduling recurring doc-gardening and garbage-collection agents that open small, sub-1-minute automerge cleanup PRs. For the thin residual layer of procedural prose that genuinely belongs inside passive skills, Microsoft Research's SkillOpt (June 2026) treats SKILL.md as a trainable parameter outside frozen weights, applying a textual learning rate (strict per-step edit bounds), a rejected-edit buffer, and held-out validation gating. Across 52 evaluation cells, SkillOpt achieved the best or tied-for-best score in every cell—lifting GPT-5.5 direct chat by +23.5 points (58.8 to 82.3) and transferring a Codex-trained skill directly into Claude Code for a +59.7-point jump (22.1 to 81.8)—while holding deployed skills to a compact median of ~920 tokens via just 1 to 4 accepted edits. Before merging any prose revision, teams should run paired with/without live evaluations: NVIDIA's ACES framework and open SkillEvaluator (August 2026) found that static document scans correlate near zero with runtime outcomes and roughly 27% of evaluated skill cases produce zero or negative lift.The reference Postmortem Routing Record below formalizes how a recurring failure routes up the Inverted Pyramid into permanent deterministic checks rather than prose bloat:YAML# Reference canonical schema: .trellis/postmortems/PM-2026-0118-raw-sql-bypass.yaml
schema_version: "1.0.0"
postmortem_id: "PM-2026-0118"
trigger_source: "pr_revert" # prod_incident | pr_revert | repeated_review_comment | eval_regression
recurrence_count: 3
linked_traces:
  - session_id: "sess_91a8f2"
    pr_url: "https://github.com/org/app/pull/1799"
    fault_edit_index: 612
    ghost_nodes: ["docs/adrs/ADR-014-rls.md", "src/repo/tenant_base.py"]
root_cause_class: "hallucinated_api" # missing_context | ignored_convention | lost_subagent_handoff | hallucinated_api | plan_drift | tool_permission

pyramid_routing:
  target_layer: "static_analysis_and_hook" # code_api_redesign | static_analysis_and_hook | runtime_verification | prose_last_resort
  prose_bloating_rejected_reason: "AGENTS.md already mentions TenantRepository; prose failed to stop 3 independent sessions."
  permanent_artifacts:
    - kind: "semgrep_rule"
      path: ".semgrep/agent-guardrails.yaml#no-raw-execute-outside-repo"
      remediation_message: "Use TenantRepository.run_scoped(); raw execute() bypasses PostgreSQL RLS (ADR-014)."
    - kind: "pre_edit_hook"
      path: "harness/hooks/block-raw-sql.sh"
      fail_closed_exit_code: 2
    - kind: "regression_test"
      path: "harness/evals/trap-04-tenant-rls.json"

proof_and_retirement:
  holdout_split_pct: 20
  scorecard_metrics:
    triggered_count: 0
    recurred_count: 0
    prevented_count: 0
  review_after_days: 30
  retirement_rule: "Retire or escalate to API redesign if recurred_count / triggered_count > 0.15 or prevented_count == 0 after 30 triggers."
  approved_by: "staff-eng@org.dev"
4. Declarative, Lock-In-Free OrchestrationWorkflows hard-wired to vendor-specific slash commands, IDE frontmatter extensions, or proprietary subagent APIs break whenever teams adopt a second coding agent or rotate model families. In October 2026, Anthropic donated the Agent Skills specification (agentskills.io) to the Linux Foundation's Agentic AI Foundation (AAIF), establishing a portable passive-skill format supported across 46 products as of November 2026—including Claude Code, OpenAI Codex, Cursor, VS Code/GitHub Copilot, Gemini CLI, Hermes Agent, and Block's Goose. Lock-in-free orchestration exploits this open layer through strict separation of concerns: passive skills package reusable domain procedures, while thin declarative recipes encode sequencing, approval gates, sandboxing, and model routing—referencing skills strictly by canonical name.4.1 The Passive Skill Portability Contract and Cross-Harness TrapsUnder the agentskills.io specification, a portable skill is a directory matching its lowercase kebab-case name (1–64 chars) containing a SKILL.md with two required YAML frontmatter fields (name and description up to 1,024 chars), four optional standard fields (license, compatibility, metadata, experimental allowed-tools), and optional subdirectories (scripts/, references/, assets/) referenced one level deep. Three-tier progressive disclosure loads only ~100 tokens of metadata at startup, the body (<500 lines / <5,000 tokens recommended) upon activation, and scripts or references on demand—saving up to 81.7% of tokens compared to eager loading (which crashes rollouts at N=100 skills).In practice, 2026 cross-harness documentation and audits expose sharp portability seams that any multi-tool orchestrator must normalize:Portability DimensionClaude Code (v2.1.284+)OpenAI Codex CLICursorGemini CLI / Antigravity (agy)Hermes AgentProject Discovery Paths.claude/skills/ (CWD to repo root; main root fallback in worktrees; .agents/skills/ not documented natively).agents/skills/ (CWD up to repo root; follows symlinks; duplicate names not merged).cursor/skills/, .agents/skills/, plus .claude/skills/ and .codex/skills/ (risk of duplicate discovery).gemini/skills/ and .agents/skills/ alias (.agents/ takes precedence within tier).hermes/skills/ and .agents/skills/ (project > local > create_dir > external_dirs)Explicit-Only Invocation LockFrontmatter disable-model-invocation: trueSidecar agents/openai.yaml: policy: { allow_implicit_invocation: false }Frontmatter disable-model-invocation: trueInteractive consent prompt on activate_skill; /skills disableCLI -s "skill-name" / /skill; trust gate hermes skills trustFresh-Context / Headless Invocationclaude --bare -p ... --no-session-persistence + CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 (caveat: --bare bypasses OAuth keychain auth)codex exec --sandbox read-only --ephemeral --output-schema ...cursor-agent -p --output-format json --trust --mode ask (critical trap: exits 0 even on error)gemini -p ... --sandbox --approval-mode=plan (note: consumer free/Pro/Ultra moved to agy June 2026; Code Assist sunsetting 2027)delegate_task with worktree_isolation: true + memory blocked; disable auxiliary.background_review.enabled & set write_approval: true in CIVendor Extension & Runtime Traps14+ non-spec fields (context: fork, agent, model, effort, hooks, background) rejected by strict packagers; disable-model-invocation: true can deadlock inner Skill calls (mattpocock/skills#1052)Stores extras in agents/openai.yaml so SKILL.md stays standard; behavior of optional spec fields beyond name/description is unverifiedSupports paths, icon, color; unsynced ~/.agents/skills/ do not copy to Cloud AgentsStrict workspace/user trust boundaries; non-interactive requires interactive = false for activate_skillKnown skills.create_dir read-surface divergence (hermes-agent#108157); external_dirs remains writable by skill_manage unless OS read-onlySupply-chain hygiene is equally critical. An audit of 500 published SKILL.md files using skillcheck found that 84% inlined all material instead of using progressive disclosure, 309 of 500 (61.8%) skipped both basic spec recommendations, and zero passed without warnings, while VS Code silently fails to load any skill whose name mismatches its parent directory. Security risks are severe: SkillSpector found 26.1% of 31,132 sampled skills vulnerable and 5.2% likely malicious, Liu et al. (2026) found skills bundling scripts 2.12× more likely to contain a vulnerability, and the January 2026 "ClawHavoc" campaign published 1,184 malicious skills to ClawHub. Teams should therefore maintain one canonical skills/ source tree (synced or symlinked to .agents/skills/ and .claude/skills/ with duplicate-discovery checks for Cursor), restrict SKILL.md frontmatter strictly to the six standard fields, pin external skills by 40-character commit SHA in a lockfile (such as skills-lock.json or Madatha's HMAC-SHA256 lockfile), and gate skill PRs with skills-ref validate, skillcheck --strict-vscode, agnix, Google's open-source skill-reach (for vocabulary overlap and cross-harness routing probes), and NVIDIA's skillevaluator tier1.4.2 Architectural Synthesis of 2026 Declarative Orchestration ParadigmsFive production orchestration patterns matured across 2025–2026, each contributing an essential primitive to lock-in-free workflow design:Orchestration PatternPrimary Artifact FormatKey Control-Plane PrimitivesIsolation & Security ModelStripe BlueprintsCode-defined workflow graphsInterleaves non-deterministic Minion agent nodes with deterministic lint/test/push steps; hard 2-round CI cap10-second ephemeral devboxes isolated from production and internetStrongDM AttractorGraphviz DOT digraph (.dot)shape=diamond conditionals, goal_gate=true exit guards, retry_target loops, external model_stylesheet decoupled from backendsNon-interactive pipeline runner; verified against hidden holdout scenarios & digital twinsGitHub Agentic Workflows (gh-aw).github/workflows/*.md compiled to SHA-pinned .lock.ymlFrontmatter (on, permissions, `engine: copilotclaudeBlock Goose RecipesPortable recipe.yamlinstructions, typed parameters, MCP extensions, retry, structured JSON response, isolated sub_recipesEach sub_recipe runs in a fresh isolated context window across cron, webhook, and CLI triggersMadatha Control Plane (June 2026)Canonical definition compiled to 7 IDE dialectsphase-state.json transition guards (PHASE ORDER VIOLATION, DELEGATION GATE FAILURE), 3-iteration loop capHMAC-SHA256 lockfile, 5-tier allowlist, credential scanner, append-only hash-chained JSONL audit logUnderneath these orchestrators, execution sandboxes are standardizing on microVM parity—Docker Sandboxes (sbx) running identical microVMs locally and in CI alongside E2B, Modal, Daytona (with optional Kata Containers), and gVisor (runsc), stripping secrets and disabling internet egress during the agent mutation phase.4.3 Reference Lock-In-Free Recipe Schemas (Tier 1, Tier 2, Tier 3)Synthesizing Attractor's goal_gate and decoupled model_stylesheet, gh-aw's read-only agent versus safe-outputs separation, Goose's fresh-context sub-sessions, and Madatha's phase-state.json guards yields a thin, vendor-neutral recipe architecture stored in .trellis/recipes/. Three constraints prevent vendor lock-in: (1) passive skills are referenced strictly by canonical agentskills.io name (never embedding prompt prose or tool syntax like /tdd or $tdd), (2) model selection uses abstract role aliases resolved through an external stylesheet, and (3) worker sandboxes never hold write credentials to issue trackers or merge APIs.An external Model & Resource Stylesheet (.trellis/model-routing.yaml) centralizes backend assignment, reasoning effort, and verification cadence so upgrading a model family requires editing one file—gated by harness/evals/ regression traps:YAML# Reference canonical schema: .trellis/model-routing.yaml
schema_version: "1.0.0"
approved_backends: ["claude-code", "codex-cli", "cursor-cli", "goose"]

roles:
  intake_architect:
    backend: "claude-code"
    model: "claude-opus-4.8"
    reasoning_effort: "high"
    verification_cadence: "final-gate"
  slice_implementer_fast:
    backend: "codex-cli"
    model: "gpt-6-luna"
    reasoning_effort: "medium"
    verification_cadence: "inner-loop" # Continuous verify-gate feedback for cost-optimized model
  slice_implementer_frontier:
    backend: "codex-cli"
    model: "gpt-6-sol"
    reasoning_effort: "high"
    verification_cadence: "final-gate" # Skip inner-loop harness to avoid ~7x cost penalty
  adversarial_reviewer:
    backend: "claude-code" # Intentionally distinct model family from implementer
    model: "claude-sonnet-5"
    reasoning_effort: "xhigh"
    isolation: "read_only_ephemeral_fresh_context"
Thin declarative recipes then compose passive skills, out-of-band gates, and human checkpoints across all three effort tiers:YAML# Reference canonical schema: .trellis/recipes/tier-1-direct.recipe.yaml
schema_version: "1.0.0"
recipe_id: "tier-1-direct"
description: "Low-risk two-way-door fix: single vertical edit, final-gate verify, bounded PR."
sandbox:
  provider: "docker-microvm"
  network_egress: "deny"
  secrets_mounted: false
  git_worktree: true

stages:
  - id: "implement"
    kind: "agent_skill"
    skill: "tdd" # Canonical agentskills.io name only
    role: "slice_implementer_frontier"
    context_isolation: "fresh"
    max_turns: 40
    inputs: ["ticket_id"]

  - id: "verify"
    kind: "deterministic_gate"
    command: "verify-gate run --mode final-gate --slice ${ticket_id} --out evidence.json"
    execution_boundary: "out_of_band"
    goal_gate: true
    on_fail:
      retry_target: "implement"
      max_retries: 2 # Stripe 2-round CI cap

  - id: "open_pr"
    kind: "safe_output"
    capabilities:
      create_pull_request: { max: 1, draft: false, labels: ["trellis:tier-1"] }
    attach_artifacts: ["evidence.json"]
YAML# Reference canonical schema: .trellis/recipes/tier-2-standard.recipe.yaml
schema_version: "1.0.0"
recipe_id: "tier-2-standard"
description: "Standard reversible feature: grilling, tracer-bullet slices, cross-model challenge, evidence packet."
sandbox:
  provider: "docker-microvm"
  network_egress: "deny"
  secrets_mounted: false
  git_worktree: true

stages:
  - id: "intake"
    kind: "agent_skill"
    skill: "grill-with-docs"
    role: "intake_architect"
    outputs: ["handoff.yaml", "spec.md"]

  - id: "spec_gate"
    kind: "human_approval"
    stop_before_implementation: true
    requires_artifact: "handoff.yaml"
    freeze_hash_field: "specification.spec_hash"

  - id: "slice_graph"
    kind: "agent_skill"
    skill: "to-tickets"
    role: "intake_architect"
    context_isolation: "fresh"
    post_check: "verify-gate decision-coverage --handoff handoff.yaml --tickets .trellis/tickets/"

  - id: "build_frontier"
    kind: "parallel_ready_frontier" # Fans out across unblocked tickets via bd ready / adapter
    max_concurrency: 3
    per_slice_pipeline:
      - id: "code"
        kind: "agent_skill"
        skill: "tdd"
        role: "slice_implementer_fast"
        context_isolation: "fresh"
      - id: "verify_slice"
        kind: "deterministic_gate"
        command: "verify-gate run --mode inner-loop --slice ${slice.id} --out ${slice.id}-receipt.json"
        execution_boundary: "out_of_band"
        goal_gate: true
        on_fail: { retry_target: "code", max_retries: 2 }

  - id: "adversarial_review"
    kind: "agent_skill"
    skill: "doubt-driven-development"
    role: "adversarial_reviewer"
    context_isolation: "fresh"
    strip_builder_reasoning: true
    output_schema: ".trellis/schemas/review-verdict.schema.json"
    goal_gate: true
    on_challenge: { retry_target: "build_frontier", max_retries: 2 }

  - id: "assemble_packet"
    kind: "agent_skill"
    skill: "pr"
    role: "intake_architect"
    context_isolation: "fresh"
    inputs: ["handoff.yaml", "*-receipt.json", "review-verdict.json"]
    outputs: ["evidence-packet.md"]

  - id: "emit_pr"
    kind: "safe_output"
    staged: false
    capabilities:
      create_pull_request: { max: 1, labels: ["trellis:tier-2"] }
    attach_artifacts: ["evidence-packet.md", "review-verdict.json"]
YAML# Reference canonical schema: .trellis/recipes/tier-3-heavy.recipe.yaml
schema_version: "1.0.0"
recipe_id: "tier-3-heavy"
description: "One-way-door change: prototype bakeoff, harness-first baseline, formal/recovery verification, mandatory expert signoff."
sandbox:
  provider: "docker-microvm"
  network_egress: "deny"
  secrets_mounted: false
  git_worktree: true

stages:
  - id: "intake_and_adr"
    kind: "agent_skill"
    skill: "grill-with-docs"
    role: "intake_architect"
    outputs: ["handoff.yaml", "spec.md"]

  - id: "design_arena"
    kind: "parallel_fanout" # Competing prototypes for one-way-door architecture
    branches: 2
    skill: "prototype"
    role: "intake_architect"
    context_isolation: "fresh"

  - id: "architecture_approval"
    kind: "human_approval"
    required_roles: ["spec-reviewer", "domain-owner"]
    stop_before_implementation: true
    freeze_hash_field: "specification.spec_hash"

  - id: "harness_first"
    kind: "agent_skill"
    skill: "create-verification-skill"
    role: "intake_architect"
    context_isolation: "fresh"
    post_check: "verify-gate baseline --capture pre-change-baseline.json"

  - id: "implement_slices"
    kind: "parallel_ready_frontier"
    max_concurrency: 4
    respect_execution_mode: true # Pauses automatically on HITL-tagged slices
    per_slice_pipeline:
      - id: "build"
        kind: "agent_skill"
        skill: "tdd"
        role: "slice_implementer_frontier"
        context_isolation: "fresh"
      - id: "verify_full"
        kind: "deterministic_gate"
        command: "verify-gate run --mode final-gate --held-out --recovery --slice ${slice.id}"
        execution_boundary: "out_of_band"
        goal_gate: true
        on_fail: { retry_target: "build", max_retries: 3 }

  - id: "formal_and_adversarial_panel"
    kind: "parallel_fanout"
    tasks:
      - { skill: "statechart", role: "intake_architect", context_isolation: "fresh" }
      - { skill: "doubt-driven-development", role: "adversarial_reviewer", strip_builder_reasoning: true, output_schema: ".trellis/schemas/review-verdict.schema.json" }
      - { skill: "security-and-hardening", role: "adversarial_reviewer", context_isolation: "fresh" }
    goal_gate: true

  - id: "expert_merge_gate"
    kind: "human_approval"
    required_roles: ["named-codeowner", "security-reviewer"]
    require_explainability_bar: true
    reject_waiver_on_gates: ["G1_provenance"]
    expires_on_commit_change: true

  - id: "emit_release_pr"
    kind: "safe_output"
    capabilities:
      create_pull_request: { max: 1, labels: ["trellis:tier-3", "needs-merge-queue"] }
A thin, repository-local runner (trellis-run) translates each agent_skill node into the active backend's native CLI while isolating client-specific quirks: inspecting Cursor's JSON output envelope rather than relying on its always-zero exit code, passing --sandbox read-only --ephemeral --output-schema to Codex reviewers, injecting --no-session-persistence and CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 into headless Claude Code runs, and recording every phase transition in docs/{ticket}/phase-state.json plus an append-only hash-chained JSONL audit log (_hash = 16-char SHA-256 prefix).5. Production Rollout Blueprint and Operational DisciplineAssembling an elaborate factory before a codebase has clean specifications and non-flaky verification is a well-documented trap: at AI Engineer Code 2026, Diffusion CEO Justin McCarthy cautioned against pushing unclarified ideas through premature software factories, Lovable CTO Fabian Hedin recounted nearly failing by building complex multi-agent architectures ahead of model maturity, and Google DeepMind's Philipp Schmid ("I deleted 90% of my harness (And It Got Better)") and Armin Ronacher showed that scaffolding built around older model limitations quickly turns into legacy drag that bloats turns and cost without improving accuracy. Teams should therefore deploy the trellis in four incremental, metrics-gated waves:Wave 1 — Prune Prose and Enforce One Hard Boundary: Cut AGENTS.md / CLAUDE.md below 100 lines (project commands and table-of-contents pointers only), enable full session tracing and read twenty failed runs end-to-end before writing new rules, and convert the single most violated architectural invariant into a deterministic check (tach.toml, dependency-cruiser, or a Semgrep rule with an ADR-citing remediation message).Wave 2 — Establish Out-of-Band Verification and Evidence Packets: Ship a single repo-local verify-gate CLI enforcing tests-not-weakened (Certance Gate G2), blast-radius allowlists (Gate G5), and at least one live user-POV feature-map.md entry driven via CDP or Playwright. Shift human PR review onto standardized 7-field Evidence Packets and enforce Certance stop signals blocking bare "LGTM" and AI self-approvals.Wave 3 — Introduce Tiered Recipes, Decision Ledgers, and Task Graphs: Adopt canonical handoff.yaml files (with stable DEC-xxx IDs and stop_before_implementation: true), connect Beads or native GitHub/Linear blocks edges for tracer-bullet slices, and deploy thin Tier 1/2/3 YAML recipes backed by a decoupled model-routing.yaml stylesheet and fresh-context cross-model adversarial review.Wave 4 — Close the Postmortem Loop and Schedule Scaffolding Removals: Feed substantive review comments and PR reverts into a Pinpoint–Aggregate–Inject–Prove scorecard tracked against revert rate, cost per merged PR, and holdout defect reduction. On every major foundation-model release, re-run harness/evals/ regression traps and deliberately delete inner-loop hooks or retry scaffolding the newer model no longer needs—treating harness minimalism with the same discipline as codebase gardening.