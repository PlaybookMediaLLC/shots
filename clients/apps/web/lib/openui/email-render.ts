import type { ElementNode } from '@openuidev/lang-core'
import { safeExternalHttpUrl } from './detect'
import { shotsEmailOpenUiJsonSchema } from './email-spec'
import { validateOpenUiProgram } from './protocol'

/**
 * Rendered email output containing both table-based HTML (with inline styles
 * matching Shots' `EmailLayout` and mandatory CAN-SPAM unsubscribe footer) and
 * matching plaintext.
 */
export type RenderedOpenUiEmail = {
  html: string
  text: string
}

function escapeHtml(value: string): string {
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;')
}

const MAX_RENDER_DEPTH = 20
const DEFAULT_UNSUBSCRIBE_PLACEHOLDER = '{{unsubscribe_url}}'

function renderNode(
  node: ElementNode,
  htmlParts: string[],
  textParts: string[],
  depth = 0
): void {
  if (depth >= MAX_RENDER_DEPTH) return
  const props = node.props ?? {}
  switch (node.typeName) {
    case 'EmailSection': {
      const children = Array.isArray(props.children) ? props.children : []
      for (const child of children) {
        if (child && typeof child === 'object' && 'typeName' in child) {
          renderNode(child as ElementNode, htmlParts, textParts, depth + 1)
        }
      }
      break
    }
    case 'EmailHeading': {
      const text = typeof props.text === 'string' ? props.text.trim() : ''
      if (!text) break
      const fontSize = props.size === 'sm' ? '15px' : props.size === 'md' ? '17px' : '20px'
      htmlParts.push(
        `<p style="color:#111827;font-size:${fontSize};font-weight:600;line-height:28px;margin:0 0 12px;">${escapeHtml(text)}</p>`
      )
      textParts.push(text)
      break
    }
    case 'EmailParagraph': {
      const text = typeof props.text === 'string' ? props.text.trim() : ''
      if (!text) break
      const muted = props.tone === 'muted'
      const style = muted
        ? 'color:#6b7280;font-size:13px;line-height:20px;margin:0 0 14px;'
        : 'color:#374151;font-size:15px;line-height:24px;margin:0 0 16px;'
      htmlParts.push(`<p style="${style}">${escapeHtml(text)}</p>`)
      textParts.push(text)
      break
    }
    case 'EmailHighlightList': {
      const items = Array.isArray(props.items) ? props.items : []
      const liHtml: string[] = []
      const liText: string[] = []
      for (const item of items) {
        if (!item || typeof item !== 'object' || !('props' in item)) continue
        const ip = (item as ElementNode).props ?? {}
        const title = typeof ip.title === 'string' ? ip.title.trim() : ''
        const detail = typeof ip.detail === 'string' ? ip.detail.trim() : ''
        if (!title && !detail) continue
        liHtml.push(
          `<p style="color:#374151;font-size:15px;line-height:24px;margin:0 0 8px;">&bull; <strong style="color:#111827;">${escapeHtml(title)}</strong>${detail ? ` &mdash; ${escapeHtml(detail)}` : ''}</p>`
        )
        liText.push(`- ${title}${detail ? `: ${detail}` : ''}`)
      }
      if (liHtml.length > 0) {
        htmlParts.push(`<div style="margin:12px 0 16px;">${liHtml.join('')}</div>`)
        textParts.push(liText.join('\n'))
      }
      break
    }
    case 'EmailMetricStrip': {
      const metrics = Array.isArray(props.metrics) ? props.metrics : []
      const rowsHtml: string[] = []
      const rowsText: string[] = []
      for (const metric of metrics) {
        if (!metric || typeof metric !== 'object' || !('props' in metric)) continue
        const mp = (metric as ElementNode).props ?? {}
        const label = typeof mp.label === 'string' ? mp.label.trim() : ''
        const value = typeof mp.value === 'string' ? mp.value.trim() : ''
        if (!label || !value) continue
        rowsHtml.push(
          `<td style="padding:8px 12px;vertical-align:top;"><div style="color:#111827;font-size:16px;font-weight:600;line-height:22px;">${escapeHtml(value)}</div><div style="color:#6b7280;font-size:12px;line-height:18px;">${escapeHtml(label)}</div></td>`
        )
        rowsText.push(`${label}: ${value}`)
      }
      if (rowsHtml.length > 0) {
        htmlParts.push(
          `<table role="presentation" width="100%" cellspacing="0" cellpadding="0" style="background-color:#f8fafc;border:1px solid #e5e7eb;border-radius:8px;margin:16px 0;"><tr>${rowsHtml.join('')}</tr></table>`
        )
        textParts.push(rowsText.join(' | '))
      }
      break
    }
    case 'EmailCallout': {
      const title = typeof props.title === 'string' ? props.title.trim() : ''
      const body = typeof props.body === 'string' ? props.body.trim() : ''
      if (!title && !body) break
      const bg =
        props.tone === 'warning' ? '#fef3c7' : props.tone === 'success' ? '#ecfdf5' : '#eff6ff'
      const border =
        props.tone === 'warning' ? '#f59e0b' : props.tone === 'success' ? '#10b981' : '#3b82f6'
      htmlParts.push(
        `<div style="background-color:${bg};border-left:3px solid ${border};border-radius:6px;margin:16px 0;padding:12px 14px;"><p style="color:#111827;font-size:14px;font-weight:600;margin:0 0 4px;">${escapeHtml(title)}</p><p style="color:#374151;font-size:13px;line-height:20px;margin:0;">${escapeHtml(body)}</p></div>`
      )
      textParts.push(title && body ? `${title}: ${body}` : title || body)
      break
    }
    case 'EmailButton': {
      const href = safeExternalHttpUrl(props.href, { requireHttps: true })
      const label = typeof props.label === 'string' ? props.label.trim() : ''
      if (!href || !label) break
      htmlParts.push(
        `<div style="margin:24px 0 8px;"><a href="${escapeHtml(href)}" style="background-color:#111827;border-radius:6px;color:#ffffff;display:inline-block;font-size:14px;font-weight:500;padding:12px 20px;text-decoration:none;">${escapeHtml(label)}</a></div>`
      )
      textParts.push(`${label}: ${href}`)
      break
    }
    case 'EmailDivider': {
      htmlParts.push('<hr style="border:none;border-top:1px solid #e5e7eb;margin:20px 0;" />')
      textParts.push('---')
      break
    }
    default:
      break
  }
}

