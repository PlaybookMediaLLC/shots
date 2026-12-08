---
name: add-background-task
description: Add or change a Shots Go/Temporal background workflow or maintenance poller. Use for artifact generation, media processing, capture jobs, scheduled delivery, provider reconciliation, retries, queues, outbox dispatch, or task observability.
---

# Add or Change a Shots Background Task (Go + Temporal)

Temporal (`server/internal/temporal*`) owns durable customer workflows, and `server/internal/maintenance/scheduler.go` owns high-frequency DB-locked pollers. PostgreSQL via Go Ent (`server/ent/schema/` + `server/platformmigrations/sql/`) owns all durable state.

## Workflow

1. Choose the right runtime:
   - **Customer-triggered durable work** (publishing, capture, docsync, onboarding, batches, release automation): Temporal workflow in `server/internal/temporal<domain>/`.
   - **High-frequency periodic sweeps** (due posts, webhooks, outbox, token refresh): `maintenance.Scheduler` job with Postgres advisory locks/leases.
2. Pass IDs only in workflow inputs; re-read authoritative PostgreSQL state inside activities and verify organization ownership.
3. **Provider mutation idempotency (INV-07 / ADR-0008):** Set `RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}` on any activity performing non-idempotent external writes. Record ambiguous post-send timeouts as `UNKNOWN_DELIVERY`, never auto-retry blindly.
4. **Replay compatibility (ADR-0009):** Gate workflow logic changes with `workflow.GetVersion(...)`, keep old branches, and add a `worker.NewWorkflowReplayer()` JSON history replay test.
5. **Liveness & observability:** Heartbeat on real progress (never a blind background ticker) and emit OTel counters via `server/internal/telemetry/invariants.go`.
6. Run `make -C server check` and `make verify-golden-paths`.
