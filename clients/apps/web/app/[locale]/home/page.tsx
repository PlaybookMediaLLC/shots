import { AssistantPageContext } from '@/components/assistant/AssistantProvider'
import { cookies, headers } from 'next/headers'
import { redirect } from 'next/navigation'
import { Suspense } from 'react'
import { HomeWorkspace } from '@/components/platform-hub/HomeWorkspace'
import { NeedsAttention } from '@/components/platform-hub/NeedsAttention'
import { QueueNudge } from '@/components/platform-hub/QueueNudge'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { AddIcon as Plus } from '@/components/platform-shell/icons'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { SearchField } from '@/components/platform-shell/ShellActions'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import type { OrganizationAccess } from '@/lib/auth/access'
import { requirePaidPageAccess, sessionTenant } from '@/lib/auth/page-access'
import { accessAllows, normalizeOrganizationRole, type Permission } from '@/lib/auth/permissions'
import { roleLabels } from '@/lib/auth/role-descriptions'
import { contentDraftsEnabled } from '@/lib/content-drafts/flag'
import { platformHref } from '@/lib/platform/navigation'
import { parseWorkspaceMode, WORKSPACE_MODE_COOKIE } from '@/lib/platform/workspace-mode-shared'
import { listContentDraftPostsBetween } from '@/lib/tenant/content-drafts'
import { listSocialSets } from '@/lib/tenant/write'
import { getWeeklyGoalProgress } from '@/lib/workspace/service'

export const metadata = { title: 'Home' }

export default async function HomePage({
  params,
  searchParams,
}: {
  params: Promise<{ locale: string }>
  searchParams: Promise<Record<string, string | string[] | undefined>>
}) {
  const [{ locale }, query, cookieStore] = await Promise.all([params, searchParams, cookies()])
  // Localized legacy editor bookmarks reach this page after locale routing.
  if (['project', 'editor', 'storeProject'].some((key) => query[key] !== undefined)) {
    const search = new URLSearchParams()
    for (const [key, value] of Object.entries(query)) {
      for (const item of Array.isArray(value) ? value : value === undefined ? [] : [value])
        search.append(key, item)
    }
    redirect(platformHref(locale === 'en' ? '/' : `/${locale}`, `/editor?${search}`))
  }
  // A contract that grants drafts without a paid plan gets Home too; paid starters lead to the plan page.
  const requestHeaders = await headers()
  const access = await requirePaidPageAccess(requestHeaders, locale, '/home', 'content:drafts')
  const paid = access.hasPaidPlan
  const releaseView = query.view === 'release' && paid && access.campaignWorkflowEnabled
  const initialMode = parseWorkspaceMode(cookieStore.get(WORKSPACE_MODE_COOKIE)?.value)
  const can = (permission: Permission) => accessAllows(access, permission)
  const canEdit = can('artifact:edit')
  const canCreateRelease = can('release:create')
  const canManageWorkflows = can('workspace:update')
  const draftsEnabled = contentDraftsEnabled()
  const tenant = access.organization
    ? sessionTenant(access, access.organization.id, requestHeaders)
    : null
  const socialSets =
    tenant && draftsEnabled
      ? await listSocialSets(tenant).catch((error: unknown) => {
          console.error('Home could not read social accounts', error)
          return null
        })
      : null
  const connectedAccounts = socialSets
    ? socialSets.reduce((sum, set) => sum + set.accounts.length, 0)
    : 0
  const restricted =
    !canEdit ||
    (access.campaignWorkflowEnabled && !canCreateRelease) ||
    (!releaseView && !canManageWorkflows)
  const roleNotice = restricted
    ? `Your ${roleLabels[normalizeOrganizationRole(access.role)]} role can view this workspace's work${canEdit || canCreateRelease ? ' and start what is listed here' : ''}. Ask a workspace owner or admin for more access.`
    : null
  const createHref = paid ? '/create' : `/upgrade?from=${encodeURIComponent('/create')}`

  return (
    <PlatformShell
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization?.name}
    >
      <AssistantPageContext
        facts={['Home: drop or paste a screenshot, capture a URL, start something new, or resume recent work.']}
      />
      <main className="flex w-full min-w-0 flex-col gap-8 px-4 pt-7 pb-[max(4rem,env(safe-area-inset-bottom))] md:px-10">
        <header className="flex min-w-0 flex-wrap items-center justify-between gap-4">
          <h1 className="text-heading text-foreground">Home</h1>
          <div className="flex w-full items-center gap-2.5 sm:w-auto">
            <SearchField />
            {canEdit ? (
              <ButtonLink className="h-9 shrink-0 rounded-lg px-4" href={createHref} variant="default">
                <Plus aria-hidden="true" className="size-4" />
                Create
              </ButtonLink>
            ) : null}
          </div>
        </header>

        {query.setup === 'unavailable' ? (
          <Alert>
            <AlertTitle>Workspace setup could not be checked</AlertTitle>
            <AlertDescription>
              Your saved settings have not been changed. You can keep working or check again.
              <Button asChild size="sm" variant="outline">
                <SidebarLink href="/onboarding/plan">Check setup again</SidebarLink>
              </Button>
            </AlertDescription>
          </Alert>
        ) : null}

        <HomeWorkspace
          campaignsEnabled={access.campaignWorkflowEnabled}
          canCreateRelease={canCreateRelease}
          canEdit={canEdit}
          canManageWorkflows={canManageWorkflows}
          connectedAccounts={connectedAccounts}
          draftsEnabled={draftsEnabled}
          initialMode={initialMode}
          organizationId={access.organization!.id}
          paidPlan={paid}
          releaseView={releaseView}
          roleNotice={roleNotice}
        />

        {paid && draftsEnabled && canEdit && tenant && connectedAccounts > 0 ? (
          <Suspense fallback={null}>
            <UpcomingQueue connectedAccounts={connectedAccounts} tenant={tenant} />
          </Suspense>
        ) : null}

        <NeedsAttention
          initialIdentity={
            access.organization
              ? { userId: access.session.user.id, workspaceId: access.organization.id }
              : undefined
          }
        />
      </main>
    </PlatformShell>
  )
}

/**
 * Drafts queued for the next seven days, streamed after the page: Home nudges
 * below three (or whenever a weekly goal is configured) only once at least one
 * social account is connected. A failed read is logged and shows nothing.
 */
async function UpcomingQueue({
  connectedAccounts,
  tenant,
}: {
  connectedAccounts: number
  tenant: OrganizationAccess
}) {
  if (connectedAccounts === 0) return null
  const now = new Date()
  const [posts, progress] = await Promise.all([
    listContentDraftPostsBetween(tenant, now, new Date(now.getTime() + 7 * 86_400_000)).catch(
      (error: unknown) => {
        console.error('Home could not read the queue for its nudge', error)
        return null
      }
    ),
    getWeeklyGoalProgress(tenant).catch((error: unknown) => {
      console.error('Home could not read weekly goal progress', error)
      return null
    }),
  ])
  const queued = posts
    ? new Set(
        posts
          .filter((post) => post.status === 'SCHEDULED' || post.status === 'PROCESSING')
          .map((post) => post.draftId)
      ).size
    : 3
  const weeklyGoal =
    progress && progress.goal !== null
      ? {
          goal: progress.goal,
          publishedCount: progress.publishedCount,
          scheduledCount: progress.scheduledCount,
          totalCount: progress.totalCount,
        }
      : null
  if (queued >= 3 && !weeklyGoal) return null
  return (
    <QueueNudge connectedAccounts={connectedAccounts} queued={queued} weeklyGoal={weeklyGoal} />
  )
}
