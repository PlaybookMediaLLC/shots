export * from './audience-attribution'
export * from './audience-engage'
export * from './audience-pillars'

import {
  createShortLinkContract,
  getAttributionSummaryContract,
  listGrowthBriefsContract,
  listShortLinksContract,
} from './audience-attribution'
import { listEngagementOpportunitiesContract } from './audience-engage'
import {
  createSwipeItemContract,
  listContentPillarsContract,
  listSwipeItemsContract,
  runWeeklyDigestContract,
} from './audience-pillars'

/** OpenAPI-published audience-growth contracts exported to the central contract registry. */
export const audienceGrowthOpenApiContracts = [
  listContentPillarsContract,
  runWeeklyDigestContract,
  listSwipeItemsContract,
  createSwipeItemContract,
  listEngagementOpportunitiesContract,
  listShortLinksContract,
  createShortLinkContract,
  getAttributionSummaryContract,
  listGrowthBriefsContract,
]
