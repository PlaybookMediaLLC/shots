'use client'

import { useMemo, useRef } from 'react'
import { useTRPCClient } from '@/lib/trpc/react'

const TOOL_CACHE_TTL_MS = 15_000

type CachedResult = {
  expiresAt: number
  promise: Promise<unknown>
}

/**
 * Tenant-scoped, strictly read-only OpenUI `toolProvider` backed by Shots'
 * authenticated tRPC endpoints.
 *
 * Uses a null-prototype dispatch map (preventing prototype lookup such as
 * `Query("constructor")`) and a 15-second per-tool TTL cache (preventing
 * polling amplification from aggressive `Query(..., refreshInterval)` values).
 */
export function useShotsOpenUiToolProvider(): Record<
  string,
  (args: Record<string, unknown>) => Promise<unknown>
> {
  const trpcClient = useTRPCClient()
  const cacheRef = useRef<Map<string, CachedResult>>(new Map())

  return useMemo(() => {
    const cached = <T>(key: string, load: () => Promise<T>): Promise<T> => {
      const now = Date.now()
      const existing = cacheRef.current.get(key)
      if (existing && existing.expiresAt > now) {
        return existing.promise as Promise<T>
      }
      const promise = load().catch((error) => {
        cacheRef.current.delete(key)
        throw error
      })
      cacheRef.current.set(key, { expiresAt: now + TOOL_CACHE_TTL_MS, promise })
      return promise
    }

    const provider: Record<string, (args: Record<string, unknown>) => Promise<unknown>> =
      Object.create(null)

    provider.billing_summary = () =>
      cached('billing_summary', async () => {
        const summary = await trpcClient.billing.summary.query()
        const credits = summary.paid ? summary.credits : null
        return {
          creditsLeft: credits?.left ?? 0,
          creditsTotal: credits?.included ?? 0,
          paid: summary.paid,
          plan: summary.plan,
        }
      })

    provider.list_campaigns = () =>
      cached('list_campaigns', async () => {
        const readiness = await trpcClient.workspace.readiness.query()
        return {
          campaigns: readiness.campaigns.map((campaign) => ({
            href: `/campaigns/${encodeURIComponent(campaign.id)}`,
            id: campaign.id,
            name: campaign.name,
          })),
        }
      })

    provider.workspace_readiness = () =>
      cached('workspace_readiness', async () => {
        const readiness = await trpcClient.workspace.readiness.query()
        return {
          brandKits: readiness.brandKits,
          campaigns: readiness.campaigns,
          hasAiProviderKey: Boolean(readiness.hasAiProviderKey),
          surfaces: readiness.surfaces,
        }
      })

    return provider
  }, [trpcClient])
}
