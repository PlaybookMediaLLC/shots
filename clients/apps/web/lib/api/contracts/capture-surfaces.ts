import { z } from 'zod'
import { defineContract, mirrors } from '@/lib/api/contract'
import {
  captureProbeResultSchema,
  motionClipRequestResultSchema,
  probeCaptureUrlInputSchema,
  productSurfaceRecordSchema,
  type CaptureProbeResult,
  type MotionClipRequestResult,
  type ProductSurfaceRecord,
} from '@/lib/api/contracts/capture'
import { workspaceDocs } from '@/lib/api/contracts/workspace-docs'
import { productSurfaceCreateSchema, productSurfaceUpdateSchema } from '@/lib/tenant/schemas'

const resourceIdParam = z.object({ id: z.string().min(1).max(64) })
const readAccess = { apiKeyScope: 'artifact:read', permission: 'workspace:read' } as const
const adminWriteAccess = { permission: 'workspace:update', quota: 'api:write:minute' } as const
const jobWriteAccess = {
  apiKeyScope: 'source:write',
  permission: 'workspace:update',
  quota: 'api:write:minute',
} as const

/** `POST /api/v1/capture/probe-url`: probe a staging or production URL to detect protection and runtime. */
export const probeCaptureUrlContract = defineContract({
  access: adminWriteAccess,
  body: probeCaptureUrlInputSchema,
  docs: workspaceDocs({
    bodyName: 'ProbeCaptureUrlRequest',
    description:
      'Safely probes a staging or production URL to detect Vercel Deployment Protection, Cloudflare Access, WAF challenges, or private VPC networks and pre-fill onboarding settings. Requires a signed-in workspace admin session.',
    operationId: 'probeCaptureUrl',
    outputName: 'CaptureProbeResponse',
    responses: {
      '200': 'URL probe result returned.',
      '400': 'The URL is invalid.',
    },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'capture.probe-url',
  output: z.object({ probe: mirrors<CaptureProbeResult>()(captureProbeResultSchema) }),
  path: '/api/v1/capture/probe-url',
  summary: 'Probe a staging or app URL for protection and runtime',
})

/** `POST /api/v1/capture/jobs/{id}/motion-clip`: render a branded MP4 launch clip from verified capture frames. */
export const requestCaptureMotionClipContract = defineContract({
  access: jobWriteAccess,
  docs: workspaceDocs({
    description:
      'Queues server-side branded MP4 launch clip rendering on the isolated video worker from a completed capture job. Requires `source:write` or a workspace session.',
    operationId: 'requestCaptureMotionClip',
    outputName: 'MotionClipRequestResponse',
    responses: {
      '202': 'Motion clip workflow queued.',
      '400': 'Capture job is not completed or has no verified frames.',
      '404': 'No capture job with that ID exists in the workspace.',
    },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'capture-jobs.motion-clip',
  output: mirrors<MotionClipRequestResult>()(motionClipRequestResultSchema),
  params: resourceIdParam,
  path: '/api/v1/capture/jobs/{id}/motion-clip',
  status: 202,
  summary: 'Render a branded MP4 launch clip from a capture job',
})

/** `GET /api/v1/surfaces`: list workspace product surfaces, environments, tags, and code-path globs. */
export const listProductSurfacesContract = defineContract({
  access: readAccess,
  docs: workspaceDocs({
    description:
      'Lists tracked product surfaces with their target URLs, environment bindings, feature tags, and repository code-path globs. Requires `artifact:read`.',
    operationId: 'listProductSurfaces',
    outputName: 'ProductSurfaceListResponse',
    responses: { '200': 'Product surfaces returned.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'surfaces.list',
  output: z.object({
    productSurfaces: z.array(mirrors<ProductSurfaceRecord>()(productSurfaceRecordSchema)),
  }),
  path: '/api/v1/surfaces',
  summary: 'List workspace product surfaces',
})

/** `POST /api/v1/surfaces`: create a product surface with environment and code-path globs. */
export const createProductSurfaceContract = defineContract({
  access: adminWriteAccess,
  body: productSurfaceCreateSchema,
  docs: workspaceDocs({
    bodyName: 'CreateProductSurfaceRequest',
    description:
      'Creates a tracked product surface with environment binding, feature tags, and optional code-path globs for diff-to-surface routing. Requires a signed-in workspace admin session.',
    operationId: 'createProductSurface',
    outputName: 'ProductSurfaceResponse',
    responses: {
      '201': 'Product surface created.',
      '400': 'The product surface definition is invalid.',
    },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'surfaces.create',
  output: z.object({
    productSurface: mirrors<ProductSurfaceRecord>()(productSurfaceRecordSchema),
  }),
  path: '/api/v1/surfaces',
  status: 201,
  summary: 'Create a workspace product surface',
})

/** `PATCH /api/v1/surfaces/{id}`: update a product surface. */
export const updateProductSurfaceContract = defineContract({
  access: adminWriteAccess,
  body: productSurfaceUpdateSchema,
  docs: workspaceDocs({
    bodyName: 'UpdateProductSurfaceRequest',
    description:
      'Updates a workspace product surface, including its environment, feature tags, and code-path globs. Requires a signed-in workspace admin session.',
    operationId: 'updateProductSurface',
    outputName: 'ProductSurfaceResponse',
    responses: {
      '200': 'Product surface updated.',
      '400': 'The update input is invalid.',
      '404': 'No product surface with that ID exists in the workspace.',
    },
    tag: 'Workspace',
  }),
  method: 'PATCH',
  name: 'surfaces.update',
  output: z.object({
    productSurface: mirrors<ProductSurfaceRecord>()(productSurfaceRecordSchema),
  }),
  params: resourceIdParam,
  path: '/api/v1/surfaces/{id}',
  summary: 'Update a workspace product surface',
})

/** `DELETE /api/v1/surfaces/{id}`: delete a product surface. */
export const deleteProductSurfaceContract = defineContract({
  access: adminWriteAccess,
  docs: workspaceDocs({
    description:
      'Deletes a workspace product surface. Requires a signed-in workspace admin session.',
    operationId: 'deleteProductSurface',
    outputName: 'DeleteProductSurfaceResponse',
    responses: {
      '200': 'Product surface deleted.',
      '404': 'No product surface with that ID exists in the workspace.',
    },
    tag: 'Workspace',
  }),
  method: 'DELETE',
  name: 'surfaces.delete',
  output: z.object({ deleted: z.literal(true) }),
  params: resourceIdParam,
  path: '/api/v1/surfaces/{id}',
  summary: 'Delete a workspace product surface',
})
