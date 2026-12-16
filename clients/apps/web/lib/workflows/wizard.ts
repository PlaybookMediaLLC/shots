import type { WorkflowTemplateId } from '@/lib/workflows/templates'

/**
 * Linear 3-step guided setup state for Automate:
 * 1. Connect repo -> 2. Choose trigger & template -> 3. Turn on.
 */

export type AutomateWizardStepId = 'connect-repo' | 'choose-template' | 'turn-on'

export type AutomateWizardStep = {
  id: AutomateWizardStepId
  stepNumber: 1 | 2 | 3
  title: string
  description: string
  done: boolean
  active: boolean
}

export type AutomateWizardSummary = {
  activeStepNumber: 1 | 2 | 3
  allDone: boolean
  steps: AutomateWizardStep[]
}

export type WizardTemplateChoice = {
  id: WorkflowTemplateId
  triggerLabel: string
  title: string
  summary: string
}

/** The three primary release triggers surfaced in the linear Automate wizard. */
export const WIZARD_TEMPLATE_CHOICES: readonly WizardTemplateChoice[] = [
  {
    id: 'release-launch',
    triggerLabel: 'GitHub release',
    title: 'Product launch from a GitHub release',
    summary: 'Drafts a campaign and channel posts whenever you publish a stable release.',
  },
  {
    id: 'feature-announcement',
    triggerLabel: 'Merged pull request',
    title: 'Feature announcement from a merged pull request',
    summary: 'Turns feature pull requests merged to your main branch into review-ready drafts.',
  },
  {
    id: 'deployment-marketing',
    triggerLabel: 'Production deployment',
    title: 'Deployment-driven marketing',
    summary: 'Captures updated product screens and drafts launch copy after production deploys.',
  },
] as const

/** Compute which of the 3 linear Automate setup steps is active from live workspace state. */
export function resolveAutomateWizardState(input: {
  githubConnected: boolean
  watchedRepoCount: number
  workflowCount: number
  activeWorkflowCount: number
}): AutomateWizardSummary {
  const repoReady = input.watchedRepoCount > 0
  const templateReady = input.workflowCount > 0
  const activeReady = input.activeWorkflowCount > 0

  const activeStepNumber: 1 | 2 | 3 = !repoReady ? 1 : !templateReady ? 2 : 3

  const steps: AutomateWizardStep[] = [
    {
      id: 'connect-repo',
      stepNumber: 1,
      title: 'Connect repo',
      description: repoReady
        ? `${input.watchedRepoCount} ${input.watchedRepoCount === 1 ? 'repository' : 'repositories'} watched`
        : input.githubConnected
          ? 'GitHub is connected — pick a repository to watch.'
          : 'Connect GitHub and pick the repository you ship from.',
      done: repoReady,
      active: !activeReady && activeStepNumber === 1,
    },
    {
      id: 'choose-template',
      stepNumber: 2,
      title: 'Choose trigger & template',
      description: templateReady
        ? `${input.workflowCount} ${input.workflowCount === 1 ? 'workflow' : 'workflows'} drafted`
        : 'Pick the event that starts your campaign drafts.',
      done: templateReady,
      active: !activeReady && activeStepNumber === 2,
    },
    {
      id: 'turn-on',
      stepNumber: 3,
      title: 'Turn on',
      description: activeReady
        ? `${input.activeWorkflowCount} active`
        : 'Review your draft workflow and turn it on.',
      done: activeReady,
      active: !activeReady && activeStepNumber === 3,
    },
  ]

  return {
    activeStepNumber,
    allDone: activeReady,
    steps,
  }
}
