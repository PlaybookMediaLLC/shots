'use client'

import { usePathname } from 'next/navigation'
import { ShellBreadcrumb, type BreadcrumbItem } from '@/components/platform-shell/ShellBreadcrumb'
import { withoutLocale } from '@/lib/settings/appearance'

const SUBPAGE_LABELS: Record<string, string> = {
  assets: 'Visuals',
  copy: 'Content & review',
  plan: 'Plan',
  spec: 'Brief & evidence',
}

/** Breadcrumb trail for `/campaigns/[campaignId]` and its sub-routes (`/spec`, `/plan`, `/assets`, `/copy`). */
export function CampaignBreadcrumb({
  campaignId,
  campaignName,
}: {
  campaignId: string
  campaignName: string
}) {
  const pathname = withoutLocale(usePathname() ?? '').replace(/\/+$/, '')
  const base = `/campaigns/${campaignId}`
  const suffix = pathname.startsWith(`${base}/`) ? pathname.slice(base.length + 1).split('/')[0] : ''
  const subpageLabel = suffix ? SUBPAGE_LABELS[suffix] : undefined

  const items: BreadcrumbItem[] = subpageLabel
    ? [
        { href: '/campaigns', label: 'Campaigns' },
        { href: base, label: campaignName },
        { label: subpageLabel },
      ]
    : [{ href: '/campaigns', label: 'Campaigns' }, { label: campaignName }]

  return <ShellBreadcrumb items={items} />
}
