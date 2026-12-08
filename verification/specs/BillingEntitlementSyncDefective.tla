---- MODULE BillingEntitlementSyncDefective ----
(*
 * Deliberately defective mutant reproducing RISK-10 (unguarded double refund in quota.go)
 * and duplicate credit grant without idempotency.
 *
 * Expected counterexample:
 *   Init -> ChargeQuota -> RefundQuotaOnce -> DefectiveDoubleRefund
 *   Violates invariant: QuotaNonNegative
 *)
EXTENDS BillingEntitlementSync

DefectiveDoubleRefund ==
  /\ quotaUsed' = quotaUsed - 1
  /\ UNCHANGED <<plan, version, seenEvents, seenCreditRefs, totalGranted, totalDrawn, remaining, pendingRefund>>

DefectiveNext == Next \/ DefectiveDoubleRefund
====
