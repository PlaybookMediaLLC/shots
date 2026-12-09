import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { Page } from '@/components/platform-ui'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { requireCampaignPageAccess } from '../page-access'
import { ReleaseSourceInbox } from '@/components/releases/ReleaseSourceSelection'
import { accessAllows } from '@/lib/auth/permissions'

export const metadata = { title: 'Releases · Launches' }
export default async function ReleaseInbox({ params }: { params: Promise<{ locale: string }> }) {
  const access = await requireCampaignPageAccess((await params).locale)
  const canCreate = accessAllows(access, 'release:create')
  const canManageSources = accessAllows(access, 'workspace:update')
  return (
    <PlatformShell campaignsEnabled organizationName={access.organization.name}>
      <Page
        title="Releases"
        description="Review product changes and source evidence, then turn shipped work into launch kits."
        actions={
          canCreate || canManageSources ? (
            <>
              {canManageSources ? (
                <ButtonLink href="/workflows/sources" variant="outline">
                  Watch a repository
                </ButtonLink>
              ) : null}
              {canCreate ? <ButtonLink href="/campaigns/new">Prepare a release</ButtonLink> : null}
            </>
          ) : undefined
        }
      >
        <ReleaseSourceInbox
          key={access.organization.id}
          scope={{ userId: access.session.user.id, workspaceId: access.organization.id }}
          enabled={access.organization.workspaceSettings?.releaseReadinessEnabled ?? false}
          canEdit={canCreate}
        />
      </Page>
    </PlatformShell>
  )
}
