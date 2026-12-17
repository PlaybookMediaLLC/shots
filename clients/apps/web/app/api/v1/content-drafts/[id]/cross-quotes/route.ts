import {
  createDraftQuoteContract,
  listDraftQuotesContract,
} from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { memberAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List delayed cross-account quote posts attached to a source draft. */
export const GET = route(listDraftQuotesContract, {
  auth: memberAccess(listDraftQuotesContract.access),
  handler: ({ access, params }) => backendSDK(access).listDraftQuotes(params.id),
})

/** Attach a delayed cross-account quote post from another account in the same workspace. */
export const POST = route(createDraftQuoteContract, {
  auth: memberAccess(createDraftQuoteContract.access),
  handler: ({ access, body, params }) => backendSDK(access).createDraftQuote(params.id, body),
})
