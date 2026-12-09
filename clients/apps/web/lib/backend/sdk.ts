import 'server-only'

import { randomUUID } from 'node:crypto'
import { context, propagation } from '@opentelemetry/api'
import { cache } from 'react'
import type { StoreProvider } from '@/lib/api/contracts/store-publishing'
import type { Principal } from '@/lib/auth/principal'
import {
  BackendSDKError,
  ScreenshotStudioBackendSDK,
  type BackendScope,
} from 'screenshot-studio-backend-sdk'

type BackendContext = { organizationId: string; principal: Principal; requestId: string }

/** The principal half of a backend scope, per principal kind. */
type PrincipalScope = BackendScope extends infer Scope
  ? Scope extends unknown
    ? Omit<Scope, 'organizationId' | 'requestId'>
    : never
  : never

function principalScope(principal: Principal): PrincipalScope {
  switch (principal.kind) {
    case 'session':
      return {
        client: principal.client,
        display: principal.display,
        kind: 'session',
        sessionId: principal.sessionId,
        userId: principal.userId,
      }
    case 'organization_api_key':
      return { display: principal.display, keyId: principal.keyId, kind: 'api_key' }
    case 'support':
      return { grantId: principal.grantId, kind: 'support', userId: principal.userId }
    case 'webhook':
      return { display: principal.connectionId, kind: 'webhook' }
    case 'trigger_service':
      return { display: principal.taskRunId, kind: 'service' }
  }
}

const IGNORED_READ_DEDUP_HEADERS = new Set(['traceparent', 'tracestate', 'x-request-id'])

function readDedupKey(input: Parameters<typeof fetch>[0], headers: Headers): string {
  const parts: [string, string][] = []
  headers.forEach((value, name) => {
    const lower = name.toLowerCase()
    if (!IGNORED_READ_DEDUP_HEADERS.has(lower)) {
      parts.push([lower, value])
    }
  })
  parts.sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : a[1] < b[1] ? -1 : a[1] > b[1] ? 1 : 0))
  return JSON.stringify([String(input), parts])
}

/**
 * fetch that sends the active trace to the Go backend as `traceparent`, so a
 * backend span joins the web request's trace. Without telemetry the global
 * propagator adds nothing.
 */
const tracedFetch: typeof fetch = (input, init) => {
  const headers = new Headers(init?.headers)
  const reads = renderReads()
  const inSharedScope = reads === renderReads()
  const method = (init?.method ?? 'GET').toUpperCase()
  const shareable = method === 'GET' && init?.body == null && inSharedScope
  const key = shareable ? readDedupKey(input, headers) : ''
  propagation.inject(context.active(), headers, {
    set: (carrier, name, value) => carrier.set(name, value),
  })
  if (!shareable) {
    if (inSharedScope && method !== 'GET' && method !== 'HEAD') reads.clear()
    return fetch(input, { ...init, headers })
  }
  let read = reads.get(key)
  if (!read) {
    read = fetch(input, { ...init, headers })
      .then(async (response): Promise<SharedRead> => {
        if (!response.ok || !response.headers.get('content-type')?.includes('application/json')) {
          reads.delete(key)
          return { response, taken: false }
        }
        const { status, statusText } = response
        return { headers: response.headers, status, statusText, text: await response.text() }
      })
      .catch((error) => {
        reads.delete(key)
        throw error
      })
    reads.set(key, read)
  }
  return read.then((shared) => {
    if ('text' in shared) {
      const { text, ...responseInit } = shared
      return new Response(text === '' ? null : text, responseInit)
    }
    // Media is never buffered for sharing: a concurrent duplicate reads its own copy.
    if (shared.taken) return fetch(input, { ...init, headers })
    shared.taken = true
    return shared.response
  })
}

type SharedRead =
  | { headers: Headers; status: number; statusText: string; text: string }
  | { response: Response; taken: boolean }

/**
 * Next shares identical GETs within a render, but each segment's span gives
 * them a different traceparent/request-id, so a layout and its page would read
 * twice. This shares JSON reads keyed by URL and principal/tenant headers.
 */
