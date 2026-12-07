---- MODULE CampaignApprovalLifecycle ----
(*
 * Formal specification of Campaign & CampaignPost approval state machine.
 *
 * Mirrors:
 *   - clients/apps/web/lib/tenant/campaign-status.ts
 *   - server/internal/product/campaign_transitions.go
 *   - server/internal/product/launch.go (revisePost)
 *   - server/internal/product/campaign_schedule.go
 *
 * Bounds & Assumptions:
 *   - Single campaign with 1 representative CampaignPost, copyVersion in 1..MaxVersions.
 *   - Actors: "session_creator", "session_approver", "api_key_creator".
 *   - Human-only approval invariant: API keys can submit for review but NEVER approve/reject.
 *   - Edit-invalidates-review invariant: editing copy in READY_FOR_REVIEW or APPROVED resets to DRAFT.
 *)
EXTENDS Naturals

CONSTANTS MaxVersions

VARIABLES
  campaignStatus,   \* "DRAFT" | "READY_FOR_REVIEW" | "APPROVED" | "ARCHIVED"
  postStatus,       \* "DRAFT" | "READY_FOR_REVIEW" | "APPROVED" | "REJECTED" | "NEEDS_CHANGES" | "SCHEDULED" | "PUBLISHED"
  copyVersion,      \* Monotonic version of post copy (1..MaxVersions)
  approvedVersion,  \* Copy version that was explicitly approved (0 = none)
  approvedByHuman   \* TRUE iff approval was granted by a human session (not API key)

vars == <<campaignStatus, postStatus, copyVersion, approvedVersion, approvedByHuman>>

Init ==
  /\ campaignStatus = "DRAFT"
  /\ postStatus = "DRAFT"
  /\ copyVersion = 1
  /\ approvedVersion = 0
  /\ approvedByHuman = FALSE

SubmitPost ==
  /\ campaignStatus /= "ARCHIVED"
  /\ postStatus \in {"DRAFT", "NEEDS_CHANGES"}
  /\ postStatus' = "READY_FOR_REVIEW"
  /\ UNCHANGED <<campaignStatus, copyVersion, approvedVersion, approvedByHuman>>

ApprovePostHuman ==
  /\ campaignStatus /= "ARCHIVED"
  /\ postStatus = "READY_FOR_REVIEW"
  /\ postStatus' = "APPROVED"
  /\ approvedVersion' = copyVersion
  /\ approvedByHuman' = TRUE
  /\ UNCHANGED <<campaignStatus, copyVersion>>

RejectOrRequestChangesHuman ==
  /\ campaignStatus /= "ARCHIVED"
  /\ postStatus = "READY_FOR_REVIEW"
  /\ postStatus' \in {"REJECTED", "NEEDS_CHANGES"}
  /\ approvedVersion' = 0
  /\ approvedByHuman' = FALSE
  /\ UNCHANGED <<campaignStatus, copyVersion>>

\* Editing post copy (revisePost): blocked when ARCHIVED, SCHEDULED, or PUBLISHED;
\* ALWAYS resets READY_FOR_REVIEW, APPROVED, REJECTED, NEEDS_CHANGES back to DRAFT and clears approval.
EditPostCopy ==
  /\ campaignStatus /= "ARCHIVED"
  /\ postStatus \in {"DRAFT", "READY_FOR_REVIEW", "APPROVED", "REJECTED", "NEEDS_CHANGES"}
  /\ copyVersion < MaxVersions
  /\ copyVersion' = copyVersion + 1
  /\ postStatus' = "DRAFT"
  /\ approvedVersion' = 0
  /\ approvedByHuman' = FALSE
  /\ UNCHANGED <<campaignStatus>>

SchedulePost ==
  /\ campaignStatus /= "ARCHIVED"
  /\ postStatus = "APPROVED"
  /\ approvedVersion = copyVersion
  /\ approvedByHuman = TRUE
  /\ postStatus' = "SCHEDULED"
  /\ UNCHANGED <<campaignStatus, copyVersion, approvedVersion, approvedByHuman>>

PublishPost ==
  /\ postStatus = "SCHEDULED"
  /\ postStatus' = "PUBLISHED"
  /\ UNCHANGED <<campaignStatus, copyVersion, approvedVersion, approvedByHuman>>

ArchiveCampaign ==
  /\ campaignStatus \in {"DRAFT", "READY_FOR_REVIEW", "APPROVED"}
  /\ campaignStatus' = "ARCHIVED"
  /\ UNCHANGED <<postStatus, copyVersion, approvedVersion, approvedByHuman>>

RestoreCampaign ==
  /\ campaignStatus = "ARCHIVED"
  /\ campaignStatus' = "DRAFT"
  /\ UNCHANGED <<postStatus, copyVersion, approvedVersion, approvedByHuman>>

Next ==
  \/ SubmitPost
  \/ ApprovePostHuman
  \/ RejectOrRequestChangesHuman
  \/ EditPostCopy
  \/ SchedulePost
  \/ PublishPost
  \/ ArchiveCampaign
  \/ RestoreCampaign

Spec == Init /\ [][Next]_vars

\* ---- SAFETY INVARIANTS ----
ApprovedRequiresMatchingCopyAndHuman ==
  (postStatus \in {"APPROVED", "SCHEDULED", "PUBLISHED"}) =>
    (approvedVersion = copyVersion /\ approvedByHuman = TRUE)

DraftHasNoStaleApproval ==
  (postStatus = "DRAFT") => (approvedVersion = 0 /\ approvedByHuman = FALSE)

ReadyForReviewMatchesNoOldApproval ==
  (postStatus = "READY_FOR_REVIEW") => (approvedVersion = 0)
====
