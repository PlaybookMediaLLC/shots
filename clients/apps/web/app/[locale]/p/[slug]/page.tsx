import type { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { connection } from 'next/server'
import { cache } from 'react'
import { ChannelIcon } from '@/components/drafts/channel-meta'
import { OutwardIcon } from '@/components/platform-shell/icons'
import { PublicSubscribeForm } from '@/components/public-profile/PublicSubscribeForm'
import { orNull, serviceBackend } from '@/lib/backend/sdk'
import { channelForPlatform, platformLabel } from '@/lib/content-drafts/serialize'
import { cn } from '@/lib/utils'

/** A profile address is 24 lowercase hexadecimal characters. */
const SLUG = /^[0-9a-f]{24}$/
const HEX_COLOR = /^#[0-9a-f]{6}$/i

const loadPublicProfile = cache((slug: string) => orNull(serviceBackend().getPublicProfile(slug)))

function isLightHex(hex: string): boolean {
  const r = Number.parseInt(hex.slice(1, 3), 16) / 255
  const g = Number.parseInt(hex.slice(3, 5), 16) / 255
  const b = Number.parseInt(hex.slice(5, 7), 16) / 255
  const luminance = 0.2126 * r + 0.7152 * g + 0.0722 * b
  return luminance > 0.62
}

/** Respect per-profile indexability opt-in; off remains noindex by default. */
export async function generateMetadata({
  params,
}: {
  params: Promise<{ slug: string }>
}): Promise<Metadata> {
  const { slug } = await params
  if (!SLUG.test(slug)) {
    return { robots: { follow: false, index: false }, title: 'Profile' }
  }
  const profile = await loadPublicProfile(slug)
  if (!profile) {
    return { robots: { follow: false, index: false }, title: 'Profile' }
  }
  return {
    description: profile.bio ?? `Public shipping profile and updates from ${profile.name}.`,
    robots: profile.indexable
      ? { follow: true, index: true }
      : { follow: false, index: false },
    title: `${profile.name} · Shots`,
  }
}

/**
 * A social set's public creator & release hub (RFC 024 + Phase 2.3).
 * Rendered on every request and never cached, so turning the profile off takes
 * it down on the next visit. Editorial changelog aesthetic with optional
 * email subscription capture.
 */
export default async function PublicProfilePage({
  params,
}: {
  params: Promise<{ slug: string }>
}) {
  await connection()
  const { slug } = await params
  if (!SLUG.test(slug)) notFound()
  const profile = await loadPublicProfile(slug)
  if (!profile) notFound()
  const recentPosts = profile.recentPosts ?? []
  const accentColor = HEX_COLOR.test(profile.color ?? '') ? profile.color : '#3b82f6'
  const monogramText = isLightHex(accentColor) ? 'text-neutral-950' : 'text-white'
  const initial = Array.from(profile.name.trim())[0]?.toUpperCase() ?? 'S'

  return (
    <div className="relative min-h-screen overflow-x-clip bg-background text-foreground">
      <div
        aria-hidden
        className="pointer-events-none absolute inset-x-0 top-0 h-72 opacity-15"
        style={{
          background: `radial-gradient(65% 95% at 50% 0%, ${accentColor}, transparent 70%)`,
        }}
      />

      <main className="relative mx-auto flex max-w-2xl flex-col gap-10 px-6 py-16 sm:py-24">
        <header className="flex min-w-0 flex-col gap-5">
          <div className="flex min-w-0 items-center gap-4">
            <span
              aria-hidden
              className={cn(
                'grid size-16 shrink-0 place-items-center rounded-2xl text-xl font-semibold shadow-sm ring-1 ring-black/10 dark:ring-white/15',
                monogramText
              )}
              style={{ backgroundColor: accentColor }}
            >
              {initial}
            </span>
            <div className="min-w-0 flex-1">
              <h1 className="text-2xl font-semibold tracking-tight text-foreground [overflow-wrap:anywhere] sm:text-3xl">
                {profile.name}
              </h1>
              {profile.websiteUrl ? (
                <a
                  className="mt-1 inline-flex max-w-full min-w-0 items-center gap-1 text-sm text-muted-foreground transition-colors hover:text-foreground"
                  href={profile.websiteUrl}
                  rel="noopener noreferrer"
                  target="_blank"
                >
                  <span className="truncate">{profile.websiteUrl.replace(/^https?:\/\//, '')}</span>
                  <OutwardIcon aria-hidden="true" className="size-3.5 shrink-0" />
                </a>
              ) : null}
            </div>
          </div>
          {profile.bio ? (
            <p className="max-w-xl text-base leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">
              {profile.bio}
            </p>
          ) : null}
        </header>

        {profile.emailCapture ? <PublicSubscribeForm name={profile.name} slug={slug} /> : null}

        {profile.accounts.length > 0 ? (
          <section className="flex flex-col gap-3">
            <h2 className="text-xs font-medium tracking-wide text-muted-foreground">
              Where to follow
            </h2>
            <ul className="grid gap-2.5 sm:grid-cols-2">
              {profile.accounts.map((account, index) => {
                const channel = channelForPlatform(account.platform)
                return (
                  <li
                    className="flex min-w-0 items-center gap-3 rounded-[14.4px] border border-border bg-card px-4 py-3 transition-colors hover:border-foreground/20"
                    key={`${account.platform}-${index}`}
                  >
                    {channel ? <ChannelIcon channel={channel} className="size-5 shrink-0" /> : null}
                    <div className="min-w-0">
                      <p className="truncate text-sm font-medium text-foreground">
                        {account.displayName ?? platformLabel(account.platform)}
                      </p>
                      {account.handle ? (
                        <p className="truncate text-xs text-muted-foreground">
                          @{account.handle.replace(/^@/, '')}
                        </p>
                      ) : null}
                    </div>
                  </li>
                )
              })}
            </ul>
          </section>
        ) : null}

        {recentPosts.length > 0 ? (
          <section className="flex flex-col gap-4">
            <h2 className="text-xs font-medium tracking-wide text-muted-foreground">
              Recent shipping updates
            </h2>
            <ul className="divide-y divide-border overflow-hidden rounded-[14.4px] border border-border bg-card">
              {recentPosts.map((post, idx) => {
                const channel = channelForPlatform(post.platform)
                return (
                  <li className="flex min-w-0 flex-col gap-2.5 p-5" key={`${post.platform}-${idx}`}>
                    <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
                      <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
                        {channel ? <ChannelIcon channel={channel} className="size-3.5" /> : null}
                        {platformLabel(post.platform)}
                      </span>
                      <time dateTime={post.publishedAt}>
                        {new Date(post.publishedAt).toLocaleDateString()}
                      </time>
                    </div>
                    <p className="whitespace-pre-wrap text-sm leading-relaxed text-foreground/90 [overflow-wrap:anywhere]">
                      {post.caption}
                    </p>
                    {post.url ? (
                      <div>
                        <a
                          className="inline-flex items-center gap-1 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
                          href={post.url}
                          rel="noopener noreferrer"
                          target="_blank"
                        >
                          View original post
                          <OutwardIcon aria-hidden="true" className="size-3 shrink-0" />
                        </a>
                      </div>
                    ) : null}
                  </li>
                )
              })}
            </ul>
          </section>
        ) : null}

        <footer className="border-t border-border pt-6 text-xs text-muted-foreground">
          Published with Shots.
        </footer>
      </main>
    </div>
  )
}
