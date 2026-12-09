import { z } from 'zod'

/**
 * Workspace plans. `free` is the Starter Free Sandbox (1 seat, 2 social
 * channels, 10 posts/mo, 50 AI credits/mo) so developers and solo founders can
 * experience real drafting, voice, and scheduling before upgrading.
 */
export const workspacePlanSchema = z.enum(['free', 'founder_hub', 'pro', 'business', 'enterprise'])
export type WorkspacePlan = z.infer<typeof workspacePlanSchema>

/** Plans a workspace can buy without talking to sales. */
export const checkoutPlanSchema = workspacePlanSchema.extract(['founder_hub', 'pro', 'business'])

/** How often a self-serve plan is billed. */
export const billingIntervalSchema = z.enum(['monthly', 'annual'])

/** One-time AI credit packs a workspace can buy on a paid plan. */
export const creditPackSchema = z.enum(['launch'])

/**
 * What each pack adds and costs. Pack credits are spent after the monthly
 * allowance and do not expire (docs/rfcs/023-pricing-and-unit-economics.md).
 */
export const CREDIT_PACKS: Record<
  z.infer<typeof creditPackSchema>,
  { credits: number; price: string }
> = {
  launch: { credits: 500, price: '$12' },
}

/** Paid recurring add-ons a workspace on a paid plan can toggle on or off. */
export const workspaceAddonSchema = z.enum(['x_links'])
export type WorkspaceAddonKey = z.infer<typeof workspaceAddonSchema>

/**
 * Mirrors `DefaultXLinksLimit`, `XLinksWindowDays`, and `XLinksMonthlyPriceUSD`
 * in server/internal/product/x_links.go.
 */
export const WORKSPACE_ADDONS = {
  x_links: {
    limit: 40,
    priceMonthlyUsd: 10,
    windowDays: 30,
  },
} as const satisfies Record<
  WorkspaceAddonKey,
  { limit: number; priceMonthlyUsd: number; windowDays: number }
>

/**
 * Rolling 30-day X link posts included with each base plan before any add-on
 * (mirrors `IncludedXLinksLimit` in server/internal/product/x_links.go).
 */
export const INCLUDED_X_LINKS_LIMIT: Record<WorkspacePlan, number | null> = {
  free: 0,
  founder_hub: 5,
  pro: 15,
  business: 50,
  enterprise: null,
}

/**
 * Credits a launch uses on the default models: an estimate in
 * docs/rfcs/023-pricing-and-unit-economics.md until measured. Copy reads it here.
 */
export const LAUNCH_CREDITS = 20

/**
 * List prices in whole US dollars a month: every price on the site, in the
 * agent docs and in structured data is derived from these. Stripe holds the
 * charged amounts, so a change here needs new Stripe prices
 * (docs/rfcs/023-pricing-and-unit-economics.md#stripe-cutover-for-the-2026-10-29-prices).
 * Enterprise is the lowest sales-led price, billed annually.
 */
export const PLAN_PRICES: Record<Exclude<WorkspacePlan, 'free'>, number> = {
  founder_hub: 14,
  pro: 29,
  business: 79,
  enterprise: 799,
}

/** Annual billing takes this share off the monthly price. */
export const ANNUAL_DISCOUNT = 0.15

/** A self-serve plan's monthly price when billed annually, in whole dollars. */
export function annualMonthlyPrice(plan: z.infer<typeof checkoutPlanSchema>): number {
  return Math.round(PLAN_PRICES[plan] * (1 - ANNUAL_DISCOUNT))
}

/** 999 → "$999". */
export function usd(dollars: number): string {
  return `$${dollars.toLocaleString('en-US')}`
}

/** "$39/mo, or $33/mo billed annually"; Enterprise reads "from $999/mo, billed annually". */
export function planPriceSummary(plan: Exclude<WorkspacePlan, 'free'>): string {
  const checkout = checkoutPlanSchema.safeParse(plan)
  return checkout.success
    ? `${usd(PLAN_PRICES[plan])}/mo, or ${usd(annualMonthlyPrice(checkout.data))}/mo billed annually`
    : `from ${usd(PLAN_PRICES[plan])}/mo, billed annually`
}

export const workspaceFeatureSchema = z.enum([
  'asset:create',
  'asset:read',
  'asset:update',
  'asset:delete',
  'release:create',
  'source-app:create',
  // Using the product at all: the editor, the tools, and the API.
  'workspace:use',
  'workspace:paid',
  // Shots Founder Hub Cloud (Cloud STT/LLM, dictation, E2EE CloudSync, sharing,
  // integrations/automations, Cloud API & Remote MCP). Included in Founder Hub ($14) and above.
  'founder_hub:pro',
  'content:scheduling-advanced',
  'enterprise:audit-drain',
  'enterprise:sso',
  'enterprise:scim',
  // The organization's own name, logo and colors in the app.
  'enterprise:white-label',
  // Permission groups that restrict what members' roles allow.
  'enterprise:permission-groups',
  // The campaign workflow. Every paid plan includes it; featureOverrides can
  // still grant or revoke it per workspace.
  'campaign:workflow',
  // Hand-written content drafts scheduled to channels (RFC 013).
  'content:drafts',
  // The onboarding agent (docs/rfcs/032). Starter Free Sandbox and paid plans
  // include it; PLATFORM_ONBOARDING_AGENT in the backend can limit or disable it.
  'onboarding:agent',
])
export type WorkspaceFeature = z.infer<typeof workspaceFeatureSchema>

