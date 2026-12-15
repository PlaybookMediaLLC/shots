import assert from 'node:assert/strict'
import test from 'node:test'
import {
  inAppCanonicalPath,
  needsSignIn,
  productPageRedirect,
  SIGNED_IN_PATHS,
  STANDALONE_EDITOR_PATHS,
  STANDALONE_TOOL_PATHS,
} from '../lib/auth/sign-in-gate'
import { IN_APP_TOOLS } from '../lib/platform/navigation'
import { TOOL_SLUGS } from '../lib/seo/tools'

function request(path: string, cookie?: string) {
  const headers = new Headers(cookie ? { cookie } : {})
  return { headers, nextUrl: new URL(`https://shots.playbookmedia.io${path}`) }
}

test('every image tool, in-app utility slug, and conversion page needs sign-in', () => {
  for (const slug of TOOL_SLUGS) {
    assert.ok(needsSignIn(slug), `${slug} is not gated`)
  }
  for (const tool of IN_APP_TOOLS) {
    assert.ok(needsSignIn(`/${tool.slug}`), `/${tool.slug} is not gated`)
  }
  assert.deepEqual([...SIGNED_IN_PATHS], [...STANDALONE_EDITOR_PATHS, ...STANDALONE_TOOL_PATHS])
  assert.ok(SIGNED_IN_PATHS.length > 0)
})

test('product pages need sign-in in every locale; marketing pages and /tools hub do not', () => {
  assert.ok(needsSignIn('/code'))
  assert.ok(needsSignIn('/de/tweet'))
  assert.ok(needsSignIn('/store-screenshots/new'))
  for (const path of [
    '/landing',
    '/pricing',
    '/tools',
    '/features/code-snippets',
    '/docs',
    '/de',
    '/codex',
  ]) {
    assert.equal(needsSignIn(path), false, path)
  }
})

test('inAppCanonicalPath maps standalone editors and tools to their in-app /create routes', () => {
  assert.equal(inAppCanonicalPath('/code'), '/create/code')
  assert.equal(inAppCanonicalPath('/de/tweet'), '/create/tweet')
  assert.equal(inAppCanonicalPath('/store-screenshots'), '/create/store')
  assert.equal(inAppCanonicalPath('/crop-image'), '/create/tools/crop-image')
  assert.equal(inAppCanonicalPath('/fr/remove-background'), '/create/tools/remove-background')
  assert.equal(inAppCanonicalPath('/compress-video'), '/create/tools/compress-video')
  assert.equal(inAppCanonicalPath('/tools'), null)
  assert.equal(inAppCanonicalPath('/pricing'), null)
})

const paid = { hasOrganization: true, isWorkspaceOperational: true, hasPaidPlan: true }
const session = 'better-auth.session_token=abc'

test('a visitor without a session goes to sign-in and comes back', async () => {
  const target = await productPageRedirect(request('/fr/compress-image?q=1'), async () => paid)
  assert.equal(target?.pathname, '/fr/sign-in')
  assert.equal(target?.searchParams.get('callbackURL'), '/fr/compress-image?q=1')
  assert.equal(await productPageRedirect(request('/pricing'), async () => null), null)
  assert.equal(await productPageRedirect(request('/tools'), async () => null), null)
})

test('a stale session cookie is checked, not trusted', async () => {
  const target = await productPageRedirect(request('/code', session), async () => null)
  assert.equal(target?.pathname, '/sign-in')
})

test('a workspace without an operational paid plan cannot open paid image tools', async () => {
  const unpaid = { ...paid, hasPaidPlan: false }
  const target = await productPageRedirect(request('/de/tweet', session), async () => unpaid)
  assert.equal(target?.href, 'https://shots.playbookmedia.io/de/upgrade?from=%2Ftweet')
  const noWorkspace = { ...paid, hasOrganization: false }
  const onboarding = await productPageRedirect(request('/code', session), async () => noWorkspace)
  assert.equal(onboarding?.pathname, '/onboarding')
  const suspended = { ...paid, isWorkspaceOperational: false }
  const recovery = await productPageRedirect(request('/crop-image', session), async () => suspended)
  assert.equal(recovery?.pathname, '/settings')
})

test('a paid workspace on any session cookie name gets through', async () => {
  assert.equal(await productPageRedirect(request('/code', session), async () => paid), null)
  const secure = request('/code', '__Secure-better-auth.session_token=abc')
  assert.equal(await productPageRedirect(secure, async () => paid), null)
})
