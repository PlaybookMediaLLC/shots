'use client'

import { useCallback, useState } from 'react'
import { NotificationFeed } from '@/components/notifications/NotificationFeed'
import { useNotificationIdentity } from '@/lib/notifications/client'
import { cn } from '@/lib/utils'

/** Everything the notification badge counts, through the same authorized, paginated feed. */
export function NeedsAttention({
  initialIdentity,
}: {
  initialIdentity?: { userId: string; workspaceId: string }
}) {
  const identity = useNotificationIdentity(initialIdentity)
  const [itemCount, setItemCount] = useState<number | null>(null)
  const handleItemCount = useCallback((count: number) => {
    setItemCount(count)
  }, [])
  if (!identity.ready) return null
  const quiet = itemCount === null || itemCount === 0
  return (
    <section
      aria-label="Needs attention"
      className={cn('home-attention space-y-4', quiet && 'hidden')}
      hidden={quiet}
    >
      <div>
        <h2 className="text-lg font-normal tracking-[-0.01em]">Needs attention</h2>
        <p className="mt-0.5 text-sm text-muted-foreground">
          Comments, reviews, and workspace updates.
        </p>
      </div>
      <div className="home-notifications">
        <NotificationFeed
          close={() => {}}
          identity={identity}
          onItemCountKnown={handleItemCount}
          view="all"
        />
      </div>
    </section>
  )
}
