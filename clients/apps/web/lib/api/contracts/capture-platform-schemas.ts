import { z } from 'zod'
import { productEnvironments } from '@/lib/tenant/schemas'

const idSchema = z.string().min(1).max(64)
const hostSchema = z.string().min(1).max(253)
const pathSchema = z.string().trim().min(1).max(256)
const selectorSchema = z.string().trim().min(1).max(200)

/** Where a connected app runs; deployment captures match on it. */
export const captureEnvironmentSchema = z.enum(productEnvironments)

/** Browser runtime provider executing captures for an environment or connection. */
export const captureRuntimeProviderSchema = z.enum(['cloudflare', 'browserbase', 'private_runner'])

/** One execution with the resolved browser runtime and safe failure details. */
export const captureAttemptSchema = z.object({
  attemptNumber: z.number().int().positive(),
  provider: captureRuntimeProviderSchema.or(z.literal('unknown')),
  status: z.enum(['QUEUED', 'RUNNING', 'SUCCEEDED', 'FAILED', 'CANCELLED']),
  failureStage: z.string().nullable(),
  failureCode: z.string().nullable(),
  cacheHit: z.boolean(),
})

/** Automated authentication strategy configured on a connection. */
export const captureAuthStrategySchema = z.enum([
  'live_view',
  'bootstrap_hmac',
  'password_totp',
  'email_otp',
  'clerk_token',
  'supabase_admin',
  'browserbase_context',
])

/** Origin-scoped HTTP access header (write-only; stripped on cross-origin redirects). */
export const captureAccessHeaderSchema = z.object({
  name: z.string().trim().min(2).max(64),
  value: z.string().min(1).max(2048),
  targetHosts: z.array(hostSchema).min(1).max(10),
})

/** Reusable staging, production, or ephemeral PR preview environment profile. */
export const environmentProfileSchema = z.object({
  id: idSchema,
  sourceAppId: z.string().nullable().optional(),
  slug: z.string().min(1).max(48),
  name: z.string().min(1).max(120),
  runtimeProvider: captureRuntimeProviderSchema,
  allowEphemeralPreviews: z.boolean(),
  previewHostPatterns: z.array(z.string()),
  headerHostScopes: z.array(z.string()),
  hasAccessHeaders: z.boolean(),
  wafBypassHeaderName: z.string().nullable().optional(),
  privateRunnerId: z.string().nullable().optional(),
  createdAt: z.string(),
  updatedAt: z.string(),
})

/** Input for creating a reusable staging/production/preview environment profile. */
export const createEnvironmentProfileSchema = z.object({
  sourceAppId: idSchema.optional(),
  slug: z
    .string()
    .trim()
    .min(1)
    .max(48)
    .regex(/^[a-z0-9]([a-z0-9-]{0,46}[a-z0-9])?$/, 'Use lowercase letters, numbers, and hyphens.'),
  name: z.string().trim().min(1).max(120),
  runtimeProvider: captureRuntimeProviderSchema.optional(),
  allowEphemeralPreviews: z.boolean().optional(),
  previewHostPatterns: z.array(hostSchema).max(10).optional(),
  accessHeaders: z.array(captureAccessHeaderSchema).max(10).optional(),
  wafBypassHeaderName: z.string().trim().max(64).optional(),
  privateRunnerId: idSchema.optional(),
})

/** Input for updating an existing environment profile in place. */
export const updateEnvironmentProfileSchema = z.object({
  name: z.string().trim().min(1).max(120).optional(),
  runtimeProvider: captureRuntimeProviderSchema.optional(),
  allowEphemeralPreviews: z.boolean().optional(),
  previewHostPatterns: z.array(hostSchema).max(10).optional(),
  accessHeaders: z.array(captureAccessHeaderSchema).max(10).optional(),
  clearAccessHeaders: z.boolean().optional(),
  wafBypassHeaderName: z.string().trim().max(64).optional(),
  privateRunnerId: z.string().trim().max(64).optional(),
})

