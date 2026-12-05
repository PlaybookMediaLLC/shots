import * as releaseKitContracts from '@/lib/api/contracts/release-kits'
import * as releaseEvidenceContracts from '@/lib/api/contracts/release-evidence'
import * as capturePlatformContracts from '@/lib/api/contracts/capture-platform'
import { audienceGrowthOpenApiContracts } from '@/lib/api/contracts/audience-growth'
import {
  getGitHubProductionContract,
  saveGitHubProductionContract,
  previewGitHubProductionContract,
  getGitHubProductionCatalogContract,
  getGitHubRecoveryContract,
  inspectGitHubRecoveryContract,
} from './github-production'
import {
  createCodeProjectContract,
  getCodeProjectContract,
  renderCodeProjectContract,
} from '@/lib/api/contracts/code-projects'
import { updateSocialSetQueueContract } from '@/lib/api/contracts/social-set-queue'
import { listSocialSetsContract, getSocialSetContract } from '@/lib/api/contracts/social-sets'
import { lookupMentionsContract } from '@/lib/api/contracts/social-mentions'
import {
  bestPostingTimesContract,
  listCalendarPostsContract,
} from '@/lib/api/contracts/content-draft-platform'
import {
  mutateDraftCommentContract,
  listDraftCommentsContract,
} from '@/lib/api/contracts/draft-comments'
import {
  draftLinkImageContract,
  draftGiphySearchContract,
  draftGiphyAttachContract,
} from '@/lib/api/contracts/draft-media'
import {
  importSenjaVideoContract,
  listSenjaVideosContract,
  removeSenjaKeyContract,
  saveSenjaKeyContract,
  senjaStatusContract,
} from '@/lib/api/contracts/senja'
import {
  mutateCalendarContract,
  getAnalyticsContract,
  refreshAnalyticsContract,
  updateAnalyticsSettingsContract,
} from './plan-analyze'
import {
  listCalendarNotesContract,
  createCalendarNoteContract,
  updateCalendarNoteContract,
  deleteCalendarNoteContract,
} from './calendar-notes'
import {
  decideCampaignApprovalContract,
  listApprovalsContract,
  requestCampaignReviewContract,
} from '@/lib/api/contracts/approvals'
import {
  completeAssetUploadContract,
  createAssetDownloadUrlContract,
  createAssetUploadUrlContract,
  deleteAssetContract,
  setAssetAltTextContract,
} from '@/lib/api/contracts/assets'
import {
  createCampaignContract,
  getCampaignContract,
  listCampaignsContract,
  scheduleCampaignPostContract,
  transitionCampaignContract,
} from '@/lib/api/contracts/campaigns'
import {
  createContentDraftContract,
  deleteContentDraftContract,
  getContentDraftContract,
  listContentDraftPostsContract,
  listContentDraftsContract,
  updateContentDraftContract,
} from '@/lib/api/contracts/content-drafts'
import { createPostContract } from '@/lib/api/contracts/posts'
import { getLinkPreviewContract } from '@/lib/api/contracts/link-preview'
import { createSocialConnectionAttemptContract } from '@/lib/api/contracts/social-connections'
import {
  getSocialConnectionAvailabilityContract,
  getSocialConnectionCapacityContract,
} from '@/lib/api/contracts/social-availability'
import {
  beginBlueskyConnectionContract,
  completeBlueskyConnectionContract,
} from '@/lib/api/contracts/bluesky-connections'
import { previewMastodonInstanceContract } from '@/lib/api/contracts/social-instances'
import {
  cancelOnboardingRunContract,
  createOnboardingRunContract,
  getOnboardingRunContract,
  listOnboardingEnrichmentContract,
  rerunOnboardingRunContract,
} from '@/lib/api/contracts/onboarding-runs'
import { createReleaseContract, listReleasesContract } from '@/lib/api/contracts/releases'
import {
  createQualificationContract,
  decideQualificationContract,
  getReleaseQualificationContract,
  getQualificationRevisionContract,
  getReleaseLineageContract,
  mergeReleaseContract,
  splitReleaseContract,
} from '@/lib/api/contracts/release-readiness'
import {
  listReleaseSourcesContract,
  getReleaseSourceHistoryContract,
  selectReleaseSourcesContract,
} from '@/lib/api/contracts/release-sources'
import {
  cancelScheduledPostContract,
  createScheduledPostContract,
  listScheduledPostsContract,
} from '@/lib/api/contracts/scheduled-posts'
import { getCurrentKeyInfoContract } from '@/lib/api/contracts/auth-key'
import {
  activateOrganizationContract,
  getBootstrapContract,
  getCurrentUserContract,
  getOrganizationCapabilitiesContract,
  getOrganizationContract,
  getOrganizationPermissionsContract,
  getOrganizationSettingsContract,
  listOrganizationInvitationsContract,
  listOrganizationMembersContract,
  listOrganizationsContract,
} from '@/lib/api/contracts/shell'
import { createSourceAppContract, updateSourceAppContract } from '@/lib/api/contracts/source-apps'
import {
  createDraftTagContract,
  deleteDraftTagContract,
  listDraftTagsContract,
  updateDraftTagContract,
} from '@/lib/api/contracts/draft-tags'
import {
  contentDraftActivityContract,
  copyContentDraftContract,
  deleteDraftPostContract,
  duplicateContentDraftContract,
  planContentDraftContract,
  recoverContentDraftRevisionContract,
  updateDraftPropertiesContract,
} from '@/lib/api/contracts/write'
import {
  addVoiceTranscriptContract,
  completeVoiceRunContract,
  confirmVoiceCommandContract,
  createVoiceDraftContract,
  createVoiceRunUploadContract,
  deleteVoiceAudioContract,
  getVoiceRunAudioContract,
  redactVoiceTranscriptContract,
} from '@/lib/api/contracts/voice-actions'
import {
  createVoiceNoteContract,
  deleteVoiceNoteContract,
  getVoiceNoteContract,
  getVoiceSettingsContract,
  listVoiceNoteIndexContract,
  listVoiceNotesContract,
  updateVoiceMemberSettingsContract,
  updateVoiceNoteContract,
  updateVoiceWorkspaceSettingsContract,
} from '@/lib/api/contracts/voice'

