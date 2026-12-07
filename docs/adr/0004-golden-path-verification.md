# ADR-0004: Golden Path Registration and Tiered Verification

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

Every commercially critical user journey is registered in `verification/golden-paths.json` with its canonical owner, protected files, transitive dependencies, DB models, invariants, formal specs, and verification suites. Changes are mapped to affected golden paths and verification tiers (Tier 0–5) by `verification/change-impact.mjs`, which **fails closed** when impact is ambiguous while keeping unrelated prose changes fast.

## Why It Exists

Without a canonical registry and dependency-aware impact engine, changes to shared modules silently skip verification or force contributors to wait on irrelevant expensive suites.

## What Violates It

- Adding a critical API route, billing endpoint, webhook handler, auth module, or Temporal publishing workflow without registering it in `verification/golden-paths.json`.
- Referencing nonexistent files, tests, ADRs, or specs in `verification/golden-paths.json`.
- Narrowing CI selection on uncertain diffs instead of failing closed to broader verification.

## Mechanical Enforcement

- `verification/validate-registry.mjs` validates all references, detects unregistered critical paths, and verifies every P0/P1 golden path has required test layers.
- `verification/change-impact.mjs` computes direct + transitive impact across TypeScript and Go dependency graphs.
- `.github/workflows/ci.yml` (`golden-path-verification` + `plan` + `validate`) and `dev/e2e-plan.mjs`.

## Enforcement Tests

- `verification/test/registry.test.mjs`
- `verification/test/change-impact.test.mjs`
- `clients/apps/web/test/e2e-plan.test.ts`

## Authorized Change Process

Register new golden paths or update protected files in `verification/golden-paths.json` in the PR introducing the change; run `node verification/validate-registry.mjs` and `node verification/change-impact.mjs`.
