// Shared chart pieces: frame (title + readout + legend + accessible table), hover index, geometry helpers.
import { useCallback, useState, type KeyboardEvent, type PointerEvent, type ReactNode } from 'react'
import { useMeasure } from '../design/hooks'

export interface LegendItem {
  label: string
  /** CSS colour (e.g. "var(--accent)", "#8A8F98"). */
  color: string
  kind: 'line' | 'dashed' | 'dotted' | 'swatch' | 'hatch'
  /** Swatch background override (e.g. a multi-colour gradient). */
  background?: string
}

export interface TableData {
  columns: string[]
  rows: (string | number)[][]
}

export interface ChartFrameProps {
  /** States what is shown; rendered as the caption (hide visually with hideTitle when the card has its own heading). */
  title: string
  hideTitle?: boolean
  /** Live hover readout (or the default value when not hovering). */
  readout?: ReactNode
  legend?: LegendItem[]
  table: TableData
  /** compact = hero style (title left / readout right, 11px legend); full = readout on its own line. */
  variant?: 'compact' | 'full'
  /** Plot height in px. */
  height: number
  /** Render the plot for the measured width (0 before the first measure → nothing drawn). */
  children: (width: number) => ReactNode
  /** Keyboard / pointer handlers for the plot area (from useHoverIndex). */
  plotProps?: PlotProps
  className?: string
}

export interface PlotProps {
  tabIndex?: number
  onKeyDown?: (e: KeyboardEvent<HTMLDivElement>) => void
  onPointerLeave?: () => void
  onBlur?: () => void
  'aria-label'?: string
}

export function ChartFrame({ title, hideTitle, readout, legend, table, variant = 'compact', height, children, plotProps, className }: ChartFrameProps) {
  const [ref, { width }] = useMeasure<HTMLDivElement>()
  return (
    <figure className={['ch', `ch--${variant}`, className].filter(Boolean).join(' ')}>
      <div className="ch__head">
        <figcaption className={hideTitle ? 'sr-only' : 'ch__title'}>{title}</figcaption>
        {readout != null && <span className="ch__readout">{readout}</span>}
      </div>
      <div ref={ref} className="ch__plot" style={{ height }} {...plotProps}>
        {width > 0 && children(Math.floor(width))}
      </div>
      {legend && legend.length >= 2 && <Legend items={legend} />}
      <DataTable title={title} data={table} />
    </figure>
  )
}

export function Legend({ items }: { items: LegendItem[] }) {
  return (
    <div className="ch__legend">
      {items.map((it) => (
        <span key={it.label} className="ch__key">
          <span className={`ch__key-${it.kind}`} style={{ color: it.color, background: it.background }} aria-hidden="true" />
          {it.label}
        </span>
      ))}
    </div>
  )
}

/** Accessible data table (visually hidden unless `visible`). */
export function DataTable({ title, data, visible }: { title: string; data: TableData; visible?: boolean }) {
  return (
    <table className={visible ? 'ch-table' : 'sr-only'}>
      <caption className={visible ? 'sr-only' : undefined}>{title}</caption>
      <thead>
        <tr>
          {data.columns.map((c) => (
            <th key={c} scope="col">
              {c}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {data.rows.map((r, i) => (
          <tr key={i}>
            {r.map((cell, j) =>
              j === 0 ? (
                <th key={j} scope="row">
                  {cell}
                </th>
              ) : (
                <td key={j}>{cell}</td>
              ),
            )}
          </tr>
        ))}
      </tbody>
    </table>
  )
}

/**
 * Hover/focus index for a chart with `count` positions. Pointer: call `onMove(e, indexAt)` from the
 * hit layer; keyboard: arrows / Home / End on the focusable plot, Escape clears.
 */
export function useHoverIndex(count: number, label: string) {
  const [index, setIndex] = useState<number | null>(null)
  const clamp = useCallback((i: number) => Math.max(0, Math.min(count - 1, i)), [count])
  const onMove = useCallback(
    (e: PointerEvent<SVGElement | HTMLElement>, indexAt: (x: number) => number) => {
      if (!count) return
      const rect = (e.currentTarget as Element).getBoundingClientRect()
      const svg = (e.currentTarget as SVGElement).ownerSVGElement
      const left = svg ? svg.getBoundingClientRect().left : rect.left
      setIndex(clamp(indexAt(e.clientX - left)))
    },
    [count, clamp],
  )
  const plotProps: PlotProps = {
    tabIndex: count ? 0 : undefined,
    'aria-label': label,
    onPointerLeave: () => setIndex(null),
    onBlur: () => setIndex(null),
    onKeyDown: (e) => {
      if (!count) return
      if (e.key === 'ArrowRight' || e.key === 'ArrowUp') setIndex((i) => clamp(i == null ? count - 1 : i + 1))
      else if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') setIndex((i) => clamp(i == null ? count - 1 : i - 1))
      else if (e.key === 'Home') setIndex(0)
      else if (e.key === 'End') setIndex(count - 1)
      else if (e.key === 'Escape') setIndex(null)
      else return
      e.preventDefault()
    },
  }
  return { index: index != null && index < count ? index : null, setIndex, onMove, plotProps }
}

// ── geometry helpers (pure; unit-tested) ─────────────────────────────────

/** Vertical bar with rounded top corners (radius r, clamped), bottom flat at `base`. Empty for h ≤ 0. */
export function barPath(x: number, y: number, w: number, base: number, r = 4): string {
  const h = base - y
  if (h <= 0 || w <= 0) return ''
  const rr = Math.min(r, h, w / 2)
  const f = (n: number) => +n.toFixed(2)
  return `M${f(x)},${f(base)}V${f(y + rr)}Q${f(x)},${f(y)} ${f(x + rr)},${f(y)}H${f(x + w - rr)}Q${f(x + w)},${f(y)} ${f(x + w)},${f(y + rr)}V${f(base)}Z`
}

/** Round a max value up to a "nice" axis top (1, 2, 2.5, 5 × 10^n), never 0. */
export function niceMax(v: number): number {
  if (!(v > 0)) return 1
  const p = Math.pow(10, Math.floor(Math.log10(v)))
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= v) return m * p
  return 10 * p
}

/** Evenly spaced tick values 0…max (count + 1 values). */
export function ticks(max: number, count: number): number[] {
  return Array.from({ length: count + 1 }, (_, k) => (max / count) * k)
}

/** Index of the nearest of `n` evenly spaced points spanning [x0, x1] for pixel x. */
export function nearestIndex(x: number, n: number, x0: number, x1: number): number {
  if (n <= 1) return 0
  const k = Math.round(((x - x0) / (x1 - x0)) * (n - 1))
  return Math.max(0, Math.min(n - 1, k))
}

/** Index of the band (n equal slots across [x0, x1]) containing pixel x. */
export function bandIndex(x: number, n: number, x0: number, x1: number): number {
  if (n <= 0) return 0
  const k = Math.floor(((x - x0) / (x1 - x0)) * n)
  return Math.max(0, Math.min(n - 1, k))
}

/** "M x y L x y …" from points; "" for no points. */
export function linePath(pts: readonly (readonly [number, number])[]): string {
  return pts.map((p, i) => `${i ? 'L' : 'M'}${+p[0].toFixed(2)} ${+p[1].toFixed(2)}`).join(' ')
}
