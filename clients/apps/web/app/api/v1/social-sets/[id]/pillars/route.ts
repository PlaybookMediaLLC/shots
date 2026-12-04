import {
  createContentPillarContract,
  listContentPillarsContract,
} from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess, tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List content pillars for a social set. */
export const GET = route(listContentPillarsContract, {
  auth: tenantAccess(listContentPillarsContract.access),
  handler: ({ access, params }) => backendSDK(access).listContentPillars(params.id),
})

/** Create a content pillar for a social set. */
export const POST = route(createContentPillarContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, body, params }) => backendSDK(access).createContentPillar(params.id, body),
})
