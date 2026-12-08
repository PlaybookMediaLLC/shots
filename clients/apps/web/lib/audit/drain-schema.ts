import { z } from 'zod'
import { isBlockedAddressOrHost } from '@/lib/launch/safe-fetch'

const drainProviderSchema = z.enum(['GENERIC', 'SPLUNK', 'DATADOG'])

export const auditDrainListSchema = z.object({
  organizationId: z.string().min(1).max(128),
})

export const auditDrainCreateSchema = auditDrainListSchema.extend({
  endpoint: z.string().url().max(2_000),
  name: z.string().trim().min(1).max(100),
  provider: drainProviderSchema.default('GENERIC'),
  signingSecret: z.string().min(16).max(1_024),
})

export type AuditDrainCreateInput = z.infer<typeof auditDrainCreateSchema>

export function validateDrainEndpoint(endpoint: string): void {
  const url = new URL(endpoint)
  if (url.protocol !== 'https:' && url.protocol !== 'http:') {
    throw new Error('Audit drain endpoint must use HTTP or HTTPS.')
  }
  if (url.username || url.password) {
    throw new Error('Audit drain endpoint must not include credentials.')
  }
  if (isBlockedAddressOrHost(url.hostname)) {
    throw new Error('Audit drain endpoint must not target a local address.')
  }
  if (process.env.NODE_ENV === 'production' && url.protocol !== 'https:') {
    throw new Error('Audit drain endpoint must use HTTPS in production.')
  }
}
