import Link from 'next/link'
import {
  annualMonthlyPrice,
  checkoutPlanSchema,
  CREDIT_PACKS,
  getWorkspaceLimit,
  getWorkspaceQuota,
  hasWorkspaceFeature,
  LAUNCH_CREDITS,
  PLAN_PRICES,
  usd,
  workspaceLimitSchema,
  workspacePlanSchema,
  workspaceQuotaSchema,
  type WorkspaceFeature,
  type WorkspaceLimit,
  type WorkspacePlan,
  type WorkspaceQuota,
} from '@/lib/billing/plans'
import { cn } from '@/lib/utils'
import type { z } from 'zod'
import { Mark, RowTable } from './blocks'
import { CheckoutButton } from './CheckoutButton'
import { CtaLink } from './CtaLink'
import { Check, checkoutPathSchema, ctaToneSchema, MONO, MUTED } from './primitives'

const PLAN = workspacePlanSchema.enum
const QUOTA = workspaceQuotaSchema.enum

/**
 * The plans a customer can buy. `free` stays in the schema as the internal
 * "no subscription" state, so it is excluded from everything shown.
 */
const displayedPlanSchema = workspacePlanSchema.exclude([PLAN.free])
type DisplayedPlan = z.infer<typeof displayedPlanSchema>
const DISPLAYED_PLANS = displayedPlanSchema.options

/** A plan card's price and the line under it, read from `PLAN_PRICES`. */
export function priceLabel(plan: DisplayedPlan): { price: string; note: string } {
  const checkout = checkoutPlanSchema.safeParse(plan)
  return checkout.success
    ? {
        price: usd(PLAN_PRICES[plan]),
        // The yearly total too: Checkout charges it in one payment.
        note: `per month, or ${usd(annualMonthlyPrice(checkout.data))}/month billed ${usd(annualMonthlyPrice(checkout.data) * 12)} annually`,
      }
    : { price: `From ${usd(PLAN_PRICES[plan])}`, note: 'per month, billed annually' }
}

const PLAN_COPY: Record<
  DisplayedPlan,
  { name: string; tagline: string; cta: { href: string; label: string } }
> = {
  founder_hub: {
    name: 'Founder Hub',
    tagline: 'For solo founders capturing calls & shipping',
    cta: { href: '/contact', label: 'Choose Founder Hub' },
  },
  pro: {
    name: 'Pro',
    tagline: 'For teams that ship every week',
    cta: { href: '/contact', label: 'Choose Pro' },
  },
  business: {
    name: 'Business',
    tagline: 'For larger teams posting to many channels',
    cta: { href: '/contact', label: 'Choose Business' },
  },
  enterprise: {
    name: 'Enterprise',
    tagline: 'For security reviews and scale',
    cta: { href: '/contact', label: 'Contact sales' },
  },
}

const QUOTA_LABELS: Record<WorkspaceQuota, string> = {
  'ai:credits:monthly': 'AI credits per month',
  'posts:monthly': 'Scheduled posts per month',
  'emails:monthly': 'Release emails per month',
  'api:write:minute': 'API writes per minute',
  'jobs:concurrent': 'Concurrent jobs',
  'storage:bytes': 'Asset storage',
}

const QUOTA_ORDER: WorkspaceQuota[] = [
  QUOTA['ai:credits:monthly'],
  QUOTA['posts:monthly'],
  QUOTA['emails:monthly'],
  QUOTA['api:write:minute'],
  QUOTA['jobs:concurrent'],
  QUOTA['storage:bytes'],
]

const LIMIT_LABELS: Record<WorkspaceLimit, string> = {
  seats: 'Seats',
  channels: 'Social channels',
}

/** Every plan limit in display order, each read from the code that enforces it. */
const ALLOWANCES: { key: string; label: string; format: (plan: WorkspacePlan) => string }[] = [
  ...workspaceLimitSchema.options.map((limit) => ({
    format: (plan: WorkspacePlan) =>
      getWorkspaceLimit(plan, limit)?.toLocaleString('en-US') ?? 'Unlimited',
    key: limit,
    label: LIMIT_LABELS[limit],
  })),
  ...QUOTA_ORDER.map((quota) => ({
    format: (plan: WorkspacePlan) => formatQuota(plan, quota),
    key: quota,
    label: QUOTA_LABELS[quota],
  })),
]

/** Plan features read from the entitlement code, so the cards cannot drift from enforcement. */
const CODE_FEATURES: { feature: WorkspaceFeature; label: string }[] = [
  { feature: 'founder_hub:pro', label: 'Founder Hub Cloud STT, LLM, dictation, E2EE sync & MCP' },
  { feature: 'release:create', label: 'Release intake: form, API, webhooks' },
  { feature: 'asset:create', label: 'Save visuals to the workspace' },
  { feature: 'asset:update', label: 'Edit and delete saved visuals' },
  { feature: 'campaign:workflow', label: 'Multi-channel release campaigns & approval queues' },
  { feature: 'enterprise:sso', label: 'SAML and OIDC single sign-on' },
  { feature: 'enterprise:scim', label: 'SCIM user provisioning' },
  { feature: 'enterprise:audit-drain', label: 'Signed audit log export to your SIEM' },
]

