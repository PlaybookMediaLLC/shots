import {
  deleteContentPillarContract,
  updateContentPillarContract,
} from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Update one content pillar. */
export const PATCH = route(updateContentPillarContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, body, params }) =>
    backendSDK(access).updateContentPillar(params.id, params.pillarId, body),
})

/** Delete one content pillar. */
export const DELETE = route(deleteContentPillarContract, {
  auth: organizationAccess('artifact:edit'),
  handler: ({ access, params }) =>
    backendSDK(access).deleteContentPillar(params.id, params.pillarId),
})
