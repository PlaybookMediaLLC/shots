import { getFounderHubInternalWorkspaceContract } from '@/lib/api/contracts/founder-hub'
import { route } from '@/lib/api/route'
import {
  requireFounderHubService,
  withFounderHubWorkspacePermissions,
} from '@/lib/auth/founder-hub'
import { serviceBackend } from '@/lib/backend/sdk'

/** Resolve an internal workspace snapshot for Founder Hub Separate-DB reconciliation. */
export const GET = route(getFounderHubInternalWorkspaceContract, {
  auth: async ({ request }) => {
    requireFounderHubService(request.headers)
    return {}
  },
  handler: async ({ params }) =>
    withFounderHubWorkspacePermissions(
      await serviceBackend().getFounderHubWorkspaceSnapshot(params.workspaceId)
    ),
})
