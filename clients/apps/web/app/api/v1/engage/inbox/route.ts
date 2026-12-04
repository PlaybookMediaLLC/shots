import { listSocialInboxRepliesContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List incoming replies/comments on the workspace's own published posts. */
export const GET = route(listSocialInboxRepliesContract, {
  auth: organizationAccess('artifact:read'),
  handler: ({ access, query }) =>
    backendSDK(access).listSocialInboxReplies(query.status ?? '', query.limit ?? 50),
})
