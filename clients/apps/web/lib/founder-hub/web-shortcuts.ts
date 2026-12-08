import type { WebShortcutSuggestion } from '@/lib/api/contracts/founder-hub-shortcuts'

/**
 * Curated AI prompt shortcuts served by `GET /api/shortcuts` for Shots Founder Hub Desktop.
 * Replaces the legacy `founder-hub/apps/web/src/routes/api/shortcuts.ts` endpoint.
 */
export const FOUNDER_HUB_WEB_SHORTCUTS: WebShortcutSuggestion[] = [
  {
    slug: 'extract-action-items',
    title: 'Extract Action Items',
    description: 'Pull concrete next steps, owners, and due dates from the transcript.',
    category: 'Execution',
    prompt:
      'List every concrete action item from this meeting with the owner and target date. Keep each bullet concise and grounded strictly in the transcript.',
    targets: ['Founders', 'Product', 'Operations'],
  },
  {
    slug: 'draft-founder-update',
    title: 'Draft Founder Update',
    description: 'Turn meeting outcomes into a crisp weekly build-in-public update for Shots.',
    category: 'Distribution',
    prompt:
      'Draft a concise founder update highlighting what shipped, key customer insights, and what is next. Avoid hype and only state facts directly supported by this note.',
    targets: ['Founders', 'Growth'],
  },
  {
    slug: 'customer-quote-mining',
    title: 'Pull Verbatim Customer Quotes',
    description: 'Surface exact customer pain points and proof quotes for release posts.',
    category: 'Customer Discovery',
    prompt:
      'Extract verbatim customer quotes that highlight pain points, objections, or desired outcomes. Group them by theme and keep wording exact.',
    targets: ['Founders', 'Product', 'Sales'],
  },
  {
    slug: 'follow-up-email',
    title: 'Write Follow-Up Email',
    description: 'Summarize decisions and open questions into a ready-to-send recap email.',
    category: 'Communication',
    prompt:
      'Write a short, direct follow-up email recapping key decisions, agreed next steps, and open questions from this conversation.',
    targets: ['Founders', 'Sales', 'Customer Success'],
  },
  {
    slug: 'release-changelog-notes',
    title: 'Draft Release Notes',
    description: 'Convert a product or engineering sync into user-facing release highlights.',
    category: 'Release Readiness',
    prompt:
      'Turn the shipped changes discussed in this meeting into user-facing release highlights with clear benefit statements and no internal jargon.',
    targets: ['Product', 'Engineering', 'Founders'],
  },
]
