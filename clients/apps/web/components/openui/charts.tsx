'use client'

import { useState } from 'react'
import { cn } from '@/lib/utils'

/** One datum rendered by OpenUI bar or line charts. */
export type OpenUiChartPoint = {
  label: string
  note?: string
  value: number
}

function formatNumber(value: number, unit?: string): string {
  const formatted =
    Math.abs(value) >= 1_000_000
      ? `${(value / 1_000_000).toFixed(1)}M`
      : Math.abs(value) >= 10_000
        ? `${(value / 1_000).toFixed(1)}k`
        : Number.isInteger(value)
          ? value.toLocaleString()
          : value.toFixed(1)
  return unit ? `${formatted}${unit.startsWith('%') ? unit : ` ${unit}`}` : formatted
}

/**
 * Compact, accessible bar chart built directly on Shots' CSS design tokens.
 * Supports both horizontal (ideal for narrow 360px assistant dock) and vertical
 * layouts with hover/focus callouts and zero third-party charting bundle cost.
 */
export function OpenUiBarChart({
  items,
  orientation = 'horizontal',
  title,
  unit,
}: {
  items: readonly OpenUiChartPoint[]
  orientation?: 'horizontal' | 'vertical'
  title: string
  unit?: string
}) {
  const [active, setActive] = useState<number | null>(null)
  const clean = items.filter((item) => Number.isFinite(item.value))

  if (clean.length === 0) {
    return (
      <div className="rounded-lg border border-foreground/10 bg-background p-3 text-xs text-muted-foreground">
        <p className="font-medium text-foreground">{title}</p>
        <p className="mt-1">No numeric data available.</p>
      </div>
    )
  }

  const max = Math.max(1, ...clean.map((item) => Math.max(0, item.value)))

  if (orientation === 'vertical') {
    const height = 148
    const width = Math.max(240, clean.length * 56)
    const barWidth = Math.min(34, Math.floor((width - 32) / Math.max(1, clean.length)) - 10)
    const step = (width - 24) / Math.max(1, clean.length)
    return (
      <figure className="space-y-2 rounded-lg border border-foreground/10 bg-background p-3">
        <div className="flex items-baseline justify-between gap-2">
          <figcaption className="text-xs font-medium text-foreground">{title}</figcaption>
          <span className="text-[0.6875rem] text-muted-foreground tabular-nums">
            {active !== null && clean[active]
              ? `${clean[active].label}: ${formatNumber(clean[active].value, unit)}`
              : unit || ''}
          </span>
        </div>
        <svg
          aria-label={`${title} bar chart`}
          className="h-36 w-full"
          role="img"
          viewBox={`0 0 ${width} ${height}`}
        >
          {[0.25, 0.5, 0.75, 1].map((ratio) => {
            const y = 12 + (1 - ratio) * 102
            return (
              <line
                key={ratio}
                stroke="currentColor"
                strokeOpacity={0.08}
                x1={12}
                x2={width - 12}
                y1={y}
                y2={y}
              />
            )
          })}
          {clean.map((item, idx) => {
            const clamped = Math.max(0, item.value)
            const barHeight = Math.max(3, (clamped / max) * 102)
            const x = 12 + idx * step + (step - barWidth) / 2
            const y = 114 - barHeight
            const isHighlighted = active === idx
            return (
              <g
                key={`${item.label}-${idx}`}
                className="cursor-pointer outline-none"
                onBlur={() => setActive(null)}
                onFocus={() => setActive(idx)}
                onMouseEnter={() => setActive(idx)}
                onMouseLeave={() => setActive(null)}
                tabIndex={0}
              >
                <rect
                  className={cn(
                    'transition-opacity',
                    isHighlighted ? 'fill-primary opacity-100' : 'fill-primary/80 hover:opacity-100'
                  )}
                  height={barHeight}
                  rx={4}
                  width={barWidth}
                  x={x}
                  y={y}
                >
                  <title>
                    {item.label}: {formatNumber(item.value, unit)}
                    {item.note ? ` (${item.note})` : ''}
                  </title>
                </rect>
                <text
                  className="fill-muted-foreground text-[10px]"
                  textAnchor="middle"
                  x={x + barWidth / 2}
                  y={132}
                >
                  {item.label.length > 10 ? `${item.label.slice(0, 9)}…` : item.label}
                </text>
              </g>
            )
          })}
        </svg>
      </figure>
    )
  }

  return (
    <figure className="space-y-2 rounded-lg border border-foreground/10 bg-background p-3">
      <div className="flex items-baseline justify-between gap-2">
        <figcaption className="text-xs font-medium text-foreground">{title}</figcaption>
        {unit ? <span className="text-[0.6875rem] text-muted-foreground">{unit}</span> : null}
      </div>
      <div className="space-y-2">
        {clean.map((item, idx) => {
          const pct = Math.max(2, Math.round((Math.max(0, item.value) / max) * 100))
          return (
            <div
              key={`${item.label}-${idx}`}
              className="space-y-1"
              onMouseEnter={() => setActive(idx)}
              onMouseLeave={() => setActive(null)}
            >
              <div className="flex items-baseline justify-between gap-2 text-xs">
                <span className="truncate text-foreground/90">{item.label}</span>
                <span className="shrink-0 font-medium text-foreground tabular-nums">
                  {formatNumber(item.value, unit)}
                </span>
              </div>
              <div className="h-2 w-full overflow-hidden rounded-full bg-foreground/[0.08]">
                <div
                  className={cn(
                    'h-full rounded-full transition-[width,background-color] duration-200',
                    active === idx ? 'bg-primary' : 'bg-primary/80'
                  )}
                  style={{ width: `${pct}%` }}
                />
              </div>
              {item.note ? (
                <p className="text-[0.6875rem] text-muted-foreground">{item.note}</p>
              ) : null}
            </div>
          )
        })}
      </div>
    </figure>
  )
}

