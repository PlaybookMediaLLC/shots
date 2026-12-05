import type { BrowserContext } from '@playwright/test'

/**
 * Matches both development React hydration errors and React 19 production
 * minified hydration error codes (#418, #419, #422, #423, #425).
 */
export const HYDRATION_ERROR_PATTERN =
  /Hydration failed|There was an error while hydrating|Hydration completed but contains mismatches|Text content does not match server-rendered HTML|Minified React error #(?:418|419|422|423|425)\b|react\.dev\/errors\/(?:418|419|422|423|425)\b/i

export type RuntimeGuardIssues = {
  hydrationErrors: string[]
  pageErrors: string[]
  serverErrors: string[]
}

type GuardableResponse = {
  request: () => { method: () => string }
  status: () => number
  url: () => string
}

type GuardableConsoleMessage = {
  text: () => string
  type: () => string
}

export type GuardablePage = {
  on(event: 'pageerror', listener: (error: Error) => void): unknown
  on(event: 'console', listener: (message: GuardableConsoleMessage) => void): unknown
  on(event: 'response', listener: (response: GuardableResponse) => void): unknown
}

export type GuardableContext = {
  on(event: 'page', listener: (page: GuardablePage) => void): unknown
  pages(): GuardablePage[]
}

function attachPageListeners(
  page: GuardablePage,
  appOrigin: string,
  issues: RuntimeGuardIssues,
  attached: WeakSet<object>
): void {
  if (attached.has(page)) return
  attached.add(page)

  page.on('pageerror', (error) => {
    const message = error.message || String(error)
    issues.pageErrors.push(message)
    if (HYDRATION_ERROR_PATTERN.test(message)) {
      issues.hydrationErrors.push(message)
    }
  })

  page.on('console', (message) => {
    if (message.type() !== 'error') return
    const text = message.text()
    if (HYDRATION_ERROR_PATTERN.test(text)) {
      issues.hydrationErrors.push(text)
    }
  })

  page.on('response', (response) => {
    if (response.status() < 500) return
    try {
      const url = new URL(response.url())
      if (url.origin === appOrigin) {
        issues.serverErrors.push(
          `${response.status()} ${response.request().method()} ${url.pathname}`
        )
      }
    } catch {
      // Ignore malformed/non-HTTP URLs (e.g. data: or blob:).
    }
  })
}

/**
 * Attaches runtime guard listeners to every existing and future page opened in
 * `context` (including popups and secondary tabs) to capture uncaught page
 * errors, React hydration errors (dev and production minified codes), and
 * same-origin 5xx responses.
 */
export function attachContextRuntimeGuard(
  context: BrowserContext | GuardableContext,
  appOrigin: string
): RuntimeGuardIssues {
  const issues: RuntimeGuardIssues = {
    hydrationErrors: [],
    pageErrors: [],
    serverErrors: [],
  }
  const attached = new WeakSet<object>()
  for (const existingPage of context.pages()) {
    attachPageListeners(existingPage, appOrigin, issues, attached)
  }
  context.on('page', (newPage) => {
    attachPageListeners(newPage, appOrigin, issues, attached)
  })
  return issues
}
