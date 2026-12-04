import {
  createCaptureJobContract,
  listCaptureJobsContract,
} from '@/lib/api/contracts/capture-platform'
import { route } from '@/lib/api/route'
import { tenantAccess } from '@/lib/api/route-auth'
import { AuthorizationError } from '@/lib/auth/access'
import { backendSDK } from '@/lib/backend/sdk'

/** List recent authenticated capture jobs in the workspace. */
export const GET = route(listCaptureJobsContract, {
  auth: tenantAccess(listCaptureJobsContract.access),
  handler: async ({ access }) => {
    const overview = await backendSDK(access).captureOverview()
    return { jobs: overview.jobs }
  },
})

/** Queue an authenticated capture job for a recipe version. */
export const POST = route(createCaptureJobContract, {
  auth: tenantAccess(createCaptureJobContract.access),
  handler: ({ access, body }) => {
    if (body.test && access.principal.kind === 'organization_api_key') {
      throw new AuthorizationError(
        'Test captures require a signed-in workspace admin session; API keys can only queue active recipes.',
        403
      )
    }
    return backendSDK(access).requestCaptureJob(body.recipeId, { test: Boolean(body.test) })
  },
})
