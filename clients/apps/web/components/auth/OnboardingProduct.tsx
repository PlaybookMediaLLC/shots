'use client'

import { ArrowRightIcon } from '@phosphor-icons/react/dist/ssr/ArrowRight'
import { PaletteIcon } from '@phosphor-icons/react/dist/ssr/Palette'
import { RocketLaunchIcon } from '@phosphor-icons/react/dist/ssr/RocketLaunch'
import { SpinnerGapIcon } from '@phosphor-icons/react/dist/ssr/SpinnerGap'
import { type FormEvent, useEffect, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { OnboardingReview } from '@/components/onboarding/OnboardingReview'
import { IdealCustomerProfileForm } from '@/components/workspace/WorkspaceIdealCustomerProfile'
import { ProductProfileForm } from '@/components/workspace/WorkspaceProductProfile'
import { trackFirstValueReached, trackFunnelEvent } from '@/lib/analytics'
import { trackOnboarding } from '@/lib/onboarding/funnel'
import { platformHref } from '@/lib/platform/navigation'
import { writeWorkspaceMode } from '@/lib/platform/workspace-mode'
import type { StoredIdealCustomerProfile } from '@/lib/tenant/ideal-customer-profile'
import type { StoredOnboardingRun } from '@/lib/tenant/onboarding-runs'
import type { StoredProductProfile } from '@/lib/tenant/product-profile'
import { useTRPCClient } from '@/lib/trpc/react'
import { getAuthErrorMessage } from './error-message'
import { authInputClassName, Divider, FormAlert, SubmitButton } from './fields'

type Stage =
  | { kind: 'url'; manual: boolean; problem: string | null }
  | { kind: 'reading'; startedAt: number }
  | { extracted: boolean; kind: 'review'; run: StoredOnboardingRun }
  | { kind: 'manual' }
  | { error: string | null; kind: 'launching' }

/** The pages the first campaign cites: the run's best few, as the old read used. */
const CAMPAIGN_PAGES = 4

function Heading({ children, lead }: { children: string; lead: string }) {
  return (
    <div>
      <h1 className="text-2xl font-semibold tracking-tight text-white">{children}</h1>
      <p className="mt-1.5 text-sm leading-relaxed text-neutral-400">{lead}</p>
    </div>
  )
}

function Elapsed({ startedAt }: { startedAt: number }) {
  const [now, setNow] = useState(startedAt)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1_000)
    return () => clearInterval(timer)
  }, [])
  return <span className="tabular-nums">{Math.max(0, Math.round((now - startedAt) / 1_000))}s</span>
}

/**
 * Onboarding's final step: choose your starting workflow (Studio or Launches)
 * and either jump straight into visuals/publishing or paste your product URL
 * so Shots drafts a cited product brief and opens your first campaign.
 */
