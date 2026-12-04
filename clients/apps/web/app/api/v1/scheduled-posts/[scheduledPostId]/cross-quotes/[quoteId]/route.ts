import { deleteCrossAccountQuoteContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Remove a pending delayed cross-account quote post. */
export const DELETE = route(deleteCrossAccountQuoteContract, {
  auth: organizationAccess('publish:manage'),
  handler: ({ access, params }) =>
    backendSDK(access).deleteCrossAccountQuote(params.scheduledPostId, params.quoteId),
})
