import {
  createSwipeItemContract,
  listSwipeItemsContract,
} from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List saved swipe file snippets for the workspace. */
export const GET = route(listSwipeItemsContract, {
  auth: tenantAccess(listSwipeItemsContract.access),
  handler: ({ access, query }) => backendSDK(access).listSwipeItems(query.socialSetId, query.limit),
})

/** Save an inspiration quote, hook, or bookmarked post into the workspace swipe file. */
export const POST = route(createSwipeItemContract, {
  auth: tenantAccess(createSwipeItemContract.access),
  handler: ({ access, body }) => backendSDK(access).createSwipeItem(body),
})
