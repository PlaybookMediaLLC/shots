import { ReturnToWork } from '@/components/platform-hub/ReturnToWork'
import { Page } from '@/components/platform-ui'
import {
  SettingsBreadcrumb,
  type SettingsBreadcrumbItem,
} from '@/components/settings/SettingsBreadcrumb'
import { WorkspaceDeletionRecovery } from './WorkspaceDeletionSettings'
import { WorkspaceSettingContent } from './WorkspaceSettingDetail'
import {
  SETTINGS_SECTIONS,
  SOCIAL_SET_PAGES,
  settingsGroupTitle,
  settingsHref,
  type SettingId,
  type SocialSetPage,
} from './settings-sections'
import type { FounderHubPage } from '@/components/settings/founder-hub/pages'

export type WorkspaceSettingsProps = {
  /** What the member's permission group subtracts from `role`. */
  deniedPermissions: readonly string[]
  /** Content drafts are rolled out (PLATFORM_CONTENT_DRAFTS), so Profiles shows the approval switch. */
  draftsEnabled: boolean
  email: string
  /** The public MCP server URL, shown under AI agents. */
  mcpUrl: string
  name: string
  organization: {
    id: string
    logo: string | null
    name: string
    slug: string
    workspaceDeletion?: { requestedByUserId: string; scheduledFor: Date; status: string } | null
    workspaceSettings?: {
      aiAgentEnabled: boolean
      aiInstructions?: string | null
      aiModelDefaults?: Record<string, unknown> | null
      aiProviderKeyHint?: string | null
      hasAiProviderKey?: boolean
      releaseReadinessEnabled?: boolean
      defaultPublishTime: string
      description: string | null
      locale: string
      processVideosOnServer?: boolean
      timeZone: string
      videoProcessingAvailable?: boolean
      weeklyPostingGoal?: number | null
    } | null
  }
  role: string
  section: SettingId
  founderHubPage?: FounderHubPage
  /** The social set and page, for a social set's own settings. */
  socialSet?: { id: string; page: SocialSetPage }
  twoFactorEnabled: boolean
  userId: string
}

function buildBreadcrumbItems(
  current: (typeof SETTINGS_SECTIONS)[number],
  socialSet?: { id: string; page: SocialSetPage }
): SettingsBreadcrumbItem[] {
  if (current.id === 'general') return []
  if (current.id === 'social-sets' && socialSet) {
    const pageTitle =
      SOCIAL_SET_PAGES.find((item) => item.slug === socialSet.page)?.title ?? 'General'
    return [
      { href: '/settings', label: 'Settings' },
      { href: settingsHref(current), label: current.title },
      { label: pageTitle },
    ]
  }
  return [
    { href: '/settings', label: 'Settings' },
    { label: settingsGroupTitle(current.id) },
    { label: current.title },
  ]
}

/**
 * One settings section, after Polar: the sidebar lists the sections, and the
 * page is titled for the open one, so the address always says where you are.
 */
export function WorkspaceSettings(props: WorkspaceSettingsProps) {
  const { organization, section, socialSet, userId } = props
  if (
    organization.workspaceDeletion?.status === 'PENDING' ||
    organization.workspaceDeletion?.status === 'PROCESSING'
  ) {
    return (
      <main className="text-foreground">
        <WorkspaceDeletionRecovery
          canRestore={organization.workspaceDeletion.requestedByUserId === userId}
          scheduledFor={organization.workspaceDeletion.scheduledFor}
        />
      </main>
    )
  }

  const current = SETTINGS_SECTIONS.find((item) => item.id === section) ?? SETTINGS_SECTIONS[0]!
  // Founder Hub lays out its own sidebar, so it skips Page but keeps the page title.
  if (section === 'founder-hub')
    return (
      <>
        <h1 className="sr-only">{current.title}</h1>
        <WorkspaceSettingContent {...props} />
      </>
    )
  const breadcrumbItems = buildBreadcrumbItems(current, socialSet)
  return (
    <Page
      description={current.description}
      eyebrow={settingsGroupTitle(current.id)}
      title={current.title}
    >
      {breadcrumbItems.length > 0 ? (
        <div className="-mt-3">
          <SettingsBreadcrumb items={breadcrumbItems} />
        </div>
      ) : null}
      <ReturnToWork />
      <WorkspaceSettingContent {...props} />
    </Page>
  )
}
