import { randomInt } from 'node:crypto'
import { z } from 'zod'
import { createWorkspace, db, expect, test, trpcMutation, trpcQuery } from './framework'

test.use({ workspaceOptions: { plan: 'pro' } })

const environmentListSchema = z.object({
  environments: z.array(
    z.object({
      id: z.string(),
      name: z.string(),
      runtimeProvider: z.string(),
      slug: z.string(),
    })
  ),
})

const secretsListSchema = z.object({
  secrets: z.array(
    z.object({
      id: z.string(),
      kind: z.string(),
      label: z.string(),
      revision: z.number(),
    })
  ),
})

const featureFlagListSchema = z.object({
  sources: z.array(
    z.object({
      id: z.string(),
      name: z.string(),
      provider: z.string(),
      webhookPath: z.string(),
    })
  ),
})

const privateRunnerListSchema = z.object({
  runners: z.array(
    z.object({
      id: z.string(),
      name: z.string(),
      status: z.string(),
    })
  ),
})

test('admin configures environments, URL probe, connection edit, write-only AWS KMS vault, feature flags, and product surface globs with strict tenant isolation', async ({
  app,
  browser,
  identity,
  page,
  workspace,
}) => {
  await app.open('/workflows/connections')
  await expect(
    page.getByRole('heading', { name: 'Environments & browser runtimes', exact: true })
  ).toBeVisible()

  // 1. Auto-probe detects RFC 1918 private network and recommends Private VPC Runner + Docker command.
  await page.getByLabel('Auto-probe staging or app URL').fill('http://10.20.30.40/dashboard')
  await page.getByRole('button', { name: 'Auto-detect settings', exact: true }).click()
  await expect(page.getByText(/private_network/i)).toBeVisible()
  await expect(page.getByText(/Recommended: Private VPC Runner/i)).toBeVisible()
  await expect(page.getByText(/shots-runner:latest/)).toBeVisible()

  // 2. Create a Browserbase staging environment profile with ephemeral PR preview host patterns.
  const envForm = page
    .locator('form')
    .filter({ has: page.getByRole('heading', { name: 'Add an environment profile', exact: true }) })
  await envForm.getByRole('textbox', { name: /^Name\b/ }).fill('Staging Browserbase')
  await envForm.getByRole('textbox', { name: /^Environment slug\b/ }).fill('staging')
  await envForm.getByRole('combobox', { name: /^Browser runtime\b/ }).click()
  await page.getByRole('option', { name: /Browserbase/i }).click()
  await envForm
    .getByRole('textbox', { name: /^Preview host patterns\b/ })
    .fill('*.acme-staging.vercel.app')
  await envForm.getByRole('button', { name: 'Create environment profile', exact: true }).click()

  await expect(
    page.getByRole('heading', { name: 'Staging Browserbase', exact: true })
  ).toBeVisible()
  await expect(page.getByText('Preview hosts: *.acme-staging.vercel.app')).toBeVisible()

  const envList = environmentListSchema.parse(
    (await trpcQuery(page, 'capture.listEnvironments')).body
  )
  expect(envList.environments).toHaveLength(1)
  const envProfileId = envList.environments[0]?.id ?? ''
  expect(envProfileId).not.toBe('')

  // 3. Private VPC runner rejects cloud metadata CIDR 169.254.169.254/32 (400), accepts valid VPC CIDR.
  const badRunner = await trpcMutation(page, 'capture.registerPrivateRunner', {
    allowedCidrs: ['169.254.169.254/32'],
    allowedHosts: ['staging.internal.acme'],
    name: 'bad-imds',
  })
  expect(badRunner.status).toBe(400)

  const runnersToggle = page.getByRole('button', { name: /Private VPC runners/i })
  if ((await runnersToggle.getAttribute('aria-expanded')) !== 'true') {
    await runnersToggle.click()
  }
  const runnerForm = page
    .locator('form')
    .filter({ has: page.getByRole('button', { name: 'Register private VPC runner', exact: true }) })
  await runnerForm.getByRole('textbox', { name: /^Runner name\b/ }).fill('vpc-us-east-staging')
  await runnerForm.getByRole('textbox', { name: /^Allowed hosts\b/ }).fill('staging.internal.acme')
  await runnerForm.getByRole('textbox', { name: /^Allowed CIDRs\b/ }).fill('10.20.0.0/16')
  await runnerForm.getByRole('button', { name: 'Register private VPC runner', exact: true }).click()
  await expect(
    page.getByText(/One-time runner token created for vpc-us-east-staging/)
  ).toBeVisible()

  const runners = privateRunnerListSchema.parse(
    (await trpcQuery(page, 'capture.listPrivateRunners')).body
  )
  expect(runners.runners).toHaveLength(1)
  const runnerId = runners.runners[0]?.id ?? ''

  // 4. Create a staging connection bound to the Browserbase profile, reload, edit it in place,
  // and store a write-only password_totp credential in the AWS KMS vault.
  const createdConn = await trpcMutation(page, 'capture.createConnection', {
    environment: 'staging',
    environmentProfileId: envProfileId,
    expectedAccount: 'demo@staging.example.com',
    hosts: ['staging.example.com'],
    identitySelector: '[data-testid=account]',
    loginHosts: [],
    name: 'Staging Dashboard',
    origin: 'https://staging.example.com',
    protectedPath: '/dashboard',
    runtimeProvider: 'browserbase',
  })
  expect(createdConn.status, JSON.stringify(createdConn.body)).toBe(200)
  const connId = z.object({ connection: z.object({ id: z.string() }) }).parse(createdConn.body)
    .connection.id

  await app.reload()
  await expect(page.getByRole('heading', { name: 'Staging Dashboard', exact: true })).toBeVisible()

  // Edit connection in place and rotate approved hosts (verifying generation bump).
  await page.getByRole('button', { name: 'Edit', exact: true }).first().click()
  const editForm = page
    .locator('form')
    .filter({ has: page.getByRole('button', { name: 'Save changes', exact: true }) })
  await editForm
    .getByRole('textbox', { name: /^Connection name\b/ })
    .fill('Staging Dashboard Updated')
  await editForm
    .getByRole('textbox', { name: /^Approved hosts\b/ })
    .fill('staging.example.com, api.staging.example.com')
  await editForm.getByRole('button', { name: 'Save changes', exact: true }).click()
  await expect(
    page.getByRole('heading', { name: 'Staging Dashboard Updated', exact: true })
  ).toBeVisible()

  const connRow = await db.query<{ generation: number; name: string }>(
    `SELECT generation, name FROM platform_app_connection WHERE id=$1 AND "organizationId"=$2`,
    [connId, workspace.id]
  )
  expect(connRow.rows[0]).toMatchObject({ generation: 2, name: 'Staging Dashboard Updated' })

  // Store a write-only password_totp secret in the AWS KMS vault; plaintext must never be echoed.
  const secretValue = 'staging-e2e-write-only-pass-987654!'
  await page.getByRole('button', { name: /AWS KMS Credential Vault/i }).click()
  const vaultForm = page
    .locator('form')
    .filter({ has: page.getByRole('button', { name: 'Store in AWS KMS vault', exact: true }) })
  await vaultForm
    .getByRole('textbox', { name: /^Test account username \/ email\b/ })
    .fill('demo@staging.example.com')
  const vaultPasswordField = vaultForm.getByLabel(/^Password\s*Write-only/)
  await vaultPasswordField.fill(secretValue)
  await vaultForm.getByRole('button', { name: 'Store in AWS KMS vault', exact: true }).click()
  await expect(page.getByText('Staging demo account')).toBeVisible()
  await expect(page.getByText('Rev 1')).toBeVisible()
  // Input must be wiped immediately after save, and listSecrets API must never expose plaintext.
  await expect(vaultPasswordField).toHaveValue('')
  const rawSecrets = await trpcQuery(page, 'capture.listSecrets', { id: connId })
  expect(JSON.stringify(rawSecrets.body)).not.toContain(secretValue)
  const parsedSecrets = secretsListSchema.parse(rawSecrets.body)
  expect(parsedSecrets.secrets).toHaveLength(1)

  // 5. Connect a LaunchDarkly feature-flag rollout trigger; signing secret must never be returned.
  const ffSecret = 'ld_e2e_signing_secret_0123456789abcdef'
  const ffForm = page
    .locator('form')
    .filter({ has: page.getByRole('heading', { name: 'Connect LaunchDarkly or PostHog' }) })
  await ffForm.getByRole('textbox', { name: /^Name\b/ }).fill('Production LaunchDarkly')
  await ffForm.getByLabel(/^Webhook signing secret/).fill(ffSecret)
  await ffForm.getByRole('textbox', { name: /^Flag tag filter/ }).fill('launch, marketing')
  await ffForm.getByRole('button', { name: 'Add feature-flag source', exact: true }).click()
  await expect(
    page.getByRole('heading', { name: 'Production LaunchDarkly', exact: true })
  ).toBeVisible()
  const rawFlags = await trpcQuery(page, 'capture.listFeatureFlagSources')
  expect(JSON.stringify(rawFlags.body)).not.toContain(ffSecret)
  const parsedFlags = featureFlagListSchema.parse(rawFlags.body)
  expect(parsedFlags.sources).toHaveLength(1)
  const flagSourceId = parsedFlags.sources[0]?.id ?? ''

  // 6. Product Surface CRUD with environment + codePathGlobs on /settings/product-pages.
  await app.open('/settings/product-pages')
  const surfaceForm = page
    .locator('form')
    .filter({ has: page.getByRole('button', { name: 'Add page', exact: true }) })
  await surfaceForm.getByLabel(/^Name\b/).fill('Billing Overview')
  await surfaceForm.getByLabel(/^URL\b/).fill('https://staging.example.com/billing')
  await surfaceForm.getByRole('combobox', { name: /^Environment\b/ }).click()
  await page.getByRole('option', { name: 'Staging', exact: true }).click()
  await surfaceForm
    .getByLabel(/^Code path globs\b/)
    .fill('apps/web/app/billing/**, packages/billing/**')
  await surfaceForm.getByRole('button', { name: 'Add page', exact: true }).click()
  await expect(page.getByText('Billing Overview')).toBeVisible()
  await expect(page.getByText('apps/web/app/billing/**')).toBeVisible()
  await app.reload()
  await expect(page.getByText('apps/web/app/billing/**')).toBeVisible()

  const surfaceRows = await db.query<{ codePathGlobs: string[]; environment: string }>(
    `SELECT "codePathGlobs", environment FROM product_surface WHERE "organizationId"=$1 AND name='Billing Overview'`,
    [workspace.id]
  )
  expect(surfaceRows.rows[0]).toEqual({
    codePathGlobs: ['apps/web/app/billing/**', 'packages/billing/**'],
    environment: 'staging',
  })

  // 7. Cross-tenant isolation: another workspace sees nothing and gets 404 on every mutation.
  const otherContext = await browser.newContext({
    extraHTTPHeaders: {
      'x-forwarded-for': `10.${randomInt(256)}.${randomInt(256)}.${randomInt(1, 255)}`,
    },
  })
  try {
    const otherPage = await otherContext.newPage()
    await createWorkspace(
      {
        ...identity,
        email: `other-${identity.email}`,
        workspaceName: `Other ${identity.workspaceName}`,
      },
      otherPage
    )

    const otherEnvs = environmentListSchema.parse(
      (await trpcQuery(otherPage, 'capture.listEnvironments')).body
    )
    expect(otherEnvs.environments).toHaveLength(0)

    const otherRunners = privateRunnerListSchema.parse(
      (await trpcQuery(otherPage, 'capture.listPrivateRunners')).body
    )
    expect(otherRunners.runners).toHaveLength(0)

    const otherFlags = featureFlagListSchema.parse(
      (await trpcQuery(otherPage, 'capture.listFeatureFlagSources')).body
    )
    expect(otherFlags.sources).toHaveLength(0)

    expect(
      (await trpcMutation(otherPage, 'capture.deleteEnvironment', { id: envProfileId })).status
    ).toBe(404)
    expect(
      (await trpcMutation(otherPage, 'capture.revokePrivateRunner', { id: runnerId })).status
    ).toBe(404)
    expect(
      (await trpcMutation(otherPage, 'capture.updateConnection', { id: connId, name: 'Hijack' }))
        .status
    ).toBe(404)
    expect((await trpcQuery(otherPage, 'capture.listSecrets', { id: connId })).status).toBe(404)
    expect(
      (await trpcMutation(otherPage, 'capture.deleteFeatureFlagSource', { id: flagSourceId }))
        .status
    ).toBe(404)
  } finally {
    await otherContext.close()
  }
})
