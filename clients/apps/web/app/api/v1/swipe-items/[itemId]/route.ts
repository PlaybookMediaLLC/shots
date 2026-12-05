import { deleteSwipeItemContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Delete a saved swipe file item. */
export const DELETE = route(deleteSwipeItemContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, params }) => backendSDK(access).deleteSwipeItem(params.itemId),
})
