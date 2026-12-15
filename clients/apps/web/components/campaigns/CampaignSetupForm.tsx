'use client'

import { useRouter } from 'next/navigation'
import type { BackendReleaseDetail } from 'screenshot-studio-backend-sdk'
import { type FormEvent, type ReactNode, useRef, useState } from 'react'
import { CheckCircleIcon } from '@phosphor-icons/react/dist/ssr/CheckCircle'
import { LightningIcon } from '@phosphor-icons/react/dist/ssr/Lightning'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { Group, Pill, Row, Section } from '@/components/platform-ui'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { getErrorMessage } from '@/components/workspace/settings-client'
import { trackEvent } from '@/lib/analytics'
import { briefValidationMessage, normalizeProductUrl } from '@/lib/campaigns/brief-form'
import {
  buildFastLaunchDrafts,
  DEFAULT_FAST_LAUNCH_CHANNELS,
  FAST_LAUNCH_CHANNELS,
  fastLaunchValidationError,
  type FastLaunchChannel,
  type FastLaunchDraft,
} from '@/lib/campaigns/fast-launch'
import { draftsApi } from '@/lib/content-drafts/client'
import { draftPostBody } from '@/lib/platform/asset-handoff'
import { useUnsavedCampaignChanges } from '@/components/campaigns/useUnsavedCampaignChanges'
import {
  campaignCreateSchema,
  productSurfaceCreateSchema,
  releaseCreateSchema,
  productEnvironments,
} from '@/lib/tenant/schemas'
import { useTRPCClient } from '@/lib/trpc/react'
import {
  Select as UiSelect,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from '@/components/ui/select'

/**
 * Campaign creation supports both:
 * 1. Fast Launch (default): 2-screen Guided Brief -> Review Launch Kit path so
 *    solo/small teams can generate and review release copy without manually
 *    configuring a ProductSurface or traversing 5 mandatory stage tabs.
 * 2. Classic draft creation (`Create campaign`): saves the release & campaign
 *    and opens the full multi-stage campaign workspace immediately.
 */

type Surface = { environment: string; id: string; name: string; url: string }

type CampaignSetupFormProps = {
  canCreate: boolean
  canManageProducts: boolean
  surfaces: Surface[]
  release?: Pick<BackendReleaseDetail, 'id' | 'title' | 'benefitStatement' | 'audience'>
}

type FastLaunchResult = {
  campaignId: string
  drafts: FastLaunchDraft[]
  objective: string
  releaseId: string | undefined
  specStarted: boolean
  title: string
}

const NEW_PRODUCT = 'new'

const inputClassName = 'h-10 rounded-lg'
const textareaClassName = 'min-h-24 rounded-lg'
const selectClassName =
  'h-10 w-full rounded-lg border border-input bg-transparent px-3 text-sm disabled:opacity-50 dark:bg-input/30'

/** A label above its control, inside a free-form Row. */
function Field({
  children,
  htmlFor,
  label,
}: {
  children: ReactNode
  htmlFor: string
  label: string
}) {
  return (
    <div className="grid gap-2">
      <Label htmlFor={htmlFor}>{label}</Label>
      {children}
    </div>
  )
}

function field(data: FormData, name: string): string {
  return String(data.get(name) ?? '').trim()
}

function parseSourceUrls(value: string): string[] {
  return value
    .split(/\s+/)
    .map((url) => url.trim())
    .filter(Boolean)
}

export function CampaignSetupForm({
  canCreate,
  canManageProducts,
  surfaces: initialSurfaces,
  release: existingRelease,
}: CampaignSetupFormProps) {
  const router = useRouter()
  const trpcClient = useTRPCClient()
  const formRef = useRef<HTMLFormElement>(null)
  const startedAt = useRef(Date.now())
  const [idempotencyKey] = useState(() => crypto.randomUUID())
  const [surfaces, setSurfaces] = useState(initialSurfaces)
  // A campaign needs what shipped, not a product: one can be added here or later.
  const [surfaceChoice, setSurfaceChoice] = useState(initialSurfaces[0]?.id ?? '')
  const [channels, setChannels] = useState<FastLaunchChannel[]>(DEFAULT_FAST_LAUNCH_CHANNELS)
  const [error, setError] = useState<string | null>(null)
  const [isSaving, setIsSaving] = useState(false)
  const [savingMode, setSavingMode] = useState<'draft' | 'fast-launch' | null>(null)
  const [openingChannel, setOpeningChannel] = useState<FastLaunchChannel | null>(null)
  const [fastLaunchResult, setFastLaunchResult] = useState<FastLaunchResult | null>(null)
  const [values, setValues] = useState<Record<string, string>>({})
  const [dirty, setDirty] = useState(false)
  useUnsavedCampaignChanges(dirty)
  const isNewProduct = surfaceChoice === NEW_PRODUCT

  const toggleChannel = (channel: FastLaunchChannel, checked: boolean) => {
    setChannels((current) =>
      checked
        ? current.includes(channel)
          ? current
          : [...current, channel]
        : current.filter((item) => item !== channel)
    )
  }

  async function createProduct(data: FormData, created: string[]): Promise<string> {
    const name = field(data, 'productName')
    const { productSurface } = await trpcClient.productSurface.create.mutate({
      environment: field(data, 'environment') as (typeof productEnvironments)[number],
      name,
      url: normalizeProductUrl(field(data, 'appUrl')),
    })
    created.push(productSurface.id)
    setSurfaces((current) => [...current, productSurface])
    setSurfaceChoice(productSurface.id)
    const marketingUrl = normalizeProductUrl(field(data, 'marketingUrl'))
    if (marketingUrl) {
      const marketing = await trpcClient.productSurface.create.mutate({
        name: `${name} marketing site`,
        url: marketingUrl,
      })
      created.push(marketing.productSurface.id)
    }
    trackEvent('product_surface_created', { source: 'campaign_setup' })
    // Select the new surface so a retry after a later failure reuses it
    // instead of colliding with the name it just took.
    return productSurface.id
  }

  async function submitCampaign(mode: 'draft' | 'fast-launch', form: HTMLFormElement): Promise<void> {
    if (isSaving) return
    setError(null)
    setIsSaving(true)
    setSavingMode(mode)
    const data = new FormData(form)
    const createdProducts: string[] = []
    let releaseSaved = false
    try {
      const title = field(data, 'title')
      const benefitStatement = field(data, 'benefitStatement')
      const audience = existingRelease?.audience ?? field(data, 'audience')
      const sourceUrls = parseSourceUrls(field(data, 'sourceUrls'))

      if (mode === 'fast-launch') {
        const fastError = fastLaunchValidationError({
          audience: audience || undefined,
          benefitStatement,
          channels,
          sourceUrls,
          title,
        })
        if (fastError) throw new Error(fastError)
      }

      let releaseId = existingRelease?.id
      if (!existingRelease) {
        const parsed = releaseCreateSchema.safeParse({
          audience: audience || undefined,
          benefitStatement,
          description: field(data, 'description') || undefined,
          sourceUrls,
          title,
        })
        if (!parsed.success) throw new Error(briefValidationMessage(parsed.error))
        if (!benefitStatement && !parsed.data.sourceUrls?.length) {
          throw new Error('Why it matters: enter a benefit or add a source link.')
        }
        if (isNewProduct) {
          const product = productSurfaceCreateSchema.safeParse({
            name: field(data, 'productName'),
            url: normalizeProductUrl(field(data, 'appUrl')),
            environment: field(data, 'environment'),
          })
          if (!product.success) throw new Error(briefValidationMessage(product.error))
          const marketingUrl = normalizeProductUrl(field(data, 'marketingUrl'))
          if (marketingUrl) {
            const marketing = productSurfaceCreateSchema.safeParse({
              name: `${product.data.name} marketing site`,
              url: marketingUrl,
            })
            if (!marketing.success)
              throw new Error(`Marketing site: ${briefValidationMessage(marketing.error)}`)
          }
        }
        const productSurfaceId = isNewProduct
          ? await createProduct(data, createdProducts)
          : surfaceChoice || undefined
        const { release } = await trpcClient.release.create.mutate({
          ...parsed.data,
          idempotencyKey,
          productSurfaceId,
        })
        releaseSaved = true
        releaseId = release.id
        trackEvent('release_created', { source: 'campaign_setup' })
      }
      const campaignInput = campaignCreateSchema.safeParse({
        audience: audience || undefined,
        name: title,
        objective: benefitStatement || title,
        releaseId,
      })
      if (!campaignInput.success) throw new Error(briefValidationMessage(campaignInput.error))
      const { campaign } = await trpcClient.campaign.create.mutate({
        ...campaignInput.data,
        idempotencyKey,
      })
      trackEvent('campaign_draft_created', {
        elapsedSeconds: Math.round((Date.now() - startedAt.current) / 1_000),
      })
      setDirty(false)

      if (mode === 'fast-launch') {
        // Kick off spec generation in the background when available without blocking Screen 2 review.
        let specStarted = false
        try {
          await trpcClient.launch.spec.generate.mutate({ campaignId: campaign.id })
          specStarted = true
        } catch {
          specStarted = false
        }
        setFastLaunchResult({
          campaignId: campaign.id,
          drafts: buildFastLaunchDrafts({
            audience: audience || undefined,
            benefitStatement,
            channels,
            sourceUrls,
            title,
          }),
          objective: benefitStatement || title,
          releaseId,
          specStarted,
          title,
        })
        setIsSaving(false)
        setSavingMode(null)
        return
      }

      router.push(`/campaigns/${campaign.id}`)
    } catch (requestError) {
      const cleanupFailures: string[] = []
      if (!releaseSaved) {
        for (const surfaceId of createdProducts.toReversed()) {
          try {
            await trpcClient.productSurface.delete.mutate({ surfaceId })
            setSurfaces((current) => current.filter((surface) => surface.id !== surfaceId))
            setSurfaceChoice((current) => (current === surfaceId ? NEW_PRODUCT : current))
          } catch {
            cleanupFailures.push(surfaceId)
          }
        }
      }
      setError(
        getErrorMessage(requestError) +
          (cleanupFailures.length ? ' The product was kept; select it when retrying.' : '')
      )
      setIsSaving(false)
      setSavingMode(null)
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault()
    await submitCampaign('draft', event.currentTarget)
  }

  async function openDraftInPublish(draft: FastLaunchDraft): Promise<void> {
    if (!fastLaunchResult || openingChannel) return
    setOpeningChannel(draft.channel)
    setError(null)
    try {
      const created = await draftsApi.create({
        body: draftPostBody({ caption: draft.text, media: [] }),
        plainText: draft.text,
        ...(fastLaunchResult.releaseId ? { releaseId: fastLaunchResult.releaseId } : {}),
        requestKey: crypto.randomUUID(),
        title: `${fastLaunchResult.title} (${draft.label})`,
      })
      router.push(`/publish/${encodeURIComponent(created.id)}`)
    } catch (requestError) {
      setError(getErrorMessage(requestError))
      setOpeningChannel(null)
    }
  }

  if (!canCreate) {
    return (
      <p className="text-sm text-muted-foreground">
        Your role cannot create campaigns. Ask a workspace admin for creator access.
      </p>
    )
  }

  if (fastLaunchResult) {
    return (
      <div className="flex flex-col gap-6" data-testid="fast-launch-review">
        <section className="rounded-xl border border-border bg-card p-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2.5">
              <CheckCircleIcon
                aria-hidden="true"
                className="size-5 shrink-0 text-emerald-600 dark:text-emerald-400"
                weight="fill"
              />
              <div>
                <h2 className="text-base font-medium text-foreground">
                  {fastLaunchResult.title}
                </h2>
                <p className="text-xs text-muted-foreground">
                  {fastLaunchResult.objective}
                </p>
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Pill tone="green">Step 2 of 2 · Review &amp; launch</Pill>
              {fastLaunchResult.specStarted ? (
                <Pill tone="blue">AI brief generating in background</Pill>
              ) : null}
            </div>
          </div>
          <p className="mt-3 text-xs text-muted-foreground">
            Your campaign is saved with no product setup required. Edit any channel draft below and
            send it straight to Publish &amp; Calendar, or open the full campaign workspace anytime.
          </p>
        </section>

        {error ? (
          <Alert
            className="rounded-xl border-0 bg-red-500/5 ring-1 ring-red-500/20"
            variant="destructive"
          >
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}

        <Section
          description="Edit your starter posts below, then open any post directly in Publish to attach visuals and schedule."
          title="Launch kit drafts"
        >
          <div className="grid gap-4">
            {fastLaunchResult.drafts.map((draft, index) => (
              <div
                className="grid gap-3 rounded-xl border border-border bg-card p-4"
                data-testid={`fast-launch-draft-${draft.channel}`}
                key={draft.channel}
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Label className="text-sm font-medium text-foreground" htmlFor={`fast-draft-${draft.channel}`}>
                    {draft.label}
                  </Label>
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {draft.text.length} / {draft.limit} chars
                  </span>
                </div>
                <Textarea
                  className="min-h-24 rounded-lg"
                  id={`fast-draft-${draft.channel}`}
                  onChange={(event) => {
                    const nextText = event.target.value
                    setFastLaunchResult((current) =>
                      current
                        ? {
                            ...current,
                            drafts: current.drafts.map((item, itemIndex) =>
                              itemIndex === index ? { ...item, text: nextText } : item
                            ),
                          }
                        : null
                    )
                  }}
                  value={draft.text}
                />
                <div className="flex flex-wrap items-center justify-end gap-2">
                  <Button
                    disabled={openingChannel !== null || !draft.text.trim()}
                    onClick={() => void openDraftInPublish(draft)}
                    size="sm"
                    type="button"
                  >
                    {openingChannel === draft.channel ? 'Opening…' : `Open ${draft.label} in Publish`}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </Section>

        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
          <Button
            onClick={() => setFastLaunchResult(null)}
            size="sm"
            type="button"
            variant="ghost"
          >
            Start another campaign
          </Button>
          <div className="flex flex-wrap items-center gap-2">
            <ButtonLink href="/publish/calendar" size="sm" variant="outline">
              View unified Calendar
            </ButtonLink>
            <ButtonLink href={`/campaigns/${fastLaunchResult.campaignId}`} size="sm">
              Open full campaign
            </ButtonLink>
          </div>
        </div>
      </div>
    )
  }

  return (
    <form
      className="flex flex-col gap-8"
      onChange={(event) => {
        setDirty(true)
        const target = event.target
        if (target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement)
          setValues((current) => ({ ...current, [target.name]: target.value }))
      }}
      onSubmit={handleSubmit}
      ref={formRef}
    >
      <div
        className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-foreground/[0.025] px-4 py-3"
        data-testid="fast-launch-banner"
      >
        <div className="flex min-w-0 items-start gap-2.5">
          <span
            aria-hidden="true"
            className="mt-0.5 grid size-7 shrink-0 place-items-center rounded-lg border border-border bg-background text-foreground"
          >
            <LightningIcon className="size-4" />
          </span>
          <div className="min-w-0">
            <p className="text-sm font-medium text-foreground">
              Fast Launch: 2 steps from release brief to reviewable posts
            </p>
            <p className="text-xs text-muted-foreground">
              No product setup required. Fill in what shipped, pick your channels, and review your
              launch kit immediately.
            </p>
          </div>
        </div>
        <Pill tone="blue">Step 1 of 2 · Brief</Pill>
      </div>

      <Section
        description={
          existingRelease
            ? 'The existing release, sources and product stay linked. Name the campaign and choose its objective.'
            : 'What did you ship? This becomes the campaign brief.'
        }
        title={existingRelease ? 'Campaign' : 'Release'}
      >
        <Group>
          <Row>
            <Field
              htmlFor="campaign-release-title"
              label={existingRelease ? 'Campaign name (required)' : 'Release title (required)'}
            >
              <Input
                className={inputClassName}
                id="campaign-release-title"
                maxLength={160}
                name="title"
                defaultValue={existingRelease?.title}
                placeholder="e.g. Scheduled CSV exports & faster editor"
                required
              />
            </Field>
            <Field
              htmlFor="campaign-benefit"
              label={existingRelease ? 'Campaign objective' : 'Why it matters'}
            >
              <Input
                aria-describedby="campaign-benefit-hint"
                className={inputClassName}
                id="campaign-benefit"
                maxLength={500}
                name="benefitStatement"
                defaultValue={
                  existingRelease?.benefitStatement.length &&
                  existingRelease.benefitStatement.length <= 500
                    ? existingRelease.benefitStatement
                    : existingRelease?.title
                }
                placeholder="One sentence on what this changes for your users"
              />
              <p className="text-xs text-muted-foreground" id="campaign-benefit-hint">
                {existingRelease
                  ? 'This does not change the source release.'
                  : 'Or add a source link, and the AI drafts it from your sources.'}
              </p>
            </Field>
            {!existingRelease ? (
              <Field htmlFor="campaign-sources" label="Source links (optional)">
                <Textarea
                  className={textareaClassName}
                  id="campaign-sources"
                  name="sourceUrls"
                  placeholder="Changelog, pull request, or docs URLs, one per line"
                />
              </Field>
            ) : null}
          </Row>
        </Group>
      </Section>

      <Section
        description="Choose where Fast Launch should prepare ready-to-edit starter drafts."
        title="Target channels"
      >
        <Group>
          <Row>
            <div
              className="grid gap-2.5 sm:grid-cols-2"
              data-testid="fast-launch-channels"
              role="group"
              aria-label="Target channels"
            >
              {FAST_LAUNCH_CHANNELS.map((option) => {
                const checked = channels.includes(option.id)
                return (
                  <Label
                    className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-border bg-background p-3 font-normal transition-colors hover:bg-foreground/[0.02]"
                    key={option.id}
                  >
                    <Checkbox
                      checked={checked}
                      onCheckedChange={(next) => toggleChannel(option.id, next === true)}
                    />
                    <span className="grid gap-0.5">
                      <span className="text-sm font-medium text-foreground">{option.label}</span>
                      <span className="text-xs text-muted-foreground">{option.summary}</span>
                    </span>
                  </Label>
                )
              })}
            </div>
          </Row>
        </Group>
      </Section>

      {!existingRelease ? (
        <Disclosure>
          <DisclosureTrigger className="py-2 text-sm font-medium text-foreground">
            More details
          </DisclosureTrigger>
          <DisclosureContent className="flex flex-col gap-10 pt-4">
            <Section
              description="Optional — link an app only if you want automated screenshots later."
              title="Product"
            >
              <Group>
                <Row>
                  <Field htmlFor="campaign-product" label="Product">
                    <UiSelect
                      onValueChange={(nextValue) =>
                        setSurfaceChoice(nextValue === '__empty_option__' ? '' : nextValue)
                      }
                      value={String(surfaceChoice) || '__empty_option__'}
                    >
                      <SelectTrigger className={selectClassName} id="campaign-product">
                        <SelectValue>
                          {isNewProduct
                            ? 'Add a product…'
                            : (surfaces.find((surface) => surface.id === surfaceChoice)?.name ??
                              'No product')}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        {surfaces.map((surface) => (
                          <SelectItem key={surface.id} value={surface.id}>
                            {surface.name} ({surface.environment})
                          </SelectItem>
                        ))}
                        {canManageProducts ? (
                          <SelectItem value={NEW_PRODUCT}>Add a product…</SelectItem>
                        ) : null}
                        <SelectItem value={'__empty_option__'}>No product</SelectItem>
                      </SelectContent>
                    </UiSelect>
                  </Field>
                </Row>
                {isNewProduct ? (
                  <Row>
                    <Field htmlFor="campaign-product-name" label="Product name (required)">
                      <Input
                        className={inputClassName}
                        id="campaign-product-name"
                        maxLength={160}
                        name="productName"
                        defaultValue={values.productName ?? ''}
                        required
                      />
                    </Field>
                    <div className="grid gap-4 sm:grid-cols-[1fr_10rem]">
                      <Field htmlFor="campaign-app-url" label="App URL (required)">
                        <Input
                          className={inputClassName}
                          id="campaign-app-url"
                          name="appUrl"
                          defaultValue={values.appUrl ?? ''}
                          placeholder="https://app.example.com"
                          required
                          type="text"
                          inputMode="url"
                          onBlur={(event) => {
                            const value = normalizeProductUrl(event.target.value)
                            event.target.value = value
                            const name = event.target.name
                            setValues((current) => ({ ...current, [name]: value }))
                          }}
                        />
                      </Field>
                      <Field htmlFor="campaign-environment" label="Environment">
                        <UiSelect defaultValue="production" name="environment">
                          <SelectTrigger className={selectClassName} id="campaign-environment">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {productEnvironments.map((environment) => (
                              <SelectItem key={environment} value={environment}>
                                {environment}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </UiSelect>
                      </Field>
                    </div>
                    <Field htmlFor="campaign-marketing-url" label="Marketing site URL (optional)">
                      <Input
                        className={inputClassName}
                        id="campaign-marketing-url"
                        name="marketingUrl"
                        defaultValue={values.marketingUrl ?? ''}
                        placeholder="https://example.com"
                        type="text"
                        inputMode="url"
                        onBlur={(event) => {
                          const value = normalizeProductUrl(event.target.value)
                          event.target.value = value
                          const name = event.target.name
                          setValues((current) => ({ ...current, [name]: value }))
                        }}
                      />
                    </Field>
                  </Row>
                ) : null}
              </Group>
            </Section>

            <Section title="Brief">
              <Group>
                <Row>
                  <Field htmlFor="campaign-description" label="Description (optional)">
                    <Textarea
                      className={textareaClassName}
                      id="campaign-description"
                      maxLength={10_000}
                      name="description"
                      placeholder="What changed, in your own words. Plain text."
                    />
                  </Field>
                  <Field htmlFor="campaign-audience" label="Target audience (optional)">
                    <Input
                      className={inputClassName}
                      id="campaign-audience"
                      maxLength={1_000}
                      name="audience"
                      placeholder="Who should hear about this?"
                    />
                  </Field>
                </Row>
              </Group>
            </Section>
          </DisclosureContent>
        </Disclosure>
      ) : null}

      {error ? (
        <Alert
          className="rounded-xl border-0 bg-red-500/5 ring-1 ring-red-500/20"
          variant="destructive"
        >
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      ) : null}

      <div className="flex flex-wrap items-center justify-end gap-3">
        <Button
          className="h-10 rounded-lg px-4"
          disabled={isSaving}
          type="submit"
          variant="outline"
        >
          {savingMode === 'draft' ? 'Creating…' : 'Create campaign'}
        </Button>
        <Button
          className="h-10 rounded-lg px-5"
          data-testid="fast-launch-submit"
          disabled={isSaving}
          onClick={() => {
            if (formRef.current) void submitCampaign('fast-launch', formRef.current)
          }}
          type="button"
        >
          <LightningIcon aria-hidden className="size-4" />
          {savingMode === 'fast-launch' ? 'Generating launch kit…' : 'Fast Launch: Generate kit'}
        </Button>
      </div>
    </form>
  )
}
