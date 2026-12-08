'use client'

import { useQuery } from '@tanstack/react-query'
import { z } from 'zod'
import { founderHubDeviceSchema } from 'screenshot-studio-backend-sdk'
import {
  AddressBook,
  ArrowsClockwise,
  Brain,
  Desktop,
  DownloadSimple,
  FileText,
  Gift,
  Lightning,
  Microphone,
  Sparkle,
  Waveform,
} from '@phosphor-icons/react'
import { Link } from '@/i18n/navigation'
import { Button } from '@/components/ui/button'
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

const QUICK_AREAS = [
  {
    href: '/create/voice',
    title: 'Voice Notes & Send to Shots',
    description:
      'Capture spoken ideas and turn meeting takeaways into Shots posts, release notes, and visuals.',
    icon: Microphone,
    cta: 'Open Voice Notes',
  },
  {
    href: '/hub/templates',
    title: 'Templates & AI Shortcuts',
    description: `${FOUNDER_HUB_WEB_TEMPLATES.length} curated meeting summary templates and ${FOUNDER_HUB_WEB_SHORTCUTS.length} AI prompt shortcuts synced across devices.`,
    icon: FileText,
    cta: 'Manage Templates',
  },
  {
    href: '/hub/intelligence',
    title: 'AI Models & Transcription',
    description: `Use hosted Cloud STT and Cloud LLM on Founder Hub (${FOUNDER_HUB_MONTHLY_PRICE}) or plug in local and BYOK providers.`,
    icon: Brain,
    cta: 'Configure AI',
  },
  {
    href: '/hub/automations',
    title: 'Meetings & Automations',
    description:
      'Connect Google Calendar, Outlook, Google Drive, Slack, Notion, and Linear via Nango.',
    icon: Lightning,
    cta: 'Open Automations',
  },
  {
    href: '/hub/sync',
    title: 'Encrypted Sync & Devices',
    description:
      'Keep SQLite notes, transcripts, and desktop settings synced with end-to-end encryption.',
    icon: ArrowsClockwise,
    cta: 'Manage Sync',
  },
  {
    href: '/hub/crm',
    title: 'CRM, Referrals & Account',
    description:
      'Sync CRM contacts, claim or share referral invites, and manage your Founder Hub account.',
    icon: AddressBook,
    cta: 'Open CRM',
  },
] as const

/**
 * Dedicated in-app landing home for Shots Founder Hub (`/hub`), separated from
 * general Shots Settings so Founder Hub lives in its own workspace experience.
 */
