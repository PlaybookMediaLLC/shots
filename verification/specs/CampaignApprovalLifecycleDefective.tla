---- MODULE CampaignApprovalLifecycleDefective ----
(*
 * Deliberately defective mutant bypassing human approval to schedule a DRAFT post directly.
 *
 * Expected counterexample:
 *   Init -> DefectiveScheduleUnapproved
 *   Violates state invariant: ScheduledRequiresHumanApproval
 *)
EXTENDS CampaignApprovalLifecycle

DefectiveScheduleUnapproved ==
  /\ campaignStatus /= "ARCHIVED"
  /\ postStatus = "DRAFT"
  /\ postStatus' = "SCHEDULED"
  /\ UNCHANGED <<campaignStatus, copyVersion, approvedVersion, approvedByHuman>>

DefectiveNext == Next \/ DefectiveScheduleUnapproved
====
