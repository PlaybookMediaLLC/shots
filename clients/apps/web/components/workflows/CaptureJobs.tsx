'use client'

import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Group, Pill, Row, Section } from '@/components/platform-ui'
import { Button } from '@/components/ui/button'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import type { CaptureJob, CaptureRecipe } from '@/lib/api/contracts/capture'
import { captureFailureMessage } from '@/lib/tenant/surface-freshness'
import { useTRPC, useTRPCClient } from '@/lib/trpc/react'
import {
  CAPTURE_JOB_PHASE,
  CAPTURE_RUNTIME_PROVIDERS,
  captureJobFrames,
  captureJobOpen,
  captureNavigationSummary,
} from '@/lib/workflows/capture'
import { CaptureError, CaptureFrameList, useCaptureAction } from './capture-ui'
import { relativeTime } from './workflow-ui'

const KIND: Record<CaptureJob['kind'], string> = {
  agent: 'From a workflow',
  deployment: 'After a deployment',
  manual: 'Requested',
  test: 'Test',
}

const RUBRIC_LABELS: Record<string, string> = {
  authenticated_app_visible: 'Authenticated UI',
  clean_unclipped_layout: 'Clean layout',
  no_error_or_bot_challenge: 'No errors/WAF',
  no_exposed_secrets_or_pii: 'Zero PII/secrets',
  no_loading_spinner_or_skeleton: 'Loaded',
  shows_target_release_change: 'Matches release',
}

function JobQualityDisclosure({ jobId }: { jobId: string }) {
  const trpc = useTRPC()
  const [opened, setOpened] = useState(false)
  const reportQuery = useQuery(
    trpc.capture.jobQualityReports.queryOptions({ id: jobId }, { enabled: opened })
  )
  const latest = reportQuery.data?.reports?.[0]

  return (
    <Disclosure onOpenChange={setOpened} open={opened}>
      <DisclosureTrigger className="mt-1 text-xs font-medium text-muted-foreground hover:text-foreground">
        Quality &amp; PII verification report
      </DisclosureTrigger>
      <DisclosureContent className="mt-2 space-y-2 rounded-md border bg-muted/20 p-3 text-xs">
        {reportQuery.isLoading ? (
          <p className="text-muted-foreground">Loading quality report…</p>
        ) : !latest ? (
          <p className="text-muted-foreground">No quality verification report recorded yet.</p>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-1.5">
              <Pill tone={latest.passed ? 'green' : 'red'}>
                {latest.passed ? 'Passed' : 'Blocked'}
              </Pill>
              <Pill tone={latest.pixelBlankPass ? 'green' : 'red'}>
                {latest.pixelBlankPass ? 'Non-blank' : 'Blank frame'}
              </Pill>
              <Pill tone={latest.brokenImagesPass ? 'green' : 'yellow'}>
                {latest.brokenImagesPass ? 'Images loaded' : 'Broken images'}
              </Pill>
              <Pill tone={latest.piiFindings.length === 0 ? 'green' : 'red'}>
                {latest.piiFindings.length === 0
                  ? 'Zero PII/secrets'
                  : `PII: ${latest.piiFindings.join(', ')}`}
              </Pill>
              {typeof latest.baselineDiffRatio === 'number' ? (
                <Pill tone="blue">Visual delta: {Math.round(latest.baselineDiffRatio * 100)}%</Pill>
              ) : null}
              {latest.httpErrorCount > 0 ? (
                <Pill tone="yellow">{latest.httpErrorCount} HTTP errors</Pill>
              ) : null}
            </div>
            {latest.vlmRubric && Object.keys(latest.vlmRubric).length > 0 ? (
              <div className="flex flex-wrap gap-1.5 pt-1">
                {Object.entries(latest.vlmRubric).map(([key, val]) => (
                  <Pill key={key} tone={val ? 'green' : 'red'}>
                    {RUBRIC_LABELS[key] ?? key}: {val ? 'Pass' : 'Fail'}
                  </Pill>
                ))}
              </div>
            ) : null}
            {latest.failureReasons.length > 0 ? (
              <p className="text-destructive">Reasons: {latest.failureReasons.join(', ')}</p>
            ) : null}
          </>
        )}
      </DisclosureContent>
    </Disclosure>
  )
}

