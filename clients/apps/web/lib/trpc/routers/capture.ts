import 'server-only'

import { TRPCError } from '@trpc/server'
import { z } from 'zod'
import { BackendSDKError } from 'screenshot-studio-backend-sdk'
import {
  autoCaptureResultSchema,
  batchDiscoveredRoutesSchema,
  batchDiscoveredSurfacesResultSchema,
  captureAuthAttemptSchema,
  captureConnectFinishSchema,
  captureConnectionCreateSchema,
  captureConnectionSchema,
  captureConnectStartSchema,
  captureEmailAuthSchema,
  captureIdentitySchema,
  captureJobSchema,
  captureOverviewSchema,
  captureProbeResultSchema,
  captureQualityReportSchema,
  captureRecipeInputSchema,
  captureRecipeSchema,
  captureSecretSchema,
  createEnvironmentProfileSchema,
  createFeatureFlagSourceSchema,
  discoveredLoginRecipeSchema,
  enableCaptureEmailAuthSchema,
  environmentProfileSchema,
  featureFlagSourceSchema,
  motionClipRequestResultSchema,
  privateRunnerSchema,
  probeCaptureUrlInputSchema,
  proposeCaptureRecipeInputSchema,
  proposedCaptureRecipeSchema,
  registerPrivateRunnerResultSchema,
  registerPrivateRunnerSchema,
  revokeCaptureSecretSchema,
  saveCaptureEmailAuthRecipeSchema,
  updateCaptureConnectionSchema,
  updateEnvironmentProfileSchema,
  upsertCaptureSecretSchema,
} from '@/lib/api/contracts/capture'
import { backendSDK } from '@/lib/backend/sdk'
import { router } from '../init'
import { organizationProcedure } from '../procedures'

/** The backend's 409s speak of a publishing resource; say what the person can do instead. */
async function explainConflict<T>(request: Promise<T>, message: string): Promise<T> {
  try {
    return await request
  } catch (error) {
    if (error instanceof BackendSDKError && error.status === 409) {
      throw new TRPCError({ cause: error, code: 'CONFLICT', message })
    }
    throw error
  }
}

