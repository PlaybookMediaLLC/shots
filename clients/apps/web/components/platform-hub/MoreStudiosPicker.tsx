'use client'

import * as React from 'react'
import { ArrowRightIcon } from '@phosphor-icons/react/dist/ssr/ArrowRight'
import { CaretDownIcon } from '@phosphor-icons/react/dist/ssr/CaretDown'
import { SquaresFourIcon } from '@phosphor-icons/react/dist/ssr/SquaresFour'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { CREATE_TOOLS, IN_APP_TOOLS, STORE_SCREENSHOTS } from '@/lib/platform/navigation'

const SECONDARY_STUDIOS: readonly {
  description: string
  href: string
  label: string
}[] = [
  {
    description: 'App Store & Google Play device listing sets.',
    href: STORE_SCREENSHOTS.href,
    label: CREATE_TOOLS.find((t) => t.create === STORE_SCREENSHOTS.href)?.label ?? STORE_SCREENSHOTS.label,
  },
  {
    description: 'Multi-artboard layouts with live collaboration.',
    href: '/canvas/new',
    label: CREATE_TOOLS.find((t) => t.create === '/canvas/new')?.label ?? 'Canvas',
  },
  {
    description: 'Sync one launch message across output formats.',
    href: '/library?type=story',
    label: CREATE_TOOLS.find((t) => t.create === '/library?type=story')?.label ?? 'Story Set',
  },
  {
    description: 'Reframe, caption, and repurpose videos in-browser.',
    href: '/create/video',
    label: CREATE_TOOLS.find((t) => t.create === '/create/video')?.label ?? 'Video Studio',
  },
  {
    description: 'Style code snippets, diffs, and PR carousels.',
    href: '/create/code',
    label: CREATE_TOOLS.find((t) => t.create === '/create/code')?.label ?? 'Code image',
  },
  {
    description: 'Turn an X post link into a shareable card.',
    href: '/create/tweet',
    label: 'Tweet image',
  },
]

/**
 * Secondary picker on Studio Home giving 1-click access to specialized studios
 * and browser utilities while Screenshot Studio (`/editor`) stays the default
 * on drop, paste, upload, and New Visual.
 */
export function MoreStudiosPicker({ gated }: { gated: (href: string) => string }) {
  const [open, setOpen] = React.useState(false)

  return (
    <Popover onOpenChange={setOpen} open={open}>
      <PopoverTrigger asChild>
        <Button
          className="h-8 gap-1.5 rounded-lg px-2.5 text-xs font-medium text-muted-foreground hover:text-foreground"
          data-testid="more-studios-picker-trigger"
          size="sm"
          type="button"
          variant="outline"
        >
          <SquaresFourIcon aria-hidden="true" className="size-3.5" />
          More studios &amp; tools
          <CaretDownIcon aria-hidden="true" className="size-3 opacity-70" />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        className="w-[min(92vw,34rem)] p-4"
        data-testid="more-studios-picker-menu"
      >
        <div className="space-y-4">
          <div className="flex items-start justify-between gap-2">
            <div>
              <p className="text-xs font-semibold text-foreground">More studios &amp; tools</p>
              <p className="mt-0.5 text-[0.6875rem] text-muted-foreground">
                Screenshot Studio is your default on drop or paste. Pick a specialized studio or
                quick utility below.
              </p>
            </div>
          </div>

          <div className="space-y-1.5">
            <p className="text-[0.625rem] font-semibold uppercase tracking-wider text-muted-foreground">
              Specialized studios
            </p>
            <div className="grid gap-1.5 sm:grid-cols-2">
              {SECONDARY_STUDIOS.map((studio) => (
                <SidebarLink
                  className="group flex flex-col gap-0.5 rounded-lg border border-transparent px-2.5 py-2 transition-colors hover:border-border hover:bg-muted/60"
                  href={gated(studio.href)}
                  key={studio.href}
                  onClick={() => setOpen(false)}
                >
                  <span className="flex items-center justify-between gap-1 text-xs font-medium text-foreground">
                    {studio.label}
                    <ArrowRightIcon
                      aria-hidden="true"
                      className="size-3 text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100"
                    />
                  </span>
                  <span className="text-[0.6875rem] leading-snug text-muted-foreground">
                    {studio.description}
                  </span>
                </SidebarLink>
              ))}
            </div>
          </div>

          <div className="space-y-1.5 border-t border-border pt-3">
            <p className="text-[0.625rem] font-semibold uppercase tracking-wider text-muted-foreground">
              Quick utilities (browser-only)
            </p>
            <div className="flex flex-wrap gap-1.5">
              {IN_APP_TOOLS.map((tool) => (
                <SidebarLink
                  className="inline-flex items-center rounded-md border border-border bg-background px-2.5 py-1 text-xs text-foreground transition-colors hover:bg-muted"
                  href={gated(`/create/tools/${tool.slug}`)}
                  key={tool.slug}
                  onClick={() => setOpen(false)}
                  title={tool.description}
                >
                  {tool.label}
                </SidebarLink>
              ))}
            </div>
          </div>

          <div className="flex items-center justify-between border-t border-border pt-2.5">
            <SidebarLink
              className="text-xs text-muted-foreground hover:text-foreground"
              href={gated('/editor?start=new')}
              onClick={() => setOpen(false)}
            >
              Open Screenshot Studio (default)
            </SidebarLink>
            <SidebarLink
              className="inline-flex items-center gap-1 text-xs font-medium text-foreground hover:underline"
              href={gated('/create')}
              onClick={() => setOpen(false)}
            >
              All studios on Create
              <ArrowRightIcon aria-hidden="true" className="size-3" />
            </SidebarLink>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  )
}
