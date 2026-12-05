'use client'

import { useState } from 'react'
import { Button } from '@/components/ui/button'
import type { CaptureConnectStart } from '@/lib/api/contracts/capture'

/**
 * The one-time sign-in link, held in the row's state only and dropped once
 * finished. `ph-no-capture` keeps PostHog autocapture from recording its href.
 */
export function SignInPanel({
  busy,
  onFinish,
  onRefresh,
  start,
}: {
  busy: boolean
  onFinish: () => void
  onRefresh: () => void
  start: CaptureConnectStart
}) {
  const [embedded, setEmbedded] = useState(false)
  return (
    <div className="space-y-3 rounded-lg border p-3 text-sm">
      <p className="text-muted-foreground">
        Sign in as the demo account in the isolated remote browser (inline or in a new window), then
        click <strong>I&apos;ve signed in</strong>. The window expires at{' '}
        {new Date(start.expiresAt).toLocaleTimeString()}.
      </p>
      <p className="text-muted-foreground">
        If the view freezes or the link expires, refresh the window link. Your sign-in stays in the
        same browser context. Start over creates a fresh browser.
      </p>
      <div className="flex flex-wrap gap-2">
        <Button
          onClick={() => setEmbedded((prev) => !prev)}
          size="sm"
          type="button"
          variant="outline"
        >
          {embedded ? 'Hide inline browser' : 'Open inline browser'}
        </Button>
        <Button asChild size="sm" variant="outline">
          <a
            className="ph-no-capture"
            href={start.liveViewUrl}
            referrerPolicy="no-referrer"
            rel="noopener noreferrer"
            target="_blank"
          >
            Open in new window
          </a>
        </Button>
        <Button disabled={busy} onClick={onRefresh} size="sm" type="button" variant="outline">
          Refresh sign-in window
        </Button>
        <Button disabled={busy} onClick={onFinish} size="sm" type="button">
          I&apos;ve signed in
        </Button>
      </div>
      {embedded ? (
        <div className="ph-no-capture overflow-hidden rounded-lg border bg-black">
          <iframe
            className="h-[540px] w-full"
            referrerPolicy="no-referrer"
            sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
            src={start.liveViewUrl}
            title="Isolated remote sign-in browser"
          />
        </div>
      ) : null}
    </div>
  )
}
