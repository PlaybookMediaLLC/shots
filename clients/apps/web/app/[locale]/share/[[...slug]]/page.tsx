import type { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { SharedNoteLanding } from '@/components/founder-hub/SharedNoteLanding'
import { resolveFounderHubDesktopScheme } from '@/lib/founder-hub/desktop-scheme'
import {
  fetchFounderHubSharedNote,
  publicShareSlugSchema,
  shareIdSchema,
} from '@/lib/founder-hub/shared-notes'

export const metadata: Metadata = {
  title: 'Shared Note · Founder Hub',
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
}

type SharePageProps = {
  params: Promise<{ slug?: string[] }>
  searchParams: Promise<{ scheme?: string | string[] }>
}

/**
 * Shared note routes for Shots Founder Hub covering `/share/[shareId]`,
 * `/share/link/[shareId]`, `/share/public/[publicSlug]`, and `/share/invite/[invitationId]`.
 */
export default async function SharePage({ params, searchParams }: SharePageProps) {
  const [{ slug = [] }, query] = await Promise.all([params, searchParams])
  if (slug.length === 0 || slug.length > 2) {
    notFound()
  }
  const [first = '', second = ''] = slug
  const isTyped = first === 'invite' || first === 'public' || first === 'link'
  if (isTyped && !second.trim()) {
    notFound()
  }
  if (!isTyped && slug.length > 1) {
    notFound()
  }
  const kind =
    first === 'invite'
      ? 'invite'
      : first === 'public'
        ? 'public'
        : first === 'link'
          ? 'link'
          : 'share'
  const identifier = (kind === 'share' ? first : second).trim()
  if (!identifier) {
    notFound()
  }

  // Reject malformed share identifiers cleanly with 404 before rendering or fetching.
  const validIdentifier =
    kind === 'public'
      ? publicShareSlugSchema.safeParse(identifier).success
      : shareIdSchema.safeParse(identifier).success
  if (!validIdentifier) {
    notFound()
  }

  const note =
    kind === 'public' || kind === 'share'
      ? await fetchFounderHubSharedNote({ kind, identifier })
      : null

  return (
    <SharedNoteLanding
      desktopScheme={resolveFounderHubDesktopScheme(query.scheme)}
      identifier={identifier}
      kind={kind}
      note={note}
    />
  )
}
