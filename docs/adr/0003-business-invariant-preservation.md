# ADR-0003: Business Invariant Preservation

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

Every system-wide business invariant is registered in `verification/invariants.json`, enforced at the strongest practical layer (PostgreSQL constraints and transactions, Go domain services, and Zod/API boundaries), and proven with **both positive and negative tests** that hold even when the browser UI is completely bypassed.

## Why It Exists

UI-only guards fail under direct API calls, MCP tool invocations, concurrent requests, webhooks, and background workers. Centralizing invariants prevents silent regressions across multi-entry workflows.

## What Violates It

- Adding or weakening a mutation path that violates a registered invariant (`INV-01` .. `INV-16`), such as writing negative credits, skipping tenant filters, allowing `UNKNOWN_DELIVERY` auto-retry, omitting billing `AuditLog` entries, or bypassing approval prerequisites.
- Removing an invariant or its negative test from `verification/invariants.json`.
- Enforcing a security or data-integrity invariant solely in React/UI code.

## Mechanical Enforcement

- `verification/validate-registry.mjs` verifies every invariant in `verification/invariants.json` has existing positive and negative test files and maps to registered golden paths.
- `verification/verify-integrity.mjs` blocks removal of registered invariants.
- Database constraints (`CHECK`, `UNIQUE`, foreign keys) in `server/platformmigrations/sql/`, verified by `server/platformmigrations/schema_conformance_test.go`.

## Enforcement Tests

- `verification/test/registry.test.mjs`
- `clients/apps/web/test/adversarial-security.test.ts`
- `server/internal/product/adversarial_security_test.go`
- `server/platformmigrations/schema_conformance_test.go`

## Authorized Change Process

Changing or retiring an invariant requires updating `verification/invariants.json`, its formal spec (if modeled), its positive/negative tests, and obtaining CODEOWNER review.
