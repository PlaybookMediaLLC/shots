---- MODULE WorkspaceDeletionAndOAuth ----
(*
 * Formal specification of Workspace Deletion lifecycle & Agent OAuth single-use PKCE exchange.
 *
 * Mirrors:
 *   - server/internal/product/deletion.go
 *   - server/internal/maintenance/workspaces.go
 *   - server/internal/product/agent_access.go
 *
 * Bounds & Assumptions:
 *   - Single workspace with 1 deletion record and 1 AgentAuthorization consent code.
 *   - Models RISK-07 (consenting admin demotion + code replay) and RISK-08 (PROCESSING -> PENDING regression).
 *)
EXTENDS Naturals

VARIABLES
  deletionStatus,  \* "NONE" | "PENDING" | "CANCELLED" | "PROCESSING" | "PURGED"
  consenterRole,   \* "owner" | "admin" | "viewer" | "removed"
  oauthCodeState,  \* "ISSUED" | "EXCHANGED" | "REPLAYED"
  mintedKeyEnabled \* "NONE" | "ENABLED" | "DISABLED"

vars == <<deletionStatus, consenterRole, oauthCodeState, mintedKeyEnabled>>

Init ==
  /\ deletionStatus = "NONE"
  /\ consenterRole = "admin"
  /\ oauthCodeState = "ISSUED"
  /\ mintedKeyEnabled = "NONE"

\* RequestDeletion: ONLY allowed from NONE or CANCELLED (never PROCESSING or PURGED!)
RequestDeletion ==
  /\ deletionStatus \in {"NONE", "CANCELLED"}
  /\ deletionStatus' = "PENDING"
  /\ UNCHANGED <<consenterRole, oauthCodeState, mintedKeyEnabled>>

\* CancelDeletion: ONLY allowed from PENDING
CancelDeletion ==
  /\ deletionStatus = "PENDING"
  /\ deletionStatus' = "CANCELLED"
  /\ UNCHANGED <<consenterRole, oauthCodeState, mintedKeyEnabled>>

\* Maintenance worker claims PENDING -> PROCESSING
BeginPurge ==
  /\ deletionStatus = "PENDING"
  /\ deletionStatus' = "PROCESSING"
  /\ UNCHANGED <<consenterRole, oauthCodeState, mintedKeyEnabled>>

\* Maintenance worker completes PROCESSING -> PURGED
FinishPurge ==
  /\ deletionStatus = "PROCESSING"
  /\ deletionStatus' = "PURGED"
  /\ UNCHANGED <<consenterRole, oauthCodeState, mintedKeyEnabled>>

\* Maintenance worker retries a stalled/failed PROCESSING job back to PENDING (workspaces.go:35)
MaintenancePurgeRetry ==
  /\ deletionStatus = "PROCESSING"
  /\ deletionStatus' = "PENDING"
  /\ UNCHANGED <<consenterRole, oauthCodeState, mintedKeyEnabled>>

\* Consenter role demoted or removed
DemoteConsenter ==
  /\ consenterRole \in {"owner", "admin"}
  /\ consenterRole' \in {"viewer", "removed"}
  /\ UNCHANGED <<deletionStatus, oauthCodeState, mintedKeyEnabled>>

\* OAuth code exchange: requires ISSUED + consenter still owner/admin + workspace operational
ExchangeOAuthCode ==
  /\ oauthCodeState = "ISSUED"
  /\ consenterRole \in {"owner", "admin"}
  /\ deletionStatus \in {"NONE", "CANCELLED"}
  /\ oauthCodeState' = "EXCHANGED"
  /\ mintedKeyEnabled' = "ENABLED"
  /\ UNCHANGED <<deletionStatus, consenterRole>>

\* Replay of already-exchanged OAuth code MUST disable its minted key
ReplayOAuthCode ==
  /\ oauthCodeState = "EXCHANGED"
  /\ oauthCodeState' = "REPLAYED"
  /\ mintedKeyEnabled' = "DISABLED"
  /\ UNCHANGED <<deletionStatus, consenterRole>>

Next ==
  \/ RequestDeletion
  \/ CancelDeletion
  \/ BeginPurge
  \/ FinishPurge
  \/ MaintenancePurgeRetry
  \/ DemoteConsenter
  \/ ExchangeOAuthCode
  \/ ReplayOAuthCode

Spec == Init /\ [][Next]_vars

\* ---- SAFETY INVARIANTS ----
ReplayedCodeDisablesMintedKey == (oauthCodeState = "REPLAYED") => (mintedKeyEnabled = "DISABLED")
ActiveKeyRequiresExchange == (mintedKeyEnabled = "ENABLED") => (oauthCodeState = "EXCHANGED")
\* Transition invariants:
\* - PURGED is strictly terminal (PurgedIrreversible)
\* - User RequestDeletion/CancelDeletion never overwrite PROCESSING or PURGED (NoUserOverwriteProcessing)
\* - Never mint a key while consenterRole \notin {"owner", "admin"} or deletion active (NoKeyForDemotedConsenter)
====
