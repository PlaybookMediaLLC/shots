import { FacebookLogoIcon } from '@phosphor-icons/react/dist/ssr/FacebookLogo'
import { GoogleLogoIcon } from '@phosphor-icons/react/dist/ssr/GoogleLogo'
import { PinterestLogoIcon } from '@phosphor-icons/react/dist/ssr/PinterestLogo'
import { TiktokLogoIcon } from '@phosphor-icons/react/dist/ssr/TiktokLogo'
import { YoutubeLogoIcon } from '@phosphor-icons/react/dist/ssr/YoutubeLogo'
import { InstagramLogoIcon as InstagramIcon } from '@phosphor-icons/react/dist/ssr/InstagramLogo'
import { LinkedinLogoIcon as Linkedin01Icon } from '@phosphor-icons/react/dist/ssr/LinkedinLogo'
import { MastodonLogoIcon as MastodonIcon } from '@phosphor-icons/react/dist/ssr/MastodonLogo'
import { XLogoIcon as NewTwitterIcon } from '@phosphor-icons/react/dist/ssr/XLogo'
import { ThreadsLogoIcon as ThreadsIcon } from '@phosphor-icons/react/dist/ssr/ThreadsLogo'
import type { ComponentType } from 'react'
import type { DraftChannel } from '@/lib/content-drafts/serialize'

function BlueskyIcon({ className }: { className?: string }) {
  return (
    <svg
      aria-hidden="true"
      className={className}
      fill="currentColor"
      viewBox="0 0 24 24"
    >
      <path d="M5.202 2.857C7.954 4.922 10.913 9.11 12 11.358c1.087-2.247 4.046-6.436 6.798-8.501C20.783 1.366 24 .213 24 3.883c0 .732-.42 6.156-.667 7.037-.856 3.061-3.978 3.842-6.755 3.37 4.854.826 6.089 3.562 3.422 6.299-5.065 5.196-7.28-1.304-7.847-2.97-.104-.305-.152-.448-.153-.327 0-.121-.05.022-.153.327-.568 1.666-2.782 8.166-7.847 2.97-2.667-2.737-1.432-5.473 3.422-6.3-2.777.473-5.899-.308-6.755-3.369C.42 10.04 0 4.615 0 3.883c0-3.67 3.217-2.517 5.202-1.026" />
    </svg>
  )
}

function DevtoIcon({ className }: { className?: string }) {
  return (
    <svg aria-hidden="true" className={className} fill="currentColor" viewBox="0 0 24 24">
      <path d="M7.42 10.05c-.18-.16-.46-.23-.84-.23H6v4.36h.58c.37 0 .65-.08.84-.23.2-.16.29-.44.29-.86v-2.18c0-.42-.1-.7-.29-.86zM22 4H2a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h20a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2zM8.93 13.9c0 1.07-.77 1.7-1.97 1.7H4.6V8.4h2.36c1.2 0 1.97.63 1.97 1.7v3.8zm4.83-4.14h-2.12v1.63h1.68v1.34h-1.68v1.51h2.12v1.36h-3.52V8.4h3.52v1.36zm4.64 5.84h-1.45l-1.95-7.2h1.45l1.22 5.08 1.24-5.08h1.45l-1.96 7.2z" />
    </svg>
  )
}

function HashnodeIcon({ className }: { className?: string }) {
  return (
    <svg aria-hidden="true" className={className} fill="currentColor" viewBox="0 0 24 24">
      <path d="M22.35 8.02l-6.37-6.37a5.63 5.63 0 0 0-7.96 0L1.65 8.02a5.63 5.63 0 0 0 0 7.96l6.37 6.37a5.63 5.63 0 0 0 7.96 0l6.37-6.37a5.63 5.63 0 0 0 0-7.96zM12 15.72a3.72 3.72 0 1 1 0-7.44 3.72 3.72 0 0 1 0 7.44z" />
    </svg>
  )
}

/** How each channel is named and drawn in the composer. */
export const CHANNEL_META: Record<
  DraftChannel,
  { icon: ComponentType<{ className?: string }>; label: string }
> = {
  bluesky: { icon: BlueskyIcon, label: 'Bluesky' },
  instagram: { icon: InstagramIcon, label: 'Instagram' },
  linkedin: { icon: Linkedin01Icon, label: 'LinkedIn' },
  mastodon: { icon: MastodonIcon, label: 'Mastodon' },
  threads: { icon: ThreadsIcon, label: 'Threads' },
  tiktok: { icon: TiktokLogoIcon, label: 'TikTok' },
  youtube: { icon: YoutubeLogoIcon, label: 'YouTube' },
  x: { icon: NewTwitterIcon, label: 'X' },
  facebook: { icon: FacebookLogoIcon, label: 'Facebook' },
  pinterest: { icon: PinterestLogoIcon, label: 'Pinterest' },
  gmb: { icon: GoogleLogoIcon, label: 'Google Business' },
  devto: { icon: DevtoIcon, label: 'Dev.to' },
  hashnode: { icon: HashnodeIcon, label: 'Hashnode' },
}

/** A channel's icon at the composer's small size. */
export function ChannelIcon({ channel, className }: { channel: DraftChannel; className?: string }) {
  const Icon = CHANNEL_META[channel].icon
  return <Icon aria-hidden className={className ?? 'size-3.5'} />
}
