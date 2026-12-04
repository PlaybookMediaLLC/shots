import type { Metadata } from 'next'
import { EngageWorkspace } from '@/components/engage/EngageWorkspace'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { socialSetSchema } from '@/lib/api/contracts/social-sets'
import { accessAllows } from '@/lib/auth/permissions'
import { listSocialSets } from '@/lib/tenant/write'
import { requireDraftsPageAccess } from '../../drafts/page-access'

export const metadata: Metadata = { title: 'Engage · Publish' }

/** Publish -> Engage: compliant ICP Engagement Radar and First-Hour Reply Inbox. */
export default async function EngagePage({ params }: { params: Promise<{ locale: string }> }) {
  const { locale } = await params
  const access = await requireDraftsPageAccess(locale, '/publish/engage')
  const sets = await listSocialSets(access.tenant)
  return (
    <PlatformShell
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization.name}
    >
      <EngageWorkspace
        canEdit={accessAllows(access, 'artifact:edit')}
        sets={sets.map((s) => socialSetSchema.parse(s))}
      />
    </PlatformShell>
  )
}
