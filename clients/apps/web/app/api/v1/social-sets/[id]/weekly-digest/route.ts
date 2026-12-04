import {
  getWeeklyDigestContract,
  upsertWeeklyDigestContract,
} from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Read weekly proof-of-work digest settings for a social set. */
export const GET = route(getWeeklyDigestContract, {
  auth: organizationAccess('artifact:read'),
  handler: ({ access, params }) => backendSDK(access).getWeeklyDigestConfig(params.id),
})

/** Save weekly proof-of-work digest settings for a social set. */
export const PUT = route(upsertWeeklyDigestContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, body, params }) =>
    backendSDK(access).upsertWeeklyDigestConfig(params.id, body),
})
