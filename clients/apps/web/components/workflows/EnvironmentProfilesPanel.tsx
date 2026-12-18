'use client'

import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ConfirmDialog } from '@/components/settings/ConfirmDialog'
import { Group, Pill, Row, Section } from '@/components/platform-ui'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { getErrorMessage } from '@/components/workspace/settings-client'
import {
  captureRuntimeProviderSchema,
  createEnvironmentProfileSchema,
  registerPrivateRunnerSchema,
  type CaptureAccessHeader,
  type CaptureProbeResult,
  type CaptureRuntimeProvider,
  type EnvironmentProfile,
  type RegisterPrivateRunnerResult,
} from '@/lib/api/contracts/capture'
import { useTRPC, useTRPCClient } from '@/lib/trpc/react'
import { CAPTURE_RUNTIME_PROVIDERS } from '@/lib/workflows/capture'
import { CaptureError, CaptureField, EMPTY_OPTION, splitList, useCaptureAction } from './capture-ui'
import { automationSelectClass } from './ConditionEditor'
import { relativeTime } from './workflow-ui'

const HEADER_PRESETS: Record<string, { label: string; headers: { name: string; hint: string }[] }> =
  {
    vercel: {
      label: 'Vercel Deployment Protection Bypass',
      headers: [
        {
          name: 'x-vercel-protection-bypass',
          hint: 'Vercel Project Settings → Deployment Protection → Protection Bypass for Automation.',
        },
      ],
    },
    cloudflare_access: {
      label: 'Cloudflare Access Service Token',
      headers: [
        { name: 'CF-Access-Client-Id', hint: 'Cloudflare Zero Trust Service Token Client ID.' },
        {
          name: 'CF-Access-Client-Secret',
          hint: 'Cloudflare Zero Trust Service Token Client Secret.',
        },
      ],
    },
    custom: {
      label: 'Custom Staging / WAF Header',
      headers: [
        { name: 'X-Shots-Staging-Bypass', hint: 'Header verified by your WAF or ingress.' },
      ],
    },
  }

