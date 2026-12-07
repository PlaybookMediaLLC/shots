# ADR-0013: New-Feature Verification Onboarding

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

A new critical feature, API route, billing capability, webhook handler, auth mechanism, or durable workflow is **incomplete** until it is integrated into the permanent protection system:
1. Assigned to a single canonical owner.
2. Registered in `verification/golden-paths.json` (new golden path or added to an existing path's `protectedFiles` / `entryPoints`).
3. Linked to existing or newly registered invariants in `verification/invariants.json`.
4. Covered by positive, negative, boundary, failure/recovery, and authorization tests (and formal spec if introducing a critical state machine).
5. Verified through `verification/change-impact.mjs` and `verification/validate-registry.mjs`.

## Why It Exists

Verification systems decay when they only protect code that existed on day one. Automatic detection of unregistered critical files keeps coverage monotonic as the product grows.

## What Violates It

- Adding a new route under `clients/apps/web/app/api/{v1,billing,webhooks}/`, a new auth/billing module, or a new Temporal publishing workflow without registering it in `verification/golden-paths.json`.

## Mechanical Enforcement

- `verification/validate-registry.mjs` scans critical source globs and fails CI if any critical implementation file is unregistered.

## Enforcement Tests

- `verification/test/registry.test.mjs` (verifies unregistered critical routes/modules cause validator failure).

## Authorized Change Process

Include the `verification/golden-paths.json` (and `invariants.json` / `spec-map.json` where applicable) update in the same PR as the new feature.
