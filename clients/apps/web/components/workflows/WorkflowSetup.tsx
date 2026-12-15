'use client'

import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { CheckCircleIcon } from '@phosphor-icons/react/dist/ssr/CheckCircle'
import Link from 'next/link'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { Group, Pill, Row, Section } from '@/components/platform-ui'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useGitHubConnections } from '@/components/workspace/GitHubConnections'
import { getErrorMessage } from '@/components/workspace/settings-client'
import type { AutomationOverview } from '@/lib/api/contracts/release-automation'
import { useTRPC, useTRPCClient } from '@/lib/trpc/react'
import { connectedSources } from '@/lib/workflows/actions'
import type { WorkflowTemplateId } from '@/lib/workflows/templates'
import { resolveAutomateWizardState, WIZARD_TEMPLATE_CHOICES } from '@/lib/workflows/wizard'

/**
 * Single linear guided wizard for Automate setup:
 * Step 1: Connect repo -> Step 2: Choose trigger & template -> Step 3: Turn on.
 */
export function AutomateWizard({
  canManage,
  onActivated,
  overview,
}: {
  canManage: boolean
  onActivated?: () => void
  overview: AutomationOverview
}) {
  const trpcClient = useTRPCClient()
  const github = useGitHubConnections(canManage)
  const [selectedTemplate, setSelectedTemplate] = useState<WorkflowTemplateId>('release-launch')
  const [activating, setActivating] = useState(false)
  const [activateError, setActivateError] = useState<string | null>(null)

  const watchedRepos = connectedSources(overview)
  const workflows = overview.definitions.filter((definition) => !definition.archived)
  const activeWorkflows = workflows.filter((definition) => definition.enabled)
  const firstDraft = workflows.find((definition) => !definition.enabled) ?? null
  const githubConnected =
    watchedRepos.length > 0 ||
    Boolean(github.data?.connections.some(({ status }) => status === 'ACTIVE'))

  const wizard = resolveAutomateWizardState({
    activeWorkflowCount: activeWorkflows.length,
    githubConnected,
    watchedRepoCount: watchedRepos.length,
    workflowCount: workflows.length,
  })

  async function turnOnDraft() {
    if (!firstDraft || activating || firstDraft.issues.length > 0) return
    setActivating(true)
    setActivateError(null)
    try {
      await trpcClient.releaseAutomation.activate.mutate({
        id: firstDraft.id,
        revision: firstDraft.revision,
      })
      onActivated?.()
    } catch (error) {
      setActivateError(getErrorMessage(error))
    } finally {
      setActivating(false)
    }
  }

  return (
    <Section
      actions={
        <Pill tone={wizard.allDone ? 'green' : 'blue'}>
          {wizard.allDone ? 'Active' : `Step ${wizard.activeStepNumber} of 3`}
        </Pill>
      }
      description={
        <>
          Turn a published release, a merged pull request, or a production deployment into campaign
          drafts for review.{' '}
          <Link className="underline" href="/docs/automate" rel="noopener" target="_blank">
            Read the guide
          </Link>
        </>
      }
      title={workflows.length ? 'Finish setting up' : 'Set up your first workflow'}
    >
      <div className="grid gap-4" data-testid="automate-wizard">
        {/* Horizontal progress strip: Connect repo -> Choose trigger & template -> Turn on */}
        <ol
          aria-label="Workflow setup steps"
          className="grid gap-2 rounded-xl border border-border bg-foreground/[0.02] p-3 md:grid-cols-3"
        >
          {wizard.steps.map((step) => (
            <li
              aria-current={step.active ? 'step' : undefined}
              className={
                step.active
                  ? 'flex items-start gap-2.5 rounded-lg border border-foreground/20 bg-background p-3'
                  : 'flex items-start gap-2.5 rounded-lg p-3'
              }
              key={step.id}
            >
              {step.done ? (
                <CheckCircleIcon
                  aria-hidden="true"
                  className="mt-0.5 shrink-0 text-emerald-600 dark:text-emerald-400"
                  size={18}
                  weight="fill"
                />
              ) : (
                <span
                  aria-hidden="true"
                  className={
                    step.active
                      ? 'mt-0.5 grid size-5 shrink-0 place-items-center rounded-full bg-foreground text-[0.6875rem] font-semibold text-background tabular-nums'
                      : 'mt-0.5 grid size-5 shrink-0 place-items-center rounded-full bg-foreground/[0.08] text-[0.6875rem] font-medium text-muted-foreground tabular-nums'
                  }
                >
                  {step.stepNumber}
                </span>
              )}
              <div className="min-w-0">
                <p
                  className={
                    step.active
                      ? 'text-sm font-medium text-foreground'
                      : 'text-sm text-muted-foreground'
                  }
                >
                  {step.title}
                </p>
                <p className="mt-0.5 text-xs text-muted-foreground">{step.description}</p>
              </div>
            </li>
          ))}
        </ol>

        <Group>
          {/* Step 1: Connect repo */}
          <Row
            description={
              watchedRepos.length > 0
                ? `Watching ${watchedRepos.map((repo) => repo.name).join(', ')}.`
                : githubConnected
                  ? 'GitHub is connected. Pick the repository Shots should watch.'
                  : 'Connect your GitHub account and choose a repository to watch.'
            }
            label="1. Connect repo"
            layout="inline"
          >
            {canManage ? (
              <ButtonLink
                href="/workflows/sources"
                size="sm"
                variant={wizard.activeStepNumber === 1 ? 'default' : 'outline'}
              >
                {watchedRepos.length > 0
                  ? 'Manage repositories'
                  : githubConnected
                    ? 'Watch a repository'
                    : 'Connect GitHub'}
              </ButtonLink>
            ) : (
              <span className="text-xs text-muted-foreground">Owner or admin required</span>
            )}
          </Row>

          {/* Step 2: Choose trigger & template */}
          <Row
            description="Pick what event starts your release drafts. You can customize every step afterward."
            label="2. Choose trigger & template"
            layout="stacked"
          >
            <div
              aria-label="Workflow templates"
              className="grid w-full gap-2.5 md:grid-cols-3"
              role="group"
            >
              {WIZARD_TEMPLATE_CHOICES.map((choice) => {
                const selected = selectedTemplate === choice.id
                return (
                  <Button
                    aria-pressed={selected}
                    className={
                      selected
                        ? 'flex h-auto flex-col items-start gap-1 rounded-xl border border-foreground bg-foreground/[0.04] p-3.5 text-left whitespace-normal'
                        : 'flex h-auto flex-col items-start gap-1 rounded-xl border border-border bg-background p-3.5 text-left whitespace-normal hover:bg-foreground/[0.02]'
                    }
                    data-testid={`wizard-template-${choice.id}`}
                    key={choice.id}
                    onClick={() => setSelectedTemplate(choice.id)}
                    size={null}
                    type="button"
                    variant="custom"
                  >
                    <span className="text-[0.6875rem] font-medium tracking-wide text-muted-foreground uppercase">
                      {choice.triggerLabel}
                    </span>
                    <span className="text-sm font-medium text-foreground">{choice.title}</span>
                    <span className="text-xs font-normal text-muted-foreground">
                      {choice.summary}
                    </span>
                  </Button>
                )
              })}
            </div>
            {canManage ? (
              <div className="flex flex-wrap items-center gap-2 pt-1">
                <ButtonLink
                  data-testid="wizard-continue-template"
                  href={`/workflows/new?template=${encodeURIComponent(selectedTemplate)}`}
                  size="sm"
                  variant={wizard.activeStepNumber === 2 ? 'default' : 'outline'}
                >
                  Continue with template
                </ButtonLink>
                <ButtonLink href="/workflows/new" size="sm" variant="ghost">
                  Browse all templates
                </ButtonLink>
              </div>
            ) : null}
          </Row>

          {/* Step 3: Turn on */}
          <Row
            description={
              firstDraft
                ? `Draft "${firstDraft.name}" is ready. Review its settings or turn it on now.`
                : 'Once your template is saved as a draft, turn it on here so future releases draft automatically.'
            }
            label="3. Turn on"
            layout="inline"
          >
            {canManage && firstDraft ? (
              <div className="flex flex-wrap items-center gap-2">
                <ButtonLink href={`/workflows/${firstDraft.id}`} size="sm" variant="outline">
                  Review workflow
                </ButtonLink>
                {overview.executorAvailable ? (
                  <Button
                    disabled={activating || firstDraft.issues.length > 0}
                    onClick={() => void turnOnDraft()}
                    size="sm"
                    title={
                      firstDraft.issues.length > 0
                        ? 'Open Review workflow to finish required settings first.'
                        : undefined
                    }
                    type="button"
                  >
                    {activating ? 'Turning on…' : 'Turn on'}
                  </Button>
                ) : null}
              </div>
            ) : (
              <span className="text-xs text-muted-foreground">
                {workflows.length > 0 ? 'Active' : 'Waiting for step 2'}
              </span>
            )}
          </Row>
        </Group>

        {activateError ? (
          <Alert variant="destructive">
            <AlertDescription>{activateError}</AlertDescription>
          </Alert>
        ) : null}
      </div>
    </Section>
  )
}

