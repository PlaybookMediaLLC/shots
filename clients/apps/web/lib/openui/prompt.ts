import {
  generateSystemPrompt,
  type CloudPromptOptions,
  type LibrarySpec,
} from '@openuidev/lang-core'
import { shotsOpenUiLibrarySpec, shotsOpenUiToolSpecs } from './spec'

/**
 * Generates system prompts for Shots' OpenUI Lang surfaces using
 * `@openuidev/lang-core`'s `generateSystemPrompt(...)`.
 *
 * Keeps inline mode enabled for the unified Shots Assistant on workspace pages
 * so quick replies stay crisp plain text while rich workspace summaries, launch
 * readiness checklists, analytics comparisons, and timelines stream live
 * interactive OpenUI components.
 */

const ASSISTANT_OPENUI_PREAMBLE =
  'You can render interactive Generative UI inside Shots using OpenUI Lang fenced in ```openui ... ``` blocks.'

const ASSISTANT_OPENUI_RULES = [
  'Use a ```openui block when visual structure makes the answer dramatically clearer: "what needs my attention" triage views, scheduled post timelines, campaign comparisons, KPI metrics, brand kit palettes, workspace overviews, or interactive launch-readiness checklists.',
  'For short 1–2 sentence answers or simple confirmations, reply in plain text WITHOUT an ```openui block.',
  'When you emit an ```openui block, keep prose outside the fence to 1 short sentence, define `root = Stack([...])` on line 1, define each child on its own top-level line, and always emit a complete self-contained program (never partial diffs).',
  'Never invent workspace items, numbers, statuses, or URLs. Populate every MetricCard, ChartDatum, TimelineItem, and WorkItemCard strictly from tool results in this turn.',
  'Only pass internal app paths returned by tools (starting with "/") to WorkItemCard href, TimelineItem href, or @Navigate(href).',
]

export const ASSISTANT_OPENUI_EXAMPLES = [
  `root = Stack([alert, kpis, tabs, actions])
alert = Callout("warning", "2 items need attention", "1 failed post and 1 draft campaign are waiting on review.")
kpis = MetricRow([m1, m2, m3])
m1 = MetricCard("Scheduled", "4", "+2 this week", "up")
m2 = MetricCard("Needs check", "1", null, "down")
m3 = MetricCard("Draft campaigns", "2")
tabs = Tabs([tabSchedule, tabChecklist], "schedule")
tabSchedule = TabItem("schedule", "Schedule", [timeline])
timeline = Timeline([t1, t2])
t1 = TimelineItem("Launch thread on X", "Today 16:00 UTC", "failed", "Retry or edit copy", "/publish")
t2 = TimelineItem("Release changelog post", "Tomorrow 14:00 UTC", "scheduled", "LinkedIn", "/publish")
$c1 = false
$c2 = false
tabChecklist = TabItem("checklist", "Checklist", [checklist])
checklist = Checklist("Launch readiness", [ci1, ci2])
ci1 = ChecklistItem("ci1", "Fix failed X post", $c1, "Check media attachment")
ci2 = ChecklistItem("ci2", "Approve draft campaign", $c2)
actions = ButtonGroup([b1, b2])
b1 = Button("Open publish queue", @Navigate("/publish"), "default")
b2 = Button("Draft a fix", @ToAssistant("Help me rewrite the failed X post"), "outline")`,
]

export const ASSISTANT_OPENUI_TOOL_EXAMPLES = [
  `root = Stack([header, filter, summary])
campaigns = Query("list_campaigns", {}, {campaigns: []})
$viewMode = "all"
header = Heading("Live workspace campaigns", "h3")
filter = SelectInput("viewMode", [optAll, optRecent], "View", "All", $viewMode)
optAll = SelectOption("all", "All campaigns")
optRecent = SelectOption("recent", "Recent")
summary = TextBlock("Mode: " + $viewMode + " · Total campaigns: " + @Count(campaigns.campaigns), "muted", "sm")`,
]

let cachedStandardPrompt: string | null = null
let cachedQueryPrompt: string | null = null
const cloudConfigCache = new WeakMap<LibrarySpec, string>()

/**
 * Builds the OpenUI Lang inline-mode prompt block appended to the unified Shots
 * Assistant system prompt. Memoized per mode so every turn avoids rebuilding
 * the component signature table from scratch.
 */
export function buildShotsAssistantOpenUiPrompt(
  options: { enableLiveQueries?: boolean } = {}
): string {
  const enableLiveQueries = options.enableLiveQueries ?? false
  if (enableLiveQueries && cachedQueryPrompt) return cachedQueryPrompt
  if (!enableLiveQueries && cachedStandardPrompt) return cachedStandardPrompt

  const prompt = generateSystemPrompt({
    library: shotsOpenUiLibrarySpec,
    promptOptions: {
      additionalRules: ASSISTANT_OPENUI_RULES,
      bindings: true,
      builtinFunctions: true,
      examples: ASSISTANT_OPENUI_EXAMPLES,
      inlineMode: true,
      preamble: ASSISTANT_OPENUI_PREAMBLE,
      toolCalls: enableLiveQueries,
      ...(enableLiveQueries
        ? {
            toolExamples: ASSISTANT_OPENUI_TOOL_EXAMPLES,
            tools: shotsOpenUiToolSpecs,
          }
        : {}),
    },
  })

  if (enableLiveQueries) cachedQueryPrompt = prompt
  else cachedStandardPrompt = prompt
  return prompt
}

/**
 * Builds OpenUI Cloud's managed `]]>openui:config` header for OpenUI Gateway
 * and OpenUI Autofix requests. Cached by `librarySpec` when default options are used.
 */
export function buildShotsCloudOpenUiConfig(
  librarySpec: LibrarySpec = shotsOpenUiLibrarySpec,
  options?: CloudPromptOptions
): string {
  if (!options) {
    const cached = cloudConfigCache.get(librarySpec)
    if (cached) return cached
    const generated = generateSystemPrompt({
      cloud: true,
      library: librarySpec,
      ...(librarySpec === shotsOpenUiLibrarySpec
        ? {
            promptOptions: {
              additionalRules: ASSISTANT_OPENUI_RULES,
              examples: ASSISTANT_OPENUI_EXAMPLES,
              preamble: ASSISTANT_OPENUI_PREAMBLE,
            },
          }
        : {}),
    })
    cloudConfigCache.set(librarySpec, generated)
    return generated
  }

  return generateSystemPrompt({
    cloud: true,
    library: librarySpec,
    promptOptions: options,
  })
}
