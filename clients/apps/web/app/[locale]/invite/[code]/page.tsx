import type { Metadata } from 'next'
import { headers } from 'next/headers'
import { redirect } from 'next/navigation'
import { Link } from '@/i18n/navigation'
import { Button } from '@/components/ui/button'
import { getLocalizedPath, getPageAccess } from '@/lib/auth/page-access'

export const metadata: Metadata = {
  title: 'Referral Invite · Founder Hub',
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
}

const REFERRAL_CODE_PATTERN = /^[a-f0-9]{24}$/

type ReferralInvitePageProps = {
  params: Promise<{ locale: string; code: string }>
}

/**
 * Referral invite route (`/invite/[code]`) migrated from `founder-hub/apps/web`.
 * Validates the 24-hex referral code, preserves it across sign-in when unauthenticated,
 * and forwards signed-in visitors into Shots Founder Hub referrals.
 */
export default async function FounderHubReferralInvitePage({ params }: ReferralInvitePageProps) {
  const [{ locale, code }, requestHeaders] = await Promise.all([params, headers()])
  const normalized = code.trim().toLowerCase()

  if (REFERRAL_CODE_PATTERN.test(normalized)) {
    const targetPath = `/hub/referrals?code=${encodeURIComponent(normalized)}`
    const access = await getPageAccess(requestHeaders)
    if (!access) {
      redirect(
        getLocalizedPath(locale, `/sign-in?callbackURL=${encodeURIComponent(targetPath)}`)
      )
    }
    redirect(getLocalizedPath(locale, targetPath))
  }

  return (
    <main className="flex min-h-screen flex-col items-center justify-center bg-[#090909] px-6 py-16 text-white">
      <div className="w-full max-w-lg rounded-2xl border border-white/10 bg-[#111113] p-8 shadow-lg">
        <p className="font-mono text-xs uppercase tracking-[0.12em] text-neutral-400">
          Shots Founder Hub
        </p>
        <h1 className="mt-3 text-2xl font-semibold tracking-tight text-white">
          Invitation unavailable
        </h1>
        <p className="mt-2.5 text-sm leading-relaxed text-neutral-400">
          This referral invite link is invalid or has expired. Ask the person who invited you for a
          fresh link, or explore Shots Founder Hub directly.
        </p>
        <div className="mt-6 flex flex-wrap items-center gap-3">
          <Button asChild>
            <Link href="/founder-hub">Explore Founder Hub</Link>
          </Button>
          <Button asChild variant="outline">
            <Link href="/sign-in">Sign in to Shots</Link>
          </Button>
        </div>
      </div>
    </main>
  )
}