/**
 * Compile a validated Shots Email OpenUI Lang program (`shots-email@1.0.0`)
 * into table-based HTML + plaintext with strict HTML escaping and Shots'
 * mandatory CAN-SPAM 1-click unsubscribe footer.
 *
 * Pure, synchronous, and safe in React Server Components, Route Handlers, Node, and Edge.
 */
export function renderEmailOpenUiProgram({
  postalAddress,
  productName,
  program,
  rootNode,
  unsubscribeUrl,
}: {
  postalAddress?: string
  productName: string
  program?: string
  rootNode?: ElementNode | null
  unsubscribeUrl: string
}): RenderedOpenUiEmail | null {
  const root =
    rootNode !== undefined
      ? rootNode
      : program
        ? validateOpenUiProgram(program, shotsEmailOpenUiJsonSchema, 'EmailDoc').result.root
        : null
  if (!root || root.typeName !== 'EmailDoc') return null

  const props = root.props ?? {}
  const subject = typeof props.subject === 'string' ? props.subject.trim() : productName
  const preview = typeof props.preview === 'string' ? props.preview.trim() : subject
  const eyebrow = typeof props.eyebrow === 'string' ? props.eyebrow.trim() : productName
  const children = Array.isArray(props.children) ? props.children : []

  const htmlParts: string[] = []
  const textParts: string[] = []
  if (eyebrow) textParts.push(eyebrow)
  if (subject) textParts.push(subject)

  for (const child of children) {
    if (child && typeof child === 'object' && 'typeName' in child) {
      renderNode(child as ElementNode, htmlParts, textParts, 0)
    }
  }

  const trimmedUnsub = unsubscribeUrl.trim()
  const safeUnsub =
    trimmedUnsub === DEFAULT_UNSUBSCRIBE_PLACEHOLDER
      ? DEFAULT_UNSUBSCRIBE_PLACEHOLDER
      : (safeExternalHttpUrl(trimmedUnsub, { requireHttps: true }) ??
        DEFAULT_UNSUBSCRIBE_PLACEHOLDER)
  const footerParts = [
    `<a href="${escapeHtml(safeUnsub)}" style="color:#6b7280;text-decoration:underline;">Unsubscribe</a>`,
    ...(postalAddress?.trim() ? [`<span>${escapeHtml(postalAddress.trim())}</span>`] : []),
  ]
  const html = [
    '<!DOCTYPE html>',
    '<html lang="en">',
    '<head><meta charset="utf-8" /><meta name="viewport" content="width=device-width,initial-scale=1" /></head>',
    '<body style="background-color:#f9fafb;font-family:-apple-system,BlinkMacSystemFont,\'Segoe UI\',Roboto,sans-serif;margin:0;padding:24px 0;">',
    `<div style="display:none;max-height:0;overflow:hidden;opacity:0;">${escapeHtml(preview)}</div>`,
    '<table role="presentation" width="100%" cellspacing="0" cellpadding="0"><tr><td align="center">',
    '<table role="presentation" width="560" cellspacing="0" cellpadding="0" style="background-color:#ffffff;border:1px solid #e5e7eb;border-radius:10px;max-width:560px;padding:32px;text-align:left;width:100%;">',
    `<tr><td><p style="color:#6b7280;font-size:13px;line-height:20px;margin:0 0 8px;">${escapeHtml(eyebrow)}</p>`,
    htmlParts.join(''),
    '<hr style="border:none;border-top:1px solid #e5e7eb;margin:28px 0 16px;" />',
    `<p style="color:#6b7280;font-size:12px;line-height:18px;margin:0;">${footerParts.join(' &middot; ')}</p>`,
    '</td></tr></table></td></tr></table></body></html>',
  ].join('')

  const textFooter = [
    `Unsubscribe: ${safeUnsub}`,
    ...(postalAddress?.trim() ? [postalAddress.trim()] : []),
  ].join('\n')

  return {
    html,
    text: [...textParts, '---', textFooter].join('\n\n'),
  }
}
