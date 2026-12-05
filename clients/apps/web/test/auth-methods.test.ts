import assert from 'node:assert/strict'
import test, { afterEach } from 'node:test'
import { getDocSyncUrl } from '@/lib/auth/environment'
import {
  assertSignInMethodAvailable,
  getEnabledSocialProviders,
  isPasswordAuthEnabled,
} from '@/lib/auth/methods'

const AUTH_KEYS = [
  'AUTH_ENABLE_PASSWORD',
  'PLATFORM_AUTH_LINKEDIN_CLIENT_ID',
  'PLATFORM_AUTH_LINKEDIN_CLIENT_SECRET',
  'PLATFORM_AUTH_TWITTER_CLIENT_ID',
  'PLATFORM_AUTH_TWITTER_CLIENT_SECRET',
  'GOOGLE_CLIENT_ID',
  'GOOGLE_CLIENT_SECRET',
  'GITHUB_CLIENT_ID',
  'GITHUB_CLIENT_SECRET',
  'MICROSOFT_CLIENT_ID',
  'MICROSOFT_CLIENT_SECRET',
  'PLATFORM_DOCSYNC_URL',
] as const

function clearAuthEnvironment(): void {
  for (const key of AUTH_KEYS) {
    delete process.env[key]
  }
}

afterEach(clearAuthEnvironment)

test('password auth stays enabled unless explicitly disabled', () => {
  clearAuthEnvironment()
  // Self-hosted and local setups must keep working without new configuration.
  assert.equal(isPasswordAuthEnabled(), true)

  process.env.AUTH_ENABLE_PASSWORD = 'true'
  assert.equal(isPasswordAuthEnabled(), true)

  process.env.AUTH_ENABLE_PASSWORD = 'false'
  assert.equal(isPasswordAuthEnabled(), false)
})

test('a provider is only enabled when both halves of its credential pair exist', () => {
  clearAuthEnvironment()
  assert.deepEqual(getEnabledSocialProviders(), [])

  // A half-configured provider would render a button that always fails.
  process.env.GOOGLE_CLIENT_ID = 'google-client-id'
  assert.deepEqual(getEnabledSocialProviders(), [])

  process.env.GOOGLE_CLIENT_SECRET = 'google-client-secret'
  assert.deepEqual(getEnabledSocialProviders(), ['google'])

  process.env.GITHUB_CLIENT_ID = 'github-client-id'
  process.env.GITHUB_CLIENT_SECRET = 'github-client-secret'
  assert.deepEqual(getEnabledSocialProviders(), ['google', 'github'])
})

test('disabling passwords without an OAuth provider is rejected as a lockout', () => {
  clearAuthEnvironment()
  process.env.AUTH_ENABLE_PASSWORD = 'false'

  // This is the exact misconfiguration that would leave no way to sign in,
  // including for administrators, so it must fail loudly at startup.
  assert.throws(() => assertSignInMethodAvailable(), /No sign-in method is configured/)

  process.env.GOOGLE_CLIENT_ID = 'google-client-id'
  process.env.GOOGLE_CLIENT_SECRET = 'google-client-secret'
  assert.doesNotThrow(() => assertSignInMethodAvailable())
})

test('password auth alone satisfies the sign-in requirement', () => {
  clearAuthEnvironment()
  assert.doesNotThrow(() => assertSignInMethodAvailable())
})

test('LinkedIn and X sign-in use separate complete app credentials', () => {
  clearAuthEnvironment()
  process.env.PLATFORM_AUTH_LINKEDIN_CLIENT_ID = 'fixture'
  assert.deepEqual(getEnabledSocialProviders(), [])
  process.env.PLATFORM_AUTH_LINKEDIN_CLIENT_SECRET = 'fixture'
  process.env.PLATFORM_AUTH_TWITTER_CLIENT_ID = 'fixture'
  process.env.PLATFORM_AUTH_TWITTER_CLIENT_SECRET = 'fixture'
  assert.deepEqual(getEnabledSocialProviders(), ['linkedin', 'twitter'])
})

test('getDocSyncUrl accepts HTTPS host roots and loopback dev origins and rejects unsafe URLs', () => {
  clearAuthEnvironment()
  assert.equal(getDocSyncUrl(), undefined)

  process.env.PLATFORM_DOCSYNC_URL = 'https://dante-sync.playbookmedia.io/'
  assert.equal(getDocSyncUrl(), 'https://dante-sync.playbookmedia.io')

  process.env.PLATFORM_DOCSYNC_URL = 'http://127.0.0.1:3000'
  assert.equal(getDocSyncUrl(), 'http://127.0.0.1:3000')

  for (const invalid of [
    'http://dante-sync.playbookmedia.io',
    'https://dante-sync.playbookmedia.io/v1/docsync',
    'https://user@dante-sync.playbookmedia.io',
    'https://dante-sync.playbookmedia.io?foo=bar',
  ]) {
    process.env.PLATFORM_DOCSYNC_URL = invalid
    assert.throws(() => getDocSyncUrl(), /PLATFORM_DOCSYNC_URL/)
  }
})
