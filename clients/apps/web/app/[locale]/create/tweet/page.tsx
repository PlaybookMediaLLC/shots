import { headers } from 'next/headers'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { ShellBreadcrumb } from '@/components/platform-shell/ShellBreadcrumb'
import { TweetImageEditorLoader } from '@/components/tweet-image/TweetImageEditorLoader'
import { requirePaidPageAccess } from '@/lib/auth/page-access'

export const metadata = { title: 'Tweet image · Create' }

/** The tweet image editor inside the app shell; `/tweet` is sign-in gated via `sign-in-gate.ts`. */
export default async function InAppTweetPage({ params }: { params: Promise<{ locale: string }> }) {
  const { locale } = await params
  const access = await requirePaidPageAccess(await headers(), locale, '/create/tweet')
  return (
    <PlatformShell
      variant="editor"
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization?.name}
    >
      <div className="flex h-full min-h-0 flex-col">
        <div className="shrink-0 border-b border-border/70 bg-background px-4 py-1.5">
          <ShellBreadcrumb
            items={[{ href: '/create', label: 'Create' }, { label: 'Tweet image' }]}
          />
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto">
          <TweetImageEditorLoader />
        </div>
      </div>
    </PlatformShell>
  )
}
