import { URLSearchParams } from 'node:url'

/**
 * A Shots workspace API client for the CLI. The API key never follows a
 * redirect or leaves the configured origin, and only HTTPS (or localhost)
 * origins are accepted.
 */
export class ShotsClient {
  /**
   * @param {string} origin The Shots origin, such as https://shots.playbookmedia.io.
   * @param {string} key A workspace API key.
   * @param {typeof fetch} [transport]
   */
  constructor(origin, key, transport = fetch) {
    let url
    try {
      url = new URL(typeof origin === 'string' ? origin.trim() : '')
    } catch {
      throw new Error('Set SHOTS_ORIGIN to an HTTPS Shots origin without credentials, a path or a query.')
    }
    const local = url.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)
    if (url.username || url.password || url.pathname !== '/' || url.search || url.hash || (url.protocol !== 'https:' && !local))
      throw new Error('Set SHOTS_ORIGIN to an HTTPS Shots origin without credentials, a path or a query.')
    if (!key?.trim()) throw new Error('Set SHOTS_API_KEY to a workspace API key, or run: shots setup --key YOUR_API_KEY')
    this.origin = url.origin
    this.key = key.trim()
    this.transport = transport
  }

  /**
   * @param {string} path
   * @param {string} [method]
   * @param {unknown} [body]
   * @param {Record<string, string>} [extraHeaders]
   */
  async request(path, method = 'GET', body, extraHeaders = {}) {
    if (!path.startsWith('/api/v1/') || path.includes('://')) throw new Error('Invalid API path.')
    const response = await this.transport(this.origin + path, {
      method,
      redirect: 'error',
      headers: {
        'x-api-key': this.key,
        'content-type': 'application/json',
        'x-playbook-client': 'cli',
        ...extraHeaders,
      },
      signal: AbortSignal.timeout(120_000),
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    })
    const result = await response.json().catch(() => null)
    if (!response.ok) {
      const message = result && typeof result === 'object' ? result.message ?? result.error : undefined
      throw new Error(typeof message === 'string' ? message : `Shots returned ${response.status}.`)
    }
    if (!result || typeof result !== 'object') {
      throw new Error('Shots returned an invalid JSON response.')
    }
    return result
  }

  /** Verify the key and return workspace + scope summary. */
  async whoami() {
    const info = await this.request('/api/v1/auth/me')
    if (
      !info.workspace ||
      typeof info.workspace.slug !== 'string' ||
      !info.key ||
      typeof info.key.id !== 'string'
    ) {
      throw new Error('Shots returned an unexpected authentication payload.')
    }
    return info
  }

  /** List visible shared social sets and their connected accounts. */
  async listSocialSets() {
    return this.request('/api/v1/social-sets')
  }

  /** List scheduled posts for the workspace. */
  async listScheduledPosts() {
    return this.request('/api/v1/scheduled-posts')
  }

  /**
   * Create and schedule or publish a post (requires `post:publish`).
   * @param {Record<string, unknown>} input
   * @param {string} idempotencyKey
   */
  async createPost(input, idempotencyKey) {
    return this.request('/api/v1/posts', 'POST', input, {
      'idempotency-key': idempotencyKey,
    })
  }

  /** List content drafts. */
  async listDrafts() {
    return this.request('/api/v1/content-drafts')
  }

  /**
   * Create an editable content draft (requires `draft:write`). Never publishes automatically.
   * @param {Record<string, unknown>} input
   */
  async createDraft(input) {
    return this.request('/api/v1/content-drafts', 'POST', input)
  }

  /** List releases. */
  async listReleases() {
    return this.request('/api/v1/releases')
  }

  /** Read social attribution summary (clicks & attributed signups; requires `analytics:read`). */
  async getAttributionSummary(days = 30) {
    return this.request(`/api/v1/attribution/summary?days=${encodeURIComponent(String(days))}`)
  }

  /** List compliant engagement radar opportunities (requires `artifact:read`). */
  async listEngagementOpportunities(status = 'NEW', limit = 25) {
    const params = new URLSearchParams()
    if (status) params.set('status', status)
    if (limit) params.set('limit', String(limit))
    return this.request(`/api/v1/engage/opportunities?${params.toString()}`)
  }

  /** List Swipe File snippets. */
  async listSwipeItems(limit = 25) {
    return this.request(`/api/v1/swipe-items?limit=${encodeURIComponent(String(limit))}`)
  }

  /**
   * Save a snippet to the Swipe File (requires `draft:write`).
   * @param {{ content: string, sourceUrl?: string, platform?: string, tags?: string[] }} input
   */
  async createSwipeItem(input) {
    return this.request('/api/v1/swipe-items', 'POST', input)
  }

  /**
   * Create a Code Studio project.
   * @param {{ files: { name?: string, code: string, lang?: string }[], name?: string, theme?: string, aspect?: string, dark?: boolean }} input
   * @returns {Promise<{ id: string, name: string, url: string }>}
   */
  async createCodeProject(input) {
    const project = await this.request('/api/v1/code-projects', 'POST', input)
    if (!project || typeof project.id !== 'string' || typeof project.url !== 'string')
      throw new Error('Shots returned an unexpected project.')
    return project
  }

  /**
   * Render a slide as a PNG and return its bytes.
   * @param {string} projectId @param {{ slide?: number, scale?: 1 | 2 | 3 }} [options]
   * @returns {Promise<Uint8Array>}
   */
  async renderPng(projectId, options = {}) {
    const rendered = await this.request(`/api/v1/code-projects/${encodeURIComponent(projectId)}/render`, 'POST', {
      slide: options.slide ?? 0,
      scale: options.scale ?? 2,
    })
    const { downloadUrl } = await this.request(`/api/v1/assets/${encodeURIComponent(rendered.assetId)}/download-url`)
    // A signed storage URL: no API key goes with it.
    const image = await this.transport(downloadUrl, { redirect: 'follow', signal: AbortSignal.timeout(120_000) })
    if (!image.ok) throw new Error(`The image download returned ${image.status}.`)
    return new Uint8Array(await image.arrayBuffer())
  }
}
