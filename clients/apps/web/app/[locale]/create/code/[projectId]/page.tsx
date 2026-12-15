import { headers } from 'next/headers'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { ShellBreadcrumb } from '@/components/platform-shell/ShellBreadcrumb'
import { CodeStudio } from '@/components/code-studio/CodeStudio'
import { requirePaidPageAccess } from '@/lib/auth/page-access'
import { accessAllows } from '@/lib/auth/permissions'
import { contentDraftsEnabled } from '@/lib/content-drafts/flag'

export const metadata = { title: 'Code Studio · Create' }

/** A saved Code Studio project (RFC 053). */
export default async function CodeProjectPage({
  params,
}: {
  params: Promise<{ locale: string; projectId: string }>
}) {
  const { locale, projectId } = await params
  const access = await requirePaidPageAccess(await headers(), locale, `/create/code/${projectId}`)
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
            items={[
              { href: '/create', label: 'Create' },
              { href: '/create/code', label: 'Code Studio' },
              { label: 'Project' },
            ]}
          />
        </div>
        <div className="min-h-0 flex-1 overflow-hidden">
          <CodeStudio
            projectId={projectId}
            workspaceId={access.organization!.id}
            canEdit={canEdit}
            canStartPost={canEdit && contentDraftsEnabled() && access.hasBasicScheduling}
          />
        </div>
      </div>
    </PlatformShell>
  )
}