/**
 * Accessible SVG line chart with focusable points and hover/focus value readout.
 */
export function OpenUiLineChart({
  points,
  title,
  unit,
}: {
  points: readonly OpenUiChartPoint[]
  title: string
  unit?: string
}) {
  const [active, setActive] = useState<number | null>(null)
  const clean = points.filter((point) => Number.isFinite(point.value))

  if (clean.length === 0) {
    return (
      <div className="rounded-lg border border-foreground/10 bg-background p-3 text-xs text-muted-foreground">
        <p className="font-medium text-foreground">{title}</p>
        <p className="mt-1">No trend observations available.</p>
      </div>
    )
  }

  const width = 340
  const height = 140
  const padX = 24
  const padTop = 14
  const padBottom = 26
  const plotW = width - padX * 2
  const plotH = height - padTop - padBottom

  const minVal = Math.min(0, ...clean.map((p) => p.value))
  const maxVal = Math.max(minVal + 1, ...clean.map((p) => p.value))
  const toX = (idx: number) =>
    clean.length === 1 ? padX + plotW / 2 : padX + (idx / (clean.length - 1)) * plotW
  const toY = (val: number) => padTop + (1 - (val - minVal) / (maxVal - minVal)) * plotH

  const linePath = clean
    .map((point, idx) => `${idx === 0 ? 'M' : 'L'}${toX(idx).toFixed(1)},${toY(point.value).toFixed(1)}`)
    .join(' ')
  const areaPath =
    clean.length > 1
      ? `${linePath} L${toX(clean.length - 1).toFixed(1)},${(padTop + plotH).toFixed(1)} L${toX(0).toFixed(1)},${(padTop + plotH).toFixed(1)} Z`
      : ''

  const focused = active !== null ? clean[active] : clean.at(-1)

  return (
    <figure className="space-y-1.5 rounded-lg border border-foreground/10 bg-background p-3">
      <div className="flex items-baseline justify-between gap-2">
        <figcaption className="text-xs font-medium text-foreground">{title}</figcaption>
        {focused ? (
          <span className="text-[0.6875rem] font-medium text-muted-foreground tabular-nums">
            {focused.label}: {formatNumber(focused.value, unit)}
          </span>
        ) : null}
      </div>
      <svg aria-label={`${title} line chart`} className="h-32 w-full" role="img" viewBox={`0 0 ${width} ${height}`}>
        {[0, 0.5, 1].map((ratio) => {
          const y = padTop + (1 - ratio) * plotH
          return (
            <line
              key={ratio}
              stroke="currentColor"
              strokeOpacity={0.09}
              x1={padX}
              x2={width - padX}
              y1={y}
              y2={y}
            />
          )
        })}
        {areaPath ? <path className="fill-primary/10" d={areaPath} /> : null}
        <path className="stroke-primary" d={linePath} fill="none" strokeWidth={2.25} />
        {clean.map((point, idx) => (
          <circle
            key={`${point.label}-${idx}`}
            aria-label={`${point.label}: ${formatNumber(point.value, unit)}`}
            className="cursor-pointer fill-primary outline-none"
            cx={toX(idx)}
            cy={toY(point.value)}
            onBlur={() => setActive(null)}
            onFocus={() => setActive(idx)}
            onMouseEnter={() => setActive(idx)}
            onMouseLeave={() => setActive(null)}
            r={active === idx ? 5 : 3.25}
            tabIndex={0}
          >
            <title>
              {point.label}: {formatNumber(point.value, unit)}
              {point.note ? ` (${point.note})` : ''}
            </title>
          </circle>
        ))}
        <text className="fill-muted-foreground text-[10px]" x={padX} y={height - 6}>
          {clean[0]!.label}
        </text>
        {clean.length > 1 ? (
          <text
            className="fill-muted-foreground text-[10px]"
            textAnchor="end"
            x={width - padX}
            y={height - 6}
          >
            {clean.at(-1)!.label}
          </text>
        ) : null}
      </svg>
    </figure>
  )
}
