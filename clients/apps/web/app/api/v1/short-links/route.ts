import {
  createShortLinkContract,
  listShortLinksContract,
} from '@/lib/api/contracts/audience-growth'
import { route } from '@/lib/api/route'
import { tenantAccess } from '@/lib/api/route-auth'
import { backendSDK } from '@/lib/backend/sdk'

/** List workspace-scoped tracked short links. */
export const GET = route(listShortLinksContract, {
  auth: tenantAccess(listShortLinksContract.access),
  handler: ({ access, query }) => backendSDK(access).listShortLinks(query.limit ?? 50),
})

/** Create a tracked short link with automatic UTM parameters. */
export const POST = route(createShortLinkContract, {
  auth: tenantAccess(createShortLinkContract.access),
  handler: ({ access, body }) => backendSDK(access).createShortLink(body),
})
