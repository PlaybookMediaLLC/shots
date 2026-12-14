package schema

import (
	"entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema/policy"
)

// Fail-closed privacy policies for all 208 platform Ent schemas (ADR-0007 / INV-01 / INV-02).
// Every policy ends with privacy.AlwaysDenyRule() and evaluates strictly from
// tenantctx.FromContext(ctx) + entql filter predicates with zero extra DB queries.

// Audit log (immutable + audited retention delete + tenant-scoped) (1).
func (AuditLog) Policy() ent.Policy { return policy.AuditLogPolicy() }

// Immutable append-only tenant-scoped schemas (21).
func (ClaimPathBinding) Policy() ent.Policy             { return policy.ImmutableTenantPolicy() }
func (ClaimSupport) Policy() ent.Policy                 { return policy.ImmutableTenantPolicy() }
func (ClaimSupportSet) Policy() ent.Policy              { return policy.ImmutableTenantPolicy() }
func (ClaimVerification) Policy() ent.Policy            { return policy.ImmutableTenantPolicy() }
func (EvidenceClearance) Policy() ent.Policy            { return policy.ImmutableTenantPolicy() }
func (KitArtifactClaim) Policy() ent.Policy             { return policy.ImmutableTenantPolicy() }
func (KitMember) Policy() ent.Policy                    { return policy.ImmutableTenantPolicy() }
func (KitReviewDecision) Policy() ent.Policy            { return policy.ImmutableTenantPolicy() }
func (KitSourcePin) Policy() ent.Policy                 { return policy.ImmutableTenantPolicy() }
func (LaunchRunStep) Policy() ent.Policy                { return policy.ImmutableTenantPolicy() }
func (ReadinessCommandReceipt) Policy() ent.Policy      { return policy.ImmutableTenantPolicy() }
func (ReleaseClaimVersion) Policy() ent.Policy          { return policy.ImmutableTenantPolicy() }
func (ReleaseEvidence) Policy() ent.Policy              { return policy.ImmutableTenantPolicy() }
func (ReleaseLineage) Policy() ent.Policy               { return policy.ImmutableTenantPolicy() }
func (ReleaseLineageBinding) Policy() ent.Policy        { return policy.ImmutableTenantPolicy() }
func (ReleaseQualification) Policy() ent.Policy         { return policy.ImmutableTenantPolicy() }
func (ReleaseQualificationAsset) Policy() ent.Policy    { return policy.ImmutableTenantPolicy() }
func (ReleaseQualificationDecision) Policy() ent.Policy { return policy.ImmutableTenantPolicy() }
func (ReleaseQualificationSource) Policy() ent.Policy   { return policy.ImmutableTenantPolicy() }
func (ReleaseSourceObservation) Policy() ent.Policy     { return policy.ImmutableTenantPolicy() }
func (WebhookDeliveryAttempt) Policy() ent.Policy       { return policy.ImmutableTenantPolicy() }

// Approval (human-session-only decisions + tenant-scoped) (1).
func (Approval) Policy() ent.Policy { return policy.ApprovalPolicy() }

// CASA Tier 2 per-user private schemas (session-only + org + owner) (11).
func (AssistantThread) Policy() ent.Policy { return policy.OwnerOnlyPolicy("organizationId", "userId") }
func (DocSourceConnection) Policy() ent.Policy {
	return policy.OwnerOnlyPolicy("organization_id", "owner_user_id")
}
func (DocSyncBinding) Policy() ent.Policy {
	return policy.OwnerOnlyPolicy("organization_id", "owner_user_id")
}
func (DocSyncConflict) Policy() ent.Policy {
	return policy.OwnerOnlyPolicy("organization_id", "owner_user_id")
}
func (DocSyncIdempotency) Policy() ent.Policy {
	return policy.OwnerOnlyPolicy("organization_id", "owner_user_id")
}
func (DocSyncItem) Policy() ent.Policy {
	return policy.OwnerOnlyPolicy("organization_id", "owner_user_id")
}
func (VoiceAudioRun) Policy() ent.Policy {
	return policy.OwnerViaEdgePolicy("organizationId", "note", "ownerUserId")
}
func (VoiceCommand) Policy() ent.Policy {
	return policy.OwnerOnlyPolicy("organizationId", "ownerUserId")
}
func (VoiceMemberSettings) Policy() ent.Policy {
	return policy.OwnerOnlyPolicy("organizationId", "userId")
}
func (VoiceNote) Policy() ent.Policy { return policy.OwnerOnlyPolicy("organizationId", "ownerUserId") }
func (VoiceTranscriptRevision) Policy() ent.Policy {
	return policy.OwnerOnlyPolicy("organizationId", "createdByUserId")
}

