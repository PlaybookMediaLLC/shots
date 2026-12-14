package httpapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/authstore"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/founderhub"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/githubapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/httpguard"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releasefacts"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialapi"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialplatform"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalpublishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/whitelabel"
)

type Store interface {
	Ping(context.Context) error
	AuthorizePublishing(context.Context, string, string, string) error
	AuthorizeConnections(context.Context, string, string, string) error
	AuthorizeAPIKeyScope(context.Context, string, string, string) error
	Binding(context.Context, string) (*ent.SocialTenantBinding, error)
	StartOAuth(context.Context, publishing.Actor, string, string, string, string, publishing.OAuthStartOptions) error
	PrepareOAuth(context.Context, publishing.Actor, string, string, publishing.OAuthStartOptions) (string, error)
	AuthorizeSession(context.Context, string, string) (*ent.Session, error)
	ResolveOAuthContext(context.Context, string, string, string, string) (*publishing.OAuthContext, error)
	ClaimOAuthExchange(context.Context, publishing.Actor, string, string, string) (*schema.SocialOAuthExchange, error)
	SaveOAuthExchange(context.Context, publishing.Actor, string, string, string, schema.SocialOAuthExchange) error
	OAuthStart(context.Context, publishing.Actor, string, string, string, *string) (*ent.SocialOAuthStart, error)
	RememberInstagramIntegration(context.Context, publishing.Actor, string, string, string, ...string) error
	FinishOAuth(context.Context, publishing.Actor, string, string, string, string) (*ent.ChannelConnection, error)
	CreateConnection(context.Context, publishing.Actor, publishing.CreateConnectionInput) (*ent.ChannelConnection, error)
	ListConnections(context.Context, string) ([]*ent.ChannelConnection, error)
	SetConnectionProfile(ctx context.Context, id, name, handle, avatar string) (*ent.ChannelConnection, error)
	CreateScheduledPost(context.Context, publishing.Actor, publishing.CreateScheduledPostInput) (publishing.CreateScheduledPostResult, error)
	ListScheduledPosts(context.Context, string, string, int) ([]*ent.ScheduledPost, error)
	CancelScheduledPost(context.Context, publishing.Actor, string) (*ent.ScheduledPost, error)
}

type DestinationVerifier interface {
	VerifyDestination(context.Context, socialapi.VerifyDestinationInput) error
	BeginOAuth(context.Context, socialapi.BeginOAuthInput) (string, error)
}

type WorkflowScheduler interface {
	Cancel(context.Context, string) error
	Ping(context.Context) error
	Start(context.Context, temporalpublishing.ScheduleInput) error
}

