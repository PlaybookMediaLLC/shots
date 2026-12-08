# Architectural Decision Records (ADRs)

These ADRs define the non-negotiable architectural laws of Shots (`PlaybookMediaLLC/shots`). Every mechanically verifiable law is backed by executable enforcement in `verification/`, `clients/apps/web/test/`, `server/`, and `.github/workflows/ci.yml`.

## Index

| ADR | Law | Mechanical Enforcement |
| --- | --- | --- |
| [ADR-0001](0001-one-canonical-owner.md) | One Canonical Owner per Business Capability | `verification/enforce-architecture.mjs`, `verification/validate-registry.mjs` |
| [ADR-0002](0002-explicit-architectural-boundaries.md) | Explicit Architectural Boundaries | `web-database-boundary.test.ts`, `api-platform-boundary.test.ts`, `editor-package-boundary.test.ts`, `verification/enforce-architecture.mjs` |
| [ADR-0003](0003-business-invariant-preservation.md) | Business Invariant Preservation | `verification/invariants.json`, `verification/validate-registry.mjs`, DB constraints & negative tests |
| [ADR-0004](0004-golden-path-verification.md) | Golden Path Registration & Tiered Verification | `verification/golden-paths.json`, `verification/change-impact.mjs`, `dev/e2e-plan.mjs` |
| [ADR-0005](0005-specification-to-implementation-conformance.md) | Formal Specification-to-Implementation Conformance | `verification/specs/`, `verification/formal/model-checker.mjs`, `verification/spec-map.json`, conformance tests |
| [ADR-0006](0006-database-and-migration-integrity.md) | Database & Migration Integrity | `server/platformmigrations/migrations_test.go`, `schema_conformance_test.go`, `server/internal/httpapi/guardrails_test.go` |
| [ADR-0007](0007-authorization-at-trusted-boundaries.md) | Authorization at Trusted Boundaries | `web/lib/auth/access.ts`, `server/internal/httpapi/guardrails_test.go`, `make tenant-isolation`, adversarial security tests |
| [ADR-0008](0008-idempotency-and-concurrency.md) | Idempotency, Concurrency & No-Retry Provider Mutations | `server/Makefile` (`make race`), `temporalpublishing` tests, `ScheduledPostLifecycle.tla`, concurrency tests |
| [ADR-0009](0009-backward-compatibility-and-contracts.md) | Backward Compatibility & Public API Contracts | `openapi-contracts.test.ts`, CI `oasdiff`, Temporal replay tests |
| [ADR-0010](0010-mandatory-incident-regression-loop.md) | Mandatory Incident Regression Loop | `verification/incident-regressions.json`, `verification/validate-registry.mjs` |
| [ADR-0011](0011-verification-integrity-protection.md) | Verification Infrastructure & `AGENTS.md` Integrity | `verification/verify-integrity.mjs`, `ci-gates.test.ts`, `.github/CODEOWNERS` |
| [ADR-0012](0012-safe-dependency-and-ssrf-management.md) | Safe Dependency, Secret & SSRF Management | `dev/secret-scan.mjs`, `vibe-guardrails.test.ts`, `server/Makefile` (`go.mod` diff check), canonical SSRF enforcement |
| [ADR-0013](0013-new-feature-verification-onboarding.md) | New-Feature Verification Onboarding | `verification/validate-registry.mjs` (unregistered critical path detection) |

## Amendment Process

An ADR law may only be amended through a dedicated pull request that:
1. Updates the ADR document with explicit rationale, blast radius, and migration steps.
2. Updates the corresponding mechanical enforcement rule and its positive/negative tests in the same change.
3. Obtains explicit CODEOWNER review on `docs/adr/` and `verification/`.
4. Never silently weakens or disables a verification gate to make an unrelated feature PR pass.
