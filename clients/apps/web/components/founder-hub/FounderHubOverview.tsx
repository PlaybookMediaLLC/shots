'use client'

import { useQuery } from '@tanstack/react-query'
import { z } from 'zod'
import { founderHubDeviceSchema } from 'screenshot-studio-backend-sdk'
import {
  AddressBook,
  ArrowRight,
  ArrowsClockwise,
  Brain,
  CheckCircle,
  CreditCard,
  Desktop,
  DownloadSimple,
  FileText,
  Gift,
  Lightning,
  Microphone,
  Sparkle,
  Waveform,
} from '@phosphor-icons/react'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { Page, Pill, Section } from '@/components/platform-ui'
import { Button } from '@/components/ui/button'
import { Link } from '@/i18n/navigation'
import { getFounderHubReferralsContract } from '@/lib/api/contracts/founder-hub'
import { PLAN_PRICES, usd } from '@/lib/billing/plans'
import { FOUNDER_HUB_WEB_SHORTCUTS } from '@/lib/founder-hub/web-shortcuts'
import { FOUNDER_HUB_WEB_TEMPLATES } from '@/lib/founder-hub/web-templates'
import { settingsErrorMessage, settingsRequest } from '@/lib/settings/client'

type FounderHubOverviewProps = {
  userId: string
  workspaceName: string
  hasFounderHubCloud: boolean
}

const FOUNDER_HUB_MONTHLY_PRICE = `${usd(PLAN_PRICES.founder_hub)}/mo`
const founderHubDevicesSchema = z.array(founderHubDeviceSchema)

const CAPTURE_AND_AI_ROWS = [
  {
    href: '/hub/templates',
    title: 'Templates & AI Shortcuts',
    description:
      'Edit structured meeting summary formats and custom AI prompt shortcuts synced across every device.',
    meta: `${FOUNDER_HUB_WEB_TEMPLATES.length} templates · ${FOUNDER_HUB_WEB_SHORTCUTS.length} shortcuts`,
    icon: FileText,
  },
  {
    href: '/hub/intelligence',
    title: 'AI Models & Transcription',
    description:
      'Switch between hosted Founder Hub Cloud STT/LLM and local or BYOK providers with no lock-in.',
    meta: 'Cloud STT & LLM',
    icon: Brain,
  },
  {
    href: '/hub/automations',
    title: 'Meetings & Automations',
    description:
      'Connect Google Calendar, Outlook, Google Drive, Slack, Notion, and Linear via Nango.',
    meta: 'Nango · 11+ apps',
    icon: Lightning,
  },
  {
    href: '/hub/sync',
    title: 'Encrypted Sync & Devices',
    description:
      'Keep local-first SQLite notes, transcripts, and desktop preferences synced with end-to-end encryption.',
    meta: 'E2EE SQLite',
    icon: ArrowsClockwise,
  },
] as const

const WORKSPACE_ROWS = [
  {
    href: '/hub/crm',
    title: 'CRM & Contacts',
    description:
      'Sync meeting contacts, notes, and follow-ups across your Founder Hub workspace.',
    icon: AddressBook,
  },
  {
    href: '/hub/referrals',
    title: 'Referrals & Invites',
    description:
      'Share your Founder Hub invite code or claim a referral directly inside your workspace.',
    icon: Gift,
  },
  {
    href: '/hub/billing',
    title: 'Billing & Cloud Plan',
    description: `Manage your Shots plan, ${FOUNDER_HUB_MONTHLY_PRICE} Founder Hub Cloud entitlements, and AI credits.`,
    icon: CreditCard,
  },
] as const

/**
 * Dedicated full-width in-app landing home for Shots Founder Hub (`/hub`),
 * built on Shots' Product Spine `Page`, `Section`, and `Pill` primitives so
 * Founder Hub lives in its own polished edge-to-edge workspace experience.
 */
