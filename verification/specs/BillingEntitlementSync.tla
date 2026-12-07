---- MODULE BillingEntitlementSync ----
(*
 * Formal specification of Stripe entitlement sync, idempotent event ingestion,
 * optimistic version CAS, and non-negative credit grant accounting.
 *
 * Mirrors:
 *   - clients/apps/web/lib/billing/stripe-events.ts
 *   - server/internal/product/billing.go
 *   - server/internal/product/credits.go
 *   - server/internal/product/quota.go
 *
 * Bounds & Assumptions:
 *   - Bounded to MaxEvents = 2 distinct billing events (each may be redelivered arbitrarily).
 *   - Bounded to MaxCredits = 2 credit packs granted, draws of 1 unit at a time.
 *   - Quota refunds use sync.Once (at most 1 refund per charge).
 *)
EXTENDS Naturals, FiniteSets

CONSTANTS MaxEvents, PackSize

VARIABLES
  plan,            \* "free" | "pro" | "business"
  version,         \* Optimistic concurrency version
  seenEvents,      \* Subset of 1..MaxEvents (billing_entitlement_event uniqueness)
  seenCreditRefs,  \* Subset of 1..MaxEvents (workspace_credit_grant uniqueness)
  totalGranted,    \* Cumulative credits granted
  totalDrawn,      \* Cumulative credits drawn
  remaining,       \* Current remaining credits
  quotaUsed,       \* Current monthly quota counter (>= 0)
  pendingRefund    \* TRUE if a single-use refund token is outstanding

vars == <<plan, version, seenEvents, seenCreditRefs, totalGranted, totalDrawn, remaining, quotaUsed, pendingRefund>>

Init ==
  /\ plan = "free"
  /\ version = 0
  /\ seenEvents = {}
  /\ seenCreditRefs = {}
  /\ totalGranted = 0
  /\ totalDrawn = 0
  /\ remaining = 0
  /\ quotaUsed = 0
  /\ pendingRefund = FALSE

\* Apply a new entitlement sync event (with version CAS)
SyncNewEvent(ev, nextPlan) ==
  /\ ev \in 1..MaxEvents
  /\ nextPlan \in {"free", "pro", "business"}
  /\ ev \notin seenEvents
  /\ seenEvents' = seenEvents \cup {ev}
  /\ plan' = nextPlan
  /\ version' = version + 1
  /\ UNCHANGED <<seenCreditRefs, totalGranted, totalDrawn, remaining, quotaUsed, pendingRefund>>

\* Replaying an already-seen event is a strict no-op
ReplayEvent(ev) ==
  /\ ev \in seenEvents
  /\ UNCHANGED vars

\* Grant credit pack once per reference
GrantCredits(ref) ==
  /\ ref \in 1..MaxEvents
  /\ ref \notin seenCreditRefs
  /\ seenCreditRefs' = seenCreditRefs \cup {ref}
  /\ totalGranted' = totalGranted + PackSize
  /\ remaining' = remaining + PackSize
  /\ UNCHANGED <<plan, version, seenEvents, totalDrawn, quotaUsed, pendingRefund>>

\* Replay credit pack grant is a strict no-op
ReplayGrant(ref) ==
  /\ ref \in seenCreditRefs
  /\ UNCHANGED vars

\* Draw 1 credit (conditional UPDATE remaining >= 1)
DrawCredit ==
  /\ remaining >= 1
  /\ remaining' = remaining - 1
  /\ totalDrawn' = totalDrawn + 1
  /\ UNCHANGED <<plan, version, seenEvents, seenCreditRefs, totalGranted, quotaUsed, pendingRefund>>

\* Charge monthly quota (creates single-use refund closure)
ChargeQuota ==
  /\ pendingRefund = FALSE
  /\ quotaUsed < 2
  /\ quotaUsed' = quotaUsed + 1
  /\ pendingRefund' = TRUE
  /\ UNCHANGED <<plan, version, seenEvents, seenCreditRefs, totalGranted, totalDrawn, remaining>>

\* Commit charged work (drops refund closure)
CommitQuota ==
  /\ pendingRefund = TRUE
  /\ pendingRefund' = FALSE
  /\ UNCHANGED <<plan, version, seenEvents, seenCreditRefs, totalGranted, totalDrawn, remaining, quotaUsed>>

\* Refund charged work via sync.Once (at most once!)
RefundQuotaOnce ==
  /\ pendingRefund = TRUE
  /\ quotaUsed >= 1
  /\ quotaUsed' = quotaUsed - 1
  /\ pendingRefund' = FALSE
  /\ UNCHANGED <<plan, version, seenEvents, seenCreditRefs, totalGranted, totalDrawn, remaining>>

Next ==
  \/ \E ev \in 1..MaxEvents, p \in {"free", "pro", "business"} : SyncNewEvent(ev, p)
  \/ \E ev \in 1..MaxEvents : ReplayEvent(ev)
  \/ \E ref \in 1..MaxEvents : GrantCredits(ref)
  \/ \E ref \in 1..MaxEvents : ReplayGrant(ref)
  \/ DrawCredit
  \/ ChargeQuota
  \/ CommitQuota
  \/ RefundQuotaOnce

Spec == Init /\ [][Next]_vars

\* ---- SAFETY INVARIANTS ----
CreditAccountingConservation == remaining = totalGranted - totalDrawn
CreditNonNegativeAndBounded == remaining >= 0 /\ remaining <= totalGranted
VersionMatchesUniqueEvents == version = Cardinality(seenEvents)
QuotaNonNegative == quotaUsed >= 0
====