/** Members read; only an owner or admin session manages capture, and Go checks again. */
export const captureRouter = router({
  overview: organizationProcedure('workspace:read')
    .output(captureOverviewSchema)
    .query(({ ctx }) => backendSDK(ctx.access).captureOverview()),
  createConnection: organizationProcedure('workspace:update')
    .input(captureConnectionCreateSchema)
    .output(z.object({ connection: captureConnectionSchema }))
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).createCaptureConnection(input),
        'A connection with this name already exists. Choose another name.'
      )
    ),
  updateConnection: organizationProcedure('workspace:update')
    .input(updateCaptureConnectionSchema.extend({ id: captureIdentitySchema.shape.id }))
    .output(z.object({ connection: captureConnectionSchema }))
    .mutation(({ ctx, input: { id, ...patch } }) =>
      explainConflict(
        backendSDK(ctx.access).updateCaptureConnection(id, patch),
        'Another connection already uses that name, or this connection was revoked.'
      )
    ),
  /**
   * Returns the Live View link, a bearer credential: nothing here may log or
   * store it. The tRPC route answers every procedure with no-store.
   */
  connect: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(captureConnectStartSchema)
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).startCaptureConnect(input.id),
        'This connection was revoked. Create a new one to sign in again.'
      )
    ),
  /** Issues a new private viewer link for the same person's open sign-in. */
  refreshConnect: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(captureConnectStartSchema)
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).refreshCaptureConnect(input.id),
        'This sign-in is no longer open. Reconnect to start a new sign-in window.'
      )
    ),
  finishConnect: organizationProcedure('workspace:update')
    .input(captureConnectFinishSchema)
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).finishCaptureConnect(input.id, input.intentId),
        'This sign-in expired or was replaced. Start the sign-in again.'
      )
    ),
  /** Refreshes the connection's session via its configured signed bootstrap endpoint. */
  bootstrapConnection: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(z.object({ connection: captureConnectionSchema }))
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).bootstrapCaptureConnection(input.id),
        'This connection was revoked and cannot bootstrap a new session.'
      )
    ),
  revokeConnection: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .mutation(({ ctx, input }) => backendSDK(ctx.access).revokeCaptureConnection(input.id)),
  listEnvironments: organizationProcedure('workspace:read')
    .output(z.object({ environments: z.array(environmentProfileSchema) }))
    .query(({ ctx }) => backendSDK(ctx.access).listEnvironmentProfiles()),
  createEnvironment: organizationProcedure('workspace:update')
    .input(createEnvironmentProfileSchema)
    .output(z.object({ environment: environmentProfileSchema }))
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).createEnvironmentProfile(input),
        'An environment profile with this slug already exists.'
      )
    ),
  updateEnvironment: organizationProcedure('workspace:update')
    .input(updateEnvironmentProfileSchema.extend({ id: captureIdentitySchema.shape.id }))
    .output(z.object({ environment: environmentProfileSchema }))
    .mutation(({ ctx, input: { id, ...patch } }) =>
      backendSDK(ctx.access).updateEnvironmentProfile(id, patch)
    ),
  deleteEnvironment: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .mutation(({ ctx, input }) => backendSDK(ctx.access).deleteEnvironmentProfile(input.id)),
  listSecrets: organizationProcedure('workspace:read')
    .input(captureIdentitySchema)
    .output(z.object({ secrets: z.array(captureSecretSchema) }))
    .query(({ ctx, input }) => backendSDK(ctx.access).listCaptureSecrets(input.id)),
  upsertSecret: organizationProcedure('workspace:update')
    .input(upsertCaptureSecretSchema)
    .output(z.object({ secret: captureSecretSchema }))
    .mutation(({ ctx, input: { connectionId, ...payload } }) =>
      backendSDK(ctx.access).upsertCaptureSecret(connectionId, payload)
    ),
  revokeSecret: organizationProcedure('workspace:update')
    .input(revokeCaptureSecretSchema)
    .mutation(({ ctx, input }) =>
      backendSDK(ctx.access).revokeCaptureSecret(input.connectionId, input.secretId)
    ),
  discoverLoginRecipe: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(z.object({ loginRecipe: discoveredLoginRecipeSchema }))
    .mutation(({ ctx, input }) => backendSDK(ctx.access).discoverConnectionLogin(input.id)),
  jobQualityReports: organizationProcedure('workspace:read')
    .input(captureIdentitySchema)
    .output(z.object({ reports: z.array(captureQualityReportSchema) }))
    .query(({ ctx, input }) => backendSDK(ctx.access).listCaptureJobQualityReports(input.id)),
  probeUrl: organizationProcedure('workspace:update')
    .input(probeCaptureUrlInputSchema)
    .output(z.object({ probe: captureProbeResultSchema }))
    .mutation(({ ctx, input }) => backendSDK(ctx.access).probeCaptureUrl(input.url)),
  batchCreateSurfaces: organizationProcedure('workspace:update')
    .input(batchDiscoveredRoutesSchema)
    .output(batchDiscoveredSurfacesResultSchema)
    .mutation(({ ctx, input }) =>
      backendSDK(ctx.access).batchCreateDiscoveredSurfaces(input.connectionId, input.routes)
    ),
  requestMotionClip: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(motionClipRequestResultSchema)
    .mutation(({ ctx, input }) => backendSDK(ctx.access).requestCaptureMotionClip(input.id)),
  listPrivateRunners: organizationProcedure('workspace:read')
    .output(z.object({ runners: z.array(privateRunnerSchema) }))
    .query(({ ctx }) => backendSDK(ctx.access).listPrivateRunners()),
  registerPrivateRunner: organizationProcedure('workspace:update')
    .input(registerPrivateRunnerSchema)
    .output(registerPrivateRunnerResultSchema)
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).registerPrivateRunner(input),
        'A private VPC runner with that name already exists.'
      )
    ),
  revokePrivateRunner: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .mutation(({ ctx, input }) => backendSDK(ctx.access).revokePrivateRunner(input.id)),
  listFeatureFlagSources: organizationProcedure('workspace:read')
    .output(z.object({ sources: z.array(featureFlagSourceSchema) }))
    .query(({ ctx }) => backendSDK(ctx.access).listFeatureFlagSources()),
  createFeatureFlagSource: organizationProcedure('workspace:update')
    .input(createFeatureFlagSourceSchema)
    .output(z.object({ source: featureFlagSourceSchema }))
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).createFeatureFlagSource(input),
        'A feature-flag source with that name already exists.'
      )
    ),
  deleteFeatureFlagSource: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .mutation(({ ctx, input }) => backendSDK(ctx.access).deleteFeatureFlagSource(input.id)),
  createRecipe: organizationProcedure('workspace:update')
    .input(captureRecipeInputSchema)
    .output(z.object({ recipe: captureRecipeSchema }))
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).createCaptureRecipe(input),
        'This connection was revoked, or this version was just saved. Reload and try again.'
      )
    ),
  /** Proposes a zero-config AI capture recipe from plain English and discovered routes. */
  proposeRecipe: organizationProcedure('workspace:update')
    .input(proposeCaptureRecipeInputSchema)
    .output(z.object({ proposal: proposedCaptureRecipeSchema }))
    .mutation(({ ctx, input }) => backendSDK(ctx.access).proposeCaptureRecipe(input)),
  /** Proposes, saves, and immediately queues a zero-config AI capture from plain English. */
  autoCapture: organizationProcedure('workspace:update')
    .input(proposeCaptureRecipeInputSchema)
    .output(autoCaptureResultSchema)
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).autoCaptureFromPrompt(input),
        'This connection was revoked or cannot run a capture right now.'
      )
    ),
  activateRecipe: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(z.object({ recipe: captureRecipeSchema }))
    .mutation(({ ctx, input }) => backendSDK(ctx.access).activateCaptureRecipe(input.id)),
  archiveRecipe: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .mutation(({ ctx, input }) => backendSDK(ctx.access).archiveCaptureRecipe(input.id)),
  /** A test never replaces the screen's current image. Other captures go through its surface. */
  testRecipe: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(z.object({ job: captureJobSchema }))
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).requestCaptureJob(input.id, { test: true }),
        'This version was archived or its connection was revoked, so it cannot run.'
      )
    ),
  cancelJob: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .mutation(({ ctx, input }) => backendSDK(ctx.access).cancelCaptureJob(input.id)),
  /** A connection's email sign-in setup, or null when it has none (RFC 007A). */
  emailAuth: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(z.object({ emailAuth: captureEmailAuthSchema.nullable() }))
    .query(async ({ ctx, input }) => {
      try {
        return await backendSDK(ctx.access).getCaptureEmailAuth(input.id)
      } catch (error) {
        if (error instanceof BackendSDKError && error.status === 404) return { emailAuth: null }
        throw error
      }
    }),
  createEmailAuth: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(z.object({ emailAuth: captureEmailAuthSchema }))
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).createCaptureEmailAuth(input.id),
        'This connection expects another account. Create a new connection with a Shots test email address.'
      )
    ),
  saveEmailAuthRecipe: organizationProcedure('workspace:update')
    .input(saveCaptureEmailAuthRecipeSchema)
    .output(z.object({ emailAuth: captureEmailAuthSchema }))
    .mutation(({ ctx, input: { id, ...input } }) =>
      explainConflict(
        backendSDK(ctx.access).saveCaptureEmailAuthRecipe(id, input),
        'The setup changed since you opened it. Reload and try again.'
      )
    ),
  testEmailAuth: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(z.object({ attempt: captureAuthAttemptSchema }))
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).testCaptureEmailAuth(input.id),
        'Another sign-in is running, a person is signing in, or today’s attempts are used up.'
      )
    ),
  /** Only an owner may opt in; Go enforces it again. */
  enableEmailAuth: organizationProcedure('workspace:update')
    .input(enableCaptureEmailAuthSchema)
    .output(z.object({ emailAuth: captureEmailAuthSchema }))
    .mutation(({ ctx, input }) =>
      explainConflict(
        backendSDK(ctx.access).enableCaptureEmailAuth(input.id, input.expectedRevision),
        'Run a passing test of this exact setup first.'
      )
    ),
  pauseEmailAuth: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(z.object({ emailAuth: captureEmailAuthSchema }))
    .mutation(({ ctx, input }) => backendSDK(ctx.access).pauseCaptureEmailAuth(input.id)),
  revokeEmailAuth: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .mutation(({ ctx, input }) => backendSDK(ctx.access).revokeCaptureEmailAuth(input.id)),
  authAttempt: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .output(z.object({ attempt: captureAuthAttemptSchema }))
    .query(({ ctx, input }) => backendSDK(ctx.access).getCaptureAuthAttempt(input.id)),
  cancelAuthAttempt: organizationProcedure('workspace:update')
    .input(captureIdentitySchema)
    .mutation(({ ctx, input }) => backendSDK(ctx.access).cancelCaptureAuthAttempt(input.id)),
})
