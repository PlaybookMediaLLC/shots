import type { Metadata } from 'next'
import { redirect } from 'next/navigation'
import { getLocalizedPath } from '@/lib/auth/page-access'

export const metadata: Metadata = {
  title: 'Team Invite · Founder Hub',
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
}

type TeamInvitePageProps = {
  params: Promise<{ locale: string; invitationId: string }>
}

/**
 * Legacy team invitation route (`/team/invite/[invitationId]`) migrated from
 * `founder-hub/apps/web`. Redirects to Shots workspace members without forwarding
 * the opaque invitation identifier in query parameters.
 */
export default async function FounderHubTeamInvitePage({ params }: TeamInvitePageProps) {
  const { locale } = await params
  redirect(getLocalizedPath(locale, '/settings/members'))
}
