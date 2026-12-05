import 'server-only'

import { z } from 'zod'
import type { TenantContext } from '@/lib/auth/access'
import { backendSDK } from '@/lib/backend/sdk'
import { BRAND_LOGO_ID } from '@/lib/brand/apply'
import { type DesignDocument, patchDesignDocument } from '@/lib/design/document'
import { type CanvasElement, canvasElementSchema } from '@/lib/editor/elements/schema'
import { renderDesignForTenant } from '@/lib/design/render-design'
import {
  createDesignRenderer,
  type DesignRenderer,
  isDesignRendererReady,
} from '@/lib/design/renderer'
import { getDesignTemplate } from '@/lib/design/templates'
import { documentCanvasSize, screenshotBox } from '@/lib/export/adapt'
import { brandDesignChanges, parseBrandKit } from '@/lib/launch/brand'
import { createDesign, getDesign, listCampaignDesigns } from '@/lib/tenant/designs'

/** A worker's request to render a campaign's creatives; the Go action builds it. */
export const workflowRenderRequestSchema = z.strictObject({
  organizationId: z.string().min(1).max(128),
  campaignId: z.string().min(1).max(64),
  runId: z.string().min(1).max(64),
  nodeId: z.string().regex(/^[a-zA-Z0-9_-]{1,64}$/),
  brandKitId: z.string().max(64).optional(),
  captureAssetId: z.string().min(1).max(64),
  /** Optional prior capture asset ID for before/after comparison templates. */
  baselineAssetId: z.string().min(1).max(64).optional(),
  headline: z.string().max(60),
  subheadline: z.string().max(100).optional(),
  templateIds: z
    .array(z.string().regex(/^[a-z0-9-]{1,64}$/))
    .min(1)
    .max(3),
  /** Which of the node's captures this is; part 0 keeps the node's original design names. */
  part: z.number().int().min(0).max(11).optional(),
  /** Normalized bounding box (0-1 viewport fractions) of the captured marker element. */
  focus: z
    .object({
      x: z.number().min(0).max(1),
      y: z.number().min(0).max(1),
      w: z.number().min(0).max(1),
      h: z.number().min(0).max(1),
    })
    .optional(),
  /** Optional normalized click point recorded during AI sequence navigation. */
  clickPoint: z
    .object({
      x: z.number().min(0).max(1),
      y: z.number().min(0).max(1),
      stepNumber: z.number().int().min(1).max(20).optional(),
    })
    .optional(),
})

/** One rendered creative, linked to the campaign as a design render. */
export const workflowRenderSchema = z.strictObject({
  templateId: z.string(),
  designId: z.string(),
  assetId: z.string(),
})

/** A workflow render request. */
export type WorkflowRenderRequest = z.infer<typeof workflowRenderRequestSchema>

/** The renderer is off or unreachable; the worker retries later. */
export class WorkflowRenderUnavailableError extends Error {
  constructor() {
    super('The design renderer is not available.')
    this.name = 'WorkflowRenderUnavailableError'
  }
}

function isFlatRenderableDocument(document: DesignDocument): boolean {
  if (document.mode === 'device') return false
  const perspective = document.image.perspective
  if (
    perspective &&
    ((perspective.rotateX ?? 0) !== 0 ||
      (perspective.rotateY ?? 0) !== 0 ||
      (perspective.rotateZ ?? 0) !== 0)
  ) {
    return false
  }
  return true
}

/**
 * Maps a normalized viewport marker box (`0..1` of the screenshot) into canvas
 * coordinates using the stage's own screenshot geometry. Skips device mockups
 * and 3D-tilted screenshots where a flat canvas rectangle would misalign.
 */
export function buildFocusAnnotation(
  document: DesignDocument,
  focus: NonNullable<WorkflowRenderRequest['focus']>,
  imageAspect: number | undefined,
  strokeColor: string
): DesignDocument['annotations'][number] | null {
  const area = focus.w * focus.h
  if (area <= 0.002 || area >= 0.72) return null
  if (!isFlatRenderableDocument(document)) return null
  const box = screenshotBox(document, documentCanvasSize(document), imageAspect)
  if (!box) return null
  const left = box.cx - box.width / 2
  const top = box.cy - box.height / 2
  const clamp = (v: number) => Math.max(0.02, Math.min(0.98, v))
  const sx = clamp(left + focus.x * box.width)
  const sy = clamp(top + focus.y * box.height)
  const ex = clamp(left + (focus.x + focus.w) * box.width)
  const ey = clamp(top + (focus.y + focus.h) * box.height)
  if (ex <= sx + 0.02 || ey <= sy + 0.02) return null
  return {
    id: 'capture-focus-box',
    type: 'rectangle',
    start: { x: sx, y: sy },
    end: { x: ex, y: ey },
    strokeColor,
    strokeWidth: 4,
    fillColor: 'transparent',
    opacity: 0.9,
    radius: 0.04,
  }
}

