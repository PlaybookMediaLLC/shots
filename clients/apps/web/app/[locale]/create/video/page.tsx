import { headers } from 'next/headers'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { ShellBreadcrumb } from '@/components/platform-shell/ShellBreadcrumb'
import { VideoStudioApp } from '@/components/video-studio/VideoStudioApp'
import { requirePaidPageAccess } from '@/lib/auth/page-access'
import { accessAllows } from '@/lib/auth/permissions'
import { contentDraftsEnabled } from '@/lib/content-drafts/flag'

export const metadata = { title: 'Video Studio · Create' }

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
      <div className="flex h-full min-h-0 flex-col">
        <div className="shrink-0 border-b border-border/70 bg-background px-4 py-1.5">
          <ShellBreadcrumb
            items={[{ href: '/create', label: 'Create' }, { label: 'Video Studio' }]}
          />
        </div>
        <div className="min-h-0 flex-1 overflow-hidden">
          <VideoStudioApp
            canEdit={canEdit}
            canStartPost={canEdit && contentDraftsEnabled() && access.hasBasicScheduling}
            initialAssetId={typeof query.assetId === 'string' ? query.assetId : undefined}
            initialDraftId={typeof query.draftId === 'string' ? query.draftId : undefined}
          />
        </div>
      </div>
    </PlatformShell>
  )
}