export function OnboardingProduct({
  agentEnabled,
  campaignsEnabled,
  initialIcp,
  initialProfile,
  initialRun,
}: {
  /** The onboarding:agent feature; off means manual-only onboarding. */
  agentEnabled: boolean
  /** Without the campaign workflow, confirming saves the profile and opens the app. */
  campaignsEnabled: boolean
  initialIcp: StoredIdealCustomerProfile | null
  initialProfile: StoredProductProfile | null
  /** The newest run, so a reload resumes its review. */
  initialRun: StoredOnboardingRun | null
}) {
  const trpcClient = useTRPCClient()
  const [goal, setGoal] = useState<'audience' | 'launches'>(
    campaignsEnabled ? 'launches' : 'audience'
  )
  const [profile, setProfile] = useState(initialProfile)
  const [icp, setIcp] = useState(initialIcp)
  const [pages, setPages] = useState<string[]>(
    initialRun?.discoveredUrls.slice(0, CAMPAIGN_PAGES) ?? []
  )
  const [url, setUrl] = useState(initialProfile?.url ?? '')
  const [sentence, setSentence] = useState('')
  const [formKey, setFormKey] = useState(0)
  const [stage, setStage] = useState<Stage>(
    !agentEnabled
      ? { kind: 'manual' }
      : initialProfile && initialRun
        ? { extracted: true, kind: 'review', run: initialRun }
        : initialProfile
          ? { kind: 'manual' }
          : { kind: 'url', manual: false, problem: null }
  )
  const readingRef = useRef(false)
  const launchingRef = useRef(false)

  // Persist the selected starting mode as the workspace default.
  useEffect(() => {
    writeWorkspaceMode(goal === 'audience' ? 'studio' : 'launches')
  }, [goal])

  function enterStudio(
    href: '/home' | '/publish?onboarding=audience',
    path: 'audience' | 'skip' = 'audience'
  ) {
    trackFunnelEvent('onboarding_path_chosen', { mode: 'studio', path })
    writeWorkspaceMode('studio')
    window.location.assign(platformHref(window.location.pathname, href))
  }

  function enterLaunches(href: '/workflows/sources' | '/home') {
    trackFunnelEvent('onboarding_path_chosen', { mode: 'launches', path: 'releases' })
    writeWorkspaceMode('launches')
    window.location.assign(platformHref(window.location.pathname, href))
  }

  async function readSite(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault()
    if (readingRef.current) return
    readingRef.current = true
    trackFunnelEvent('onboarding_path_chosen', {
      mode: goal === 'audience' ? 'studio' : 'launches',
      path: goal === 'audience' ? 'audience' : 'releases',
    })
    trackOnboarding('onboarding_product_started', { path: 'url' })
    setStage({ kind: 'reading', startedAt: Date.now() })
    try {
      const result = await trpcClient.onboarding.start.mutate({
        sentence: sentence.trim() || undefined,
        url: url.trim(),
      })
      if (!result.productProfile) {
        setStage({
          kind: 'url',
          manual: true,
          problem: `We could not read that site${result.reason ? `: ${result.reason}` : '.'} Describe your product below instead.`,
        })
        return
      }
      setProfile(result.productProfile)
      setIcp(result.idealCustomerProfile)
      setPages(result.pages.slice(0, CAMPAIGN_PAGES))
      setFormKey((key) => key + 1)
      setStage({ extracted: result.extracted, kind: 'review', run: result.run })
    } catch (error) {
      setStage({
        kind: 'url',
        manual: true,
        problem: `${getAuthErrorMessage(error, 'We could not read that site.')} Describe your product below instead.`,
      })
    } finally {
      readingRef.current = false
    }
  }

  async function launch(saved: StoredProductProfile): Promise<void> {
    if (launchingRef.current) return
    launchingRef.current = true
    setProfile(saved)
    trackOnboarding('onboarding_profile_confirmed', {
      extracted: stage.kind === 'review' && stage.extracted,
    })
    if (goal === 'audience' || !campaignsEnabled) {
      trackFunnelEvent('onboarding_path_chosen', { mode: 'studio', path: 'audience' })
      writeWorkspaceMode('studio')
      window.location.assign(platformHref(window.location.pathname, '/publish?onboarding=audience'))
      return
    }
    writeWorkspaceMode('launches')
    setStage({ error: null, kind: 'launching' })
    const startedAt = Date.now()
    try {
      const started = await trpcClient.onboarding.startCampaign.mutate({ pages })
      const durationMs = Date.now() - startedAt
      trackOnboarding(
        started.created ? 'onboarding_campaign_created' : 'onboarding_campaign_resumed',
        {
          duration_ms: durationMs,
        }
      )
      trackOnboarding('onboarding_campaign_ready', {
        duration_ms: durationMs,
        source: 'onboarding_product',
      })
      trackFirstValueReached('campaign_ready')
      window.location.assign(
        platformHref(window.location.pathname, `/campaigns/${started.campaignId}/spec`)
      )
    } catch (error) {
      launchingRef.current = false
      trackOnboarding('onboarding_campaign_failed', { duration_ms: Date.now() - startedAt })
      setStage({
        error: getAuthErrorMessage(error, 'Your campaign could not be opened.'),
        kind: 'launching',
      })
    }
  }

  if (stage.kind === 'launching') {
    return (
      <div className="mx-auto flex w-full max-w-lg flex-1 flex-col justify-center gap-6 px-6 py-12">
        <Heading lead="Your product brief is saved. Review the campaign spec before generating or approving any posts.">
          Opening your first campaign
        </Heading>
        {stage.error ? (
          <div className="flex flex-col gap-3">
            <FormAlert>{stage.error}</FormAlert>
            <Button
              className="w-fit rounded-lg"
              onClick={() => setStage({ kind: 'manual' })}
              variant="outline"
            >
              Back to your product
            </Button>
          </div>
        ) : (
          <div
            className="flex items-center gap-2.5 rounded-xl border border-white/[0.08] bg-white/[0.03] px-4 py-3 text-sm text-neutral-300"
            role="status"
          >
            <SpinnerGapIcon aria-hidden="true" className="size-4 animate-spin text-white" />
            Opening campaign…
          </div>
        )}
      </div>
    )
  }

  if (stage.kind === 'review' && profile) {
    return (
      <div className="flex flex-1 flex-col gap-6 px-6 py-8 md:py-10">
        <Heading
          lead={
            stage.extracted
              ? 'We read your homepage and are reading the rest of your site. Accept or fix each field — anything you accept or edit stays locked.'
              : 'We could only read your homepage’s title and description so far. The rest fills in as we read your site.'
          }
        >
          Does this look right?
        </Heading>
        <OnboardingReview
          icp={icp}
          key={formKey}
          onConfirm={(confirmed) => void launch(confirmed)}
          onManual={() => setStage({ kind: 'manual' })}
          profile={profile}
          run={stage.run}
        />
      </div>
    )
  }

  if (stage.kind === 'manual' || stage.kind === 'review') {
    return (
      <div className="flex flex-1 flex-col gap-8 px-6 py-8 md:py-10">
        <Heading lead="Describe your product and who it is for. What you write stays as you wrote it.">
          Describe your product
        </Heading>
        <ProductProfileForm
          canManage
          initialUrl={url}
          key={`manual-${formKey}`}
          onSaved={launch}
          profile={profile}
          submitLabel="Looks right"
        />
        <section aria-labelledby="icp-manual-heading" className="flex flex-col gap-4">
          <h2 className="text-base font-medium text-white" id="icp-manual-heading">
            Your ideal customer <span className="text-neutral-400">(optional)</span>
          </h2>
          <IdealCustomerProfileForm
            canManage
            onSaved={setIcp}
            profile={icp}
            submitLabel="Save ideal customer"
          />
        </section>
        {agentEnabled ? (
          <Button
            variant="custom"
            size={null}
            className="w-fit text-sm text-neutral-400 underline underline-offset-4 hover:text-white"
            onClick={() => setStage({ kind: 'url', manual: false, problem: null })}
            type="button"
          >
            Read my site instead
          </Button>
        ) : null}
      </div>
    )
  }

  const showStudioFastPath = goal === 'audience' || !campaignsEnabled

  return (
    <div className="flex flex-1 flex-col justify-center gap-8 px-6 py-8 md:py-10">
      <form className="mx-auto flex w-full max-w-lg flex-col gap-6" onSubmit={readSite}>
        <Heading
          lead={
            campaignsEnabled
              ? 'Pick how you want to start — Create, Publish, and Campaigns are always available in your sidebar.'
              : 'Jump straight into visuals and publishing, or let Shots learn your product from your website.'
          }
        >
          Choose how you start
        </Heading>

        {campaignsEnabled ? (
          <RadioGroup
            aria-label="Starting workflow"
            className="grid grid-cols-1 gap-2.5 sm:grid-cols-2"
            disabled={stage.kind === 'reading'}
            onValueChange={(value) => {
              if (value === 'audience' || value === 'launches') {
                setGoal(value)
                writeWorkspaceMode(value === 'audience' ? 'studio' : 'launches')
              }
            }}
            value={goal}
          >
            <Label className="flex cursor-pointer flex-col items-start gap-2 rounded-xl border border-white/[0.08] bg-white/[0.02] p-3.5 text-left font-normal text-neutral-300 transition-colors hover:border-white/[0.18] hover:bg-white/[0.04] hover:text-white has-[[data-state=checked]]:border-white/40 has-[[data-state=checked]]:bg-white/[0.08] has-[[data-state=checked]]:text-white has-[[data-state=checked]]:shadow-[0_0_0_1px_rgba(255,255,255,0.12)] has-[:focus-visible]:ring-[3px] has-[:focus-visible]:ring-white/20">
              <span className="flex w-full items-center justify-between gap-2">
                <span className="flex items-center gap-2 text-sm font-medium text-white">
                  <PaletteIcon aria-hidden="true" className="size-4 shrink-0" />
                  Studio
                </span>
                <RadioGroupItem
                  className="border-white/30 text-white [&_[data-slot=radio-group-indicator]_svg]:fill-white"
                  value="audience"
                />
              </span>
              <span className="text-xs leading-relaxed text-neutral-400">
                Turn screenshots into polished visuals and publish to your channels.
              </span>
            </Label>

            <Label className="flex cursor-pointer flex-col items-start gap-2 rounded-xl border border-white/[0.08] bg-white/[0.02] p-3.5 text-left font-normal text-neutral-300 transition-colors hover:border-white/[0.18] hover:bg-white/[0.04] hover:text-white has-[[data-state=checked]]:border-white/40 has-[[data-state=checked]]:bg-white/[0.08] has-[[data-state=checked]]:text-white has-[[data-state=checked]]:shadow-[0_0_0_1px_rgba(255,255,255,0.12)] has-[:focus-visible]:ring-[3px] has-[:focus-visible]:ring-white/20">
              <span className="flex w-full items-center justify-between gap-2">
                <span className="flex items-center gap-2 text-sm font-medium text-white">
                  <RocketLaunchIcon aria-hidden="true" className="size-4 shrink-0" />
                  Launches
                </span>
                <RadioGroupItem
                  className="border-white/30 text-white [&_[data-slot=radio-group-indicator]_svg]:fill-white"
                  value="launches"
                />
              </span>
              <span className="text-xs leading-relaxed text-neutral-400">
                Turn releases into specs, launch kits, and multi-channel campaigns.
              </span>
            </Label>
          </RadioGroup>
        ) : null}

        {showStudioFastPath ? (
          <>
            <div className="flex flex-col gap-3 rounded-xl border border-white/[0.1] bg-white/[0.03] p-4">
              <div>
                <p className="text-sm font-medium text-white">Jump straight into Studio</p>
                <p className="mt-0.5 text-xs leading-relaxed text-neutral-400">
                  No site setup required. Connect a social account or open the visual editor right
                  now.
                </p>
              </div>
              <div className="flex flex-wrap gap-2">
                <Button
                  className="h-9 flex-1 rounded-lg bg-white text-black hover:bg-neutral-200"
                  disabled={stage.kind === 'reading'}
                  onClick={() => enterStudio('/publish?onboarding=audience')}
                  type="button"
                >
                  Connect socials &amp; write
                  <ArrowRightIcon aria-hidden="true" className="size-3.5" />
                </Button>
                <Button
                  className="h-9 flex-1 rounded-lg border-white/[0.14] bg-transparent text-white hover:bg-white/[0.06] hover:text-white"
                  disabled={stage.kind === 'reading'}
                  onClick={() => enterStudio('/home')}
                  type="button"
                  variant="outline"
                >
                  Open Studio
                </Button>
              </div>
            </div>
            <Divider>Or teach Shots your brand (optional)</Divider>
          </>
        ) : null}

        <div className="space-y-2">
          <Label className="text-sm font-medium text-neutral-200" htmlFor="product-site-url">
            Product URL
          </Label>
          <Input
            className={`${authInputClassName} text-white placeholder:text-neutral-400`}
            disabled={stage.kind === 'reading'}
            id="product-site-url"
            onChange={(event) => setUrl(event.target.value)}
            placeholder="https://acme.com"
            required
            type="url"
            value={url}
          />
        </div>
        <div className="space-y-2">
          <Label className="text-sm font-medium text-neutral-200" htmlFor="product-site-sentence">
            In one sentence, what does it do?{' '}
            <span className="font-normal text-neutral-400">Optional</span>
          </Label>
          <Input
            className={`${authInputClassName} text-white placeholder:text-neutral-400`}
            disabled={stage.kind === 'reading'}
            id="product-site-sentence"
            maxLength={300}
            onChange={(event) => setSentence(event.target.value)}
            placeholder="Invoicing that runs itself for small agencies"
            value={sentence}
          />
        </div>
        {stage.kind === 'reading' ? (
          <div
            aria-live="polite"
            className="flex items-center gap-2.5 rounded-xl border border-white/[0.08] bg-white/[0.03] px-3.5 py-2.5 text-sm text-neutral-300"
            role="status"
          >
            <SpinnerGapIcon
              aria-hidden="true"
              className="size-4 shrink-0 animate-spin text-white"
            />
            <span>
              Reading your site… <Elapsed startedAt={stage.startedAt} />. Usually takes under 10
              seconds.
            </span>
          </div>
        ) : null}
        {stage.kind === 'url' && stage.problem ? <FormAlert>{stage.problem}</FormAlert> : null}
        <SubmitButton busy={stage.kind === 'reading'} busyLabel="Reading your site…">
          Read my site
        </SubmitButton>
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          {stage.kind === 'url' && !stage.manual ? (
            <Button
              variant="custom"
              size={null}
              className="w-fit text-sm text-neutral-400 underline underline-offset-4 hover:text-white"
              onClick={() => {
                trackOnboarding('onboarding_product_started', { path: 'manual' })
                setStage({ kind: 'url', manual: true, problem: null })
              }}
              type="button"
            >
              Describe it yourself instead
            </Button>
          ) : null}
          {!showStudioFastPath ? (
            <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
              <Button
                className="h-auto p-0 text-sm text-neutral-400 hover:text-white"
                disabled={stage.kind === 'reading'}
                onClick={() => enterLaunches('/workflows/sources')}
                size={null}
                type="button"
                variant="link"
              >
                Connect GitHub
              </Button>
              <Button
                className="h-auto p-0 text-sm text-neutral-300 hover:text-white"
                disabled={stage.kind === 'reading'}
                onClick={() => enterStudio('/publish?onboarding=audience', 'skip')}
                size={null}
                type="button"
                variant="link"
              >
                Skip to Publish →
              </Button>
            </div>
          ) : null}
        </div>
      </form>
      {stage.kind === 'url' && stage.manual ? (
        <section
          aria-labelledby="product-manual-heading"
          className="mx-auto flex w-full max-w-lg flex-col gap-4 border-t border-white/[0.08] pt-6"
        >
          <h2 className="text-base font-medium text-white" id="product-manual-heading">
            Describe your product
          </h2>
          <ProductProfileForm
            canManage
            initialUrl={url}
            key={`manual-${formKey}`}
            onSaved={launch}
            profile={profile}
            submitLabel="Looks right"
          />
        </section>
      ) : null}
    </div>
  )
}
