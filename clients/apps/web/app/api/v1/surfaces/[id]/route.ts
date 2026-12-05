import {
  deleteProductSurfaceContract,
  updateProductSurfaceContract,
} from '@/lib/api/contracts/capture-platform'
import { route } from '@/lib/api/route'
import { memberAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Update a tracked product surface, including environment, feature tags, and code-path globs. */
export const PATCH = route(updateProductSurfaceContract, {
  auth: memberAccess(updateProductSurfaceContract.access),
  handler: async ({ access, body, params }) => ({
    productSurface: await backendSDK(access).updateProductSurface(params.id, body),
  }),
})

/** Delete a tracked product surface. */
export const DELETE = route(deleteProductSurfaceContract, {
  auth: memberAccess(deleteProductSurfaceContract.access),
  handler: async ({ access, params }) => {
    await backendSDK(access).deleteProductSurface(params.id)
    return { deleted: true as const }
  },
})
