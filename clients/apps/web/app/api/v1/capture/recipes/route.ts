import {
  createCaptureRecipeContract,
  listCaptureRecipesContract,
} from '@/lib/api/contracts/capture-platform'
import { route } from '@/lib/api/route'
import { memberAccess, tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List immutable authenticated capture recipe versions in the workspace. */
export const GET = route(listCaptureRecipesContract, {
  auth: tenantAccess(listCaptureRecipesContract.access),
  handler: async ({ access }) => {
    const overview = await backendSDK(access).captureOverview()
    return { recipes: overview.recipes }
  },
})

/** Create a new draft authenticated capture recipe version. */
export const POST = route(createCaptureRecipeContract, {
  auth: memberAccess(createCaptureRecipeContract.access),
  handler: ({ access, body }) => backendSDK(access).createCaptureRecipe(body),
})
