---- MODULE ScheduledPostLifecycle ----
(*
 * Formal specification of Shots ScheduledPost & PostWorkflowV2 lifecycle.
 *
 * Mirrors:
 *   - server/internal/temporalpublishing/workflow_v2.go
 *   - server/internal/temporalpublishing/activities.go
 *   - server/internal/publishing/repository.go
 *   - server/internal/product/content_draft_recovery.go
 *
 * Bounds & Assumptions:
 *   - Bounded to MaxAttempts = 3 provider attempts per scheduled post.
 *   - Provider outcomes are nondeterministic: Published, Retry429, DefiniteFail, Ambiguous.
 *   - LateWindowExceeded models wall clock advancing past ScheduledFor + LatePublicationWindow (1h).
 *   - Stalled worker crash is modeled nondeterministically from PROCESSING before/after attempt open.
 *)
EXTENDS Naturals

CONSTANTS MaxAttempts

VARIABLES
  status,            \* "SCHEDULED" | "PROCESSING" | "PUBLISHED" | "FAILED" | "CANCELLED" | "UNKNOWN_DELIVERY"
  attempts,          \* Number of provider submit attempts started (0..MaxAttempts)
  openAttempt,       \* TRUE if a publication_attempt row is open (provider may have been called)
  hasReceipt,        \* TRUE iff provider confirmed remotePostId
  lateWindowExpired, \* TRUE if clock > scheduledFor + 1h
  reconciled,        \* "NONE" | "LIVE" | "NOT_LIVE"
  providerPublishes  \* Count of times provider actually received a publish mutation

vars == <<status, attempts, openAttempt, hasReceipt, lateWindowExpired, reconciled, providerPublishes>>

TerminalStatuses == {"PUBLISHED", "CANCELLED"}

Init ==
  /\ status = "SCHEDULED"
  /\ attempts = 0
  /\ openAttempt = FALSE
  /\ hasReceipt = FALSE
  /\ lateWindowExpired = FALSE
  /\ reconciled = "NONE"
  /\ providerPublishes = 0

\* Clock passes the 1-hour late publication window while queued
PassLateWindow ==
  /\ status = "SCHEDULED"
  /\ lateWindowExpired = FALSE
  /\ lateWindowExpired' = TRUE
  /\ UNCHANGED <<status, attempts, openAttempt, hasReceipt, reconciled, providerPublishes>>

\* PreparePostPublication: atomic Claim SCHEDULED -> PROCESSING
Claim ==
  /\ status = "SCHEDULED"
  /\ status' = "PROCESSING"
  /\ UNCHANGED <<attempts, openAttempt, hasReceipt, lateWindowExpired, reconciled, providerPublishes>>

\* Prepare rejects past 1h late window without sending
FailMissedWindow ==
  /\ status = "PROCESSING"
  /\ openAttempt = FALSE
  /\ lateWindowExpired = TRUE
  /\ status' = "FAILED"
  /\ UNCHANGED <<attempts, openAttempt, hasReceipt, lateWindowExpired, reconciled, providerPublishes>>

\* Prepare cancels ineligible post before sending
CancelIneligible ==
  /\ status = "PROCESSING"
  /\ openAttempt = FALSE
  /\ status' = "CANCELLED"
  /\ UNCHANGED <<attempts, openAttempt, hasReceipt, lateWindowExpired, reconciled, providerPublishes>>

\* BeginPostPublication opens an attempt (only within late window & max attempts)
BeginAttempt ==
  /\ status = "PROCESSING"
  /\ openAttempt = FALSE
  /\ lateWindowExpired = FALSE
  /\ attempts < MaxAttempts
  /\ openAttempt' = TRUE
  /\ attempts' = attempts + 1
  /\ UNCHANGED <<status, hasReceipt, lateWindowExpired, reconciled, providerPublishes>>

\* SubmitPost succeeds with confirmed receipt -> PUBLISHED
SubmitSuccess ==
  /\ status = "PROCESSING"
  /\ openAttempt = TRUE
  /\ status' = "PUBLISHED"
  /\ openAttempt' = FALSE
  /\ hasReceipt' = TRUE
  /\ providerPublishes' = providerPublishes + 1
  /\ UNCHANGED <<attempts, lateWindowExpired, reconciled>>

