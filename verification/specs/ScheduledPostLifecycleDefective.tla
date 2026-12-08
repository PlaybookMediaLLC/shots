---- MODULE ScheduledPostLifecycleDefective ----
(*
 * Deliberately defective mutant of ScheduledPostLifecycle.
 * Defect injected: adds AutoRetryUnknownDelivery (UNKNOWN_DELIVERY -> SCHEDULED),
 * violating INV-07 (NoAutoRetryFromUnknownDelivery) and allowing duplicate provider publishes.
 *
 * Expected counterexample:
 *   Init -> Claim -> BeginAttempt -> SubmitAmbiguous -> AutoRetryUnknownDelivery
 *   Violates transition invariant: NoAutoRetryFromUnknownDelivery
 *)
EXTENDS ScheduledPostLifecycle

AutoRetryUnknownDelivery ==
  /\ status = "UNKNOWN_DELIVERY"
  /\ status' = "SCHEDULED"
  /\ UNCHANGED <<attempts, openAttempt, hasReceipt, lateWindowExpired, reconciled, providerPublishes>>

DefectiveNext == Next \/ AutoRetryUnknownDelivery
====
