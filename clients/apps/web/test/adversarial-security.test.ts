import assert from 'node:assert/strict'
import { createHmac } from 'node:crypto'
import test from 'node:test'
import { validateDrainEndpoint } from '@/lib/audit/drain-schema'
import {
  accessAllows,
  assignableOrganizationRoles,
  hasPermission,
  normalizeOrganizationRole,
  organizationRoles,
  permissions,
} from '@/lib/auth/permissions'
import { verifyBillingSignature } from '@/lib/billing/signature'
import {
  isBlockedAddressOrHost,
  isPublicAddress,
  isReservedHostname,
} from '@/lib/launch/safe-fetch'
import { assertTenantObjectKey, buildTenantObjectKey } from '@/lib/tenant/object-key'
import { campaignCreateSchema, releaseCreateSchema } from '@/lib/tenant/schemas'

const ADVERSARIAL_SSRF_URLS = [
  'https://127.0.0.1/admin',
  'https://127.0.0.2/admin',
  'https://0.0.0.0/admin',
  'https://10.0.0.1/internal',
  'https://172.16.0.1/internal',
  'https://172.31.255.254/internal',
  'https://192.168.1.1/router',
  'https://169.254.169.254/latest/meta-data/',
  'https://100.64.0.1/cgnat',
  'https://localhost/hook',
  'https://api.localhost/hook',
  'https://service.local/hook',
  'https://metadata.google.internal/computeMetadata/v1/',
  'https://[::1]/loopback',
  'https://[::]/unspecified',
  'https://[fc00::1]/ula',
  'https://[fd12:3456::1]/ula',
  'https://[fe80::1]/link-local',
  'https://[febf::1]/link-local',
  'https://[::ffff:127.0.0.1]/mapped-v4-loopback',
  'https://[::ffff:169.254.169.254]/mapped-v4-metadata',
  'https://[::ffff:10.0.0.1]/mapped-v4-rfc1918',
  'https://[::ffff:7f00:1]/mapped-v4-hex',
  'https://[::ffff:a9fe:a9fe]/mapped-v4-hex-metadata',
  'https://[2001:db8::1]/doc',
  'https://[2002:c000:0204::1]/6to4',
  'https://[2001::1]/teredo',
  'https://user:pass@logs.example.com/ingest',
]

test('SSRF canonical guard rejects private, loopback, metadata, CGNAT, and hex IPv4-mapped IPv6 targets', () => {
  for (const raw of ADVERSARIAL_SSRF_URLS) {
    assert.throws(
      () => validateDrainEndpoint(raw),
      `validateDrainEndpoint must reject adversarial SSRF target: ${raw}`
    )
    const parsed = new URL(raw)
    if (!parsed.username && !parsed.password) {
      assert.equal(
        isBlockedAddressOrHost(parsed.hostname),
        true,
        `isBlockedAddressOrHost must block ${parsed.hostname} (from ${raw})`
      )
    }
  }
  // Non-HTTP(S) schemes must always be rejected even outside production
  for (const badScheme of [
    'ftp://logs.example.com/ingest',
    'gopher://logs.example.com/ingest',
    'file:///etc/passwd',
  ]) {
    assert.throws(
      () => validateDrainEndpoint(badScheme),
      `validateDrainEndpoint must reject non-HTTP scheme: ${badScheme}`
    )
  }
  // Trailing-dot and whitespace-padded IP literals must be blocked directly
  assert.equal(isBlockedAddressOrHost('127.0.0.1.'), true)
  assert.equal(isBlockedAddressOrHost('169.254.169.254.'), true)
  assert.equal(isBlockedAddressOrHost(' 127.0.0.1 '), true)
  assert.equal(isReservedHostname('localhost.'), true)
  // Legitimate public HTTPS endpoints continue to work
  assert.doesNotThrow(() => validateDrainEndpoint('https://logs.example.com/ingest'))
  assert.equal(isBlockedAddressOrHost('logs.example.com'), false)
  assert.equal(isPublicAddress('93.184.216.34'), true)
  assert.equal(isPublicAddress('2606:2800:220:1:248:1893:25c8:1946'), true)
  assert.equal(isReservedHostname('metadata.google.internal.'), true)
})

test('tenant object keys block path traversal, empty segments, and cross-organization prefixes (REG-03)', () => {
  const validKey = buildTenantObjectKey({
    organizationId: 'org_alpha',
    classification: 'export',
    assetId: 'asset_123',
    revision: 1,
    fileName: 'release-card.png',
  })
  assert.doesNotThrow(() => assertTenantObjectKey('org_alpha', validKey))

  const hostileKeys = [
    'org/org_beta/export/asset_123/1/release-card.png',
    'org/org_alpha/../org_beta/export/asset_123/1/secret.png',
    'org/org_alpha/export/../../org_beta/secret.png',
    'org/org_alpha/./secret.png',
    'org/org_alpha/',
    'org/org_alpha//double-slash.png',
    'org/org_alpha/export/file%20name.png',
    'org/org_alpha/export/file\x00.png',
    'org/org_alpha_other/export/asset_123/1/file.png',
  ]
  for (const key of hostileKeys) {
    assert.throws(
      () => assertTenantObjectKey('org_alpha', key),
      `assertTenantObjectKey must reject hostile key: ${JSON.stringify(key)}`
    )
  }
})