/**
 * Metered workspace quotas. The monthly ones reset at the start of each UTC
 * calendar month and are metered in the Go backend's Redis store. One AI
 * credit is $0.01 of model spend at list price (docs/rfcs/035).
 */
export const workspaceQuotaSchema = z.enum([
  'api:write:minute',
  'storage:bytes',
  'ai:credits:monthly',
  'posts:monthly',
  'emails:monthly',
  'jobs:concurrent',
])
export type WorkspaceQuota = z.infer<typeof workspaceQuotaSchema>

/** Caps on what a workspace holds, rather than on what it uses each month. */
export const workspaceLimitSchema = z.enum(['seats', 'channels'])
export type WorkspaceLimit = z.infer<typeof workspaceLimitSchema>

export const featureOverrideSchema = z
  .partialRecord(workspaceFeatureSchema, z.boolean())
  .default({})

const minimumPlanByFeature: Record<WorkspaceFeature, WorkspacePlan> = {
  'asset:create': 'free',
  'asset:read': 'free',
  'asset:update': 'free',
  'asset:delete': 'free',
  'release:create': 'free',
  'source-app:create': 'free',
  'workspace:use': 'free',
  'workspace:paid': 'founder_hub',
  'founder_hub:pro': 'founder_hub',
  'content:scheduling-advanced': 'founder_hub',
  'enterprise:audit-drain': 'enterprise',
  'enterprise:sso': 'enterprise',
  'enterprise:scim': 'enterprise',
  'enterprise:white-label': 'enterprise',
  'enterprise:permission-groups': 'enterprise',
  'campaign:workflow': 'pro',
  'content:drafts': 'free',
  'onboarding:agent': 'free',
}

/** Mirrors `planQuotas` in server/internal/product/quota.go. */
const planQuotas = {
  free: {
    'ai:credits:monthly': 50,
    'api:write:minute': 60,
    'emails:monthly': 0,
    'jobs:concurrent': 2,
    'posts:monthly': 10,
    'storage:bytes': 2 * 1024 * 1024 * 1024,
  },
  founder_hub: {
    'ai:credits:monthly': 300,
    'api:write:minute': 120,
    'emails:monthly': 500,
    'jobs:concurrent': 3,
    'posts:monthly': 60,
    'storage:bytes': 15 * 1024 * 1024 * 1024,
  },
  pro: {
    'ai:credits:monthly': 600,
    'api:write:minute': 300,
    'emails:monthly': 5_000,
    'jobs:concurrent': 5,
    'posts:monthly': 250,
    'storage:bytes': 50 * 1024 * 1024 * 1024,
  },
  business: {
    'ai:credits:monthly': 3_000,
    'api:write:minute': 1_500,
    'emails:monthly': 25_000,
    'jobs:concurrent': 25,
    'posts:monthly': 600,
    'storage:bytes': 250 * 1024 * 1024 * 1024,
  },
  enterprise: {
    'ai:credits:monthly': 15_000,
    'api:write:minute': 10_000,
    'emails:monthly': 100_000,
    'jobs:concurrent': 250,
    'posts:monthly': 5_000,
    'storage:bytes': 5 * 1024 * 1024 * 1024 * 1024,
  },
} as const satisfies Record<WorkspacePlan, Record<WorkspaceQuota, number>>

/**
 * Mirrors `limits` in server/internal/workspaceplan/capacity.go. `null` is
 * unlimited. A pending invitation holds a seat; only active social channels count.
 */
const planLimits = {
  free: { channels: 2, seats: 1 },
  founder_hub: { channels: 5, seats: 1 },
  pro: { channels: 15, seats: 10 },
  business: { channels: 100, seats: null },
  enterprise: { channels: null, seats: null },
} as const satisfies Record<WorkspacePlan, Record<WorkspaceLimit, number | null>>

/** Whether a plan includes a feature: every plan at or above its minimum plan, as in Go. */
export function hasWorkspaceFeature(plan: WorkspacePlan, feature: WorkspaceFeature): boolean {
  const rank = workspacePlanSchema.options
  return rank.indexOf(plan) >= rank.indexOf(minimumPlanByFeature[feature])
}

export function getMinimumPlan(feature: WorkspaceFeature): WorkspacePlan {
  return minimumPlanByFeature[feature]
}

export function getWorkspaceQuota(plan: WorkspacePlan, quota: WorkspaceQuota): number {
  return planQuotas[plan][quota]
}

/**
 * What a workspace's plan includes of a monthly quota, as the backend decided it:
 * nothing while the plan does not stand.
 */
export function includedAllowance(
  allowances: Partial<Record<string, number>> | undefined,
  plan: WorkspacePlan,
  quota: WorkspaceQuota
): number {
  // shortcut: a backend older than its allowances sends none (a rollback); drop the plan table fallback once every backend sends them.
  return allowances?.[quota] ?? getWorkspaceQuota(plan, quota)
}

/** How many of `limit` a plan's workspace may hold; `null` is unlimited. */
export function getWorkspaceLimit(plan: WorkspacePlan, limit: WorkspaceLimit): number | null {
  return planLimits[plan][limit]
}