function JobRow({
  canManage,
  job,
  onChanged,
  recipe,
}: {
  canManage: boolean
  job: CaptureJob
  onChanged: () => Promise<void>
  recipe?: CaptureRecipe
}) {
  const client = useTRPCClient()
  const { busy, error, run } = useCaptureAction()
  const motionAction = useCaptureAction()
  const [queuedClipAssetId, setQueuedClipAssetId] = useState<string | null>(null)
  const phase = CAPTURE_JOB_PHASE[job.phase]
  const navigation = captureNavigationSummary(job)
  const cancel = () =>
    run(async () => {
      await client.capture.cancelJob.mutate({ id: job.id })
      await onChanged()
    })
  const generateMotionClip = () =>
    motionAction.run(async () => {
      const res = await client.capture.requestMotionClip.mutate({ id: job.id })
      setQueuedClipAssetId(res.assetId)
      await onChanged()
    })
  const frames = captureJobFrames(job)
  const clipAssetId = job.motionClipAssetId ?? queuedClipAssetId
  return (
    <Row>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-ui-lg text-foreground">
              {recipe?.name ?? 'Recipe'} · version {job.recipeVersion}
            </h3>
            <Pill tone={phase.tone}>{phase.label}</Pill>
            {frames.length > 1 ? <Pill>{frames.length}-shot sequence</Pill> : null}
            {job.targetOriginOverride ? <Pill tone="blue">PR preview</Pill> : null}
            {clipAssetId ? <Pill tone="green">MP4 clip linked</Pill> : null}
          </div>
          <p className="text-xs text-muted-foreground">
            {KIND[job.kind]} · {relativeTime(job.createdAt)}
            {job.targetOriginOverride ? ` · ${job.targetOriginOverride}` : ''}
          </p>
          {job.attemptHistory?.length ? (
            <ol aria-label="Capture attempts" className="space-y-1 text-xs text-muted-foreground">
              {job.attemptHistory.map((attempt) => (
                <li key={attempt.attemptNumber}>
                  Attempt {attempt.attemptNumber} ·{' '}
                  {attempt.provider === 'unknown'
                    ? 'Provider unknown'
                    : CAPTURE_RUNTIME_PROVIDERS[attempt.provider]}{' '}
                  · {attempt.status.toLowerCase()}
                  {attempt.failureStage ? ` during ${attempt.failureStage}` : ''}
                  {attempt.cacheHit ? ' · Replayed saved route' : ''}
                  {attempt.failureCode ? ` · ${captureFailureMessage(attempt.failureCode)}` : ''}
                </li>
              ))}
            </ol>
          ) : null}
          {job.failureCode && job.attemptHistory?.at(-1)?.failureCode !== job.failureCode ? (
            <p className="text-sm text-muted-foreground">
              {captureFailureMessage(job.failureCode)}
            </p>
          ) : null}
          {job.releaseChange ? (
            <p className="text-sm text-muted-foreground">Steered to show: {job.releaseChange}</p>
          ) : null}
          {navigation ? <p className="text-sm text-muted-foreground">{navigation}</p> : null}
          <CaptureFrameList compact frames={frames} name={recipe?.name ?? 'screen'} />
          {clipAssetId ? (
            <p className="text-xs text-muted-foreground">
              Launch clip:{' '}
              <a
                className="underline hover:text-foreground"
                href={`/api/v1/assets/${encodeURIComponent(clipAssetId)}/content`}
                rel="noopener noreferrer"
                target="_blank"
              >
                Open MP4 clip
              </a>
            </p>
          ) : null}
          {job.phase === 'SUCCEEDED' || job.phase === 'FAILED' ? (
            <JobQualityDisclosure jobId={job.id} />
          ) : null}
          <CaptureError message={error ?? motionAction.error} />
        </div>
        <div className="flex flex-wrap gap-2">
          {canManage && job.phase === 'SUCCEEDED' && !clipAssetId ? (
            <Button
              disabled={motionAction.busy}
              onClick={() => void generateMotionClip()}
              size="sm"
              type="button"
              variant="outline"
            >
              {motionAction.busy ? 'Queueing clip…' : 'Generate launch clip (MP4)'}
            </Button>
          ) : null}
          {canManage && captureJobOpen(job.phase) ? (
            <Button
              disabled={busy}
              onClick={() => void cancel()}
              size="sm"
              type="button"
              variant="outline"
            >
              {busy ? 'Cancelling…' : 'Cancel'}
            </Button>
          ) : null}
        </div>
      </div>
    </Row>
  )
}

/** Recent capture jobs; the backend returns the 50 newest. */
export function CaptureJobs({
  canManage,
  jobs,
  onChanged,
  recipes,
}: {
  canManage: boolean
  jobs: CaptureJob[]
  onChanged: () => Promise<void>
  recipes: CaptureRecipe[]
}) {
  return (
    <Section title="Recent captures">
      {jobs.length === 0 ? (
        <p className="text-sm text-muted-foreground">Nothing has been captured yet.</p>
      ) : (
        <Group>
          {jobs.map((job) => (
            <JobRow
              canManage={canManage}
              job={job}
              key={job.id}
              onChanged={onChanged}
              recipe={recipes.find((recipe) => recipe.id === job.recipeId)}
            />
          ))}
        </Group>
      )}
    </Section>
  )
}
