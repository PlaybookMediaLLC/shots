'use client'

import { useCallback } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { LockKeyIcon } from '@phosphor-icons/react/dist/ssr/LockKey'
import { EmptyState, Pill } from '@/components/platform-ui'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import { getErrorMessage } from '@/components/workspace/settings-client'
import { useTRPC } from '@/lib/trpc/react'
import { captureInProgress } from '@/lib/workflows/capture'
import { CaptureConnections } from './CaptureConnections'
import { CaptureJobs } from './CaptureJobs'
import { CaptureRecipes } from './CaptureRecipes'
import { EnvironmentProfilesPanel } from './EnvironmentProfilesPanel'
import { FeatureFlagSourcesPanel } from './FeatureFlagSourcesPanel'

/** Connections, environments, vault credentials, recipes, jobs, and rollout triggers for signed-in capture. */
export function SignedInCapture({ canManage }: { canManage: boolean }) {
  const trpc = useTRPC()
  const queryClient = useQueryClient()
  const capture = useQuery(
    trpc.capture.overview.queryOptions(undefined, {
      refetchInterval: (query) =>
        query.state.data && captureInProgress(query.state.data) ? 5_000 : false,
    })
  )
  const automation = useQuery(trpc.releaseAutomation.overview.queryOptions())
  const environmentsQuery = useQuery(trpc.capture.listEnvironments.queryOptions())
  const refresh = useCallback(async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: trpc.capture.overview.queryKey() }),
      queryClient.invalidateQueries({ queryKey: trpc.capture.listEnvironments.queryKey() }),
    ])
  }, [queryClient, trpc.capture.listEnvironments, trpc.capture.overview])
  const problem = capture.error ?? automation.error
  if (problem) {
    return (
      <Alert variant="destructive">
        <AlertDescription>{getErrorMessage(problem)}</AlertDescription>
      </Alert>
    )
  }
  if (!capture.data) return <p className="text-sm text-muted-foreground">Loading…</p>
  const { available, connections, jobs, recipes } = capture.data
  const environments = environmentsQuery.data?.environments ?? []
  const sources = automation.data?.sources ?? []

  const hasEnvironment = environments.length > 0
  const hasReadyConnection = connections.some((c) => c.status === 'READY')
  const hasActiveRecipe = recipes.some((r) => r.status === 'ACTIVE')
  const hasSucceededCapture = jobs.some((j) => j.phase === 'SUCCEEDED')

  return (
    <div className="space-y-8">
      <div className="rounded-xl border bg-muted/20 p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="text-sm font-semibold text-foreground">
              End-to-End Authenticated Capture Pipeline
            </h2>
            <p className="text-xs text-muted-foreground">
              Zero-selector setup powered by Browserbase persistent contexts and AWS KMS envelope
              encryption.
            </p>
          </div>
          <div className="flex flex-wrap gap-2">
            <Pill tone={hasEnvironment ? 'green' : 'gray'}>
              1. Environment {hasEnvironment ? '✓' : ''}
            </Pill>
            <Pill tone={hasReadyConnection ? 'green' : 'gray'}>
              2. Signed-in account {hasReadyConnection ? '✓' : ''}
            </Pill>
            <Pill tone={hasActiveRecipe ? 'green' : 'gray'}>
              3. Active recipe {hasActiveRecipe ? '✓' : ''}
            </Pill>
            <Pill tone={hasSucceededCapture ? 'green' : 'gray'}>
              4. Verified capture {hasSucceededCapture ? '✓' : ''}
            </Pill>
          </div>
        </div>
      </div>

      {available ? null : (
        <EmptyState
          action={
            canManage ? (
              <Disclosure className="text-start text-sm">
                <DisclosureTrigger>How to enable browser runtimes</DisclosureTrigger>
                <DisclosureContent>
                  <ol className="mt-2 list-decimal space-y-1 ps-5 text-muted-foreground">
                    <li>
                      Configure Browserbase (<code>PLATFORM_CAPTURE_BROWSERBASE_API_KEY</code> and{' '}
                      <code>PLATFORM_CAPTURE_BROWSERBASE_PROJECT_ID</code>) or Cloudflare Browser
                      Run (<code>PLATFORM_CAPTURE_CDP_URL</code>).
                    </li>
                    <li>
                      Configure AWS KMS (<code>PLATFORM_CAPTURE_AWS_KMS_KEY_ID</code>) or{' '}
                      <code>PLATFORM_CAPTURE_STATE_KEY</code> to envelope-encrypt saved sessions and
                      vault credentials.
                    </li>
                    <li>Restart the server, then connect your staging or production app below.</li>
                  </ol>
                </DisclosureContent>
              </Disclosure>
            ) : null
          }
          description={
            canManage
              ? 'Browser runtimes are not enabled on this server yet. You can still configure environment profiles, VPC runners, and feature-flag rollout triggers below.'
              : 'A workspace owner or admin can enable browser runtimes. Public product pages can still be captured.'
          }
          icon={LockKeyIcon}
          title="Signed-in capture runtime is not configured"
        />
      )}

      <EnvironmentProfilesPanel canManage={canManage} onChanged={refresh} sources={sources} />

      {available || connections.length > 0 || environments.length > 0 ? (
        <>
          <CaptureConnections
            canManage={canManage}
            connections={connections}
            environments={environments}
            onChanged={refresh}
            sources={sources}
          />
          <CaptureRecipes
            canManage={canManage}
            connections={connections}
            jobs={jobs}
            onChanged={refresh}
            recipes={recipes}
            surfaces={automation.data?.surfaces ?? []}
          />
          <CaptureJobs canManage={canManage} jobs={jobs} onChanged={refresh} recipes={recipes} />
        </>
      ) : null}

      <FeatureFlagSourcesPanel canManage={canManage} sources={sources} />
    </div>
  )
}
