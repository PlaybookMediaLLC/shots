import type { Metadata } from 'next'
import { headers } from 'next/headers'
import { notFound, redirect } from 'next/navigation'
import { FounderHubOverview } from '@/components/founder-hub/FounderHubOverview'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { FounderHubSettings } from '@/components/settings/FounderHubSettings'
import {
  FOUNDER_HUB_PAGES,
  findFounderHubPage,
} from '@/components/settings/founder-hub/pages'
import { getLocalizedPath, getPageAccess } from '@/lib/auth/page-access'
import { accessAllows } from '@/lib/auth/permissions'

type FounderHubWorkspacePageProps = {
  params: Promise<{ locale: string; section?: string[] }>
  searchParams: Promise<Record<string, string | string[] | undefined>>
}

export async function generateMetadata({
  params,
}: FounderHubWorkspacePageProps): Promise<Metadata> {
  const { section } = await params
  if (!section || section.length !== 1) {
    return { title: 'Founder Hub' }
  }
  const pageId = findFounderHubPage(section[0])
  const page = FOUNDER_HUB_PAGES.find((item) => item.id === pageId)
  return { title: page ? `${page.title} · Founder Hub` : 'Founder Hub' }
}

/**
 * Dedicated in-app Shots Founder Hub workspace experience (`/hub` and `/hub/[section]`).
 * Keeps all Founder Hub workflows, devices, AI models, templates, CRM, and referrals
 * in their own application experience separate from general Shots Settings.
 */
export default async function FounderHubWorkspacePage({
  params,
  searchParams,
}: FounderHubWorkspacePageProps) {
  const [{ locale, section }, rawSearchParams, requestHeaders] = await Promise.all([
    params,
    searchParams,
    headers(),
  ])
  if (section && section.length > 1) {
    notFound()
  }

  const pageId = section?.length === 1 ? findFounderHubPage(section[0]) : undefined
  if (section?.length === 1 && !pageId) {
    notFound()
  }

  const access = await getPageAccess(requestHeaders)
  if (!access) {
    const query = new URLSearchParams()
    for (const [key, value] of Object.entries(rawSearchParams)) {
      for (const item of [value ?? []].flat()) {
        query.append(key, item)
      }
    }
    const basePath = pageId ? `/hub/${pageId}` : '/hub'
    const returnPath = query.size ? `${basePath}?${query.toString()}` : basePath
    redirect(
      getLocalizedPath(locale, `/sign-in?callbackURL=${encodeURIComponent(returnPath)}`)
    )
  }
  if (!access.hasOrganization || !access.organization) {
    redirect(getLocalizedPath(locale, '/onboarding'))
  }
  if (!access.isWorkspaceOperational) {
    redirect(getLocalizedPath(locale, '/settings'))
  }

  const canManageDeveloper = accessAllows(access, 'workspace:update')
  const canManageBilling = accessAllows(access, 'billing:manage')

  return (
    <PlatformShell
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization.name}
    >
      {pageId ? (
        <FounderHubSettings
          canManageBilling={canManageBilling}
          canManageDeveloper={canManageDeveloper}
          mode="hub"
          page={pageId}
          userId={access.session.user.id}
        />
      ) : (
        <FounderHubOverview
          hasFounderHubCloud={access.hasFounderHubCloud}
          userId={access.session.user.id}
          workspaceName={access.organization.name}
        />
      )}
    </PlatformShell>
  )
}
