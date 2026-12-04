'use client'

import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ConfirmDialog } from '@/components/settings/ConfirmDialog'
import { Group, Pill, Row } from '@/components/platform-ui'
import { Button } from '@/components/ui/button'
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
  captureSecretKindSchema,
  upsertCaptureSecretSchema,
  type CaptureConnection,
  type CaptureSecret,
} from '@/lib/api/contracts/capture'
import { useTRPC, useTRPCClient } from '@/lib/trpc/react'
import { CaptureError, CaptureField, useCaptureAction } from './capture-ui'
import { automationSelectClass } from './ConditionEditor'
import { relativeTime } from './workflow-ui'

const SECRET_KIND_LABELS: Record<CaptureSecret['kind'], string> = {
  password_totp: 'Test Account (Password + Optional TOTP)',
  clerk_token: 'Clerk Sign-In Token (Zero-Password)',
  supabase_admin: 'Supabase Admin Magic Link (Zero-Password)',
}

/** Write-only AWS KMS credential vault panel for zero-LLM-exposure automated sign-in. */
export function CaptureVaultPanel({
  canManage,
  connection,
  onChanged,
}: {
  canManage: boolean
  connection: CaptureConnection
  onChanged: () => Promise<void>
}) {
  const trpc = useTRPC()
  const client = useTRPCClient()
  const queryClient = useQueryClient()
  const [opened, setOpened] = useState(false)
  const secretsQuery = useQuery(
    trpc.capture.listSecrets.queryOptions({ id: connection.id }, { enabled: opened })
  )
  const { busy, error, run } = useCaptureAction()
  const discover = useCaptureAction()

  const [kind, setKind] = useState<CaptureSecret['kind']>('password_totp')
  const [label, setLabel] = useState('Staging demo account')
  const [kmsKeyId, setKmsKeyId] = useState(connection.kmsKeyId ?? '')

  // password_totp fields (write-only; wiped on submit)
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [totpUri, setTotpUri] = useState('')
  const [loginPath, setLoginPath] = useState('/login')
  const [usernameSelector, setUsernameSelector] = useState('input[type="email"], input[name="email"]')
  const [passwordSelector, setPasswordSelector] = useState('input[type="password"]')
  const [submitSelector, setSubmitSelector] = useState('button[type="submit"]')
  const [totpSelector, setTotpSelector] = useState('')

  // Tier-1 provider fields
  const [clerkSecretKey, setClerkSecretKey] = useState('')
  const [clerkUserId, setClerkUserId] = useState('')
  const [supabaseUrl, setSupabaseUrl] = useState('')
  const [supabaseServiceRoleKey, setSupabaseServiceRoleKey] = useState('')
  const [supabaseEmail, setSupabaseEmail] = useState('')

  const secrets = secretsQuery.data?.secrets ?? []

  const refresh = async () => {
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: trpc.capture.listSecrets.queryKey({ id: connection.id }),
      }),
      onChanged(),
    ])
  }

  const handleDiscover = () =>
    discover.run(async () => {
      const { loginRecipe } = await client.capture.discoverLoginRecipe.mutate({
        id: connection.id,
      })
      if (loginRecipe.loginPath) setLoginPath(loginRecipe.loginPath)
      if (loginRecipe.usernameSelector) setUsernameSelector(loginRecipe.usernameSelector)
      if (loginRecipe.passwordSelector) setPasswordSelector(loginRecipe.passwordSelector)
      if (loginRecipe.submitSelector) setSubmitSelector(loginRecipe.submitSelector)
      if (loginRecipe.totpSelector) setTotpSelector(loginRecipe.totpSelector)
    })

  const handleSave = () =>
    run(async () => {
      const payload = upsertCaptureSecretSchema.safeParse({
        connectionId: connection.id,
        kind,
        kmsKeyId: kmsKeyId.trim() || undefined,
        label: label.trim(),
        ...(kind === 'password_totp'
          ? {
              loginRecipe: {
                loginPath: loginPath.trim(),
                passwordSelector: passwordSelector.trim(),
                submitSelector: submitSelector.trim(),
                ...(totpSelector.trim() ? { totpSelector: totpSelector.trim() } : {}),
                usernameSelector: usernameSelector.trim(),
              },
              password,
              totpUri: totpUri.trim() || undefined,
              username: username.trim(),
            }
          : {}),
        ...(kind === 'clerk_token'
          ? { clerkSecretKey: clerkSecretKey.trim(), clerkUserId: clerkUserId.trim() }
          : {}),
        ...(kind === 'supabase_admin'
          ? {
              supabaseEmail: supabaseEmail.trim(),
              supabaseServiceRoleKey: supabaseServiceRoleKey.trim(),
              supabaseUrl: supabaseUrl.trim(),
            }
          : {}),
      })
      if (!payload.success) {
        throw new Error(payload.error.issues[0]?.message ?? 'Check the credential fields.')
      }
      await client.capture.upsertSecret.mutate(payload.data)
      // Wipe all secret inputs from browser state immediately after save.
      setPassword('')
      setTotpUri('')
      setClerkSecretKey('')
      setSupabaseServiceRoleKey('')
      await refresh()
    })

  return (
    <Disclosure
      className="mt-2 rounded-lg border bg-muted/20 p-3"
      onOpenChange={setOpened}
      open={opened}
    >
      <DisclosureTrigger>
        AWS KMS Credential Vault
        {secretsQuery.data ? ` (${secrets.length} stored — zero LLM exposure)` : ' (zero LLM exposure)'}
      </DisclosureTrigger>
      <DisclosureContent>
        {opened ? (
          <div className="mt-3 space-y-4">
            <p className="text-xs text-muted-foreground">
              Credentials are envelope-encrypted with AWS KMS (bound to this workspace and
              connection via EncryptionContext), never returned by any API, never logged, and typed
              directly by deterministic CDP outside any AI prompt.
            </p>

            {secrets.length > 0 ? (
              <Group>
                {secrets.map((secret) => (
                  <Row key={secret.id}>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="space-y-0.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-sm font-medium">{secret.label}</span>
                          <Pill tone="green">{SECRET_KIND_LABELS[secret.kind]}</Pill>
                          <Pill>Rev {secret.revision}</Pill>
                          {secret.kmsKeyId ? <Pill tone="blue">BYOK KMS</Pill> : null}
                        </div>
                        <p className="text-xs text-muted-foreground">
                          {secret.rotatedAt
                            ? `Rotated ${relativeTime(secret.rotatedAt)}`
                            : `Stored ${relativeTime(secret.createdAt)}`}
                        </p>
                      </div>
                      {canManage ? (
                        <ConfirmDialog
                          confirmLabel="Revoke secret"
                          description="Immediately deletes this encrypted test credential from the vault."
                          destructive
                          onConfirm={async () => {
                            try {
                              await client.capture.revokeSecret.mutate({
                                connectionId: connection.id,
                                secretId: secret.id,
                              })
                              await refresh()
                              return null
                            } catch (failure) {
                              return getErrorMessage(failure)
                            }
                          }}
                          title={`Revoke “${secret.label}”?`}
                          triggerLabel="Revoke"
                        />
                      ) : null}
                    </div>
                  </Row>
                ))}
              </Group>
            ) : null}

            {canManage ? (
              <form
                className="space-y-3 rounded-md border bg-background p-4"
                onSubmit={(event) => {
                  event.preventDefault()
                  void handleSave()
                }}
              >
                <div className="grid gap-3 md:grid-cols-2">
                  <CaptureField label="Credential type">
                    <Select
                      onValueChange={(next) => setKind(next as CaptureSecret['kind'])}
                      value={kind}
                    >
                      <SelectTrigger className={automationSelectClass}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {captureSecretKindSchema.options.map((option) => (
                          <SelectItem key={option} value={option}>
                            {SECRET_KIND_LABELS[option]}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </CaptureField>
                  <CaptureField hint="Display label shown in audit logs." label="Label">
                    <Input
                      onChange={(event) => setLabel(event.target.value)}
                      required
                      value={label}
                    />
                  </CaptureField>
                </div>

                {kind === 'password_totp' ? (
                  <div className="space-y-3">
                    <div className="grid gap-3 md:grid-cols-2">
                      <CaptureField label="Test account username / email">
                        <Input
                          onChange={(event) => setUsername(event.target.value)}
                          placeholder="demo@staging.example.com"
                          required
                          value={username}
                        />
                      </CaptureField>
                      <CaptureField hint="Write-only; never readable after save." label="Password">
                        <Input
                          onChange={(event) => setPassword(event.target.value)}
                          required
                          type="password"
                          value={password}
                        />
                      </CaptureField>
                      <CaptureField
                        hint="Optional RFC 6238 otpauth://totp/... URI or Base32 secret for automated MFA."
                        label="TOTP MFA secret / URI (optional)"
                      >
                        <Input
                          onChange={(event) => setTotpUri(event.target.value)}
                          placeholder="otpauth://totp/App:demo?secret=..."
                          type="password"
                          value={totpUri}
                        />
                      </CaptureField>
                      <CaptureField hint="Relative path of the sign-in screen." label="Login path">
                        <Input
                          onChange={(event) => setLoginPath(event.target.value)}
                          required
                          value={loginPath}
                        />
                      </CaptureField>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      <Button
                        disabled={discover.busy}
                        onClick={() => void handleDiscover()}
                        size="sm"
                        type="button"
                        variant="outline"
                      >
                        {discover.busy ? 'Inspecting login form…' : 'Auto-detect login form'}
                      </Button>
                      <span className="text-xs text-muted-foreground">
                        Opens the login screen in an isolated browser to suggest CSS selectors.
                      </span>
                    </div>
                    <CaptureError message={discover.error} />
                    <div className="grid gap-3 md:grid-cols-2">
                      <CaptureField label="Username input selector">
                        <Input
                          onChange={(event) => setUsernameSelector(event.target.value)}
                          required
                          value={usernameSelector}
                        />
                      </CaptureField>
                      <CaptureField label="Password input selector">
                        <Input
                          onChange={(event) => setPasswordSelector(event.target.value)}
                          required
                          value={passwordSelector}
                        />
                      </CaptureField>
                      <CaptureField label="Submit button selector">
                        <Input
                          onChange={(event) => setSubmitSelector(event.target.value)}
                          required
                          value={submitSelector}
                        />
                      </CaptureField>
                      <CaptureField label="TOTP code input selector (optional)">
                        <Input
                          onChange={(event) => setTotpSelector(event.target.value)}
                          placeholder='input[autocomplete="one-time-code"]'
                          value={totpSelector}
                        />
                      </CaptureField>
                    </div>
                  </div>
                ) : null}

                {kind === 'clerk_token' ? (
                  <div className="grid gap-3 md:grid-cols-2">
                    <CaptureField
                      hint="Clerk Backend Secret Key (sk_test_... for staging). Mints 60s single-use sign-in tokens."
                      label="Clerk secret key"
                    >
                      <Input
                        onChange={(event) => setClerkSecretKey(event.target.value)}
                        required
                        type="password"
                        value={clerkSecretKey}
                      />
                    </CaptureField>
                    <CaptureField hint="Dedicated demo Clerk user ID (user_...)." label="Clerk user ID">
                      <Input
                        onChange={(event) => setClerkUserId(event.target.value)}
                        placeholder="user_2abc..."
                        required
                        value={clerkUserId}
                      />
                    </CaptureField>
                  </div>
                ) : null}

                {kind === 'supabase_admin' ? (
                  <div className="grid gap-3 md:grid-cols-3">
                    <CaptureField label="Supabase project URL">
                      <Input
                        onChange={(event) => setSupabaseUrl(event.target.value)}
                        placeholder="https://xyz.supabase.co"
                        required
                        value={supabaseUrl}
                      />
                    </CaptureField>
                    <CaptureField hint="Encrypted in AWS KMS." label="Service role key">
                      <Input
                        onChange={(event) => setSupabaseServiceRoleKey(event.target.value)}
                        required
                        type="password"
                        value={supabaseServiceRoleKey}
                      />
                    </CaptureField>
                    <CaptureField label="Dedicated demo email">
                      <Input
                        onChange={(event) => setSupabaseEmail(event.target.value)}
                        placeholder="demo@staging.example.com"
                        required
                        value={supabaseEmail}
                      />
                    </CaptureField>
                  </div>
                ) : null}

                <CaptureField
                  hint="Optional customer-managed AWS KMS Key ARN or alias for tenant BYOK envelope encryption."
                  label="AWS KMS Key ARN override (optional)"
                >
                  <Input
                    onChange={(event) => setKmsKeyId(event.target.value)}
                    placeholder="arn:aws:kms:us-east-1:123456789012:key/..."
                    value={kmsKeyId}
                  />
                </CaptureField>

                <CaptureError message={error} />
                <Button disabled={busy} size="sm" type="submit">
                  {busy ? 'Encrypting with AWS KMS…' : 'Store in AWS KMS vault'}
                </Button>
              </form>
            ) : null}
          </div>
        ) : null}
      </DisclosureContent>
    </Disclosure>
  )
}
