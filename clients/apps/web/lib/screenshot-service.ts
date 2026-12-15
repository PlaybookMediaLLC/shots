import 'server-only'
import { lookup } from 'node:dns/promises'
import { isIP } from 'node:net'
import { z } from 'zod'
import type { ScreenshotRequest } from '@/lib/api/schemas'
import { testHooksAllowed } from '@/lib/e2e-hooks'
import {
  allowedTestHosts,
  isBlockedAddressOrHost,
  isPublicAddress,
  safeFetchBytes,
  type Resolver,
  type Transport,
} from '@/lib/launch/safe-fetch'
import { isBlankImage } from '@/lib/screenshot-blank'

const MICROLINK_API_URL = process.env.SCREENSHOT_API_URL || 'https://api.microlink.io'
const MAX_SCREENSHOT_BYTES = 10 * 1024 * 1024
const WEB_PORTS = new Set(['', '80', '443', '8080', '8443'])

const defaultResolver: Resolver = async (hostname) =>
  lookup(hostname, { all: true, verbatim: true })

const microlinkResponseSchema = z.object({
  data: z
    .object({
      message: z.string().optional(),
      screenshot: z.object({ url: z.string().url() }).optional(),
      url: z.string().optional(),
    })
    .optional(),
  status: z.string(),
})

type Viewport = {
  height: string
  isMobile: string
  width: string
}

export type ScreenshotCapture = {
  screenshot: string
  strategy: 'microlink'
}

export type ScreenshotFailure = {
  message: string
  status: number
}

export type ScreenshotCaptureOptions = {
  resolve?: Resolver
  transport?: Transport
}

class UnsafeCaptureUrlError extends Error {
  constructor() {
    super('unsafe_capture_url')
  }
}

class UnsafeScreenshotDownloadError extends Error {
  constructor() {
    super('unsafe_screenshot_download')
  }
}

function normalizeHostname(hostname: string): string {
  return hostname
    .trim()
    .toLowerCase()
    .replace(/^\[|\]$/g, '')
    .replace(/\.+$/, '')
}

function isSyntheticTestExampleHost(hostname: string): boolean {
  return (
    hostname.endsWith('.example') || hostname === 'example.com' || hostname.endsWith('.example.com')
  )
}

export function assertPublicCaptureUrl(value: string): void {
  const url = new URL(value)
  if (
    !['http:', 'https:'].includes(url.protocol) ||
    url.username ||
    url.password ||
    !WEB_PORTS.has(url.port) ||
    isBlockedAddressOrHost(url.hostname)
  ) {
    throw new UnsafeCaptureUrlError()
  }
}

/**
 * Validates that a capture target is a public HTTP(S) URL whose DNS records
 * resolve exclusively to publicly routable IP addresses (blocking DNS rebinding
 * and internal/metadata aliases such as `*.nip.io`).
 */
export async function assertPublicCaptureUrlResolved(
  value: string,
  options: { resolve?: Resolver } = {}
): Promise<void> {
  assertPublicCaptureUrl(value)
  const hostname = normalizeHostname(new URL(value).hostname)
  if (isIP(hostname)) {
    return
  }

  let addresses: Array<{ address: string; family: number }>
  try {
    addresses = await (options.resolve ?? defaultResolver)(hostname)
  } catch {
    if (testHooksAllowed() && isSyntheticTestExampleHost(hostname)) {
      return
    }
    throw new UnsafeCaptureUrlError()
  }

  if (addresses.length === 0 || addresses.some((entry) => !isPublicAddress(entry.address))) {
    throw new UnsafeCaptureUrlError()
  }
}

function getViewport(deviceType: ScreenshotRequest['deviceType']): Viewport {
  if (deviceType === 'mobile') {
    // A current iPhone viewport: phone mockups have tall screens, and a 375x667
    // capture had to be cropped at the sides to fill them.
    return { height: '844', isMobile: 'true', width: '390' }
  }

  return { height: '1080', isMobile: 'false', width: '1920' }
}

function getCaptureUrl(input: ScreenshotRequest, waitForTimeout?: number): string {
  const viewport = getViewport(input.deviceType)
  const params = new URLSearchParams({
    'viewport.height': viewport.height,
    'viewport.isMobile': viewport.isMobile,
    'viewport.width': viewport.width,
    colorScheme: input.colorScheme,
    meta: 'false',
    screenshot: 'true',
    url: input.url,
  })
  if (waitForTimeout) params.set('waitForTimeout', String(waitForTimeout))

  return `${MICROLINK_API_URL}/?${params.toString()}`
}

function getServiceError(response: Response, data: z.infer<typeof microlinkResponseSchema>): Error {
  if (response.status === 408 || response.status === 504) {
    return new Error('timeout')
  }
  if (response.status === 429 || response.status >= 500) {
    return new Error('connection_error')
  }

  return new Error(
    data.data?.url || data.data?.message || `Screenshot API returned ${response.status}`
  )
}

