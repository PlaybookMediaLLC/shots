import { z } from 'zod'
import {
  founderHubSessionSchema,
  founderHubSettingsSchema,
  founderHubSettingsProfileSchema,
  founderHubSettingsUpdateSchema,
  founderHubReferralSummarySchema,
  founderHubReferralClaimSchema,
  founderHubReferralClaimResultSchema,
  founderHubCRMProvidersSchema,
  founderHubCRMConnectionsSchema,
  founderHubCRMConnectInputSchema,
  founderHubCRMConnectSessionSchema,
  founderHubCRMRegisterInputSchema,
  founderHubCRMRegisterResultSchema,
  founderHubAccountSnapshotSchema,
  founderHubWorkspaceSnapshotSchema,
  founderHubChangesPageSchema,
  founderHubWorkspacesPageSchema,
} from 'screenshot-studio-backend-sdk'
import { defineContract } from '@/lib/api/contract'
import { permissionSchema } from '@/lib/api/access-requirements'

/** The central authority response consumed by Founder Hub's API boundary. */
export const founderHubAccessSchema = founderHubSessionSchema.extend({
  workspaces: z.array(
    founderHubSessionSchema.shape.workspaces.element.extend({
      permissions: z.array(permissionSchema),
      members: z.array(
        founderHubSessionSchema.shape.workspaces.element.shape.members.element.extend({
          permissions: z.array(permissionSchema),
        })
      ),
    })
  ),
})

/** Read the current Shots session and permissions for a Founder Hub access token. */
export const getFounderHubSessionContract = defineContract({
  method: 'GET',
  name: 'founder-hub.session',
  output: founderHubAccessSchema,
  path: '/api/founder-hub/session',
  summary: 'Resolve Founder Hub access through Shots',
})

/** Resolve the live session binding held privately by a Founder Hub API key. */
export const getFounderHubKeySessionContract = defineContract({
  method: 'POST',
  name: 'founder-hub.key-session',
  body: z
    .object({ userId: z.string().min(1).max(160), sessionId: z.string().min(1).max(160) })
    .strict(),
  output: founderHubAccessSchema,
  path: '/api/founder-hub/key-session',
  summary: 'Resolve current Shots authority for a bound Founder Hub API key',
})

/** Verify a delegated OAuth token against current consent, session, and workspace permissions. */
export const getFounderHubConnectorSessionContract = defineContract({
  method: 'GET',
  name: 'founder-hub.connector-session',
  output: founderHubAccessSchema,
  path: '/api/founder-hub/connector-session',
  summary: 'Resolve current Shots authority for a read-only Founder Hub connector',
})

/** Revoke the live Shots session and every native credential attached to it. */
export const revokeFounderHubSessionContract = defineContract({
  method: 'POST',
  name: 'founder-hub.logout',
  output: z.object({ revoked: z.literal(true) }),
  path: '/api/founder-hub/logout',
  summary: 'Sign out of Shots and Founder Hub',
})

/** Read every account and device preference for the signed-in Founder Hub user. */
export const getFounderHubSettingsContract = defineContract({
  method: 'GET',
  name: 'founder-hub.settings.get',
  output: founderHubSettingsSchema,
  path: '/api/founder-hub/settings',
  summary: 'Read Founder Hub settings',
})

/** Persist a versioned Founder Hub settings patch in Shots. */
export const updateFounderHubSettingsContract = defineContract({
  method: 'PATCH',
  name: 'founder-hub.settings.update',
  body: founderHubSettingsUpdateSchema,
  output: founderHubSettingsProfileSchema,
  path: '/api/founder-hub/settings',
  summary: 'Update Founder Hub settings',
})

/** Read referral eligibility, code, and rewards for the authenticated Founder Hub account. */
export const getFounderHubReferralsContract = defineContract({
  method: 'GET',
  name: 'founder-hub.referrals.get',
  output: founderHubReferralSummarySchema,
  path: '/api/founder-hub/referrals',
  summary: 'Read Founder Hub referrals',
})

/** Claim a referral code for the authenticated Founder Hub account. */
export const claimFounderHubReferralContract = defineContract({
  method: 'POST',
  name: 'founder-hub.referrals.claim',
  body: founderHubReferralClaimSchema,
  output: founderHubReferralClaimResultSchema,
  path: '/api/founder-hub/referrals/claim',
  summary: 'Claim an eligible Founder Hub referral',
})

