import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { ScreenshotStudioBackendSDK } from '../../../packages/screenshot-studio-backend-sdk/src'
import { SignInPanel } from '@/components/workflows/CaptureSignInPanel'
import {
  autoCaptureResultSchema,
  captureAuthAttemptSchema,
  captureConnectionCreateSchema,
  captureConnectionInputSchema,
  captureConnectionSchema,
  captureLoginRecipeSchema,
  captureConnectStartSchema,
  captureOverviewSchema,
  captureQualityReportSchema,
  captureRecipeInputSchema,
  captureSecretSchema,
  createEnvironmentProfileSchema,
  createFeatureFlagSourceSchema,
  discoveredLoginRecipeSchema,
  environmentProfileSchema,
  featureFlagSourceSchema,
  privateRunnerSchema,
  proposeCaptureRecipeInputSchema,
  proposedCaptureRecipeSchema,
  registerPrivateRunnerSchema,
  upsertCaptureSecretSchema,
  type CaptureOverview,
} from '@/lib/api/contracts/capture'
import {
  ACTIVE_AUTH_ATTEMPT_STATES,
  DEFAULT_ZERO_CONFIG_MARKER,
  emailAuthFailureMessage,
  loginRecipeForm,
  loginRecipeInput,
  activeRecipeForSurface,
  captureConnectionInput,
  captureInProgress,
  captureJobFrames,
  captureNavigationSummary,
  captureRecipeInput,
  latestCaptureTest,
  workflowCaptureRecipes,
  captureSetupWarning,
  deploymentCaptureEnvironment,
} from '@/lib/workflows/capture'

const recipeForm = {
  connectionId: 'connection_1',
  height: '900',
  marker: ' [data-testid=invoices] ',
  masks: '.email, .phone\n\n  .card > .number  \n',
  name: 'Billing',
  path: '/billing',
  surfaceId: 'surface_1',
  versionPath: ' ',
  width: '1440',
  objective: '',
  navigationSteps: '4',
  navigationCredits: '10',
}

test('AI capture settings persist only when a bounded objective is enabled', () => {
  assert.equal(captureRecipeInput(recipeForm).definition.navigation, undefined)
  const input = captureRecipeInput({ ...recipeForm, objective: '  Show the invoice history  ' })
  assert.deepEqual(captureRecipeInputSchema.parse(input).definition.navigation, {
    objective: 'Show the invoice history',
    maxSteps: 4,
    creditLimit: 10,
  })
  for (const override of [
    { navigationSteps: '0' },
    { navigationSteps: '7' },
    { navigationCredits: '21' },
  ]) {
    assert.equal(
      captureRecipeInputSchema.safeParse(
        captureRecipeInput({ ...recipeForm, objective: 'Show invoices', ...override })
      ).success,
      false
    )
  }
})

const connection = {
  createdAt: '2026-11-04T12:00:00Z',
  environment: 'demo',
  expectedAccount: 'demo@example.com',
  failureCode: null,
  generation: 0,
  hosts: ['app.example.com'],
  id: 'connection_1',
  identitySelector: '#account',
  connectPhase: null,
  loginHosts: [],
  name: 'Demo',
  origin: 'https://app.example.com',
  protectedPath: '/settings',
  revokedAt: null,
  sourceAppId: 'source_1',
  stateExpiresAt: null,
  status: 'READY',
  updatedAt: '2026-11-04T12:00:00Z',
  validatedAt: null,
} satisfies CaptureOverview['connections'][number]

const recipe = {
  connectionId: 'connection_1',
  createdAt: '2026-11-04T12:00:00Z',
  definition: captureRecipeInput(recipeForm).definition,
  hash: 'abc',
  id: 'recipe_1',
  name: 'Billing',
  status: 'ACTIVE',
  surfaceId: 'surface_1',
  testedAt: null,
  version: 2,
} satisfies CaptureOverview['recipes'][number]

