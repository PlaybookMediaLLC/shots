'use client'

import { useState } from 'react'
import { ConfirmDialog } from '@/components/settings/ConfirmDialog'
import { Group, Pill, Row, Section } from '@/components/platform-ui'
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
  captureAuthStrategySchema,
  captureConnectionCreateSchema,
  captureEnvironmentSchema,
  captureRuntimeProviderSchema,
  updateCaptureConnectionSchema,
  type CaptureAuthStrategy,
  type CaptureConnection,
  type CaptureConnectStart,
  type CaptureRuntimeProvider,
  type EnvironmentProfile,
} from '@/lib/api/contracts/capture'
import { captureFailureMessage } from '@/lib/tenant/surface-freshness'
import { useTRPCClient } from '@/lib/trpc/react'
import {
  CAPTURE_AUTH_STRATEGIES,
  CAPTURE_CONNECTION_STATUS,
  CAPTURE_ENVIRONMENTS,
  CAPTURE_RUNTIME_PROVIDERS,
  captureConnectionInput,
  type CaptureConnectionForm,
} from '@/lib/workflows/capture'
import { CaptureError, CaptureField, EMPTY_OPTION, useCaptureAction } from './capture-ui'
import { CaptureEmailAuthPanel } from './CaptureEmailAuthPanel'
import { SignInPanel } from './CaptureSignInPanel'
import { CaptureVaultPanel } from './CaptureVaultPanel'
import { automationSelectClass } from './ConditionEditor'
import { relativeTime } from './workflow-ui'

const blankConnection: CaptureConnectionForm = {
  assignTestEmail: false,
  authStrategy: 'live_view',
  bootstrapSecret: '',
  bootstrapUrl: '',
  environment: 'staging',
  environmentProfileId: '',
  expectedAccount: '',
  hosts: '',
  identitySelector: '',
  kmsKeyId: '',
  loginHosts: '',
  name: '',
  origin: '',
  protectedPath: '',
  runtimeProvider: 'browserbase',
  sourceAppId: '',
}

