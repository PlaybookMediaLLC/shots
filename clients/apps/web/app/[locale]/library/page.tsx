import { AssistantPageContext } from '@/components/assistant/AssistantProvider'
import {
  firstQueryParam,
  LIBRARY_CATEGORY_LINKS,
  libraryPageTitle,
} from '@/lib/platform/navigation'
import type { Metadata } from 'next'
import { headers } from 'next/headers'
import { Suspense } from 'react'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { Page } from '@/components/platform-ui'
import { AreaNavigation } from '@/components/platform-hub/AreaNavigation'
import { BrandAssets } from '@/components/platform-hub/BrandAssets'
import { LocalStoreProjects } from '@/components/platform-hub/LocalStoreProjects'
import { ProjectLibrary } from '@/components/projects/ProjectLibrary'
import { CanvasLibrary } from '@/components/canvas-workspace/CanvasLibrary'
import { StorySetLibrary } from '@/components/creative-sets/StorySetLibrary'
import { WorkspaceAssets } from '@/components/workspace/WorkspaceAssets'
import { CodeLibrary } from '@/components/code-studio/CodeLibrary'
import { requirePaidPageAccess } from '@/lib/auth/page-access'
import { accessAllows } from '@/lib/auth/permissions'
import { contentDraftsEnabled } from '@/lib/content-drafts/flag'

type LibraryPageProps = {
  params: Promise<{ locale: string }>
  searchParams: Promise<{ type?: string | string[]; view?: string | string[] }>
}

const VALID_LIBRARY_TYPES = new Set(['canvas', 'code', 'store', 'story', 'video'])

/** The tab title names the Library page shown, including combined view+type filters like Videos. */
export async function generateMetadata({ searchParams }: LibraryPageProps): Promise<Metadata> {
  return { title: libraryPageTitle(await searchParams) }
}

export default async function LibraryPage({ params, searchParams }: LibraryPageProps) {
  const [{ locale }, query] = await Promise.all([params, searchParams])
  const rawView = firstQueryParam(query.view)
  const rawType = firstQueryParam(query.type)
  const view = rawView === 'assets' || rawView === 'brand' ? rawView : 'projects'
  const isBrandView = view === 'brand'
  const libraryType = rawType && VALID_LIBRARY_TYPES.has(rawType) ? rawType : undefined
  const returnTo = isBrandView ? '/library?view=brand' : '/library'
  const access = await requirePaidPageAccess(await headers(), locale, returnTo)
  const canEdit = accessAllows(access, 'artifact:edit')
  return (
    <PlatformShell
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization?.name}
    >
      <AssistantPageContext
        facts={[
          isBrandView
            ? 'Brand: visual brand kits, colours, fonts, and logos.'
            : `Library, ${view} view${libraryType ? ` (${libraryType})` : ''}.`,
        ]}
      />
      {isBrandView ? (
        <Page
          title="Brand"
          description="Brand kits, colours, fonts, and logos applied across Shots."
        >
          <BrandAssets organizationId={access.organization?.id} />
        </Page>
      ) : (
        <Page
          actions={
            canEdit ? (
              <ButtonLink href="/editor?start=new" variant="outline">
                New visual
              </ButtonLink>
            ) : undefined
          }
          title="Library"
          description="Everything your team has made."
        >
          <Suspense fallback={<div aria-hidden="true" className="platform-tabs h-12" />}>
            <AreaNavigation alwaysShow label="Library" items={LIBRARY_CATEGORY_LINKS} />
          </Suspense>
          {view === 'assets' ? (
            <WorkspaceAssets canStartPost={canEdit && contentDraftsEnabled()} canUpload={canEdit} />
          ) : libraryType === 'canvas' ? (
            <CanvasLibrary
              embedded
              canEdit={canEdit}
              storySetsEnabled={access.creativeSetsEnabled}
              campaignsEnabled={access.campaignWorkflowEnabled}
            />
          ) : libraryType === 'story' ? (
            <StorySetLibrary embedded canEdit={canEdit} canCreate={access.creativeSetsEnabled} />
          ) : libraryType === 'store' ? (
            <LocalStoreProjects canEdit={canEdit} />
          ) : libraryType === 'code' ? (
            <CodeLibrary canEdit={canEdit} />
          ) : (
            <ProjectLibrary canEdit={canEdit} />
          )}
        </Page>
      )}
    </PlatformShell>
  )
}