const job = {
  assetId: null,
  attempts: 0,
  connectionId: 'connection_1',
  createdAt: '2026-11-04T12:00:00Z',
  deploymentEventId: null,
  expectedRevision: null,
  failureCode: null,
  id: 'job_1',
  kind: 'test',
  phase: 'QUEUED',
  recipeId: 'recipe_1',
  recipeVersion: 2,
  surfaceCaptureId: null,
  surfaceId: 'surface_1',
  updatedAt: '2026-11-04T12:00:00Z',
} satisfies CaptureOverview['jobs'][number]

const overview: CaptureOverview = {
  available: true,
  connections: [connection],
  jobs: [],
  recipes: [recipe],
}

test('the overview parses the records the backend returns', () => {
  const jobs = ['test', 'manual', 'agent', 'deployment'].map((kind) => ({ ...job, kind }))
  const parsed = captureOverviewSchema.parse({ ...overview, jobs })
  assert.deepEqual(parsed, { ...overview, jobs })
  assert.equal(
    captureOverviewSchema.safeParse({ ...overview, jobs: [{ ...job, kind: 'unknown' }] }).success,
    false
  )
})

test('the sign-in link must be https, and a refused link is never repeated', () => {
  const start = { expiresAt: '2026-11-04T12:00:00Z', intentId: 'intent' }
  const liveViewUrl = 'https://live.example/session?token=secret'
  assert.equal(captureConnectStartSchema.parse({ ...start, liveViewUrl }).liveViewUrl, liveViewUrl)
  for (const unsafe of ['javascript:alert(1)//secret', 'http://live.example/secret']) {
    const result = captureConnectStartSchema.safeParse({ ...start, liveViewUrl: unsafe })
    assert.equal(result.success, false)
    assert.doesNotMatch(JSON.stringify(result.error?.issues), /secret/)
  }
})

test('the sign-in link opens without sharing a referrer or reaching autocapture', () => {
  const html = renderToStaticMarkup(
    createElement(SignInPanel, {
      busy: false,
      onFinish: () => undefined,
      onRefresh: () => undefined,
      start: {
        expiresAt: '2026-11-04T12:00:00Z',
        intentId: 'intent',
        liveViewUrl: 'https://live.example/session',
      },
    })
  )
  assert.match(html, /<a [^>]*href="https:\/\/live\.example\/session"/)
  assert.match(html, /<a [^>]*target="_blank"/)
  assert.match(html, /<a [^>]*rel="noopener noreferrer"/)
  assert.match(html, /<a [^>]*referrerPolicy="no-referrer"/i)
  assert.match(html, /<a [^>]*class="[^"]*ph-no-capture/)
})

test('a connection form becomes bounded backend input', () => {
  const form = {
    environment: 'demo' as const,
    expectedAccount: 'demo@example.com',
    hosts: 'app.example.com, api.example.com\n*.cdn.example.com',
    identitySelector: '#account',
    loginHosts: '',
    name: 'Demo',
    origin: 'https://app.example.com',
    protectedPath: '/settings',
    sourceAppId: '',
  }
  const input = captureConnectionInput(form)
  assert.deepEqual(input.hosts, ['app.example.com', 'api.example.com', '*.cdn.example.com'])
  assert.deepEqual(input.loginHosts, [])
  assert.equal(input.sourceAppId, undefined)
  assert.equal(captureConnectionInputSchema.safeParse(input).success, true)
  assert.equal(
    captureConnectionInputSchema.safeParse(captureConnectionInput({ ...form, hosts: ' ' })).success,
    false
  )
  const hosts = Array.from({ length: 11 }, (_, index) => `h${index}.example.com`).join(',')
  const tooMany = captureConnectionInputSchema.safeParse(captureConnectionInput({ ...form, hosts }))
  assert.equal(tooMany.error?.issues[0]?.message, 'Approve at most 10 hosts.')
})