type ConfigurationStore interface {
	PlanAnalyzeStore
	VoiceStore
	VoiceCommandStore
	ProjectStore
	CreativeSetStore
	ContentDraftStore
	ContentDraftPlatformStore
	ContentBatchStore
	SettingsPlatformStore
	AudienceGrowthStore
	WebhookStore
	LibraryStore
	SharingStore
	GetCampaignAsset(context.Context, product.Actor, string, string) (*product.CampaignAssetLink, error)
	LinkCampaignAsset(context.Context, product.Actor, string, string, product.LinkCampaignAssetInput) (*product.CampaignAssetLink, error)
	CreateCampaignPublishDraft(context.Context, product.Actor, string, product.CampaignPublishDraftInput) (*product.ContentDraftRecord, error)
	SaveCampaignCopy(context.Context, product.Actor, string, product.SaveCampaignCopyInput) error
	ReplaceDesign(context.Context, product.Actor, string, product.ReplaceDesignInput) error
	GetLaunchCampaign(context.Context, product.Actor, string) (*product.LaunchCampaign, error)
	GetLaunchBrand(context.Context, product.Actor) (*ent.BrandKit, *ent.BrandProfile, error)
	ListLaunchSpecs(context.Context, product.Actor, string) ([]product.LaunchSpec, error)
	GetLaunchSpec(context.Context, product.Actor, string) (*product.LaunchSpec, error)
	SaveLaunchSpec(context.Context, product.Actor, string, product.SaveLaunchSpecInput) (*product.LaunchSpec, error)
	ApproveLaunchSpec(context.Context, product.Actor, string) (*product.LaunchSpec, error)
	ListLaunchPlans(context.Context, product.Actor, string) ([]product.LaunchPlan, error)
	GetLaunchPlan(context.Context, product.Actor, string, string) (*product.LaunchPlan, error)
	SaveLaunchPlan(context.Context, product.Actor, string, product.SaveLaunchPlanInput) (*product.LaunchPlan, error)
	ApproveLaunchPlan(context.Context, product.Actor, string) (*product.LaunchPlan, error)
	SaveLaunchPosts(context.Context, product.Actor, string, product.SaveLaunchPostsInput) (*product.LaunchPostsResult, error)
	CreateLaunchRevision(context.Context, product.Actor, string, product.CreateLaunchRevisionInput) (*product.LaunchRevision, error)
	ListLaunchRevisions(context.Context, product.Actor, string) ([]product.LaunchRevision, error)
	GetLaunchRevision(context.Context, product.Actor, string) (*product.LaunchRevision, error)
	ApplyLaunchRevision(context.Context, product.Actor, string, product.ApplyLaunchRevisionInput) (*product.LaunchRevisionApplied, error)
	DiscardLaunchRevision(context.Context, product.Actor, string) (*product.LaunchRevision, error)
	SetLaunchDesignCritique(context.Context, product.Actor, string, map[string]any) error
	GetLaunchPreferences(context.Context, product.Actor) (*product.LaunchPreferenceExamples, error)
	StartLaunchRun(context.Context, product.Actor, string, string) (*product.LaunchRunRecord, error)
	FinishLaunchRun(context.Context, product.Actor, string, product.FinishLaunchRunInput) error
	HeartbeatLaunchRun(context.Context, product.Actor, string) (bool, error)
	CancelLaunchRun(context.Context, product.Actor, string) (bool, error)
	GetLaunchRun(context.Context, product.Actor, string) (*product.LaunchRunRecord, error)
	ListLaunchRuns(context.Context, product.Actor, string) ([]product.LaunchRunRecord, error)
	StartAgentRun(context.Context, product.Actor, product.StartAgentRunInput) (*product.LaunchRunRecord, error)
	AppendLaunchRunStep(context.Context, product.Actor, string, product.LaunchRunStepInput) (*product.LaunchRunStepRecord, error)
	ListLaunchRunSteps(context.Context, product.Actor, string) ([]product.LaunchRunStepRecord, error)
	CreateConversation(context.Context, product.Actor, product.CreateConversationInput) (*product.ConversationRecord, error)
	ListConversations(context.Context, product.Actor, product.ListConversationsInput) ([]product.ConversationRecord, error)
	GetConversation(context.Context, product.Actor, string) (*product.ConversationDetail, error)
	GetConversationView(context.Context, product.Actor, string) (*product.ConversationView, error)
	AppendConversationMessage(context.Context, product.Actor, string, product.AppendConversationMessageInput) (*product.ConversationMessageRecord, error)
	UpdateConversation(context.Context, product.Actor, string, product.UpdateConversationInput) (*product.ConversationRecord, error)
	ListAssistantThreads(context.Context, product.Actor) ([]product.AssistantThreadRecord, error)
	GetAssistantThread(context.Context, product.Actor, string) (*product.AssistantThreadRecord, error)
	SaveAssistantThread(context.Context, product.Actor, string, product.SaveAssistantThreadInput) (*product.AssistantThreadRecord, error)
	DeleteAssistantThread(context.Context, product.Actor, string) error
	ListAuditDrains(context.Context, product.Actor) ([]product.AuditDrainRecord, error)
	CreateAuditDrain(context.Context, product.Actor, product.CreateAuditDrainInput, product.AuditRequest) (*product.AuditDrainRecord, error)
	DeleteAuditDrain(context.Context, product.Actor, string, product.AuditRequest) error
	GetAuditRetention(context.Context, product.Actor) (*product.AuditRetention, error)
	UpdateAuditRetention(context.Context, product.Actor, product.AuditRetention, product.AuditRequest) (*product.AuditRetention, error)
	ListPermissionGroups(context.Context, product.Actor) ([]product.PermissionGroupRecord, error)
	CreatePermissionGroup(context.Context, product.Actor, product.PermissionGroupInput, product.AuditRequest) (*product.PermissionGroupRecord, error)
	UpdatePermissionGroup(context.Context, product.Actor, string, product.PermissionGroupInput, product.AuditRequest) (*product.PermissionGroupRecord, error)
	DeletePermissionGroup(context.Context, product.Actor, string, product.AuditRequest) error
	SetPermissionGroupMembers(context.Context, product.Actor, string, []string, product.AuditRequest) (*product.PermissionGroupRecord, error)
	GetWhitelabel(context.Context, product.Actor) (*whitelabel.Settings, error)
	UpdateWhitelabel(context.Context, product.Actor, whitelabel.Settings, product.AuditRequest) (*whitelabel.Settings, error)
	GetWebhookSource(context.Context, string) (*product.WebhookSource, error)
	IngestSourceRelease(context.Context, product.Actor, product.IngestSourceReleaseInput) (*product.SourceReleaseIngest, error)
	CollectSourceChange(context.Context, product.Actor, product.CollectSourceChangeInput) (*product.SourceChangeCollect, error)
	IngestDeployment(context.Context, product.Actor, product.IngestDeploymentInput) (*product.DeploymentIngest, error)
	StartGitHubInstall(context.Context, product.Actor) (string, error)
	CompleteGitHubInstall(context.Context, product.Actor, string, string, int64) (*product.GitHubInstallationLink, error)
	ListGitHubInstallations(context.Context, string) ([]product.GitHubInstallationLink, error)
	UnlinkGitHubInstallation(context.Context, product.Actor, string) error
	GitHubRepositories(context.Context, product.Actor, string) ([]githubapp.Repository, error)
	GitHubSources(context.Context, int64, string) ([]*product.WebhookSource, error)
	RecordGitHubInstallation(context.Context, githubapp.Installation) error
	SetGitHubInstallationStatus(context.Context, int64, product.GitHubInstallationStatus) (int, error)
	RemoveGitHubRepositories(context.Context, int64, []string) (int, error)
	ReplayOutboxEvent(context.Context, string) error
	SyncWorkspaceEntitlement(context.Context, product.EntitlementSyncInput) (*product.EntitlementSyncResult, error)
	SyncWorkspaceAddon(context.Context, product.AddonSyncInput) (*product.AddonSyncResult, error)
	GrantWorkspaceCredits(context.Context, product.CreditGrantInput) (*product.CreditGrantResult, error)
	GetWorkspaceEntitlement(context.Context, product.Actor) (*product.WorkspaceEntitlementRecord, error)
	ListAnnouncements(context.Context, product.Actor, int) ([]product.AnnouncementListItem, error)
	GetAudienceReach(context.Context, product.Actor) (int, error)
	ScheduleAnnouncement(context.Context, product.Actor, product.ScheduleAnnouncementInput) (*product.AnnouncementSchedule, error)
	ScheduleEmailBroadcast(context.Context, product.Actor, product.ScheduleBroadcastInput) (*product.AnnouncementSchedule, error)
	CancelAnnouncement(context.Context, product.Actor, string) (bool, error)
	ListAudienceSubscribers(context.Context, product.Actor, bool, int) ([]product.AudienceSubscriberRecord, error)
	AddAudienceSubscribers(context.Context, product.Actor, []product.AudienceSubscriberInput) (*product.AudienceAddition, error)
	UnsubscribeAudienceMember(context.Context, product.Actor, string) error
	GetScreenshotCache(context.Context, string) (*product.ScreenshotCacheEntry, error)
	GetScreenshotCacheObject(context.Context, string) ([]byte, error)
	PutScreenshotCacheObject(context.Context, string, []byte) error
	PutScreenshotCache(context.Context, string, product.ScreenshotCacheInput) (*product.ScreenshotCacheEntry, error)
	DeleteScreenshotCache(context.Context, string) error
	ListScreenshotCache(context.Context, product.ScreenshotCacheFilter) ([]product.ScreenshotCacheEntry, error)
	PurgeScreenshotCache(context.Context, product.ScreenshotCacheFilter) (int, error)
	FindAssets(context.Context, product.Actor, []string, string) ([]product.RenderAsset, error)
	FindDesignRender(context.Context, product.Actor, string) (*product.RenderAsset, error)
	ExecuteAuthStore(context.Context, authstore.Request) (*authstore.Result, error)
	RecordAuthEvent(context.Context, product.AuthEvent) error
	AppendAuditEvent(context.Context, product.Actor, product.AuditEventInput) error
	WorkspaceOperational(context.Context, string) (bool, error)
	RequireSeat(context.Context, string, bool) error
	RequireChannel(context.Context, string, string) error
	Authorize(context.Context, product.Actor) error
	AuthorizeRead(context.Context, product.Actor) error
	AuthorizeSession(context.Context, product.Actor) error
	GetFounderHubSession(context.Context, product.Actor) (*product.FounderHubSession, error)
	AuthorizeFounderHubSession(context.Context, product.Actor) (*product.FounderHubAuthorization, error)
	GetFounderHubSettingsAccount(context.Context, product.Actor) (*product.FounderHubSettingsAccount, error)
	ListFounderHubSettings(context.Context, product.Actor) ([]product.FounderHubSettings, error)
	ListFounderHubTemplates(context.Context, product.Actor, string, bool, string) (*product.FounderHubTemplatePage, error)
	FounderHubResourceAction(context.Context, product.Actor, product.FounderHubResourceAction) (json.RawMessage, error)
	ListFounderHubCRMConnections(context.Context, product.Actor) ([]product.FounderHubCRMConnection, error)
	FounderHubCRMConfigured() bool
	RegisterFounderHubCRMConnection(context.Context, product.Actor, product.FounderHubCRMRegisterInput) error
	CreateFounderHubCRMConnectSession(context.Context, product.Actor, product.FounderHubCRMConnectInput) (*product.FounderHubCRMConnectSession, error)
	DeleteFounderHubCRMConnection(context.Context, product.Actor, string, string) error
	FounderHubShareWorkspaces(context.Context, product.Actor) ([]product.FounderHubShareWorkspace, error)
	UpdateFounderHubTemplate(context.Context, product.Actor, string, product.FounderHubTemplateUpdate) (*product.FounderHubTemplate, error)
	UpdateFounderHubSettings(context.Context, product.Actor, product.FounderHubSettingsUpdate) (*product.FounderHubSettings, error)
	ListFounderHubDevices(context.Context, product.Actor) ([]product.FounderHubDevice, error)
	ReportFounderHubDevice(context.Context, product.Actor, product.FounderHubDeviceReportInput) ([]product.FounderHubDeviceCommand, error)
	CreateFounderHubDeviceCommand(context.Context, product.Actor, founderhub.DeviceCommandInput) (*product.FounderHubDeviceCommand, error)
	GetFounderHubDeviceCommand(context.Context, product.Actor, string) (*product.FounderHubDeviceCommand, error)
	FinishFounderHubDeviceCommand(context.Context, product.Actor, string, product.FounderHubDeviceCommandResult) (*product.FounderHubDeviceCommand, error)
	GetFounderHubKeySession(context.Context, product.Actor) (*product.FounderHubSession, error)
	GetFounderHubConnectorSession(context.Context, product.Actor, string) (*product.FounderHubSession, error)
	GetFounderHubProfile(context.Context, string) (*product.FounderHubProfile, error)
	GetFounderHubAccountSnapshot(context.Context, string) (*product.FounderHubAccountSnapshot, error)
	GetFounderHubWorkspaceSnapshot(context.Context, string) (*product.FounderHubWorkspaceSnapshot, error)
	ListFounderHubWorkspaces(context.Context, string, int) (*product.FounderHubWorkspacesPage, error)
	ListFounderHubChanges(context.Context, int64, int) (*product.FounderHubChangesPage, error)
	FounderHubReferralSummary(context.Context, product.Actor) (json.RawMessage, error)
	ClaimFounderHubReferral(context.Context, product.Actor, string) (*product.FounderHubReferralClaim, error)
	RevokeFounderHubSession(context.Context, product.Actor) error
	AuthorizeSensitive(context.Context, product.Actor) error
	ListBrandKits(context.Context, string) ([]*ent.BrandKit, error)
	CreateBrandKit(context.Context, product.Actor, product.CreateBrandKitInput) (*ent.BrandKit, error)
	GetBrandProfile(context.Context, string) (*ent.BrandProfile, error)
	UpsertBrandProfile(context.Context, product.Actor, product.UpsertBrandProfileInput) (*ent.BrandProfile, error)
	GetProductProfile(context.Context, product.Actor) (*product.ProductProfileRecord, error)
	UpsertProductProfile(context.Context, product.Actor, product.UpsertProductProfileInput) (*product.ProductProfileRecord, error)
	GetIdealCustomerProfile(context.Context, product.Actor) (*product.IdealCustomerProfileRecord, error)
	UpsertIdealCustomerProfile(context.Context, product.Actor, product.UpsertIdealCustomerProfileInput) (*product.IdealCustomerProfileRecord, error)
	GetOnboardingRun(context.Context, product.Actor, string) (*product.OnboardingRunRecord, error)
	LatestOnboardingRun(context.Context, product.Actor) (*product.OnboardingRunRecord, error)
	ListOnboardingEnrichment(context.Context, product.Actor, string) ([]product.EnrichmentRecordRecord, error)
	CreateSourceApp(context.Context, product.Actor, product.CreateSourceAppInput) (*ent.SourceApp, error)
	UpdateSourceApp(context.Context, product.Actor, string, product.UpdateSourceAppInput) (*ent.SourceApp, error)
	ListProductSurfaces(context.Context, string) ([]*ent.ProductSurface, error)
	CreateProductSurface(context.Context, product.Actor, product.CreateProductSurfaceInput) (*ent.ProductSurface, error)
	UpdateProductSurface(context.Context, product.Actor, string, product.UpdateProductSurfaceInput) (*ent.ProductSurface, error)
	DeleteProductSurface(context.Context, product.Actor, string) error
	FindSurfacesForFeature(context.Context, product.Actor, product.FindSurfacesInput) ([]product.SurfaceMatch, error)
	ListSurfaceCaptures(context.Context, product.Actor, string) ([]product.SurfaceCaptureRecord, error)
	RecordSurfaceCapture(context.Context, product.Actor, string, product.RecordSurfaceCaptureInput) (*product.SurfaceCaptureRecord, error)
	CreateWorkspace(context.Context, product.Actor, product.CreateWorkspaceInput) (*product.Workspace, error)
	ListWorkspaces(context.Context, product.Actor) ([]product.ListedWorkspace, error)
	SetActiveWorkspace(context.Context, product.Actor, string) error
	GetWorkspace(context.Context, string) (*product.Workspace, error)
	UpdateWorkspace(context.Context, product.Actor, product.UpdateWorkspaceInput) (*product.Workspace, error)
	UpdateWorkspaceAISettings(context.Context, product.Actor, product.UpdateWorkspaceAISettingsInput) (*product.Workspace, error)
	UpdateWorkspacePublishingSettings(context.Context, product.Actor, product.UpdateWorkspacePublishingSettingsInput) (*product.Workspace, error)
	GetWeeklyGoalProgress(context.Context, product.Actor, string) (*product.WeeklyGoalProgress, error)
	GetWorkspaceAIProviderKey(context.Context, product.Actor) (*string, error)
	ListMembers(context.Context, string) ([]product.WorkspaceMember, error)
	ListInvitations(context.Context, string) ([]product.WorkspaceInvitation, error)
	UpdateMemberRole(context.Context, product.Actor, string, string) (*product.WorkspaceMember, error)
	RemoveMember(context.Context, product.Actor, string) (*product.WorkspaceMember, error)
	LeaveWorkspace(context.Context, product.Actor) (*product.WorkspaceMember, error)
	TransferOwnership(context.Context, product.Actor, string) error
	RequestDeletion(context.Context, product.Actor, string) (*ent.WorkspaceDeletion, error)
	CancelDeletion(context.Context, product.Actor) (*ent.WorkspaceDeletion, error)
	InviteMember(context.Context, product.Actor, string, string) (*product.InvitationDetail, error)
	ResendInvitation(context.Context, product.Actor, string) (*product.InvitationDetail, error)
	RevokeInvitation(context.Context, product.Actor, string) error
	CancelInvitation(context.Context, product.Actor, string) (*product.RecipientInvitation, error)
	GetRecipientInvitation(context.Context, product.Actor, string) (*product.RecipientInvitation, error)
	RespondInvitation(context.Context, product.Actor, string, string) (*product.InvitationResponse, error)
	Bootstrap(context.Context, product.Actor) (*product.BootstrapSnapshot, error)
	PageAccess(context.Context, product.Actor) (*product.PageAccessSnapshot, error)
	GetCurrentUser(context.Context, product.Actor) (*product.CurrentUser, error)
	GetActiveAccess(context.Context, product.Actor) (*product.ActiveAccess, error)
	VerifySupportGrant(context.Context, product.Actor, string, string) (*product.SupportGrantAccess, error)
	RequireEnterpriseFeature(context.Context, product.Actor, string) error
	ListAssets(context.Context, product.Actor, product.AssetListOptions) (*product.AssetPage, error)
	DeleteAsset(context.Context, product.Actor, string) (product.AssetDeletionResult, error)
	SignAssetUpload(context.Context, product.Actor, product.AssetUploadInput) (*product.AssetUploadResult, error)
	CompleteAssetUpload(context.Context, product.Actor, string, *string, ...string) (*product.AssetRecord, error)
	SignAssetUploadParts(context.Context, product.Actor, string, []int) (*product.AssetUploadParts, error)
	SignAssetDownload(context.Context, product.Actor, string) (string, error)
	SignAssetDownloads(context.Context, product.Actor, []string) (map[string]string, error)
	ReadAsset(context.Context, product.Actor, string) ([]byte, string, error)
	ReadAssetDownload(context.Context, string, string, string) ([]byte, string, error)
	StoreGeneratedAsset(context.Context, product.Actor, product.GeneratedAssetInput) (*product.GeneratedAssetRecord, error)
	ConsumeWorkspaceQuota(context.Context, product.Actor, string, int) (int, error)
	CreateScheduledPost(context.Context, product.Actor, publishing.CreateScheduledPostInput) (publishing.CreateScheduledPostResult, error)
	ListReleases(context.Context, product.Actor, int, ...string) ([]product.ReleaseListItem, error)
	GetRelease(context.Context, product.Actor, string) (*product.ReleaseDetail, error)
	CreateReleaseEvidence(context.Context, product.Actor, string, string, product.CreateReleaseEvidenceInput) (*product.ReadinessMutation, error)
	LinkReleaseEvidence(context.Context, product.Actor, string, string, product.LinkReleaseEvidenceInput) (*product.ReadinessMutation, error)
	ChangeEvidenceAccess(context.Context, product.Actor, string, string, product.ChangeEvidenceAccessInput) (*product.ReadinessMutation, error)
	SaveReleaseClaim(context.Context, product.Actor, string, string, product.SaveReleaseClaimInput) (*product.ReadinessMutation, error)
	SetClaimSupports(context.Context, product.Actor, string, string, string, product.SetClaimSupportsInput) (*product.ReadinessMutation, error)
	VerifyReleaseClaim(context.Context, product.Actor, string, string, string, product.VerifyReleaseClaimInput) (*product.ReadinessMutation, error)
	ImportReleaseSpecClaims(context.Context, product.Actor, string, string, product.ImportReleaseSpecInput) (*product.ReadinessMutation, error)
	ListReleaseEvidence(context.Context, product.Actor, string, string) (*product.ReleaseEvidencePage, error)
	ListReleaseClaims(context.Context, product.Actor, string, string) (*product.ReleaseClaimsPage, error)
	CreateReleaseKitRevision(context.Context, product.Actor, string, string, product.CreateReleaseKitInput) (*product.ReadinessMutation, error)
	PrepareReleaseKit(context.Context, product.Actor, string, string, string, product.PrepareReleaseKitInput) (*product.ReadinessMutation, error)
	DecideReleaseKit(context.Context, product.Actor, string, string, string, product.DecideReleaseKitInput) (*product.ReadinessMutation, error)
	RequestKitExport(context.Context, product.Actor, string, string, string, product.RequestKitExportInput) (*product.ReadinessMutation, error)
	GetReleaseKit(context.Context, product.Actor, string, string) (*product.ReleaseKitDetail, error)
	ReadKitExportDownload(context.Context, string, string, string, string) ([]byte, error)
	GetKitArtifactPreview(context.Context, product.Actor, string, string, string) (*product.KitArtifactPreview, error)
	GetKitExport(context.Context, product.Actor, string, string, bool) (*product.KitExportRecord, error)
	GetReleaseQualification(context.Context, product.Actor, string) (*product.ReleaseQualificationDetail, error)
	GetQualificationRevision(context.Context, product.Actor, string, string) (*product.QualificationRevision, error)
	CreateQualificationRevision(context.Context, product.Actor, string, string, product.CreateQualificationInput) (*releasefacts.Result, error)
	DecideQualification(context.Context, product.Actor, string, string, product.DecideQualificationInput) (*releasefacts.Result, error)
	ListReleaseSources(context.Context, product.Actor, string, string) (*product.ReleaseSourcePage, error)
	GetReleaseSourceHistory(context.Context, product.Actor, string, string) (*product.ReleaseSourceHistory, error)
	SelectReleaseSources(context.Context, product.Actor, string, product.SelectReleaseSourcesInput) (*product.ReleaseSourceSelection, error)
	GetReleaseLineage(context.Context, product.Actor, string, string) (*product.ReleaseLineageHistory, error)
	MergeRelease(context.Context, product.Actor, string, string, product.MergeReleaseInput) (*product.ReleaseLineageResult, error)
	SplitRelease(context.Context, product.Actor, string, string, product.SplitReleaseInput) (*product.ReleaseLineageResult, error)
	CreateRelease(context.Context, product.Actor, product.CreateReleaseInput) (*product.ReleaseCreation, error)
	UpdateRelease(context.Context, product.Actor, string, product.UpdateReleaseInput) (*product.ReleaseDetail, error)
	ListCampaigns(context.Context, product.Actor, ...product.CampaignListFilter) ([]product.CampaignItem, error)
	ListPendingApprovals(context.Context, product.Actor, int, string) (*product.ApprovalPage, error)
	DescribeAgentClient(context.Context, product.Actor, product.AgentAuthorizationRequest) (*product.AgentConsent, error)
	ApproveAgentAccess(context.Context, product.Actor, product.AgentAuthorizationRequest) (*product.AgentAuthorizationCode, error)
	RevokeAgentClient(context.Context, product.Actor, product.RevokeAgentClientInput) (*product.RevokeAgentClientResult, error)
	GetCurrentAPIKeyInfo(context.Context, product.Actor) (*product.CurrentAPIKeyInfo, error)
	GetCampaign(context.Context, product.Actor, string) (*product.CampaignDetail, error)
	CreateCampaign(context.Context, product.Actor, product.CreateCampaignInput) (*product.CampaignDetail, error)
	TransitionCampaign(context.Context, product.Actor, string, string) (*product.CampaignTransition, error)
	TransitionCampaignPosts(context.Context, product.Actor, string, product.CampaignPostDecision) (*product.CampaignPostTransition, error)
	ScheduleCampaignPost(context.Context, product.Actor, string, string, product.ScheduleCampaignPostInput) (*product.ScheduleCampaignPostResult, error)
	UpdateCampaignPost(context.Context, product.Actor, string, string, product.UpdateCampaignPostInput) (*product.CampaignPostItem, error)
	CreateDesign(context.Context, product.Actor, product.CreateDesignInput) (*product.DesignRecord, error)
	CreateStoreReview(context.Context, product.Actor, product.CreateStoreReviewInput) (*product.StoreReviewRecord, error)
	ListStoreReviews(context.Context, product.Actor, string) ([]product.StoreReviewRecord, error)
	GetStoreReview(context.Context, product.Actor, string) (*product.StoreReviewRecord, error)
	GetSharedStoreReview(context.Context, product.Actor, string, string) (*product.StoreReviewRecord, error)
	RevokeStoreReview(context.Context, product.Actor, string) error
	AddStoreReviewComment(context.Context, product.Actor, string, product.AddStoreReviewCommentInput) (*product.StoreReviewComment, error)
	ResolveStoreReviewComment(context.Context, product.Actor, string, string, bool) error
	CreateStorePublishingCredential(context.Context, product.Actor, product.CreateStorePublishingCredentialInput) (*product.StorePublishingCredential, error)
	ListStorePublishingCredentials(context.Context, product.Actor) ([]product.StorePublishingCredential, error)
	GetStorePublishingCredentialSecret(context.Context, product.Actor, string) (*product.StorePublishingCredentialSecret, error)
	DeleteStorePublishingCredential(context.Context, product.Actor, string) error
	GetDesign(context.Context, product.Actor, string) (*product.DesignRecord, error)
	UpdateDesignDocument(context.Context, product.Actor, string, map[string]any) error
	SetDesignRender(context.Context, product.Actor, string, string, *string) error
	ListCampaignDesigns(context.Context, product.Actor, string) ([]product.DesignRecord, error)
	ApproveCampaignAsset(context.Context, product.Actor, string, string) (*product.CreativeApprovalDecision, error)
	ApproveCampaignDesign(context.Context, product.Actor, string, string) (*product.CreativeApprovalDecision, error)
	GetEntitlementSummary(context.Context, product.Actor) (*product.EntitlementSummary, error)
	GetFeatureDecision(context.Context, product.Actor, string) (*product.FeatureDecision, error)
	GetFeatureDecisions(context.Context, product.Actor, []string) (map[string]*product.FeatureDecision, error)
	ListCreativeTemplates(context.Context, product.Actor) ([]product.CreativeTemplateRecord, error)
	CreateCreativeTemplate(context.Context, product.Actor, product.CreateCreativeTemplateInput) (*product.CreativeTemplateRecord, error)
	CreateCreativeVariant(context.Context, product.Actor, product.CreateCreativeVariantInput) (*product.CreativeVariantRecord, error)
	DecideCreativeVariant(context.Context, product.Actor, string, product.CreativeApprovalInput) (*product.CreativeApprovalDecision, error)
	ListAuditLogs(context.Context, product.Actor, product.AuditLogQuery) (*product.AuditLogPage, error)
}

