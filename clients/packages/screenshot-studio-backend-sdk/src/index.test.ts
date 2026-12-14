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

test('request() maps invalid 2xx JSON body to 502 BackendSDKError preserving cause', async () => {
  const fetcher: typeof fetch = async () =>
    new Response('<html>502 Bad Gateway</html>', {
      status: 200,
      headers: { 'content-type': 'text/html' },
    })
  const sdk = new ScreenshotStudioBackendSDK('http://127.0.0.1:8080', 'tok', SCOPE, fetcher)

  await assert.rejects(
    () => sdk.listScheduledPosts(5),
    (err: unknown) =>
      err instanceof BackendSDKError && err.status === 502 && err.cause instanceof SyntaxError
  )
})

test('request() maps body read timeouts to 504 and stream disconnects to 503 for json and bytes', async () => {
  const makeTimeoutError = () => {
    const err = new Error('The operation was aborted due to timeout')
    err.name = 'TimeoutError'
    return err
  }
  const jsonTimeoutFetcher: typeof fetch = async () =>
    ({
      ok: true,
      status: 200,
      json: async () => {
        throw makeTimeoutError()
      },
    }) as unknown as Response
  const bytesTimeoutFetcher: typeof fetch = async () =>
    ({
      ok: true,
      status: 200,
      arrayBuffer: async () => {
        throw makeTimeoutError()
      },
    }) as unknown as Response
  const jsonDisconnectFetcher: typeof fetch = async () =>
    ({
      ok: true,
      status: 200,
      json: async () => {
        throw new TypeError('terminated')
      },
    }) as unknown as Response
  const bytesDisconnectFetcher: typeof fetch = async () =>
    ({
      ok: true,
      status: 200,
      arrayBuffer: async () => {
        throw new TypeError('terminated')
      },
    }) as unknown as Response

  const callRequest = (sdk: ScreenshotStudioBackendSDK) =>
    (
      sdk as unknown as {
        request: <T>(path: string, init?: { responseType?: 'bytes' | 'json' }) => Promise<T>
      }
    ).request.bind(sdk)

  await assert.rejects(
    () =>
      callRequest(
        new ScreenshotStudioBackendSDK('http://127.0.0.1:8080', 'tok', SCOPE, jsonTimeoutFetcher)
      )('v1/x'),
    (err: unknown) => err instanceof BackendSDKError && err.status === 504
  )
  await assert.rejects(
    () =>
      callRequest(
        new ScreenshotStudioBackendSDK('http://127.0.0.1:8080', 'tok', SCOPE, bytesTimeoutFetcher)
      )('v1/x', {
        responseType: 'bytes',
      }),
    (err: unknown) => err instanceof BackendSDKError && err.status === 504
  )
  await assert.rejects(
    () =>
      callRequest(
        new ScreenshotStudioBackendSDK('http://127.0.0.1:8080', 'tok', SCOPE, jsonDisconnectFetcher)
      )('v1/x'),
    (err: unknown) => err instanceof BackendSDKError && err.status === 503
  )
  await assert.rejects(
    () =>
      callRequest(
        new ScreenshotStudioBackendSDK(
          'http://127.0.0.1:8080',
          'tok',
          SCOPE,
          bytesDisconnectFetcher
        )
      )('v1/x', {
        responseType: 'bytes',
      }),
    (err: unknown) => err instanceof BackendSDKError && err.status === 503
  )
})