test('a recipe form opens the screen and requires its element', () => {
  const input = captureRecipeInput(recipeForm)
  assert.deepEqual(input.definition, {
    markers: ['[data-testid=invoices]'],
    // One selector per line, because a selector may hold a comma.
    masks: ['.email, .phone', '.card > .number'],
    schemaVersion: 1,
    steps: [{ kind: 'NAVIGATE', path: '/billing' }],
    viewport: { height: 900, width: 1440 },
  })
  assert.equal(captureRecipeInputSchema.safeParse(input).success, true)
  const proven = captureRecipeInput({ ...recipeForm, masks: '', versionPath: '/api/version' })
  assert.deepEqual(proven.definition.version, { path: '/api/version' })
  assert.equal('masks' in proven.definition, false)
  const huge = captureRecipeInputSchema.safeParse(
    captureRecipeInput({ ...recipeForm, width: '4000' })
  )
  assert.equal(huge.error?.issues[0]?.message, 'Use a viewport from 320×320 up to 1920×1080.')
})

test('a recipe may capture at double resolution and crop to its element', () => {
  const sharp = captureRecipeInput({ ...recipeForm, sharp: true, cropToMarker: true })
  assert.deepEqual(sharp.definition.viewport, { height: 900, width: 1440, scale: 2 })
  assert.equal(sharp.definition.crop, 'marker')
  assert.equal(captureRecipeInputSchema.safeParse(sharp).success, true)
  const phase2 = captureRecipeInput({
    ...recipeForm,
    colorScheme: 'dark',
    maskStyle: 'blur',
    optionalMasks: '.toast',
    forbidden: '.error-banner',
    allowedPostPaths: '/graphql',
    versionPath: '',
    versionSelector: 'meta[name=build]',
    verifyWithVision: true,
  })
  assert.equal(phase2.definition.colorScheme, 'dark')
  assert.equal(phase2.definition.maskStyle, 'blur')
  assert.deepEqual(phase2.definition.optionalMasks, ['.toast'])
  assert.deepEqual(phase2.definition.forbidden, ['.error-banner'])
  assert.deepEqual(phase2.definition.allowedPostPaths, ['/graphql'])
  assert.deepEqual(phase2.definition.version, { selector: 'meta[name=build]' })
  assert.equal(phase2.definition.verifyWithVision, true)
  assert.equal(captureRecipeInputSchema.safeParse(phase2).success, true)
  const tooSharp = {
    ...sharp,
    definition: { ...sharp.definition, viewport: { height: 900, width: 1440, scale: 3 } },
  }
  assert.equal(captureRecipeInputSchema.safeParse(tooSharp).success, false)
})

test('an AI capture shows its path as kinds and paths, never page text', () => {
  assert.equal(captureNavigationSummary({}), null)
  assert.equal(
    captureNavigationSummary({
      navigationActions: [
        { kind: 'link', path: '/reports' },
        { kind: 'button', path: '/reports' },
        { kind: 'frame', path: '/reports' },
      ],
    }),
    'AI opened /reports, then pressed a button on /reports, then framed the result on /reports.'
  )
})

test('a connection may prove its account by text alone', () => {
  const connectionForm = {
    environment: 'demo' as const,
    expectedAccount: 'demo@example.com',
    hosts: 'app.example.com',
    identitySelector: '',
    loginHosts: '',
    name: 'Demo',
    origin: 'https://app.example.com',
    protectedPath: '/settings',
    sourceAppId: '',
  }
  const input = captureConnectionInput(connectionForm)
  assert.equal(captureConnectionInputSchema.safeParse(input).success, true)
})

test('the page polls while a sign-in is being checked or a job can still move', () => {
  assert.equal(captureInProgress(overview), false)
  const finishing = { ...connection, connectPhase: 'FINISHING' }
  assert.equal(captureInProgress({ ...overview, connections: [finishing] }), true)
  assert.equal(
    captureInProgress({ ...overview, connections: [{ ...connection, connectPhase: 'OPEN' }] }),
    false
  )
  for (const [phase, moving] of [
    ['QUEUED', true],
    ['WAITING_DEPLOYMENT', true],
    ['RUNNING', true],
    ['NEEDS_AUTH', false],
    ['SUCCEEDED', false],
    ['FAILED', false],
    ['CANCELLED', false],
  ] as const) {
    assert.equal(captureInProgress({ ...overview, jobs: [{ ...job, phase }] }), moving, phase)
  }
})

