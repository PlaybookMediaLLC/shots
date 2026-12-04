'use client'

import { useQuery } from '@tanstack/react-query'
import Link from 'next/link'
import { Button } from '@/components/ui/button'
import { INCLUDED_X_LINKS_LIMIT } from '@/lib/billing/plans'
import { hasXLinks } from '@/lib/content-drafts/x-links'
import { useTRPC } from '@/lib/trpc/react'

/**
 * Calm inline notice shown in the X preview panel when a draft contains URLs.
 * Offers a 1-click "Move link to Reply / Auto-Plug" growth nudge (X throttles
 * links in post #1) alongside the workspace's live X link allowance status.
 */
export function XLinksPreviewNotice({
  captions,
  onMoveLinkToReply,
}: {
  captions: readonly string[]
  onMoveLinkToReply?: () => void
}) {
  const trpc = useTRPC()
  const firstPostHasLink = captions.length > 0 && hasXLinks(captions[0])
  const containsLink = captions.some((caption) => hasXLinks(caption))
  const { data: status } = useQuery(
    trpc.billing.xLinksAddon.queryOptions(undefined, {
      enabled: containsLink,
      retry: false,
      staleTime: 60_000,
    })
  )

  if (!containsLink) return null

  const moveButton =
    firstPostHasLink && onMoveLinkToReply ? (
      <div className="mt-2">
        <Button
          type="button"
          size="sm"
          variant="outline"
          className="h-7 text-xs"
          onClick={onMoveLinkToReply}
        >
          Move link to Reply / Auto-Plug (better X reach)
        </Button>
      </div>
    ) : null

  if (!status) return moveButton

  if (status.enabled && (status.limit === null || (status.remaining ?? 0) > 0)) {
    if (!firstPostHasLink || !onMoveLinkToReply) return null
    return (
      <div className="rounded-md border border-border bg-muted/40 px-2.5 py-2 text-xs text-muted-foreground">
        <p>
          Tip: X throttles links in post #1. Moving your URL to a reply or Auto-Plug keeps post #1
          clean for better reach
          {status.limit !== null
            ? ` (${status.remaining}/${status.limit} X link posts remaining)`
            : ''}
          .
        </p>
        {moveButton}
      </div>
    )
  }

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
