import { headers } from 'next/headers'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { VideoStudioApp } from '@/components/video-studio/VideoStudioApp'
import { requirePaidPageAccess } from '@/lib/auth/page-access'
import { accessAllows } from '@/lib/auth/permissions'
import { contentDraftsEnabled } from '@/lib/content-drafts/flag'

export const metadata = { title: 'Video Studio' }

/** Destination-aware video preparation, editing, captioning, and repurposing studio. */
export default async function VideoStudioPage({
  params,
  searchParams,
}: {
  params: Promise<{ locale: string }>
  searchParams: Promise<{ assetId?: string; draftId?: string }>
}) {
  const { locale } = await params
  const query = await searchParams
  const access = await requirePaidPageAccess(await headers(), locale, '/create/video')
  const canEdit = accessAllows(access, 'artifact:edit')

  return (
    <PlatformShell
      variant="editor"
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization?.name}
    >
      <VideoStudioApp
        canEdit={canEdit}
        canStartPost={canEdit && contentDraftsEnabled() && access.hasBasicScheduling}
        initialAssetId={typeof query.assetId === 'string' ? query.assetId : undefined}
        initialDraftId={typeof query.draftId === 'string' ? query.draftId : undefined}
      />
    </PlatformShell>
  )
}