const FOCUS_SHADOW = { blur: 16, color: 'rgba(0,0,0,0.38)', enabled: true, offsetX: 0, offsetY: 6 }

/**
 * Composes native Shots visual polish elements (dimmed spotlight, 2x zoom
 * callout magnifier for compact UI changes, plus cursor click-ring and step
 * badge for multi-step sequence captures) aligned to the screenshot geometry.
 */
export function buildFocusElements(
  document: DesignDocument,
  focus: WorkflowRenderRequest['focus'],
  imageAspect: number | undefined,
  accentColor: string,
  clickPoint?: WorkflowRenderRequest['clickPoint']
): CanvasElement[] {
  if (!isFlatRenderableDocument(document)) return []
  const canvasSize = documentCanvasSize(document)
  const box = screenshotBox(document, canvasSize, imageAspect)
  if (!box) return []
  const canvasAspect = canvasSize.width / Math.max(1, canvasSize.height)
  const left = box.cx - box.width / 2
  const top = box.cy - box.height / 2
  const clamp = (v: number, min = 0.04, max = 0.96) => Math.max(min, Math.min(max, v))
  const elements: CanvasElement[] = []

  if (focus) {
    const area = focus.w * focus.h
    if (area > 0.002 && area < 0.72) {
      const fx = clamp(left + (focus.x + focus.w / 2) * box.width)
      const fy = clamp(top + (focus.y + focus.h / 2) * box.height)
      const fw = Math.min(0.92, Math.max(0.06, focus.w * box.width + 0.03))
      const fh = Math.min(0.92, Math.max(0.06, focus.h * box.height + 0.03))

      elements.push(
        canvasElementSchema.parse({
          id: 'capture-focus-spotlight',
          type: 'spotlight',
          x: fx,
          y: fy,
          width: fw,
          height: fh,
          props: {
            color: '#000000',
            dim: 0.34,
            feather: 0.14,
            radius: 0.08,
            shape: 'rectangle',
          },
        })
      )

      // For compact UI changes (<22% of the viewport), add a 2x zoom callout lens
      // positioned in the opposite quadrant with a connector line to the source.
      if (area < 0.22) {
        const calloutH = 0.28
        const calloutW = Math.min(0.36, calloutH / Math.max(0.5, canvasAspect) * 1.35)
        const srcX = clamp(focus.x + focus.w / 2, 0.05, 0.95)
        const srcY = clamp(focus.y + focus.h / 2, 0.05, 0.95)
        const targetX = srcX < 0.5 ? 0.78 : 0.22
        const targetY = srcY < 0.55 ? 0.72 : 0.34
        elements.push(
          canvasElementSchema.parse({
            id: 'capture-focus-callout',
            type: 'callout',
            x: targetX,
            y: targetY,
            width: calloutW,
            height: calloutH,
            props: {
              borderColor: accentColor,
              borderWidth: 4,
              connector: true,
              shadow: FOCUS_SHADOW,
              shape: 'rounded',
              radius: 0.08,
              source: { x: srcX, y: srcY },
              showSource: true,
              zoom: 2,
            },
          })
        )
      }
    }
  }

  if (clickPoint) {
    const cx = clamp(left + clickPoint.x * box.width)
    const cy = clamp(top + clickPoint.y * box.height)
    const size = 0.055
    elements.push(
      canvasElementSchema.parse({
        id: 'capture-click-cursor',
        type: 'cursor',
        x: cx,
        y: cy,
        width: size / Math.max(0.5, canvasAspect),
        height: size,
        props: {
          click: { color: accentColor, enabled: true, size: 1.8 },
          fill: '#111111',
          kind: 'pointer',
          shadow: { ...FOCUS_SHADOW, blur: 6, offsetY: 2 },
          stroke: '#ffffff',
        },
      })
    )
    if (clickPoint.stepNumber) {
      const badgeSize = 0.06
      elements.push(
        canvasElementSchema.parse({
          id: `capture-step-badge-${clickPoint.stepNumber}`,
          type: 'badge',
          x: clamp(cx - 0.045),
          y: clamp(cy - 0.045),
          width: badgeSize / Math.max(0.5, canvasAspect),
          height: badgeSize,
          props: {
            background: accentColor,
            borderColor: '#ffffff',
            borderWidth: 3,
            color: '#ffffff',
            fontScale: 0.55,
            number: clickPoint.stepNumber,
            numbering: 'numeric',
            shadow: FOCUS_SHADOW,
            shape: 'circle',
          },
        })
      )
    }
  }

  return elements
}

