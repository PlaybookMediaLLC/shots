'use client'

import * as React from 'react'
import { PreviewLinkCard } from './preview-link-card'
import { LinkPreviewCard, NO_LINK_CARDS } from './link-cards'
import {
  Avatar as AccountAvatar,
  AvatarFallback,
  AvatarImage,
} from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { CHANNEL_META, ChannelIcon } from '@/components/drafts/channel-meta'
import { assetContentUrl } from '@/lib/editor/services'
import type { DraftWire } from '@/lib/content-drafts/client'
import type { SerializedMedia } from '@/lib/content-drafts/serialize'
import { CAPABILITIES } from '@/lib/write/capabilities'
import { countingNote } from '@/lib/write/caption-counting'
import { previewLineLimit, previewScale, xCollapsedText } from '@/lib/write/preview-layout'
import type { DraftChannel, DraftTarget } from '@/lib/write/document'
import { DestinationSummary } from '../destination-summary'
import { publicationGuidance, type Publication } from '@/lib/write/publication'
import { cn } from '@/lib/utils'
import type { ComposerAccount } from './platforms'
import { PdfCarousel } from './pdf-carousel'
import { XLinksPreviewNotice } from './x-links-notice'

type PreviewTarget = DraftTarget & { preview?: DraftWire['targetPreview'] }

const DescribeMediaContext = React.createContext<((media: SerializedMedia) => void) | undefined>(
  undefined
)

/** Devices the mobile preview lays out for, at their CSS viewport sizes. */
const DEVICES = [
  { height: 667, label: 'iPhone SE', width: 375 },
  { height: 852, label: 'iPhone 16', width: 393 },
  { height: 874, label: 'iPhone 17 / Pro', width: 402 },
  { height: 912, label: 'iPhone Air', width: 420 },
  { height: 956, label: 'iPhone 17 Pro Max', width: 440 },
  { height: 780, label: 'Samsung Galaxy S25', width: 360 },
  { height: 915, label: 'Google Pixel 10', width: 412 },
] as const

/** One destination's preview: its account and its publication. */
export type PreviewItem = { account: ComposerAccount; publication: Publication }

/** What a preview shows of an account. Write passes its whole account; a bulk batch passes its own. */
export type PreviewAccount = Pick<ComposerAccount, 'channel' | 'id'> & {
  health?: ComposerAccount['health']
  avatarUrl?: string | null
  displayName?: string | null
  handle?: string | null
}

/** One destination as the preview draws it: who it goes out as, and what it sends. */
export type PreviewCard = { account: PreviewAccount; publication: Publication }

/**
 * The platform and device a person picked. The composer keeps it: switching
 * between the side panel and the sheet remounts the panel, which reset it.
 */
export type PreviewSelection = {
  /** Null follows the composer's active channel. */
  channel: DraftChannel | null
  device: 'desktop' | (typeof DEVICES)[number]['label']
}

/**
 * The realistic preview (RFC 025): each destination laid out as its
 * platform shows it, from the same publication the schedule sends, on a
 * desktop column or a chosen phone. It shows no engagement numbers: nothing
 * here is published, and the banner says so. It never publishes.
 */
