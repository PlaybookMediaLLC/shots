// Ported from apps/desktop/src/settings/page-title.tsx; see dev/import-founder-hub-ui.mjs.
import type { ReactNode } from 'react'

export function SettingsPageTitle({
  title,
  description,
}: {
  title: ReactNode
  description?: ReactNode
}) {
  return (
    <div className="space-y-1">
      <h2 className="text-heading text-foreground [overflow-wrap:anywhere]">{title}</h2>
      {description ? (
        <p className="max-w-2xl text-ui-lg font-normal text-pretty text-muted-foreground">
          {description}
        </p>
      ) : null}
    </div>
  )
}