/**
 * Fill each template with the product capture and the event's headline,
 * style it with the campaign's brand kit, render it, and link the image to
 * the campaign. A design this node already made is reused, and identical
 * renders hit the render cache, so a retried request duplicates nothing.
 * The designs stay drafts: a person approves them before scheduling.
 */
export async function renderWorkflowCreatives(request: WorkflowRenderRequest) {
  if (!(await isDesignRendererReady())) throw new WorkflowRenderUnavailableError()
  const tenant: TenantContext = {
    organizationId: request.organizationId,
    principal: {
      kind: 'trigger_service',
      organizationId: request.organizationId,
      taskRunId: `workflow:${request.runId}:${request.nodeId}`,
    },
    requestId: `${request.runId}:${request.nodeId}`,
  }
  const templates = request.templateIds.map((id) => {
    const template = getDesignTemplate(id)
    if (!template)
      throw new z.ZodError([
        { code: 'custom', message: `Unknown template ${id}.`, path: ['templateIds'] },
      ])
    return template
  })
  const [brandKitResult, captureAssetResult, existing] = await Promise.all([
    request.brandKitId ? backendSDK(tenant).listBrandKits() : Promise.resolve({ brandKits: [] }),
    request.focus || request.clickPoint
      ? backendSDK(tenant)
          .findAssets({ ids: [request.captureAssetId] })
          .catch(() => ({ assets: [] }))
      : Promise.resolve({ assets: [] }),
    listCampaignDesigns(tenant, request.campaignId),
  ])
  const { brandKits } = brandKitResult
  const captureAsset = captureAssetResult.assets.find((item) => item.id === request.captureAssetId)
  const captureAspect =
    captureAsset?.width && captureAsset?.height
      ? captureAsset.width / captureAsset.height
      : undefined
  const kitRow = brandKits.find((kit) => kit.id === request.brandKitId)
  const kit = kitRow ? parseBrandKit(kitRow.name, kitRow.definition) : null
  const lazy: { renderer?: Promise<DesignRenderer> } = {}
  const getRenderer = () => (lazy.renderer ??= createDesignRenderer())
  try {
    const settled = await Promise.allSettled(
      templates.map(async (template) => {
        const name = `Workflow ${request.nodeId} · ${template.id}${request.part ? ` · ${request.part + 1}` : ''}`
        const reused = existing.find((item) => item.name === name && item.templateId === template.id)
        let design = reused ? await getDesign(tenant, reused.id) : null
        if (!design) {
          let document = template.build({
            baselineScreenshot: request.baselineAssetId
              ? `asset:${request.baselineAssetId}`
              : undefined,
            headline: request.headline,
            screenshot: `asset:${request.captureAssetId}`,
            subheadline: request.subheadline,
          })
          if (kit) document = patchDesignDocument(document, brandDesignChanges(kit, document.texts))
          // The brand logo, small in the top left corner, above everything else.
          if (kit?.logoAssetId)
            document = patchDesignDocument(document, {
              overlays: [
                ...document.overlays,
                {
                  id: BRAND_LOGO_ID,
                  position: { x: 0.08, y: 0.09 },
                  size: 0.09,
                  src: `asset:${kit.logoAssetId}`,
                },
              ],
            })
          const accent = kit?.accent ?? '#3b82f6'
          // Spotlight + callout magnifier + click ring elements aligned to screenshot geometry.
          if (request.focus || request.clickPoint) {
            const focusElements = buildFocusElements(
              document,
              request.focus,
              captureAspect,
              accent,
              request.clickPoint
            )
            if (focusElements.length > 0) {
              document = patchDesignDocument(document, {
                elements: [...(document.elements ?? []), ...focusElements],
              })
            }
          }
          design = await createDesign(tenant, {
            campaignId: request.campaignId,
            document,
            name,
            templateId: template.id,
          })
        }
        const rendered = await renderDesignForTenant(tenant, getRenderer, design)
        await backendSDK(tenant).linkCampaignAsset(request.campaignId, rendered.asset.id, {
          caption: `${request.headline} · ${template.name}`,
          kind: 'design-render',
        })
        return { assetId: rendered.asset.id, designId: design.id, templateId: template.id }
      })
    )
    const renders: z.infer<typeof workflowRenderSchema>[] = []
    for (const outcome of settled) {
      if (outcome.status === 'rejected') throw outcome.reason
      renders.push(outcome.value)
    }
    return { renders }
  } finally {
    await lazy.renderer?.then((renderer) => renderer.close()).catch(() => undefined)
  }
}