/** Mutable settings update for an existing connection (origin & expectedAccount stay immutable). */
export const updateCaptureConnectionSchema = z.object({
  name: z.string().trim().min(1).max(160).optional(),
  hosts: z.array(hostSchema).min(1).max(10).optional(),
  loginHosts: z.array(hostSchema).max(10).optional(),
  protectedPath: pathSchema.optional(),
  identitySelector: z.union([z.literal(''), selectorSchema]).optional(),
  bootstrapUrl: z.string().trim().max(2048).optional(),
  bootstrapSecret: z.string().trim().max(512).optional(),
  clearBootstrap: z.boolean().optional(),
  environmentProfileId: z.string().trim().max(64).optional(),
  runtimeProvider: captureRuntimeProviderSchema.optional(),
  authStrategy: captureAuthStrategySchema.optional(),
  kmsKeyId: z.string().trim().max(256).optional(),
  accessHeaders: z.array(captureAccessHeaderSchema).max(10).optional(),
  clearAccessHeaders: z.boolean().optional(),
})

/** Deterministic cosmetic polish rule applied right before screenshot capture. */
export const captureHygieneRuleSchema = z.object({
  selector: selectorSchema,
  replaceText: z.string().max(160).optional(),
  hide: z.boolean().optional(),
})

/** Deterministic Zero-LLM CSS selector recipe for automated password/TOTP login. */
export const vaultLoginRecipeSchema = z.object({
  loginPath: pathSchema,
  usernameSelector: selectorSchema,
  passwordSelector: selectorSchema,
  submitSelector: selectorSchema,
  continueSelector: selectorSchema.optional(),
  totpSelector: selectorSchema.optional(),
  totpSubmit: selectorSchema.optional(),
  submitPaths: z.array(pathSchema).max(10).optional(),
})

/** Auto-discovered login form selectors (fields may be empty on 2-step login pages). */
export const discoveredLoginRecipeSchema = z.object({
  loginPath: z.string().max(256),
  usernameSelector: z.string().max(200),
  passwordSelector: z.string().max(200),
  submitSelector: z.string().max(200),
  continueSelector: z.string().max(200).optional(),
  totpSelector: z.string().max(200).optional(),
  totpSubmit: z.string().max(200).optional(),
  submitPaths: z.array(pathSchema).max(10).optional(),
})

/** Supported write-only AWS KMS credential vault entry types. */
export const captureSecretKindSchema = z.enum(['password_totp', 'clerk_token', 'supabase_admin'])

/** Write-only AWS KMS credential vault metadata (never includes raw secrets or ciphertexts). */
export const captureSecretSchema = z.object({
  id: idSchema,
  connectionId: idSchema,
  kind: captureSecretKindSchema,
  label: z.string(),
  kmsKeyId: z.string().nullable().optional(),
  loginRecipe: vaultLoginRecipeSchema.nullable().optional(),
  revision: z.number().int(),
  rotatedAt: z.string().nullable().optional(),
  revokedAt: z.string().nullable().optional(),
  createdAt: z.string(),
  updatedAt: z.string(),
})

/** Write-only input for storing or rotating an AWS KMS envelope-encrypted test credential. */
export const upsertCaptureSecretSchema = z.object({
  connectionId: idSchema,
  kind: captureSecretKindSchema,
  label: z.string().trim().min(1).max(120),
  kmsKeyId: z.string().trim().max(256).optional(),
  loginRecipe: vaultLoginRecipeSchema.optional(),
  username: z.string().max(320).optional(),
  password: z.string().max(512).optional(),
  totpUri: z.string().max(1024).optional(),
  clerkSecretKey: z.string().max(512).optional(),
  clerkUserId: z.string().max(128).optional(),
  supabaseUrl: z.string().max(2048).optional(),
  supabaseServiceRoleKey: z.string().max(1024).optional(),
  supabaseEmail: z.string().max(320).optional(),
})

/** Input for revoking one stored vault credential on a connection. */
export const revokeCaptureSecretSchema = z.object({
  connectionId: idSchema,
  secretId: idSchema,
})

