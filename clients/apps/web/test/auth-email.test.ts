import assert from 'node:assert/strict'
import { createRequire, Module } from 'node:module'
import test, { afterEach } from 'node:test'
import { z } from 'zod'
import { getAuthEmailSender, isAuthEmailConfigured } from '@/lib/auth/email'

const EMAIL_KEYS = ['RESEND_API_KEY', 'AUTH_EMAIL_WEBHOOK_URL', 'AUTH_EMAIL_FROM'] as const

function clearEmailEnvironment(): void {
  for (const key of EMAIL_KEYS) {
    delete process.env[key]
  }
}

afterEach(clearEmailEnvironment)

test('either transport satisfies the email configuration requirement', () => {
  clearEmailEnvironment()
  // Neither configured: invitations and verification links cannot be sent.
  assert.equal(isAuthEmailConfigured(), false)

  process.env.RESEND_API_KEY = 're_test_key'
  assert.equal(isAuthEmailConfigured(), true)

  delete process.env.RESEND_API_KEY
  process.env.AUTH_EMAIL_WEBHOOK_URL = 'https://mail.example.com/send'
  assert.equal(isAuthEmailConfigured(), true)
})

test('an empty API key does not count as configured', () => {
  clearEmailEnvironment()
  // Fly injects empty strings for unset secrets in some paths; treating
  // that as configured would select Resend and fail every send.
  process.env.RESEND_API_KEY = ''
  assert.equal(isAuthEmailConfigured(), false)
})

test('sender migrates product mailboxes and accepts custom addresses', () => {
  clearEmailEnvironment()
  assert.equal(getAuthEmailSender(), 'Dante <noreply@usedante.app>')
  for (const address of [
    'Screenshot Studio <noreply@oppulence.app>',
    'noreply@playbookmedia.io',
    'NOREPLY@USEDANTE.APP',
  ]) {
    process.env.AUTH_EMAIL_FROM = address
    assert.equal(getAuthEmailSender(), 'Dante <noreply@usedante.app>')
  }

  process.env.AUTH_EMAIL_FROM = 'Shots <hello@oppulence.app>'
  assert.equal(getAuthEmailSender(), 'Shots <hello@oppulence.app>')

  process.env.AUTH_EMAIL_FROM = 'hello@oppulence.app'
  assert.equal(getAuthEmailSender(), 'hello@oppulence.app')
})

test('a malformed sender is rejected instead of failing at send time', () => {
  clearEmailEnvironment()
  process.env.AUTH_EMAIL_FROM = 'not-an-email'
  assert.throws(() => getAuthEmailSender())

  process.env.AUTH_EMAIL_FROM = 'Studio <also-not-an-email>'
  assert.throws(() => getAuthEmailSender())
})

test('Dante sends all account actions with usable HTML and text links', async (t) => {
  // Render with React DOM in the normal Node runtime, as in other server-only unit tests.
  const localRequire = createRequire(__filename)
  const path = localRequire.resolve('server-only')
  localRequire.cache[path] = new Module(path)
  t.after(() => {
    delete localRequire.cache[path]
  })
  const mail = await import('@/lib/auth/transactional-email')
  clearEmailEnvironment()
  process.env.RESEND_API_KEY = 'test'
  process.env.AUTH_EMAIL_FROM = 'Screenshot Studio <noreply@oppulence.app>'
  const delivered: unknown[] = []
  t.mock.method(globalThis, 'fetch', async (_url: string, init: RequestInit) => {
    delivered.push(JSON.parse(String(init.body)))
    return new Response('{}')
  })
  const actionUrl = 'https://example.test/account?code=123'
  const to = 'recipient@example.test'
  await mail.sendVerificationEmail({ actionUrl, to })
  await mail.sendPasswordResetEmail({ actionUrl, to })
  await mail.sendChangeEmailConfirmation({ actionUrl, to })
  await mail.sendInvitationEmail({
    acceptUrl: actionUrl,
    inviterName: 'Ada',
    organizationName: 'Acme',
    to,
  })
  assert.equal(delivered.length, 4)
  for (const item of delivered) {
    const { from, subject, html, text } = z
      .object({ from: z.string(), subject: z.string(), html: z.string(), text: z.string() })
      .parse(item)
    assert.equal(from, 'Dante <noreply@usedante.app>')
    for (const value of [subject, html, text]) {
      assert.match(value, /Dante/i)
      assert.doesNotMatch(value, /Shots|Screenshot Studio|unsubscribe/i)
    }
    assert.ok(html.includes(actionUrl))
    assert.ok(text.includes(actionUrl))
  }
})
