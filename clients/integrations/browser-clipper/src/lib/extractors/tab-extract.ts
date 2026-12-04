import { clipDocumentSchema, type ClipDocument } from '../types'

/**
 * Extracts a normalized ClipDocument from the active tab using a single
 * user-triggered executeScript invocation of `/page-extractor.js`.
 */
export async function extractTabDocument(tabId: number): Promise<ClipDocument | null> {
  const results = await browser.scripting.executeScript({
    target: { tabId },
    files: ['/page-extractor.js'],
  })
  const parsed = clipDocumentSchema.safeParse(results[0]?.result)
  return parsed.success ? parsed.data : null
}
