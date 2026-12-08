import { execFileSync } from 'node:child_process'
import { browserRequest, expect, requestJson, test } from './framework'

const secretNames = [
  'AUDIT_DRAIN_ENCRYPTION_KEY',
  'BETTER_AUTH_SECRET',
  'CLEANUP_SECRET',
  'DATABASE_URL',
  'E2E_DATABASE_URL',
  'POSTGRES_APP_PASSWORD',
  'R2_SECRET_ACCESS_KEY',
  'STORE_PUBLISHING_ENCRYPTION_KEY',
  'REDIS_URL',
  'RUSTFS_SECRET_KEY',
  'STORAGE_SERVICE_KEY',
] as const

function getSecrets(): string[] {
  return secretNames
    .map((name) => process.env[name])
    .filter((value): value is string => Boolean(value))
}

function assertNoSecrets(text: string, secrets: string[]): void {
  for (const secret of secrets) {
    expect(text.includes(secret)).toBe(false)
  }
}

function getComposeLogs(): string {
  return execFileSync(
    'docker',
    [
      'compose',
      '--env-file',
      '.local/dev.env',
      '--file',
      'dev/compose.yaml',
      'logs',
      '--no-color',
      '--tail',
      '300',
      'app',
      'publishing-backend',
    ],
    { cwd: '../../..', encoding: 'utf8' }
  )
}

test(
  'server secrets never appear in browser data or local dependency logs',
  { tag: '@smoke' },
  async ({ app, page }) => {
    await app.open('/sign-in')
    const [health, session, screenshot] = await Promise.all([
      browserRequest(page, '/api/health'),
      browserRequest(page, '/api/auth/get-session'),
      requestJson(page, '/api/screenshot', { url: 'not-a-url' }),
    ])
    const bundles = await page.locator('script[src]').evaluateAll(async (scripts) => {
      return Promise.all(
        [...scripts].map(async (script) => {
          const source = script.getAttribute('src')
          return source ? (await fetch(source)).text() : ''
        })
      )
    })
    const secrets = getSecrets()
    expect(
      secrets.length,
      'secret-exposure smoke test requires at least one server secret env var to be populated'
    ).toBeGreaterThan(0)

    assertNoSecrets(
      [
        await page.content(),
        ...bundles,
        JSON.stringify(health.body),
        JSON.stringify(session.body),
        JSON.stringify(screenshot.body),
      ].join('\n'),
      secrets
    )
    if (process.env.E2E_COMPOSE_LOGS === 'true') {
      assertNoSecrets(getComposeLogs(), secrets)
    }
  }
)
