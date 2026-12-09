import assert from 'node:assert/strict'
import test from 'node:test'
import { z } from 'zod'
import { BackendSDKError, ScreenshotStudioBackendSDK } from './index.ts'

const SCOPE = {
  organizationId: 'org_test_123',
  requestId: 'req_test_456',
  principal: {
    kind: 'session' as const,
    role: 'owner' as const,
    sessionId: 'sess_1',
    userId: 'user_1',
  },
}

test('constructor fails closed when baseURL or serviceToken is empty', () => {
  assert.throws(
    () => new ScreenshotStudioBackendSDK('', 'token', SCOPE),
    (err: unknown) => err instanceof BackendSDKError && err.status === 503
  )
  assert.throws(
    () => new ScreenshotStudioBackendSDK('http://127.0.0.1:8080', '', SCOPE),
    (err: unknown) => err instanceof BackendSDKError && err.status === 503
  )
})

test('forwards bearer token, tenant organization, request ID, and maps structured backend errors', async () => {
  const seenHeaders: Record<string, string>[] = []
  const fetcher: typeof fetch = async (_input, init) => {
    seenHeaders.push((init?.headers ?? {}) as Record<string, string>)
    return new Response(JSON.stringify({ error: 'quota exceeded', code: 'QUOTA' }), {
      status: 429,
      headers: { 'content-type': 'application/json' },
    })
  }
  const sdk = new ScreenshotStudioBackendSDK('http://127.0.0.1:8080', 'svc_secret', SCOPE, fetcher)

  await assert.rejects(
    () => sdk.listScheduledPosts(10),
    (err: unknown) =>
      err instanceof BackendSDKError &&
      err.status === 429 &&
      err.message === 'quota exceeded' &&
      err.details.code === 'QUOTA'
  )
  assert.equal(seenHeaders.length, 1)
  assert.equal(seenHeaders[0].authorization, 'Bearer svc_secret')
  assert.equal(seenHeaders[0]['x-organization-id'], 'org_test_123')
  assert.equal(seenHeaders[0]['x-request-id'], 'req_test_456')
})

test('retries transient 503 on GET but never retries POST mutations', async () => {
  let getCalls = 0
  const getFetcher: typeof fetch = async () => {
    getCalls += 1
    if (getCalls === 1) {
      return new Response(JSON.stringify({ error: 'temporarily unavailable' }), { status: 503 })
    }
    return new Response(JSON.stringify({ items: [] }), { status: 200 })
  }
  const getSdk = new ScreenshotStudioBackendSDK('http://127.0.0.1:8080', 'tok', SCOPE, getFetcher)
  const listed = await getSdk.listScheduledPosts(5)
  assert.deepEqual(listed, { items: [] })
  assert.equal(getCalls, 2)

  let postCalls = 0
  const postFetcher: typeof fetch = async () => {
    postCalls += 1
    return new Response(JSON.stringify({ error: 'service unavailable' }), { status: 503 })
  }
  const postSdk = new ScreenshotStudioBackendSDK('http://127.0.0.1:8080', 'tok', SCOPE, postFetcher)
  await assert.rejects(
    () =>
      postSdk.createScheduledPost({
        caption: 'hello',
        channelConnectionId: 'ch_1',
        contentDraftId: 'draft_1',
        idempotencyKey: 'idem_1',
        scheduledFor: new Date('2026-12-10T00:00:00Z'),
      }),
    (err: unknown) => err instanceof BackendSDKError && err.status === 503
  )
  assert.equal(postCalls, 1)
})

test('request() schema option rejects malformed backend JSON with 502 BackendSDKError', async () => {
  const fetcher: typeof fetch = async () =>
    new Response(JSON.stringify({ items: 'not-an-array' }), { status: 200 })
  const sdk = new ScreenshotStudioBackendSDK('http://127.0.0.1:8080', 'tok', SCOPE, fetcher)
  const schema = z.object({ items: z.array(z.string()) })
  const callRequest = (
    sdk as unknown as {
      request: <T>(path: string, init?: { schema?: z.ZodType<T> }) => Promise<T>
    }
  ).request.bind(sdk)

  await assert.rejects(
    () => callRequest('v1/example', { schema }),
    (err: unknown) => err instanceof BackendSDKError && err.status === 502
  )
})