/**
 * Compact next-step strip for `/workflows` (`WorkflowsDashboard`), pointing to
 * the single linear guided wizard on `/workflows/overview` so setup is never
 * duplicated across two screens.
 */
export function WorkflowSetup({ overview }: { overview: AutomationOverview }) {
  const workflows = overview.definitions.filter((definition) => !definition.archived)
  if (workflows.some((definition) => definition.enabled)) return null
  const watched = connectedSources(overview).length
  const nextLabel =
    watched === 0
      ? 'Connect a repository and pick a trigger template to turn on your first workflow.'
      : workflows.length === 0
        ? 'Your repository is ready — pick a trigger template to draft your first workflow.'
        : 'Your workflow draft is ready — open the guided setup to review and turn it on.'
  return (
    <div
      className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-foreground/[0.025] px-4 py-3"
      data-testid="workflow-setup-banner"
    >
      <p className="text-sm text-foreground">{nextLabel}</p>
      <ButtonLink href="/workflows/overview" size="sm">
        Open guided setup
      </ButtonLink>
    </div>
  )
}

/** Until a repository is watched, the setup wizard's next step is the main action, not this. */
export function WorkflowsPageAction() {
  const trpc = useTRPC()
  const overview = useQuery(
    trpc.releaseAutomation.overview.queryOptions(undefined, { staleTime: 60_000 })
  )
  const needsRepository = overview.data && connectedSources(overview.data).length === 0
  return (
    <ButtonLink href="/workflows/new" variant={needsRepository ? 'outline' : 'default'}>
      New workflow
    </ButtonLink>
  )
}
