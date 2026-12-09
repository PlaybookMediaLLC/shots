import type { Metadata } from 'next'
import { DrivePickerClient } from '@/components/founder-hub/DrivePickerClient'
import { resolveFounderHubDesktopScheme } from '@/lib/founder-hub/desktop-scheme'

export const metadata: Metadata = {
  title: 'Google Drive · Founder Hub',
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
}

type DrivePickerProps = {
  searchParams: Promise<{ scheme?: string | string[] }>
}

/**
 * Desktop Google Drive `trigger_onepick` OAuth handoff route (`/app/google-drive-picker`).
 * Kept free of server-side auth redirects so the URL `#authorization_url=` fragment and
 * Google `?code=` callback are never stripped before `DrivePickerClient` consumes them.
 */
export default async function DesktopGoogleDrivePickerPage({ searchParams }: DrivePickerProps) {
  const query = await searchParams
  const safeScheme = resolveFounderHubDesktopScheme(query.scheme)

  return <DrivePickerClient safeScheme={safeScheme} />
}