test('a recipe shows its own newest test, not a later job of another kind', () => {
  const later = { ...job, id: 'job_0', kind: 'manual' as const }
  const older = { ...job, id: 'job_2' }
  assert.equal(latestCaptureTest([later, job, older], 'recipe_1')?.id, 'job_1')
  assert.equal(latestCaptureTest([job], 'other'), undefined)
})

test('only an active recipe of this surface replaces a public screenshot', () => {
  const draft = { ...recipe, id: 'draft', status: 'DRAFT' as const }
  const elsewhere = { ...recipe, id: 'elsewhere', surfaceId: 'surface_2' }
  assert.equal(activeRecipeForSurface([draft, elsewhere], 'surface_1'), undefined)
  assert.equal(activeRecipeForSurface([draft, recipe, elsewhere], 'surface_1')?.id, 'recipe_1')
})

test('a workflow offers only active recipes the backend would run for its repository', () => {
  const list = (changes: Partial<CaptureOverview>) =>
    workflowCaptureRecipes({ ...overview, ...changes }, 'source_1').map((item) => item.id)
  assert.deepEqual(list({}), ['recipe_1'])
  assert.deepEqual(list({ recipes: [{ ...recipe, status: 'DRAFT' }] }), [])
  assert.deepEqual(list({ connections: [{ ...connection, sourceAppId: 'source_2' }] }), [])
  assert.deepEqual(list({ connections: [{ ...connection, status: 'REVOKED' }] }), [])
})

test('deployment setup keeps current state and versioned recipes distinct', () => {
  const current = {
    ...overview,
    recipes: [{ ...recipe, definition: { ...recipe.definition, version: undefined } }],
  }
  assert.match(captureSetupWarning(current, 'source_1', false) ?? '', /version path/)
  assert.equal(captureSetupWarning(current, 'source_1', true), null)
  assert.match(captureSetupWarning(current, 'other', true) ?? '', /repository/)
  assert.match(
    captureSetupWarning(
      { ...current, connections: [{ ...connection, environment: 'staging' }] },
      'source_1',
      true,
      'production'
    ) ?? '',
    /production/
  )
  const staging = { ...overview, connections: [{ ...connection, environment: 'staging' as const }] }
  const production = { field: 'deployment.environment', operator: 'eq', values: ['production'] }
  assert.match(
    captureSetupWarning(staging, 'source_1', false, deploymentCaptureEnvironment(production)) ?? '',
    /production/
  )
  assert.equal(deploymentCaptureEnvironment({ ...production, operator: 'ne' }), undefined)
  assert.equal(deploymentCaptureEnvironment({ group: 'NOT', children: [production] }), undefined)
  assert.equal(
    deploymentCaptureEnvironment({ ...production, values: ['demo', 'staging'] }),
    undefined
  )
  const parsed = captureOverviewSchema.parse({
    ...current,
    jobs: [
      {
        ...job,
        attemptHistory: [
          {
            attemptNumber: 1,
            provider: 'browserbase',
            status: 'FAILED',
            failureStage: 'verification',
            failureCode: 'marker_missing',
            cacheHit: false,
            browserSessionId: 'redacted',
          },
        ],
      },
    ],
  })
  assert.equal(parsed.jobs[0]?.attemptHistory?.[0]?.failureStage, 'verification')
  assert.doesNotMatch(JSON.stringify(parsed), /redacted/)
})

