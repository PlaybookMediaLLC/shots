import type { Metadata } from 'next'
import { BroadcastComposer } from '@/components/email/BroadcastComposer'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { accessAllows } from '@/lib/auth/permissions'
import { requireDraftsPageAccess } from '../../drafts/page-access'

export const metadata: Metadata = { title: 'Email · Publish' }

/** Publish -> Email: owned-audience subscriber list and release broadcast composer. */
export default async function PublishEmailPage({
  params,
}: {
  params: Promise<{ locale: string }>
}) {
  const { locale } = await params
  const access = await requireDraftsPageAccess(locale, '/publish/email')
  return (
    <PlatformShell
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization.name}
    >
      <BroadcastComposer canPublish={accessAllows(access, 'publish:manage')} />
    </PlatformShell>
  )
}
