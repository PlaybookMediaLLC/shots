import { fileURLToPath } from 'node:url'
import Stripe from 'stripe'
import { z } from 'zod'
import {
  annualMonthlyPrice,
  type checkoutPlanSchema,
  CREDIT_PACKS,
  getWorkspaceQuota,
  PLAN_PRICES,
  type WorkspaceQuota,
} from '@/lib/billing/plans'

/**
 * Moves Shots onto the prices in lib/billing/plans.ts, in the order
 * docs/rfcs/023-pricing-and-unit-economics.md ("Stripe cutover") requires.
 * Run from clients/apps/web with a live key that can write prices,
 * subscriptions and billing-portal configurations, and the five CURRENT
 * STRIPE_PRICE_* values. Apply also writes each plan product's description,
 * which Checkout shows the buyer, from the allowances in plans.ts:
 *
 *   npx tsx scripts/stripe-price-cutover.ts          # plan: prints, changes nothing
 *   npx tsx scripts/stripe-price-cutover.ts apply    # new prices, descriptions, subscriptions moved
 *   npx tsx scripts/stripe-price-cutover.ts finish   # after the new IDs are deployed
 */

/** The variables that hold the Stripe prices Shots sells. */
export const PRICE_KEYS = [
  'STRIPE_PRICE_FOUNDER_HUB_MONTHLY',
  'STRIPE_PRICE_FOUNDER_HUB_ANNUAL',
  'STRIPE_PRICE_PRO_MONTHLY',
  'STRIPE_PRICE_PRO_ANNUAL',
  'STRIPE_PRICE_BUSINESS_MONTHLY',
  'STRIPE_PRICE_BUSINESS_ANNUAL',
  'STRIPE_PRICE_EXTRA_LAUNCH',
] as const
type PriceKey = (typeof PRICE_KEYS)[number]

/** A US-dollar price in cents; a null interval is a one-time price. */
export type TargetPrice = { interval: 'month' | 'year' | null; unitAmount: number }

/** What each price should charge now, read from lib/billing/plans.ts. */
export function targetPrices(): Record<PriceKey, TargetPrice> {
  const pack = /^\$(\d+)$/.exec(CREDIT_PACKS.launch.price)
  if (!pack) throw new Error(`Cannot read the pack price "${CREDIT_PACKS.launch.price}".`)
  return {
    STRIPE_PRICE_FOUNDER_HUB_MONTHLY: {
      interval: 'month',
      unitAmount: PLAN_PRICES.founder_hub * 100,
    },
    STRIPE_PRICE_FOUNDER_HUB_ANNUAL: {
      interval: 'year',
      unitAmount: annualMonthlyPrice('founder_hub') * 1200,
    },
    STRIPE_PRICE_PRO_MONTHLY: { interval: 'month', unitAmount: PLAN_PRICES.pro * 100 },
    STRIPE_PRICE_PRO_ANNUAL: { interval: 'year', unitAmount: annualMonthlyPrice('pro') * 1200 },
    STRIPE_PRICE_BUSINESS_MONTHLY: { interval: 'month', unitAmount: PLAN_PRICES.business * 100 },
    STRIPE_PRICE_BUSINESS_ANNUAL: {
      interval: 'year',
      unitAmount: annualMonthlyPrice('business') * 1200,
    },
    STRIPE_PRICE_EXTRA_LAUNCH: { interval: null, unitAmount: Number(pack[1]) * 100 },
  }
}

const PLAN_OF: Partial<Record<PriceKey, z.infer<typeof checkoutPlanSchema>>> = {
  STRIPE_PRICE_FOUNDER_HUB_MONTHLY: 'founder_hub',
  STRIPE_PRICE_FOUNDER_HUB_ANNUAL: 'founder_hub',
  STRIPE_PRICE_PRO_MONTHLY: 'pro',
  STRIPE_PRICE_PRO_ANNUAL: 'pro',
  STRIPE_PRICE_BUSINESS_MONTHLY: 'business',
  STRIPE_PRICE_BUSINESS_ANNUAL: 'business',
}

