import type { Metadata } from 'next'
import { notFound } from 'next/navigation'
import { connection } from 'next/server'
import { cache } from 'react'
import { ChannelIcon } from '@/components/drafts/channel-meta'
import { PublicSubscribeForm } from '@/components/public-profile/PublicSubscribeForm'
import { orNull, serviceBackend } from '@/lib/backend/sdk'
import { channelForPlatform } from '@/lib/content-drafts/serialize'

/** A profile address is 24 lowercase hexadecimal characters. */
const SLUG = /^[0-9a-f]{24}$/

const loadPublicProfile = cache((slug: string) => orNull(serviceBackend().getPublicProfile(slug)))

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
 * it down on the next visit. Shows only public identity, already-published
 * posts, optional website CTA, and optional email subscription capture.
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
  return (
    <main className="mx-auto flex min-h-screen max-w-2xl flex-col gap-8 bg-background px-6 py-16 text-foreground">
      <header className="grid gap-4">
        <div className="flex items-center gap-4">
          <span
            aria-hidden
            className="size-14 shrink-0 rounded-full"
            style={{ backgroundColor: profile.color }}
          />
          <div className="grid gap-1">
            <h1 className="text-2xl font-semibold tracking-tight">{profile.name}</h1>
            {profile.websiteUrl ? (
              <a
                className="text-sm text-primary underline-offset-4 hover:underline"
                href={profile.websiteUrl}
                rel="noopener noreferrer"
                target="_blank"
              >
                {profile.websiteUrl.replace(/^https?:\/\//, '')}
              </a>
            ) : null}
          </div>
        </div>
        {profile.bio ? (
          <p className="text-sm leading-relaxed text-muted-foreground">{profile.bio}</p>
        ) : null}
      </header>

      <section className="grid gap-3">
        <h2 className="text-xs font-medium uppercase tracking-wider text-muted-foreground">
          Connected Channels
        </h2>
        {profile.accounts.length === 0 ? (
          <p className="text-sm text-muted-foreground">No accounts to show.</p>
        ) : (
          <ul className="grid gap-2.5 sm:grid-cols-2">
            {profile.accounts.map((account, index) => {
              const channel = channelForPlatform(account.platform)
              return (
                <li
                  className="flex items-center gap-3 rounded-xl border border-border bg-card px-4 py-3"
                  key={`${account.platform}-${index}`}
                >
                  {channel ? <ChannelIcon channel={channel} className="size-5 shrink-0" /> : null}
                  <div className="min-w-0">
                    <p className="truncate text-sm font-medium">
                      {account.displayName ?? account.platform}
                    </p>
                    {account.handle ? (
                      <p className="truncate text-xs text-muted-foreground">@{account.handle}</p>
                    ) : null}
                  </div>
                </li>
              )
            })}
          </ul>
        )}
      </section>

      {profile.emailCapture ? <PublicSubscribeForm name={profile.name} slug={slug} /> : null}

      {recentPosts.length > 0 ? (
        <section className="grid gap-3">
          <h2 className="text-xs font-medium uppercase tracking-wider text-muted-foreground">
            Recent Published Updates
          </h2>
          <ul className="grid gap-3">
            {recentPosts.map((post, idx) => {
              const channel = channelForPlatform(post.platform)
              return (
                <li
                  className="grid gap-2 rounded-xl border border-border bg-card p-4"
                  key={`${post.platform}-${idx}`}
                >
                  <div className="flex items-center justify-between text-xs text-muted-foreground">
                    <span className="flex items-center gap-1.5 font-medium text-foreground">
                      {channel ? <ChannelIcon channel={channel} className="size-3.5" /> : null}
                      {post.platform}
                    </span>
                    <time dateTime={post.publishedAt}>
                      {new Date(post.publishedAt).toLocaleDateString()}
                    </time>
                  </div>
                  <p className="whitespace-pre-wrap text-sm leading-relaxed text-foreground/90">
                    {post.caption}
                  </p>
                  {post.url ? (
                    <a
                      className="text-xs font-medium text-primary underline-offset-4 hover:underline"
                      href={post.url}
                      rel="noopener noreferrer"
                      target="_blank"
                    >
                      View original post →
                    </a>
                  ) : null}
                </li>
              )
            })}
          </ul>
        </section>
      ) : null}

      <p className="text-xs text-muted-foreground">Published with Shots.</p>
    </main>
  )
}
