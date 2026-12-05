import { describe, expect, it, vi } from 'vitest'
import {
  buildPublishDraftUrl,
  buildReleaseEvidenceUrl,
  buildRepurposeUrl,
  buildStudioAssetUrl,
  buildVoiceSampleImportUrl,
  createSwipeItem,
  getCurrentKeyInfo,
  listReleases,
  listSocialSets,
  ShotsApiError,
  uploadScreenshotAsset,
} from '../src/lib/api/shots-client'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'content-type': 'application/json' },
  })
}

describe('Shots API client', () => {
  it('verifies workspace API keys via /api/v1/auth/me with strict headers, credentials omit, and redirect refusal', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValueOnce(
      jsonResponse({
        key: {
          expiresAt: null,
          id: 'key_1',
          name: 'Clipper',
          prefix: 'shots_',
          scopes: ['draft:write', 'artifact:read', 'upload:sign', 'asset:write'],
          start: 'shots_ab',
        },
        workspace: { id: 'org_1', name: 'PlaybookMedia', slug: 'playbookmedia' },
      })
    )

    const info = await getCurrentKeyInfo('https://shots.playbookmedia.io', 'shots_secret', fetchMock)
    expect(info.workspace.name).toBe('PlaybookMedia')
    expect(info.key.scopes).toContain('upload:sign')

    const firstCall = fetchMock.mock.calls[0]
    expect(firstCall).toBeDefined()
    const [url, init] = firstCall!
    expect(url).toBe('https://shots.playbookmedia.io/api/v1/auth/me')
    expect(init?.redirect).toBe('error')
    expect(init?.credentials).toBe('omit')
    expect(init?.headers).toMatchObject({
      'x-api-key': 'shots_secret',
      'x-playbook-client': 'browser-clipper',
    })
  })

  it('lists social sets, clamps release limits, and posts full structured swipe item payloads', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse({ items: [{ id: 'set_1', name: 'Founder X' }] }))
      .mockResolvedValueOnce(
        jsonResponse({ releases: [{ id: 'rel_1', status: 'DRAFT', title: 'v2.4 Launch' }] })
      )
      .mockResolvedValueOnce(
        jsonResponse({ releases: [{ id: 'rel_1', status: 'DRAFT', title: 'v2.4 Launch' }] })
      )
      .mockResolvedValueOnce(
        jsonResponse({ id: 'swipe_1', title: 'Hook', content: 'Clean release kits' }, 201)
      )

    const sets = await listSocialSets('https://shots.playbookmedia.io', 'shots_k', fetchMock)
    expect(sets).toEqual([{ id: 'set_1', name: 'Founder X' }])
    expect(fetchMock.mock.calls[0]?.[0]).toBe('https://shots.playbookmedia.io/api/v1/social-sets')

    await listReleases('https://shots.playbookmedia.io', 'shots_k', 0, fetchMock)
    expect(fetchMock.mock.calls[1]?.[0]).toBe('https://shots.playbookmedia.io/api/v1/releases?limit=1')

    const releases = await listReleases('https://shots.playbookmedia.io', 'shots_k', 999, fetchMock)
    expect(releases).toEqual([{ id: 'rel_1', status: 'DRAFT', title: 'v2.4 Launch' }])
    expect(fetchMock.mock.calls[2]?.[0]).toBe('https://shots.playbookmedia.io/api/v1/releases?limit=50')

    const saved = await createSwipeItem(
      'https://shots.playbookmedia.io',
      'shots_k',
      {
        title: 'Hook',
        content: 'Clean release kits',
        authorHandle: '@founder',
        platform: 'x',
        socialSetId: 'set_1',
        sourceUrl: 'https://x.com/founder/status/1',
        tags: ['clipper', 'x'],
      },
      fetchMock
    )
    expect(saved.id).toBe('swipe_1')
    const swipeCall = fetchMock.mock.calls[3]
    expect(swipeCall?.[0]).toBe('https://shots.playbookmedia.io/api/v1/swipe-items')
    expect(swipeCall?.[1]?.method).toBe('POST')
    expect(JSON.parse(String(swipeCall?.[1]?.body))).toEqual({
      title: 'Hook',
      content: 'Clean release kits',
      authorHandle: '@founder',
      platform: 'x',
      socialSetId: 'set_1',
      sourceUrl: 'https://x.com/founder/status/1',
      tags: ['clipper', 'x'],
    })
  })

  it('executes the 3-step signed screenshot upload flow with R2 header isolation and sanitized filename', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(
        jsonResponse(
          {
            asset: { id: 'asset_123', objectKey: 'org/asset_123.png', status: 'PENDING' },
            uploadUrl: 'https://abc.r2.cloudflarestorage.com/upload/signed',
          },
          201
        )
      )
      .mockResolvedValueOnce(new Response(null, { status: 200 }))
      .mockResolvedValueOnce(
        jsonResponse({
          asset: { id: 'asset_123', objectKey: 'org/asset_123.png', status: 'UPLOADED' },
        })
      )

    const blob = new Blob([new Uint8Array([137, 80, 78, 71])], { type: 'image/png' })
    const sha256 = 'a'.repeat(64)

    const result = await uploadScreenshotAsset(
      'https://shots.playbookmedia.io',
      'shots_key',
      { blob, fileName: 'dashboard capture.png', sha256 },
      fetchMock
    )

    expect(result.assetId).toBe('asset_123')
    expect(result.studioUrl).toBe('https://shots.playbookmedia.io/editor?asset=asset_123')
    expect(fetchMock).toHaveBeenCalledTimes(3)

    // Step 1: /api/v1/assets/upload-url payload
    expect(fetchMock.mock.calls[0]?.[0]).toBe('https://shots.playbookmedia.io/api/v1/assets/upload-url')
    expect(JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body))).toEqual({
      bytes: 4,
      classification: 'input',
      contentType: 'image/png',
      fileName: 'dashboard-capture.png',
      sha256,
    })

    // Step 2: PUT to R2 must omit credentials and NEVER send x-api-key
    const putCall = fetchMock.mock.calls[1]
    expect(putCall).toBeDefined()
    const [putUrl, putInit] = putCall!
    expect(putUrl).toBe('https://abc.r2.cloudflarestorage.com/upload/signed')
    expect(putInit?.method).toBe('PUT')
    expect(putInit?.credentials).toBe('omit')
    expect(putInit?.redirect).toBe('error')
    expect(putInit?.headers).toEqual({
      'content-type': 'image/png',
      'if-none-match': '*',
    })

    // Step 3: /complete
    expect(fetchMock.mock.calls[2]?.[0]).toBe(
      'https://shots.playbookmedia.io/api/v1/assets/asset_123/complete'
    )
    expect(JSON.parse(String(fetchMock.mock.calls[2]?.[1]?.body))).toEqual({ sha256 })
  })

  it('rejects non-HTTPS upload URLs on HTTPS origins and short-circuits /complete when PUT fails', async () => {
    const blob = new Blob([new Uint8Array([1, 2, 3])], { type: 'image/png' })
    const sha256 = 'b'.repeat(64)

    const badSchemeFetch = vi.fn<typeof fetch>().mockResolvedValueOnce(
      jsonResponse(
        {
          asset: { id: 'asset_1', objectKey: 'k', status: 'PENDING' },
          uploadUrl: 'http://r2.insecure.example/put',
        },
        201
      )
    )
    await expect(
      uploadScreenshotAsset(
        'https://shots.playbookmedia.io',
        'shots_key',
        { blob, fileName: 'shot.png', sha256 },
        badSchemeFetch
      )
    ).rejects.toThrow(/non-HTTPS/i)
    expect(badSchemeFetch).toHaveBeenCalledTimes(1)

    const failedPutFetch = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(
        jsonResponse(
          {
            asset: { id: 'asset_2', objectKey: 'k', status: 'PENDING' },
            uploadUrl: 'http://localhost:9003/bucket/shot.png',
          },
          201
        )
      )
      .mockResolvedValueOnce(new Response('Denied', { status: 403 }))

    await expect(
      uploadScreenshotAsset(
        'http://localhost:3000',
        'shots_key',
        { blob, fileName: 'shot.png', sha256 },
        failedPutFetch
      )
    ).rejects.toMatchObject({ status: 403 })
    expect(failedPutFetch).toHaveBeenCalledTimes(2)
  })

  it('rejects blank API keys without network calls and handles non-JSON/malformed responses cleanly', async () => {
    const fetchMock = vi.fn<typeof fetch>()
    await expect(
      getCurrentKeyInfo('https://shots.playbookmedia.io', '   ', fetchMock)
    ).rejects.toMatchObject({ status: 401 })
    expect(fetchMock).not.toHaveBeenCalled()

    fetchMock.mockResolvedValueOnce(new Response('<html>502 Bad Gateway</html>', { status: 502 }))
    await expect(
      getCurrentKeyInfo('https://shots.playbookmedia.io', 'shots_k', fetchMock)
    ).rejects.toMatchObject({
      name: 'ShotsApiError',
      status: 502,
      message: 'Shots returned HTTP 502',
    } satisfies Partial<ShotsApiError>)

    fetchMock.mockResolvedValueOnce(jsonResponse({ unexpected: true }, 200))
    await expect(
      getCurrentKeyInfo('https://shots.playbookmedia.io', 'shots_k', fetchMock)
    ).rejects.toMatchObject({
      name: 'ShotsApiError',
      message: 'Shots returned an unexpected response format.',
    })
  })

  it('builds safe human-session handoff URLs using canonical Shots routes and bounded query lengths', () => {
    expect(buildStudioAssetUrl('https://shots.playbookmedia.io', 'asset_1')).toBe(
      'https://shots.playbookmedia.io/editor?asset=asset_1'
    )
    expect(
      buildReleaseEvidenceUrl(
        'https://shots.playbookmedia.io',
        '11111111-1111-4111-8111-111111111111',
        'asset_1',
        'https://app.customer.io/billing'
      )
    ).toBe(
      'https://shots.playbookmedia.io/releases/11111111-1111-4111-8111-111111111111?attachAssetId=asset_1&attachSourceUrl=https%3A%2F%2Fapp.customer.io%2Fbilling'
    )
    expect(
      buildReleaseEvidenceUrl(
        'https://shots.playbookmedia.io',
        '11111111-1111-4111-8111-111111111111',
        'asset_1',
        'javascript:alert(1)'
      )
    ).toBe(
      'https://shots.playbookmedia.io/releases/11111111-1111-4111-8111-111111111111?attachAssetId=asset_1'
    )
    expect(buildPublishDraftUrl('https://shots.playbookmedia.io', 'Hello world')).toBe(
      'https://shots.playbookmedia.io/publish?new=Hello%20world'
    )
    expect(buildRepurposeUrl('https://shots.playbookmedia.io', 'https://blog.example/v2')).toBe(
      'https://shots.playbookmedia.io/publish?repurpose=https%3A%2F%2Fblog.example%2Fv2'
    )
    expect(
      buildVoiceSampleImportUrl('https://shots.playbookmedia.io', 'set_9', 'My best post')
    ).toBe(
      'https://shots.playbookmedia.io/settings/publishing-brands/set_9/writing-assistant?sample=My%20best%20post'
    )

    const longEmojiUrl = buildVoiceSampleImportUrl(
      'https://shots.playbookmedia.io',
      'set_9',
      '🚀'.repeat(1_500)
    )
    expect(longEmojiUrl.length).toBeLessThan(4_200)
  })
})