export function FounderHubOverview({
  userId,
  workspaceName,
  hasFounderHubCloud,
}: FounderHubOverviewProps) {
  const devices = useQuery({
    queryKey: ['founder-hub-devices', userId],
    queryFn: ({ signal }) =>
      settingsRequest('/api/founder-hub/devices', founderHubDevicesSchema, { signal }),
    refetchInterval: (query) => (query.state.status === 'error' ? false : 30_000),
  })
  const referrals = useQuery({
    queryKey: ['founder-hub-referrals', userId],
    queryFn: ({ signal }) =>
      settingsRequest(getFounderHubReferralsContract.path, getFounderHubReferralsContract.output, {
        signal,
      }),
    retry: false,
  })

  const deviceList = devices.data
  const hasDevicesErrorWithoutData = !deviceList && devices.isError
  const linkedCount = deviceList?.length ?? 0
  const referralSummary = referrals.data
  const hasReferralsErrorWithoutData = !referralSummary && referrals.isError

  return (
    <Page
      actions={
        <>
          <ButtonLink href="/founder-hub" variant="outline">
            <DownloadSimple aria-hidden="true" className="size-4" />
            Download desktop app
          </ButtonLink>
          <ButtonLink href="/create/voice">
            <Microphone aria-hidden="true" className="size-4" />
            New voice note
          </ButtonLink>
        </>
      }
      description={`Local-first voice capture, meeting notes, AI models, encrypted sync, and Send-to-Shots workflow for ${workspaceName}.`}
      title="Founder Hub"
      width="full"
    >
      {/* Full-width hairline-divided live workspace status strip */}
      <section
        aria-label="Founder Hub status"
        className="grid w-full min-w-0 divide-y divide-[var(--divider,var(--border))] overflow-hidden rounded-[14.4px] border border-border bg-card lg:grid-cols-3 lg:divide-x lg:divide-y-0"
      >
        <div className="flex min-w-0 flex-col justify-between gap-4 p-5">
          <div className="space-y-2">
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-caption font-medium text-muted-foreground">
                <Sparkle aria-hidden="true" className="size-3.5" />
                Plan &amp; Cloud AI
              </span>
              <Pill tone={hasFounderHubCloud ? 'green' : 'gray'}>
                {hasFounderHubCloud ? 'Cloud Active' : 'Free Sandbox'}
              </Pill>
            </div>
            <p className="text-body font-medium text-foreground">
              {hasFounderHubCloud ? 'Founder Hub Cloud Active' : 'Starter Free Sandbox'}
            </p>
            <p className="text-ui leading-relaxed text-muted-foreground">
              {hasFounderHubCloud
                ? 'Hosted Cloud STT, Cloud LLM, dictation, and end-to-end encrypted sync are active.'
                : `Upgrade to Founder Hub (${FOUNDER_HUB_MONTHLY_PRICE}) to unlock Cloud STT, Cloud LLM, and E2EE sync.`}
            </p>
          </div>
          <div className="flex items-center gap-3 pt-1">
            <Link
              className="group inline-flex items-center gap-1 text-ui font-medium text-foreground transition-colors hover:text-foreground/80"
              href={hasFounderHubCloud ? '/hub/billing' : '/settings/billing?plan=founder_hub'}
            >
              {hasFounderHubCloud ? 'Manage plan & credits' : `Upgrade · ${FOUNDER_HUB_MONTHLY_PRICE}`}
              <ArrowRight
                aria-hidden="true"
                className="size-3.5 text-muted-foreground transition-transform duration-150 group-hover:translate-x-0.5"
              />
            </Link>
          </div>
        </div>

        <div className="flex min-w-0 flex-col justify-between gap-4 p-5">
          <div className="space-y-2">
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-caption font-medium text-muted-foreground">
                <Desktop aria-hidden="true" className="size-3.5" />
                Connected Devices
              </span>
              <Pill
                tone={
                  devices.isPending
                    ? 'blue'
                    : hasDevicesErrorWithoutData
                      ? 'red'
                      : linkedCount > 0
                        ? 'green'
                        : 'gray'
                }
              >
                {devices.isPending
                  ? 'Checking'
                  : hasDevicesErrorWithoutData
                    ? 'Unavailable'
                    : linkedCount > 0
                      ? `${linkedCount} linked`
                      : 'Not linked'}
              </Pill>
            </div>
            <p className="text-body font-medium text-foreground tabular-nums">
              {devices.isPending
                ? 'Checking devices…'
                : hasDevicesErrorWithoutData
                  ? 'Unable to load devices'
                  : linkedCount === 0
                    ? 'No desktop linked yet'
                    : `${linkedCount} ${linkedCount === 1 ? 'device' : 'devices'} linked`}
            </p>
            {devices.isPending ? (
              <p className="text-ui leading-relaxed text-muted-foreground">
                Looking up linked desktop and mobile devices for your Shots account…
              </p>
            ) : hasDevicesErrorWithoutData ? (
              <p role="alert" className="text-ui leading-relaxed text-destructive">
                {settingsErrorMessage(devices.error)}
              </p>
            ) : (
              <>
                <p
                  className={
                    deviceList && deviceList.length > 0
                      ? 'truncate text-ui leading-relaxed text-muted-foreground'
                      : 'text-ui leading-relaxed text-pretty text-muted-foreground'
                  }
                >
                  {deviceList && deviceList.length > 0
                    ? deviceList.map((device) => device.name).join(', ')
                    : 'Install Shots Founder Hub and sign in with your Shots account to sync settings.'}
                </p>
                {devices.isError ? (
                  <p role="alert" className="text-caption text-destructive">
                    Refresh failed: {settingsErrorMessage(devices.error)}
                  </p>
                ) : null}
              </>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-3 pt-1">
            {devices.isError ? (
              <Button
                disabled={devices.isFetching}
                size="sm"
                type="button"
                variant="outline"
                onClick={() => void devices.refetch()}
              >
                Retry
              </Button>
            ) : null}
            <Link
              className="group inline-flex items-center gap-1 text-ui font-medium text-foreground transition-colors hover:text-foreground/80"
              href="/hub/general"
            >
              Device settings
              <ArrowRight
                aria-hidden="true"
                className="size-3.5 text-muted-foreground transition-transform duration-150 group-hover:translate-x-0.5"
              />
            </Link>
          </div>
        </div>

        <div className="flex min-w-0 flex-col justify-between gap-4 p-5">
          <div className="space-y-2">
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-caption font-medium text-muted-foreground">
                <Gift aria-hidden="true" className="size-3.5" />
                Referrals &amp; Team
              </span>
              {referrals.isPending ? (
                <Pill tone="blue">Checking</Pill>
              ) : hasReferralsErrorWithoutData ? (
                <Pill tone="red">Unavailable</Pill>
              ) : referralSummary?.enabled ? (
                <Pill tone="purple">
                  <span className="tabular-nums">{referralSummary.remaining} left</span>
                </Pill>
              ) : (
                <Pill tone="gray">Workspace</Pill>
              )}
            </div>
            <p className="text-body font-medium text-foreground">
              {hasReferralsErrorWithoutData ? 'Unable to load referrals' : 'Share Founder Hub'}
            </p>
            {referrals.isPending ? (
              <p className="text-ui leading-relaxed text-muted-foreground">
                Loading your Founder Hub referral status…
              </p>
            ) : hasReferralsErrorWithoutData ? (
              <p role="alert" className="text-ui leading-relaxed text-destructive">
                {settingsErrorMessage(referrals.error)}
              </p>
            ) : (
              <>
                <p className="text-ui leading-relaxed text-muted-foreground tabular-nums">
                  {referralSummary?.enabled
                    ? `${referralSummary.accepted} accepted · ${referralSummary.remaining} invites remaining · ${referralSummary.months_earned} mo earned.`
                    : 'Invite other founders or claim a referral code directly inside your workspace.'}
                </p>
                {referrals.isError ? (
                  <p role="alert" className="text-caption text-destructive">
                    Refresh failed: {settingsErrorMessage(referrals.error)}
                  </p>
                ) : null}
              </>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-3 pt-1">
            {referrals.isError ? (
              <Button
                disabled={referrals.isFetching}
                size="sm"
                type="button"
                variant="outline"
                onClick={() => void referrals.refetch()}
              >
                Retry
              </Button>
            ) : null}
            <Link
              className="group inline-flex items-center gap-1 text-ui font-medium text-foreground transition-colors hover:text-foreground/80"
              href="/hub/referrals"
            >
              Open referrals
              <ArrowRight
                aria-hidden="true"
                className="size-3.5 text-muted-foreground transition-transform duration-150 group-hover:translate-x-0.5"
              />
            </Link>
          </div>
        </div>
      </section>

      {/* Full-width asymmetric 12-column capture + sync spotlight */}
      <section
        aria-label="Capture and sync workflow"
        className="grid w-full min-w-0 gap-4 xl:grid-cols-12"
      >
        <div className="flex min-w-0 flex-col justify-between gap-6 rounded-[14.4px] border border-border bg-card p-6 xl:col-span-7">
          <div className="flex flex-wrap items-start justify-between gap-4">
            <div className="max-w-xl space-y-2">
              <h2 className="text-lg font-medium tracking-tight text-foreground">
                Turn voice notes and meetings into Shots drafts
              </h2>
              <p className="text-ui leading-relaxed text-muted-foreground">
                Capture spoken product updates in the browser or from the macOS and mobile apps,
                apply one of your structured meeting templates, and hand off directly into Shots
                Studio posts, release notes, and visuals.
              </p>
            </div>
            <div className="flex size-10 shrink-0 items-center justify-center rounded-xl border border-border bg-background text-foreground">
              <Waveform aria-hidden="true" className="size-5" />
            </div>
          </div>

          <div className="grid gap-2 border-t border-[var(--divider,var(--border))] pt-4 sm:grid-cols-3">
            <div className="min-w-0">
              <p className="text-caption text-muted-foreground">Meeting templates</p>
              <p className="mt-0.5 text-ui-lg font-medium text-foreground tabular-nums">
                {FOUNDER_HUB_WEB_TEMPLATES.length} curated formats
              </p>
            </div>
            <div className="min-w-0">
              <p className="text-caption text-muted-foreground">AI prompt shortcuts</p>
              <p className="mt-0.5 text-ui-lg font-medium text-foreground tabular-nums">
                {FOUNDER_HUB_WEB_SHORTCUTS.length} synced presets
              </p>
            </div>
            <div className="min-w-0">
              <p className="text-caption text-muted-foreground">Send to Shots</p>
              <p className="mt-0.5 text-ui-lg font-medium text-foreground">
                Direct draft handoff
              </p>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <ButtonLink href="/create/voice" size="sm">
              <Microphone aria-hidden="true" className="size-3.5" />
              Open Voice Notes
            </ButtonLink>
            <ButtonLink href="/hub/templates" size="sm" variant="outline">
              <FileText aria-hidden="true" className="size-3.5" />
              Manage Templates
            </ButtonLink>
            <ButtonLink href="/hub/intelligence" size="sm" variant="outline">
              <Brain aria-hidden="true" className="size-3.5" />
              Configure AI Models
            </ButtonLink>
          </div>
        </div>

        <div className="flex min-w-0 flex-col justify-between rounded-[14.4px] border border-border bg-card xl:col-span-5">
          <div className="flex items-center justify-between gap-3 border-b border-[var(--divider,var(--border))] px-5 py-4">
            <div className="min-w-0">
              <h2 className="text-ui-lg font-medium text-foreground">
                Desktop &amp; Mobile Sync
              </h2>
              <p className="text-caption text-muted-foreground">
                {devices.isPending
                  ? 'Checking linked desktop and mobile devices…'
                  : hasDevicesErrorWithoutData
                    ? 'Could not load linked device status.'
                    : linkedCount > 0
                      ? 'Devices currently syncing preferences and encrypted notes.'
                      : 'Connect your desktop app to unlock device controls and E2EE sync.'}
              </p>
            </div>
            <Link
              className="shrink-0 text-caption font-medium text-muted-foreground transition-colors hover:text-foreground"
              href="/hub/sync"
            >
              Sync settings
            </Link>
          </div>

          {devices.isPending ? (
            <div className="flex flex-1 items-center px-5 py-6">
              <p role="status" className="text-ui text-muted-foreground">
                Checking linked devices…
              </p>
            </div>
          ) : hasDevicesErrorWithoutData ? (
            <div className="flex flex-1 flex-col items-start justify-center gap-3 px-5 py-6">
              <p role="alert" className="text-ui text-destructive">
                {settingsErrorMessage(devices.error)}
              </p>
              <Button
                disabled={devices.isFetching}
                size="sm"
                type="button"
                variant="outline"
                onClick={() => void devices.refetch()}
              >
                Retry
              </Button>
            </div>
          ) : deviceList && deviceList.length > 0 ? (
            <ul className="flex flex-1 flex-col divide-y divide-[var(--divider,var(--border))]">
              {deviceList.slice(0, 4).map((device) => (
                <li
                  key={device.deviceId}
                  className="flex items-center justify-between gap-3 px-5 py-3.5"
                >
                  <div className="flex min-w-0 items-center gap-3">
                    <div className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-background text-foreground">
                      <Desktop aria-hidden="true" className="size-4" />
                    </div>
                    <div className="min-w-0">
                      <p className="truncate text-ui font-medium text-foreground">{device.name}</p>
                      <p className="truncate text-caption text-muted-foreground">
                        {[device.report.platform, device.report.version]
                          .filter(Boolean)
                          .join(' · ') || 'Connected desktop'}
                      </p>
                    </div>
                  </div>
                  <Pill tone="green">Synced</Pill>
                </li>
              ))}
              {deviceList.length > 4 ? (
                <li className="px-5 py-3">
                  <Link
                    className="inline-flex items-center gap-1 text-caption font-medium text-muted-foreground transition-colors hover:text-foreground"
                    href="/hub/general"
                  >
                    +{deviceList.length - 4} more{' '}
                    {deviceList.length - 4 === 1 ? 'device' : 'devices'} in Device settings
                  </Link>
                </li>
              ) : null}
            </ul>
          ) : (
            <ol className="flex flex-1 flex-col divide-y divide-[var(--divider,var(--border))]">
              <li className="flex items-center justify-between gap-4 px-5 py-3.5">
                <div className="flex min-w-0 items-start gap-3">
                  <span className="mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full border border-border bg-background text-label font-medium text-foreground tabular-nums">
                    1
                  </span>
                  <div className="min-w-0">
                    <p className="text-ui font-medium text-foreground">
                      Install Shots Founder Hub
                    </p>
                    <p className="text-caption text-muted-foreground">
                      Download the macOS, Linux, or Windows app for local-first audio capture.
                    </p>
                  </div>
                </div>
                <ButtonLink className="shrink-0" href="/founder-hub" size="sm" variant="outline">
                  Download
                </ButtonLink>
              </li>
              <li className="flex items-center justify-between gap-4 px-5 py-3.5">
                <div className="flex min-w-0 items-start gap-3">
                  <span className="mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full border border-border bg-background text-label font-medium text-foreground tabular-nums">
                    2
                  </span>
                  <div className="min-w-0">
                    <p className="text-ui font-medium text-foreground">
                      Sign in with your Shots account
                    </p>
                    <p className="text-caption text-muted-foreground">
                      Your templates, shortcuts, AI models, and E2EE vault stay automatically in sync.
                    </p>
                  </div>
                </div>
                <span className="inline-flex shrink-0 items-center gap-1 text-caption text-muted-foreground">
                  <CheckCircle aria-hidden="true" className="size-3.5" />
                  Shots Auth
                </span>
              </li>
            </ol>
          )}
        </div>
      </section>

      {/* Full-width hairline-divided module ledger */}
      <Section
        description="Configure templates, AI providers, calendar automations, and encrypted sync from one workspace."
        title="Capture, AI & Automation"
      >
        <div className="grid w-full min-w-0 overflow-hidden rounded-[14.4px] border border-border bg-card md:grid-cols-2">
          {CAPTURE_AND_AI_ROWS.map((item, idx) => {
            const Icon = item.icon
            const isTopRow = idx < 2
            const isLeftCol = idx % 2 === 0
            return (
              <Link
                key={item.href}
                href={item.href}
                className={[
                  'group flex min-w-0 items-start justify-between gap-4 p-5 transition-colors hover:bg-foreground/[0.025] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                  !isTopRow ? 'border-t border-[var(--divider,var(--border))]' : '',
                  idx === 1 ? 'border-t border-[var(--divider,var(--border))] md:border-t-0' : '',
                  !isLeftCol ? 'md:border-s md:border-[var(--divider,var(--border))]' : '',
                ]
                  .filter(Boolean)
                  .join(' ')}
              >
                <div className="flex min-w-0 items-start gap-3.5">
                  <div className="mt-0.5 flex size-9 shrink-0 items-center justify-center rounded-lg border border-border bg-background text-foreground transition-colors group-hover:border-foreground/20">
                    <Icon aria-hidden="true" className="size-4" />
                  </div>
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <h3 className="text-ui-lg font-medium text-foreground">{item.title}</h3>
                      <span className="rounded-full bg-foreground/[0.06] px-2 py-0.5 text-label text-muted-foreground">
                        {item.meta}
                      </span>
                    </div>
                    <p className="text-ui leading-relaxed text-muted-foreground">
                      {item.description}
                    </p>
                  </div>
                </div>
                <ArrowRight
                  aria-hidden="true"
                  className="mt-1 size-4 shrink-0 text-muted-foreground transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-foreground"
                />
              </Link>
            )
          })}
        </div>
      </Section>

      <Section
        description="Manage contacts, referral invites, and your Founder Hub plan."
        title="Workspace, CRM & Account"
      >
        <div className="grid w-full min-w-0 divide-y divide-[var(--divider,var(--border))] overflow-hidden rounded-[14.4px] border border-border bg-card md:grid-cols-3 md:divide-x md:divide-y-0">
          {WORKSPACE_ROWS.map((item) => {
            const Icon = item.icon
            return (
              <Link
                key={item.href}
                href={item.href}
                className="group flex min-w-0 items-start justify-between gap-3 p-5 transition-colors hover:bg-foreground/[0.025] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
              >
                <div className="min-w-0 space-y-1.5">
                  <div className="flex items-center gap-2 text-foreground">
                    <Icon
                      aria-hidden="true"
                      className="size-4 shrink-0 text-muted-foreground group-hover:text-foreground"
                    />
                    <h3 className="text-ui-lg font-medium">{item.title}</h3>
                  </div>
                  <p className="text-ui leading-relaxed text-muted-foreground">
                    {item.description}
                  </p>
                </div>
                <ArrowRight
                  aria-hidden="true"
                  className="mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-foreground"
                />
              </Link>
            )
          })}
        </div>
      </Section>
    </Page>
  )
}
