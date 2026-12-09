'use client'

import Link from 'next/link'
import { useEffect, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import {
  consumeDrivePickerHandoff,
  prepareDrivePickerHandoff,
  type DrivePickerHandoff,
} from '@/lib/founder-hub/drive-picker'
import {
  DesktopReturnActions,
  FounderHubHandoffCard,
  useDesktopReturn,
} from './HandoffCard'

type DrivePickerClientProps = {
  safeScheme: string
}

/**
 * Interactive client handoff for Google Drive folder selection initiated by
 * Shots Founder Hub Desktop (`/app/google-drive-picker`).
 */
export function DrivePickerClient({ safeScheme }: DrivePickerClientProps) {
  const [handoff, setHandoff] = useState<DrivePickerHandoff | null>(null)
  const [ready, setReady] = useState(false)
  const capturedRef = useRef(false)
  const { delivering, delivered, deliveryError, copied, deliver, copyLink } = useDesktopReturn(
    'Could not reach Shots Founder Hub. Keep the desktop app open and choose a folder again.'
  )

  useEffect(() => {
    if (!capturedRef.current) {
      capturedRef.current = true
      prepareDrivePickerHandoff()
      const result = consumeDrivePickerHandoff()
      setHandoff(result)
      setReady(true)
      if (result?.callback) {
        void deliver(result.callback, result.port)
      }
    }
  }, [deliver])

  return (
    <FounderHubHandoffCard
      eyebrow="Shots Founder Hub · Google Drive"
      title={
        handoff?.isError ? 'Google Drive authorization cancelled' : 'Choose a Google Drive folder'
      }
    >
      {!ready ? (
        <p className="mt-2.5 text-sm leading-relaxed text-neutral-400">
          Preparing your Google Drive handoff…
        </p>
      ) : handoff?.authorizationUrl ? (
        <>
          <p className="mt-2.5 text-sm leading-relaxed text-neutral-400">
            Google will open in this tab. Use the same Google account you connected to Shots Founder
            Hub so exported meeting summaries sync to your chosen folder.
          </p>
          <div className="mt-6 flex flex-wrap items-center gap-3">
            <Button
              type="button"
              onClick={() => {
                if (handoff.authorizationUrl) {
                  window.location.assign(handoff.authorizationUrl)
                }
              }}
            >
              Continue to Google
            </Button>
          </div>
        </>
      ) : handoff?.callback ? (
        <>
          <p className="mt-2.5 text-sm leading-relaxed text-neutral-400">
            {handoff.isError
              ? 'Google did not complete folder authorization. Return to Shots Founder Hub to try again.'
              : 'Return to Shots Founder Hub to finish validating your Google Drive folder.'}
          </p>
          <DesktopReturnActions
            primaryLabel="Return to Shots Founder Hub"
            deliveredLabel={
              handoff.isError
                ? 'Sent to Founder Hub — return to the app'
                : 'Connected — return to Founder Hub'
            }
            deliveringLabel="Returning to Founder Hub…"
            copyLabel="Copy callback link"
            delivering={delivering}
            delivered={delivered}
            copied={copied}
            hasLoopbackPort={handoff.port !== undefined}
            onDeliver={() => {
              if (handoff.callback) {
                void deliver(handoff.callback, handoff.port)
              }
            }}
            onCopy={() => {
              if (handoff.callback) {
                void copyLink(handoff.callback)
              }
            }}
          />
        </>
      ) : (
        <>
          <p className="mt-2.5 text-sm leading-relaxed text-neutral-400">
            Manage your Google Drive connection in Shots Integrations or return to Shots Founder Hub
            and choose a folder again.
          </p>
          <div className="mt-6 flex flex-wrap items-center gap-3">
            <Button asChild>
              <Link href="/settings/integrations">Manage Google Drive in Shots</Link>
            </Button>
            <Button asChild variant="outline">
              <a
                href={`${safeScheme}://integration/callback?integration_id=google-drive&status=cancelled`}
              >
                Return to Founder Hub
              </a>
            </Button>
          </div>
        </>
      )}

      {deliveryError ? (
        <p
          role="alert"
          className="mt-4 rounded-lg border border-red-500/30 bg-red-500/10 px-3.5 py-2.5 text-sm text-red-200"
        >
          {deliveryError}
        </p>
      ) : null}
    </FounderHubHandoffCard>
  )
}
