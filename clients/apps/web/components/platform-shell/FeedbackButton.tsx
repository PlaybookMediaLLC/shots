'use client'

import { ChatTeardropTextIcon } from '@phosphor-icons/react/dist/ssr/ChatTeardropText'
import { useCallback, useEffect, useRef, useState } from 'react'
import { z } from 'zod'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { GroupIcon, LockIcon, OutwardIcon, PublicIcon } from './icons'

const albus = 'https://app.usealbus.app'
const workspace = '5Th51TanAtF33eyTB3O34wYw3gKE7aIR'
const publicBoard = 'board_01ma2y7kb6exwv0wv8j7z4sg55'
const memberBoard = 'board_01ma2y81p8exwv0wvwc5ykp3en'
const portal = `/portal/${workspace}`
const signedInBoard = `${portal}/boards/${memberBoard}?product=shots`
const support = `${portal}/support?product=shots`
const widgetUrl = `${albus}/api/quills-public/${workspace}/widget?inline=1&product=shots&hideTab=updates&hideTab=help&boardScope=${publicBoard}&boardScope=${memberBoard}`
const widgetMessage = z.object({ type: z.enum(['quackback:ready', 'quackback:close']) })
const channels = [
  {
    icon: PublicIcon,
    title: 'Public board',
    audience: 'Anyone can read your ideas and bug reports.',
    links: [
      {
        label: 'Open public board',
        path: `${portal}/boards/${publicBoard}?product=shots`,
      },
    ],
  },
  {
    icon: GroupIcon,
    title: 'Signed-in board',
    audience:
      'Anyone signed in to the Albus portal can read these posts. Sign in before opening the board.',
    // Keep the direct link for visitors who already have an Albus session.
    links: [
      {
        label: 'Sign in to Albus',
        path: `/auth/sign-in?redirect=${encodeURIComponent(signedInBoard)}`,
      },
      { label: 'Open signed-in board', path: signedInBoard },
    ],
  },
  {
    icon: LockIcon,
    title: 'Private message',
    audience: 'Sign in to share feedback directly with the support team.',
    links: [{ label: 'Message support', path: support }],
  },
]

// The hosted widget keeps the anonymous visitor token inside its frame. Never send
// Shots session, page, or account details over the Albus bridge.
function AlbusWidget({ onClose }: { onClose: () => void }) {
  const frame = useRef<HTMLIFrameElement>(null)
  const [status, setStatus] = useState<'loading' | 'ready' | 'timeout'>('loading')
  useEffect(() => {
    const widget = frame.current
    if (!widget) return
    const timeout = window.setTimeout(() => setStatus('timeout'), 12000)
    const receive = (event: MessageEvent<unknown>) => {
      if (event.origin !== albus || event.source !== widget.contentWindow) return
      const message = widgetMessage.safeParse(event.data)
      if (!message.success) return
      if (message.data.type === 'quackback:close') return onClose()
      widget.contentWindow?.postMessage({ type: 'quackback:open' }, albus)
      window.clearTimeout(timeout)
      setStatus('ready')
    }
    window.addEventListener('message', receive)
    widget.src = widgetUrl
    return () => {
      window.removeEventListener('message', receive)
      window.clearTimeout(timeout)
    }
  }, [onClose])
  return (
    <div className="grid min-w-0 gap-2 pb-2">
      {status !== 'ready' && (
        <p role="status" className="text-sm text-muted-foreground">
          {status === 'loading'
            ? 'Loading Albus…'
            : 'Albus is taking longer than expected. You can still use the feedback links.'}
        </p>
      )}
      <iframe
        ref={frame}
        title="Albus feedback and support for Shots"
        className="h-[clamp(600px,calc(100dvh-6rem),44rem)] w-full border-y"
        referrerPolicy="no-referrer"
        sandbox="allow-scripts allow-forms allow-same-origin allow-popups allow-downloads"
      />
      <a
        className="px-4 text-center text-sm underline"
        href={albus + support}
        rel="noopener noreferrer"
        target="_blank"
      >
        Open private support in a new tab
      </a>
    </div>
  )
}

export function FeedbackButton() {
  const [widget, setWidget] = useState(false)
  const toggle = useRef<HTMLButtonElement>(null)
  const closeWidget = useCallback(() => {
    setWidget(false)
    toggle.current?.focus()
  }, [])
  return (
    <Dialog
      onOpenChange={(open) => {
        if (!open) setWidget(false)
      }}
    >
      <Tooltip>
        <TooltipTrigger asChild>
          <DialogTrigger asChild>
            <Button
              aria-label="Send feedback"
              className="touch-hitbox shrink-0 text-muted-foreground hover:text-foreground"
              size="icon-sm"
              variant="ghost"
            >
              <ChatTeardropTextIcon aria-hidden="true" />
            </Button>
          </DialogTrigger>
        </TooltipTrigger>
        <TooltipContent side="right">Send feedback</TooltipContent>
      </Tooltip>
      <DialogContent
        className={
          widget
            ? 'platform-overlay max-h-dvh max-w-full gap-0 overflow-y-auto rounded-none p-0 sm:max-h-[calc(100dvh-1rem)] sm:max-w-md sm:rounded-md'
            : 'platform-overlay max-h-[90dvh] overflow-y-auto p-4 sm:p-6'
        }
      >
        <DialogHeader className={widget ? 'sr-only' : 'pe-9 text-start'}>
          <DialogTitle>Send feedback about Shots</DialogTitle>
          <DialogDescription>
            Use Feedback for public posts or Messages for private support. Each time you open the
            widget, a new session starts.
          </DialogDescription>
        </DialogHeader>
        <Button
          ref={toggle}
          className={widget ? 'my-2 ms-3 me-12 justify-self-start' : undefined}
          size="sm"
          variant={widget ? 'outline' : 'default'}
          onClick={() => setWidget(!widget)}
        >
          {widget ? 'Back to feedback options' : 'Open feedback widget'}
        </Button>
        {widget ? (
          <AlbusWidget onClose={closeWidget} />
        ) : (
          <div className="divide-y text-sm">
            {channels.map(({ icon: Icon, title, audience, links }) => (
              <section key={title} className="flex gap-3 py-2 first:pt-0 last:pb-0 sm:py-4">
                <Icon aria-hidden="true" className="mt-0.5 size-5 shrink-0 text-muted-foreground" />
                <div>
                  <h3 className="font-medium">{title}</h3>
                  <p className="mt-1 text-muted-foreground">{audience}</p>
                  <div className="mt-2 flex flex-wrap gap-2">
                    {links.map(({ label, path }) => (
                      <Button asChild key={path} variant="outline" size="sm">
                        <a href={albus + path} rel="noopener noreferrer" target="_blank">
                          {label} <OutwardIcon aria-hidden="true" />
                        </a>
                      </Button>
                    ))}
                  </div>
                </div>
              </section>
            ))}
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