/** Every contract in the public OpenAPI spec, in the order the spec lists them. */
export const documentedContracts = [
  ...Object.values(releaseEvidenceContracts),
  ...Object.values(releaseKitContracts),
  ...Object.values(capturePlatformContracts),
  getGitHubProductionContract,
  saveGitHubProductionContract,
  previewGitHubProductionContract,
  getGitHubProductionCatalogContract,
  getGitHubRecoveryContract,
  inspectGitHubRecoveryContract,

  listSocialSetsContract,
  updateSocialSetQueueContract,
  lookupMentionsContract,
  getSocialSetContract,
  bestPostingTimesContract,
  listCalendarPostsContract,
  draftLinkImageContract,
  draftGiphySearchContract,
  draftGiphyAttachContract,
  senjaStatusContract,
  saveSenjaKeyContract,
  removeSenjaKeyContract,
  listSenjaVideosContract,
  importSenjaVideoContract,
  mutateCalendarContract,
  listCalendarNotesContract,
  createCalendarNoteContract,
  updateCalendarNoteContract,
  deleteCalendarNoteContract,
  getAnalyticsContract,
  refreshAnalyticsContract,
  updateAnalyticsSettingsContract,
  previewMastodonInstanceContract,
  createSocialConnectionAttemptContract,
  getSocialConnectionAvailabilityContract,
  getSocialConnectionCapacityContract,
  beginBlueskyConnectionContract,
  completeBlueskyConnectionContract,
  listReleasesContract,
  createReleaseContract,
  createQualificationContract,
  decideQualificationContract,
  getReleaseQualificationContract,
  getQualificationRevisionContract,
  getReleaseLineageContract,
  mergeReleaseContract,
  splitReleaseContract,
  createSourceAppContract,
  listReleaseSourcesContract,
  getReleaseSourceHistoryContract,
  selectReleaseSourcesContract,
  updateSourceAppContract,
  getLinkPreviewContract,
  createAssetUploadUrlContract,
  completeAssetUploadContract,
  createAssetDownloadUrlContract,
  deleteAssetContract,
  setAssetAltTextContract,
  createCodeProjectContract,
  getCodeProjectContract,
  renderCodeProjectContract,
  listCampaignsContract,
  createCampaignContract,
  getCampaignContract,
  transitionCampaignContract,
  listApprovalsContract,
  requestCampaignReviewContract,
  decideCampaignApprovalContract,
  scheduleCampaignPostContract,
  listScheduledPostsContract,
  createScheduledPostContract,
  cancelScheduledPostContract,
  listContentDraftsContract,
  createContentDraftContract,
  getContentDraftContract,
  updateContentDraftContract,
  deleteContentDraftContract,
  listContentDraftPostsContract,
  deleteDraftPostContract,
  createPostContract,
  updateDraftPropertiesContract,
  planContentDraftContract,
  duplicateContentDraftContract,
  copyContentDraftContract,
  recoverContentDraftRevisionContract,
  contentDraftActivityContract,
  listDraftTagsContract,
  createDraftTagContract,
  updateDraftTagContract,
  deleteDraftTagContract,
  createOnboardingRunContract,
  getOnboardingRunContract,
  cancelOnboardingRunContract,
  rerunOnboardingRunContract,
  listOnboardingEnrichmentContract,
  getCurrentKeyInfoContract,
  getCurrentUserContract,
  getBootstrapContract,
  listOrganizationsContract,
  getOrganizationContract,
  listOrganizationMembersContract,
  listOrganizationInvitationsContract,
  getOrganizationSettingsContract,
  getOrganizationPermissionsContract,
  getOrganizationCapabilitiesContract,
  activateOrganizationContract,
  mutateDraftCommentContract,
  listDraftCommentsContract,
  getVoiceSettingsContract,
  updateVoiceWorkspaceSettingsContract,
  updateVoiceMemberSettingsContract,
  listVoiceNoteIndexContract,
  listVoiceNotesContract,
  createVoiceNoteContract,
  getVoiceNoteContract,
  updateVoiceNoteContract,
  deleteVoiceNoteContract,
  addVoiceTranscriptContract,
  redactVoiceTranscriptContract,
  createVoiceRunUploadContract,
  completeVoiceRunContract,
  getVoiceRunAudioContract,
  deleteVoiceAudioContract,
  createVoiceDraftContract,
  confirmVoiceCommandContract,
  ...audienceGrowthOpenApiContracts,
]