// ReadyCheck is an additional dependency check run by GET /readyz (for example Redis).
type ReadyCheck struct {
	Name  string
	Check func(context.Context) error
}

type Server struct {
	configuration ConfigurationStore
	graphql       http.Handler
	onboarding    OnboardingService
	readyChecks   []ReadyCheck
	scheduler     WorkflowScheduler
	serviceToken  string
	store         Store
	verifier      DestinationVerifier
}

func New(store Store, scheduler WorkflowScheduler, verifier DestinationVerifier, serviceToken string) http.Handler {
	return NewWithConfiguration(store, scheduler, verifier, serviceToken, nil)
}

func NewWithConfiguration(store Store, scheduler WorkflowScheduler, verifier DestinationVerifier, serviceToken string, configuration ConfigurationStore) http.Handler {
	return NewWithOnboarding(store, scheduler, verifier, serviceToken, configuration, nil)
}

// NewWithOnboarding also serves the onboarding agent's runs.
func NewWithOnboarding(store Store, scheduler WorkflowScheduler, verifier DestinationVerifier, serviceToken string, configuration ConfigurationStore, onboarding OnboardingService, readyChecks ...ReadyCheck) http.Handler {
	return NewWithGraphQL(store, scheduler, verifier, serviceToken, configuration, onboarding, nil, readyChecks...)
}