async function requestScreenshotUrl(
  input: ScreenshotRequest,
  waitForTimeout?: number
): Promise<string> {
  const response = await fetch(getCaptureUrl(input, waitForTimeout), {
    method: 'GET',
    signal: AbortSignal.timeout(30_000),
  })
  const data: unknown = await response.json().catch(() => null)
  const parsed = microlinkResponseSchema.safeParse(data)

  if (!parsed.success || parsed.data.status !== 'success' || !parsed.data.data?.screenshot?.url) {
    throw getServiceError(response, parsed.success ? parsed.data : { status: 'invalid' })
  }

  return parsed.data.data.screenshot.url
}

function isSupportedImage(buffer: Buffer): boolean {
  const isPng = buffer[0] === 0x89 && buffer[1] === 0x50 && buffer[2] === 0x4e && buffer[3] === 0x47
  const isJpeg = buffer[0] === 0xff && buffer[1] === 0xd8
  return isPng || isJpeg
}

async function downloadScreenshot(
  url: string,
  options?: ScreenshotCaptureOptions
): Promise<Buffer> {
  const downloaded = await safeFetchBytes(url, {
    allowedPrivateHosts: allowedTestHosts(),
    maxBytes: MAX_SCREENSHOT_BYTES,
    resolve: options?.resolve,
    timeoutMs: 25_000,
    transport: options?.transport,
  })

  if (!downloaded.ok) {
    if (downloaded.status === 'blocked') {
      throw new UnsafeScreenshotDownloadError()
    }
    if (downloaded.reason.toLowerCase().includes('too long')) {
      throw new Error('timeout')
    }
    throw new Error(downloaded.reason)
  }

  if (downloaded.truncated) {
    throw new Error('Screenshot exceeds the maximum allowed size')
  }
  if (!downloaded.bytes.length) {
    throw new Error('Empty response from screenshot API')
  }
  if (!isSupportedImage(downloaded.bytes)) {
    throw new Error('Invalid image format received from screenshot API: expected PNG or JPEG')
  }

  return downloaded.bytes
}

function normalizeCaptureError(error: unknown): Error {
  if (error instanceof Error && (error.name === 'AbortError' || error.name === 'TimeoutError')) {
    return new Error('timeout')
  }
  if (error instanceof TypeError && error.message.includes('fetch')) {
    return new Error('connection_error')
  }
  if (error instanceof SyntaxError) {
    return new Error('Screenshot service returned an invalid response')
  }
  if (error instanceof Error) {
    return error
  }

  return new Error('Screenshot service failed')
}

/** How long a blank capture's retry waits after page load, for intro and fade-in animations. */
const SETTLE_WAIT_MS = 4000

async function captureOnce(
  input: ScreenshotRequest,
  waitForTimeout?: number,
  options?: ScreenshotCaptureOptions
): Promise<Buffer> {
  return downloadScreenshot(await requestScreenshotUrl(input, waitForTimeout), options)
}

/**
 * Captures once and, when the result is a single flat colour, once more after
 * letting the page settle. Pages with an intro animation are still blank when
 * the service shoots right after load. Throws 'blank_capture' if it stays blank.
 */
export async function captureScreenshot(
  input: ScreenshotRequest,
  options?: ScreenshotCaptureOptions
): Promise<ScreenshotCapture> {
  try {
    // Checked here, below every caller, not only in the routes that remember to.
    await assertPublicCaptureUrlResolved(input.url, options)
    let image = await captureOnce(input, undefined, options)
    if (await isBlankImage(image)) {
      image = await captureOnce(input, SETTLE_WAIT_MS, options)
      if (await isBlankImage(image)) throw new Error('blank_capture')
    }
    return { screenshot: image.toString('base64'), strategy: 'microlink' }
  } catch (error) {
    throw normalizeCaptureError(error)
  }
}

function includesAny(message: string, patterns: string[]): boolean {
  return patterns.some((pattern) => message.includes(pattern))
}

export function getScreenshotFailure(error: unknown): ScreenshotFailure {
  const message = error instanceof Error ? error.message : ''

  if (includesAny(message, ['timeout', 'Timeout'])) {
    return {
      message: 'Website took too long to load. Please try again or try a different URL.',
      status: 408,
    }
  }
  if (message === 'blank_capture') {
    return {
      message:
        'The page was still blank after waiting for it to load. It may need a login or block screenshots.',
      status: 502,
    }
  }
  if (message === 'unsafe_capture_url') {
    return { message: 'This address cannot be captured.', status: 400 }
  }
  if (includesAny(message, ['connection_error', 'ECONNREFUSED'])) {
    return { message: 'Screenshot service is unavailable. Please try again later.', status: 503 }
  }
  if (includesAny(message, ['ERR_NAME_NOT_RESOLVED', 'ERR_CONNECTION'])) {
    return {
      message: 'Could not connect to the website. Please check the URL and try again.',
      status: 400,
    }
  }
  if (includesAny(message, ['SSL', 'certificate', 'ERR_CERT'])) {
    return {
      message: 'Website has SSL certificate issues. The screenshot may be incomplete.',
      status: 400,
    }
  }

  return {
    message:
      'Failed to capture screenshot. Please try again or contact support if the issue persists.',
    status: 500,
  }
}