/** The product description Checkout shows for a plan: its monthly allowances. */
export function productDescription(plan: z.infer<typeof checkoutPlanSchema>): string {
  const each = (quota: WorkspaceQuota) => getWorkspaceQuota(plan, quota).toLocaleString('en-US')
  return `${each('ai:credits:monthly')} AI credits, ${each('posts:monthly')} scheduled posts, and ${each('emails:monthly')} release emails each month.`
}

/**
 * The only statuses a subscription never leaves. Every other one can bill
 * again (an unpaid one once its invoices are paid, a paused one once it
 * resumes), so it moves to the new price.
 */
const ENDED_STATUSES: ReadonlySet<Stripe.Subscription.Status> = new Set([
  'canceled',
  'incomplete_expired',
])

/** One subscription item to move from an old price to its replacement. */
export type SubscriptionMove = { from: string; item: string; subscription: string; to: string }

/** Every item of a subscription that has not ended and is on a replaced price. */
export function subscriptionMoves(
  subscriptions: readonly Pick<Stripe.Subscription, 'id' | 'items' | 'status'>[],
  replacements: Readonly<Record<string, string>>
): SubscriptionMove[] {
  return subscriptions.flatMap((subscription) =>
    !ENDED_STATUSES.has(subscription.status)
      ? subscription.items.data.flatMap((item) => {
          const to = replacements[item.price.id]
          return to
            ? [{ from: item.price.id, item: item.id, subscription: subscription.id, to }]
            : []
        })
      : []
  )
}

function charges(price: Stripe.Price, target: TargetPrice): boolean {
  return (
    price.active &&
    price.currency === 'usd' &&
    price.unit_amount === target.unitAmount &&
    (price.recurring?.interval ?? null) === target.interval &&
    (price.recurring?.interval_count ?? 1) === 1
  )
}

const environmentSchema = z.object({
  STRIPE_SECRET_KEY: z.string().min(1),
  ...Object.fromEntries(PRICE_KEYS.map((key) => [key, z.string().startsWith('price_')])),
})

