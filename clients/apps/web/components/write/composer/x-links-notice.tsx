'use client'

import { useQuery } from '@tanstack/react-query'
import Link from 'next/link'
import { INCLUDED_X_LINKS_LIMIT } from '@/lib/billing/plans'
import { hasXLinks } from '@/lib/content-drafts/x-links'
import { useTRPC } from '@/lib/trpc/react'

/** Link allowance for the reviewed copy. Editing stays in the composer. */
export function XLinksPreviewNotice({ captions }: { captions: readonly string[] }) {
  const trpc = useTRPC()
  const containsLink = captions.some((caption) => hasXLinks(caption))
  const { data: status } = useQuery(
    trpc.billing.xLinksAddon.queryOptions(undefined, {
      enabled: containsLink,
      retry: false,
      staleTime: 60_000,
    })
  )

  if (!containsLink) return null

  if (!status || (status.enabled && (status.limit === null || (status.remaining ?? 0) > 0)))
    return null

  if (status.enabled && status.remaining === 0) {
    return (
      <div className="rounded-md border border-amber-500/30 bg-amber-500/10 px-2.5 py-2 text-xs text-amber-800 dark:text-amber-200">
        <p>
          Your workspace has used all {status.limit ?? 40} X link posts in the last{' '}
          {status.windowDays} days.
          {status.nextSlotAt
            ? ` Next slot opens ${new Date(status.nextSlotAt).toLocaleDateString()}.`
            : ''}{' '}
          <Link className="font-medium underline underline-offset-4" href="/settings/billing#x-links">
            Upgrade your plan or add Links in X posts
          </Link>{' '}
          to keep outbound URLs in X posts and replies.
        </p>
      </div>
    )
  }

  return (
    <div className="rounded-md border border-amber-500/30 bg-amber-500/10 px-2.5 py-2 text-xs text-amber-800 dark:text-amber-200">
      <p>
        Links are removed from X posts and replies on the Free sandbox.{' '}
        <Link className="font-medium underline underline-offset-4" href="/settings/billing#x-links">
          Upgrade to Pro (includes {INCLUDED_X_LINKS_LIMIT.pro}/mo) or add Links in X posts ($
          {status.priceMonthlyUsd}/month)
        </Link>{' '}
        to keep outbound URLs in X posts.
      </p>
    </div>
  )
}