/** List the supported CRM providers and whether Nango is configured. */
export const getFounderHubCRMProvidersContract = defineContract({
  method: 'GET',
  name: 'founder-hub.crm.providers',
  output: founderHubCRMProvidersSchema,
  path: '/api/founder-hub/crm/providers',
  summary: 'List CRM providers available to Founder Hub',
})
/** List the signed-in account's verified CRM connections. */
export const getFounderHubCRMConnectionsContract = defineContract({
  method: 'GET',
  name: 'founder-hub.crm.connections',
  output: founderHubCRMConnectionsSchema,
  path: '/api/founder-hub/crm/connections',
  summary: 'List the current user’s CRM connections',
})
/** Create a short-lived Nango authorization session for a CRM provider. */
export const createFounderHubCRMConnectSessionContract = defineContract({
  method: 'POST',
  name: 'founder-hub.crm.session',
  body: founderHubCRMConnectInputSchema,
  output: founderHubCRMConnectSessionSchema,
  path: '/api/founder-hub/crm/session',
  summary: 'Create a user-scoped CRM connection session',
})
/** Persist a Nango connection after verifying its account ownership. */
export const registerFounderHubCRMConnectionContract = defineContract({
  method: 'POST',
  name: 'founder-hub.crm.connection.register',
  body: founderHubCRMRegisterInputSchema,
  output: founderHubCRMRegisterResultSchema,
  path: '/api/founder-hub/crm/connections',
  summary: 'Register a verified owned CRM connection for native use',
})
/** Disconnect a verified CRM connection owned by the signed-in account. */
export const deleteFounderHubCRMConnectionContract = defineContract({
  method: 'DELETE',
  name: 'founder-hub.crm.disconnect',
  params: z.object({ id: z.string().min(1).max(200) }),
  query: z.object({ provider: z.enum(['hubspot', 'attio', 'salesforce', 'pipedrive', 'close']) }),
  output: z.object({ disconnected: z.boolean() }),
  path: '/api/founder-hub/crm/connections/{id}',
  summary: 'Disconnect an owned CRM connection',
})

/** Resolve an internal account snapshot for Founder Hub Separate-DB reconciliation. */
export const getFounderHubInternalAccountContract = defineContract({
  method: 'GET',
  name: 'founder-hub.internal.account',
  params: z.object({ accountUserId: z.uuid() }),
  output: founderHubAccountSnapshotSchema,
  path: '/api/founder-hub/internal/accounts/{accountUserId}',
  summary: 'Fetch an internal Founder Hub account snapshot by accountUserId',
})

/** Resolve an internal workspace snapshot for Founder Hub Separate-DB reconciliation. */
export const getFounderHubInternalWorkspaceContract = defineContract({
  method: 'GET',
  name: 'founder-hub.internal.workspace',
  params: z.object({ workspaceId: z.uuid() }),
  output: founderHubWorkspaceSnapshotSchema.extend({
    members: z.array(
      founderHubWorkspaceSnapshotSchema.shape.members.element.extend({
        permissions: z.array(permissionSchema),
      })
    ),
  }),
  path: '/api/founder-hub/internal/workspaces/{workspaceId}',
  summary: 'Fetch an internal Founder Hub workspace snapshot by workspaceId',
})

/** List mapped Founder Hub workspace UUIDs for nightly full reconciliation. */
export const listFounderHubInternalWorkspacesContract = defineContract({
  method: 'GET',
  name: 'founder-hub.internal.workspaces',
  query: z.object({
    after: z.string().max(128).optional(),
    limit: z.coerce.number().int().min(1).max(500).optional(),
  }),
  output: founderHubWorkspacesPageSchema,
  path: '/api/founder-hub/internal/workspaces',
  summary: 'List Founder Hub workspace IDs for reconciliation',
})

/** Read ordered authority change-feed events for Founder Hub reconciliation. */
export const listFounderHubInternalChangesContract = defineContract({
  method: 'GET',
  name: 'founder-hub.internal.changes',
  query: z.object({
    after: z.coerce.number().int().min(0).optional(),
    limit: z.coerce.number().int().min(1).max(500).optional(),
  }),
  output: founderHubChangesPageSchema,
  path: '/api/founder-hub/internal/changes',
  summary: 'Read Founder Hub authority change-feed entries',
})