/** Stage-1 deterministic pixel/DOM/dHash/PII report and Stage-2 VLM rubric for one attempt. */
export const captureQualityReportSchema = z.object({
  id: idSchema,
  captureAttemptId: idSchema,
  pixelBlankPass: z.boolean(),
  brokenImagesPass: z.boolean(),
  httpErrorCount: z.number().int(),
  phashHex: z.string(),
  baselineDiffRatio: z.number().nullable().optional(),
  baselineSurfaceCaptureId: z.string().nullable().optional(),
  vlmRubric: z.record(z.string(), z.unknown()).nullable().optional(),
  piiFindings: z.array(z.string()),
  passed: z.boolean(),
  failureReasons: z.array(z.string()),
  createdAt: z.string(),
})

/** Customer-hosted outbound-only VPC shots-runner node metadata. */
export const privateRunnerSchema = z.object({
  id: idSchema,
  name: z.string(),
  taskQueue: z.string(),
  allowedHosts: z.array(z.string()),
  allowedCidrs: z.array(z.string()),
  status: z.enum(['ONLINE', 'OFFLINE', 'REVOKED']),
  version: z.string().nullable().optional(),
  lastHeartbeatAt: z.string().nullable().optional(),
  revokedAt: z.string().nullable().optional(),
  createdAt: z.string(),
})

/** Input for registering a private VPC shots-runner node. */
export const registerPrivateRunnerSchema = z.object({
  name: z.string().trim().min(1).max(120),
  allowedHosts: z.array(hostSchema).min(1).max(20),
  allowedCidrs: z.array(z.string().trim().min(1).max(64)).max(20).optional(),
})

/** Result of registering a private VPC runner (one-time bearer token shown only once). */
export const registerPrivateRunnerResultSchema = z.object({
  runner: privateRunnerSchema,
  token: z.string().min(1),
})

/** LaunchDarkly or PostHog feature-flag rollout intake source. */
export const featureFlagSourceSchema = z.object({
  id: idSchema,
  sourceAppId: z.string().nullable().optional(),
  provider: z.enum(['launchdarkly', 'posthog']),
  name: z.string(),
  environment: captureEnvironmentSchema,
  flagTagFilter: z.array(z.string()),
  enabled: z.boolean(),
  webhookPath: z.string(),
  createdAt: z.string(),
})

/** Input for creating a LaunchDarkly or PostHog feature-flag rollout webhook source. */
export const createFeatureFlagSourceSchema = z.object({
  sourceAppId: idSchema.optional(),
  provider: z.enum(['launchdarkly', 'posthog']),
  name: z.string().trim().min(1).max(120),
  environment: captureEnvironmentSchema.optional(),
  signingSecret: z.string().trim().min(16).max(512),
  flagTagFilter: z.array(z.string().trim().min(1).max(64)).max(20).optional(),
})

/** Input for requesting a capture job via public REST API. */
export const requestCaptureJobInputSchema = z.object({
  recipeId: idSchema,
  test: z.boolean().optional(),
})

/** Input for safely probing a staging or production URL during onboarding. */
export const probeCaptureUrlInputSchema = z.object({
  url: z.string().trim().min(1).max(2048),
})

/** Detected protection, recommended runtime, and bypass setup snippet for a probed URL. */
export const captureProbeResultSchema = z.object({
  url: z.string(),
  reachable: z.boolean(),
  statusCode: z.number().int(),
  detectedProtection: z.enum([
    'none',
    'vercel_protection',
    'cloudflare_access',
    'waf_challenge',
    'private_network',
    'unreachable',
  ]),
  recommendedRuntime: captureRuntimeProviderSchema,
  recommendedHeaderType: z.string().optional(),
  recommendedHeaderName: z.string().optional(),
  summary: z.string(),
  setupSnippet: z.string().optional(),
})

/** Batch selection of discovered app routes to convert into ProductSurfaces + DRAFT recipes. */
export const batchDiscoveredRoutesSchema = z.object({
  connectionId: idSchema,
  routes: z
    .array(
      z.object({
        path: pathSchema,
        label: z.string().trim().max(80),
      })
    )
    .min(1)
    .max(20),
})