// NewWithGraphQL constructs the internal HTTP API server with an optional
// hardened GraphQL handler mounted strictly on POST /v1/graphql.
func NewWithGraphQL(store Store, scheduler WorkflowScheduler, verifier DestinationVerifier, serviceToken string, configuration ConfigurationStore, onboarding OnboardingService, graphqlHandler http.Handler, readyChecks ...ReadyCheck) http.Handler {
	s := &Server{store: store, scheduler: scheduler, verifier: verifier, serviceToken: serviceToken, configuration: configuration, graphql: graphqlHandler, onboarding: onboarding, readyChecks: readyChecks}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.Handle("GET /v1/channel-connections", s.authenticate(http.HandlerFunc(s.listConnections)))
	mux.Handle("POST /v1/channel-connections", s.authenticateConnections(http.HandlerFunc(s.createConnection)))
	mux.Handle("POST /v1/social-oauth/context", s.authenticateOAuthCallback(http.HandlerFunc(s.socialOAuthContext)))
	mux.Handle("POST /v1/social-oauth/begin", s.authenticateConnections(http.HandlerFunc(s.beginSocialOAuth)))
	mux.Handle("POST /v1/social-connections/bluesky/begin", s.authenticateConnections(http.HandlerFunc(s.beginBluesky)))
	mux.Handle("POST /v1/social-connections/bluesky/connect", s.authenticateOAuthCallback(http.HandlerFunc(s.connectBluesky)))
	mux.Handle("POST /v1/social-oauth/exchange", s.authenticateOAuthCallback(http.HandlerFunc(s.exchangeSocialOAuth)))
	mux.Handle("POST /v1/social-oauth/page", s.authenticateOAuthCallback(http.HandlerFunc(s.selectSocialOAuthPage)))
	mux.Handle("POST /v1/social-oauth/verify", s.authenticateOAuthCallback(http.HandlerFunc(s.verifySocialOAuth)))
	mux.Handle("POST /v1/social-oauth/remember", s.authenticateOAuthCallback(http.HandlerFunc(s.rememberSocialOAuth)))
	mux.Handle("POST /v1/social-oauth/complete", s.authenticateOAuthCallback(http.HandlerFunc(s.completeSocialOAuth)))
	mux.Handle("GET /v1/scheduled-posts", s.authenticatePublishing("artifact:read", s.listScheduledPosts))
	mux.Handle("POST /v1/scheduled-posts", s.authenticatePublishing(product.PostScheduleScope, s.createScheduledPost))
	mux.Handle("POST /v1/scheduled-posts/{id}/cancel", s.authenticatePublishing(product.PostScheduleScope, s.cancelScheduledPost))
	if configuration != nil {
		s.registerConfiguration(mux)
		s.registerWorkspace(mux)
		s.registerInternal(mux)
		s.registerCampaignAssets(mux)
		s.registerStoreScreenshots(mux)
		s.registerLaunch(mux)
		s.registerConversations(mux)
		s.registerAssistantThreads(mux)
		s.registerPlatformControls(mux)
		s.registerPermissionGroups(mux)
		s.registerGitHub(mux)
		s.registerReleaseAutomation(mux)
		s.registerCapture(mux)
		s.registerCapturePlatform(mux)
		s.registerCaptureEmailAuth(mux)
		s.registerFrontendDeployments(mux)
		s.registerMetaCallbacks(mux)
		s.registerAnnouncements(mux)
		s.registerAgentAccess(mux)
		s.registerScreenshots(mux)
		s.registerRender(mux)
		s.registerProjects(mux)
		s.registerCreativeSets(mux)
		s.registerContentDrafts(mux)
		s.registerSettingsPlatform(mux)
		s.registerAudienceGrowth(mux)
		s.registerWebhooks(mux)
		s.registerLibrary(mux)
		s.registerSharing(mux)
		s.registerPlanAnalyze(mux)
		s.registerVoice(mux)
		s.registerVoiceCommands(mux)
		s.registerNotifications(mux)
		s.registerOnboarding(mux)
		mux.Handle("POST /v1/graphql", s.authenticateProduct(http.HandlerFunc(s.serveGraphQL)))
	}
	return internalMiddleware(mux)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "publishing-backend"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database is unavailable")
		return
	}
	if s.scheduler != nil {
		if err := s.scheduler.Ping(ctx); err != nil {
			writeError(w, http.StatusServiceUnavailable, "Temporal is unavailable")
			return
		}
	}
	for _, check := range s.readyChecks {
		if check.Check == nil {
			continue
		}
		if err := check.Check(ctx); err != nil {
			name := check.Name
			if name == "" {
				name = "dependency"
			}
			writeError(w, http.StatusServiceUnavailable, name+" is unavailable")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) authenticate(next http.Handler) http.Handler {
	return s.authenticateWithOptions(next, true, true, func(ctx context.Context, actor product.Actor) error {
		return s.store.AuthorizePublishing(ctx, actor.OrganizationID, actor.UserID, actor.SessionID)
	})
}

func (s *Server) authenticateConnections(next http.Handler) http.Handler {
	return s.authenticateWithOptions(next, true, true, func(ctx context.Context, actor product.Actor) error {
		return s.store.AuthorizeConnections(ctx, actor.OrganizationID, actor.UserID, actor.SessionID)
	})
}

// authenticatePublishing admits a publisher's session, or an API key the
// backend itself finds was issued with scope: agents may read and change the
// schedule, while only a person approves what is on it (RFC 026).
func (s *Server) authenticatePublishing(scope string, next http.HandlerFunc) http.Handler {
	return s.authenticateWithOptions(next, true, false, func(ctx context.Context, actor product.Actor) error {
		switch {
		case actor.IsSession():
			return s.store.AuthorizePublishing(ctx, actor.OrganizationID, actor.UserID, actor.SessionID)
		case actor.Kind == "api_key":
			return s.store.AuthorizeAPIKeyScope(ctx, actor.OrganizationID, actor.KeyID, scope)
		}
		return publishing.ErrForbidden
	})
}

// authenticateProduct admits a session, API key, support grant, or service
// caller for the named workspace. Each request is reauthorized in the backend.
func (s *Server) authenticateProduct(next http.Handler) http.Handler {
	return s.authenticateWithOptions(next, true, false, s.configuration.AuthorizeRead)
}

func (s *Server) authenticateSession(next http.Handler) http.Handler {
	return s.authenticateWithOptions(next, false, true, s.configuration.AuthorizeSession)
}

// authenticateService admits only the web facade itself, for operations that
// run before a session exists (the auth adapter) or on its behalf.
func (s *Server) authenticateService(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.serviceAuthenticated(w, r) {
			ctx := tenantctx.WithSystemViewer(r.Context(), tenantctx.SystemViewer{
				Reason:    "httpapi:service",
				Source:    "httpapi",
				RequestID: httpguard.RequestIDFromContext(r.Context()),
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		}
	})
}

func (s *Server) serviceAuthenticated(w http.ResponseWriter, r *http.Request) bool {
	if s.serviceToken == "" {
		writeError(w, http.StatusServiceUnavailable, "service authentication is not configured")
		return false
	}
	provided, ok := extractBearerToken(r.Header.Get("Authorization"))
	if !ok || subtle.ConstantTimeCompare([]byte(provided), []byte(s.serviceToken)) != 1 {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return false
	}
	return true
}

// requestActor reads the principal the web facade forwards. The service token
// authenticates the facade; these headers only name who it acts for, and the
// backend rechecks that principal before any tenant operation.
func requestActor(r *http.Request) product.Actor {
	requestID := httpguard.RequestIDFromContext(r.Context())
	if requestID == "" {
		requestID = httpguard.NormalizeRequestID(r.Header.Get("X-Request-ID"))
	}
	return product.Actor{
		OrganizationID: r.Header.Get("X-Organization-ID"),
		UserID:         r.Header.Get("X-User-ID"),
		SessionID:      r.Header.Get("X-Session-ID"),
		RequestID:      requestID,
		Kind:           r.Header.Get("X-Principal-Kind"),
		KeyID:          r.Header.Get("X-API-Key-ID"),
		GrantID:        r.Header.Get("X-Support-Grant-ID"),
		Display:        r.Header.Get("X-Principal-Display"),
	}
}

func (s *Server) authenticateWithOptions(next http.Handler, organizationRequired, sessionOnly bool, authorize func(context.Context, product.Actor) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.serviceAuthenticated(w, r) {
			return
		}
		actor := requestActor(r)
		if status, msg := validateActorHeaders(r, actor); status != 0 {
			writeError(w, status, msg)
			return
		}
		if organizationRequired && actor.OrganizationID == "" {
			writeError(w, http.StatusBadRequest, "X-Organization-ID is required")
			return
		}
		if actor.IsSession() && (actor.UserID == "" || actor.SessionID == "") {
			writeError(w, http.StatusUnauthorized, "a publishing session is required")
			return
		}
		if sessionOnly && !actor.IsSession() {
			writeError(w, http.StatusUnauthorized, "a signed-in session is required")
			return
		}
		ctx := r.Context()
		var memo publishing.AuthorizationMemo
		// Founder Hub names its workspace per request; its live grant, checked here, replaces the browser's active one.
		if client := r.Header.Get("X-Principal-Client"); client != "" {
			if client != "shots-founder-hub" || !actor.IsSession() || s.configuration == nil {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			if _, err := s.configuration.AuthorizeFounderHubSession(publishing.RecordAuthorization(ctx, &memo), actor); err != nil {
				writeStoreError(w, err)
				return
			}
			ctx = publishing.ForDelegatedSession(ctx)
		}
		if err := authorize(publishing.RecordAuthorization(publishing.ReplayAuthorization(ctx, &memo), &memo), actor); err != nil {
			writeStoreError(w, err)
			return
		}
		ctx = tenantctx.WithTenantViewer(publishing.ReplayAuthorization(ctx, &memo), actor.TenantViewer())
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type connectionRequest struct {
	ExternalAccountID string         `json:"externalAccountId"`
	Platform          string         `json:"platform"`
	ProviderSettings  map[string]any `json:"providerSettings"`
	SecretReference   string         `json:"secretReference"`
}

func (s *Server) createConnection(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorFromRequest(w, r, true)
	if !ok {
		return
	}
	var input connectionRequest
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	input.ExternalAccountID = strings.TrimSpace(input.ExternalAccountID)
	input.Platform = socialplatform.Adapter(strings.ToLower(strings.TrimSpace(input.Platform)))
	input.SecretReference = strings.TrimSpace(input.SecretReference)
	if input.Platform == "" {
		input.Platform = "x"
	}
	if input.SecretReference == "" {
		input.SecretReference = "SOCIAL_API_KEY"
	}
	if input.ProviderSettings == nil {
		input.ProviderSettings = map[string]any{}
	}
	if input.ExternalAccountID == "" || len([]rune(input.ExternalAccountID)) > 160 ||
		len(input.Platform) > 64 || !platformPattern.MatchString(input.Platform) ||
		!publishing.IsSecretReference(input.SecretReference) {
		writeError(w, http.StatusBadRequest, "externalAccountId and a valid social secretReference are required")
		return
	}
	binding, err := s.store.Binding(r.Context(), actor.Organization)
	if err != nil {
		if errors.Is(err, publishing.ErrNotFound) {
			writeError(w, http.StatusConflict, "Social publishing is not configured for this workspace")
		} else {
			writeStoreError(w, err)
		}
		return
	}
	if binding.SecretReference != input.SecretReference {
		writeError(w, http.StatusConflict, "Social publishing is not configured for this workspace")
		return
	}
	if s.verifier == nil {
		writeError(w, http.StatusServiceUnavailable, "destination verification is unavailable")
		return
	}
	if err := s.verifier.VerifyDestination(r.Context(), socialapi.VerifyDestinationInput{
		DestinationID: input.ExternalAccountID, ExpectedGoOrganizationID: binding.GoOrganizationID,
		Platform: input.Platform, SecretReference: input.SecretReference,
	}); err != nil {
		providerErr := &socialapi.Error{}
		if errors.As(err, &providerErr) && providerErr.Status == http.StatusNotFound {
			writeError(w, http.StatusNotFound, "Social destination was not found")
		} else {
			writeError(w, http.StatusConflict, "Social destination could not be verified")
		}
		return
	}
	if s.configuration != nil {
		if err := s.configuration.RequireChannel(r.Context(), actor.Organization, input.ExternalAccountID); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	connection, err := s.store.CreateConnection(r.Context(), actor, publishing.CreateConnectionInput{
		ExternalAccountID: input.ExternalAccountID,
		Platform:          input.Platform,
		ProviderSettings:  input.ProviderSettings,
		SecretReference:   input.SecretReference,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, connectionResponse(r.Context(), connection))
}

func (s *Server) listConnections(w http.ResponseWriter, r *http.Request) {
	organizationID := r.Header.Get("X-Organization-ID")
	connections, err := s.store.ListConnections(r.Context(), organizationID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	var states map[string]product.ChannelAccountState
	if s.configuration != nil {
		if connections, err = s.configuration.VisibleConnections(r.Context(), requestActor(r), connections); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	connections = s.fillProfiles(r.Context(), organizationID, connections)
	if s.configuration != nil {
		if states, err = s.configuration.ChannelAccountStates(r.Context(), organizationID, connections); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	items := make([]any, 0, len(connections))
	for _, connection := range connections {
		items = append(items, connectionWithState(r.Context(), connection, states))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// destinationProfiles reads accounts' names, handles and avatars (social API).
type destinationProfiles interface {
	Profiles(ctx context.Context, secretReference string) (map[string]socialapi.DestinationProfile, error)
}

// fillProfiles names connections that have no name yet, from one social API
// call; connections made before names were stored get them on first list.
// Best effort: without the social API the connections are returned as they are.
func (s *Server) fillProfiles(ctx context.Context, organizationID string, connections []*ent.ChannelConnection) []*ent.ChannelConnection {
	profiler, ok := s.verifier.(destinationProfiles)
	missing := false
	for _, connection := range connections {
		missing = missing || connection.DisplayName == nil && connection.Status == channelconnection.StatusACTIVE
	}
	if !ok || !missing {
		return connections
	}
	binding, err := s.store.Binding(ctx, organizationID)
	if err != nil {
		return connections
	}
	profiles, err := profiler.Profiles(ctx, binding.SecretReference)
	if err != nil {
		slog.WarnContext(ctx, "channel profiles unavailable", "organization", organizationID, "error", err)
		return connections
	}
	for index, connection := range connections {
		profile, found := profiles[connection.ExternalAccountID]
		if connection.DisplayName != nil || !found || profile.Name == "" && profile.Handle == "" {
			continue
		}
		if named, err := s.store.SetConnectionProfile(ctx, connection.ID, profile.Name, profile.Handle, profile.AvatarURL); err == nil {
			connections[index] = named
		}
	}
	return connections
}

type scheduledPostRequest struct {
	Caption             string    `json:"caption"`
	ChannelConnectionID string    `json:"channelConnectionId"`
	IdempotencyKey      string    `json:"idempotencyKey"`
	ScheduledFor        time.Time `json:"scheduledFor"`
	// Exactly one source: a campaign variant or a content draft (RFC 013).
	ContentDraftID string `json:"contentDraftId"`
	VariantID      string `json:"variantId"`
}

func (s *Server) createScheduledPost(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorFromRequest(w, r, true)
	if !ok {
		return
	}
	var input scheduledPostRequest
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	input.Caption = strings.TrimSpace(input.Caption)
	input.IdempotencyKey = strings.TrimSpace(input.IdempotencyKey)
	if input.Caption == "" || len([]rune(input.Caption)) > 3000 || input.ChannelConnectionID == "" || input.ScheduledFor.IsZero() {
		writeError(w, http.StatusBadRequest, "caption, channelConnectionId, and scheduledFor are required")
		return
	}
	if (input.VariantID == "") == (input.ContentDraftID == "") {
		writeError(w, http.StatusBadRequest, "exactly one of variantId and contentDraftId is required")
		return
	}
	if len(input.IdempotencyKey) > 128 {
		writeError(w, http.StatusBadRequest, "idempotencyKey must not exceed 128 characters")
		return
	}
	if !input.ScheduledFor.After(time.Now()) {
		writeError(w, http.StatusBadRequest, "scheduledFor must be in the future")
		return
	}
	create := publishing.CreateScheduledPostInput{
		Caption: input.Caption, ChannelConnectionID: input.ChannelConnectionID,
		ContentDraftID: input.ContentDraftID, IdempotencyKey: input.IdempotencyKey, ScheduledFor: input.ScheduledFor,
		VariantID: input.VariantID,
	}
	var result publishing.CreateScheduledPostResult
	var err error
	if s.configuration != nil {
		// The domain charges the monthly posts allowance, for REST and MCP alike.
		result, err = s.configuration.CreateScheduledPost(r.Context(), requestActor(r), create)
	} else {
		result, err = s.store.CreateScheduledPost(r.Context(), actor, create)
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if result.Post.Status == scheduledpost.StatusSCHEDULED {
		if s.scheduler == nil {
			writeError(w, http.StatusServiceUnavailable, "publishing scheduler is unavailable")
			return
		}
		if err := s.scheduler.Start(r.Context(), temporalpublishing.ScheduleInput{
			OrganizationID: result.Post.OrganizationID,
			PostID:         result.Post.ID,
			ScheduledFor:   result.Post.ScheduledFor,
		}); err != nil {
			writeError(w, http.StatusServiceUnavailable, "could not start publishing workflow")
			return
		}
	}
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"created": result.Created, "scheduledPost": product.ScheduledPostView(result.Post)})
}

func (s *Server) listScheduledPosts(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			writeError(w, http.StatusBadRequest, "limit must be between 1 and 100")
			return
		}
		limit = parsed
	}
	viewer := ""
	if actor := requestActor(r); actor.IsSession() {
		viewer = actor.UserID
	}
	posts, err := s.store.ListScheduledPosts(r.Context(), r.Header.Get("X-Organization-ID"), viewer, limit)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	items := make([]any, 0, len(posts))
	for _, post := range posts {
		items = append(items, product.ScheduledPostView(post))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

var platformPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

func (s *Server) cancelScheduledPost(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorFromRequest(w, r, true)
	if !ok {
		return
	}
	post, err := s.store.CancelScheduledPost(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if s.scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "publishing scheduler is unavailable")
		return
	}
	if err := s.scheduler.Cancel(r.Context(), post.ID); err != nil {
		writeError(w, http.StatusServiceUnavailable, "could not cancel publishing workflow")
		return
	}
	writeJSON(w, http.StatusOK, product.ScheduledPostView(post))
}

func actorFromRequest(w http.ResponseWriter, r *http.Request, requireUser bool) (publishing.Actor, bool) {
	userID, actorType, source := r.Header.Get("X-User-ID"), "USER", ""
	if principal := requestActor(r); !principal.IsSession() {
		// An API key has no user; the audit records it as a service by its name.
		requireUser, actorType = false, "SERVICE"
		switch principal.Kind {
		case "api_key":
			source, userID = "api", ""
		case "support":
			actorType = "SUPPORT"
		default:
			userID = ""
		}
	}
	if requireUser && userID == "" {
		writeError(w, http.StatusBadRequest, "X-User-ID is required")
		return publishing.Actor{}, false
	}
	requestID := httpguard.RequestIDFromContext(r.Context())
	if requestID == "" {
		requestID = httpguard.NormalizeRequestID(r.Header.Get("X-Request-ID"))
	}
	// The SDK names the actor in X-Principal-Display; the scheduled post audit
	// rows (post.scheduled, post.cancelled) record it.
	return publishing.Actor{
		Display: r.Header.Get("X-Principal-Display"), Organization: r.Header.Get("X-Organization-ID"),
		RequestID: requestID, Source: source, Type: actorType, UserID: userID,
	}, true
}

func connectionResponse(ctx context.Context, connection *ent.ChannelConnection) map[string]any {
	return map[string]any{
		"id": connection.ID, "externalAccountId": connection.ExternalAccountID,
		"platform": connection.Platform, "provider": connection.Provider,
		"providerSettings": connection.ProviderSettings, "status": connection.Status,
		"createdAt": connection.CreatedAt, "updatedAt": connection.UpdatedAt,
		"displayName": connection.DisplayName, "handle": connection.Handle, "avatarUrl": product.BrowserAvatar(ctx, connection.AvatarURL),
		"socialSetId": connection.SocialSetID,
	}
}

// connectionWithState adds an account's health and queued-post count, when
// the product configuration could read them.
func connectionWithState(ctx context.Context, connection *ent.ChannelConnection, states map[string]product.ChannelAccountState) map[string]any {
	response := connectionResponse(ctx, connection)
	if state, ok := states[connection.ID]; ok {
		response["health"] = state.Health
		response["queuedPosts"] = state.QueuedPosts
	}
	return response
}

type responseWriterContextKey struct{}

func responseWriterFromContext(ctx context.Context) http.ResponseWriter {
	w, ok := ctx.Value(responseWriterContextKey{}).(http.ResponseWriter)
	if !ok || w == nil {
		return nil
	}
	for {
		unwrapper, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return w
		}
		next := unwrapper.Unwrap()
		if next == nil {
			return w
		}
		w = next
	}
}

func decodeJSON(r *http.Request, target any) error {
	return decodeJSONLimit(r, target, 1<<20)
}

// decodeOptionalJSON allows an empty body (or nil/http.NoBody) while rejecting
// malformed JSON, unknown fields, bad Content-Type, or oversized payloads.
func decodeOptionalJSON(r *http.Request, target any) error {
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	err := decodeJSONLimit(r, target, 1<<20)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func writeDecodeError(w http.ResponseWriter, err error, message string) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	writeError(w, http.StatusBadRequest, message)
}

func decodeJSONLimit(r *http.Request, target any, limit int64) error {
	if err := validateJSONContentType(r); err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(responseWriterFromContext(r.Context()), r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		var maxBytes *http.MaxBytesError
		if errors.As(err, &maxBytes) {
			return err
		}
		return errors.New("request body must contain one JSON object")
	}
	return nil
}

// writeQuotaExceeded tells a client which quota ran out, its limit, and
// when it resets, so a 429 can be explained instead of retried blindly.
func writeQuotaExceeded(w http.ResponseWriter, exceeded *product.QuotaExceededError) {
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error": exceeded.Error(), "limit": exceeded.Limit, "quota": exceeded.Quota,
		"resetAt": exceeded.ResetAt.UnixMilli(),
	})
}

func writeStoreError(w http.ResponseWriter, err error) {
	var notEntitled *product.FeatureNotEntitledError
	var exceeded *product.QuotaExceededError
	var prohibited *product.ProhibitedTermsError
	var atLimit *product.PlanLimitError
	var provider *socialapi.Error
	var qualification *product.QualificationError
	var kitReadiness *product.KitReadinessError
	var sourceSelection *product.SourceSelectionError
	switch {
	case errors.As(err, &kitReadiness):
		writeJSON(w, http.StatusConflict, map[string]any{"code": "conflict", "error": err.Error(), "message": err.Error(), "status": http.StatusConflict, "details": kitReadiness})
	case errors.As(err, &sourceSelection):
		status, code := http.StatusConflict, "conflict"
		if errors.Is(err, publishing.ErrForbidden) {
			status, code = http.StatusForbidden, "forbidden"
		}
		writeJSON(w, status, map[string]any{"code": code, "error": err.Error(), "message": err.Error(), "status": status, "details": sourceSelection})
	case errors.As(err, &qualification):
		status, code := http.StatusConflict, "conflict"
		if errors.Is(err, publishing.ErrForbidden) {
			status, code = http.StatusForbidden, "forbidden"
		} else if errors.Is(err, product.ErrStorageUnavailable) {
			status, code = http.StatusServiceUnavailable, "upstream_unavailable"
		}
		writeJSON(w, status, map[string]any{"code": code, "error": err.Error(), "message": err.Error(), "status": status, "details": qualification})
	case errors.As(err, &prohibited):
		writeJSON(w, http.StatusConflict, map[string]any{
			"code": "brand_prohibited_terms", "error": err.Error(), "matches": prohibited.Matches,
		})
	case errors.As(err, &notEntitled):
		writeJSON(w, http.StatusForbidden, map[string]string{
			"code": "workspace_feature_not_entitled", "currentPlan": notEntitled.CurrentPlan,
			"error": err.Error(), "feature": notEntitled.Feature, "requiredPlan": notEntitled.RequiredPlan,
		})
	case errors.As(err, &atLimit):
		writeJSON(w, http.StatusForbidden, map[string]any{
			"code": "plan_limit_reached", "currentPlan": atLimit.Plan, "error": err.Error(),
			"limit": atLimit.Limit, "name": atLimit.Name,
		})
	case errors.Is(err, product.ErrWebhooksUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "webhooks_unavailable", "error": err.Error()})
	case errors.Is(err, product.ErrAIKeyEncryptionUnavailable), errors.Is(err, product.ErrAIKeyDecryptionFailed):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, publishing.ErrSocialSetSlotTaken):
		writeError(w, http.StatusConflict, publishing.ErrSocialSetSlotTaken.Error())
	case errors.Is(err, publishing.ErrAccountInAnotherSet):
		writeError(w, http.StatusConflict, publishing.ErrAccountInAnotherSet.Error())
	case errors.Is(err, publishing.ErrAccountRemovedFromAnotherSet):
		writeError(w, http.StatusConflict, publishing.ErrAccountRemovedFromAnotherSet.Error())
	case errors.Is(err, publishing.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, publishing.ErrForbidden):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, privacy.Deny):
		writeError(w, http.StatusForbidden, publishing.ErrForbidden.Error())
	case errors.Is(err, publishing.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, publishing.ErrConflict), errors.Is(err, publishing.ErrInvalidState):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, publishing.ErrNotEligible), errors.Is(err, product.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, product.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, product.ErrStorageQuota):
		writeError(w, http.StatusTooManyRequests, err.Error())
	case errors.As(err, &exceeded):
		writeQuotaExceeded(w, exceeded)
	case errors.Is(err, product.ErrQuotaExceeded):
		writeError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, product.ErrObjectMissing):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, product.ErrGitHubUnavailable):
		writeError(w, http.StatusServiceUnavailable, "GitHub is unavailable")
	case errors.Is(err, product.ErrStorageUnavailable):
		writeError(w, http.StatusServiceUnavailable, "media storage is unavailable")
	case errors.As(err, &provider):
		status := provider.Status
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		writeError(w, status, publishing.RedactProviderMessage(provider.Error()))
	default:
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

var jsonBufferPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 2048))
	},
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	buf := jsonBufferPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		// Avoid retaining unusually large buffers in the pool.
		if buf.Cap() <= 64<<10 {
			buf.Reset()
			jsonBufferPool.Put(buf)
		}
	}()
	enc := json.NewEncoder(buf)
	if err := enc.Encode(value); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wroteHeader {
		r.status = code
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if !r.wroteHeader {
		r.status = http.StatusOK
		r.wroteHeader = true
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func (r *statusRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}