/** Capabilities every workspace has, whatever the plan. */
const EVERY_PLAN = [
  'Editor, image tools, and video export',
  'Six roles and approval on every post',
  'Append-only audit log, 90 days',
]

/** Enterprise terms from the retention docs rather than the entitlement table. */
const ENTERPRISE_TERMS = ['Longer audit retention', 'Legal hold']

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB'] as const

/** 268435456 → "256 MB". Binary units, as the quotas are defined. */
function formatBytes(bytes: number): string {
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024
    unit += 1
  }
  return `${Number.isInteger(value) ? value : value.toFixed(1)} ${UNITS[unit]}`
}

/** A plan quota as it should read on the page. */
export function formatQuota(plan: WorkspacePlan, quota: WorkspaceQuota): string {
  const value = getWorkspaceQuota(plan, quota)
  return quota === QUOTA['storage:bytes'] ? formatBytes(value) : value.toLocaleString('en-US')
}

function featuresFor(plan: DisplayedPlan, previous: DisplayedPlan | null): string[] {
  const fromCode = CODE_FEATURES.filter(
    ({ feature }) =>
      hasWorkspaceFeature(plan, feature) &&
      (previous === null || !hasWorkspaceFeature(previous, feature))
  ).map(({ label }) => label)
  if (previous === null) return [...EVERY_PLAN, ...fromCode]
  if (plan === PLAN.enterprise) return [...fromCode, ...ENTERPRISE_TERMS]
  return fromCode.length > 0 ? fromCode : ['Higher limits on every quota']
}

/**
 * Polar-style plan columns: price, limits, and what each plan adds. Set
 * `withExtras` to false to show only the plans, e.g. while choosing a first plan.
 * Set `compact` to tighten spacing inside framed onboarding screens.
 */