export function PreviewPanel({
  items,
  target,
  onDescribe,
  onBack,
  onSelect,
  initialChannel,
  selection,
}: {
  initialChannel?: DraftChannel
  onDescribe?: (media: SerializedMedia) => void
  onBack?: () => void
  onSelect: (selection: PreviewSelection) => void
  items: PreviewCard[]
  selection: PreviewSelection
  target: PreviewTarget | null
}) {
  const channel = selection.channel ?? initialChannel ?? items[0]?.account.channel ?? null
  const item = items.find((entry) => entry.account.channel === channel) ?? items[0]
  const size = DEVICES.find((entry) => entry.label === selection.device)
  if (!item) {
    return <p className="p-4 text-sm text-muted-foreground">Turn on a platform to preview it.</p>
  }
  const problems =
    item.account.health && item.account.health !== 'connected'
      ? ['Reconnect this account first.']
      : publicationGuidance(item.account.channel, item.publication)
  return (
    <div className="flex flex-col">
      <div className="flex flex-col gap-3 p-4" data-testid="preview-panel">
        <p className="rounded-md border border-dashed border-input px-2 py-1 text-center text-[11px] text-muted-foreground">
          {item.account.id === 'preview' ? (
            <strong role="alert">
              Sample only · No accounts selected. Choose an account to schedule.
            </strong>
          ) : (
            <>
              Preview · {CHANNEL_META[item.account.channel].label} · {item.account.displayName}
              {item.account.handle ? ` @${item.account.handle.replace(/^@/, '')}` : ''} ·{' '}
              {items.length} selected
            </>
          )}
        </p>
        {item.account.id !== 'preview' && items.length > 1 ? (
          <DestinationSummary
            accounts={items.map(({ account }) => ({
              ...account,
              handle: account.handle ?? null,
              displayName: account.displayName ?? null,
            }))}
          />
        ) : null}
        {onBack ? (
          <Button size="sm" variant="outline" onClick={onBack}>
            Back to editor
          </Button>
        ) : null}
        <PreviewToolbar
          accounts={items.map((entry) => entry.account)}
          active={item.account.channel}
          onSelect={onSelect}
          selection={selection}
        />
        <DescribeMediaContext.Provider value={onDescribe}>
          <ScaledPreview width={size?.width ?? 600} height={size?.height}>
            <div data-testid={`preview-${item.account.channel}`} key={item.account.id}>
              <PlatformPost item={item} target={target} />
            </div>
          </ScaledPreview>
        </DescribeMediaContext.Provider>
        <p className="text-[11px] text-muted-foreground">
          Cutoffs vary by app and device.
        </p>
        <PreviewLengths item={item} />
        {problems.length > 0 ? (
          <ul className="grid gap-0.5" role="alert">
            {problems.map((problem) => (
              <li className="text-xs text-red-700 dark:text-red-300" key={problem}>
                {problem}
              </li>
            ))}
          </ul>
        ) : null}
        {item.publication.serialized.degradations.map((degradation) => (
          <p className="text-xs text-amber-700 dark:text-amber-300" key={degradation.kind}>
            {degradation.message}
          </p>
        ))}
      </div>
      {item.account.channel === 'x' ? (
        <div className="px-4 pb-4 empty:hidden">
          <XLinksPreviewNotice
            captions={item.publication.serialized.posts.map((post) => post.caption)}
          />
        </div>
      ) : null}
    </div>
  )
}

