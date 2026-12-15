import {
  CREATE_LINKS,
  CREATE_TOOLS,
  firstQueryParam,
  IN_APP_TOOLS,
  STORE_SCREENSHOTS,
} from '@/lib/platform/navigation'
import type { Metadata } from 'next'
import { headers } from 'next/headers'
import { redirect } from 'next/navigation'
import { PlatformShell } from '@/components/platform-shell/PlatformShell'
import { Page } from '@/components/platform-ui'
import { PageSpread, type SpreadPage } from '@/components/platform-ui/page-spread'
import { CreateAreaNavigation } from '@/components/platform-hub/CreateAreaNavigation'
import { CreateVisualAbility } from '@/components/platform-hub/CreateVisualAbility'
import { TemplateBrowser, TemplateHighlights } from '@/components/platform-hub/TemplateBrowser'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import { ArrowForwardIcon as ArrowRight } from '@/components/platform-shell/icons'
import { Window } from '@/components/platform-landing/primitives'
import { Badge } from '@/components/ui/badge'
import { getLocalizedPath, requirePaidPageAccess, sessionTenant } from '@/lib/auth/page-access'
import { accessAllows } from '@/lib/auth/permissions'
import { voiceSettingsSchema } from '@/lib/api/contracts/voice-schemas'
import { backendSDK } from '@/lib/backend/sdk'

type CreatePageProps = {
  params: Promise<{ locale: string }>
  searchParams: Promise<{ view?: string | string[] }>
}

type CoreEditorCard = {
  add?: boolean
  badge?: string
  description: string
  href: string
  pages?: SpreadPage[]
  scope: string
  title: string
}