export function FounderHubOverview({
  userId,
  workspaceName,
  hasFounderHubCloud,
}: FounderHubOverviewProps) {
  const devices = useQuery({
    queryKey: ['founder-hub-devices', userId],
    queryFn: ({ signal }) =>
      settingsRequest('/api/founder-hub/devices', z.array(founderHubDeviceSchema), { signal }),
    refetchInterval: 30_000,
  })

  const deviceList = devices.data
  const hasDevicesErrorWithoutData = !deviceList && devices.isError
  const planTitle = hasFounderHubCloud ? 'Founder Hub Cloud Active' : 'Starter Free Sandbox'

  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-6 px-6 py-8">
      <section className="rounded-2xl border border-border bg-background p-6">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="max-w-2xl space-y-2">
            <div className="inline-flex items-center gap-2 rounded-full border border-border bg-card px-3 py-1 text-xs font-medium text-muted-foreground">
              <Waveform aria-hidden="true" className="size-3.5 text-foreground" />
              Shots Founder Hub · {workspaceName}
            </div>
            <h1 className="text-2xl font-semibold tracking-tight text-foreground">
              Your voice, meetings, and distribution hub
            </h1>
            <p className="text-sm leading-relaxed text-muted-foreground">
              Manage your local-first desktop and mobile capture apps, meeting templates, AI models,
              encrypted sync, CRM connections, and Send-to-Shots workflow in one dedicated space.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button asChild>
              <Link href="/create/voice">
                <Microphone aria-hidden="true" className="mr-1.5 size-4" />
                Voice notes
              </Link>
            </Button>
            <Button asChild variant="outline">
              <Link href="/founder-hub">
                <DownloadSimple aria-hidden="true" className="mr-1.5 size-4" />
                Desktop app
              </Link>
            </Button>
          </div>
        </div>

        <div className="mt-6 grid gap-3 sm:grid-cols-3">
          <div className="rounded-xl border border-border bg-card p-4">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-medium text-muted-foreground">Plan & Cloud AI</span>
              <Sparkle aria-hidden="true" className="size-4 text-muted-foreground" />
            </div>
            <p className="mt-2 text-base font-semibold text-foreground">{planTitle}</p>
            <p className="mt-1 text-xs text-muted-foreground">
              {hasFounderHubCloud
                ? 'Cloud STT, Cloud LLM, dictation, and E2EE CloudSync unlocked.'
                : `Upgrade to Founder Hub (${FOUNDER_HUB_MONTHLY_PRICE}) to unlock Cloud STT, LLM, and E2EE sync.`}
            </p>
            {!hasFounderHubCloud ? (
              <div className="mt-3">
                <Button asChild size="sm" variant="outline">
                  <Link href="/settings/billing?plan=founder_hub">
                    Upgrade · {FOUNDER_HUB_MONTHLY_PRICE}
                  </Link>
                </Button>
              </div>
            ) : null}
          </div>

          <div className="rounded-xl border border-border bg-card p-4">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-medium text-muted-foreground">Connected Devices</span>
              <Desktop aria-hidden="true" className="size-4 text-muted-foreground" />
            </div>
            <p className="mt-2 text-base font-semibold text-foreground">
              {devices.isPending
                ? 'Checking devices…'
                : hasDevicesErrorWithoutData
                  ? 'Unable to load devices'
                  : (deviceList?.length ?? 0) === 0
                    ? 'No desktop linked yet'
                    : `${deviceList!.length} ${deviceList!.length === 1 ? 'device' : 'devices'} linked`}
            </p>
            {devices.isPending ? (
              <p className="mt-1 text-xs text-muted-foreground">
                Looking up linked desktop and mobile devices…
              </p>
            ) : hasDevicesErrorWithoutData ? (
              <p role="alert" className="mt-1 text-xs text-destructive">
                {settingsErrorMessage(devices.error)}
              </p>
            ) : (
              <>
                <p className="mt-1 text-xs text-muted-foreground">
                  {deviceList && deviceList.length > 0
                    ? deviceList.map((device) => device.name).join(', ')
                    : 'Install Shots Founder Hub and sign in with your Shots account to sync settings.'}
                </p>
                {devices.isError ? (
                  <p role="alert" className="mt-1 text-xs text-destructive">
                    Refresh failed: {settingsErrorMessage(devices.error)}
                  </p>
                ) : null}
              </>
            )}
            <div className="mt-3 flex flex-wrap items-center gap-2">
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
              <Button asChild size="sm" variant="outline">
                <Link href="/hub/general">Device settings</Link>
              </Button>
            </div>
          </div>

          <div className="rounded-xl border border-border bg-card p-4">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-medium text-muted-foreground">Referrals & Team</span>
              <Gift aria-hidden="true" className="size-4 text-muted-foreground" />
            </div>
            <p className="mt-2 text-base font-semibold text-foreground">Share Founder Hub</p>
            <p className="mt-1 text-xs text-muted-foreground">
              Invite other founders or claim a referral code directly inside your workspace.
            </p>
            <div className="mt-3">
              <Button asChild size="sm" variant="outline">
                <Link href="/hub/referrals">Open Referrals</Link>
              </Button>
            </div>
          </div>
        </div>
      </section>

      <section aria-label="Founder Hub modules" className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
        {QUICK_AREAS.map((area) => {
          const Icon = area.icon
          return (
            <div
              key={area.href}
              className="flex flex-col justify-between rounded-2xl border border-border bg-background p-5 transition-colors hover:border-foreground/25"
            >
              <div>
                <div className="flex size-9 items-center justify-center rounded-xl border border-border bg-card text-foreground">
                  <Icon aria-hidden="true" className="size-4" />
                </div>
                <h2 className="mt-4 text-base font-semibold text-foreground">{area.title}</h2>
                <p className="mt-1.5 text-sm leading-relaxed text-muted-foreground">
                  {area.description}
                </p>
              </div>
              <div className="mt-5">
                <Button asChild size="sm" variant="outline">
                  <Link href={area.href}>{area.cta}</Link>
                </Button>
              </div>
            </div>
          )
        })}
      </section>
    </div>
  )
}