const renderReads = cache(() => new Map<string, Promise<SharedRead>>())

/** Reports whether the Go backend URL and service token are configured for readiness probes. */
export function getBackendReadiness(): { configured: boolean; hasServiceToken: boolean } {
  return {
    configured: Boolean(process.env.PUBLISHING_API_URL?.trim()),
    hasServiceToken: Boolean(process.env.PUBLISHING_SERVICE_TOKEN?.trim()),
  }
}

function client(scope: BackendScope): ScreenshotStudioBackendSDK {
  return new ScreenshotStudioBackendSDK(
    process.env.PUBLISHING_API_URL ?? '',
    process.env.PUBLISHING_SERVICE_TOKEN ?? '',
    scope,
    tracedFetch
  )
}

/** The backend client acting for this principal in its workspace. */
export function backendSDK(context: BackendContext): ScreenshotStudioBackendSDK {
  return client({
    organizationId: context.organizationId,
    requestId: context.requestId,
    ...principalScope(context.principal),
  } as BackendScope)
}

/**
 * The backend client for the web facade itself: the Better Auth adapter and
 * effects of auth changes, which run before or outside any tenant principal.
 */
export function serviceBackend(): ScreenshotStudioBackendSDK {
  return client({ display: 'web', kind: 'service', organizationId: '', requestId: randomUUID() })
}

/** A backend 404 is a missing tenant row, which the readers return as null. */
export async function orNull<T>(request: Promise<T>): Promise<T | null> {
  try {
    return await request
  } catch (error) {
    if (error instanceof BackendSDKError && error.status === 404) return null
    throw error
  }
}

type WithDates<T> = T extends string
  ? T
  : T extends (infer Item)[]
    ? WithDates<Item>[]
    : T extends object
      ? {
          [Key in keyof T]: Key extends `${string}At`
            ? Exclude<T[Key], string> | Date
            : WithDates<T[Key]>
        }
      : T

/** Backend JSON carries ISO timestamps; the web readers return `*At` fields as Dates. */
const OPAQUE_JSON_KEYS = new Set([
  'body',
  'config',
  'content',
  'data',
  'document',
  'metadata',
  'payload',
  'raw',
  'settings',
  'snapshot',
])

export function withDates<T>(value: T): WithDates<T> {
  if (Array.isArray(value)) {
    let out: unknown[] | null = null
    for (let i = 0; i < value.length; i++) {
      const next = withDates(value[i])
      if (next !== value[i] && !out) out = value.slice()
      if (out) out[i] = next
    }
    return (out ?? value) as WithDates<T>
  }
  if (!value || typeof value !== 'object' || value instanceof Date) return value as WithDates<T>
  const record = value as Record<string, unknown>
  let copy: Record<string, unknown> | null = null
  for (const key in record) {
    if (!Object.prototype.hasOwnProperty.call(record, key)) continue
    if (OPAQUE_JSON_KEYS.has(key)) continue
    const item = record[key]
    let next: unknown
    if (key.endsWith('At') && typeof item === 'string') {
      const parsed = new Date(item)
      if (Number.isNaN(parsed.getTime())) {
        throw new Error(`Invalid backend timestamp for field "${key}": ${JSON.stringify(item)}`)
      }
      next = parsed
    } else {
      next = withDates(item)
    }
    if (next !== item) {
      if (!copy) copy = { ...record }
      copy[key] = next
    }
  }
  return (copy ?? value) as WithDates<T>
}

type StoreBackendRequest = <T>(
  path: string,
  init?: {
    body?: unknown
    headers?: Record<string, string>
    method?: 'GET' | 'POST' | 'PUT' | 'DELETE'
  }
) => Promise<T>

/**
 * Store screenshot review and credential endpoints. They are added to the
 * SDK package source in this release; until the app installs a published
 * SDK that includes them, they are called through the installed client's
 * own request pipeline, so base URL, auth headers, principal headers, and
 * error mapping stay identical.
 *
 * ponytail: remove this bridge and call backendSDK(context) directly once
 * screenshot-studio-backend-sdk >= 0.1.16 (the first release with these methods) is installed.
 */