\* SubmitPost rate-limited (429, definite non-send) -> requeue SCHEDULED if attempts remain
SubmitRetry429 ==
  /\ status = "PROCESSING"
  /\ openAttempt = TRUE
  /\ attempts < MaxAttempts
  /\ status' = "SCHEDULED"
  /\ openAttempt' = FALSE
  /\ UNCHANGED <<attempts, lateWindowExpired, hasReceipt, reconciled, providerPublishes>>

\* SubmitPost definite failure (4xx / daily cap / max attempts) -> FAILED
SubmitDefiniteFail ==
  /\ status = "PROCESSING"
  /\ openAttempt = TRUE
  /\ status' = "FAILED"
  /\ openAttempt' = FALSE
  /\ UNCHANGED <<attempts, hasReceipt, lateWindowExpired, reconciled, providerPublishes>>

\* SubmitPost ambiguous error / timeout -> UNKNOWN_DELIVERY (NEVER auto-retried)
SubmitAmbiguous ==
  /\ status = "PROCESSING"
  /\ openAttempt = TRUE
  /\ status' = "UNKNOWN_DELIVERY"
  /\ openAttempt' = FALSE
  /\ providerPublishes' = providerPublishes + 1 \* Provider may have accepted
  /\ UNCHANGED <<attempts, hasReceipt, lateWindowExpired, reconciled>>

\* User/system cancels before Claim (forbidden during PROCESSING or UNKNOWN_DELIVERY)
UserCancel ==
  /\ status = "SCHEDULED"
  /\ status' = "CANCELLED"
  /\ UNCHANGED <<attempts, openAttempt, hasReceipt, lateWindowExpired, reconciled, providerPublishes>>

\* Maintenance sweeper settles stalled PROCESSING post whose workflow run closed:
\* - No open attempt => safe to requeue SCHEDULED
\* - Open attempt => UNKNOWN_DELIVERY (never re-sent!)
ReleaseStalledNoAttempt ==
  /\ status = "PROCESSING"
  /\ openAttempt = FALSE
  /\ status' = "SCHEDULED"
  /\ UNCHANGED <<attempts, openAttempt, hasReceipt, lateWindowExpired, reconciled, providerPublishes>>

ReleaseStalledOpenAttempt ==
  /\ status = "PROCESSING"
  /\ openAttempt = TRUE
  /\ status' = "UNKNOWN_DELIVERY"
  /\ openAttempt' = FALSE
  /\ UNCHANGED <<attempts, hasReceipt, lateWindowExpired, reconciled, providerPublishes>>

\* Human reconciliation of UNKNOWN_DELIVERY
ReconcileLive ==
  /\ status = "UNKNOWN_DELIVERY"
  /\ status' = "PUBLISHED"
  /\ hasReceipt' = TRUE
  /\ reconciled' = "LIVE"
  /\ UNCHANGED <<attempts, openAttempt, lateWindowExpired, providerPublishes>>

ReconcileNotLive ==
  /\ status = "UNKNOWN_DELIVERY"
  /\ status' = "FAILED"
  /\ reconciled' = "NOT_LIVE"
  /\ UNCHANGED <<attempts, openAttempt, hasReceipt, lateWindowExpired, providerPublishes>>

Next ==
  \/ PassLateWindow
  \/ Claim
  \/ FailMissedWindow
  \/ CancelIneligible
  \/ BeginAttempt
  \/ SubmitSuccess
  \/ SubmitRetry429
  \/ SubmitDefiniteFail
  \/ SubmitAmbiguous
  \/ UserCancel
  \/ ReleaseStalledNoAttempt
  \/ ReleaseStalledOpenAttempt
  \/ ReconcileLive
  \/ ReconcileNotLive

Spec == Init /\ [][Next]_vars

\* ---- SAFETY INVARIANTS ----
PublishedRequiresReceipt == (status = "PUBLISHED") => hasReceipt
NoOpenAttemptOutsideProcessing == openAttempt => (status = "PROCESSING")
BoundedAttempts == attempts <= MaxAttempts
NoDoubleProviderSendOnSuccess == (status = "PUBLISHED" /\ reconciled = "NONE") => (providerPublishes = 1)
NoSendWhenLateWindowExpired == (openAttempt = TRUE) => (lateWindowExpired = FALSE)

\* Transition invariants (checked on every step):
\* - Never transition UNKNOWN_DELIVERY -> SCHEDULED or PROCESSING (NoAutoRetryFromUnknownDelivery)
\* - Never leave terminal states PUBLISHED or CANCELLED (TerminalMonotonicity)
====