/** Reusable staging, production, and preview environment profiles plus outbound VPC runners. */
export function EnvironmentProfilesPanel({
  canManage,
  onChanged,
  sources,
}: {
  canManage: boolean
  onChanged?: () => Promise<void>
  sources: { id: string; name: string }[]
}) {
  const trpc = useTRPC()
  const client = useTRPCClient()
  const queryClient = useQueryClient()
  const [runnersOpened, setRunnersOpened] = useState(false)
  const [runtimeProvider, setRuntimeProvider] = useState<CaptureRuntimeProvider>('browserbase')
  const environmentsQuery = useQuery(trpc.capture.listEnvironments.queryOptions())
  const runnersQuery = useQuery(
    trpc.capture.listPrivateRunners.queryOptions(undefined, {
      enabled: runnersOpened || runtimeProvider === 'private_runner',
    })
  )
  const { busy, error, run } = useCaptureAction()
  const runnerAction = useCaptureAction()
  const probeAction = useCaptureAction()

  const [probeUrl, setProbeUrl] = useState('')
  const [probeResult, setProbeResult] = useState<CaptureProbeResult | null>(null)

  const [name, setName] = useState('')
  const [slug, setSlug] = useState('staging')
  const [sourceAppId, setSourceAppId] = useState('')
  const [allowEphemeralPreviews, setAllowEphemeralPreviews] = useState(true)
  const [previewHostPatterns, setPreviewHostPatterns] = useState('')
  const [privateRunnerId, setPrivateRunnerId] = useState('')
  const [headerPreset, setHeaderPreset] = useState<string>('none')
  const [headerHosts, setHeaderHosts] = useState('')
  const [headerValues, setHeaderValues] = useState<Record<string, string>>({})
  const [customHeaderName, setCustomHeaderName] = useState('X-Shots-Staging-Bypass')

  const [runnerName, setRunnerName] = useState('')
  const [runnerHosts, setRunnerHosts] = useState('')
  const [runnerCidrs, setRunnerCidrs] = useState('')
  const [createdRunner, setCreatedRunner] = useState<RegisterPrivateRunnerResult | null>(null)

  const handleProbeUrl = () =>
    probeAction.run(async () => {
      const cleaned = probeUrl.trim()
      if (!cleaned) {
        throw new Error('Enter a staging or production URL to probe.')
      }
      const res = await client.capture.probeUrl.mutate({ url: cleaned })
      setProbeResult(res.probe)
      setRuntimeProvider(res.probe.recommendedRuntime)
      try {
        const host = new URL(res.probe.url).hostname
        if (host) {
          setHeaderHosts((prev) => prev || host)
          if (!name.trim()) setName(`${host} (${slug || 'staging'})`)
        }
      } catch {
        // Ignore malformed URL fallback.
      }
      if (res.probe.recommendedHeaderType === 'vercel_bypass') {
        setHeaderPreset('vercel')
      } else if (res.probe.recommendedHeaderType === 'cloudflare_access') {
        setHeaderPreset('cloudflare_access')
      } else if (res.probe.recommendedHeaderType === 'shots_waf_verify') {
        setHeaderPreset('custom')
        setCustomHeaderName(res.probe.recommendedHeaderName ?? 'X-Shots-Verify')
      }
      if (res.probe.recommendedRuntime === 'private_runner') {
        setRunnersOpened(true)
      }
    })

  const refreshEnvironments = async () => {
    if (onChanged) {
      await onChanged()
    } else {
      await queryClient.invalidateQueries({ queryKey: trpc.capture.listEnvironments.queryKey() })
    }
  }

  const refreshRunners = async () => {
    await queryClient.invalidateQueries({ queryKey: trpc.capture.listPrivateRunners.queryKey() })
  }

  const buildAccessHeaders = (): CaptureAccessHeader[] => {
    if (headerPreset === 'none') return []
    const preset = HEADER_PRESETS[headerPreset]
    if (!preset) return []
    const targetHosts = splitList(headerHosts)
    if (targetHosts.length === 0) {
      throw new Error('Specify at least one approved host for origin-scoped access headers.')
    }
    const headers: CaptureAccessHeader[] = []
    for (const def of preset.headers) {
      const resolvedName = headerPreset === 'custom' ? customHeaderName.trim() : def.name
      const value = (headerValues[def.name] ?? '').trim()
      if (!resolvedName || !value) {
        throw new Error(`Enter a value for ${resolvedName || 'the access header'}.`)
      }
      headers.push({ name: resolvedName, targetHosts, value })
    }
    return headers
  }

  const handleCreateEnvironment = () =>
    run(async () => {
      const accessHeaders = buildAccessHeaders()
      const parsed = createEnvironmentProfileSchema.safeParse({
        allowEphemeralPreviews,
        name: name.trim(),
        previewHostPatterns: splitList(previewHostPatterns),
        privateRunnerId:
          runtimeProvider === 'private_runner' && privateRunnerId ? privateRunnerId : undefined,
        runtimeProvider,
        slug: slug.trim().toLowerCase(),
        sourceAppId: sourceAppId || undefined,
        ...(accessHeaders.length ? { accessHeaders } : {}),
      })
      if (!parsed.success) {
        throw new Error(parsed.error.issues[0]?.message ?? 'Check the environment settings.')
      }
      await client.capture.createEnvironment.mutate(parsed.data)
      setName('')
      setPreviewHostPatterns('')
      setHeaderPreset('none')
      setHeaderHosts('')
      setHeaderValues({})
      await refreshEnvironments()
    })

  const handleRegisterRunner = () =>
    runnerAction.run(async () => {
      const parsed = registerPrivateRunnerSchema.safeParse({
        allowedCidrs: splitList(runnerCidrs),
        allowedHosts: splitList(runnerHosts),
        name: runnerName.trim(),
      })
      if (!parsed.success) {
        throw new Error(parsed.error.issues[0]?.message ?? 'Check the runner configuration.')
      }
      const res = await client.capture.registerPrivateRunner.mutate(parsed.data)
      setCreatedRunner(res)
      setRunnerName('')
      setRunnerHosts('')
      setRunnerCidrs('')
      await refreshRunners()
    })

  const environments: EnvironmentProfile[] = environmentsQuery.data?.environments ?? []
  const runners = runnersQuery.data?.runners ?? []

  return (
    <Section
      description="Define staging, production, and ephemeral PR preview environments once. Choose Browserbase for managed persistent browser contexts, Cloudflare Browser Run for edge captures, or an outbound-only Private VPC Runner for firewalled internal apps."
      title="Environments & browser runtimes"
    >
      {environmentsQuery.error ? (
        <Alert variant="destructive">
          <AlertDescription>{getErrorMessage(environmentsQuery.error)}</AlertDescription>
        </Alert>
      ) : environments.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          No environment profiles yet. Create a staging or production profile below to bind
          Browserbase contexts, PR preview hosts, or origin-scoped access headers.
        </p>
      ) : (
        <Group>
          {environments.map((env) => (
            <Row key={env.id}>
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="text-ui-lg text-foreground">{env.name}</h3>
                    <Pill>{env.slug}</Pill>
                    <Pill tone="blue">{CAPTURE_RUNTIME_PROVIDERS[env.runtimeProvider]}</Pill>
                    {env.allowEphemeralPreviews ? <Pill tone="green">PR previews</Pill> : null}
                    {env.hasAccessHeaders ? (
                      <Pill tone="green">
                        Access headers ({env.headerHostScopes.join(', ') || 'scoped'})
                      </Pill>
                    ) : null}
                  </div>
                  <p className="text-xs text-muted-foreground">
                    {env.previewHostPatterns.length > 0
                      ? `Preview hosts: ${env.previewHostPatterns.join(', ')}`
                      : 'Fixed environment origin'}
                    {' · '}Updated {relativeTime(env.updatedAt)}
                  </p>
                </div>
                {canManage ? (
                  <ConfirmDialog
                    confirmLabel="Delete"
                    description="Deletes this environment profile and wipes its AWS KMS encrypted access headers."
                    destructive
                    onConfirm={async () => {
                      try {
                        await client.capture.deleteEnvironment.mutate({ id: env.id })
                        await refreshEnvironments()
                        return null
                      } catch (failure) {
                        return getErrorMessage(failure)
                      }
                    }}
                    title={`Delete environment “${env.name}”?`}
                    triggerLabel="Delete"
                  />
                ) : null}
              </div>
            </Row>
          ))}
        </Group>
      )}

      {canManage ? (
        <div className="space-y-3 rounded-lg border bg-muted/15 p-4">
          <div className="flex flex-wrap items-end gap-3">
            <div className="min-w-0 flex-1">
              <CaptureField
                hint="Auto-detect Vercel Deployment Protection, Cloudflare Access, WAF rules, or private VPC routing before creating a profile."
                label="Auto-probe staging or app URL"
              >
                <Input
                  onChange={(event) => setProbeUrl(event.target.value)}
                  placeholder="https://staging.example.com"
                  type="url"
                  value={probeUrl}
                />
              </CaptureField>
            </div>
            <Button
              disabled={probeAction.busy}
              onClick={() => void handleProbeUrl()}
              type="button"
              variant="outline"
            >
              {probeAction.busy ? 'Probing…' : 'Auto-detect settings'}
            </Button>
          </div>
          <CaptureError message={probeAction.error} />
          {probeResult ? (
            <Alert>
              <AlertDescription className="space-y-1.5 text-xs">
                <div className="flex flex-wrap items-center gap-2">
                  <Pill tone={probeResult.reachable ? 'green' : 'yellow'}>
                    {probeResult.reachable
                      ? `HTTP ${probeResult.statusCode}`
                      : probeResult.detectedProtection}
                  </Pill>
                  <Pill tone="blue">
                    Recommended: {CAPTURE_RUNTIME_PROVIDERS[probeResult.recommendedRuntime]}
                  </Pill>
                </div>
                <p>{probeResult.summary}</p>
                {probeResult.setupSnippet ? (
                  <pre className="overflow-x-auto rounded bg-background p-2 font-mono text-label">
                    {probeResult.setupSnippet}
                  </pre>
                ) : null}
              </AlertDescription>
            </Alert>
          ) : null}
        </div>
      ) : null}

      {canManage ? (
        <form
          className="space-y-4 rounded-card border p-5"
          onSubmit={(event) => {
            event.preventDefault()
            void handleCreateEnvironment()
          }}
        >
          <h3 className="font-medium">Add an environment profile</h3>
          <div className="grid gap-4 md:grid-cols-2">
            <CaptureField hint="Human-friendly label, e.g. Staging App." label="Name">
              <Input
                onChange={(event) => setName(event.target.value)}
                placeholder="Staging App"
                required
                value={name}
              />
            </CaptureField>
            <CaptureField
              hint="Lowercase slug matched against deployment environments (e.g. staging, production, preview)."
              label="Environment slug"
            >
              <Input
                onChange={(event) => setSlug(event.target.value)}
                placeholder="staging"
                required
                value={slug}
              />
            </CaptureField>
            <CaptureField
              hint="Browserbase uses persistent isolated contexts; Private VPC Runner runs inside your firewall."
              label="Browser runtime"
            >
              <Select
                onValueChange={(next) => setRuntimeProvider(next as CaptureRuntimeProvider)}
                value={runtimeProvider}
              >
                <SelectTrigger className={automationSelectClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {captureRuntimeProviderSchema.options.map((option) => (
                    <SelectItem key={option} value={option}>
                      {CAPTURE_RUNTIME_PROVIDERS[option]}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </CaptureField>
            <CaptureField
              hint="Optional repository binding for this environment."
              label="Repository"
            >
              <Select
                onValueChange={(next) => setSourceAppId(next === EMPTY_OPTION ? '' : next)}
                value={sourceAppId || EMPTY_OPTION}
              >
                <SelectTrigger className={automationSelectClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={EMPTY_OPTION}>Shared across repositories</SelectItem>
                  {sources.map((source) => (
                    <SelectItem key={source.id} value={source.id}>
                      {source.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </CaptureField>
            {runtimeProvider === 'private_runner' ? (
              <CaptureField
                hint="Assign a registered outbound-only VPC runner for this environment."
                label="Private VPC runner"
              >
                <Select
                  onValueChange={(next) => setPrivateRunnerId(next === EMPTY_OPTION ? '' : next)}
                  value={privateRunnerId || EMPTY_OPTION}
                >
                  <SelectTrigger className={automationSelectClass}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={EMPTY_OPTION}>Select a registered runner…</SelectItem>
                    {runners
                      .filter((r) => r.status !== 'REVOKED')
                      .map((runner) => (
                        <SelectItem key={runner.id} value={runner.id}>
                          {runner.name} ({runner.status})
                        </SelectItem>
                      ))}
                  </SelectContent>
                </Select>
              </CaptureField>
            ) : null}
            <CaptureField
              hint="Allow capturing Vercel / Netlify / Render PR preview URLs matching approved patterns."
              label="Ephemeral PR previews"
            >
              <span className="flex items-center gap-2 text-sm font-normal">
                <Checkbox
                  checked={allowEphemeralPreviews}
                  onCheckedChange={(checked) => setAllowEphemeralPreviews(checked === true)}
                />
                Enable ephemeral preview URL captures
              </span>
            </CaptureField>
            {allowEphemeralPreviews ? (
              <CaptureField
                hint="Comma-separated wildcard host patterns, e.g. *.acme-staging.vercel.app."
                label="Preview host patterns"
              >
                <Input
                  onChange={(event) => setPreviewHostPatterns(event.target.value)}
                  placeholder="*.acme-staging.vercel.app"
                  value={previewHostPatterns}
                />
              </CaptureField>
            ) : null}
            <CaptureField
              hint="Encrypted via AWS KMS, injected strictly on matching hosts, and stripped on cross-origin redirects."
              label="Origin-scoped access headers (optional)"
            >
              <Select onValueChange={setHeaderPreset} value={headerPreset}>
                <SelectTrigger className={automationSelectClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">None</SelectItem>
                  <SelectItem value="vercel">{HEADER_PRESETS.vercel.label}</SelectItem>
                  <SelectItem value="cloudflare_access">
                    {HEADER_PRESETS.cloudflare_access.label}
                  </SelectItem>
                  <SelectItem value="custom">{HEADER_PRESETS.custom.label}</SelectItem>
                </SelectContent>
              </Select>
            </CaptureField>
          </div>

          {headerPreset !== 'none' && HEADER_PRESETS[headerPreset] ? (
            <div className="grid gap-4 rounded-md border bg-muted/30 p-4 md:grid-cols-2">
              <CaptureField
                hint="Exact or wildcard hosts where these headers may be sent (never forwarded elsewhere)."
                label="Allowed target hosts"
              >
                <Input
                  onChange={(event) => setHeaderHosts(event.target.value)}
                  placeholder="staging.acme.com, *.acme.vercel.app"
                  required
                  value={headerHosts}
                />
              </CaptureField>
              {headerPreset === 'custom' ? (
                <CaptureField hint="HTTP header name." label="Header name">
                  <Input
                    onChange={(event) => setCustomHeaderName(event.target.value)}
                    required
                    value={customHeaderName}
                  />
                </CaptureField>
              ) : null}
              {HEADER_PRESETS[headerPreset].headers.map((header) => (
                <CaptureField hint={header.hint} key={header.name} label={header.name}>
                  <Input
                    onChange={(event) =>
                      setHeaderValues((prev) => ({ ...prev, [header.name]: event.target.value }))
                    }
                    required
                    type="password"
                    value={headerValues[header.name] ?? ''}
                  />
                </CaptureField>
              ))}
            </div>
          ) : null}

          <CaptureError message={error} />
          <Button disabled={busy} type="submit">
            {busy ? 'Saving…' : 'Create environment profile'}
          </Button>
        </form>
      ) : null}

      <Disclosure
        className="rounded-card border p-4"
        onOpenChange={setRunnersOpened}
        open={runnersOpened}
      >
        <DisclosureTrigger>
          Private VPC runners
          {runnersQuery.data
            ? ` (${runners.filter((r) => r.status !== 'REVOKED').length} active)`
            : ''}{' '}
          — air-gapped staging behind your firewall
        </DisclosureTrigger>
        <DisclosureContent>
          <div className="mt-4 space-y-4">
            <p className="text-sm text-muted-foreground">
              Run <code>shots-runner</code> inside your private VPC. It polls outbound over TLS to
              your tenant-isolated Temporal queue with zero inbound firewall ports, blocks cloud
              metadata endpoints (<code>169.254.0.0/16</code>, <code>fd00:ec2::/32</code>)
              unconditionally, and fails closed so private environments never route through shared
              cloud browsers.
            </p>
            {runners.length > 0 ? (
              <Group>
                {runners.map((runner) => (
                  <Row key={runner.id}>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-medium">{runner.name}</span>
                          <Pill
                            tone={
                              runner.status === 'ONLINE'
                                ? 'green'
                                : runner.status === 'REVOKED'
                                  ? 'gray'
                                  : 'yellow'
                            }
                          >
                            {runner.status}
                          </Pill>
                        </div>
                        <p className="text-xs text-muted-foreground">
                          Queue: {runner.taskQueue} · Hosts: {runner.allowedHosts.join(', ')}
                          {runner.lastHeartbeatAt
                            ? ` · Heartbeat ${relativeTime(runner.lastHeartbeatAt)}`
                            : ' · Waiting for first heartbeat'}
                        </p>
                      </div>
                      {canManage && runner.status !== 'REVOKED' ? (
                        <ConfirmDialog
                          confirmLabel="Revoke runner"
                          description="Immediately invalidates this runner's bearer token and blocks future heartbeats."
                          destructive
                          onConfirm={async () => {
                            try {
                              await client.capture.revokePrivateRunner.mutate({ id: runner.id })
                              await refreshRunners()
                              return null
                            } catch (failure) {
                              return getErrorMessage(failure)
                            }
                          }}
                          title={`Revoke runner “${runner.name}”?`}
                          triggerLabel="Revoke"
                        />
                      ) : null}
                    </div>
                  </Row>
                ))}
              </Group>
            ) : null}
            {createdRunner ? (
              <Alert>
                <AlertDescription>
                  <div className="space-y-2 text-xs">
                    <p className="font-medium">
                      One-time runner token created for {createdRunner.runner.name} (shown once —
                      copy now):
                    </p>
                    <pre className="overflow-x-auto rounded bg-muted p-2 font-mono text-label">
                      {`docker run --rm -e SHOTS_API_URL="https://api.shots.so" \\\n  -e SHOTS_RUNNER_ID="${createdRunner.runner.id}" \\\n  -e SHOTS_RUNNER_TOKEN="${createdRunner.token}" \\\n  -e SHOTS_RUNNER_TASK_QUEUE="${createdRunner.runner.taskQueue}" \\\n  -e SHOTS_RUNNER_ALLOWED_HOSTS="${createdRunner.runner.allowedHosts.join(',')}" \\\n  -e TEMPORAL_ADDRESS="temporal.shots.so:7233" -e TEMPORAL_TLS="true" \\\n  ghcr.io/playbookmediallc/shots-runner:latest`}
                    </pre>
                  </div>
                </AlertDescription>
              </Alert>
            ) : null}
            {canManage ? (
              <form
                className="grid gap-3 md:grid-cols-3"
                onSubmit={(event) => {
                  event.preventDefault()
                  void handleRegisterRunner()
                }}
              >
                <CaptureField hint="e.g. vpc-us-east-staging" label="Runner name">
                  <Input
                    onChange={(event) => setRunnerName(event.target.value)}
                    placeholder="vpc-us-east-staging"
                    required
                    value={runnerName}
                  />
                </CaptureField>
                <CaptureField hint="Internal hosts allowed for capture." label="Allowed hosts">
                  <Input
                    onChange={(event) => setRunnerHosts(event.target.value)}
                    placeholder="staging.internal.acme, *.staging.internal.acme"
                    required
                    value={runnerHosts}
                  />
                </CaptureField>
                <CaptureField
                  hint="Optional private CIDRs (e.g. 10.20.0.0/16)."
                  label="Allowed CIDRs"
                >
                  <Input
                    onChange={(event) => setRunnerCidrs(event.target.value)}
                    placeholder="10.20.0.0/16"
                    value={runnerCidrs}
                  />
                </CaptureField>
                <div className="md:col-span-3 space-y-2">
                  <CaptureError message={runnerAction.error} />
                  <Button disabled={runnerAction.busy} size="sm" type="submit" variant="outline">
                    {runnerAction.busy ? 'Registering…' : 'Register private VPC runner'}
                  </Button>
                </div>
              </form>
            ) : null}
          </div>
        </DisclosureContent>
      </Disclosure>
    </Section>
  )
}