test('property: RBAC privilege escalation and subtractive permission-group invariants hold across all role/permission pairs', () => {
  const ownerOnly = new Set([
    'billing:manage',
    'workspace:delete',
    'workspace:transfer_ownership',
    'support:manage',
  ])
  // Unknown and legacy roles always normalize to least-privilege viewer
  for (const hostileRole of ['', 'superadmin', 'root', 'OWNER', 'member', 'owner ', '__proto__']) {
    assert.equal(normalizeOrganizationRole(hostileRole), 'viewer')
  }
  // Assignable roles never include owner
  assert.equal((assignableOrganizationRoles as readonly string[]).includes('owner'), false)

  const nonApprovers = new Set(['viewer', 'creator', 'publisher', 'writer_publisher'])
  const viewerForbidden = new Set([
    'release:approve',
    'release:create',
    'campaign:publish',
    'member:invite',
    'member:remove',
    'api_key:manage',
    'billing:manage',
    'workspace:delete',
  ])

  for (const role of organizationRoles) {
    for (const perm of permissions) {
      const base = hasPermission(role, perm)
      if (role === 'owner') {
        assert.equal(base, true, `owner must hold ${perm}`)
      } else if (ownerOnly.has(perm)) {
        assert.equal(base, false, `non-owner role ${role} must never hold ${perm}`)
      }
      if (nonApprovers.has(role) && perm === 'release:approve') {
        assert.equal(base, false, `non-approver role ${role} must never hold release:approve`)
      }
      if (role === 'viewer' && viewerForbidden.has(perm)) {
        assert.equal(base, false, `viewer must never hold ${perm}`)
      }
      // Subtractive permission group invariant: denying a permission removes it, never grants one
      assert.equal(
        accessAllows({ role, deniedPermissions: [perm] }, perm),
        false,
        `denied permission ${perm} must be blocked for ${role}`
      )
      assert.equal(
        accessAllows({ role, deniedPermissions: [] }, perm),
        base,
        `empty denied list must equal base permission for ${role}/${perm}`
      )
    }
  }
})

test('billing HMAC webhook signature rejects forgery, tampered payload, wrong secret, and malformed hex', () => {
  const secret = 'whsec_test_billing_secret_value_123456'
  const payload = JSON.stringify({ organizationId: 'org_1', plan: 'pro', status: 'active' })
  const validSig = createHmac('sha256', secret).update(payload).digest('hex')

  assert.equal(verifyBillingSignature(payload, validSig, secret), true)
  assert.equal(verifyBillingSignature(payload, `sha256=${validSig}`, secret), true)
  // Tampered payload
  assert.equal(verifyBillingSignature(`${payload} `, validSig, secret), false)
  // Wrong or empty secret
  assert.equal(verifyBillingSignature(payload, validSig, `${secret}x`), false)
  assert.equal(verifyBillingSignature(payload, validSig, ''), false)
  // Null / truncated / empty / non-hex / flipped bit
  assert.equal(verifyBillingSignature(payload, null, secret), false)
  assert.equal(verifyBillingSignature(payload, '', secret), false)
  assert.equal(verifyBillingSignature(payload, validSig.slice(0, -2), secret), false)
  const flipped = (validSig[0] === 'a' ? 'b' : 'a') + validSig.slice(1)
  assert.equal(verifyBillingSignature(payload, flipped, secret), false)
  assert.equal(verifyBillingSignature(payload, 'z'.repeat(64), secret), false)
})

test('release and campaign schemas reject HTML/XSS, NUL bytes, javascript: URLs, and accept product_hunt channel (REG-10)', () => {
  // Reject XSS/HTML, NUL bytes, and hostile URL schemes in release briefs
  const badReleases = [
    { title: 'Clean title', description: '<script>alert(1)</script>' },
    { title: 'Clean title', audience: 'Click <a href="x">here</a>' },
    { title: 'Clean title', description: 'Hello\x00world' },
    { title: 'Clean', benefitStatement: '', sourceUrls: ['javascript:alert(1)'] },
    { title: 'Clean', benefitStatement: '', sourceUrls: ['file:///etc/passwd'] },
  ]
  for (const input of badReleases) {
    const parsed = releaseCreateSchema.safeParse(input)
    assert.equal(parsed.success, false, `releaseCreateSchema must reject ${JSON.stringify(input)}`)
  }
  assert.equal(
    releaseCreateSchema.safeParse({
      title: 'Shots v2.0 — Unicode 🚀 & 日本語',
      benefitStatement: 'Faster release verification.',
      sourceUrls: ['https://github.com/PlaybookMediaLLC/shots/releases/tag/v2.0.0'],
    }).success,
    true
  )

  // Campaign channelSlugSchema accepts product_hunt (underscore) and rejects traversal/XSS
  const goodCampaign = campaignCreateSchema.safeParse({
    name: 'Launch Campaign',
    objective: 'Announce v2.0 on Product Hunt',
    angles: [{ title: 'Angle 1', hook: 'Core story' }],
    posts: [{ angleIndex: 0, channel: 'product_hunt', copy: 'Now live on Product Hunt.' }],
  })
  assert.equal(goodCampaign.success, true)

  const badCampaign = campaignCreateSchema.safeParse({
    name: 'Launch Campaign',
    objective: 'Announce v2.0',
    angles: [{ title: 'Angle 1', hook: 'Core story' }],
    posts: [{ angleIndex: 0, channel: '../admin', copy: 'Bad channel.' }],
  })
  assert.equal(badCampaign.success, false)
})
