'use client'

import { RecentWork } from '@/components/platform-hub/RecentWork'
import { StudioHomeHero, type StudioHomeHeroProps } from '@/components/platform-hub/StudioHomeHero'

/**
 * Client coordinator for Home's hero and recent work list.
 * Keeps day-1 workspaces calm by passing `firstRun={isEmpty}` into `StudioHomeHero`
 * so a brand-new user sees at most one dismissible mode-matched next step.
 */
export function HomeWorkspace({
  organizationId,
  ...heroProps
}: Omit<StudioHomeHeroProps, 'firstRun' | 'organizationId'> & {
  organizationId: string
}) {
  return (
    <RecentWork
      campaignsEnabled={heroProps.campaignsEnabled}
      canEdit={heroProps.canEdit}
      draftsEnabled={heroProps.draftsEnabled}
      organizationId={organizationId}
      paidPlan={heroProps.paidPlan}
      renderIntro={({ isEmpty }) => (
        <StudioHomeHero {...heroProps} firstRun={isEmpty} organizationId={organizationId} />
      )}
    />
  )
}