test('the SDK calls each capture route in the workspace scope', async () => {
  const requests: string[] = []
  const sdk = new ScreenshotStudioBackendSDK(
    'https://backend.example',
    'service-secret',
    {
      organizationId: 'org-1',
      requestId: 'req-1',
      sessionId: 'session-1',
      userId: 'user-1',
    },
    async (input, init) => {
      assert.equal(new Headers(init?.headers).get('x-organization-id'), 'org-1')
      requests.push(`${init?.method} ${new URL(String(input)).pathname} ${init?.body ?? ''}`.trim())
      return Response.json({})
    }
  )
  await sdk.captureOverview()
  await sdk.startCaptureConnect('c/1')
  await sdk.refreshCaptureConnect('c/1')
  await sdk.finishCaptureConnect('c1', 'intent')
  await sdk.bootstrapCaptureConnection('c/1')
  await sdk.revokeCaptureConnection('c1')
  await sdk.proposeCaptureRecipe({
    connectionId: 'c1',
    surfaceId: 's1',
    prompt: 'Show cohorts',
  })
  await sdk.autoCaptureFromPrompt({
    connectionId: 'c1',
    surfaceId: 's1',
    prompt: 'Show cohorts',
    sequenceShots: 3,
  })
  await sdk.activateCaptureRecipe('r1')
  await sdk.archiveCaptureRecipe('r1')
  await sdk.requestCaptureJob('r1', { test: true })
  await sdk.getCaptureJob('j/1')
  await sdk.cancelCaptureJob('j1')
  assert.deepEqual(requests, [
    'GET /v1/capture',
    'POST /v1/capture/connections/c%2F1/connect',
    'POST /v1/capture/connections/c%2F1/connect/refresh',
    'POST /v1/capture/connections/c1/connect/finish {"intentId":"intent"}',
    'POST /v1/capture/connections/c%2F1/bootstrap',
    'POST /v1/capture/connections/c1/revoke',
    'POST /v1/capture/recipes/propose {"connectionId":"c1","surfaceId":"s1","prompt":"Show cohorts"}',
    'POST /v1/capture/auto {"connectionId":"c1","surfaceId":"s1","prompt":"Show cohorts","sequenceShots":3}',
    'POST /v1/capture/recipes/r1/activate',
    'POST /v1/capture/recipes/r1/archive',
    'POST /v1/capture/recipes/r1/jobs {"test":true}',
    'GET /v1/capture/jobs/j%2F1',
    'POST /v1/capture/jobs/j1/cancel',
  ])
})

test('capture connection form encodes optional bootstrap fields and scroll navigation summaries', () => {
  const withBootstrap = captureConnectionInputSchema.parse(
    captureConnectionInput({
      bootstrapSecret: '0123456789abcdef-secret',
      bootstrapUrl: ' https://app.example.com/api/shots/bootstrap ',
      environment: 'production',
      expectedAccount: 'demo@example.com',
      hosts: 'app.example.com',
      identitySelector: '[data-account]',
      loginHosts: '',
      name: 'App',
      origin: 'https://app.example.com',
      protectedPath: '/dashboard',
      sourceAppId: '',
    })
  )
  assert.equal(withBootstrap.bootstrapUrl, 'https://app.example.com/api/shots/bootstrap')
  assert.equal(withBootstrap.bootstrapSecret, '0123456789abcdef-secret')

  assert.equal(
    captureNavigationSummary({
      navigationActions: [
        { kind: 'link', path: '/analytics' },
        { kind: 'fill', path: '/analytics' },
        { kind: 'scroll', path: '/analytics' },
        { kind: 'frame', path: '/analytics' },
      ],
    }),
    'AI opened /analytics, then filtered on /analytics, then scrolled on /analytics, then framed the result on /analytics.'
  )
})

