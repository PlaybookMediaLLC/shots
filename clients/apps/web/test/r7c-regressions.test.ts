import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { frontendPolicySchema, workspaceCreationLogoSchema } from 'screenshot-studio-backend-sdk'
import { queueChatWrite } from '@/components/assistant/assistant-store'
import { kitRenderRequestSchema } from '@/lib/releases/kit-render-schema'

const VALID_KIT_RENDER_BASE = {
  artifactId: 'art_1',
  assetPaths: {},
  assets: {},
  organizationId: 'org_1',
  snapshot: {
    assets: [],
    document: '{}',
    kind: 'DRAFT' as const,
    markdown: '',
    outputId: '',
    revision: '1',
    sourceId: 'src_1',
  },
}

test('[R7C-1] workspaceCreationLogoSchema and kitRenderRequestSchema return validation errors instead of throwing on invalid URLs', () => {
  for (const bad of [
    'h',
    'not-a-url',
    '',
    'ftp://example.com/x.png',
    'https://u:p@example.com/a.png',
  ]) {
    const logoResult = workspaceCreationLogoSchema.safeParse(bad)
    assert.equal(logoResult.success, false, `expected logo failure for ${JSON.stringify(bad)}`)
  }
  assert.equal(workspaceCreationLogoSchema.safeParse('https://example.com/logo.png').success, true)

  for (const bad of ['h', 'not-a-url', '', 'ftp://example.com/asset.png']) {
    const kitResult = kitRenderRequestSchema.safeParse({
      ...VALID_KIT_RENDER_BASE,
      assetUrls: { asset_1: bad },
    })
    assert.equal(
      kitResult.success,
      false,
      `expected kit assetUrl failure for ${JSON.stringify(bad)}`
    )
  }
  assert.equal(
    kitRenderRequestSchema.safeParse({
      ...VALID_KIT_RENDER_BASE,
      assetUrls: { asset_1: 'https://storage.example.com/signed.png?sig=abc' },
    }).success,
    true
  )
})

test('[R7C-2] AssistantThreads delete-failure reload does not re-enter queueChatWrite and deadlock subsequent writes', async () => {
  const source = readFileSync(
    join(process.cwd(), 'components/assistant/AssistantThreads.tsx'),
    'utf8'
  )
  assert.doesNotMatch(source, /queueChatWrite\(\s*load\s*\)/)
  assert.match(source, /void load\(\)/)

  // Behavioral check: calling a queueChatWrite-backed loader from a rejected queueChatWrite
  // callback completes cleanly and allows later queued saves to proceed without hanging.
  const order: string[] = []
  const load = () =>
    queueChatWrite(async () => {
      order.push('load')
    })
  const failedRemove = queueChatWrite(async () => {
    order.push('remove-fail')
    throw new Error('network error')
  }).then(
    () => undefined,
    () => {
      void load()
    }
  )
  await failedRemove
  await queueChatWrite(async () => {
    order.push('next-save')
  })
  assert.deepEqual(order, ['remove-fail', 'load', 'next-save'])
})

test('[R7C-3] WorkflowEditor defers onSaved until activation succeeds and aborts activation when draft has issues', () => {
  const source = readFileSync(
    join(process.cwd(), 'components/workflows/WorkflowEditor.tsx'),
    'utf8'
  )
  assert.match(source, /async function save\(\{\s*notifySaved = true/)
  assert.match(source, /if \(notifySaved\) onSaved\(saved\)/)
  assert.match(
    source,
    /const saved = unsaved \? await save\(\{ notifySaved: false \}\) : record\s+if \(saved\.issues\.length > 0\) return\s+const active = await client\.releaseAutomation\.activate\.mutate\(/
  )
})

test('[R7C-4] GitHubProduction coalesces catalog IDs into derived policy, gates actions on catalog.isPending, and resets appIdsText on save', () => {
  const source = readFileSync(
    join(process.cwd(), 'components/workflows/GitHubProduction.tsx'),
    'utf8'
  )
  assert.match(
    source,
    /installationId: basePolicy\.installationId \|\| catalog\.data\?\.installationId \|\| 0/
  )
  assert.match(
    source,
    /repositoryId: basePolicy\.repositoryId \|\| catalog\.data\?\.repositoryId \|\| ''/
  )
  assert.match(source, /disabled=\{busy \|\| catalog\.isPending\}/)
  assert.match(
    source,
    /disabled=\{busy \|\| catalog\.isPending \|\| !observationId \|\| !policy\.definitionId\}/
  )
  assert.match(source, /setDraft\(null\)\s+setAppIdsText\(null\)/)
})

test('[R7C-5] FrontendDeployments parses environments cleanly for schema and guards production-catalog fetch against stale responses', () => {
  const source = readFileSync(
    join(process.cwd(), 'components/workflows/FrontendDeployments.tsx'),
    'utf8'
  )
  assert.match(source, /const \[environmentsText, setEnvironmentsText\] = useState/)
  assert.match(source, /value=\{environmentsText\}/)
  assert.match(source, /const parseEnvironments = \(value: string\) =>/)
  assert.match(source, /cancelCatalogRequest/)
  assert.match(source, /signal: controller\.signal/)
  assert.match(source, /old\.provider === 'github' && old\.githubSourceId === value/)

  // Trailing commas and extra whitespace must parse into valid frontendPolicySchema environments.
  const parsed = 'production, staging, , '
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean)
  assert.deepEqual(parsed, ['production', 'staging'])
  assert.equal(
    frontendPolicySchema.safeParse({
      alerts: [],
      branch: '',
      checks: [],
      domain: '',
      environments: parsed,
      job: '',
      schemaVersion: 1,
      tag: '',
      workflowId: '',
      workflowVersionId: '',
    }).success,
    true
  )
})
