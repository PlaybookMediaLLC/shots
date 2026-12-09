import { founderHubConsumeCreditsContract } from '@/lib/api/contracts/founder-hub-credits'
import { route } from '@/lib/api/route'
import { requireFounderHubMemberAccess } from '@/lib/auth/founder-hub'
import { consumeWorkspaceQuota } from '@/lib/tenant/entitlements'

/** Debits Shots workspace AI credits for Founder Hub hosted LLM, STT, or research calls. */
export const POST = route(founderHubConsumeCreditsContract, {
  auth: async ({ request }) =>
    requireFounderHubMemberAccess(request.headers, {
      feature: 'founder_hub:pro',
      permission: 'workspace:read',
    }),
  handler: async ({ access, body }) => {
    const remaining = await consumeWorkspaceQuota(access, 'ai:credits:monthly', body.credits)
    return {
      consumed: body.credits,
      remaining,
    }
  },
})
