import type { Metadata } from 'next'
import { WeeklyDigestWorkspace } from '@/components/digest/WeeklyDigestWorkspace'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { socialSetSchema } from '@/lib/api/contracts/social-sets'
import { accessAllows } from '@/lib/auth/permissions'
import { listSocialSets } from '@/lib/tenant/write'
import { requireDraftsPageAccess } from '../../drafts/page-access'

export const metadata: Metadata = { title: 'Weekly Digest · Publish' }

/** Publish -> Weekly Digest: 5-minute weekly proof-of-work review cycle and content pillars. */
export default async function WeeklyDigestPage({
  params,
}: {
  params: Promise<{ locale: string }>
}) {
  const { locale } = await params
  const access = await requireDraftsPageAccess(locale, '/publish/digest')
  const sets = await listSocialSets(access.tenant)
  return (
    <PlatformShell
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization.name}
    >
      <WeeklyDigestWorkspace
        canCreateProfile={accessAllows(access, 'connection:manage')}
        canEdit={accessAllows(access, 'artifact:edit')}
        sets={sets.map((s) => socialSetSchema.parse(s))}
      />
    </PlatformShell>
  )
}
