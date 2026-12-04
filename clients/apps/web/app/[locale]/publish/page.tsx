import type { Metadata } from 'next'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { ImportDraft } from '@/components/write/import-draft'
import { ImportRepurpose } from '@/components/write/import-repurpose'
import { PostsWorkspace } from '@/components/write/PostsWorkspace'
import { WriteFrame } from '@/components/write/WriteFrame'
import { accessAllows } from '@/lib/auth/permissions'
import { requireDraftsPageAccess } from '../drafts/page-access'
import { loadWrite } from './write-data'

export const metadata: Metadata = { title: 'Posts · Publish' }

type WritePageProps = {
  params: Promise<{ locale: string }>
  searchParams: Promise<Record<string, string | undefined>>
}

/** Publish -> Posts: full-width workspace for Drafts, Scheduled, Queue, In review, Posted, Failed, and Archived posts. */
export default async function WritePage({ params, searchParams }: WritePageProps) {
  const { locale } = await params
  const query = await searchParams
  const returnParams = new URLSearchParams(
    Object.entries(query).filter((entry): entry is [string, string] => typeof entry[1] === 'string')
  )
  const access = await requireDraftsPageAccess(
    locale,
    `/publish${returnParams.size ? `?${returnParams}` : ''}`
  )
  const canManageSets = accessAllows(access, 'workspace:update')
  const data = await loadWrite(access.tenant, query, access.hasAdvancedScheduling)
  const canEdit = accessAllows(access, 'artifact:edit')
  return (
    <PlatformShell
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization.name}
    >
      <WriteFrame
        campaignsEnabled={access.campaignWorkflowEnabled && access.hasPaidPlan}
        canEdit={canEdit}
        canManageSets={canManageSets}
        canPublish={accessAllows(access, 'publish:manage')}
        canReview={accessAllows(access, 'release:approve')}
        data={data}
      >
        {canEdit && typeof query.new === 'string' ? (
          <ImportDraft text={query.new} socialSetId={data.activeSet?.id} />
        ) : canEdit && typeof query.repurpose === 'string' ? (
          <ImportRepurpose
            key={query.repurpose}
            url={query.repurpose}
            socialSetId={data.activeSet?.id}
          />
        ) : (
          <PostsWorkspace key={data.activeSet?.id ?? 'none'} />
        )}
      </WriteFrame>
    </PlatformShell>
  )
}
