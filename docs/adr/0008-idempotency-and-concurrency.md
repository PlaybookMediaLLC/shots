# ADR-0008: Idempotency, Concurrency, and No-Retry Provider Mutations

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

1. **Provider-mutating social actions never auto-retry without an idempotency guarantee.** `SubmitPost` and `RunAutomation` execute with `MaximumAttempts: 1`; ambiguous failures transition to `UNKNOWN_DELIVERY` and wait for human reconciliation.
2. **Webhook and billing mutations are idempotent.** Billing events deduplicate on `(provider, eventId)`, credit packs on `(provider, reference)`, scheduled posts on `(channelConnectionId, idempotencyKey)`, and release readiness commands on `(org, actor, operation, commandKey)`.
3. **Quota refunds are single-use (`sync.Once`).** Double-refunding a monthly quota must never corrupt counters below zero.
4. **Concurrent writes serialize via PostgreSQL row/advisory locks or optimistic version CAS** so concurrent execution preserves the exact same invariants as sequential execution.
5. **Registered Temporal workflow versions (`PostWorkflowV1`, `PostWorkflowV2`, `MissingPostWorkflow`) remain replay-safe.**

## Why It Exists

Double-publishing to social platforms, double-granting credits, or negative quota counters cause irreversible reputational or financial damage.

## What Violates It

- Setting `MaximumAttempts > 1` on `SubmitPost` or `RunAutomation`.
- Automatically retrying a `scheduled_post` in `UNKNOWN_DELIVERY`.
- Removing `sync.Once` on quota refund closures or omitting uniqueness constraints on billing/scheduling idempotency keys.
- Breaking Temporal workflow replay against recorded histories.

## Mechanical Enforcement

- `verification/specs/ScheduledPostLifecycle.tla` & `verification/formal/model-checker.mjs`
- `server/internal/temporalpublishing/conformance_test.go`, `concurrency_test.go`, `workflow_v2_replay_test.go`
- `server/internal/product/concurrency_test.go`
- `server/Makefile` (`make race`)

## Enforcement Tests

- `server/internal/temporalpublishing/conformance_test.go`, `concurrency_test.go`
- `server/internal/product/concurrency_test.go`
- `verification/mutation/run-mutations.mjs` (mutates `MaximumAttempts`, `UNKNOWN_DELIVERY`, and refund guards)

## Authorized Change Process

Any retry on a provider mutation requires documented provider-side idempotency key proof, updated TLA+ specification, and CODEOWNER review.
