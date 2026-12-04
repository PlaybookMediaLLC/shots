import assert from 'node:assert/strict'
import { createHash, randomBytes, randomUUID } from 'node:crypto'
import { test } from 'node:test'
import { z } from 'zod'
import { getTotpCode } from './e2e/framework/totp'
import {
  founderHubSettingsSchema,
  founderHubSettingsProfileSchema,
} from 'screenshot-studio-backend-sdk'

test('Founder Hub PKCE, rotation, identity, and revocation use the real Shots backend', async (t) => {
  process.env.PUBLISHING_API_URL = z.url().parse(process.env.FOUNDER_HUB_TEST_API_URL)
  const { auth } = await import('../lib/auth/server')
  const { requireFounderHubAccess } = await import('../lib/auth/founder-hub')
  const { serviceBackend } = await import('../lib/backend/sdk')
  const serviceToken = z.string().min(32).parse(process.env.SHOTS_AUTH_SERVICE_TOKEN)
  const accessHeaders = (token: string) =>
    new Headers({
      authorization: `Bearer ${token}`,
      'x-shots-founder-hub-service': serviceToken,
    })
  const origin = process.env.BETTER_AUTH_URL ?? 'http://localhost:3000'
  const email = `founder-hub-${randomUUID()}@example.test`
  const password = randomBytes(24).toString('base64url')
  const signup = await auth.handler(
    new Request(`${origin}/api/auth/sign-up/email`, {
      method: 'POST',
      headers: { 'content-type': 'application/json', origin },
      body: JSON.stringify({ email, password, name: 'Founder Hub integration' }),
    })
  )
  assert.equal(signup.status, 200)
  const user = z.object({ user: z.object({ id: z.string() }) }).parse(await signup.json()).user
  t.after(async () => {
    const signin = await auth.handler(
      new Request(`${origin}/api/auth/sign-in/email`, {
        method: 'POST',
        headers: { 'content-type': 'application/json', origin },
        body: JSON.stringify({ email, password }),
      })
    )
    assert.equal(signin.status, 200)
    let cookie = signin.headers
      .getSetCookie()
      .map((value) => value.split(';')[0])
      .join('; ')
    const withoutFactor = await fetch(`${origin}/api/v1/me/account-deletion`, {
      method: 'POST',
      headers: { cookie, origin, 'content-type': 'application/json' },
      body: JSON.stringify({ confirmation: email }),
    })
    assert.equal(withoutFactor.status, 403, 'account deletion still requires the second factor')
    const enabled = await auth.handler(
      new Request(`${origin}/api/auth/two-factor/enable`, {
        method: 'POST',
        headers: { cookie, origin, 'content-type': 'application/json' },
        body: JSON.stringify({ password }),
      })
    )
    assert.equal(enabled.status, 200)
    const setup = z.object({ totpURI: z.string() }).parse(await enabled.json())
    const verified = await auth.handler(
      new Request(`${origin}/api/auth/two-factor/verify-totp`, {
        method: 'POST',
        headers: { cookie, origin, 'content-type': 'application/json' },
        body: JSON.stringify({ code: getTotpCode(setup.totpURI) }),
      })
    )
    assert.equal(verified.status, 200)
    const refreshedCookies = verified.headers
      .getSetCookie()
      .map((value) => value.split(';')[0])
      .join('; ')
    if (refreshedCookies) cookie = refreshedCookies
    const cleanup = await fetch(`${origin}/api/v1/me/account-deletion`, {
      method: 'POST',
      headers: { cookie, origin, 'content-type': 'application/json' },
      body: JSON.stringify({ confirmation: email }),
    })
    assert.equal(cleanup.status, 202, 'fixture cleanup uses the durable account-deletion owner')
    const { accountDeletionStatusSchema } = await import('../lib/api/contracts/settings-platform')
    assert.equal(
      accountDeletionStatusSchema.parse(await cleanup.json()).request?.status,
      'REQUESTED'
    )
  })
  const cookie = signup.headers
    .getSetCookie()
    .map((value) => value.split(';')[0])
    .join('; ')
  assert.ok(cookie)
  const verifier = randomBytes(32).toString('base64url')
  const challenge = createHash('sha256').update(verifier).digest('base64url')
  const redirectURI = 'anarlog-dev://auth/callback'
  const state = randomUUID()
  const authorize = async (sessionCookie = cookie) => {
    const query = new URLSearchParams({
      client_id: 'shots-founder-hub',
      response_type: 'code',
      redirect_uri: redirectURI,
      scope: 'openid profile email offline_access founder-hub',
      state,
      code_challenge: challenge,
      code_challenge_method: 'S256',
    })
    const response = await auth.handler(
      new Request(`${origin}/api/auth/oauth2/authorize?${query}`, {
        headers: { cookie: sessionCookie, accept: 'application/json' },
      })
    )
    assert.equal(response.status, 200)
    const target = new URL(z.object({ url: z.string() }).parse(await response.json()).url)
    assert.equal(target.searchParams.get('state'), state)
    assert.ok(target.searchParams.get('code'))
    assert.equal(target.searchParams.get('iss'), `${origin}/api/auth`)
    return target.searchParams.get('code')!
  }
  const exchange = (body: Record<string, string>) =>
    auth.handler(
      new Request(`${origin}/api/auth/oauth2/token`, {
        method: 'POST',
        headers: { 'content-type': 'application/x-www-form-urlencoded' },
        body: new URLSearchParams({
          client_id: 'shots-founder-hub',
          resource: `${origin}/api/founder-hub`,
          ...body,
        }),
      })
    )
  const tokenSchema = z.object({
    access_token: z.string().min(1),
    refresh_token: z.string().min(1),
  })
  const code = await authorize()
  const grant = {
    grant_type: 'authorization_code',
    code,
    code_verifier: verifier,
    redirect_uri: redirectURI,
  }
  const issued = await exchange(grant)
  assert.equal(issued.status, 200)
  const tokens = tokenSchema.parse(await issued.json())
  assert.equal((await exchange(grant)).status, 401, 'authorization codes are single-use')
  const wrongPKCE = await exchange({
    ...grant,
    code: await authorize(),
    code_verifier: randomBytes(32).toString('base64url'),
  })
  assert.equal(wrongPKCE.status, 401)
  await assert.rejects(
    requireFounderHubAccess(new Headers({ authorization: `Bearer ${tokens.access_token}` })),
    (error: unknown) => error instanceof Error && 'status' in error && error.status === 403
  )
  await assert.rejects(
    requireFounderHubAccess(
      new Headers({
        authorization: `Bearer ${tokens.access_token}`,
        'x-shots-founder-hub-service': randomBytes(32).toString('hex'),
      })
    ),
    (error: unknown) => error instanceof Error && 'status' in error && error.status === 403
  )
  const headers = accessHeaders(tokens.access_token)
  const readSettings = async () =>
    founderHubSettingsSchema.parse(
      await (await fetch(`${origin}/api/founder-hub/settings`, { headers: { cookie } })).json()
    )
  const catalog = (await readSettings()).catalog
  const nativeValues: Record<string, unknown> = {
    lock_app: false,
    export_directory: '/tmp/exports',
    automation_markdown_export_directory: '/tmp/automation-exports',
    local_stt_model_path: '/tmp/test-model',
    automation_workflows: '[]',
    ...Object.fromEntries(
      Object.entries(catalog)
        .filter(([, definition]) => definition.readOnly)
        .map(([key]) => [key, null])
    ),
  }
  let version = 0
  for (const [key, value] of Object.entries(nativeValues)) {
    const before = (await readSettings()).profiles
    const body = JSON.stringify({
      deviceId: 'boundary-test',
      deviceName: 'Test desktop',
      baseVersion: version,
      values: { [key]: value },
    })
    const denied = await fetch(`${origin}/api/founder-hub/settings`, {
      method: 'PATCH',
      headers: { cookie, 'content-type': 'application/json', 'x-shots-founder-hub-native': 'true' },
      body,
    })
    assert.equal(denied.status, 403, `${key} requires native authority even with a forged header`)
    assert.deepEqual(
      (await readSettings()).profiles,
      before,
      `${key} changed the stored version or value`
    )
    const nativeHeaders = new Headers(headers)
    nativeHeaders.set('content-type', 'application/json')
    const saved = await fetch(`${origin}/api/founder-hub/settings`, {
      method: 'PATCH',
      headers: nativeHeaders,
      body,
    })
    assert.equal(saved.status, 200, `${key} should synchronize from the native app`)
    version = founderHubSettingsProfileSchema.parse(await saved.json()).version
  }
  const reset = await fetch(`${origin}/api/founder-hub/settings`, {
    method: 'PATCH',
    headers: { cookie, 'content-type': 'application/json' },
    body: JSON.stringify({
      deviceId: 'boundary-test',
      deviceName: 'Test desktop',
      baseVersion: version,
      values: { export_directory: '' },
    }),
  })
  assert.equal(reset.status, 200, 'the browser can reset a chosen export folder')
  const first = await requireFounderHubAccess(headers)
  assert.equal(first.user.id, user.id)
  assert.equal((await requireFounderHubAccess(headers)).accountUserId, first.accountUserId)
  const refreshed = await exchange({
    grant_type: 'refresh_token',
    refresh_token: tokens.refresh_token,
  })
  assert.equal(refreshed.status, 200)
  const rotated = tokenSchema.parse(await refreshed.json())
  assert.notEqual(rotated.refresh_token, tokens.refresh_token)
  assert.equal(
    (await requireFounderHubAccess(accessHeaders(rotated.access_token))).accountUserId,
    first.accountUserId
  )
  const gateway = z.url().parse(process.env.FOUNDER_HUB_GATEWAY_URL).replace(/\/$/, '')
  const syncFiles = `${gateway.replace(/\/cloud$/, '')}/sync/files`
  const gatewayTokenSchema = tokenSchema.extend({
    token_type: z.literal('bearer'),
    expires_in: z.number().int().positive(),
    expires_at: z.number().int().positive(),
    user: z.object({ id: z.uuid() }),
  })
  const gatewayExchange = await fetch(`${gateway}/auth/v1/token?grant_type=authorization_code`, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({
      code: await authorize(),
      code_verifier: verifier,
      redirect_uri: redirectURI,
    }),
  })
  assert.equal(gatewayExchange.status, 200)
  const installed = gatewayTokenSchema.parse(await gatewayExchange.json())
  assert.equal(installed.user.id, first.accountUserId)
  const gatewayHeaders = { authorization: `Bearer ${installed.access_token}` }
  const currentUser = await fetch(`${gateway}/auth/v1/user`, { headers: gatewayHeaders })
  assert.equal(currentUser.status, 200)
  assert.equal(z.object({ id: z.uuid() }).parse(await currentUser.json()).id, first.accountUserId)
  const workspaces = await fetch(`${gateway}/data/workspaces`, {
    headers: gatewayHeaders,
  })
  assert.equal(workspaces.status, 200, await workspaces.clone().text())
  assert.deepEqual(z.array(z.unknown()).parse(await workspaces.json()), [])
  const profile = await fetch(`${gateway}/data/profile`, {
    headers: gatewayHeaders,
  })
  assert.equal(profile.status, 200, await profile.clone().text())
  assert.equal(z.object({ id: z.uuid() }).parse(await profile.json()).id, first.accountUserId)
  const trialOffer = await fetch(`${gateway}/data/rpc/get_pro_trial_offer`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: '{}',
  })
  assert.equal(trialOffer.status, 200, await trialOffer.clone().text())
  assert.ok(z.enum(['personal_email', 'work_email']).parse(await trialOffer.json()))
  const foreignAccess = await fetch(`${gateway}/data/rpc/get_workspace_access`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: JSON.stringify({ p_workspace_id: randomUUID() }),
  })
  assert.equal(foreignAccess.status, 403, await foreignAccess.clone().text())
  assert.equal(z.object({ code: z.string() }).parse(await foreignAccess.json()).code, '42501')
  const object = `${first.accountUserId}/integration.png`
  const foreignObject = `${randomUUID()}/integration.png`
  const png = Buffer.from(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aRZ8AAAAASUVORK5CYII=',
    'base64'
  )
  const beginPayload = JSON.stringify({
    bucket: 'profile-avatars',
    key: object,
    contentType: 'image/png',
    size: png.length,
  })
  const began = await fetch(`${syncFiles}/begin`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: beginPayload,
  })
  assert.equal(began.status, 200, await began.clone().text())
  const { token: uploadToken } = z
    .object({ token: z.string().regex(/^[a-f0-9]{64}$/), expiresAt: z.string() })
    .parse(await began.json())
  const beforeCompleteDownload = await fetch(`${syncFiles}/download`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: JSON.stringify({ bucket: 'profile-avatars', key: object }),
  })
  assert.equal(beforeCompleteDownload.status, 404)
  const invalidUploadToken = await fetch(`${syncFiles}/uploads/status`, {
    method: 'POST',
    headers: { 'x-upload-token': 'not-a-valid-token' },
  })
  assert.equal(invalidUploadToken.status, 401)
  const uploadHeaders = { 'x-upload-token': uploadToken }
  const initialStatus = await fetch(`${syncFiles}/uploads/status`, {
    method: 'POST',
    headers: uploadHeaders,
  })
  assert.equal(initialStatus.status, 200, await initialStatus.clone().text())
  assert.deepEqual(
    z
      .object({
        status: z.string(),
        size: z.number(),
        chunkSize: z.literal(6 * 1024 * 1024),
        parts: z.array(z.unknown()),
      })
      .parse(await initialStatus.json()),
    { status: 'active', size: png.length, chunkSize: 6 * 1024 * 1024, parts: [] }
  )
  const partGrant = await fetch(`${syncFiles}/uploads/part`, {
    method: 'POST',
    headers: { ...uploadHeaders, 'content-type': 'application/json' },
    body: JSON.stringify({ number: 1 }),
  })
  assert.equal(partGrant.status, 200, await partGrant.clone().text())
  const part = z.object({ url: z.url(), size: z.literal(png.length) }).parse(await partGrant.json())
  const putPart = await fetch(part.url, {
    method: 'PUT',
    body: png,
  })
  assert.equal(putPart.status, 200, await putPart.clone().text())
  const resumedBegin = await fetch(`${syncFiles}/begin`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: beginPayload,
  })
  assert.equal(resumedBegin.status, 200, await resumedBegin.clone().text())
  const { token: resumedToken } = z
    .object({ token: z.string().regex(/^[a-f0-9]{64}$/), expiresAt: z.string() })
    .parse(await resumedBegin.json())
  assert.notEqual(resumedToken, uploadToken, 'resuming an active upload rotates the upload token')
  const staleTokenStatus = await fetch(`${syncFiles}/uploads/status`, {
    method: 'POST',
    headers: uploadHeaders,
  })
  assert.equal(staleTokenStatus.status, 401)
  const resumedHeaders = { 'x-upload-token': resumedToken }
  const resumedStatus = await fetch(`${syncFiles}/uploads/status`, {
    method: 'POST',
    headers: resumedHeaders,
  })
  assert.equal(resumedStatus.status, 200, await resumedStatus.clone().text())
  const resumedParts = z
    .object({
      status: z.literal('active'),
      parts: z.array(z.object({ number: z.number(), size: z.number(), etag: z.string().min(1) })),
    })
    .parse(await resumedStatus.json()).parts
  assert.equal(resumedParts.length, 1)
  assert.equal(resumedParts[0]?.number, 1)
  assert.equal(resumedParts[0]?.size, png.length)
  const completed = await fetch(`${syncFiles}/uploads/complete`, {
    method: 'POST',
    headers: resumedHeaders,
  })
  assert.equal(completed.status, 204, await completed.clone().text())
  const signedDownload = await fetch(`${syncFiles}/download`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: JSON.stringify({ bucket: 'profile-avatars', key: object }),
  })
  assert.equal(signedDownload.status, 200, await signedDownload.clone().text())
  const { signedUrl } = z.object({ signedUrl: z.url() }).parse(await signedDownload.json())
  const downloaded = await fetch(signedUrl)
  assert.equal(downloaded.status, 200)
  assert.equal(downloaded.headers.get('content-type'), 'image/png')
  assert.deepEqual(Buffer.from(await downloaded.arrayBuffer()), png)
  const foreignBegin = await fetch(`${syncFiles}/begin`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: JSON.stringify({
      bucket: 'profile-avatars',
      key: foreignObject,
      contentType: 'image/png',
      size: png.length,
    }),
  })
  assert.equal(foreignBegin.status, 400, 'another account cannot receive this upload')
  const foreignDownload = await fetch(`${syncFiles}/download`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: JSON.stringify({ bucket: 'profile-avatars', key: foreignObject }),
  })
  assert.equal(
    foreignDownload.status,
    400,
    'another account cannot sign a download for foreign keys'
  )
  const foreignRemove = await fetch(`${syncFiles}/remove`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: JSON.stringify({ bucket: 'profile-avatars', key: foreignObject }),
  })
  assert.equal(foreignRemove.status, 400, 'another account cannot delete foreign keys')
  const disallowedRpc = await fetch(`${gateway}/data/rpc/project_shots_authority`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: '{}',
  })
  assert.equal(disallowedRpc.status, 404)
  assert.equal(
    z.object({ code: z.string() }).parse(await disallowedRpc.json()).code,
    'unknown_operation'
  )
  const removed = await fetch(`${syncFiles}/remove`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: JSON.stringify({ bucket: 'profile-avatars', key: object }),
  })
  assert.equal(removed.status, 204, await removed.clone().text())
  const afterRemoveDownload = await fetch(`${syncFiles}/download`, {
    method: 'POST',
    headers: { ...gatewayHeaders, 'content-type': 'application/json' },
    body: JSON.stringify({ bucket: 'profile-avatars', key: object }),
  })
  assert.equal(afterRemoveDownload.status, 404)
  const afterRemoveObject = await fetch(signedUrl)
  assert.equal(
    afterRemoveObject.status,
    404,
    'object must be removed from R2, not only the catalog'
  )
  const afterRemoveComplete = await fetch(`${syncFiles}/uploads/complete`, {
    method: 'POST',
    headers: resumedHeaders,
  })
  assert.equal(
    afterRemoveComplete.status,
    410,
    'aborted upload capability cannot resurrect a deleted object'
  )
  const gatewayRefreshed = await fetch(`${gateway}/auth/v1/token?grant_type=refresh_token`, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ refresh_token: installed.refresh_token }),
  })
  assert.equal(gatewayRefreshed.status, 200)
  const refreshedGateway = gatewayTokenSchema.parse(await gatewayRefreshed.json())
  assert.notEqual(refreshedGateway.refresh_token, installed.refresh_token)
  assert.equal(refreshedGateway.user.id, first.accountUserId)
  const refreshedGatewayHeaders = { authorization: `Bearer ${refreshedGateway.access_token}` }
  const refreshedWorkspaces = await fetch(`${gateway}/data/workspaces`, {
    headers: refreshedGatewayHeaders,
  })
  assert.equal(refreshedWorkspaces.status, 200, await refreshedWorkspaces.clone().text())
  const otherLogin = await auth.handler(
    new Request(`${origin}/api/auth/sign-in/email`, {
      method: 'POST',
      headers: { 'content-type': 'application/json', origin },
      body: JSON.stringify({ email, password }),
    })
  )
  assert.equal(otherLogin.status, 200)
  const otherCookie = otherLogin.headers
    .getSetCookie()
    .map((value) => value.split(';')[0])
    .join('; ')
  const otherIssued = await exchange({ ...grant, code: await authorize(otherCookie) })
  assert.equal(otherIssued.status, 200)
  const otherTokens = tokenSchema.parse(await otherIssued.json())
  const otherRefresh = { grant_type: 'refresh_token', refresh_token: otherTokens.refresh_token }
  const otherRotatedResponse = await exchange(otherRefresh)
  assert.equal(otherRotatedResponse.status, 200)
  const otherRotated = tokenSchema.parse(await otherRotatedResponse.json())
  await serviceBackend().authStore({
    model: 'verification',
    op: 'update',
    where: [
      {
        field: 'id',
        value: `founder-hub-refresh:${createHash('sha256').update(otherTokens.refresh_token).digest('base64url')}`,
      },
    ],
    data: { expiresAt: new Date(Date.now() - 1000).toISOString() },
  })
  assert.equal(
    (await exchange(otherRefresh)).status,
    400,
    'reuse beyond the grace period is rejected'
  )
  await assert.rejects(requireFounderHubAccess(accessHeaders(otherRotated.access_token)), {
    status: 401,
  })
  await requireFounderHubAccess(headers)
  await serviceBackend().authStore({
    model: 'session',
    op: 'delete',
    where: [{ field: 'id', value: first.sessionId }],
  })
  await assert.rejects(requireFounderHubAccess(headers), (error: unknown) => {
    return typeof error === 'object' && error !== null && 'status' in error && error.status === 401
  })
  assert.equal(
    (await exchange({ grant_type: 'refresh_token', refresh_token: rotated.refresh_token })).status,
    400
  )
  const revokedWorkspaces = await fetch(`${gateway}/data/workspaces`, {
    headers: refreshedGatewayHeaders,
  })
  assert.equal(revokedWorkspaces.status, 401)
  assert.equal(
    z.object({ code: z.string() }).parse(await revokedWorkspaces.json()).code,
    'invalid_token'
  )
  const revokedUpload = await fetch(`${syncFiles}/begin`, {
    method: 'POST',
    headers: { ...refreshedGatewayHeaders, 'content-type': 'application/json' },
    body: beginPayload,
  })
  assert.equal(revokedUpload.status, 401)
  const revokedRefresh = await fetch(`${gateway}/auth/v1/token?grant_type=refresh_token`, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ refresh_token: refreshedGateway.refresh_token }),
  })
  assert.equal(revokedRefresh.status, 400)
  assert.equal(
    z.object({ code: z.string() }).parse(await revokedRefresh.json()).code,
    'refresh_token_not_found'
  )
})
