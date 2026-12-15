import {
  CREATE_LINKS,
  CREATE_TOOLS,
  firstQueryParam,
  STORE_SCREENSHOTS,
} from '@/lib/platform/navigation'
import type { Metadata } from 'next'
import { headers } from 'next/headers'
import { redirect } from 'next/navigation'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { Page } from '@/components/platform-ui'
import { CreateAreaNavigation } from '@/components/platform-hub/CreateAreaNavigation'
import { ResourceCards } from '@/components/platform-hub/ResourceCards'
import { CreateVisualAbility } from '@/components/platform-hub/CreateVisualAbility'
import { TemplateBrowser, TemplateHighlights } from '@/components/platform-hub/TemplateBrowser'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import { ArrowForwardIcon as ArrowRight } from '@/components/platform-shell/icons'
import { getLocalizedPath, requirePaidPageAccess, sessionTenant } from '@/lib/auth/page-access'
import { accessAllows } from '@/lib/auth/permissions'
import { voiceSettingsSchema } from '@/lib/api/contracts/voice-schemas'
import { backendSDK } from '@/lib/backend/sdk'

type CreatePageProps = {
  params: Promise<{ locale: string }>
  searchParams: Promise<{ view?: string | string[] }>
}

/** The tab title names the Create page shown, as the sidebar does. */
export async function generateMetadata({ searchParams }: CreatePageProps): Promise<Metadata> {
  const view = firstQueryParam((await searchParams).view)
  const href = view ? `/create?view=${view}` : '/create'
  const page = CREATE_LINKS.find((link) => link.href === href)?.label ?? 'New'
  return { title: `${page} · Create` }
}

/** A card's title: the tool's one name, as the New menu and Library say it. */
function toolLabel(create: string): string {
  return CREATE_TOOLS.find((tool) => tool.create === create)?.label ?? create
}

export default async function CreatePage({ params, searchParams }: CreatePageProps) {
  const [{ locale }, rawSearchParams, requestHeaders] = await Promise.all([
    params,
    searchParams,
    headers(),
  ])
  const view = firstQueryParam(rawSearchParams.view)
  if (view === 'recent') redirect(getLocalizedPath(locale, '/library'))
  const access = await requirePaidPageAccess(requestHeaders, locale, '/create')
  const voiceNotes = access.organization
    ? await backendSDK(sessionTenant(access, access.organization.id, requestHeaders))
        .getVoiceSettings()
        .then(
          (raw) => {
            const parsed = voiceSettingsSchema.safeParse(raw)
            return parsed.success ? parsed.data.workspace.voiceNotes : false
          },
          () => false
        )
    : false

  return (
    <PlatformShell
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization?.name}
    >
      <Page title="Create" description="Turn a screenshot into a finished visual.">
        <CreateAreaNavigation defaultVoiceNotes={voiceNotes} />
        {view === 'templates' ? (
          <TemplateBrowser />
        ) : (
          <ResourceCards
            items={
              view === 'tools'
                ? [
                    {
                      title: 'Tweet image',
                      description: 'Style a social post as a visual.',
                      href: '/create/tweet',
                      scope: 'Tweet editor',
                    },
                    {
                      title: 'Image tools',
                      description: 'Resize, crop, compress or convert an image.',
                      href: '/create/tools',
                      scope: 'Focused utilities',
                    },
                  ]
                : [
                    {
                      title: toolLabel('/editor?start=new'),
                      description:
                        'Frame a screen, adjust the background and export a finished image.',
                      href: '/editor?start=new',
                      scope: 'Screenshot · Save as a workspace project',
                      pages: [{ kind: 'screen', ratio: '16:9' }],
                    },
                    {
                      title: toolLabel('/canvas/new'),
                      description: 'Build a visual story with editable artboards and layers.',
                      href: '/canvas/new',
                      scope: 'Canvas · Workspace',
                      pages: [
                        { kind: 'hero', ratio: '16:9' },
                        { kind: 'quote', ratio: '1:1' },
                        { kind: 'phone', ratio: '9:16' },
                      ],
                      add: true,
                    },
                    {
                      title: toolLabel('/create/video'),
                      description:
                        'Prepare, trim, caption, and repurpose product videos for every destination.',
                      href: '/create/video',
                      scope: 'Video Studio · Workspace',
                      pages: [{ kind: 'screen', ratio: '16:9' }],
                    },
                    {
                      title: toolLabel(STORE_SCREENSHOTS.href),
                      description: 'Prepare store listings across devices, sizes and languages.',
                      href: STORE_SCREENSHOTS.href,
                      scope: 'App Store studio · Browser and workspace projects',
                      pages: [
                        { kind: 'phone', ratio: '9:16' },
                        { kind: 'phone', ratio: '9:16' },
                        { kind: 'phone', ratio: '9:16' },
                        { kind: 'phone', ratio: '9:16' },
                      ],
                    },
                    {
                      title: toolLabel('/library?type=story'),
                      description: access.creativeSetsEnabled
                        ? 'Keep related stories and output formats together.'
                        : 'Early access for design partners. Saved sets stay available here.',
                      href: '/library?type=story',
                      scope: access.creativeSetsEnabled
                        ? 'Story Set · Workspace'
                        : 'Story Set · Early access',
                      pages: [
                        { kind: 'hero', ratio: '16:9' },
                        { kind: 'hero', ratio: '1:1' },
                        { kind: 'hero', ratio: '4:5' },
                      ],
                    },
                    {
                      title: toolLabel('/create/code'),
                      description:
                        'Turn a snippet, diff or pull request into an image, carousel or video, then post it.',
                      href: '/create/code',
                      scope: 'Code image · Save to Library',
                    },
                  ]
            }
          />
        )}
        {view ? null : (
          // The front page of the editors: start from a finished look as well as a blank.
          <section aria-labelledby="create-templates" className="grid gap-3 pt-2">
            <div className="flex items-end justify-between gap-3">
              <h2 id="create-templates" className="text-[0.8125rem] text-muted-foreground">
                Start from a template
              </h2>
              <SidebarLink
                href="/create?view=templates"
                className="flex shrink-0 items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
              >
                All templates <ArrowRight size={13} aria-hidden="true" />
              </SidebarLink>
            </div>
            <TemplateHighlights />
          </section>
        )}
        {/* The editor's copilot edits the design, so describing one is for people who may edit. */}
        {view || !accessAllows(access, 'artifact:edit') ? null : <CreateVisualAbility />}
      </Page>
    </PlatformShell>
  )
}
