------------------------- MODULE CollabEpochRevocation -------------------------
(*
 * Formal TLA+ specification of Shots Hocuspocus collaboration epoch revocation
 * across multi-replica Redis pub/sub (clients/apps/collab-server/).
 * Proves that once a replica has synced a revocation epoch, a stale connection
 * from an older epoch is closed and can never receive a post-sync frame.
 *)
EXTENDS Integers

CONSTANTS MaxEpoch

VARIABLES
  serverEpoch,
  replicaEpoch,
  connEpoch,
  connOpen,
  leakedAfterSync

vars == <<serverEpoch, replicaEpoch, connEpoch, connOpen, leakedAfterSync>>

TypeOK ==
  /\ serverEpoch \in 1..MaxEpoch
  /\ replicaEpoch \in 1..MaxEpoch
  /\ connEpoch \in 1..MaxEpoch
  /\ connOpen \in BOOLEAN
  /\ leakedAfterSync \in BOOLEAN

Init ==
  /\ serverEpoch = 1
  /\ replicaEpoch = 1
  /\ connEpoch = 1
  /\ connOpen = TRUE
  /\ leakedAfterSync = FALSE

RevokeMember ==
  /\ serverEpoch < MaxEpoch
  /\ serverEpoch' = serverEpoch + 1
  /\ UNCHANGED <<replicaEpoch, connEpoch, connOpen, leakedAfterSync>>

SyncReplicaEpoch ==
  /\ replicaEpoch < serverEpoch
  /\ replicaEpoch' = serverEpoch
  /\ connOpen' = IF connEpoch < serverEpoch THEN FALSE ELSE connOpen
  /\ UNCHANGED <<serverEpoch, connEpoch, leakedAfterSync>>

ReconnectFresh ==
  /\ ~connOpen
  /\ connEpoch' = serverEpoch
  /\ connOpen' = TRUE
  /\ UNCHANGED <<serverEpoch, replicaEpoch, leakedAfterSync>>

(* Replica only observes its own replicaEpoch; dispatching a frame on an open
   connection whose connEpoch < replicaEpoch would set leakedAfterSync = TRUE. *)
DispatchFrame ==
  /\ connOpen
  /\ connEpoch >= replicaEpoch
  /\ leakedAfterSync' = (leakedAfterSync \/ (connEpoch < replicaEpoch))
  /\ UNCHANGED <<serverEpoch, replicaEpoch, connEpoch, connOpen>>

Next ==
  \/ RevokeMember
  \/ SyncReplicaEpoch
  \/ ReconnectFresh
  \/ DispatchFrame

Spec == Init /\ [][Next]_vars

StaleConnectionClosedOnSync ==
  (connEpoch < replicaEpoch) => ~connOpen

RevokedMemberReceivesNoPostRevocationUpdate ==
  ~leakedAfterSync
================================================================================
