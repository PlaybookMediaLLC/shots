# ADR-0005: Formal Specification-to-Implementation Conformance

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

Critical distributed state machines (Scheduled Post Lifecycle, Campaign & Post Approval Lifecycle, Billing Entitlement & Credit Sync, Workspace Deletion & OAuth Exchange) have:
1. Formal TLA+ specifications (`verification/specs/*.tla`) and executable explicit-state models checked by `verification/formal/model-checker.mjs`.
2. Deliberately defective counterexample models (`verification/specs/*Defective*`) that **must fail** verification with their expected invariant violations.
3. Explicit bounds and assumptions documented in each specification.
4. Machine-readable mappings (`verification/spec-map.json`) linking each spec to its implementation files and real implementation-level conformance tests.

Proving a model never proves the implementation matches it; conformance tests must execute real implementation code against the modeled invariants.

## Why It Exists

Distributed state transitions (retries, cancellations, stale workflows, out-of-order webhooks, concurrent edits) fail in rare interleavings that example-based unit tests miss.

## What Violates It

- Changing a protected state-machine implementation file without re-running formal verification and implementation conformance tests.
- Allowing a defective control model to pass verification.
- Introducing an illegal state transition in implementation code (e.g., `UNKNOWN_DELIVERY -> SCHEDULED`, `PROCESSING -> PENDING` workspace deletion, or editing `READY_FOR_REVIEW` copy without clearing review status).

## Mechanical Enforcement

- `node verification/formal/model-checker.mjs` (runs exhaustive BFS verification over all valid models AND verifies every defective model triggers its exact expected counterexample).
- `clients/apps/web/test/formal-conformance.test.ts`, `server/internal/product/conformance_test.go`, `server/internal/temporalpublishing/conformance_test.go`.
- `verification/validate-registry.mjs` validates `verification/spec-map.json`.

## Enforcement Tests

- `verification/test/formal.test.mjs`
- `clients/apps/web/test/formal-conformance.test.ts`
- `server/internal/product/conformance_test.go`
- `server/internal/temporalpublishing/conformance_test.go`

## Authorized Change Process

When intentionally changing state-machine behavior, update the TLA+ spec, executable model, `verification/spec-map.json`, defective control if affected, and implementation conformance tests in the same PR.