/** The platform chips and the device menu above a preview. */
export function PreviewToolbar({
  accounts,
  active,
  onSelect,
  selection,
}: {
  /** One chip each, in order. */
  accounts: readonly PreviewAccount[]
  active: DraftChannel
  onSelect: (selection: PreviewSelection) => void
  selection: PreviewSelection
}) {
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {accounts.map((account) => (
        <Button
          aria-pressed={account.channel === active}
          className={cn(
            'flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs',
            account.channel === active
              ? 'border-foreground/40 text-foreground'
              : 'border-border text-muted-foreground'
          )}
          key={account.id}
          onClick={() => onSelect({ ...selection, channel: account.channel })}
          size={null}
          type="button"
          variant="custom"
        >
          <ChannelIcon channel={account.channel} />
          {CHANNEL_META[account.channel].label}
        </Button>
      ))}
      <Select
        onValueChange={(value) =>
          onSelect({ ...selection, device: value as PreviewSelection['device'] })
        }
        value={selection.device}
      >
        <SelectTrigger aria-label="Preview device" className="ml-auto h-7 w-auto text-xs">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="desktop">Desktop</SelectItem>
          {DEVICES.map((entry) => (
            <SelectItem key={entry.label} value={entry.label}>
              {entry.label} · {entry.width}×{entry.height}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

/** One post as its platform draws it. Memoized: a feed draws many, and its page renders often. */
const PlatformPost = React.memo(function PlatformPost({
  item,
  target,
}: {
  item: PreviewCard
  target: PreviewTarget | null
}) {
  if (item.publication.target.options?.articleTitle) return <ArticlePreview item={item} />
  if (item.account.channel === 'linkedin') return <LinkedInPost item={item} target={target} />
  if (item.account.channel === 'tiktok') return <TikTokPost item={item} />
  return <ThreadPreview item={item} target={target} />
})

/**
 * Draws its children once they come into view, and keeps them: a feed of a
 * hundred posts loads only the media, documents and link cards someone sees.
 */
// ponytail: posts stay drawn once seen; unmount far-off posts if a long scroll through video posts grows memory.
function WhenSeen({ children }: { children: React.ReactNode }) {
  const box = React.useRef<HTMLDivElement>(null)
  const [seen, setSeen] = React.useState(false)
  React.useEffect(() => {
    const node = box.current
    if (!node || seen) return
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) setSeen(true)
    })
    observer.observe(node)
    return () => observer.disconnect()
  }, [seen])
  return (
    <div ref={box} className={seen ? undefined : 'h-32 rounded-2xl border border-border bg-muted/40'}>
      {seen ? children : null}
    </div>
  )
}

/**
 * Several posts on one platform, one after another as its feed shows them,
 * each in a desktop column or a chosen phone. Above each post, at full size
 * whatever the scale, a line says when it goes out, and its button opens
 * that post on its own.
 */
export function PreviewFeed({
  device,
  onOpen,
  posts,
}: {
  device: PreviewSelection['device']
  onOpen: (key: string) => void
  posts: readonly { card: PreviewCard; key: string; label: string; name: string }[]
}) {
  const size = DEVICES.find((entry) => entry.label === device)
  return (
    <ol aria-label="Feed preview" className="grid gap-4">
      {posts.map(({ card, key, label, name }) => (
        // Keyed by account too: another platform draws the post afresh, as PreviewPanel does.
        <li className="grid gap-1.5" data-testid="feed-post" key={`${key}:${card.account.id}`}>
          <div className="flex items-center justify-between gap-2 text-label text-muted-foreground">
            <span>{label}</span>
            <Button
              className="h-auto p-0 text-label"
              onClick={() => onOpen(key)}
              size={null}
              type="button"
              variant="link"
            >
              {name}
            </Button>
          </div>
          <WhenSeen>
            <ScaledPreview width={size?.width ?? 600} height={size?.height}>
              <PlatformPost item={card} target={null} />
            </ScaledPreview>
          </WhenSeen>
        </li>
      ))}
    </ol>
  )
}

/**
 * Each post's length beside the preview, counted as the platform counts it
 * (a link weighs 23 on X, an emoji two, a line break one). Writing to an
 * exact length is otherwise impossible to check inside the app, and an
 * account whose platform raised its limit also sees the standard count,
 * because that is the length everyone else is held to.
 */
function PreviewLengths({ item }: { item: PreviewCard }) {
  const { channel } = item.account
  const { limit, posts } = item.publication.serialized
  const standard = CAPABILITIES[channel].captionLimit
  if (posts.length === 0) return null
  return (
    <ul
      className="grid gap-0.5 text-[11px] tabular-nums"
      data-testid="preview-lengths"
      title={countingNote(channel)}
    >
      {posts.map((post, index) => {
        const over = post.length > limit
        const overStandard = limit > standard && post.length > standard
        return (
          <li
            className={cn(
              'flex items-center gap-1.5',
              over
                ? 'text-red-700 dark:text-red-300'
                : overStandard
                  ? 'text-amber-700 dark:text-amber-300'
                  : 'text-muted-foreground'
            )}
            data-testid={`preview-length-${index + 1}`}
            key={index}
          >
            <span>
              {posts.length > 1 ? `#${index + 1} · ` : ''}
              {post.length} / {limit}
            </span>
            {limit > standard ? <span>({standard} for a standard account)</span> : null}
            {over ? <span>over the limit</span> : null}
          </li>
        )
      })}
    </ul>
  )
}

/** An account's avatar, or a face of its own when it has none or it fails to load. */
function Avatar({ account, size = 'size-10' }: { account: PreviewAccount; size?: string }) {
  return (
    <AccountAvatar aria-hidden className={cn(size, 'bg-foreground/5')}>
      {account.avatarUrl ? (
        <AvatarImage alt="" className="object-cover" src={account.avatarUrl} />
      ) : null}
      <AvatarFallback name={account.displayName ?? account.handle ?? '?'} />
    </AccountAvatar>
  )
}

/** Scale an intrinsic feed column inside the available panel, with its own scrolling. */
function ScaledPreview({
  width,
  height,
  children,
}: {
  width: number
  height?: number
  children: React.ReactNode
}) {
  const container = React.useRef<HTMLDivElement>(null)
  const content = React.useRef<HTMLDivElement>(null)
  const [geometry, setGeometry] = React.useState({ available: width, height: 0 })
  React.useLayoutEffect(() => {
    const measure = () =>
      setGeometry({
        available: container.current?.clientWidth ?? width,
        height: content.current?.scrollHeight ?? 0,
      })
    const observer = new ResizeObserver(measure)
    if (container.current) observer.observe(container.current)
    if (content.current) observer.observe(content.current)
    measure()
    return () => observer.disconnect()
  }, [width])
  const scale = previewScale(geometry.available, width)
  return (
    <div
      ref={container}
      className="w-full min-w-0 overflow-x-hidden overflow-y-auto rounded-2xl border border-border bg-card"
      style={{ maxHeight: height ? Math.min(height * scale, 720) : '70vh' }}
      data-testid="preview-scroll"
    >
      <div style={{ height: geometry.height * scale, position: 'relative' }}>
        <div
          ref={content}
          style={{ width, transform: `scale(${scale})`, transformOrigin: 'top left' }}
          data-testid="preview-device-content"
        >
          {children}
        </div>
      </div>
    </div>
  )
}

/** Browser line layout provides wrapping; long X posts also use weighted entity counting. */
function Truncated({ channel, text }: { channel: DraftChannel; text: string }) {
  const [open, setOpen] = React.useState(false)
  const [overflow, setOverflow] = React.useState(false)
  const paragraph = React.useRef<HTMLParagraphElement>(null)
  const id = React.useId()
  const lines = previewLineLimit(channel, text)
  const collapsed = channel === 'x' ? xCollapsedText(text) : text
  React.useLayoutEffect(() => {
    const node = paragraph.current
    if (!node || !lines || open) return
    const measure = () =>
      setOverflow(node.scrollHeight > parseFloat(getComputedStyle(node).lineHeight) * lines + 1)
    const observer = new ResizeObserver(measure)
    observer.observe(node)
    measure()
    return () => observer.disconnect()
  }, [text, lines, open])
  const long = collapsed !== text || overflow
  return (
    <div>
      <p
        ref={paragraph}
        id={id}
        className="whitespace-pre-wrap break-words text-[15px] leading-[20px] text-foreground"
        style={
          !open && lines
            ? {
                display: '-webkit-box',
                WebkitBoxOrient: 'vertical',
                WebkitLineClamp: lines,
                overflow: 'hidden',
                overflowWrap: 'anywhere',
              }
            : { overflowWrap: 'anywhere' }
        }
      >
        <Mentions channel={channel} text={open ? text : collapsed} />
      </p>
      {long ? (
        <Button
          aria-controls={id}
          aria-expanded={open}
          className="text-[15px] text-sky-700 dark:text-sky-400 hover:underline"
          onClick={() => setOpen(!open)}
          size={null}
          type="button"
          variant="custom"
        >
          {open ? 'Show less' : channel === 'linkedin' ? '…more' : 'Show more'}
        </Button>
      ) : null}
    </div>
  )
}

/** Mentions and links drawn in the platform's link colour; LinkedIn annotations by their name. */
function Mentions({ channel, text }: { channel: DraftChannel; text: string }) {
  const parts = text.split(
    /(@\[(?:\\.|[^\]\\])+\]\(urn:li:(?:organization:[0-9]{1,30}|person:[A-Za-z0-9_-]{1,100})\)|@[A-Za-z0-9_]{1,30}|https?:\/\/\S+)/g
  )
  return (
    <>
      {parts.map((part, index) => {
        const annotation = /^@\[((?:\\.|[^\]\\])+)\]/.exec(part)
        if (annotation)
          return (
            <span className="font-medium text-sky-700 dark:text-sky-400" key={index}>
              {annotation[1].replace(/\\([\\|{}@[\]()<>#*_~])/g, '$1')}
            </span>
          )
        if (/^@|^https?:/.test(part))
          return (
            <span
              className={
                channel === 'linkedin'
                  ? 'text-sky-700 dark:text-sky-400'
                  : 'text-sky-700 dark:text-sky-400'
              }
              key={index}
            >
              {part}
            </span>
          )
        return <React.Fragment key={index}>{part}</React.Fragment>
      })}
    </>
  )
}

/** Render every normalized attachment in publication order, including its real description. */
function Media({ media, x = false }: { media: SerializedMedia[]; x?: boolean }) {
  const drag = React.useRef<{ start: number; left: number; scale: number } | null>(null)
  const carousel = x && media.length > 2
  const onDescribe = React.useContext(DescribeMediaContext)
  if (media.length === 0) return null
  return (
    <div
      className={cn(
        'mt-2 gap-0.5 rounded-2xl border border-border',
        carousel
          ? 'flex cursor-grab snap-x snap-proximity overflow-x-auto overscroll-x-contain focus-visible:ring-2 focus-visible:ring-ring active:cursor-grabbing'
          : cn('grid overflow-hidden', media.length > 1 && 'grid-cols-2')
      )}
      role={carousel ? 'region' : undefined}
      aria-label={carousel ? `Post media, ${media.length} attachments` : undefined}
      aria-roledescription={carousel ? 'carousel' : undefined}
      tabIndex={carousel ? 0 : undefined}
      onPointerDown={(event) => {
        if (!carousel || event.pointerType !== 'mouse' || event.button !== 0) return
        if ((event.target as Element).closest('button, video, a, summary')) return
        const row = event.currentTarget
        drag.current = {
          start: event.clientX,
          left: row.scrollLeft,
          scale: row.getBoundingClientRect().width / row.offsetWidth || 1,
        }
        row.setPointerCapture(event.pointerId)
      }}
      onPointerMove={(event) => {
        const origin = drag.current
        if (!origin || !event.currentTarget.hasPointerCapture(event.pointerId)) return
        event.currentTarget.scrollLeft = origin.left - (event.clientX - origin.start) / origin.scale
      }}
      onLostPointerCapture={() => { drag.current = null }}
      onKeyDown={(event) => {
        if (!carousel || event.target !== event.currentTarget) return
        const row = event.currentTarget
        const step = (row.firstElementChild as HTMLElement).offsetWidth + 2
        if (event.key === 'ArrowRight' || event.key === 'ArrowLeft') {
          event.preventDefault()
          row.scrollBy({ left: event.key === 'ArrowRight' ? step : -step })
        }
      }}
    >
      {media.map((item, index) => (
        <figure
          className={cn('relative m-0 min-w-0', carousel && 'w-[82%] shrink-0 snap-start select-none')}
          key={`${item.id}-${index}`}
        >
          {item.kind === 'video' ? (
            <video
              aria-label={item.alt || 'Attached video'}
              className="aspect-video w-full bg-foreground/5 object-contain"
              controls
              preload={carousel ? "none" : "metadata"}
              src={assetContentUrl(item.assetId)}
            />
          ) : (
            <img
              alt={item.alt}
              draggable={false}
              loading={carousel ? "lazy" : "eager"}
              className="aspect-video w-full bg-foreground/5 object-cover"
              src={assetContentUrl(item.assetId)}
            />
          )}
          {item.kind !== 'video' && onDescribe ? (
            <Button
              aria-label={item.alt ? 'Edit image description' : 'Add image description'}
              className="bg-black/80 px-2 text-xs"
              size="sm"
              onClick={() => onDescribe(item)}
            >
              {item.alt ? 'Edit ALT' : '+ALT'}
            </Button>
          ) : null}
          {item.photoTags.length ? (
            <p className="text-xs">Tagged: {item.photoTags.map((tag) => tag.label).join(', ')}</p>
          ) : null}
          {item.alt ? (
            <Disclosure className="bg-black/80 px-2 text-xs text-neutral-100">
              <DisclosureTrigger>ALT</DisclosureTrigger>
              <DisclosureContent>
                <p>{item.alt}</p>
              </DisclosureContent>
            </Disclosure>
          ) : null}
          {item.processingStatus !== 'ready' ? (
            <figcaption role="status">
              {item.processingStatus === 'failed' ? 'Processing failed' : 'Processing…'}
            </figcaption>
          ) : null}
        </figure>
      ))}
    </div>
  )
}

/** A poll as the platform draws it before anyone votes: options, no counts. */
function Poll({
  channel,
  poll,
  question,
}: {
  channel: DraftChannel
  poll: NonNullable<Publication['target']['poll']>
  question?: string
}) {
  return (
    <div
      className="mt-2 grid gap-1.5 rounded-xl border border-border p-3"
      data-testid={`preview-poll-${channel}`}
    >
      {question ? <p className="text-ui-lg font-medium text-foreground">{question}</p> : null}
      {poll.options.map((option, index) => (
        <span
          className="rounded-full border border-sky-400/50 px-3 py-1 text-center text-sm text-sky-700 dark:text-sky-300"
          key={index}
        >
          {option || `Option ${index + 1}`}
        </span>
      ))}
      <p className="text-[11px] text-muted-foreground">
        {channel === 'threads' && poll.durationMinutes === 0
          ? 'Duration set by the platform'
          : poll.durationMinutes >= 1_440
            ? `${poll.durationMinutes / 1_440} day${poll.durationMinutes === 1_440 ? '' : 's'} left`
            : `${poll.durationMinutes} minutes left`}
      </p>
    </div>
  )
}

/** The post a reply answers or a quote embeds, as a card. */
function TargetCard({ target }: { target: PreviewTarget }) {
  const preview = target.platform === 'x' && target.preview?.remoteId === target.remoteId
    ? target.preview : undefined
  const text = preview?.text ?? target.text
  const media: SerializedMedia[] = (preview?.media ?? []).map(({ assetId, alt, mediaType }) => ({
    assetId,
    alt,
    id: assetId,
    kind: mediaType.startsWith('video/') ? 'video' : mediaType === 'image/gif' ? 'gif' : 'image',
    mimeType: mediaType,
    photoTags: [],
    processingStatus: 'ready',
  }))
  return (
    <div
      className="mt-2 rounded-xl border border-border p-3 text-sm text-foreground"
      data-testid="preview-target"
    >
      <p className="truncate text-[11px] text-muted-foreground">
        {target.kind === 'reply' ? 'Replying to ' : null}
        {target.author || target.url || target.remoteId}
      </p>
      {text ? <p className="mt-1 line-clamp-3 whitespace-pre-wrap break-words">{text}</p> : null}
      {!text && media.length === 0 && target.kind === 'quote' ? (
        <p className="mt-1 text-muted-foreground">Quoted post</p>
      ) : null}
      <DescribeMediaContext.Provider value={undefined}>
        <Media media={media} x />
      </DescribeMediaContext.Provider>
    </div>
  )
}

/** An X (or other thread platform) thread: one post under the other, joined by a line. */
function ThreadPreview({ item, target }: { item: PreviewCard; target: PreviewTarget | null }) {
  const { account, publication } = item
  const channel = account.channel
  const posts = publication.serialized.posts
  return (
    <div className={cn('p-3', channel === 'threads' && 'bg-muted/40')} data-platform={channel}>
      {target?.kind === 'reply' ? (
        <div className="mb-2">
          <TargetCard target={target} />
        </div>
      ) : null}
      {(posts.length > 0
        ? posts
        : [{ assetIds: [], media: [], caption: '', group: 0, images: 0, length: 0, videos: 0 }]
      ).map((post, index, list) => {
        const settings = publication.settings[index] ?? {}
        return (
          <article className="relative flex gap-3 pb-4" key={index}>
            {index < list.length - 1 ? (
              <span aria-hidden className="absolute top-12 bottom-0 left-5 w-px bg-foreground/15" />
            ) : null}
            <Avatar account={account} />
            <div className="min-w-0 flex-1">
              <p className="truncate text-sm">
                <span className="font-semibold text-foreground">
                  {account.displayName ?? account.handle ?? CHANNEL_META[channel].label}
                </span>
                {account.handle ? (
                  <span className="ml-1 text-muted-foreground">@{account.handle}</span>
                ) : null}
                <span className="ml-1 text-muted-foreground">· now</span>
              </p>
              <Truncated channel={channel} text={post.caption} />
              {post.media.length === 0 &&
              !settings.poll &&
              target?.kind !== 'quote' &&
              !NO_LINK_CARDS.includes(channel) &&
              channel !== 'bluesky' ? (
                <PreviewLinkCard text={post.caption} />
              ) : null}
              <Media media={post.media} x={channel === 'x'} />
              {settings.poll ? <Poll channel={channel} poll={settings.poll} /> : null}
              {(
                index === 0
                  ? publication.target.options?.linkPreview
                  : publication.target.replies?.[index - 1]?.options?.linkPreview
              ) ? (
                <LinkPreviewCard
                  card={
                    (index === 0
                      ? publication.target.options?.linkPreview
                      : publication.target.replies?.[index - 1]?.options?.linkPreview)!
                  }
                />
              ) : null}
              {index === 0 && target?.kind === 'quote' ? <TargetCard target={target} /> : null}
              {settings.quoteFirstPost ? (
                <div className="mt-2 rounded-xl border border-dashed border-input p-2 text-xs text-muted-foreground">
                  Quotes the first post once it is live
                  {posts[0] ? (
                    <>
                      <p className="mt-1 line-clamp-3 text-foreground">{posts[0].caption}</p>
                      <DescribeMediaContext.Provider value={undefined}>
                        <Media media={posts[0].media} x={channel === 'x'} />
                      </DescribeMediaContext.Provider>
                    </>
                  ) : null}
                </div>
              ) : null}
              {settings.disclosures?.madeWithAi || settings.disclosures?.paidPartnership ? (
                <p className="mt-1 text-[11px] text-muted-foreground">
                  {[
                    settings.disclosures.paidPartnership ? 'Paid partnership' : '',
                    settings.disclosures.madeWithAi ? 'Made with AI' : '',
                  ]
                    .filter(Boolean)
                    .join(' · ')}
                </p>
              ) : null}
              {settings.replySettings && settings.replySettings !== 'everyone' ? (
                <p className="mt-1 text-[11px] text-sky-700 dark:text-sky-400">
                  Some accounts can’t reply
                </p>
              ) : null}
            </div>
          </article>
        )
      })}
    </div>
  )
}

/** A TikTok post: the video fills a vertical frame, with the account and caption over it. */
function TikTokPost({ item }: { item: PreviewCard }) {
  const { account, publication } = item
  const post = publication.serialized.posts[0]
  const video = post?.media.find((media) => media.kind === 'video')
  return (
    <article
      className="relative mx-auto aspect-[9/16] w-full max-w-[360px] overflow-hidden bg-black text-white"
      data-platform="tiktok"
    >
      {video ? (
        <video
          aria-label={video.alt || 'Attached video'}
          className="absolute inset-0 size-full object-cover"
          controls
          preload="metadata"
          src={assetContentUrl(video.assetId)}
        />
      ) : (
        <p className="absolute inset-0 grid place-items-center p-6 text-center text-sm text-white/70">
          A TikTok post needs one video.
        </p>
      )}
      {/* Clear of the video's own controls, and it lets clicks through to them. */}
      <div className="pointer-events-none absolute inset-x-0 bottom-10 bg-gradient-to-t from-black/60 to-transparent p-4 pr-14 [&_*]:!text-white">
        <p className="text-sm font-semibold">
          @{account.handle ?? account.displayName ?? 'tiktok'}
        </p>
        <Truncated channel="tiktok" text={post?.caption ?? ''} />
      </div>
    </article>
  )
}

/** A LinkedIn post: identity, text cut at "more", media, a poll or a PDF document. */
function LinkedInPost({ item, target }: { item: PreviewCard; target: PreviewTarget | null }) {
  const { account, publication } = item
  const post = publication.serialized.posts[0]
  const options = publication.target.options
  return (
    <article className="bg-muted/40 p-3 text-foreground">
      <header className="flex items-center gap-2">
        <Avatar account={account} size="size-12" />
        <div className="min-w-0">
          <p className="truncate text-ui-lg font-semibold">
            {account.displayName ?? account.handle ?? 'LinkedIn'}
          </p>
          <p className="text-[11px] text-muted-foreground">
            now · {options?.visibility === 'CONNECTIONS' ? 'Connections only' : 'Anyone'}
          </p>
        </div>
      </header>
      <div className="mt-2">
        <Truncated channel="linkedin" text={post?.caption ?? ''} />
      </div>
      {post ? <Media media={post.media} /> : null}
      {publication.target.poll ? (
        <Poll channel="linkedin" poll={publication.target.poll} question={options?.pollQuestion} />
      ) : null}
      {options?.documentAssetId ? (
        <div className="mt-2">
          <PdfCarousel assetId={options.documentAssetId} />
        </div>
      ) : null}
      {target?.kind === 'quote' ? <TargetCard target={target} /> : null}
      {options?.firstComment ? (
        <div className="mt-3 rounded-lg bg-foreground/5 p-2 text-xs text-foreground">
          <span className="text-muted-foreground">First comment: </span>
          {options.firstComment}
        </div>
      ) : null}
    </article>
  )
}

/** The article body comes exclusively from articleContent's escaped allowlisted serializer. */
function ArticlePreview({ item }: { item: PreviewCard }) {
  const options = item.publication.target.options!
  const html = (options.articleHtml ?? '').replace(
    /data-asset-id="([a-z0-9-]+)"/g,
    (_, id: string) => `src="${assetContentUrl(id)}"`
  )
  return (
    <article className="p-4" data-testid="article-preview">
      {options.articleCoverAssetId ? (
        <img
          alt="Article cover"
          className="mb-4 aspect-video rounded-lg object-cover"
          src={assetContentUrl(options.articleCoverAssetId)}
        />
      ) : null}
      <h1 className="mb-3 text-2xl font-bold">{options.articleTitle}</h1>
      <p className="mb-4 text-sm text-muted-foreground">
        {item.account.displayName ?? item.account.handle}
      </p>
      <div
        className="prose prose-invert max-w-none [&_p]:mb-3 [&_h1]:text-2xl [&_h2]:text-xl [&_ul]:list-disc [&_ol]:list-decimal [&_li]:ml-5 [&_a]:text-sky-400 [&_img]:my-3 [&_blockquote]:border-l-2 [&_blockquote]:pl-3"
        dangerouslySetInnerHTML={{ __html: html }}
      />
    </article>
  )
}