test('zero-config AI capture defaults empty markers and validates vision, fill, sequence, and auto-capture contracts', () => {
  const zeroConfig = captureRecipeInputSchema.parse(
    captureRecipeInput({
      ...recipeForm,
      marker: '   ',
      objective: 'Find the weekly cohort chart',
      useVision: true,
      allowSearchFill: true,
      sequenceShots: '3',
    })
  )
  assert.deepEqual(zeroConfig.definition.markers, [DEFAULT_ZERO_CONFIG_MARKER])
  assert.equal(zeroConfig.definition.sequenceShots, 3)
  assert.equal(zeroConfig.definition.navigation?.useVision, true)
  assert.equal(zeroConfig.definition.navigation?.allowSearchFill, true)

  assert.equal(
    captureRecipeInputSchema.safeParse(
      captureRecipeInput({ ...recipeForm, objective: 'Show cohorts', sequenceShots: '5' })
    ).success,
    false
  )
  // Without an AI objective, sequenceShots is omitted so stale values are never saved.
  const withoutObjective = captureRecipeInputSchema.parse(
    captureRecipeInput({ ...recipeForm, objective: ' ', sequenceShots: '3' })
  )
  assert.equal(withoutObjective.definition.sequenceShots, undefined)

  const proposeInput = proposeCaptureRecipeInputSchema.parse({
    connectionId: 'connection_1',
    surfaceId: 'surface_1',
    prompt: 'Show dark mode cohort chart',
    sequenceShots: 3,
  })
  assert.equal(proposeInput.sequenceShots, 3)
  for (const bad of [
    { connectionId: 'c1', surfaceId: 's1', prompt: '   ' },
    { connectionId: 'c1', surfaceId: 's1', prompt: 'x'.repeat(601) },
    { connectionId: 'c1', surfaceId: 's1', prompt: 'ok', sequenceShots: 0 },
    { connectionId: 'c1', surfaceId: 's1', prompt: 'ok', sequenceShots: 5 },
  ]) {
    assert.equal(proposeCaptureRecipeInputSchema.safeParse(bad).success, false)
  }

  const proposed = proposedCaptureRecipeSchema.parse({
    name: 'Dark cohort chart',
    reasoning: 'Matched /analytics from discovered routes.',
    definition: zeroConfig.definition,
  })
  assert.equal(proposed.name, 'Dark cohort chart')

  const auto = autoCaptureResultSchema.parse({
    recipe,
    job: { ...job, sequenceAssetIds: ['asset_1', 'asset_2', 'asset_3'] },
  })
  assert.deepEqual(auto.job.sequenceAssetIds, ['asset_1', 'asset_2', 'asset_3'])
  assert.deepEqual(captureJobFrames(auto.job), ['asset_1', 'asset_2', 'asset_3'])
  assert.deepEqual(captureJobFrames({ assetId: 'asset_only' }), ['asset_only'])
  assert.deepEqual(captureJobFrames({ assetId: null }), [])
})

test('a connection may take a Shots test email address instead of an account', () => {
  const form = {
    assignTestEmail: true,
    environment: 'staging' as const,
    expectedAccount: '',
    hosts: 'app.example.com',
    identitySelector: '',
    loginHosts: '',
    name: 'Demo',
    origin: 'https://app.example.com',
    protectedPath: '/app',
    sourceAppId: '',
  }
  const parsed = captureConnectionCreateSchema.safeParse(captureConnectionInput(form))
  assert.ok(parsed.success)
  assert.equal(parsed.data.assignTestEmail, true)
  assert.equal(
    captureConnectionCreateSchema.safeParse({
      ...captureConnectionInput(form),
      expectedAccount: 'me@x.com',
    }).success,
    false
  )
  assert.equal(
    captureConnectionCreateSchema.safeParse({
      ...captureConnectionInput(form),
      assignTestEmail: false,
    }).success,
    false
  )
})

