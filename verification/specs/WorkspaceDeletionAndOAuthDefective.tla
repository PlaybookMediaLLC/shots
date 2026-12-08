---- MODULE WorkspaceDeletionAndOAuthDefective ----
(*
 * Deliberately defective mutant reproducing RISK-08 (deletion.go overwriting PROCESSING -> PENDING via user RequestDeletion).
 *
 * Expected counterexample:
 *   Init -> RequestDeletion -> BeginPurge -> DefectiveUserRequestOverwritesProcessing
 *   Violates transition invariant: NoUserOverwriteProcessing
 *)
EXTENDS WorkspaceDeletionAndOAuth

DefectiveUserRequestOverwritesProcessing ==
  /\ deletionStatus = "PROCESSING"
  /\ deletionStatus' = "PENDING"
  /\ UNCHANGED <<consenterRole, oauthCodeState, mintedKeyEnabled>>

DefectiveNext == Next \/ DefectiveUserRequestOverwritesProcessing
====
