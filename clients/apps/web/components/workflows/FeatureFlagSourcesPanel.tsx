'use client'

import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ConfirmDialog } from '@/components/settings/ConfirmDialog'
import { Group, Pill, Row, Section } from '@/components/platform-ui'
import { Button } from '@/components/ui/button'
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
  captureEnvironmentSchema,
  createFeatureFlagSourceSchema,
  type CaptureConnection,
} from '@/lib/api/contracts/capture'
import { useTRPC, useTRPCClient } from '@/lib/trpc/react'
import { CAPTURE_ENVIRONMENTS } from '@/lib/workflows/capture'
import {
  CaptureError,
  CaptureField,
  EMPTY_OPTION,
  splitList,
  useCaptureAction,
} from './capture-ui'
import { automationSelectClass } from './ConditionEditor'
import { relativeTime } from './workflow-ui'

/** LaunchDarkly & PostHog feature-flag GA rollout webhook sources. */
export function FeatureFlagSourcesPanel({
  canManage,
  sources,
}: {
  canManage: boolean
  sources: { id: string; name: string }[]
}) {
  const trpc = useTRPC()
  const client = useTRPCClient()
  const queryClient = useQueryClient()
  const listQuery = useQuery(trpc.capture.listFeatureFlagSources.queryOptions())
  const { busy, error, run } = useCaptureAction()

  const [provider, setProvider] = useState<'launchdarkly' | 'posthog'>('launchdarkly')
  const [name, setName] = useState('')
  const [environment, setEnvironment] = useState<CaptureConnection['environment']>('production')
  const [sourceAppId, setSourceAppId] = useState('')
  const [signingSecret, setSigningSecret] = useState('')
  const [tags, setTags] = useState('')

  const items = listQuery.data?.sources ?? []

  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: trpc.capture.listFeatureFlagSources.queryKey() })

  const handleCreate = () =>
    run(async () => {
      const parsed = createFeatureFlagSourceSchema.safeParse({
        environment,
        flagTagFilter: splitList(tags),
        name: name.trim(),
        provider,
        signingSecret: signingSecret.trim(),
        sourceAppId: sourceAppId || undefined,
      })
      if (!parsed.success) {
        throw new Error(parsed.error.issues[0]?.message ?? 'Check the feature-flag source form.')
      }
      await client.capture.createFeatureFlagSource.mutate(parsed.data)
      setName('')
      setSigningSecret('')
      setTags('')
      await refresh()
    })

  return (
    <Section
      description="Trigger fresh authenticated captures and marketing drafts when a feature flag reaches 100% GA rollout in LaunchDarkly or PostHog—even when code merged weeks earlier."
      title="Feature-flag rollout triggers"
    >
      {items.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          No feature-flag sources connected yet. Add LaunchDarkly or PostHog below to watch 100%
          rollouts.
        </p>
      ) : (
        <Group>
          {items.map((item) => (
            <Row key={item.id}>
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="text-ui-lg text-foreground">{item.name}</h3>
                    <Pill tone="blue">
                      {item.provider === 'launchdarkly' ? 'LaunchDarkly' : 'PostHog'}
                    </Pill>
                    <Pill>{CAPTURE_ENVIRONMENTS[item.environment]}</Pill>
                  </div>
                  <p className="text-xs text-muted-foreground">
                    Webhook endpoint: <code>{item.webhookPath}</code> · Added{' '}
                    {relativeTime(item.createdAt)}
                  </p>
                </div>
                {canManage ? (
                  <ConfirmDialog
                    confirmLabel="Remove"
                    description="Stops accepting signed rollout webhooks from this feature-flag source."
                    destructive
                    onConfirm={async () => {
                      try {
                        await client.capture.deleteFeatureFlagSource.mutate({ id: item.id })
                        await refresh()
                        return null
                      } catch (failure) {
                        return getErrorMessage(failure)
                      }
                    }}
                    title={`Remove “${item.name}”?`}
                    triggerLabel="Remove"
                  />
                ) : null}
              </div>
            </Row>
          ))}
        </Group>
      )}

      {canManage ? (
        <form
          className="space-y-4 rounded-lg border p-5"
          onSubmit={(event) => {
            event.preventDefault()
            void handleCreate()
          }}
        >
          <h3 className="font-medium">Connect LaunchDarkly or PostHog</h3>
          <div className="grid gap-4 md:grid-cols-2">
            <CaptureField label="Provider">
              <Select
                onValueChange={(next) => setProvider(next as 'launchdarkly' | 'posthog')}
                value={provider}
              >
                <SelectTrigger className={automationSelectClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="launchdarkly">LaunchDarkly (X-LD-Signature)</SelectItem>
                  <SelectItem value="posthog">PostHog (X-PostHog-Signature)</SelectItem>
                </SelectContent>
              </Select>
            </CaptureField>
            <CaptureField hint="Label shown in your workspace." label="Name">
              <Input
                onChange={(event) => setName(event.target.value)}
                placeholder="Production LaunchDarkly"
                required
                value={name}
              />
            </CaptureField>
            <CaptureField label="Environment">
              <Select
                onValueChange={(next) =>
                  setEnvironment(next as CaptureConnection['environment'])
                }
                value={environment}
              >
                <SelectTrigger className={automationSelectClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {captureEnvironmentSchema.options.map((env) => (
                    <SelectItem key={env} value={env}>
                      {CAPTURE_ENVIRONMENTS[env]}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </CaptureField>
            <CaptureField hint="Repository workflows to trigger on 100% rollout." label="Repository">
              <Select
                onValueChange={(next) => setSourceAppId(next === EMPTY_OPTION ? '' : next)}
                value={sourceAppId || EMPTY_OPTION}
              >
                <SelectTrigger className={automationSelectClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={EMPTY_OPTION}>Select a repository…</SelectItem>
                  {sources.map((source) => (
                    <SelectItem key={source.id} value={source.id}>
                      {source.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </CaptureField>
            <CaptureField
              hint="Webhook HMAC-SHA256 signing secret (at least 16 characters), encrypted via AWS KMS."
              label="Webhook signing secret"
            >
              <Input
                onChange={(event) => setSigningSecret(event.target.value)}
                required
                type="password"
                value={signingSecret}
              />
            </CaptureField>
            <CaptureField
              hint="Optional comma-separated flag tags to watch (e.g. launch, marketing)."
              label="Flag tag filter (optional)"
            >
              <Input
                onChange={(event) => setTags(event.target.value)}
                placeholder="launch, marketing"
                value={tags}
              />
            </CaptureField>
          </div>
          <CaptureError message={error} />
          <Button disabled={busy} size="sm" type="submit">
            {busy ? 'Saving…' : 'Add feature-flag source'}
          </Button>
        </form>
      ) : null}
    </Section>
  )
}