export function storeBackend(context: BackendContext) {
  const request = ((client) =>
    (client as unknown as { request: StoreBackendRequest }).request.bind(client))(
    backendSDK(context)
  )
  const id = (value: string) => encodeURIComponent(value)
  return {
    createStoreReview: (input: StoreReviewCreateInput) =>
      request<StoreReviewPayload>('v1/store-reviews', { body: input, method: 'POST' }),
    listStoreReviews: (projectId: string) =>
      request<{ reviews: StoreReviewPayload[] }>(`v1/store-reviews?projectId=${id(projectId)}`),
    getStoreReview: (reviewId: string) =>
      request<StoreReviewPayload>(`v1/store-reviews/${id(reviewId)}`),
    getSharedStoreReview: (reviewId: string, shareTokenId: string) =>
      request<StoreReviewPayload>(`v1/store-reviews/${id(reviewId)}/shared`, {
        headers: { 'x-share-token-id': shareTokenId },
      }),
    revokeStoreReview: (reviewId: string) =>
      request<{ revoked: boolean }>(`v1/store-reviews/${id(reviewId)}/revoke`, { method: 'POST' }),
    addStoreReviewComment: (
      reviewId: string,
      input: StoreReviewCommentInput,
      shareTokenId?: string
    ) =>
      request<StoreReviewPayload['comments'][number]>(`v1/store-reviews/${id(reviewId)}/comments`, {
        body: input,
        headers: shareTokenId ? { 'x-share-token-id': shareTokenId } : {},
        method: 'POST',
      }),
    resolveStoreReviewComment: (reviewId: string, commentId: string, resolved: boolean) =>
      request<{ resolved: boolean }>(
        `v1/store-reviews/${id(reviewId)}/comments/${id(commentId)}/resolution`,
        { body: { resolved }, method: 'PUT' }
      ),
    listStorePublishingCredentials: () =>
      request<{ credentials: StoreCredentialPayload[] }>('v1/store-publishing/credentials'),
    createStorePublishingCredential: (input: StoreCredentialCreateInput) =>
      request<StoreCredentialPayload>('v1/store-publishing/credentials', {
        body: input,
        method: 'POST',
      }),
    getStorePublishingCredentialSecret: (credentialId: string) =>
      request<StoreCredentialPayload & { encryptedSecret: string }>(
        `v1/store-publishing/credentials/${id(credentialId)}/secret`,
        { method: 'POST' }
      ),
    deleteStorePublishingCredential: (credentialId: string) =>
      request<{ deleted: boolean }>(`v1/store-publishing/credentials/${id(credentialId)}`, {
        method: 'DELETE',
      }),
  }
}

/** Review as the backend returns it. */
export type StoreReviewPayload = {
  id: string
  projectId: string
  name: string
  versionLabel: string
  projectRevision: number
  shareTokenId: string
  slides: Array<{ slideId: string; name: string; assetId: string; width: number; height: number }>
  revokedAt: string | null
  createdAt: string
  updatedAt: string
  comments: Array<{
    id: string
    slideId: string
    x: number | null
    y: number | null
    authorName: string
    body: string
    fromLink: boolean
    resolvedAt: string | null
    createdAt: string
  }>
}

/** Input to create a review. */
export type StoreReviewCreateInput = Omit<
  StoreReviewPayload,
  'id' | 'shareTokenId' | 'revokedAt' | 'createdAt' | 'updatedAt' | 'comments'
>

/** Input to add a comment. */
export type StoreReviewCommentInput = {
  slideId: string
  x: number | null
  y: number | null
  authorName: string
  body: string
}

/** Credential as the backend returns it, without its secret. */
export type StoreCredentialPayload = {
  id: string
  provider: StoreProvider
  label: string
  metadata: Record<string, string>
  lastUsedAt: string | null
  createdAt: string
}

/** Input to store a credential. */
export type StoreCredentialCreateInput = {
  provider: StoreCredentialPayload['provider']
  label: string
  metadata: Record<string, string>
  encryptedSecret: string
}