// 1:1 organization singleton schemas (10).
func (AuditRetentionPolicy) Policy() ent.Policy {
	return policy.TenantSingletonPolicy("organizationId")
}
func (ContentDraftSettings) Policy() ent.Policy {
	return policy.TenantSingletonPolicy("organizationId")
}
func (Organization) Policy() ent.Policy { return policy.TenantSingletonPolicy("id") }
func (OrganizationEnterpriseSettings) Policy() ent.Policy {
	return policy.TenantSingletonPolicy("organizationId")
}
func (PlatformFounderHubWorkspace) Policy() ent.Policy {
	return policy.TenantSingletonPolicy("organizationId")
}
func (PlatformNotificationPolicy) Policy() ent.Policy {
	return policy.TenantSingletonPolicy("organizationId")
}
func (SocialTenantBinding) Policy() ent.Policy { return policy.TenantSingletonPolicy("organizationId") }
func (VoiceSettings) Policy() ent.Policy       { return policy.TenantSingletonPolicy("organizationId") }
func (WorkspaceEntitlement) Policy() ent.Policy {
	return policy.TenantSingletonPolicy("organizationId")
}
func (WorkspaceSettings) Policy() ent.Policy { return policy.TenantSingletonPolicy("organizationId") }

// API keys (tenant-scoped via referenceId) (1).
func (Apikey) Policy() ent.Policy { return policy.ApikeyPolicy() }

// Per-user global schemas (session-only + userId) (11).
func (AccountDeletionRequest) Policy() ent.Policy   { return policy.UserScopedPolicy("userId", false) }
func (PlatformFounderHubDevice) Policy() ent.Policy { return policy.UserScopedPolicy("userId", false) }
func (PlatformFounderHubDeviceCommand) Policy() ent.Policy {
	return policy.UserScopedPolicy("userId", false)
}
func (PlatformFounderHubSettings) Policy() ent.Policy {
	return policy.UserScopedPolicy("userId", false)
}
func (PlatformFounderHubTemplate) Policy() ent.Policy {
	return policy.UserScopedPolicy("userId", false)
}
func (PlatformFounderHubUser) Policy() ent.Policy    { return policy.UserScopedPolicy("userId", true) }
func (PlatformOAuthAccessToken) Policy() ent.Policy  { return policy.UserScopedPolicy("userId", false) }
func (PlatformOAuthConsent) Policy() ent.Policy      { return policy.UserScopedPolicy("userId", false) }
func (PlatformOAuthRefreshToken) Policy() ent.Policy { return policy.UserScopedPolicy("userId", false) }
func (Session) Policy() ent.Policy                   { return policy.UserScopedPolicy("userId", false) }
func (UserPreference) Policy() ent.Policy            { return policy.UserScopedPolicy("userId", true) }

// User identity schema (1).
func (User) Policy() ent.Policy { return policy.UserIdentityPolicy() }

// System-only cryptographic & OAuth client schemas (2).
func (PlatformOAuthClient) Policy() ent.Policy { return policy.SystemOnlyPolicy() }
func (PlatformOAuthJWK) Policy() ent.Policy    { return policy.SystemOnlyPolicy() }

// Authenticated global, join, and infrastructure schemas (11).
func (AuditDrainDelivery) Policy() ent.Policy         { return policy.AuthenticatedGlobalPolicy() }
func (AuditOutbox) Policy() ent.Policy                { return policy.AuthenticatedGlobalPolicy() }
func (GitHubDeliveryRecovery) Policy() ent.Policy     { return policy.AuthenticatedGlobalPolicy() }
func (GitHubInstallation) Policy() ent.Policy         { return policy.AuthenticatedGlobalPolicy() }
func (PermissionGroupMember) Policy() ent.Policy      { return policy.AuthenticatedGlobalPolicy() }
func (PlatformAutoDMOptOut) Policy() ent.Policy       { return policy.AuthenticatedGlobalPolicy() }
func (PlatformFounderHubRevision) Policy() ent.Policy { return policy.AuthenticatedGlobalPolicy() }
func (PlatformSlackInstallation) Policy() ent.Policy  { return policy.AuthenticatedGlobalPolicy() }
func (PlatformSlackPacing) Policy() ent.Policy        { return policy.AuthenticatedGlobalPolicy() }
func (ReleaseAutomationExecutor) Policy() ent.Policy  { return policy.AuthenticatedGlobalPolicy() }
func (ScreenshotCache) Policy() ent.Policy            { return policy.AuthenticatedGlobalPolicy() }

