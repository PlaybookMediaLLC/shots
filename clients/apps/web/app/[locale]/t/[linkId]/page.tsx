import type { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { SharedNoteLanding } from '@/components/founder-hub/SharedNoteLanding'
import { resolveFounderHubDesktopScheme } from '@/lib/founder-hub/desktop-scheme'
import { fetchFounderHubSharedNote, shareIdSchema } from '@/lib/founder-hub/shared-notes'

export const metadata: Metadata = {
  title: 'Shared Link · Founder Hub',
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
}

type SharedLinkPageProps = {
  params: Promise<{ linkId: string }>
  searchParams: Promise<{ scheme?: string | string[] }>
}

/** Short-link shared note landing route (`/t/[linkId]`) for Shots Founder Hub. */
export default async function SharedLinkPage({ params, searchParams }: SharedLinkPageProps) {
  const [{ linkId }, query] = await Promise.all([params, searchParams])
  const id = linkId.trim()
  if (!shareIdSchema.safeParse(id).success) {
    notFound()
  }
  const note = await fetchFounderHubSharedNote({ kind: 'link', identifier: id })

  return (
    <SharedNoteLanding
      desktopScheme={resolveFounderHubDesktopScheme(query.scheme)}
      identifier={id}
      kind="link"
      note={note}
    />
  )
}
