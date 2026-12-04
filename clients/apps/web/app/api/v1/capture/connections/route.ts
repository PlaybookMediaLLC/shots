import {
  createCaptureConnectionContract,
  listCaptureConnectionsContract,
} from '@/lib/api/contracts/capture-platform'
import { route } from '@/lib/api/route'
import { memberAccess, tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List authenticated app capture connections without exposing session state or secrets. */
export const GET = route(listCaptureConnectionsContract, {
  auth: tenantAccess(listCaptureConnectionsContract.access),
  handler: async ({ access }) => {
    const overview = await backendSDK(access).captureOverview()
    return { available: overview.available, connections: overview.connections }
  },
})

/** Create an authenticated app capture connection bound to an environment and browser runtime. */
export const POST = route(createCaptureConnectionContract, {
  auth: memberAccess(createCaptureConnectionContract.access),
  handler: ({ access, body }) => backendSDK(access).createCaptureConnection(body),
})
