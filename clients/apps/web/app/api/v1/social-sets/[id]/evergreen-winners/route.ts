import { listEvergreenWinnersContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List top-performing past posts eligible for evergreen remixing. */
export const GET = route(listEvergreenWinnersContract, {
  auth: organizationAccess('artifact:read'),
  handler: ({ access, params, query }) =>
    backendSDK(access).listEvergreenWinners(params.id, query.minAgeDays ?? 30, query.limit ?? 10),
})
