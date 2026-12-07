# ADR-0001: One Canonical Owner per Business Capability

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

Every business capability, security predicate, state transition table, role/permission enumeration, API contract, and validation primitive has exactly **one canonical owner** (listed in `AGENTS.md#owners` and `verification/golden-paths.json`). Callers must import or invoke the canonical owner; cross-language mirrors (TypeScript ↔ Go) must be backed by an automated parity test.

## Why It Exists

During the 2026-12-06 codebase audit, duplicate implementations caused concrete security and correctness defects:
- Duplicate IPv4/IPv6 SSRF checkers in `screenshot-service.ts` and `drain-schema.ts` missed hex IPv4-mapped IPv6 (`::ffff:7f00:1`) and bracketed `[::1]` while `lib/launch/safe-fetch.ts` already handled them.
- Duplicate assignable role enums in Better Auth plugins risked drifting from `lib/auth/permissions.ts`.
- Missing `creative-sets:create` in `lib/billing/plans.ts` drifted from Go `entitlements.go` and broke structured 403 error parsing.

## What Violates It

- Re-implementing private-IP / SSRF range checks outside `clients/apps/web/lib/launch/safe-fetch.ts` (web) or `server/internal/publicnet` (Go).
- Re-declaring workspace assignable role enums outside `clients/apps/web/lib/auth/permissions.ts` (web) or `server/internal/workspaceroles` (Go).
- Re-declaring campaign/post transition maps outside `clients/apps/web/lib/tenant/campaign-status.ts` and `server/internal/product/campaign_transitions.go`.
- Re-implementing webhook HMAC signing/verification outside `lib/billing/signature.ts`, `lib/tenant/webhook-security.ts`, and `server/internal/webhooks/crypto.go`.
- Registering two golden paths with the same canonical implementation without explicit shared-owner justification.

## Mechanical Enforcement

- `verification/enforce-architecture.mjs` (AST/source scan for duplicate SSRF IP range checkers, duplicate assignable role enums, duplicate campaign transition maps, and duplicate webhook HMAC verifiers).
- `verification/validate-registry.mjs` (duplicate canonical ownership check across `verification/golden-paths.json`).
- Cross-language parity tests: `server/internal/workspaceroles/permissions_test.go`, `server/internal/product/agent_keys_test.go`, `clients/apps/web/test/workspace-plans.test.ts`, `clients/apps/web/test/ai-credit-metering.test.ts`.

## Enforcement Tests

- `verification/test/enforcement.test.mjs` (positive and negative controls for every duplication rule).
- `verification/test/registry.test.mjs` (duplicate ownership rejection).

## Authorized Change Process

To move ownership or add a cross-language mirror, update `verification/golden-paths.json`, `verification/enforce-architecture.mjs`, and add a cross-language parity test in the same PR with CODEOWNER review.
