import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import type Stripe from 'stripe'
import { formatMinorCurrency } from '@/lib/billing/display'
import { INCLUDED_X_LINKS_LIMIT, WORKSPACE_ADDONS } from '@/lib/billing/plans'
import { governingSubscription } from '@/lib/billing/stripe-events'
import {
  campaignPostTransitions,
  campaignStatusTransitions,
  canTransitionCampaignPost,
  getCampaignTransitionPermission,
  type CampaignApprovalDecision,
  type CampaignPostStatus,
  type CampaignStatus,
} from '@/lib/tenant/campaign-status'

// Deterministic seeded PRNG (Mulberry32) for reproducible property-based tests.
function mulberry32(seed: number): () => number {
  let state = seed >>> 0
  return () => {
    state = (state + 0x6d2b79f5) >>> 0
    let t = Math.imul(state ^ (state >>> 15), 1 | state)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

function makeStripeSub(
  id: string,
  priceId: string,
  status: Stripe.Subscription.Status,
  created: number
): Stripe.Subscription {
  return {
    id,
    created,
    status,
    metadata: {},
    pause_collection: null,
    items: {
      data: [{ price: { id: priceId } }],
    },
  } as unknown as Stripe.Subscription
}

test('conformance (SPEC-02): campaign-status.ts forbids every illegal state transition in CampaignApprovalLifecycle.tla', () => {
  const allCampaignStatuses: CampaignStatus[] = [
    'DRAFT',
    'READY_FOR_REVIEW',
    'APPROVED',
    'ARCHIVED',
  ]
  const expectedCampaignTransitions: Record<
    CampaignStatus,
    Partial<Record<CampaignStatus, string>>
  > = {
    DRAFT: { ARCHIVED: 'release:create', READY_FOR_REVIEW: 'release:create' },
    READY_FOR_REVIEW: {
      APPROVED: 'release:approve',
      ARCHIVED: 'release:create',
      DRAFT: 'release:create',
    },
    APPROVED: { ARCHIVED: 'release:create', DRAFT: 'release:create' },
    ARCHIVED: { DRAFT: 'release:create' },
  }
  for (const from of allCampaignStatuses) {
    for (const to of allCampaignStatuses) {
      const expected = expectedCampaignTransitions[from][to] ?? null
      assert.equal(getCampaignTransitionPermission(from, to), expected, `${from} -> ${to}`)
      assert.equal(campaignStatusTransitions[from][to] ?? null, expected, `table ${from} -> ${to}`)
    }
  }

  // Independent expected CampaignPost approval decision matrix:
  const allPostStatuses: CampaignPostStatus[] = [
    'DRAFT',
    'READY_FOR_REVIEW',
    'APPROVED',
    'REJECTED',
    'NEEDS_CHANGES',
    'SCHEDULED',
    'PUBLISHED',
  ]
  const expectedPostFrom: Record<CampaignApprovalDecision, readonly CampaignPostStatus[]> = {
    submit: ['DRAFT', 'NEEDS_CHANGES'],
    approve: ['READY_FOR_REVIEW'],
    reject: ['READY_FOR_REVIEW'],
    request_changes: ['READY_FOR_REVIEW'],
  }
  const decisions: CampaignApprovalDecision[] = ['submit', 'approve', 'reject', 'request_changes']
  for (const decision of decisions) {
    for (const status of allPostStatuses) {
      const allowed = expectedPostFrom[decision].includes(status)
      assert.equal(
        canTransitionCampaignPost(decision, status),
        allowed,
        `${decision} from ${status}`
      )
      assert.equal(
        campaignPostTransitions[decision].from.includes(status),
        allowed,
        `table ${decision} from ${status}`
      )
    }
  }
  // Approval decisions always require release:approve
  assert.equal(campaignPostTransitions.approve.permission, 'release:approve')
  assert.equal(campaignPostTransitions.reject.permission, 'release:approve')
  assert.equal(campaignPostTransitions.request_changes.permission, 'release:approve')
})

test('conformance (SPEC-03): property-based minor-unit currency formatting preserves sign, precision, and never produces NaN', () => {
  // Exact expected formatting for standard, zero-decimal (JPY), and Stripe 2-decimal zero-exponent currencies (ISK/UGX)
  assert.equal(formatMinorCurrency(1000, 'usd'), '$10.00')
  assert.equal(formatMinorCurrency(1500, 'jpy'), '¥1,500')
  assert.ok(
    formatMinorCurrency(1500, 'isk').includes('15'),
    'ISK divides Stripe minor units by 100'
  )
  assert.ok(
    formatMinorCurrency(2500, 'ugx').includes('25'),
    'UGX divides Stripe minor units by 100'
  )

  const rng = mulberry32(20261206)
  const currencies = ['usd', 'eur', 'gbp', 'jpy', 'krw', 'isk', 'ugx', 'cad', 'aud']
  for (let i = 0; i < 500; i++) {
    const amountMinor = Math.floor((rng() - 0.3) * 10_000_000)
    const currency = currencies[Math.floor(rng() * currencies.length)]!
    const formatted = formatMinorCurrency(amountMinor, currency)
    assert.equal(typeof formatted, 'string')
    assert.ok(formatted.length > 0, `empty format for ${amountMinor} ${currency}`)
    assert.equal(formatted.includes('NaN'), false, `NaN in ${formatted}`)
    if (amountMinor < 0) {
      assert.ok(
        formatted.includes('-') || formatted.includes('−'),
        `negative minor amount ${amountMinor} must retain sign: ${formatted}`
      )
    }
  }
})

test('conformance (SPEC-03): governingSubscription prefers active/trialing over paused/past_due/canceled and ignores incomplete/add-ons', () => {
  const rng = mulberry32(424242)
  const plans = { price_pro: 'pro', price_business: 'business' } as const
  const lowerStatuses: Stripe.Subscription.Status[] = ['past_due', 'canceled', 'unpaid']
  for (let i = 0; i < 200; i++) {
    const created = Math.floor(rng() * 1_000_000)
    const standingStatus: Stripe.Subscription.Status = i % 2 === 0 ? 'active' : 'trialing'
    const activeSub = makeStripeSub(`sub_live_${i}`, 'price_pro', standingStatus, created)
    const otherStatus = lowerStatuses[Math.floor(rng() * lowerStatuses.length)]!
    const otherSub = makeStripeSub(`sub_other_${i}`, 'price_business', otherStatus, created + 500)
    const chosen = governingSubscription([otherSub, activeSub], plans)
    assert.equal(chosen?.id, activeSub.id, `${standingStatus} sub must beat ${otherStatus}`)
  }

  // Paused subscription beats past_due but loses to active
  const activeSub = makeStripeSub('sub_act', 'price_pro', 'active', 100)
  const pausedSub = {
    ...makeStripeSub('sub_paused', 'price_business', 'active', 200),
    pause_collection: { behavior: 'void' },
  } as unknown as Stripe.Subscription
  const pastDueSub = makeStripeSub('sub_past', 'price_business', 'past_due', 300)
  const incompleteSub = makeStripeSub('sub_inc', 'price_business', 'incomplete', 400)
  const addonSub = makeStripeSub('sub_addon', 'price_x_links_addon', 'active', 500)

  assert.equal(governingSubscription([pausedSub, activeSub], plans)?.id, 'sub_act')
  assert.equal(governingSubscription([pastDueSub, pausedSub], plans)?.id, 'sub_paused')
  assert.equal(governingSubscription([incompleteSub, addonSub], plans), null)
})

test('cross-language parity: X-Links add-on limits and pricing match server/internal/product/x_links.go', () => {
  const go = readFileSync('../../../server/internal/product/x_links.go', 'utf8')
  const defaultLimit = Number(go.match(/DefaultXLinksLimit\s*=\s*(\d+)/)?.[1])
  const windowDays = Number(go.match(/XLinksWindowDays\s*=\s*(\d+)/)?.[1])
  const priceUsd = Number(go.match(/XLinksMonthlyPriceUSD\s*=\s*(\d+)/)?.[1])

  assert.equal(WORKSPACE_ADDONS.x_links.limit, defaultLimit, 'X-Links default limit drift')
  assert.equal(WORKSPACE_ADDONS.x_links.windowDays, windowDays, 'X-Links windowDays drift')
  assert.equal(WORKSPACE_ADDONS.x_links.priceMonthlyUsd, priceUsd, 'X-Links monthly price drift')

  for (const [plan, limit] of Object.entries(INCLUDED_X_LINKS_LIMIT)) {
    if (limit === null) {
      assert.match(
        go,
        new RegExp(`case\\s+"${plan}":\\s*\\n\\s*return\\s+nil`),
        `IncludedXLinksLimit must return nil for ${plan}`
      )
    } else if (limit === 0) {
      assert.match(
        go,
        /default:\s*\n\s*n\s*:=\s*0/,
        `IncludedXLinksLimit default must be 0 for ${plan}`
      )
    } else {
      const caseMatch = go.match(new RegExp(`case\\s+"${plan}":\\s*\\n\\s*n\\s*:=\\s*(\\d+)`))
      assert.equal(Number(caseMatch?.[1]), limit, `IncludedXLinksLimit drift for ${plan}`)
    }
  }
})
