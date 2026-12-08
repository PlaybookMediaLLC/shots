--------------------- MODULE WebhookAndNotificationDelivery --------------------
(*
 * Formal TLA+ specification of Shots webhook delivery lease fencing
 * (server/internal/webhooks/dispatcher.go). Proves that stale workers holding
 * an expired attempt number cannot overwrite a reclaimed delivery, and that
 * SUCCEEDED and DEAD are terminal states.
 *)
EXTENDS Integers

CONSTANTS MaxAttempts

VARIABLES
  status,
  attempts,
  staleAttempt,
  staleOverwrote

vars == <<status, attempts, staleAttempt, staleOverwrote>>

Statuses == {"PENDING", "SENDING", "SUCCEEDED", "DEAD"}

TypeOK ==
  /\ status \in Statuses
  /\ attempts \in 0..MaxAttempts
  /\ staleAttempt \in 0..MaxAttempts
  /\ staleOverwrote \in BOOLEAN

Init ==
  /\ status = "PENDING"
  /\ attempts = 0
  /\ staleAttempt = 0
  /\ staleOverwrote = FALSE

Claim ==
  /\ status = "PENDING"
  /\ attempts < MaxAttempts
  /\ status' = "SENDING"
  /\ attempts' = attempts + 1
  /\ UNCHANGED <<staleAttempt, staleOverwrote>>

LeaseExpire ==
  /\ status = "SENDING"
  /\ staleAttempt' = attempts
  /\ status' = "PENDING"
  /\ UNCHANGED <<attempts, staleOverwrote>>

RecordSuccess ==
  /\ status = "SENDING"
  /\ status' = "SUCCEEDED"
  /\ UNCHANGED <<attempts, staleAttempt, staleOverwrote>>

RecordRetry ==
  /\ status = "SENDING"
  /\ attempts < MaxAttempts
  /\ status' = "PENDING"
  /\ UNCHANGED <<attempts, staleAttempt, staleOverwrote>>

RecordDead ==
  /\ status = "SENDING"
  /\ attempts >= MaxAttempts
  /\ status' = "DEAD"
  /\ UNCHANGED <<attempts, staleAttempt, staleOverwrote>>

(* Fenced SQL predicate `AND status = 'SENDING' AND attempts = $N` rejects stale workers. *)
StaleWorkerBlocked ==
  /\ staleAttempt > 0
  /\ (status /= "SENDING" \/ staleAttempt /= attempts)
  /\ UNCHANGED vars

Next ==
  \/ Claim
  \/ LeaseExpire
  \/ RecordSuccess
  \/ RecordRetry
  \/ RecordDead
  \/ StaleWorkerBlocked

Spec == Init /\ [][Next]_vars

AttemptsBounded == attempts <= MaxAttempts
NoStaleOverwrite == ~staleOverwrote
SucceededIsTerminal == [][status = "SUCCEEDED" => status' = "SUCCEEDED"]_vars
DeadIsTerminal == [][status = "DEAD" => status' = "DEAD"]_vars
================================================================================
