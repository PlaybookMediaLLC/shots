'use client'

import Link from 'next/link'
import { AutomateIcon } from '@/components/platform-shell/icons'
import { Pill } from '@/components/platform-ui'
import { BillingCard } from './BillingCard'

/**
 * Surfaces REST API, CLI, and MCP access inclusion with direct links to the
 * workspace's AI agents and Developer API settings pages.
 */
export function ApiAccessCard({ included }: { included: boolean }) {
  return (
    <BillingCard
      icon={AutomateIcon}
      status={
        <Pill tone={included ? 'green' : 'gray'}>{included ? 'Included' : 'Upgrade required'}</Pill>
      }
      title="API Access"
    >
      <div className="min-w-0">
        <p className="text-ui font-medium text-foreground">
          {included ? 'Included in your plan' : 'Available on paid plans'}
        </p>
        <p className="mt-1 text-ui leading-relaxed text-muted-foreground">
          REST API, CLI, and MCP access come with your plan. Create API keys and webhooks in{' '}
          <Link
            className="font-medium text-foreground underline underline-offset-4 hover:text-foreground/80"
            href="/settings/developers"
          >
            Developer API
          </Link>
          , or connect OAuth agents in{' '}
          <Link
            className="font-medium text-foreground underline underline-offset-4 hover:text-foreground/80"
            href="/settings/ai-agents"
          >
            AI agents
          </Link>
          .
        </p>
      </div>
    </BillingCard>
  )
}
