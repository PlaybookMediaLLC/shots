# Shots Engineering Quality & Verification Dashboard

Generated automatically by `verification/generate-dashboard.mjs` at `2026-12-07T00:32:30.898Z`.

## Measured Verification Posture

| Metric | Measured Value | Status |
| --- | --- | --- |
| Registered Golden Paths | 14 (14 fully layered) | PASS |
| Registered Business Invariants | 16 (16 with pos+neg tests) | PASS |
| Formal State-Machine Models Verified | 4/4 (975 states, 6460 transitions) | PASS |
| Defective Formal Controls Caught | 4/4 | PASS |
| Registered Incident Regressions | 13 | PASS |
| Architectural Violations | 0 | PASS |
| Verification & AGENTS.md Integrity Violations | 0 | PASS |
| Unregistered Critical Files | 0 | PASS |
| Change-Impact Analysis Benchmark Accuracy | 100% (5/5) | PASS |
| Mutation Score (Measured) | 16/16 (100.0%) | PASS |
| Tier 0 Verification Wall Clock | 592 ms | PASS |

## Measured Guarantees vs. Inferred Coverage vs. Unverified Limitations

### Measured Guarantees
- Tier 0 registry validation, ADR architectural enforcement, and AGENTS.md SHA-256 integrity
- Exhaustive BFS formal verification of 4 critical state machines + 4 defective counterexample controls
- Targeted mutation testing across 11 critical TS and Go modules
- Adversarial SSRF, path traversal, RBAC property, HMAC, PKCE, and schema injection tests
- Go -race concurrency checks on quota refunds, AuthorizationMemo, collab epochs, and Temporal signals
- Real-PostgreSQL migration idempotency, data preservation, CHECK/UNIQUE SQLSTATE enforcement, and behavioral conformance integration tests
- OpenAPI snapshot equality and CI oasdiff breaking-change gating
- Production Next.js bundle budgets and hot-path latency/ReDoS budgets

### Inferred Coverage
- Static TypeScript/Go dependency graph transitive impact selection (static imports + declared cross-language mirrors; dynamic reflection/runtime strings are not tracked automatically and rely on fail-closed shared-infra patterns)
- E2E browser coverage for 146 Playwright specs (executed in CI against production Docker images; local cloud run depends on full stack bring-up)

### Prioritized Open Risks & Explicit Limitations
- Full prioritized open risk inventory (RISK-14 through RISK-24) is maintained in docs/audits/golden-path-audit.md:
- RISK-14: OAuth-only users without credential accounts vs Go AuthorizeSensitive 2FA check, and admin identity:manage parity with Go RequireEnterpriseFeature.
- RISK-15: Subtractive Permission Groups enforced across all web routes via access.ts, but only 8 Go call sites call requireNotDenied directly.
- RISK-16: Stripe webhook sync emits empty featureOverrides and queries eventually-consistent subscriptions.search instead of stored externalCustomerId.
- RISK-17: Public Go MCP /oauth/register and /oauth/token endpoints lack per-IP rate limiting.
- RISK-18: ApproveLaunchSpec/ApproveLaunchPlan lock ordering (AB-BA deadlock risk) and cross-release spec target validation in ApplyLaunchRevision.
- RISK-19: 7 split scheduled_post cancellation paths diverge on CrossAccountQuote cleanup and EmitPublishGroupSummary.
- RISK-20: Real Temporal server integration tests (TestSchedulingThroughTemporal) require PUBLISHING_TEST_TEMPORAL_ADDRESS (run in social-gate, not go-checks).
- RISK-21: Full server/internal/product -race run is scoped in RACE_PACKAGES for CI wall-clock budgeting.
- RISK-22: SupportAccessGrant authorization in Go does not yet check granular scope or active workspace deletion.
- RISK-23: Outbound webhook /api/v1/webhooks* contracts are not yet exported into openapi.json/oasdiff.
- RISK-24: GitHub rulesets currently have require_code_owner_review=false and repository admins retain out-of-band ruleset bypass privileges.

## Golden Paths Without Formal TLA+ Models (Future Expansion Targets)

- `GP-01` (P0): Authentication, Sessions, 2FA & Global Session Revocation
- `GP-02` (P0): Workspace Administration, RBAC, Invitations, Membership & Permission Groups
- `GP-05` (P0): Product Surfaces, Releases & Release Qualification / Lineage
- `GP-08` (P0): Social OAuth Channel Connections, Token Refresh & Meta Revocation
- `GP-10` (P1): Release Automation Workflows (GitHub Intake & Durable DAG Execution)
- `GP-11` (P0): Public REST API (/api/v1), OpenAPI Contract Pipeline & Typed SDK
- `GP-13` (P1): Outbound Webhooks & Workspace Notifications
- `GP-14` (P0): Private Tenant Media (R2), Screenshot/Browser Capture, Collab & DB Migrations