/** Result of batch-converting discovered routes into ProductSurfaces and DRAFT recipes. */
export const batchDiscoveredSurfacesResultSchema = z.object({
  surfaceIds: z.array(idSchema),
  recipeIds: z.array(idSchema),
})

/** Result of queuing a branded MP4 launch clip workflow from verified capture frames. */
export const motionClipRequestResultSchema = z.object({
  jobId: idSchema,
  workflowId: z.string().min(1),
  assetId: idSchema,
  status: z.string().min(1),
})

/** Product surface record exposed over the Public REST API and MCP tools. */
export const productSurfaceRecordSchema = z.object({
  id: idSchema,
  organizationId: idSchema,
  name: z.string(),
  slug: z.string(),
  url: z.string(),
  environment: captureEnvironmentSchema,
  environmentProfileId: z.string().nullable().optional(),
  description: z.string().nullable(),
  featureTags: z.array(z.string()),
  codePathGlobs: z.array(z.string()).optional(),
  screenshotAssetIds: z.array(z.string()),
  lastCapturedAt: z.string().nullable(),
  lastCaptureFailureCode: z.string().nullable(),
  createdAt: z.string(),
  updatedAt: z.string(),
})

/** Onboarding URL protection/runtime probe result. */
export type CaptureProbeResult = z.infer<typeof captureProbeResultSchema>
/** Batch discovered-route surface/recipe creation result. */
export type BatchDiscoveredSurfacesResult = z.infer<typeof batchDiscoveredSurfacesResultSchema>
/** Branded MP4 launch clip workflow trigger result. */
export type MotionClipRequestResult = z.infer<typeof motionClipRequestResultSchema>
/** Public REST / MCP product surface representation. */
export type ProductSurfaceRecord = z.infer<typeof productSurfaceRecordSchema>

/** Browser runtime provider type. */
export type CaptureRuntimeProvider = z.infer<typeof captureRuntimeProviderSchema>
/** Automated authentication strategy type. */
export type CaptureAuthStrategy = z.infer<typeof captureAuthStrategySchema>
/** Origin-scoped write-only access header input. */
export type CaptureAccessHeader = z.infer<typeof captureAccessHeaderSchema>
/** Reusable staging/production/preview environment profile. */
export type EnvironmentProfile = z.infer<typeof environmentProfileSchema>
/** Input for creating an environment profile. */
export type CreateEnvironmentProfileInput = z.infer<typeof createEnvironmentProfileSchema>
/** Input for updating an environment profile. */
export type UpdateEnvironmentProfileInput = z.infer<typeof updateEnvironmentProfileSchema>
/** Mutable settings update for an existing connection. */
export type UpdateCaptureConnectionInput = z.infer<typeof updateCaptureConnectionSchema>
/** Deterministic Zero-LLM CSS selector recipe for automated login. */
export type VaultLoginRecipe = z.infer<typeof vaultLoginRecipeSchema>
/** Write-only AWS KMS credential vault entry metadata. */
export type CaptureSecret = z.infer<typeof captureSecretSchema>
/** Input for storing or rotating a vault credential. */
export type UpsertCaptureSecretInput = z.infer<typeof upsertCaptureSecretSchema>
/** Stage-1 and Stage-2 capture quality verification report. */
export type CaptureQualityReport = z.infer<typeof captureQualityReportSchema>
/** Registered private VPC shots-runner node metadata. */
export type PrivateRunner = z.infer<typeof privateRunnerSchema>
/** Input for registering a private VPC runner. */
export type RegisterPrivateRunnerInput = z.infer<typeof registerPrivateRunnerSchema>
/** Result of registering a private VPC runner. */
export type RegisterPrivateRunnerResult = z.infer<typeof registerPrivateRunnerResultSchema>
/** LaunchDarkly or PostHog feature-flag rollout intake source. */
export type FeatureFlagSource = z.infer<typeof featureFlagSourceSchema>
/** Input for creating a feature-flag rollout webhook source. */
export type CreateFeatureFlagSourceInput = z.infer<typeof createFeatureFlagSourceSchema>
