'use client'

import { ChatTeardropTextIcon } from '@phosphor-icons/react/dist/ssr/ChatTeardropText'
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
const portal = '/portal/5Th51TanAtF33eyTB3O34wYw3gKE7aIR'
const signedInBoard = `${portal}/boards/board_01ma2y81p8exwv0wvwc5ykp3en?product=shots`
const channels = [
  {
    icon: PublicIcon,
    title: 'Public board',
    audience: 'Anyone can read your ideas and bug reports.',
    links: [
      {
        label: 'Open public board',
        path: `${portal}/boards/board_01ma2y7kb6exwv0wv8j7z4sg55?product=shots`,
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
    links: [{ label: 'Message support', path: `${portal}/support?product=shots` }],
  },
]

export function FeedbackButton() {
  return (
    <Dialog>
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
      <DialogContent className="platform-overlay max-h-[90dvh] overflow-y-auto p-4 sm:p-6">
        <DialogHeader className="pe-9 text-start">
          <DialogTitle>Send feedback about Shots</DialogTitle>
          <DialogDescription>Choose who can read it. Albus opens in a new tab.</DialogDescription>
        </DialogHeader>
        <div className="divide-y text-sm">
          {channels.map(({ icon: Icon, title, audience, links }) => (
            <section key={title} className="flex gap-3 py-4 first:pt-0 last:pb-0">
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
      </DialogContent>
    </Dialog>
  )
}