test('a login recipe form sends only the chosen method’s fields', () => {
  const link = loginRecipeInput({
    ...loginRecipeForm(null),
    codeInput: '#ignored',
    emailInput: ' [data-testid=email] ',
    expectedSenders: 'login@acme.test, @mail.acme.test',
    linkHosts: 'auth.acme.test',
    linkPaths: '/auth/callback',
    requestChallenge: '#send',
    submitPaths: '/api/auth/email',
  })
  assert.deepEqual(link.expectedSenders, ['login@acme.test', '@mail.acme.test'])
  assert.equal(link.recipe.codeInput, undefined)
  assert.equal(link.recipe.emailInput, '[data-testid=email]')
  assert.ok(captureLoginRecipeSchema.safeParse(link.recipe).success)
  const code = loginRecipeInput({
    ...loginRecipeForm(null),
    codeInput: '[data-testid=code]',
    emailInput: '#email',
    expectedSenders: 'login@acme.test',
    linkHosts: 'ignored.acme.test',
    method: 'EMAIL_CODE',
    requestChallenge: '#send',
    submitPaths: '/api/auth/email',
  })
  assert.equal(code.recipe.codeLength, 6)
  assert.equal(code.recipe.linkHosts, undefined)
  assert.ok(captureLoginRecipeSchema.safeParse(code.recipe).success)
})

test('email sign-in records parse and explain failures without content', () => {
  const attempt = {
    completedAt: null,
    connectionId: 'c1',
    deadlineAt: '2026-11-25T10:03:00Z',
    emailReceivedAt: null,
    emailRequestedAt: '2026-11-25T10:00:00Z',
    failureCode: null,
    id: 'a1',
    mode: 'TEST',
    safeMessage: 'Waiting.',
    startedAt: '2026-11-25T10:00:00Z',
    state: 'WAITING_FOR_EMAIL',
  }
  assert.ok(captureAuthAttemptSchema.safeParse(attempt).success)
  assert.ok(ACTIVE_AUTH_ATTEMPT_STATES.has('WAITING_FOR_EMAIL'))
  assert.equal(ACTIVE_AUTH_ATTEMPT_STATES.has('SUCCEEDED'), false)
  assert.match(emailAuthFailureMessage('unsupported_factor'), /person must sign in/)
  assert.match(emailAuthFailureMessage('something_new'), /something new/)
})

test('the SDK forwards Resend deliveries to the service route only', async () => {
  const calls: { url: string; init: RequestInit | undefined }[] = []
  const sdk = new ScreenshotStudioBackendSDK(
    'https://backend.test',
    'service',
    { display: 'web', kind: 'service', organizationId: '', requestId: 'req-1' },
    async (url, init) => {
      calls.push({ init, url: String(url) })
      return Response.json({ outcome: 'matched' })
    }
  )
  const result = await sdk.receiveCaptureAuthEmail({
    payload: '{"type":"email.received"}',
    svixId: 'msg_1',
    svixSignature: 'v1,abc',
    svixTimestamp: '1',
  })
  assert.equal(result.outcome, 'matched')
  assert.match(calls[0]!.url, /v1\/internal\/capture-auth\/resend$/)
  assert.equal(JSON.parse(String(calls[0]!.init?.body)).payload, '{"type":"email.received"}')
})