export function PlanCards({
  compact = false,
  location,
  withExtras = true,
}: {
  compact?: boolean
  location: string
  withExtras?: boolean
}) {
  const plans = DISPLAYED_PLANS
  return (
    <div>
      <div className={cn('grid gap-4 sm:grid-cols-2', !compact && 'lg:grid-cols-4')}>
        {plans.map((plan, index) => {
          const copy = PLAN_COPY[plan]
          const previous = index === 0 ? null : plans[index - 1]
          const isPopular = plan === PLAN.pro
          return (
            <div
              className={cn(
                'flex flex-col rounded-xl border transition-colors',
                compact ? 'p-5' : 'p-6',
                isPopular
                  ? 'border-white/25 bg-[#161618] shadow-[0_0_0_1px_rgba(255,255,255,0.06)]'
                  : 'border-white/[0.08] bg-[#111113]'
              )}
              key={plan}
            >
              <div className="flex items-center justify-between gap-2">
                <h3
                  className={cn(
                    'font-medium tracking-[-0.015em] text-white',
                    compact ? 'text-xl' : 'text-2xl'
                  )}
                >
                  {copy.name}
                </h3>
                {isPopular ? (
                  <span
                    className={cn(
                      MONO,
                      'rounded-full bg-white px-2.5 py-0.5 text-[10px] font-medium uppercase tracking-[0.06em] text-black'
                    )}
                  >
                    Popular
                  </span>
                ) : null}
              </div>
              <p
                className={cn(
                  'mt-1 leading-snug',
                  compact ? 'min-h-[40px] text-sm' : 'min-h-[56px] text-[17px]',
                  MUTED
                )}
              >
                {copy.tagline}
              </p>
              <p
                className={cn(
                  'leading-none font-medium tracking-[-0.03em] text-white tabular-nums',
                  compact ? 'mt-5 text-[28px]' : 'mt-8 text-[30px]'
                )}
              >
                {priceLabel(plan).price}
              </p>
              <p
                className={cn('mt-1.5', compact ? 'text-xs leading-relaxed' : 'text-[15px]', MUTED)}
              >
                {priceLabel(plan).note}
              </p>
              {checkoutPlanSchema.safeParse(plan).success ? (
                <CheckoutButton
                  choices={[
                    { body: { interval: 'monthly', plan }, label: copy.cta.label },
                    { body: { interval: 'annual', plan }, label: 'or pay annually' },
                  ]}
                  className={compact ? 'mt-4' : 'mt-6'}
                  location={`${location}_${plan}`}
                  path={checkoutPathSchema.enum['/api/billing/checkout']}
                  tone={isPopular ? ctaToneSchema.enum.primary : ctaToneSchema.enum.secondary}
                />
              ) : (
                <CtaLink
                  className={cn(compact ? 'mt-4' : 'mt-6', 'justify-center')}
                  href={copy.cta.href}
                  label={copy.cta.label}
                  location={`${location}_${plan}`}
                  tone={ctaToneSchema.enum.secondary}
                />
              )}
              <dl
                className={cn(
                  'border-t border-white/[0.08]',
                  compact ? 'mt-5 space-y-2 pt-4 text-xs' : 'mt-8 space-y-2.5 pt-6 text-[15px]'
                )}
              >
                {ALLOWANCES.map((allowance) => (
                  <div className="flex items-baseline justify-between gap-4" key={allowance.key}>
                    <dt className={MUTED}>{allowance.label}</dt>
                    <dd
                      className={cn(
                        MONO,
                        compact ? 'text-xs text-white' : 'text-[13px] text-white'
                      )}
                    >
                      {allowance.format(plan)}
                    </dd>
                  </div>
                ))}
              </dl>
              <div
                className={cn(
                  'flex-1 border-t border-white/[0.08]',
                  compact ? 'mt-4 pt-4' : 'mt-6 pt-6'
                )}
              >
                {previous ? (
                  <p className={cn('mb-2.5 text-xs', MUTED)}>
                    Everything in {PLAN_COPY[previous].name}, plus
                  </p>
                ) : null}
                <ul className={compact ? 'space-y-2' : 'space-y-3'}>
                  {featuresFor(plan, previous).map((feature) => (
                    <li
                      className={cn(
                        'flex items-start gap-2.5 text-white/85',
                        compact ? 'text-xs leading-relaxed' : 'gap-3 text-[15px]'
                      )}
                      key={feature}
                    >
                      <Check className="mt-0.5 shrink-0" />
                      {feature}
                    </li>
                  ))}
                </ul>
              </div>
            </div>
          )
        })}
      </div>
      <p className={cn('mt-4 text-[13px] leading-[1.6]', MUTED)}>
        Plans renew automatically each month or year at the price shown, plus any tax, until you
        cancel. Cancel any time in Settings → Billing; access continues to the end of the paid
        period. By subscribing you agree to the{' '}
        <Link className="underline underline-offset-4" href="/terms">
          Terms
        </Link>
        .
      </p>
      {withExtras ? (
        <>
          <div className="mt-4 flex flex-col gap-6 rounded-xl border border-white/[0.08] bg-[#111113] p-6 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <h3 className="text-xl tracking-[-0.015em] text-white">
                Extra launch{' '}
                <span className={cn(MONO, 'ml-2 text-[13px] text-white/70')}>
                  {CREDIT_PACKS.launch.price}
                </span>
              </h3>
              <p className={cn('mt-1 max-w-[560px] text-[15px] leading-[1.6]', MUTED)}>
                {CREDIT_PACKS.launch.credits.toLocaleString('en-US')} AI credits, about{' '}
                {Math.round(CREDIT_PACKS.launch.credits / LAUNCH_CREDITS)} launches, for any
                subscribed workspace. They are spent after the monthly allowance and do not expire.
              </p>
            </div>
            <CheckoutButton
              choices={[{ body: { pack: 'launch' }, label: 'Buy an extra launch' }]}
              className="sm:w-[240px]"
              location={`${location}_extra_launch`}
              path={checkoutPathSchema.enum['/api/billing/credits']}
            />
          </div>
          <p className={cn('mt-6 max-w-[760px] text-[15px] leading-[1.6]', MUTED)}>
            Launch intelligence is in early access for design partners on any plan. One credit is
            one cent of AI cost. A launch uses about {LAUNCH_CREDITS} credits ({LAUNCH_CREDITS}{' '}
            cents). At zero, Shots stops before the next AI call.
          </p>
        </>
      ) : null}
    </div>
  )
}

/** Every limit and feature side by side, read from the entitlement code. */
export function PlanComparison() {
  const plans = DISPLAYED_PLANS
  return (
    <RowTable
      caption="Plan comparison"
      head={['', ...plans.map((plan) => PLAN_COPY[plan].name)]}
      rows={[
        ...ALLOWANCES.map((allowance) => ({
          label: allowance.label,
          cells: plans.map((plan) => (
            <span className={cn(MONO, 'text-[13px] text-white')} key={plan}>
              {allowance.format(plan)}
            </span>
          )),
        })),
        ...EVERY_PLAN.map((label) => ({
          label,
          cells: plans.map((plan) => <Mark key={plan} value={true} />),
        })),
        ...CODE_FEATURES.map(({ feature, label }) => ({
          label,
          cells: plans.map((plan) => (
            <Mark key={plan} value={hasWorkspaceFeature(plan, feature)} />
          )),
        })),
        ...ENTERPRISE_TERMS.map((label) => ({
          label,
          cells: plans.map((plan) => <Mark key={plan} value={plan === PLAN.enterprise} />),
        })),
        {
          label: 'Launch intelligence',
          cells: plans.map((plan) => <Mark key={plan} value="Design partners" />),
        },
      ]}
    />
  )
}
