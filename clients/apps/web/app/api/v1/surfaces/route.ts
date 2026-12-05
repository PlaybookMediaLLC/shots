import {
  createProductSurfaceContract,
  listProductSurfacesContract,
} from '@/lib/api/contracts/capture-platform'
import { route } from '@/lib/api/route'
import { memberAccess, tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List tracked product surfaces, URLs, environments, feature tags, and code-path globs. */
export const GET = route(listProductSurfacesContract, {
  auth: tenantAccess(listProductSurfacesContract.access),
  handler: ({ access }) => backendSDK(access).listProductSurfaces(),
})

/** Create a tracked product surface with environment binding and code-path globs. */
export const POST = route(createProductSurfaceContract, {
  auth: memberAccess(createProductSurfaceContract.access),
  handler: async ({ access, body }) => ({
    productSurface: await backendSDK(access).createProductSurface(body),
  }),
})