test('Phase 0-3 capture platform schemas enforce Go JSON parity and input bounds', () => {
  const conn = captureConnectionSchema.parse({
    ...connection,
    authStrategy: 'password_totp',
    environmentProfileId: 'env_1',
    hasAccessHeaders: true,
    hasBrowserbaseContext: true,
    kmsKeyId: 'arn:aws:kms:us-east-1:123456789012:key/1234abcd-12ab-34cd-56ef-1234567890ab',
    runtimeProvider: 'browserbase',
  })
  assert.equal(conn.hasBrowserbaseContext, true)

  const env = environmentProfileSchema.parse({
    allowEphemeralPreviews: true,
    createdAt: '2026-12-03T12:00:00Z',
    hasAccessHeaders: true,
    headerHostScopes: ['*.vercel.app'],
    id: 'env_1',
    name: 'Staging',
    previewHostPatterns: ['*.vercel.app'],
    privateRunnerId: null,
    runtimeProvider: 'browserbase',
    slug: 'staging',
    sourceAppId: null,
    updatedAt: '2026-12-03T12:00:00Z',
    wafBypassHeaderName: null,
  })
  assert.equal(env.runtimeProvider, 'browserbase')

  // Bounds aligned with Go validators.
  assert.equal(
    createEnvironmentProfileSchema.safeParse({
      name: 'Staging',
      previewHostPatterns: Array.from({ length: 11 }, (_, i) => `p${i}.example.com`),
      slug: 'staging',
    }).success,
    false
  )
  assert.equal(
    registerPrivateRunnerSchema.safeParse({
      allowedHosts: Array.from({ length: 21 }, (_, i) => `h${i}.internal`),
      name: 'vpc-runner',
    }).success,
    false
  )
  assert.equal(
    createFeatureFlagSourceSchema.safeParse({
      name: 'LD Prod',
      provider: 'launchdarkly',
      signingSecret: 'too-short',
    }).success,
    false
  )

  // Vault secrets accept only wired strategies; unwired kinds are rejected.
  assert.equal(
    upsertCaptureSecretSchema.safeParse({
      connectionId: 'conn_1',
      kind: 'password_totp',
      label: 'Staging Demo',
      password: 'pw',
      username: 'demo@example.com',
    }).success,
    true
  )
  assert.equal(
    upsertCaptureSecretSchema.safeParse({
      connectionId: 'conn_1',
      kind: 'onepassword_ref',
      label: 'Legacy',
    }).success,
    false
  )

  // Partial 2-step discovered login recipes parse cleanly (empty selectors allowed).
  const discovered = discoveredLoginRecipeSchema.parse({
    loginPath: '/signin',
    passwordSelector: '',
    submitSelector: 'button[type="submit"]',
    usernameSelector: 'input[type="email"]',
  })
  assert.equal(discovered.passwordSelector, '')

  // Quality report, private runner, vault secret, and feature flag source records parse Go shapes.
  assert.ok(
    captureSecretSchema.safeParse({
      connectionId: 'conn_1',
      createdAt: '2026-12-03T12:00:00Z',
      id: 'sec_1',
      kind: 'clerk_token',
      kmsKeyId: null,
      label: 'Clerk Demo',
      loginRecipe: null,
      revision: 2,
      revokedAt: null,
      rotatedAt: '2026-12-03T12:05:00Z',
      updatedAt: '2026-12-03T12:05:00Z',
    }).success
  )
  assert.ok(
    captureQualityReportSchema.safeParse({
      baselineDiffRatio: 0.14,
      baselineSurfaceCaptureId: 'cap_0',
      brokenImagesPass: true,
      captureAttemptId: 'att_1',
      createdAt: '2026-12-03T12:00:00Z',
      failureReasons: [],
      httpErrorCount: 0,
      id: 'qr_1',
      passed: true,
      phashHex: '0123456789abcdef',
      piiFindings: [],
      pixelBlankPass: true,
      vlmRubric: { cleanUnclippedLayout: true },
    }).success
  )
  assert.ok(
    privateRunnerSchema.safeParse({
      allowedCidrs: ['10.20.0.0/16'],
      allowedHosts: ['staging.internal'],
      createdAt: '2026-12-03T12:00:00Z',
      id: 'run_1',
      lastHeartbeatAt: '2026-12-03T12:01:00Z',
      name: 'vpc-us-east',
      revokedAt: null,
      status: 'ONLINE',
      taskQueue: 'platform-capture-private:org_1:run_1',
      version: '0.1.0',
    }).success
  )
  assert.ok(
    featureFlagSourceSchema.safeParse({
      createdAt: '2026-12-03T12:00:00Z',
      enabled: true,
      environment: 'production',
      flagTagFilter: ['marketing'],
      id: 'ff_1',
      name: 'LaunchDarkly Prod',
      provider: 'launchdarkly',
      sourceAppId: 'src_1',
      webhookPath: '/api/webhooks/feature-flags/ff_1',
    }).success
  )
})
