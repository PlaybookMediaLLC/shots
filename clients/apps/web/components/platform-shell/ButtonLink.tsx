'use client'

import Link from 'next/link'
import { usePathname } from 'next/navigation'
import type { ComponentProps } from 'react'
import type { VariantProps } from 'class-variance-authority'
import { buttonVariants } from '@/components/ui/button'
import { platformHref } from '@/lib/platform/navigation'
import { cn } from '@/lib/utils'

/**
 * A link styled as a button. The upstream Button's `asChild` wraps children
 * in a fragment, so the Slot drops the button classes; this sidesteps it
 * without patching the upstream component. Internal string paths preserve the
 * active locale prefix, matching `SidebarLink`.
 */
export function ButtonLink({
  className,
  href,
  size,
  variant,
  ...props
}: ComponentProps<typeof Link> & VariantProps<typeof buttonVariants>) {
  const pathname = usePathname()
  const resolvedHref =
    pathname && typeof href === 'string' && href.startsWith('/') && !href.startsWith('//')
      ? platformHref(pathname, href)
      : href
  return (
    <Link
      data-slot="button"
      data-variant={variant ?? 'default'}
      className={cn(buttonVariants({ size, variant }), className)}
      href={resolvedHref}
      {...props}
    />
  )
}