function ConnectionRow({
  canManage,
  connection,
  environments,
  onChanged,
  sourceName,
}: {
  canManage: boolean
  connection: CaptureConnection
  environments: EnvironmentProfile[]
  onChanged: () => Promise<void>
  sourceName?: string
}) {
  const client = useTRPCClient()
  // The sign-in link is a bearer credential: it lives here only, and goes when finished.
  const [start, setStart] = useState<CaptureConnectStart | null>(null)
  const [editing, setEditing] = useState(false)
  const [editName, setEditName] = useState(connection.name)
  const [editHosts, setEditHosts] = useState(connection.hosts.join(', '))
  const [editLoginHosts, setEditLoginHosts] = useState(connection.loginHosts.join(', '))
  const [editProtectedPath, setEditProtectedPath] = useState(connection.protectedPath)
  const [editIdentitySelector, setEditIdentitySelector] = useState(connection.identitySelector)
  const [editRuntime, setEditRuntime] = useState<CaptureRuntimeProvider>(
    connection.runtimeProvider ?? 'browserbase'
  )
  const [editAuthStrategy, setEditAuthStrategy] = useState<CaptureAuthStrategy>(
    connection.authStrategy ?? 'live_view'
  )
  const [editEnvProfileId, setEditEnvProfileId] = useState(connection.environmentProfileId ?? '')
  const [editKmsKeyId, setEditKmsKeyId] = useState(connection.kmsKeyId ?? '')

  const { busy, error, run } = useCaptureAction()
  const status = CAPTURE_CONNECTION_STATUS[connection.status]
  const finishing = connection.connectPhase === 'FINISHING'
  const open = connection.connectPhase === 'OPEN' && connection.status !== 'REVOKED'
  const connect = () =>
    run(async () => {
      setStart(await client.capture.connect.mutate({ id: connection.id }))
      await onChanged()
    })
  const refresh = () =>
    run(async () => {
      setStart(await client.capture.refreshConnect.mutate({ id: connection.id }))
      await onChanged()
    })
  const finish = (intentId: string) =>
    run(async () => {
      await client.capture.finishConnect.mutate({ id: connection.id, intentId })
      setStart(null)
      await onChanged()
    })
  const bootstrap = () =>
    run(async () => {
      await client.capture.bootstrapConnection.mutate({ id: connection.id })
      await onChanged()
    })
  const saveEdit = () =>
    run(async () => {
      const patch = updateCaptureConnectionSchema.safeParse({
        authStrategy: editAuthStrategy,
        environmentProfileId: editEnvProfileId,
        hosts: editHosts.split(/[\s,]+/).filter(Boolean),
        identitySelector: editIdentitySelector.trim(),
        kmsKeyId: editKmsKeyId.trim(),
        loginHosts: editLoginHosts.split(/[\s,]+/).filter(Boolean),
        name: editName.trim(),
        protectedPath: editProtectedPath.trim(),
        runtimeProvider: editRuntime,
      })
      if (!patch.success) {
        throw new Error(patch.error.issues[0]?.message ?? 'Check the connection settings.')
      }
      await client.capture.updateConnection.mutate({ id: connection.id, ...patch.data })
      setEditing(false)
      await onChanged()
    })
  return (
    <Row>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-ui-lg text-foreground">{connection.name}</h3>
            <Pill tone={status.tone}>{status.label}</Pill>
            <Pill>{CAPTURE_ENVIRONMENTS[connection.environment]}</Pill>
            {connection.runtimeProvider ? (
              <Pill tone="blue">{CAPTURE_RUNTIME_PROVIDERS[connection.runtimeProvider]}</Pill>
            ) : null}
            {connection.hasBrowserbaseContext ? (
              <Pill tone="green">Persistent Context</Pill>
            ) : null}
            {connection.authStrategy && connection.authStrategy !== 'live_view' ? (
              <Pill>{CAPTURE_AUTH_STRATEGIES[connection.authStrategy]}</Pill>
            ) : null}
            {connection.kmsKeyId ? <Pill tone="blue">BYOK AWS KMS</Pill> : null}
            {connection.hasAccessHeaders ? <Pill tone="green">Access Headers</Pill> : null}
          </div>
          <p className="truncate text-xs text-muted-foreground">
            {connection.origin} · {sourceName ?? 'No repository'} · {connection.expectedAccount}
          </p>
          {connection.validatedAt ? (
            <p className="text-xs text-muted-foreground">
              Session checked {relativeTime(connection.validatedAt)}
            </p>
          ) : null}
        </div>
        {canManage && connection.status !== 'REVOKED' ? (
          <div className="flex flex-wrap gap-2">
            <Button
              disabled={busy}
              onClick={() => setEditing((prev) => !prev)}
              type="button"
              variant="outline"
            >
              {editing ? 'Close edit' : 'Edit'}
            </Button>
            {open && !start ? (
              <Button
                disabled={busy}
                onClick={() => void refresh()}
                type="button"
                variant="outline"
              >
                Resume sign-in
              </Button>
            ) : null}
            <Button
              disabled={busy || finishing}
              onClick={() => void connect()}
              type="button"
              variant="outline"
            >
              {open ? 'Start over' : connection.status === 'CONNECTING' ? 'Connect' : 'Reconnect'}
            </Button>
            {connection.hasBootstrap ? (
              <Button
                disabled={busy || finishing}
                onClick={() => void bootstrap()}
                type="button"
                variant="outline"
              >
                Refresh via bootstrap
              </Button>
            ) : null}
            <ConfirmDialog
              confirmLabel="Revoke"
              description="Deletes the stored session and cancels this connection's waiting captures. Signing in again needs a new connection."
              destructive
              onConfirm={async () => {
                try {
                  await client.capture.revokeConnection.mutate({ id: connection.id })
                  setStart(null)
                  await onChanged()
                  return null
                } catch (failure) {
                  return getErrorMessage(failure)
                }
              }}
              title={`Revoke “${connection.name}”?`}
              triggerLabel="Revoke"
            />
          </div>
        ) : null}
      </div>
      {editing && canManage ? (
        <form
          className="mt-3 space-y-3 rounded-lg border bg-muted/20 p-4"
          onSubmit={(event) => {
            event.preventDefault()
            void saveEdit()
          }}
        >
          <p className="text-xs text-muted-foreground">
            Update hosts, runtime, environment profile, or AWS KMS key in place. Changing approved
            hosts rotates session generation automatically. Origin and expected account stay locked.
          </p>
          <div className="grid gap-3 md:grid-cols-2">
            <CaptureField label="Connection name">
              <Input
                onChange={(event) => setEditName(event.target.value)}
                required
                value={editName}
              />
            </CaptureField>
            <CaptureField label="Browser runtime">
              <Select
                onValueChange={(next) => setEditRuntime(next as CaptureRuntimeProvider)}
                value={editRuntime}
              >
                <SelectTrigger className={automationSelectClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {captureRuntimeProviderSchema.options.map((opt) => (
                    <SelectItem key={opt} value={opt}>
                      {CAPTURE_RUNTIME_PROVIDERS[opt]}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </CaptureField>
            <CaptureField label="Environment profile">
              <Select
                onValueChange={(next) => setEditEnvProfileId(next === EMPTY_OPTION ? '' : next)}
                value={editEnvProfileId || EMPTY_OPTION}
              >
                <SelectTrigger className={automationSelectClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={EMPTY_OPTION}>None</SelectItem>
                  {environments.map((env) => (
                    <SelectItem key={env.id} value={env.id}>
                      {env.name} ({env.slug})
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </CaptureField>
            <CaptureField label="Auth recovery strategy">
              <Select
                onValueChange={(next) => setEditAuthStrategy(next as CaptureAuthStrategy)}
                value={editAuthStrategy}
              >
                <SelectTrigger className={automationSelectClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {captureAuthStrategySchema.options.map((opt) => (
                    <SelectItem key={opt} value={opt}>
                      {CAPTURE_AUTH_STRATEGIES[opt]}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </CaptureField>
            <CaptureField label="Approved hosts">
              <Input
                onChange={(event) => setEditHosts(event.target.value)}
                required
                value={editHosts}
              />
            </CaptureField>
            <CaptureField label="Sign-in hosts">
              <Input
                onChange={(event) => setEditLoginHosts(event.target.value)}
                value={editLoginHosts}
              />
            </CaptureField>
            <CaptureField label="Protected path">
              <Input
                onChange={(event) => setEditProtectedPath(event.target.value)}
                required
                value={editProtectedPath}
              />
            </CaptureField>
            <CaptureField label="Account element selector (optional)">
              <Input
                onChange={(event) => setEditIdentitySelector(event.target.value)}
                value={editIdentitySelector}
              />
            </CaptureField>
            <CaptureField
              hint="Optional tenant BYOK AWS KMS Key ARN or alias."
              label="AWS KMS Key ID (optional)"
            >
              <Input
                onChange={(event) => setEditKmsKeyId(event.target.value)}
                placeholder="arn:aws:kms:us-east-1:123456789012:key/..."
                value={editKmsKeyId}
              />
            </CaptureField>
          </div>
          <div className="flex gap-2">
            <Button disabled={busy} size="sm" type="submit">
              {busy ? 'Saving…' : 'Save changes'}
            </Button>
            <Button onClick={() => setEditing(false)} size="sm" type="button" variant="outline">
              Cancel
            </Button>
          </div>
        </form>
      ) : null}
      {start && open ? (
        <SignInPanel
          busy={busy}
          onFinish={() => void finish(start.intentId)}
          onRefresh={() => void refresh()}
          start={start}
        />
      ) : null}
      {finishing ? (
        <p className="text-sm text-muted-foreground" role="status">
          Checking your account in the private browser, then checking that a fresh browser can
          restore the sign-in. This updates on its own.
        </p>
      ) : null}
      {connection.discoveredRoutes?.length ? (
        <div className="space-y-2 pt-1">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs font-medium text-muted-foreground">
              Discovered routes from sign-in ({connection.discoveredRoutes.length})
            </p>
            {canManage ? (
              <Button
                disabled={busy}
                onClick={() =>
                  void run(async () => {
                    await client.capture.batchCreateSurfaces.mutate({
                      connectionId: connection.id,
                      routes: (connection.discoveredRoutes ?? []).slice(0, 10),
                    })
                    await onChanged()
                  })
                }
                size="sm"
                type="button"
                variant="outline"
              >
                {busy ? 'Creating…' : 'Create pages & draft recipes'}
              </Button>
            ) : null}
          </div>
          <div className="flex flex-wrap gap-1.5">
            {connection.discoveredRoutes.slice(0, 12).map((route) => (
              <Pill key={route.path}>
                {route.label} ({route.path})
              </Pill>
            ))}
          </div>
        </div>
      ) : null}
      {connection.failureCode && !finishing ? (
        <p className="text-sm text-destructive">{captureFailureMessage(connection.failureCode)}</p>
      ) : null}
      {connection.status !== 'REVOKED' ? (
        <>
          <CaptureVaultPanel canManage={canManage} connection={connection} onChanged={onChanged} />
          <CaptureEmailAuthPanel
            canManage={canManage}
            connection={connection}
            onChanged={onChanged}
          />
        </>
      ) : null}
      <CaptureError message={error} />
    </Row>
  )
}

function ConnectionForm({
  environments,
  onChanged,
  sources,
}: {
  environments: EnvironmentProfile[]
  onChanged: () => Promise<void>
  sources: { id: string; name: string }[]
}) {
  const client = useTRPCClient()
  const [form, setForm] = useState(blankConnection)
  const { busy, error, run } = useCaptureAction()
  const set = (
    key: Exclude<
      keyof CaptureConnectionForm,
      'assignTestEmail' | 'runtimeProvider' | 'authStrategy'
    >,
    value: string
  ) => setForm((old) => ({ ...old, [key]: value }))
  const text = (
    key: Exclude<
      keyof CaptureConnectionForm,
      'assignTestEmail' | 'runtimeProvider' | 'authStrategy'
    >,
    label: string,
    hint: string,
    required = true
  ) => (
    <CaptureField hint={hint} label={label}>
      <Input
        onChange={(event) => set(key, event.target.value)}
        required={required}
        value={form[key] ?? ''}
      />
    </CaptureField>
  )
  const submit = () =>
    run(async () => {
      const input = captureConnectionCreateSchema.safeParse(captureConnectionInput(form))
      if (!input.success) throw new Error(input.error.issues[0]?.message ?? 'Check this form.')
      await client.capture.createConnection.mutate(input.data)
      setForm(blankConnection)
      await onChanged()
    })
  return (
    <form
      className="space-y-4 rounded-lg border p-5"
      onSubmit={(event) => {
        event.preventDefault()
        void submit()
      }}
    >
      <h3 className="font-medium">Add a connection</h3>
      <p className="text-sm text-muted-foreground">
        Use a dedicated demo or staging test account with least-privilege access. Browserbase
        provisions a dedicated persistent context encrypted with AWS KMS so sessions survive across
        deployments.
      </p>
      <div className="grid gap-4 md:grid-cols-2">
        {text('name', 'Name', 'Shown in this workspace only.')}
        <CaptureField
          hint="Captures after a deployment run only for this environment."
          label="Environment"
        >
          <Select
            onValueChange={(next) => set('environment', next === EMPTY_OPTION ? '' : next)}
            value={form.environment || EMPTY_OPTION}
          >
            <SelectTrigger className={automationSelectClass}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {captureEnvironmentSchema.options.map((environment) => (
                <SelectItem key={environment} value={environment}>
                  {CAPTURE_ENVIRONMENTS[environment]}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </CaptureField>
        <CaptureField
          hint="Browserbase provisions a persistent context; Private VPC Runner runs inside your firewall."
          label="Browser runtime"
        >
          <Select
            onValueChange={(next) =>
              setForm((old) => ({ ...old, runtimeProvider: next as CaptureRuntimeProvider }))
            }
            value={form.runtimeProvider ?? 'browserbase'}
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
          hint="Optional profile supplying preview host patterns and origin-scoped access headers."
          label="Environment profile"
        >
          <Select
            onValueChange={(next) => set('environmentProfileId', next === EMPTY_OPTION ? '' : next)}
            value={form.environmentProfileId || EMPTY_OPTION}
          >
            <SelectTrigger className={automationSelectClass}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={EMPTY_OPTION}>None</SelectItem>
              {environments.map((env) => (
                <SelectItem key={env.id} value={env.id}>
                  {env.name} ({CAPTURE_RUNTIME_PROVIDERS[env.runtimeProvider]})
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </CaptureField>
        <CaptureField hint="Whose deployments this connection captures." label="Repository">
          <Select
            onValueChange={(next) => set('sourceAppId', next === EMPTY_OPTION ? '' : next)}
            value={form.sourceAppId || EMPTY_OPTION}
          >
            <SelectTrigger className={automationSelectClass}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={EMPTY_OPTION}>None: test and manual captures only</SelectItem>
              {sources.map((source) => (
                <SelectItem key={source.id} value={source.id}>
                  {source.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </CaptureField>
        <CaptureField
          hint="How Shots restores an expired session automatically (can also add Vault credentials after creation)."
          label="Auth recovery strategy"
        >
          <Select
            onValueChange={(next) =>
              setForm((old) => ({ ...old, authStrategy: next as CaptureAuthStrategy }))
            }
            value={form.authStrategy ?? 'live_view'}
          >
            <SelectTrigger className={automationSelectClass}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {captureAuthStrategySchema.options.map((option) => (
                <SelectItem key={option} value={option}>
                  {CAPTURE_AUTH_STRATEGIES[option]}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </CaptureField>
        {text('origin', 'App address', 'https://staging.example.com, with no path.')}
        {text(
          'hosts',
          'Approved hosts',
          'The app, its API and its CDN, separated by commas. staging.example.com or *.example.com.'
        )}
        {text(
          'loginHosts',
          'Sign-in hosts',
          'Only if sign-in happens elsewhere, such as accounts.example.com.',
          false
        )}
        {text(
          'protectedPath',
          'Protected path',
          'A page only a signed-in user reaches: /dashboard.'
        )}
        <CaptureField
          hint="Shots makes a test address that receives the app’s one-time sign-in emails, so Shots can sign in again by itself. Not for SSO, MFA, or password sign-in."
          label="Sign-in by email"
        >
          <span className="flex items-center gap-2 text-sm font-normal">
            <Checkbox
              checked={form.assignTestEmail ?? false}
              onCheckedChange={(checked) =>
                setForm((old) => ({
                  ...old,
                  assignTestEmail: checked === true,
                  expectedAccount: '',
                }))
              }
            />
            Use a Shots test email address
          </span>
        </CaptureField>
        {form.assignTestEmail
          ? null
          : text(
              'expectedAccount',
              'Expected account text',
              'What the signed-in account shows, such as demo@example.com.'
            )}
        {text(
          'identitySelector',
          'Account element (optional)',
          'Leave empty and Shots looks for the account’s email in the app’s header or navigation; the expected account must then be that email. Or give the CSS selector of what shows it: [data-testid=account-email].',
          false
        )}
        {text(
          'kmsKeyId',
          'AWS KMS Key ARN override (optional)',
          'Optional customer-managed AWS KMS Key ARN or alias for tenant BYOK encryption.',
          false
        )}
        {text(
          'bootstrapUrl',
          'Session bootstrap URL (optional)',
          'An https endpoint on an approved host that returns short-lived demo session cookies/localStorage for unattended renewal.',
          false
        )}
        {form.bootstrapUrl?.trim() ? (
          <CaptureField
            hint="HMAC-SHA256 signing secret (at least 16 characters), encrypted via AWS KMS and never shown again."
            label="Bootstrap signing secret"
          >
            <Input
              onChange={(event) => set('bootstrapSecret', event.target.value)}
              required
              type="password"
              value={form.bootstrapSecret ?? ''}
            />
          </CaptureField>
        ) : null}
      </div>
      <Disclosure>
        <DisclosureTrigger className="text-xs font-medium text-muted-foreground hover:text-foreground">
          Need a Better Auth, Clerk, or Supabase session bootstrap snippet?
        </DisclosureTrigger>
        <DisclosureContent className="mt-2 space-y-2 rounded-md border bg-muted/20 p-3 text-xs">
          <p className="text-muted-foreground">
            Verify <code className="font-mono">X-Shots-Signature</code> with HMAC-SHA256 over the
            timestamp and raw body, then mint a short-lived demo session (Better Auth{' '}
            <code className="font-mono">auth.api.signInEmail</code>, Clerk Sign-In Token, or
            Supabase <code className="font-mono">generateLink</code>) and return cookies:
          </p>
          <pre className="overflow-x-auto rounded bg-background p-2 font-mono text-[11px]">{`// POST /api/internal/shots-bootstrap (staging only)
const sig = crypto.createHmac('sha256', process.env.SHOTS_BOOTSTRAP_SECRET!)
  .update(req.headers.get('x-shots-timestamp') + '.' + rawBody).digest('hex')
// Return { cookies: [{ name, value, domain, path: '/', httpOnly: true, secure: true }] }`}</pre>
        </DisclosureContent>
      </Disclosure>
      <p className="text-xs text-muted-foreground">
        A connection&apos;s address and account never change: new access needs a new connection.
      </p>
      <CaptureError message={error} />
      <Button disabled={busy} type="submit">
        {busy ? 'Saving…' : 'Add connection'}
      </Button>
    </form>
  )
}

/** The apps Shots can sign in to, and the sign-in itself. */
export function CaptureConnections({
  canManage,
  connections,
  environments = [],
  onChanged,
  sources,
}: {
  canManage: boolean
  connections: CaptureConnection[]
  environments?: EnvironmentProfile[]
  onChanged: () => Promise<void>
  sources: { id: string; name: string }[]
}) {
  return (
    <Section
      title="Connections & test accounts"
      description="Sign in once via Browserbase Live View, store write-only test credentials in the AWS KMS vault, or connect Clerk / Supabase / signed bootstrap endpoints for unattended session renewal."
    >
      {connections.length === 0 ? (
        <p className="text-sm text-muted-foreground">No connections yet.</p>
      ) : (
        <Group>
          {connections.map((connection) => (
            <ConnectionRow
              canManage={canManage}
              connection={connection}
              environments={environments}
              key={connection.id}
              onChanged={onChanged}
              sourceName={sources.find((source) => source.id === connection.sourceAppId)?.name}
            />
          ))}
        </Group>
      )}
      {canManage ? (
        <ConnectionForm environments={environments} onChanged={onChanged} sources={sources} />
      ) : null}
    </Section>
  )
}
