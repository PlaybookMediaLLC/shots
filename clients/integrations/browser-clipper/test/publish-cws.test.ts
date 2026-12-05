// @vitest-environment node
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { describe, expect, it, vi } from 'vitest'
import {
  compareChromeVersions,
  decideAction,
  extractRevisionInfo,
  isValidChromeVersion,
  runPublish,
  sanitizeWorkflowAnnotation,
  validateConfig,
  writeGitHubOutputs,
} from '../scripts/publish-cws'

const VALID_PUBLISHER_ID = '11111111-2222-3333-4444-555555555555'
const VALID_ITEM_ID = 'abcdefghijklmnopqrstuvwxyzabcdef'
const VALID_ZIP_BYTES = Uint8Array.from([0x50, 0x4b, 0x03, 0x04, 0x14, 0x00, 0x00, 0x00])

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

function stripYamlComments(source: string): string {
  return source
    .split('\n')
    .map((line) => (line.trimStart().startsWith('#') ? '' : line))
    .join('\n')
}

describe('Chrome Web Store API v2 publisher', () => {
  it('validates Chrome manifest versions, numeric comparisons, and config bounds', () => {
    expect(isValidChromeVersion('1.0.0')).toBe(true)
    expect(isValidChromeVersion('1.2.3.4')).toBe(true)
    expect(isValidChromeVersion('0.1.0')).toBe(true)
    expect(isValidChromeVersion('65535.65535.65535.65535')).toBe(true)
    expect(isValidChromeVersion('0')).toBe(false)
    expect(isValidChromeVersion('0.0.0')).toBe(false)
    expect(isValidChromeVersion('01.0.0')).toBe(false)
    expect(isValidChromeVersion('1.0.0-beta.1')).toBe(false)
    expect(isValidChromeVersion('1.0.65536')).toBe(false)
    expect(isValidChromeVersion('1.2.3.4.5')).toBe(false)
    expect(isValidChromeVersion('')).toBe(false)

    expect(compareChromeVersions('1.0', '1.0.0.0')).toBe(0)
    expect(compareChromeVersions('1.0.1', '1.0.0')).toBe(1)
    expect(compareChromeVersions('1.0.0', '1.0.1')).toBe(-1)
    expect(compareChromeVersions('1.10.0', '1.2.0')).toBe(1)

    for (const badPublisher of ['', '.', '..', '../bad', 'a/b']) {
      expect(() =>
        validateConfig({
          publisherId: badPublisher,
          itemId: VALID_ITEM_ID,
          accessToken: 'tok',
          version: '1.0.0',
          mode: 'check',
        })
      ).toThrow(/CWS_PUBLISHER_ID/)
    }

    expect(() =>
      validateConfig({
        publisherId: VALID_PUBLISHER_ID,
        itemId: 'too-short',
        accessToken: 'tok',
        version: '1.0.0',
        mode: 'check',
      })
    ).toThrow(/CWS_ITEM_ID/)

    expect(() =>
      validateConfig({
        publisherId: VALID_PUBLISHER_ID,
        itemId: VALID_ITEM_ID,
        accessToken: 'bad token\n',
        version: '1.0.0',
        mode: 'check',
      })
    ).toThrow(/CWS_ACCESS_TOKEN/)

    expect(() =>
      validateConfig({
        publisherId: VALID_PUBLISHER_ID,
        itemId: VALID_ITEM_ID,
        accessToken: 'tok',
        version: '1.0.0',
        mode: 'invalid-mode',
      })
    ).toThrow(/Invalid CWS mode/)

    expect(() =>
      validateConfig({
        publisherId: VALID_PUBLISHER_ID,
        itemId: VALID_ITEM_ID,
        accessToken: 'tok',
        version: '1.0.0',
        zipPath: '   ',
        mode: 'publish',
      })
    ).toThrow(/CWS_ZIP_PATH/)

    expect(() =>
      validateConfig({
        publisherId: VALID_PUBLISHER_ID,
        itemId: VALID_ITEM_ID,
        accessToken: 'tok',
        version: '0.0.0',
        mode: 'check',
      })
    ).toThrow(/not a valid Chrome extension version/)
  })

  it('skips equivalent published/submitted versions and blocks takedown, downgrades, in-progress uploads, and pending/staged collisions', () => {
    expect(
      decideAction({
        status: {
          publishedItemRevisionStatus: {
            state: 'PUBLISHED',
            distributionChannels: [{ crxVersion: '1.0', deployPercentage: 100 }],
          },
        },
        version: '1.0.0',
        mode: 'publish',
      })
    ).toMatchObject({ action: 'skip', reason: 'already_published', state: 'PUBLISHED' })

    for (const activeState of ['PENDING_REVIEW', 'STAGED', 'PUBLISHED_TO_TESTERS']) {
      expect(
        decideAction({
          status: {
            submittedItemRevisionStatus: {
              state: activeState,
              distributionChannels: [{ crxVersion: '1.0.1' }],
            },
          },
          version: '1.0.1',
          mode: 'publish',
        })
      ).toMatchObject({ action: 'skip', reason: 'already_submitted', state: activeState })
    }

    // A rejected submission for the same version can be re-uploaded after fixes.
    expect(
      decideAction({
        status: {
          submittedItemRevisionStatus: {
            state: 'REJECTED',
            distributionChannels: [{ crxVersion: '1.0.1' }],
          },
        },
        version: '1.0.1',
        mode: 'publish',
      })
    ).toMatchObject({ action: 'publish', reason: 'version_not_published' })

    expect(() =>
      decideAction({
        status: { takenDown: true },
        version: '1.0.2',
        mode: 'publish',
      })
    ).toThrow(/taken down/)

    expect(() =>
      decideAction({
        status: {
          publishedItemRevisionStatus: {
            state: 'PUBLISHED',
            distributionChannels: [{ crxVersion: '1.2.0', deployPercentage: 100 }],
          },
        },
        version: '1.1.0',
        mode: 'publish',
      })
    ).toThrow(/lower than the currently published/)

    expect(() =>
      decideAction({
        status: { lastAsyncUploadState: 'IN_PROGRESS' },
        version: '1.0.2',
        mode: 'publish',
      })
    ).toThrow(/IN_PROGRESS/)

    for (const blockingState of ['PENDING_REVIEW', 'STAGED']) {
      expect(() =>
        decideAction({
          status: {
            submittedItemRevisionStatus: {
              state: blockingState,
              distributionChannels: [{ crxVersion: '1.0.1' }],
            },
          },
          version: '1.0.2',
          mode: 'publish',
        })
      ).toThrow(new RegExp(`${blockingState} submission`))
    }
  })

  it('runs primary DEFAULT_PUBLISH flow with verified headers, redirect policy, timeout signal, and ZIP bytes', async () => {
    const requests: Array<{ url: string; init?: RequestInit }> = []
    const fetchImpl = vi.fn(async (url: string, init?: RequestInit) => {
      requests.push({ url, init })
      if (url.endsWith(':fetchStatus')) {
        return jsonResponse({
          publishedItemRevisionStatus: {
            state: 'PUBLISHED',
            distributionChannels: [{ crxVersion: '1.0.0', deployPercentage: 100 }],
          },
        })
      }
      if (url.endsWith(':upload')) {
        return jsonResponse({
          name: `publishers/${VALID_PUBLISHER_ID}/items/${VALID_ITEM_ID}`,
          itemId: VALID_ITEM_ID,
          crxVersion: '1.0.1',
          uploadState: 'SUCCEEDED',
        })
      }
      if (url.endsWith(':publish')) {
        return jsonResponse({
          name: `publishers/${VALID_PUBLISHER_ID}/items/${VALID_ITEM_ID}`,
          itemId: VALID_ITEM_ID,
          state: 'PENDING_REVIEW',
        })
      }
      throw new Error(`Unexpected URL: ${url}`)
    })

    const result = await runPublish(
      {
        publisherId: VALID_PUBLISHER_ID,
        itemId: VALID_ITEM_ID,
        accessToken: 'secret-token',
        zipPath: '/tmp/ext.zip',
        version: '1.0.1',
        mode: 'publish',
      },
      {
        fetchImpl,
        readFileImpl: async () => VALID_ZIP_BYTES,
        log: () => {},
      }
    )

    expect(result).toEqual({
      action: 'publish',
      uploaded: true,
      published: true,
      version: '1.0.1',
      state: 'PENDING_REVIEW',
      reason: 'submitted',
    })
    expect(requests.map((r) => `${r.init?.method} ${new URL(r.url).pathname}`)).toEqual([
      `GET /v2/publishers/${VALID_PUBLISHER_ID}/items/${VALID_ITEM_ID}:fetchStatus`,
      `POST /upload/v2/publishers/${VALID_PUBLISHER_ID}/items/${VALID_ITEM_ID}:upload`,
      `POST /v2/publishers/${VALID_PUBLISHER_ID}/items/${VALID_ITEM_ID}:publish`,
    ])

    for (const req of requests) {
      const headers = req.init?.headers as Record<string, string>
      expect(headers.Authorization).toBe('Bearer secret-token')
      expect(headers.Accept).toBe('application/json')
      expect(req.init?.redirect).toBe('error')
      expect(req.init?.signal).toBeInstanceOf(AbortSignal)
    }
    expect((requests[1]?.init?.headers as Record<string, string>)['Content-Type']).toBe(
      'application/zip'
    )
    expect(requests[1]?.init?.body).toEqual(VALID_ZIP_BYTES)
    expect((requests[2]?.init?.headers as Record<string, string>)['Content-Type']).toBe(
      'application/json'
    )
    expect(JSON.parse(String(requests[2]?.init?.body))).toEqual({ publishType: 'DEFAULT_PUBLISH' })
  })

  it('polls IN_PROGRESS async uploads (with omitted crxVersion), retries transient fetchStatus 503s, and submits STAGED_PUBLISH', async () => {
    const calls: string[] = []
    let statusCalls = 0
    const sleeps: number[] = []
    const fetchImpl = vi.fn(async (url: string, init?: RequestInit) => {
      calls.push(`${init?.method} ${new URL(url).pathname}`)
      if (url.endsWith(':fetchStatus')) {
        statusCalls += 1
        if (statusCalls === 1) {
          return jsonResponse({
            publishedItemRevisionStatus: {
              state: 'PUBLISHED',
              distributionChannels: [{ crxVersion: '1.0.0', deployPercentage: 100 }],
            },
          })
        }
        if (statusCalls === 2) {
          return jsonResponse({ error: { message: 'backend busy', status: 'UNAVAILABLE' } }, 503)
        }
        return jsonResponse({
          lastAsyncUploadState: statusCalls === 3 ? 'IN_PROGRESS' : 'SUCCEEDED',
        })
      }
      if (url.endsWith(':upload')) {
        return jsonResponse({
          name: `publishers/${VALID_PUBLISHER_ID}/items/${VALID_ITEM_ID}`,
          itemId: VALID_ITEM_ID,
          uploadState: 'IN_PROGRESS',
        })
      }
      if (url.endsWith(':publish')) {
        expect(JSON.parse(String(init?.body))).toEqual({ publishType: 'STAGED_PUBLISH' })
        return jsonResponse({
          name: `publishers/${VALID_PUBLISHER_ID}/items/${VALID_ITEM_ID}`,
          itemId: VALID_ITEM_ID,
          state: 'PENDING_REVIEW',
        })
      }
      throw new Error(`Unexpected URL: ${url}`)
    })

    let now = 1_000
    const result = await runPublish(
      {
        publisherId: VALID_PUBLISHER_ID,
        itemId: VALID_ITEM_ID,
        accessToken: 'secret-token',
        zipPath: '/tmp/ext.zip',
        version: '1.1.0',
        mode: 'staged-publish',
      },
      {
        fetchImpl,
        readFileImpl: async () => VALID_ZIP_BYTES,
        sleepImpl: async (ms) => {
          sleeps.push(ms)
          now += ms
        },
        nowImpl: () => now,
        pollIntervalMs: 10,
        maxPollDurationMs: 100,
        fetchRetryBaseMs: 2,
        log: () => {},
      }
    )

    expect(result).toMatchObject({
      action: 'staged-publish',
      uploaded: true,
      published: true,
      version: '1.1.0',
      state: 'PENDING_REVIEW',
    })
    expect(sleeps).toEqual([10, 2, 10])
    expect(calls).toHaveLength(6)
  })

  it('supports check, skip, upload-only, and policy warning logging without unnecessary reads or mutations', async () => {
    const readFileImpl = vi.fn(async () => VALID_ZIP_BYTES)
    const logs: string[] = []

    const checkResult = await runPublish(
      {
        publisherId: VALID_PUBLISHER_ID,
        itemId: VALID_ITEM_ID,
        accessToken: 'secret-token',
        version: '1.0.0',
        mode: 'check',
      },
      {
        fetchImpl: vi.fn(async () => jsonResponse({ warned: true })),
        readFileImpl,
        log: (msg) => logs.push(msg),
      }
    )
    expect(checkResult).toMatchObject({ action: 'check', uploaded: false, published: false })
    expect(readFileImpl).not.toHaveBeenCalled()
    expect(logs.some((line) => line.startsWith('::warning::'))).toBe(true)

    const skipResult = await runPublish(
      {
        publisherId: VALID_PUBLISHER_ID,
        itemId: VALID_ITEM_ID,
        accessToken: 'secret-token',
        zipPath: '/tmp/ext.zip',
        version: '1.0.0',
        mode: 'publish',
      },
      {
        fetchImpl: vi.fn(async () =>
          jsonResponse({
            publishedItemRevisionStatus: {
              state: 'PUBLISHED',
              distributionChannels: [{ crxVersion: '1.0.0' }],
            },
          })
        ),
        readFileImpl,
        log: () => {},
      }
    )
    expect(skipResult).toMatchObject({ action: 'skip', uploaded: false, published: false })
    expect(readFileImpl).not.toHaveBeenCalled()

    const draftFetch = vi.fn(async (url: string) => {
      if (url.endsWith(':fetchStatus')) return jsonResponse({})
      if (url.endsWith(':upload')) {
        return jsonResponse({ crxVersion: '1.0.0', uploadState: 'SUCCEEDED' })
      }
      throw new Error('publish must not be called in upload-only mode')
    })
    const draftResult = await runPublish(
      {
        publisherId: VALID_PUBLISHER_ID,
        itemId: VALID_ITEM_ID,
        accessToken: 'secret-token',
        zipPath: '/tmp/ext.zip',
        version: '1.0.0',
        mode: 'upload-only',
      },
      { fetchImpl: draftFetch, readFileImpl, log: () => {} }
    )
    expect(draftResult).toMatchObject({
      action: 'upload-only',
      uploaded: true,
      published: false,
      state: 'DRAFT_UPLOADED',
    })
    expect(extractRevisionInfo({})).toEqual({
      publishedState: null,
      publishedVersions: [],
      submittedState: null,
      submittedVersions: [],
      lastAsyncUploadState: null,
      takenDown: false,
      warned: false,
    })
  })

  it('rejects HTTP errors, malformed 2xx bodies, invalid ZIPs, version mismatches, upload/poll failures, and rejected publish states', async () => {
    // 1. Non-2xx JSON error with Google status code
    await expect(
      runPublish(
        {
          publisherId: VALID_PUBLISHER_ID,
          itemId: VALID_ITEM_ID,
          accessToken: 'tok',
          version: '1.0.0',
          mode: 'check',
        },
        {
          fetchImpl: vi.fn(async () =>
            jsonResponse({ error: { message: 'caller forbidden', status: 'PERMISSION_DENIED' } }, 403)
          ),
          log: () => {},
        }
      )
    ).rejects.toThrow(/HTTP 403 \(PERMISSION_DENIED\): caller forbidden/)

    // 2. Malformed non-JSON 200 body must NOT silently collapse to {}
    await expect(
      runPublish(
        {
          publisherId: VALID_PUBLISHER_ID,
          itemId: VALID_ITEM_ID,
          accessToken: 'tok',
          version: '1.0.0',
          mode: 'check',
        },
        {
          fetchImpl: vi.fn(async () => new Response('<html>maintenance</html>', { status: 200 })),
          log: () => {},
        }
      )
    ).rejects.toThrow(/invalid non-JSON object body/)

    // 3. Invalid non-ZIP archive rejected before upload
    await expect(
      runPublish(
        {
          publisherId: VALID_PUBLISHER_ID,
          itemId: VALID_ITEM_ID,
          accessToken: 'tok',
          zipPath: '/tmp/not-a-zip.zip',
          version: '1.0.0',
          mode: 'publish',
        },
        {
          fetchImpl: vi.fn(async () => jsonResponse({})),
          readFileImpl: async () => Uint8Array.from([0x00, 0x01, 0x02, 0x03]),
          log: () => {},
        }
      )
    ).rejects.toThrow(/valid ZIP magic bytes/)

    // 4. Version mismatch or missing crxVersion on sync SUCCEEDED aborts before publish
    const mismatchFetch = vi.fn(async (url: string) => {
      if (url.endsWith(':fetchStatus')) return jsonResponse({})
      if (url.endsWith(':upload')) {
        return jsonResponse({ crxVersion: '9.9.9', uploadState: 'SUCCEEDED' })
      }
      throw new Error('publish must not be called on version mismatch')
    })
    await expect(
      runPublish(
        {
          publisherId: VALID_PUBLISHER_ID,
          itemId: VALID_ITEM_ID,
          accessToken: 'tok',
          zipPath: '/tmp/ext.zip',
          version: '1.0.0',
          mode: 'publish',
        },
        { fetchImpl: mismatchFetch, readFileImpl: async () => VALID_ZIP_BYTES, log: () => {} }
      )
    ).rejects.toThrow(/does not match expected version/)
    expect(mismatchFetch).toHaveBeenCalledTimes(2)

    // 5. Async upload FAILED and unexpected state fail fast
    let pollCalls = 0
    await expect(
      runPublish(
        {
          publisherId: VALID_PUBLISHER_ID,
          itemId: VALID_ITEM_ID,
          accessToken: 'tok',
          zipPath: '/tmp/ext.zip',
          version: '1.0.0',
          mode: 'publish',
        },
        {
          fetchImpl: vi.fn(async (url: string) => {
            if (url.endsWith(':upload')) return jsonResponse({ uploadState: 'IN_PROGRESS' })
            pollCalls += 1
            if (pollCalls === 1) return jsonResponse({})
            return jsonResponse({ lastAsyncUploadState: 'FAILED' })
          }),
          readFileImpl: async () => VALID_ZIP_BYTES,
          sleepImpl: async () => {},
          log: () => {},
        }
      )
    ).rejects.toThrow(/asynchronous package upload failed/)

    // 6. Async upload deadline timeout surfaces lastAsyncUploadState
    let clock = 0
    let timeoutStatusCalls = 0
    await expect(
      runPublish(
        {
          publisherId: VALID_PUBLISHER_ID,
          itemId: VALID_ITEM_ID,
          accessToken: 'tok',
          zipPath: '/tmp/ext.zip',
          version: '1.0.0',
          mode: 'publish',
        },
        {
          fetchImpl: vi.fn(async (url: string) => {
            if (url.endsWith(':upload')) return jsonResponse({ uploadState: 'IN_PROGRESS' })
            timeoutStatusCalls += 1
            if (timeoutStatusCalls === 1) return jsonResponse({})
            return jsonResponse({ lastAsyncUploadState: 'IN_PROGRESS' })
          }),
          readFileImpl: async () => VALID_ZIP_BYTES,
          sleepImpl: async (ms) => {
            clock += ms
          },
          nowImpl: () => clock,
          pollIntervalMs: 10,
          maxPollDurationMs: 25,
          log: () => {},
        }
      )
    ).rejects.toThrow(/Timed out waiting.*lastAsyncUploadState=IN_PROGRESS/)

    // 7. Immediate REJECTED state from :publish must fail (not report published=true)
    await expect(
      runPublish(
        {
          publisherId: VALID_PUBLISHER_ID,
          itemId: VALID_ITEM_ID,
          accessToken: 'tok',
          zipPath: '/tmp/ext.zip',
          version: '1.0.0',
          mode: 'publish',
        },
        {
          fetchImpl: vi.fn(async (url: string) => {
            if (url.endsWith(':fetchStatus')) return jsonResponse({})
            if (url.endsWith(':upload')) {
              return jsonResponse({ crxVersion: '1.0.0', uploadState: 'SUCCEEDED' })
            }
            return jsonResponse({ state: 'REJECTED' })
          }),
          readFileImpl: async () => VALID_ZIP_BYTES,
          log: () => {},
        }
      )
    ).rejects.toThrow(/non-active state "REJECTED"/)
  })

  it('sanitizes workflow annotations and writes single-line GITHUB_OUTPUT entries', async () => {
    expect(
      sanitizeWorkflowAnnotation('502 error\n::add-mask::secret-tok%100', 'secret-tok')
    ).toBe('502 error%0A::add-mask::[REDACTED]%25100')

    const dir = mkdtempSync(join(tmpdir(), 'cws-out-'))
    try {
      const outFile = join(dir, 'github_output')
      await writeGitHubOutputs(
        {
          action: 'publish',
          uploaded: true,
          published: true,
          version: '1.0.0',
          state: 'PENDING_REVIEW\ninjected=1',
          reason: 'submitted',
        },
        outFile
      )
      expect(readFileSync(outFile, 'utf8')).toBe(
        'action=publish\nuploaded=true\npublished=true\nstate=UNKNOWN\n'
      )
    } finally {
      rmSync(dir, { recursive: true, force: true })
    }
  })

  it('enforces scoped main-only keyless OIDC publishing invariants in publish-chrome-extension.yml', () => {
    const raw = readFileSync(
      resolve(__dirname, '../../../../.github/workflows/publish-chrome-extension.yml'),
      'utf8'
    )
    const workflow = stripYamlComments(raw)
    const topLevel = workflow.slice(0, workflow.indexOf('\njobs:\n'))
    const packageJob = workflow.slice(
      workflow.indexOf('\n  package:\n'),
      workflow.indexOf('\n  publish:\n')
    )
    const publishJob = workflow.slice(workflow.indexOf('\n  publish:\n'))

    // Top-level and untrusted package job must never hold OIDC id-token: write.
    expect(topLevel).not.toMatch(/id-token:\s*write/)
    expect(topLevel).toMatch(/cancel-in-progress:\s*\$\{\{\s*github\.event_name == 'pull_request'\s*\}\}/)
    expect(packageJob).not.toMatch(/id-token:\s*write/)
    expect(packageJob).not.toMatch(/google-github-actions\/auth/)
    expect(packageJob).toMatch(/zip_sha256/)

    // Privileged publish job must stay restricted to main push/dispatch + chrome-web-store env.
    expect(publishJob).toMatch(/environment:\s*chrome-web-store/)
    expect(publishJob).toMatch(/github\.event_name == 'push' \|\| github\.event_name == 'workflow_dispatch'/)
    expect(publishJob).toMatch(/github\.ref == 'refs\/heads\/main'/)
    expect(publishJob).toMatch(/id-token:\s*write/)
    expect(publishJob).toMatch(/sha256sum -c -/)
    expect(publishJob).toMatch(/access_token_lifetime:\s*600s/)
    expect(publishJob).toMatch(/https:\/\/www\.googleapis\.com\/auth\/chromewebstore\.readonly/)
    expect(publishJob).toMatch(/https:\/\/www\.googleapis\.com\/auth\/chromewebstore/)
    expect(topLevel).toMatch(/CWS_SERVICE_ACCOUNT:\s*sa-chrome-webstore@shots-founder-hub-prod\.iam\.gserviceaccount\.com/)
    expect(publishJob).toMatch(/service_account:\s*\$\{\{\s*env\.CWS_SERVICE_ACCOUNT\s*\}\}/)
  })
})
