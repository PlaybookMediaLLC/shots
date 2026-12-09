import { NextResponse } from 'next/server'
import { platformApiEnvironmentSchema } from '@/lib/api/environment'
import { getBackendReadiness } from '@/lib/backend/sdk'

/** Always evaluate readiness at request time rather than static build time. */
export const dynamic = 'force-dynamic'

/**
 * Kubernetes readiness probe verifying mandatory runtime configuration before
 * pods accept traffic. Editor-only standalone installs (without a configured
 * backend) remain ready; backend-enabled deployments require auth and service
 * credentials plus valid `CLIENT_IP_SOURCE`.
 */
export function GET(): NextResponse {
  const envCheck = platformApiEnvironmentSchema.safeParse({
    BILLING_ENTITLEMENT_WEBHOOK_SECRET: process.env.BILLING_ENTITLEMENT_WEBHOOK_SECRET,
    CLEANUP_SECRET: process.env.CLEANUP_SECRET,
    CLIENT_IP_SOURCE: process.env.CLIENT_IP_SOURCE,
  })
  if (!envCheck.success) {
    return NextResponse.json(
      { status: 'not_ready', reason: 'invalid_environment' },
      { status: 503, headers: { 'Cache-Control': 'no-store' } }
    )
  }
  const backend = getBackendReadiness()
  if (process.env.NODE_ENV === 'production' && backend.configured) {
    let missingCount = 0
    if (!process.env.BETTER_AUTH_SECRET?.trim()) missingCount += 1
    if (!backend.hasServiceToken) missingCount += 1
    if (missingCount > 0) {
      return NextResponse.json(
        { status: 'not_ready', missingCount },
        { status: 503, headers: { 'Cache-Control': 'no-store' } }
      )
    }
  }
  return NextResponse.json({ status: 'ready' }, { headers: { 'Cache-Control': 'no-store' } })
}
