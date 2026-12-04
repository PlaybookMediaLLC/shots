import { runWeeklyDigestContract } from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** Run the weekly proof-of-work digest now (generates review-ready drafts only). */
export const POST = route(runWeeklyDigestContract, {
  auth: tenantAccess(runWeeklyDigestContract.access),
  handler: ({ access, body, params }) =>
    backendSDK(access).runWeeklyProofDigest(params.id, body?.force ?? true),
})
