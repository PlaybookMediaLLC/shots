import assert from 'node:assert/strict'
import { EventEmitter } from 'node:events'
import test from 'node:test'
import {
  attachContextRuntimeGuard,
  HYDRATION_ERROR_PATTERN,
  type GuardableContext,
  type GuardablePage,
} from './e2e/framework/runtime-guard'

class MockPage extends EventEmitter implements GuardablePage {}

class MockContext extends EventEmitter implements GuardableContext {
  private readonly pageList: MockPage[] = []

  addPage(page: MockPage): void {
    this.pageList.push(page)
    this.emit('page', page)
  }

  pages(): GuardablePage[] {
    return this.pageList
  }
}

test('HYDRATION_ERROR_PATTERN matches dev messages and React 19 production minified hydration codes', () => {
  for (const sample of [
    'Hydration failed because the server rendered HTML did not match the client.',
    'There was an error while hydrating. Because the error happened outside of a Suspense boundary...',
    'Text content does not match server-rendered HTML.',
    'Minified React error #418; visit https://react.dev/errors/418 for the full message',
    'Minified React error #425; visit https://react.dev/errors/425 for the full message',
    'Error: https://react.dev/errors/423',
  ]) {
    assert.match(sample, HYDRATION_ERROR_PATTERN, `expected hydration pattern to match: ${sample}`)
  }

  // Non-hydration React errors must not false-positive as hydration errors.
  assert.doesNotMatch('Minified React error #310', HYDRATION_ERROR_PATTERN)
  assert.doesNotMatch('Network request failed', HYDRATION_ERROR_PATTERN)
})

test('attachContextRuntimeGuard captures pageerrors, hydration console errors, and same-origin 5xx only', () => {
  const ctx = new MockContext()
  const page = new MockPage()
  ctx.addPage(page)
  const issues = attachContextRuntimeGuard(ctx, 'http://localhost:3000')

  page.emit('pageerror', new Error('ReferenceError: foo is not defined'))
  page.emit('pageerror', new Error('Minified React error #418; visit https://react.dev/errors/418'))

  // Console warnings and non-hydration errors are ignored by hydrationErrors.
  page.emit('console', { text: () => 'Hydration failed', type: () => 'warning' })
  page.emit('console', { text: () => 'Regular console error', type: () => 'error' })
  page.emit('console', {
    text: () => 'Uncaught Error: Minified React error #422',
    type: () => 'error',
  })

  // Same-origin 500 is recorded; 4xx and cross-origin 500 and data: URLs are ignored.
  page.emit('response', {
    request: () => ({ method: () => 'GET' }),
    status: () => 500,
    url: () => 'http://localhost:3000/api/v1/bootstrap',
  })
  page.emit('response', {
    request: () => ({ method: () => 'GET' }),
    status: () => 404,
    url: () => 'http://localhost:3000/api/v1/missing',
  })
  page.emit('response', {
    request: () => ({ method: () => 'POST' }),
    status: () => 503,
    url: () => 'https://third-party.example/telemetry',
  })
  page.emit('response', {
    request: () => ({ method: () => 'GET' }),
    status: () => 500,
    url: () => 'data:text/plain,hello',
  })

  assert.equal(issues.pageErrors.length, 2)
  assert.equal(issues.hydrationErrors.length, 2)
  assert.deepEqual(issues.serverErrors, ['500 GET /api/v1/bootstrap'])
})

test('attachContextRuntimeGuard monitors both existing pages and newly opened popup pages without duplicates', () => {
  const ctx = new MockContext()
  const initialPage = new MockPage()
  ctx.addPage(initialPage)

  const issues = attachContextRuntimeGuard(ctx, 'http://localhost:3000')
  const popupPage = new MockPage()
  ctx.addPage(popupPage)
  // Re-emitting the same page event must not duplicate listeners.
  ctx.emit('page', popupPage)

  initialPage.emit('pageerror', new Error('initial boom'))
  popupPage.emit('pageerror', new Error('popup boom'))

  assert.deepEqual(issues.pageErrors, ['initial boom', 'popup boom'])
})