type QuickUtilityCard = {
  description: string
  href: string
  scope: string
  title: string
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

function buildCoreEditors(creativeSetsEnabled: boolean): CoreEditorCard[] {
  return [
    {
      badge: 'Default',
      description:
        'Frame a single screenshot with backgrounds, device mockups, inline crop, and motion.',
      href: '/editor?start=new',
      pages: [{ kind: 'screen', ratio: '16:9' }],
      scope: 'Screenshot Studio · Flagship editor',
      title: toolLabel('/editor?start=new'),
    },
    {
      description:
        'Prepare multi-device App Store and Google Play listings across sizes and languages.',
      href: STORE_SCREENSHOTS.href,
      pages: [
        { kind: 'phone', ratio: '9:16' },
        { kind: 'phone', ratio: '9:16' },
        { kind: 'phone', ratio: '9:16' },
        { kind: 'phone', ratio: '9:16' },
      ],
      scope: 'Store Studio · Local + workspace sync',
      title: toolLabel(STORE_SCREENSHOTS.href),
    },
    {
      add: true,
      description: 'Lay out multiple artboards side by side with live collaboration for visual systems.',
      href: '/canvas/new',
      pages: [
        { kind: 'hero', ratio: '16:9' },
        { kind: 'quote', ratio: '1:1' },
        { kind: 'phone', ratio: '9:16' },
      ],
      scope: 'Canvas · Cloud autosave',
      title: toolLabel('/canvas/new'),
    },
    {
      description: creativeSetsEnabled
        ? 'Keep one shared launch message synced across social and store output formats.'
        : 'Early access for design partners. Saved sets stay available here.',
      href: '/library?type=story',
      pages: [
        { kind: 'hero', ratio: '16:9' },
        { kind: 'hero', ratio: '1:1' },
        { kind: 'hero', ratio: '4:5' },
      ],
      scope: creativeSetsEnabled ? 'Story Set · Cloud autosave' : 'Story Set · Early access',
      title: toolLabel('/library?type=story'),
    },
    {
      description:
        'Reframe, caption, and repurpose product videos into social-ready variants in your browser.',
      href: '/create/video',
      scope: 'Video Studio · Browser FFmpeg',
      title: toolLabel('/create/video'),
    },
    {
      description:
        'Turn a code snippet, diff, or pull request into styled slides, carousels, or videos.',
      href: '/create/code',
      scope: 'Code Studio · Slides & carousels',
      title: toolLabel('/create/code'),
    },
  ]
}

const QUICK_UTILITIES: readonly QuickUtilityCard[] = [
  {
    description: 'Turn any X post link into a clean, shareable image card.',
    href: '/create/tweet',
    scope: 'Post card',
    title: 'Tweet image',
  },
  ...IN_APP_TOOLS.map((tool) => ({
    description: tool.description,
    href: `/create/tools/${tool.slug}`,
    scope: 'Browser utility',
    title: tool.title,
  })),
]

function CoreEditorsGrid({ items }: { items: readonly CoreEditorCard[] }) {
  return (
    <section
      aria-labelledby="create-core-editors"
      className="grid gap-3"
      data-testid="create-core-editors"
    >
      <div className="grid gap-0.5">
        <h2 id="create-core-editors" className="text-sm font-semibold text-foreground">
          Core Editors
        </h2>
        <p className="text-xs text-muted-foreground">
          Start in Screenshot Studio for single visuals, or pick a specialized workspace for store
          listings, multi-artboard layouts, code, or video.
        </p>
      </div>
      <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {items.map((item) => (
          <li
            className="group relative flex flex-col overflow-hidden rounded-xl border border-border bg-card transition-colors hover:border-foreground/25"
            key={item.href}
          >
            <div
              aria-hidden="true"
              className="flex h-36 items-center justify-center overflow-hidden border-b border-border/70 bg-muted/40 p-4"
            >
              {item.pages ? (
                <div className="w-[74%] max-w-[210px] transition-transform duration-200 group-hover:scale-[1.03] motion-reduce:transition-none">
                  <PageSpread add={item.add} pages={item.pages} />
                </div>
              ) : (
                <Window
                  className="w-[82%] max-w-[230px] transition-transform duration-200 group-hover:scale-[1.03] motion-reduce:transition-none"
                  meta={<ArrowRight size={13} aria-hidden="true" />}
                  title={item.scope.split(' · ')[0]}
                >
                  <span className="block px-3 py-3 text-start">
                    <span className="line-clamp-2 block text-[0.6875rem] leading-relaxed text-[#9a9a9a]">
                      {item.description}
                    </span>
                  </span>
                </Window>
              )}
            </div>
            <div className="flex flex-1 flex-col gap-1 p-3.5">
              <div className="flex items-center justify-between gap-2">
                <span className="flex items-center gap-1.5 text-sm font-semibold text-foreground">
                  {item.title}
                  {item.badge ? (
                    <Badge className="h-4.5 px-1.5 text-[0.625rem]" variant="secondary">
                      {item.badge}
                    </Badge>
                  ) : null}
                </span>
                <ArrowRight
                  aria-hidden="true"
                  className="shrink-0 text-muted-foreground transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-foreground"
                  size={14}
                />
              </div>
              <p className="text-xs leading-relaxed text-muted-foreground">{item.description}</p>
              <span className="mt-auto pt-1.5 text-[0.6875rem] text-muted-foreground/80">
                {item.scope}
              </span>
            </div>
            <SidebarLink
              aria-label={`${item.title} — ${item.scope}`}
              className="absolute inset-0 rounded-xl focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              href={item.href}
            />
          </li>
        ))}
      </ul>
    </section>
  )
}

function QuickUtilitiesGrid({ items }: { items: readonly QuickUtilityCard[] }) {
  return (
    <section
      aria-labelledby="create-quick-utilities"
      className="grid gap-3 pt-2"
      data-testid="create-quick-utilities"
    >
      <div className="grid gap-0.5">
        <h2 id="create-quick-utilities" className="text-sm font-semibold text-foreground">
          Quick Utilities
        </h2>
        <p className="text-xs text-muted-foreground">
          Single-task browser tools — nothing is uploaded. Crop and Remove background are also built
          straight into Screenshot Studio.
        </p>
      </div>
      <ul className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
        {items.map((item) => (
          <li
            className="group relative flex flex-col gap-1 rounded-xl border border-border bg-card/70 p-3.5 transition-colors hover:border-foreground/25 hover:bg-card"
            key={item.href}
          >
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-semibold text-foreground">{item.title}</span>
              <ArrowRight
                aria-hidden="true"
                className="shrink-0 text-muted-foreground transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-foreground"
                size={13}
              />
            </div>
            <p className="text-xs leading-snug text-muted-foreground">{item.description}</p>
            <span className="mt-auto pt-1 text-[0.6875rem] text-muted-foreground/75">
              {item.scope}
            </span>
            <SidebarLink
              aria-label={`${item.title} — ${item.scope}`}
              className="absolute inset-0 rounded-xl focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              href={item.href}
            />
          </li>
        ))}
      </ul>
    </section>
  )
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
  const coreEditors = buildCoreEditors(access.creativeSetsEnabled)

  return (
    <PlatformShell
      campaignsEnabled={access.campaignWorkflowEnabled}
      organizationName={access.organization?.name}
    >
      <Page
        title="Create"
        description="Choose Screenshot Studio for single visuals, a specialized editor, or a quick browser utility."
      >
        <CreateAreaNavigation defaultVoiceNotes={voiceNotes} />
        {view === 'templates' ? (
          <TemplateBrowser />
        ) : view === 'tools' ? (
          <QuickUtilitiesGrid items={QUICK_UTILITIES} />
        ) : (
          <div className="grid gap-6">
            <CoreEditorsGrid items={coreEditors} />
            <QuickUtilitiesGrid items={QUICK_UTILITIES} />
          </div>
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
