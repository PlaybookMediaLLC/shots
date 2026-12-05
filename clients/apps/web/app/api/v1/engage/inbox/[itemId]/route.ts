import { updateSocialInboxReplyContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Update status of an incoming post reply (UNREAD, REPLIED, ARCHIVED). */
export const PATCH = route(updateSocialInboxReplyContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, body, params }) =>
    backendSDK(access).updateSocialInboxReply(params.itemId, body.status),
})
