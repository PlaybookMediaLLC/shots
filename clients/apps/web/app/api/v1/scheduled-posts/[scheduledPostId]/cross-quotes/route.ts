import {
  createCrossAccountQuoteContract,
  listCrossAccountQuotesContract,
} from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List delayed cross-account quote posts attached to a scheduled post. */
export const GET = route(listCrossAccountQuotesContract, {
  auth: organizationAccess('artifact:read'),
  handler: ({ access, params }) =>
    backendSDK(access).listCrossAccountQuotes(params.scheduledPostId),
})

/** Attach a delayed cross-account quote post from another account in the same workspace. */
export const POST = route(createCrossAccountQuoteContract, {
  auth: organizationAccess('publish:manage'),
  handler: ({ access, body, params }) =>
    backendSDK(access).createCrossAccountQuote(params.scheduledPostId, body),
})