// Standard organization-scoped tenant schemas (138).
func (AgentAuthorization) Policy() ent.Policy              { return policy.TenantPolicy() }
func (AnalyticsAccount) Policy() ent.Policy                { return policy.TenantPolicy() }
func (AnalyticsPost) Policy() ent.Policy                   { return policy.TenantPolicy() }
func (AnalyticsSnapshot) Policy() ent.Policy               { return policy.TenantPolicy() }
func (Asset) Policy() ent.Policy                           { return policy.TenantPolicy() }
func (AttributionEvent) Policy() ent.Policy                { return policy.TenantPolicy() }
func (AudienceSubscriber) Policy() ent.Policy              { return policy.TenantPolicy() }
func (AuditDrain) Policy() ent.Policy                      { return policy.TenantPolicy() }
func (BillingEntitlementEvent) Policy() ent.Policy         { return policy.TenantPolicy() }
func (BrandKit) Policy() ent.Policy                        { return policy.TenantPolicy() }
func (BrandProfile) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (CalendarMutation) Policy() ent.Policy                { return policy.TenantPolicy() }
func (CalendarNote) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (Campaign) Policy() ent.Policy                        { return policy.TenantPolicy() }
func (CampaignAsset) Policy() ent.Policy                   { return policy.TenantPolicy() }
func (CampaignPlan) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (CampaignPost) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (CampaignRevision) Policy() ent.Policy                { return policy.TenantPolicy() }
func (CaptureActionCache) Policy() ent.Policy              { return policy.TenantPolicy() }
func (CaptureAttempt) Policy() ent.Policy                  { return policy.TenantPolicy() }
func (CaptureAuthAttempt) Policy() ent.Policy              { return policy.TenantPolicy() }
func (CaptureAuthRecipeVersion) Policy() ent.Policy        { return policy.TenantPolicy() }
func (CaptureEmailAuthConfig) Policy() ent.Policy          { return policy.TenantPolicy() }
func (CaptureInboundReceipt) Policy() ent.Policy           { return policy.TenantPolicy() }
func (CaptureJob) Policy() ent.Policy                      { return policy.TenantPolicy() }
func (CaptureQualityReport) Policy() ent.Policy            { return policy.TenantPolicy() }
func (CaptureRecipe) Policy() ent.Policy                   { return policy.TenantPolicy() }
func (ChannelConnection) Policy() ent.Policy               { return policy.TenantPolicy() }
func (CommunicationAttempt) Policy() ent.Policy            { return policy.TenantPolicy() }
func (CommunicationRecipient) Policy() ent.Policy          { return policy.TenantPolicy() }
func (ContentAngle) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (ContentBatch) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (ContentBatchItem) Policy() ent.Policy                { return policy.TenantPolicy() }
func (ContentBatchRun) Policy() ent.Policy                 { return policy.TenantPolicy() }
func (ContentDraft) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (ContentDraftFinisher) Policy() ent.Policy            { return policy.TenantPolicy() }
func (ContentDraftRevision) Policy() ent.Policy            { return policy.TenantPolicy() }
func (ContentDraftTag) Policy() ent.Policy                 { return policy.TenantPolicy() }
func (ContentPillar) Policy() ent.Policy                   { return policy.TenantPolicy() }
func (Conversation) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (ConversationMessage) Policy() ent.Policy             { return policy.TenantPolicy() }
func (CreativeTemplate) Policy() ent.Policy                { return policy.TenantPolicy() }
func (CreativeVariant) Policy() ent.Policy                 { return policy.TenantPolicy() }
func (CrossAccountQuote) Policy() ent.Policy               { return policy.TenantPolicy() }
func (CustomerCommunication) Policy() ent.Policy           { return policy.TenantPolicy() }
func (DeploymentEvent) Policy() ent.Policy                 { return policy.TenantPolicy() }
func (Design) Policy() ent.Policy                          { return policy.TenantPolicy() }
func (EngagementOpportunity) Policy() ent.Policy           { return policy.TenantPolicy() }
func (EngagementTopic) Policy() ent.Policy                 { return policy.TenantPolicy() }
func (EnrichmentRecord) Policy() ent.Policy                { return policy.TenantPolicy() }
func (EvidenceSource) Policy() ent.Policy                  { return policy.TenantPolicy() }
func (EvidenceVersion) Policy() ent.Policy                 { return policy.TenantPolicy() }
func (FeatureFlagSource) Policy() ent.Policy               { return policy.TenantPolicy() }
func (FrontendActivation) Policy() ent.Policy              { return policy.TenantPolicy() }
func (FrontendObservation) Policy() ent.Policy             { return policy.TenantPolicy() }
func (FrontendSource) Policy() ent.Policy                  { return policy.TenantPolicy() }
func (GitHubInstallStart) Policy() ent.Policy              { return policy.TenantPolicy() }
func (GitHubObservation) Policy() ent.Policy               { return policy.TenantPolicy() }
func (GitHubProductionPolicy) Policy() ent.Policy          { return policy.TenantPolicy() }
func (GitHubRecoveryScan) Policy() ent.Policy              { return policy.TenantPolicy() }
func (GrowthBrief) Policy() ent.Policy                     { return policy.TenantPolicy() }
func (IdealCustomerProfile) Policy() ent.Policy            { return policy.TenantPolicy() }
func (IntegrationConnection) Policy() ent.Policy           { return policy.TenantPolicy() }
func (Invitation) Policy() ent.Policy                      { return policy.TenantPolicy() }
func (KitArtifactRevision) Policy() ent.Policy             { return policy.TenantPolicy() }
func (KitExport) Policy() ent.Policy                       { return policy.TenantPolicy() }
func (KitRevision) Policy() ent.Policy                     { return policy.TenantPolicy() }
func (LaunchRun) Policy() ent.Policy                       { return policy.TenantPolicy() }
func (Member) Policy() ent.Policy                          { return policy.TenantPolicy() }
func (OnboardingRun) Policy() ent.Policy                   { return policy.TenantPolicy() }
func (OutboxEvent) Policy() ent.Policy                     { return policy.TenantPolicy() }
func (PageKnowledge) Policy() ent.Policy                   { return policy.TenantPolicy() }
func (PermissionGroup) Policy() ent.Policy                 { return policy.TenantPolicy() }
func (PlatformAppConnection) Policy() ent.Policy           { return policy.TenantPolicy() }
func (PlatformAutoDMCampaign) Policy() ent.Policy          { return policy.TenantPolicy() }
func (PlatformAutoDMDelivery) Policy() ent.Policy          { return policy.TenantPolicy() }
func (PlatformAutoDMRecipient) Policy() ent.Policy         { return policy.TenantPolicy() }
func (PlatformCaptureSecret) Policy() ent.Policy           { return policy.TenantPolicy() }
func (PlatformCreativeSet) Policy() ent.Policy             { return policy.TenantPolicy() }
func (PlatformCreativeSetVersion) Policy() ent.Policy      { return policy.TenantPolicy() }
func (PlatformDraftImport) Policy() ent.Policy             { return policy.TenantPolicy() }
func (PlatformEnvironmentProfile) Policy() ent.Policy      { return policy.TenantPolicy() }
func (PlatformNotificationDelivery) Policy() ent.Policy    { return policy.TenantPolicy() }
func (PlatformNotificationInbox) Policy() ent.Policy       { return policy.TenantPolicy() }
func (PlatformNotificationPreference) Policy() ent.Policy  { return policy.TenantPolicy() }
func (PlatformNotificationSeenAction) Policy() ent.Policy  { return policy.TenantPolicy() }
func (PlatformSignupSource) Policy() ent.Policy            { return policy.TenantPolicy() }
func (PlatformSlackConnection) Policy() ent.Policy         { return policy.TenantPolicy() }
func (PlatformSlackPersonalConnection) Policy() ent.Policy { return policy.TenantPolicy() }
func (PlatformSocialMention) Policy() ent.Policy           { return policy.TenantPolicy() }
func (PlatformSocialObservation) Policy() ent.Policy       { return policy.TenantPolicy() }
func (PlatformWorkspaceCreation) Policy() ent.Policy       { return policy.TenantPolicy() }
func (PostAutomationRun) Policy() ent.Policy               { return policy.TenantPolicy() }
func (PostDeletion) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (PrivateRunnerNode) Policy() ent.Policy               { return policy.TenantPolicy() }
func (ProductProfile) Policy() ent.Policy                  { return policy.TenantPolicy() }
func (ProductSurface) Policy() ent.Policy                  { return policy.TenantPolicy() }
func (Project) Policy() ent.Policy                         { return policy.TenantPolicy() }
func (ProjectVersion) Policy() ent.Policy                  { return policy.TenantPolicy() }
func (PublicationAttempt) Policy() ent.Policy              { return policy.TenantPolicy() }
func (Release) Policy() ent.Policy                         { return policy.TenantPolicy() }
func (ReleaseAutomation) Policy() ent.Policy               { return policy.TenantPolicy() }
func (ReleaseAutomationNode) Policy() ent.Policy           { return policy.TenantPolicy() }
func (ReleaseAutomationRun) Policy() ent.Policy            { return policy.TenantPolicy() }
func (ReleaseAutomationVersion) Policy() ent.Policy        { return policy.TenantPolicy() }
func (ReleaseClaim) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (ReleaseDocument) Policy() ent.Policy                 { return policy.TenantPolicy() }
func (ReleaseKit) Policy() ent.Policy                      { return policy.TenantPolicy() }
func (ReleaseReadiness) Policy() ent.Policy                { return policy.TenantPolicy() }
func (ReleaseSourceBinding) Policy() ent.Policy            { return policy.TenantPolicy() }
func (ReleaseSourceEvent) Policy() ent.Policy              { return policy.TenantPolicy() }
func (ReleaseSpec) Policy() ent.Policy                     { return policy.TenantPolicy() }
func (ScheduledPost) Policy() ent.Policy                   { return policy.TenantPolicy() }
func (ShareLink) Policy() ent.Policy                       { return policy.TenantPolicy() }
func (ShortLink) Policy() ent.Policy                       { return policy.TenantPolicy() }
func (SocialInboxReply) Policy() ent.Policy                { return policy.TenantPolicy() }
func (SocialOAuthStart) Policy() ent.Policy                { return policy.TenantPolicy() }
func (SocialSet) Policy() ent.Policy                       { return policy.TenantPolicy() }
func (SocialSetWritingSample) Policy() ent.Policy          { return policy.TenantPolicy() }
func (SourceApp) Policy() ent.Policy                       { return policy.TenantPolicy() }
func (SourceChange) Policy() ent.Policy                    { return policy.TenantPolicy() }
func (StorePublishingCredential) Policy() ent.Policy       { return policy.TenantPolicy() }
func (StoreReview) Policy() ent.Policy                     { return policy.TenantPolicy() }
func (StoreReviewComment) Policy() ent.Policy              { return policy.TenantPolicy() }
func (SupportAccessGrant) Policy() ent.Policy              { return policy.TenantPolicy() }
func (SurfaceCapture) Policy() ent.Policy                  { return policy.TenantPolicy() }
func (SwipeItem) Policy() ent.Policy                       { return policy.TenantPolicy() }
func (UserAutomationEmailLog) Policy() ent.Policy          { return policy.TenantPolicy() }
func (VideoTranscodeJob) Policy() ent.Policy               { return policy.TenantPolicy() }
func (WebhookDelivery) Policy() ent.Policy                 { return policy.TenantPolicy() }
func (WebhookSubscription) Policy() ent.Policy             { return policy.TenantPolicy() }
func (WeeklyDigestConfig) Policy() ent.Policy              { return policy.TenantPolicy() }
func (WeeklyDigestRun) Policy() ent.Policy                 { return policy.TenantPolicy() }
func (WorkspaceAddon) Policy() ent.Policy                  { return policy.TenantPolicy() }
func (WorkspaceCreditGrant) Policy() ent.Policy            { return policy.TenantPolicy() }
func (WorkspaceDeletion) Policy() ent.Policy               { return policy.TenantPolicy() }
func (WorkspaceGitHubInstallation) Policy() ent.Policy     { return policy.TenantPolicy() }
func (XLinkPostUsage) Policy() ent.Policy                  { return policy.TenantPolicy() }
