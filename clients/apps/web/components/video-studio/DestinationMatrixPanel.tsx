'use client'

import * as React from 'react'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import {
  VIDEO_PLACEMENTS,
  analyzePlacementCompatibility,
  tieredLimitSummary,
  type SourceVideoFacts,
  type VideoPlacementId,
} from '@/lib/video-studio/compatibility'
import { formatBytes as formatByteSize } from '@/lib/image-tools/format'
import type { AccountStanding } from '@/lib/write/capabilities'
import type { DraftChannel } from '@/lib/write/document'

function formatBytes(bytes: number | null): string {
  return bytes === null ? 'N/A' : formatByteSize(bytes)
}

export interface DestinationMatrixPanelProps {
  selectedPlacements: readonly VideoPlacementId[]
  onTogglePlacement: (id: VideoPlacementId) => void
  facts: SourceVideoFacts | null
  hasCoverSelected: boolean
  standingsByChannel?: Partial<Record<DraftChannel, AccountStanding>>
}

/**
 * Interactive 11-platform / 15-placement compatibility matrix showing mandatory
 * blockers vs quality recommendations, transparent proposed changes, and the
 * 3-tier limit ceiling (Browser vs Shots Storage vs Provider).
 */
export function DestinationMatrixPanel({
  selectedPlacements,
  onTogglePlacement,
  facts,
  hasCoverSelected,
  standingsByChannel,
}: DestinationMatrixPanelProps) {
  const reports = React.useMemo(
    () =>
      VIDEO_PLACEMENTS.map((placement) => ({
        placement,
        limits: tieredLimitSummary(placement.id, standingsByChannel?.[placement.channel]),
        report: facts
          ? analyzePlacementCompatibility(placement.id, facts, {
              standing: standingsByChannel?.[placement.channel],
              hasCoverSelected,
            })
          : null,
      })),
    [facts, hasCoverSelected, standingsByChannel]
  )

  return (
    <div className="grid w-full gap-4" data-testid="video-destination-matrix">
      <div className="grid gap-3 rounded-xl border border-border/70 bg-card/70 p-4 text-xs sm:grid-cols-3">
        <div className="grid gap-0.5">
          <div className="text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
            Browser engine
          </div>
          <div className="font-semibold text-foreground tabular-nums">
            Up to 1 GB <span className="font-normal text-muted-foreground">(WORKERFS)</span>
          </div>
          <div className="text-[11px] text-muted-foreground">400 MB memory fallback</div>
        </div>
        <div className="grid gap-0.5 border-t border-border/50 pt-2.5 sm:border-t-0 sm:border-s sm:pt-0 sm:ps-4">
          <div className="text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
            Shots storage
          </div>
          <div className="font-semibold text-foreground tabular-nums">
            Up to 512 MiB <span className="font-normal text-muted-foreground">multipart</span>
          </div>
          <div className="text-[11px] text-muted-foreground">Preserves untouched original</div>
        </div>
        <div className="grid gap-0.5 border-t border-border/50 pt-2.5 sm:border-t-0 sm:border-s sm:pt-0 sm:ps-4">
          <div className="text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
            Provider rules
          </div>
          <div className="font-semibold text-foreground">Per-destination &amp; account</div>
          <div className="text-[11px] text-muted-foreground">
            Checked against shared limits.json
          </div>
        </div>
      </div>

      <div className="grid gap-3 xl:grid-cols-2">
        {reports.map(({ placement, limits, report }) => {
          const checked = selectedPlacements.includes(placement.id)
          const unsupported = !placement.supportsVideo
          const status = report?.status ?? (unsupported ? 'unsupported' : 'compatible')

          return (
            <div
              className="group flex flex-col justify-between rounded-xl border border-border/70 bg-card/60 p-4 transition-all hover:border-border hover:bg-card data-[selected=true]:border-primary/70 data-[selected=true]:bg-card data-[selected=true]:ring-1 data-[selected=true]:ring-primary/20 data-[unsupported=true]:bg-muted/20 data-[unsupported=true]:opacity-75"
              data-placement={placement.id}
              data-selected={checked || undefined}
              data-unsupported={unsupported || undefined}
              key={placement.id}
            >
              <div className="grid gap-3">
                <div className="flex items-start justify-between gap-3">
                  <div className="flex items-start gap-3">
                    <Checkbox
                      checked={checked}
                      className="mt-0.5"
                      disabled={unsupported}
                      id={`placement-${placement.id}`}
                      onCheckedChange={() => onTogglePlacement(placement.id)}
                    />
                    <div className="grid gap-1">
                      <Label
                        className="cursor-pointer text-sm leading-snug font-semibold text-foreground"
                        htmlFor={`placement-${placement.id}`}
                      >
                        {placement.label}
                      </Label>
                      <p className="text-xs leading-relaxed text-muted-foreground">
                        {placement.apiNote}
                      </p>
                    </div>
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-1.5 ps-7">
                  <Badge className="font-mono text-[11px] tabular-nums" variant="outline">
                    {placement.recommendedAspect}
                  </Badge>
                  {limits.effectiveMaxBytes ? (
                    <Badge className="font-mono text-[11px] tabular-nums" variant="outline">
                      ≤ {formatBytes(limits.effectiveMaxBytes)}
                    </Badge>
                  ) : null}
                  {placement.requiresCover ? (
                    <Badge
                      className={
                        hasCoverSelected
                          ? 'border-emerald-500/30 bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                          : undefined
                      }
                      variant={hasCoverSelected ? 'outline' : 'destructive'}
                    >
                      {hasCoverSelected ? 'Cover ready' : 'Cover required'}
                    </Badge>
                  ) : null}
                  {placement.captions ? (
                    <Badge
                      className="border-sky-500/30 bg-sky-500/15 text-sky-700 dark:text-sky-300"
                      variant="outline"
                    >
                      Native {placement.captions.formats.includes('text/vtt') ? 'VTT' : 'SRT'}
                    </Badge>
                  ) : null}
                  {unsupported ? (
                    <Badge variant="destructive">Unsupported</Badge>
                  ) : report ? (
                    <Badge
                      className={
                        report.blockers.length > 0
                          ? undefined
                          : status === 'needs_changes'
                            ? 'border-amber-500/35 bg-amber-500/15 text-amber-700 dark:text-amber-300'
                            : 'border-emerald-500/35 bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                      }
                      variant={report.blockers.length > 0 ? 'destructive' : 'outline'}
                    >
                      {report.blockers.length > 0
                        ? `${report.blockers.length} blocker${report.blockers.length === 1 ? '' : 's'}`
                        : status === 'needs_changes'
                          ? 'Changes proposed'
                          : 'Ready'}
                    </Badge>
                  ) : null}
                </div>
              </div>

              {report && (report.blockers.length > 0 || report.recommendations.length > 0) ? (
                <div className="mt-3 grid gap-2 ps-7 text-xs">
                  {report.blockers.map((finding, idx) => (
                    <Alert className="rounded-lg py-2" key={`b-${idx}`} variant="destructive">
                      <AlertTitle className="text-xs font-semibold">
                        Blocker ({finding.tier})
                      </AlertTitle>
                      <AlertDescription className="text-xs leading-relaxed">
                        {finding.message}
                        {finding.proposedAction ? ` — ${finding.proposedAction}` : ''}
                      </AlertDescription>
                    </Alert>
                  ))}
                  {report.recommendations.map((rec, idx) => (
                    <div
                      className="rounded-lg border border-border/60 bg-muted/35 px-3 py-2 leading-relaxed text-muted-foreground"
                      key={`r-${idx}`}
                    >
                      <span className="font-medium text-foreground">Recommendation:</span>{' '}
                      {rec.message}
                    </div>
                  ))}
                  {checked && report.proposedChanges.length > 0 ? (
                    <div className="rounded-lg border border-primary/30 bg-primary/10 px-3 py-2 leading-relaxed text-foreground">
                      <span className="font-medium">Proposed changes before encoding:</span>{' '}
                      {report.proposedChanges.join(' · ')}
                    </div>
                  ) : null}
                </div>
              ) : null}
            </div>
          )
        })}
      </div>
    </div>
  )
}
