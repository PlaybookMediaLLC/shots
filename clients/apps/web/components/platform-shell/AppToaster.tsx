'use client'

import { usePathname } from 'next/navigation'
import { useTheme } from 'next-themes'
import { Toaster } from '@/components/ui/sonner'
import { platformArea } from '@/lib/platform/navigation'
import { withoutLocale } from '@/lib/settings/appearance'

/**
 * Toasts on the signed-in app pages sit bottom-centre, above the assistant
 * bar (platform-shell.css `--shell-bottom-inset`): bottom-left covered the
 * sidebar's account switcher, and the top covered a draft's title and save
 * state. The editors keep the bottom-left their panels were laid out around.
 */
export function AppToaster() {
  const path = withoutLocale(usePathname() ?? '/')
  const { resolvedTheme } = useTheme()
  const area = platformArea(path)
  const app = (area !== undefined && area !== 'create') || path === '/create' || path === '/upgrade'
  const theme = resolvedTheme === 'light' ? 'light' : 'dark'
  return app ? (
    <Toaster offset={{ bottom: 88 }} position="bottom-center" theme={theme} />
  ) : (
    <Toaster theme={theme} />
  )
}
