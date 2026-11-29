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
    <div className="grid gap-4" data-testid="video-destination-matrix">
      <div className="rounded-lg border border-border bg-muted/30 p-3 text-xs text-muted-foreground">
        <div className="font-medium text-foreground">Three-tier processing &amp; upload limits</div>
        <div className="mt-1 grid gap-1 sm:grid-cols-3">
          <div>
            <span className="font-medium text-foreground">Browser engine:</span> up to 1 GB
            (WORKERFS; 400 MB fallback)
          </div>
          <div>
            <span className="font-medium text-foreground">Shots storage:</span> up to 512 MiB
            multipart verified
          </div>
          <div>
            <span className="font-medium text-foreground">Provider limits:</span> checked per
            destination &amp; account below
          </div>
        </div>
      </div>

      <div className="grid gap-2.5">
        {reports.map(({ placement, limits, report }) => {
          const checked = selectedPlacements.includes(placement.id)
          const unsupported = !placement.supportsVideo
          const status = report?.status ?? (unsupported ? 'unsupported' : 'compatible')

          return (
            <div
              className="rounded-lg border border-border bg-card p-3 transition-colors data-[selected=true]:border-primary/60"
              data-placement={placement.id}
              data-selected={checked || undefined}
              key={placement.id}
            >
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="flex items-start gap-2.5">
                  <Checkbox
                    checked={checked}
                    disabled={unsupported}
                    id={`placement-${placement.id}`}
                    onCheckedChange={() => onTogglePlacement(placement.id)}
                  />
                  <div className="grid gap-0.5">
                    <Label
                      className="cursor-pointer text-sm font-medium text-foreground"
                      htmlFor={`placement-${placement.id}`}
                    >
                      {placement.label}
                    </Label>
                    <p className="text-xs text-muted-foreground">{placement.apiNote}</p>
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge variant="outline">{placement.recommendedAspect}</Badge>
                  {limits.effectiveMaxBytes ? (
                    <Badge variant="outline">≤ {formatBytes(limits.effectiveMaxBytes)}</Badge>
                  ) : null}
                  {placement.requiresCover ? (
                    <Badge variant={hasCoverSelected ? 'secondary' : 'destructive'}>
                      {hasCoverSelected ? 'Cover ready' : 'Cover required'}
                    </Badge>
                  ) : null}
                  {placement.captions ? (
                    <Badge variant="secondary">
                      Native {placement.captions.formats.includes('text/vtt') ? 'VTT' : 'SRT'}
                    </Badge>
                  ) : null}
                  {unsupported ? (
                    <Badge variant="destructive">Unsupported</Badge>
                  ) : report ? (
                    <Badge
                      variant={
                        report.blockers.length > 0
                          ? 'destructive'
                          : status === 'needs_changes'
                            ? 'secondary'
                            : 'default'
                      }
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
                <div className="mt-2.5 grid gap-1.5 pl-6 text-xs">
                  {report.blockers.map((finding, idx) => (
                    <Alert className="py-2" key={`b-${idx}`} variant="destructive">
                      <AlertTitle className="text-xs">Blocker ({finding.tier})</AlertTitle>
                      <AlertDescription className="text-xs">
                        {finding.message}
                        {finding.proposedAction ? ` — ${finding.proposedAction}` : ''}
                      </AlertDescription>
                    </Alert>
                  ))}
                  {report.recommendations.map((rec, idx) => (
                    <div
                      className="rounded border border-border/70 bg-muted/40 px-2.5 py-1.5 text-muted-foreground"
                      key={`r-${idx}`}
                    >
                      <span className="font-medium text-foreground">Recommendation:</span>{' '}
                      {rec.message}
                    </div>
                  ))}
                  {checked && report.proposedChanges.length > 0 ? (
                    <div className="rounded border border-primary/30 bg-primary/5 px-2.5 py-1.5 text-foreground">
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