async function main(): Promise<void> {
  const mode = z.enum(['plan', 'apply', 'finish']).parse(process.argv[2] ?? 'plan')
  const env = environmentSchema.parse(process.env) as Record<PriceKey | 'STRIPE_SECRET_KEY', string>
  const stripe = new Stripe(env.STRIPE_SECRET_KEY)
  const targets = targetPrices()
  const replacements: Record<string, string> = {}
  const productOf: Record<string, string> = {}
  const next: Record<string, string> = {}
  const portalPrices = new Map<string, string[]>()
  const descriptions = new Map<string, string>()

  for (const key of PRICE_KEYS) {
    const old = await stripe.prices.retrieve(env[key])
    if (old.currency !== 'usd')
      throw new Error(`${key} is in ${old.currency}; this prices in US cents.`)
    const target = targets[key]
    const product = typeof old.product === 'string' ? old.product : old.product.id
    let price = charges(old, target)
      ? old
      : (await stripe.prices.list({ active: true, limit: 100, product })).data.find((candidate) =>
          charges(candidate, target)
        )
    if (!price && mode === 'apply') {
      price = await stripe.prices.create({
        currency: 'usd',
        metadata: { app: 'shots', variable: key },
        product,
        unit_amount: target.unitAmount,
        ...(old.nickname ? { nickname: old.nickname } : {}),
        ...(target.interval ? { recurring: { interval: target.interval } } : {}),
      })
    }
    const id = price?.id ?? `(new ${key})`
    console.log(
      `${key}: ${old.id} $${(old.unit_amount ?? 0) / 100} -> ${id} $${target.unitAmount / 100}`
    )
    next[key] = id
    if (id !== old.id) replacements[old.id] = id
    productOf[old.id] = product
    if (target.interval) portalPrices.set(product, [...(portalPrices.get(product) ?? []), id])
    const plan = PLAN_OF[key]
    if (plan) {
      const description = productDescription(plan)
      if ((descriptions.get(product) ?? description) !== description)
        throw new Error(`${product} sells more than one plan; give each plan its own product.`)
      descriptions.set(product, description)
    }
  }

  // Checkout shows the product description, so a stale one promises old allowances.
  for (const [product, description] of descriptions) {
    const current = (await stripe.products.retrieve(product)).description
    if (current === description) continue
    console.log(`${product} description: "${current ?? ''}" -> "${description}"`)
    if (mode === 'apply') await stripe.products.update(product, { description })
  }

  if (mode === 'finish') {
    // Archiving an old price before its replacement exists would leave nothing to sell.
    if (Object.values(next).some((id) => !id.startsWith('price_')))
      throw new Error('Some new prices do not exist yet. Run apply first.')
    // A Checkout opened before the deploy would still sell an old price; it starts over.
    for await (const session of stripe.checkout.sessions.list({
      expand: ['data.line_items'],
      limit: 100,
      status: 'open',
    })) {
      if (session.line_items?.data.some((item) => item.price && replacements[item.price.id])) {
        await stripe.checkout.sessions.expire(session.id)
        console.log(`Expired Checkout session ${session.id} on an old price.`)
      }
    }
  }

  const subscriptions: Stripe.Subscription[] = []
  for (const key of PRICE_KEYS.filter((key) => targets[key].interval)) {
    for await (const subscription of stripe.subscriptions.list({
      limit: 100,
      price: env[key],
      status: 'all',
    })) {
      subscriptions.push(subscription)
    }
  }
  const moves = subscriptionMoves(subscriptions, replacements)
  console.log(`${moves.length} subscription item(s) that have not ended on an old price.`)

  if (mode === 'finish') {
    if (moves.length > 0)
      throw new Error('Subscriptions that have not ended are still on old prices. Run apply first.')
    // Updated in place: running web processes keep the configuration ID they cached.
    const products = [...portalPrices].map(([product, prices]) => ({ prices, product }))
    const { data } = await stripe.billingPortal.configurations.list({ active: true, limit: 100 })
    for (const configuration of data.filter((item) => item.metadata?.app === 'shots')) {
      await stripe.billingPortal.configurations.update(configuration.id, {
        features: { subscription_update: { products } },
      })
      console.log(`Billing portal configuration ${configuration.id} now offers the new prices.`)
    }
    for (const [old, to] of Object.entries(replacements)) {
      // Stripe refuses to archive a product's default price; its replacement takes over.
      const product = await stripe.products.retrieve(productOf[old])
      const current =
        typeof product.default_price === 'string'
          ? product.default_price
          : product.default_price?.id
      if (current === old) {
        await stripe.products.update(product.id, { default_price: to })
        console.log(`${product.id} now defaults to ${to}.`)
      }
      await stripe.prices.update(old, { active: false })
      console.log(`Archived ${old}.`)
    }
    return
  }

  const refused: string[] = []
  for (const move of moves) {
    console.log(`${move.subscription}: ${move.from} -> ${move.to}`)
    if (mode === 'apply') {
      // No proration: each customer pays the new, lower price from the next renewal.
      // Setting a price is safe to repeat, and a re-run lists only what is still on
      // an old price, so no idempotency key: a reused one would replay a stale reply.
      await stripe.subscriptions
        .update(move.subscription, {
          items: [{ id: move.item, price: move.to }],
          proration_behavior: 'none',
        })
        .catch((error: unknown) => {
          // Stripe refuses some states (an incomplete subscription, say); the rest still move.
          if (!(error instanceof Stripe.errors.StripeInvalidRequestError)) throw error
          refused.push(`${move.subscription}: ${error.message}`)
        })
    }
  }
  console.log('\nPut these in Infisical (prod, /screenshot-studio), deploy, then run finish:')
  for (const key of PRICE_KEYS) console.log(`${key}=${next[key]}`)
  if (mode === 'plan')
    console.log('\nPlan only: nothing changed. Run with apply to make these changes.')
  if (refused.length > 0)
    throw new Error(
      `\nStripe refused to move:\n${refused.join('\n')}\nRun apply again once each moves or ends; finish refuses until then.`
    )
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  main().catch((error: unknown) => {
    console.error(error instanceof Error ? error.message : error)
    process.exit(1)
  })
}
