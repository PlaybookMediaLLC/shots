import Link from 'next/link'
import { Button } from '@/components/ui/button'
import { resolveFounderHubDesktopScheme } from '@/lib/founder-hub/desktop-scheme'
import { shareIdSchema, type ResolvedSharedNote } from '@/lib/founder-hub/shared-notes'

interface SharedNoteLandingProps {
  kind: 'invite' | 'link' | 'public' | 'share'
  identifier: string
  desktopScheme?: string
  note?: ResolvedSharedNote | null
}

/**
 * Branded landing, public shared-note reader, and desktop deep-link handoff for
 * shared Shots Founder Hub notes (`/share/*` and `/t/*`).
 */
export function SharedNoteLanding({
  desktopScheme = 'anarlog',
  identifier,
  kind,
  note,
}: SharedNoteLandingProps) {
  const safeScheme = resolveFounderHubDesktopScheme(desktopScheme)
  // Desktop `deeplink2` strictly requires a valid UUID `share_id` for `share/open?mode=account`.
  const resolvedShareId =
    note?.shareId && shareIdSchema.safeParse(note.shareId).success
      ? note.shareId
      : kind === 'share' && shareIdSchema.safeParse(identifier).success
        ? identifier
        : null
  const desktopHref = resolvedShareId
    ? `${safeScheme}://share/open?${new URLSearchParams({
        mode: 'account',
        share_id: resolvedShareId,
      }).toString()}`
    : null

  const heading =
    note?.title ??
    (kind === 'invite'
      ? 'You were invited to a shared meeting note'
      : kind === 'public'
        ? 'Shared meeting note'
        : 'Open shared note in Shots Founder Hub')

  const formattedDate = note?.publishedAt
    ? (() => {
        const parsed = new Date(note.publishedAt)
        return Number.isNaN(parsed.getTime())
          ? null
          : parsed.toLocaleDateString('en-US', {
              month: 'short',
              day: 'numeric',
              year: 'numeric',
            })
      })()
    : null

  return (
    <main className="flex min-h-screen flex-col items-center justify-center bg-[#090909] px-6 py-16 text-white">
      <div
        className={`w-full rounded-2xl border border-white/10 bg-[#111113] p-8 shadow-lg ${
          note && note.blocks.length > 0 ? 'max-w-3xl' : 'max-w-lg'
        }`}
      >
        <p className="font-mono text-xs uppercase tracking-[0.12em] text-neutral-400">
          Shots Founder Hub
        </p>
        <h1 className="mt-3 text-2xl font-semibold tracking-tight text-white">{heading}</h1>

        {formattedDate || (note?.participants && note.participants.length > 0) ? (
          <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-neutral-400">
            {formattedDate ? <span>{formattedDate}</span> : null}
            {note?.participants && note.participants.length > 0 ? (
              <span>{note.participants.join(', ')}</span>
            ) : null}
          </div>
        ) : null}

        {note?.summary ? (
          <p className="mt-3 text-sm leading-relaxed text-neutral-300">{note.summary}</p>
        ) : null}

        {note && note.blocks.length > 0 ? (
          <article className="mt-6 space-y-3 border-t border-white/10 pt-6 text-sm leading-relaxed text-neutral-200">
            {note.blocks.map((block, index) => {
              if (block.kind === 'heading') {
                return (
                  <h2
                    key={`${block.kind}-${index}`}
                    className="pt-2 text-base font-semibold text-white"
                  >
                    {block.text}
                  </h2>
                )
              }
              if (block.kind === 'listItem') {
                return (
                  <p key={`${block.kind}-${index}`} className="pl-4 text-neutral-300">
                    • {block.text}
                  </p>
                )
              }
              if (block.kind === 'blockquote') {
                return (
                  <blockquote
                    key={`${block.kind}-${index}`}
                    className="border-l-2 border-white/20 pl-4 italic text-neutral-300"
                  >
                    {block.text}
                  </blockquote>
                )
              }
              if (block.kind === 'codeBlock') {
                return (
                  <pre
                    key={`${block.kind}-${index}`}
                    className="overflow-x-auto rounded-lg border border-white/10 bg-black/50 p-3 font-mono text-xs text-neutral-200"
                  >
                    <code>{block.text}</code>
                  </pre>
                )
              }
              return (
                <p key={`${block.kind}-${index}`} className="text-neutral-300">
                  {block.text}
                </p>
              )
            })}
          </article>
        ) : (
          <p className="mt-2.5 text-sm leading-relaxed text-neutral-400">
            Shared notes stay end-to-end protected with your Shots workspace access. Open this link
            in Shots Founder Hub on desktop to read, comment, or send takeaways straight into Shots.
          </p>
        )}

        <div className="mt-6 flex flex-wrap items-center gap-3">
          {desktopHref ? (
            <Button asChild>
              <a href={desktopHref}>Open in Shots Founder Hub</a>
            </Button>
          ) : null}
          <Button asChild variant={desktopHref ? 'outline' : 'default'}>
            <Link href="/founder-hub">Download Founder Hub</Link>
          </Button>
        </div>
        <p className="mt-6 border-t border-white/10 pt-4 text-xs text-neutral-500">
          Need to manage your workspace or sign in first?{' '}
          <Link
            className="text-neutral-300 underline underline-offset-4 hover:text-white"
            href="/home"
          >
            Open Shots workspace
          </Link>
        </p>
      </div>
    </main>
  )
}
