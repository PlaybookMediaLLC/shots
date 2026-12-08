---------------------------- MODULE DocSyncProtocol ----------------------------
(*
 * Formal TLA+ specification of Shots DocSync pull/push/conflict protocol
 * (server/internal/docsync/). Proves that concurrent local and remote edits
 * never silently clobber an unseen remote revision without opening a conflict.
 *)
EXTENDS Integers

CONSTANTS MaxVer

VARIABLES
  baseVer,
  localVer,
  remoteVer,
  lastPushedVer,
  conflictOpen

vars == <<baseVer, localVer, remoteVer, lastPushedVer, conflictOpen>>

TypeOK ==
  /\ baseVer \in 1..MaxVer
  /\ localVer \in 1..MaxVer
  /\ remoteVer \in 1..MaxVer
  /\ lastPushedVer \in 0..MaxVer
  /\ conflictOpen \in BOOLEAN

Init ==
  /\ baseVer = 1
  /\ localVer = 1
  /\ remoteVer = 1
  /\ lastPushedVer = 0
  /\ conflictOpen = FALSE

LocalEdit ==
  /\ ~conflictOpen
  /\ localVer < MaxVer
  /\ localVer' = localVer + 1
  /\ UNCHANGED <<baseVer, remoteVer, lastPushedVer, conflictOpen>>

RemoteEdit ==
  /\ remoteVer < MaxVer
  /\ remoteVer' = remoteVer + 1
  /\ UNCHANGED <<baseVer, localVer, lastPushedVer, conflictOpen>>

PushClean ==
  /\ ~conflictOpen
  /\ localVer > baseVer
  /\ remoteVer = baseVer
  /\ remoteVer' = localVer
  /\ baseVer' = localVer
  /\ lastPushedVer' = localVer
  /\ UNCHANGED <<localVer, conflictOpen>>

PullClean ==
  /\ ~conflictOpen
  /\ localVer = baseVer
  /\ remoteVer > baseVer
  /\ localVer' = remoteVer
  /\ baseVer' = remoteVer
  /\ UNCHANGED <<remoteVer, lastPushedVer, conflictOpen>>

DetectConflict ==
  /\ ~conflictOpen
  /\ localVer > baseVer
  /\ remoteVer > baseVer
  /\ conflictOpen' = TRUE
  /\ UNCHANGED <<baseVer, localVer, remoteVer, lastPushedVer>>

ResolveConflict ==
  /\ conflictOpen
  /\ baseVer' = remoteVer
  /\ localVer' = remoteVer
  /\ conflictOpen' = FALSE
  /\ UNCHANGED <<remoteVer, lastPushedVer>>

Next ==
  \/ LocalEdit
  \/ RemoteEdit
  \/ PushClean
  \/ PullClean
  \/ DetectConflict
  \/ ResolveConflict

Spec == Init /\ [][Next]_vars

BaseNeverExceedsRemote == baseVer <= remoteVer

(* Whenever local and remote have both diverged without an open conflict, no
   action may advance baseVer or lastPushedVer (i.e. PushClean is forbidden). *)
NoSilentClobber ==
  [][(localVer > baseVer /\ remoteVer > baseVer /\ ~conflictOpen)
     => (lastPushedVer' = lastPushedVer /\ baseVer' = baseVer)]_vars
================================================================================
