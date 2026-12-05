import { listWeeklyDigestRunsContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List recent weekly proof digest runs for a social set. */
export const GET = route(listWeeklyDigestRunsContract, {
  auth: organizationAccess('artifact:read'),
  handler: ({ access, params }) => backendSDK(access).listWeeklyDigestRuns(params.id),
})
