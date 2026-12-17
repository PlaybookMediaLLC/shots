import { deleteDraftQuoteContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { memberAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Remove a pending delayed cross-account quote post. */
export const DELETE = route(deleteDraftQuoteContract, {
  auth: memberAccess(deleteDraftQuoteContract.access),
  handler: ({ access, params }) => backendSDK(access).deleteDraftQuote(params.id, params.quoteId),
})
