import { useId } from 'react'
import { scaleLinear } from 'd3-scale'
import { useMeasure } from '../design/hooks'
import { useI18n } from '../i18n'
import { DataTable, linePath, nearestIndex, useHoverIndex } from './core'

export interface SparklineProps {
  values: number[]
  /** Accessible title stating what is shown (e.g. "Groceries · last 6 months"). */
  title: string
  /** Formats a value for the readout/table (e.g. v => formatMoney(v, 'GEL', locale)). */
  format?: (v: number) => string
  /** Label per point for the readout/table (e.g. month names). */
  labels?: string[]
  /** Height in px (default 28); width follows the container. */
  height?: number
  /** Line colour (default accent). */
  color?: string
  /** Soft fill under the line. */
  area?: boolean
  className?: string
}

/** Tiny trend line; hover/focus shows a crosshair, dot and value bubble. */
export function Sparkline({ values, title, format = String, labels, height = 28, color = 'var(--accent)', area, className }: SparklineProps) {
  const { t } = useI18n()
  const [ref, { width }] = useMeasure<HTMLDivElement>()
  const hover = useHoverIndex(values.length, title)
  const gradId = useId().replace(/[^a-zA-Z0-9_-]/g, '')
  const W = Math.max(1, Math.floor(width))
  const pad = 3
  const min = Math.min(0, ...values)
  const max = Math.max(...values, min + 1)
  const ys = scaleLinear().domain([min, max]).range([height - pad, pad])
  const x = (i: number) => (values.length <= 1 ? W / 2 : pad + (i * (W - 2 * pad)) / (values.length - 1))
  const pts = values.map((v, i) => [x(i), ys(v)] as const)
  const d = linePath(pts)
  const hi = hover.index
  return (
    <div className={['ch-spark', className].filter(Boolean).join(' ')} style={{ height }}>
      <div
        ref={ref}
        style={{ position: 'relative', width: '100%', height }}
        {...hover.plotProps}
        onPointerMove={(e) => {
          const r = (e.currentTarget as HTMLDivElement).getBoundingClientRect()
          hover.setIndex(nearestIndex(e.clientX - r.left, values.length, pad, W - pad))
        }}
      >
        {width > 0 && (
          <svg width={W} height={height} aria-hidden="true" style={{ display: 'block', overflow: 'visible' }}>
            {area && d && (
              <>
                <defs>
                  <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0" stopColor={color} stopOpacity={0.25} />
                    <stop offset="1" stopColor={color} stopOpacity={0} />
                  </linearGradient>
                </defs>
                <path className="ch-fade" d={`${d} L${x(values.length - 1)} ${height} L${x(0)} ${height} Z`} fill={`url(#${gradId})`} />
              </>
            )}
            {values.length > 1 && <path className="ch-line ch-draw" d={d} pathLength={1} style={{ stroke: color, strokeWidth: 1.5 }} />}
            {hi != null && (
              <>
                <line className="ch-cross" x1={x(hi)} x2={x(hi)} y1={0} y2={height} />
                <circle className="ch-dot" cx={x(hi)} cy={ys(values[hi])} r={3} style={{ fill: color }} />
              </>
            )}
            {values.length === 1 && <circle className="ch-dot" cx={x(0)} cy={ys(values[0])} r={3} style={{ fill: color }} />}
          </svg>
        )}
        {hi != null && (
          <span className="ch-bubble" style={{ left: x(hi), top: 0 }}>
            {labels?.[hi] ? `${labels[hi]} · ` : ''}
            {format(values[hi])}
          </span>
        )}
      </div>
      <DataTable
        title={title}
        data={{ columns: [t.shell.charts.date, title], rows: values.map((v, i) => [labels?.[i] ?? String(i + 1), format(v)]) }}
      />
    </div>
  )
}
