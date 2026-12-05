import { z } from 'zod'
import { defineContract, mirrors } from '@/lib/api/contract'
import {
  captureConnectionCreateSchema,
  captureConnectionSchema,
  captureJobSchema,
  captureRecipeInputSchema,
  captureRecipeSchema,
  createEnvironmentProfileSchema,
  environmentProfileSchema,
  requestCaptureJobInputSchema,
  updateCaptureConnectionSchema,
  updateEnvironmentProfileSchema,
  type CaptureConnection,
  type CaptureJob,
  type CaptureRecipe,
  type EnvironmentProfile,
} from '@/lib/api/contracts/capture'
import { workspaceDocs } from '@/lib/api/contracts/workspace-docs'

const resourceIdParam = z.object({ id: z.string().min(1).max(64) })
const readAccess = { apiKeyScope: 'artifact:read', permission: 'workspace:read' } as const
const adminWriteAccess = { permission: 'workspace:update', quota: 'api:write:minute' } as const
const jobWriteAccess = {
  apiKeyScope: 'source:write',
  permission: 'workspace:update',
  quota: 'api:write:minute',
} as const

/** `GET /api/v1/environments`: list staging, production, and preview environment profiles. */
export const listEnvironmentsContract = defineContract({
  access: readAccess,
  docs: workspaceDocs({
    description:
      'Lists reusable staging, production, and preview environment profiles without exposing write-only access headers. Requires `artifact:read`.',
    operationId: 'listEnvironments',
    outputName: 'EnvironmentProfileListResponse',
    responses: { '200': 'Environment profiles returned.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'environments.list',
  output: z.object({
    environments: z.array(mirrors<EnvironmentProfile>()(environmentProfileSchema)),
  }),
  path: '/api/v1/environments',
  summary: 'List workspace environment profiles',
})

/** `POST /api/v1/environments`: create a reusable environment profile. */
export const createEnvironmentContract = defineContract({
  access: adminWriteAccess,
  body: createEnvironmentProfileSchema,
  docs: workspaceDocs({
    bodyName: 'CreateEnvironmentProfileRequest',
    description:
      'Creates a reusable staging, production, or ephemeral preview environment profile with optional AWS KMS encrypted access headers. Requires a signed-in workspace admin session.',
    operationId: 'createEnvironment',
    outputName: 'EnvironmentProfileResponse',
    responses: {
      '201': 'Environment profile created.',
      '400': 'The environment profile input is invalid.',
      '409': 'An environment profile with that slug already exists.',
    },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'environments.create',
  output: z.object({ environment: mirrors<EnvironmentProfile>()(environmentProfileSchema) }),
  path: '/api/v1/environments',
  status: 201,
  summary: 'Create a workspace environment profile',
})

/** `PATCH /api/v1/environments/{id}`: update a reusable environment profile. */
export const updateEnvironmentContract = defineContract({
  access: adminWriteAccess,
  body: updateEnvironmentProfileSchema,
  docs: workspaceDocs({
    bodyName: 'UpdateEnvironmentProfileRequest',
    description:
      'Updates an environment profile in place, including its runtime provider, PR preview patterns, and write-only access headers. Requires a signed-in workspace admin session.',
    operationId: 'updateEnvironment',
    outputName: 'EnvironmentProfileResponse',
    responses: {
      '200': 'Environment profile updated.',
      '400': 'The update input is invalid.',
      '404': 'No environment profile with that ID exists in the workspace.',
    },
    tag: 'Workspace',
  }),
  method: 'PATCH',
  name: 'environments.update',
  output: z.object({ environment: mirrors<EnvironmentProfile>()(environmentProfileSchema) }),
  params: resourceIdParam,
  path: '/api/v1/environments/{id}',
  summary: 'Update a workspace environment profile',
})

/** `DELETE /api/v1/environments/{id}`: delete an environment profile. */
export const deleteEnvironmentContract = defineContract({
  access: adminWriteAccess,
  docs: workspaceDocs({
    description:
      'Deletes a workspace environment profile and clears its encrypted access headers. Requires a signed-in workspace admin session.',
    operationId: 'deleteEnvironment',
    outputName: 'DeleteEnvironmentProfileResponse',
    responses: {
      '200': 'Environment profile deleted.',
      '404': 'No environment profile with that ID exists in the workspace.',
    },
    tag: 'Workspace',
  }),
  method: 'DELETE',
  name: 'environments.delete',
  output: z.object({ deleted: z.literal(true) }),
  params: resourceIdParam,
  path: '/api/v1/environments/{id}',
  summary: 'Delete a workspace environment profile',
})

/** `GET /api/v1/capture/connections`: list authenticated app capture connections. */
export const listCaptureConnectionsContract = defineContract({
  access: readAccess,
  docs: workspaceDocs({
    description:
      'Lists authenticated app capture connections without exposing stored sessions, access headers, or vault secrets. Requires `artifact:read`.',
    operationId: 'listCaptureConnections',
    outputName: 'CaptureConnectionListResponse',
    responses: { '200': 'Capture connections returned.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'capture-connections.list',
  output: z.object({
    available: z.boolean(),
    connections: z.array(mirrors<CaptureConnection>()(captureConnectionSchema)),
  }),
  path: '/api/v1/capture/connections',
  summary: 'List authenticated capture connections',
})

/** `POST /api/v1/capture/connections`: create an authenticated capture connection. */
export const createCaptureConnectionContract = defineContract({
  access: adminWriteAccess,
  body: captureConnectionCreateSchema,
  docs: workspaceDocs({
    bodyName: 'CreateCaptureConnectionRequest',
    description:
      'Creates an authenticated app capture connection bound to an environment, host allowlist, and browser runtime. Requires a signed-in workspace admin session.',
    operationId: 'createCaptureConnection',
    outputName: 'CaptureConnectionResponse',
    responses: {
      '201': 'Capture connection created.',
      '400': 'The connection definition is invalid.',
      '409': 'A connection with that name already exists.',
    },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'capture-connections.create',
  output: z.object({ connection: mirrors<CaptureConnection>()(captureConnectionSchema) }),
  path: '/api/v1/capture/connections',
  status: 201,
  summary: 'Create an authenticated capture connection',
})

/** `PATCH /api/v1/capture/connections/{id}`: update mutable settings on an existing capture connection. */
export const updateCaptureConnectionContract = defineContract({
  access: adminWriteAccess,
  body: updateCaptureConnectionSchema,
  docs: workspaceDocs({
    bodyName: 'UpdateCaptureConnectionRequest',
    description:
      'Updates mutable settings on an authenticated capture connection (hosts, protected path, runtime, auth strategy, BYOK KMS key, or access headers). Origin and expected account stay immutable. Requires a signed-in workspace admin session.',
    operationId: 'updateCaptureConnection',
    outputName: 'CaptureConnectionResponse',
    responses: {
      '200': 'Capture connection updated.',
      '400': 'The update input is invalid.',
      '404': 'No capture connection with that ID exists in the workspace.',
    },
    tag: 'Workspace',
  }),
  method: 'PATCH',
  name: 'capture-connections.update',
  output: z.object({ connection: mirrors<CaptureConnection>()(captureConnectionSchema) }),
  params: resourceIdParam,
  path: '/api/v1/capture/connections/{id}',
  summary: 'Update an authenticated capture connection',
})

/** `GET /api/v1/capture/recipes`: list versioned authenticated capture recipes. */
export const listCaptureRecipesContract = defineContract({
  access: readAccess,
  docs: workspaceDocs({
    description:
      'Lists immutable authenticated capture recipe versions in the workspace. Requires `artifact:read`.',
    operationId: 'listCaptureRecipes',
    outputName: 'CaptureRecipeListResponse',
    responses: { '200': 'Capture recipes returned.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'capture-recipes.list',
  output: z.object({ recipes: z.array(mirrors<CaptureRecipe>()(captureRecipeSchema)) }),
  path: '/api/v1/capture/recipes',
  summary: 'List authenticated capture recipes',
})

/** `POST /api/v1/capture/recipes`: create a new immutable capture recipe version. */
export const createCaptureRecipeContract = defineContract({
  access: adminWriteAccess,
  body: captureRecipeInputSchema,
  docs: workspaceDocs({
    bodyName: 'CreateCaptureRecipeRequest',
    description:
      'Creates a new draft capture recipe version bound to a product surface and authenticated connection. Requires a signed-in workspace admin session.',
    operationId: 'createCaptureRecipe',
    outputName: 'CaptureRecipeResponse',
    responses: {
      '201': 'Capture recipe version created.',
      '400': 'The recipe definition is invalid.',
      '409': 'The connection was revoked or the recipe version conflicted.',
    },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'capture-recipes.create',
  output: z.object({ recipe: mirrors<CaptureRecipe>()(captureRecipeSchema) }),
  path: '/api/v1/capture/recipes',
  status: 201,
  summary: 'Create a capture recipe version',
})

/** `GET /api/v1/capture/jobs`: list recent authenticated capture jobs. */
export const listCaptureJobsContract = defineContract({
  access: readAccess,
  docs: workspaceDocs({
    description:
      'Lists recent authenticated capture jobs with safe status phases, focus boxes, and linked asset IDs. Requires `artifact:read`.',
    operationId: 'listCaptureJobs',
    outputName: 'CaptureJobListResponse',
    responses: { '200': 'Capture jobs returned.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'capture-jobs.list',
  output: z.object({ jobs: z.array(mirrors<CaptureJob>()(captureJobSchema)) }),
  path: '/api/v1/capture/jobs',
  summary: 'List authenticated capture jobs',
})

/** `POST /api/v1/capture/jobs`: queue a capture job for an active or draft test recipe. */
export const createCaptureJobContract = defineContract({
  access: jobWriteAccess,
  body: requestCaptureJobInputSchema,
  docs: workspaceDocs({
    bodyName: 'CreateCaptureJobRequest',
    description:
      'Queues an authenticated screenshot capture job for an active recipe version (requires `source:write` or a workspace session). Setting `test: true` to validate a draft recipe requires a signed-in workspace admin session.',
    operationId: 'createCaptureJob',
    outputName: 'CaptureJobResponse',
    responses: {
      '201': 'Capture job queued.',
      '400': 'The capture job request is invalid.',
      '403': 'Test captures require a signed-in workspace admin session.',
      '409': 'The recipe is archived or its connection was revoked.',
    },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'capture-jobs.create',
  output: z.object({ job: mirrors<CaptureJob>()(captureJobSchema) }),
  path: '/api/v1/capture/jobs',
  status: 201,
  summary: 'Queue an authenticated capture job',
})

export * from './capture-surfaces'
