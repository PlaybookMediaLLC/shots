'use client'

import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { Group, Row, RowsSkeleton, Section } from '@/components/platform-ui'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import { Skeleton } from '@/components/ui/skeleton'
import { getErrorMessage } from '@/components/workspace/settings-client'
import { useTRPC } from '@/lib/trpc/react'
import { connectedSources } from '@/lib/workflows/actions'
import { FAMILY_NAMES, RunStatusPill, relativeTime, triggeringObject } from './workflow-ui'
import { WorkflowRunLink } from './WorkflowRunLink'
import { AutomateWizard } from './WorkflowSetup'

const plural = (count: number, one: string, many = `${one}s`) =>
  `${count} ${count === 1 ? one : many}`

/**
 * Where Automate stands:
 * - Before an active workflow exists: one linear guided wizard (Connect repo ->
 *   Choose trigger & template -> Turn on) instead of a 6-row "None yet" table.
 * - Once active: a concise operational summary and recent runs.
 * - Connection read errors always surface distinctly from missing setup.
 */
export function AutomateOverview({ canManage }: { canManage: boolean }) {
  const trpc = useTRPC()
  const [toolsOpen, setToolsOpen] = useState(false)
  const overview = useQuery(
    trpc.releaseAutomation.overview.queryOptions(undefined, { staleTime: 60_000 })
  )
  const runs = useQuery(
    trpc.releaseAutomation.recentRuns.queryOptions(undefined, { staleTime: 10_000 })
  )
  const hosts = useQuery(trpc.frontendDeployments.sources.queryOptions())
  const capture = useQuery(trpc.capture.overview.queryOptions(undefined, { enabled: canManage }))
  const hasConnectionErrors = Boolean(hosts.error || (canManage && capture.error))
  useEffect(() => {
    if (hasConnectionErrors) setToolsOpen(true)
  }, [hasConnectionErrors])
  const failure = overview.error
  if (!overview.data) {
    return failure ? (
      <Alert variant="destructive">
        <AlertDescription>
          {getErrorMessage(failure)}
          <Button size="sm" variant="outline" onClick={() => void overview.refetch()}>
            Retry overview
          </Button>
        </AlertDescription>
      </Alert>
    ) : (
      <div aria-label="Loading Automate" className="grid gap-3" role="status">
        <Skeleton className="h-16 w-full rounded-card" />
        <Skeleton className="h-16 w-full rounded-card" />
      </div>
    )
  }

  const workflows = overview.data.definitions.filter((definition) => !definition.archived)
  const active = workflows.filter((definition) => definition.enabled).length
  const watched = connectedSources(overview.data).length
  const counts = overview.data.runCounts ?? {}
  const totalRuns = Object.values(counts).reduce((total, count) => total + count, 0)
  const attention = counts.needs_attention ?? 0
  const inboxRuns = Object.values(overview.data.legacyRunCounts ?? {}).reduce(
    (total, count) => total + count,
    0
  )
  const recent = runs.data?.items ?? []

  const toolRows: { href: string; label: string; status: string; retry?: () => void }[] = [
    {
      href: attention
        ? '/workflows/runs?mode=automation&status=needs_attention'
        : '/workflows/runs?mode=automation',
      label: 'Workflow runs',
      status: totalRuns
        ? `${plural(totalRuns, 'run')}${attention ? `, ${attention} needing attention` : ''}`
        : 'No runs recorded yet',
    },
    {
      href: '/workflows/runs?mode=legacy',
      label: 'Release inbox runs',
      status: inboxRuns ? plural(inboxRuns, 'run') : 'No runs recorded yet',
    },
    {
      href: '/workflows/deployments',
      label: 'Deployments',
      status: hosts.isPending
        ? 'Loading hosts…'
        : hosts.error
          ? 'Hosts could not load'
          : hosts.data?.sources.length
            ? `${plural(hosts.data.sources.length, 'host')} connected`
            : 'No hosts connected',
      retry: hosts.error
        ? () => {
            void hosts.refetch()
          }
        : undefined,
    },
    ...(canManage
      ? [
          {
            href: '/workflows/connections',
            label: 'Signed-in capture',
            status: capture.isPending
              ? 'Loading capture status…'
              : capture.error
                ? 'Capture status could not load'
                : !capture.data?.available
                  ? 'Not set up'
                  : `${plural(capture.data.connections.length, 'sign-in')} connected`,
            retry: capture.error
              ? () => {
                  void capture.refetch()
                }
              : undefined,
          },
        ]
      : []),
  ]

  return (
    <div className="flex flex-col gap-8">
      {failure ? (
        <Alert variant="destructive">
          <AlertDescription>
            {getErrorMessage(failure)}
            <Button size="sm" variant="outline" onClick={() => void overview.refetch()}>
              Retry overview
            </Button>
          </AlertDescription>
        </Alert>
      ) : null}

      {active === 0 ? (
        <AutomateWizard
          canManage={canManage}
          onActivated={() => void overview.refetch()}
          overview={overview.data}
        />
      ) : (
        <Section title="Active automation">
          <div className="grid gap-3 md:grid-cols-3">
            <div className="flex items-center justify-between gap-3 rounded-card border border-border bg-card p-4">
              <div>
                <p className="text-xs text-muted-foreground">Workflows</p>
                <p className="mt-1 text-base font-medium text-foreground">
                  {plural(active, 'active workflow')}
                </p>
              </div>
              <ButtonLink href="/workflows" size="sm" variant="outline">
                Open<span className="sr-only"> Workflows</span>
              </ButtonLink>
            </div>
            <div className="flex items-center justify-between gap-3 rounded-card border border-border bg-card p-4">
              <div>
                <p className="text-xs text-muted-foreground">Repositories</p>
                <p className="mt-1 text-base font-medium text-foreground">
                  {plural(watched, 'repository', 'repositories')} watched
                </p>
              </div>
              <ButtonLink href="/workflows/sources" size="sm" variant="outline">
                Open<span className="sr-only"> Repositories</span>
              </ButtonLink>
            </div>
            <div className="flex items-center justify-between gap-3 rounded-card border border-border bg-card p-4">
              <div>
                <p className="text-xs text-muted-foreground">Workflow runs</p>
                <p className="mt-1 text-base font-medium text-foreground">
                  {totalRuns
                    ? `${plural(totalRuns, 'run')}${attention ? ` · ${attention} needing attention` : ''}`
                    : 'Waiting for next event'}
                </p>
              </div>
              <ButtonLink
                href={
                  attention
                    ? '/workflows/runs?mode=automation&status=needs_attention'
                    : '/workflows/runs?mode=automation'
                }
                size="sm"
                variant="outline"
              >
                Open<span className="sr-only"> Workflow runs</span>
              </ButtonLink>
            </div>
          </div>
        </Section>
      )}

      {recent.length || runs.isPending || runs.error ? (
        <Section
          actions={
            <ButtonLink href="/workflows/runs?mode=automation" size="sm" variant="outline">
              All workflow runs
            </ButtonLink>
          }
          title="Latest workflow runs"
        >
          {runs.error ? (
            <Alert variant="destructive">
              <AlertDescription>
                Latest workflow runs could not load.
                <Button size="sm" variant="outline" onClick={() => void runs.refetch()}>
                  Retry runs
                </Button>
              </AlertDescription>
            </Alert>
          ) : runs.isPending ? (
            <RowsSkeleton label="Loading workflow runs…" />
          ) : null}
          <Group>
            {recent.map((item) => (
              <Row
                description={`${FAMILY_NAMES[item.event.snapshot.family]} · ${triggeringObject(item)} · ${relativeTime(item.run.createdAt)}`}
                key={item.run.id}
                label={
                  <WorkflowRunLink
                    className="hover:underline"
                    href={`/workflows/runs/${item.run.id}`}
                  >
                    {item.event.snapshot.title}
                  </WorkflowRunLink>
                }
                layout="inline"
              >
                <RunStatusPill status={item.run.status} />
              </Row>
            ))}
          </Group>
        </Section>
      ) : null}

      <Disclosure onOpenChange={setToolsOpen} open={toolsOpen}>
        <DisclosureTrigger className="py-2 text-sm font-medium text-muted-foreground hover:text-foreground">
          More tools &amp; run history
        </DisclosureTrigger>
        <DisclosureContent className="pt-2">
          <Group>
            {toolRows.map((page) => (
              <Row description={page.status} key={page.label} label={page.label} layout="inline">
                {page.retry ? (
                  <Button size="sm" variant="outline" onClick={page.retry}>
                    Retry<span className="sr-only"> {page.label}</span>
                  </Button>
                ) : null}
                <ButtonLink href={page.href} size="sm" variant="outline">
                  Open<span className="sr-only"> {page.label}</span>
                </ButtonLink>
              </Row>
            ))}
          </Group>
        </DisclosureContent>
      </Disclosure>
    </div>
  )
}
