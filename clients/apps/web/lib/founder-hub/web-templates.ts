import type { WebTemplateSuggestion } from '@/lib/api/contracts/founder-hub-templates'

/**
 * Curated meeting and release-readiness summary templates served at
 * `GET /api/templates` for Shots Founder Hub Desktop's template gallery.
 */
export const FOUNDER_HUB_WEB_TEMPLATES: WebTemplateSuggestion[] = [
  {
    slug: 'release-readiness-review',
    title: 'Release Readiness Review',
    description: 'Confirm shipped facts, rollout scope, customer impact, and caveats before publishing a release kit in Shots.',
    category: 'Product & Launches',
    targets: ['Founder', 'PMM', 'Product Manager', 'Engineering Lead'],
    sections: [
      { title: 'What Shipped', description: 'Verified user-visible changes and target release version' },
      { title: 'Who It Helps', description: 'Target customer segment and primary problem solved' },
      { title: 'Rollout & Availability', description: 'Plan tier, feature flags, regions, and known limitations' },
      { title: 'Visuals & Proof Needed', description: 'Key product screens, metrics, or quotes to capture for Shots' },
      { title: 'Follow-ups & Owners', description: 'Approvals, docs updates, and launch timing' },
    ],
  },
  {
    slug: 'customer-discovery-call',
    title: 'Customer Discovery Call',
    description: 'Capture verbatim customer pain, workflow context, and quotable proof points for product and marketing.',
    category: 'Customer & Sales',
    targets: ['Founder', 'PMM', 'Product Manager', 'Customer Success'],
    sections: [
      { title: 'Customer Context', description: 'Role, company stage, and current workflow/tools' },
      { title: 'Pain Points & Friction', description: 'Exact blockers and workarounds in their own words' },
      { title: 'Quotable Takeaways', description: 'Verbatim quotes or outcomes worth citing in Shots' },
      { title: 'Feature Requests & Objections', description: 'Unmet needs, security/pricing questions, or gaps' },
      { title: 'Next Steps', description: 'Commitments, follow-ups, and owners' },
    ],
  },
  {
    slug: 'launch-kickoff',
    title: 'Launch Kickoff',
    description: 'Align product, engineering, marketing, and sales on messaging, channels, and launch dates.',
    category: 'Product & Launches',
    targets: ['Founder', 'PMM', 'Growth', 'DevRel'],
    sections: [
      { title: 'Launch Goal & Audience', description: 'Primary message and who needs to hear about this release' },
      { title: 'Key Proof Points', description: 'Benchmarks, screenshots, or customer stories backing the claim' },
      { title: 'Channel Plan', description: 'Changelog, email, X, LinkedIn, Product Hunt, and sales enablement' },
      { title: 'Timeline & Approvals', description: 'Draft review date, final approval owner, and publish window' },
    ],
  },
  {
    slug: 'sales-call-recap',
    title: 'Sales Call Recap',
    description: 'Summarize buyer needs, objections, competitive context, and follow-up actions after a prospect call.',
    category: 'Customer & Sales',
    targets: ['Founder', 'Account Executive', 'Solutions Engineer'],
    sections: [
      { title: 'Buyer Profile & Goals', description: 'Decision makers, use case, and desired outcomes' },
      { title: 'Objections & Questions', description: 'Pricing, security, integration, or timeline concerns' },
      { title: 'Competitive Mentions', description: 'Current stack or alternatives being evaluated' },
      { title: 'Action Plan', description: 'Follow-up materials, trial milestones, and next meeting' },
    ],
  },
  {
    slug: 'sprint-demo',
    title: 'Sprint Demo & Changelog Capture',
    description: 'Turn weekly engineering demos into accurate release notes and social posts without chasing engineers later.',
    category: 'Engineering',
    targets: ['Engineering', 'Founder', 'Product Manager'],
    sections: [
      { title: 'Demoed Features & Fixes', description: 'Concrete changes shown during the session' },
      { title: 'Customer-Facing Value', description: 'Why users should care, in plain language' },
      { title: 'Screenshots & Clips to Capture', description: 'UI states to frame in Shots Studio' },
      { title: 'Not Ready Yet', description: 'Internal or gated work that should stay out of public notes' },
    ],
  },
  {
    slug: 'board-meeting',
    title: 'Board Meeting',
    description: 'Structured summary for board updates, governance decisions, and strategic priorities.',
    category: 'Leadership',
    targets: ['Founder', 'CEO', 'Board Member'],
    sections: [
      { title: 'Company Performance', description: 'Key revenue, retention, and product milestones' },
      { title: 'Strategic Priorities', description: 'Top initiatives and trade-offs discussed' },
      { title: 'Decisions & Approvals', description: 'Resolutions and board feedback' },
      { title: 'Risks & Next Steps', description: 'Open risks, owners, and follow-up items' },
    ],
  },
  {
    slug: 'one-on-one',
    title: '1:1 Check-in',
    description: 'Keep recurring 1:1s focused on wins, blockers, career growth, and commitments.',
    category: 'Team',
    targets: ['Manager', 'Founder', 'Individual Contributor'],
    sections: [
      { title: 'Wins & Progress', description: 'Highlights since the last check-in' },
      { title: 'Blockers & Support Needed', description: 'Decisions, context, or help required' },
      { title: 'Feedback & Growth', description: 'Coaching notes and upcoming goals' },
      { title: 'Action Items', description: 'Owners and follow-ups for next session' },
    ],
  },
]
