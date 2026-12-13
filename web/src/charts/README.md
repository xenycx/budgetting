# Chart kit — `src/charts` (owner: A9)

Hand-built SVG (d3-scale / d3-shape for geometry only). Import from `../charts`. Every chart: one value axis, 2px lines, 4px rounded bar ends, 2px gaps, recessive grid, legend for ≥ 2 series, a title stating what is shown, hover **and keyboard** readout (crosshair + value; arrows / Home / End / Esc on the focused plot), a visually-hidden data table, draw-in / grow animation (§6.6, re-runs when metric/type change), responsive width (ResizeObserver). Money is shown through `formatMoney` in the given `currency` and the UI locale. Strings come from `t.shell.charts`.

| Export | Props (one line) |
|---|---|
| `HeroChart` | `{ hero: DashboardHero, metric: 'daily'\|'pace', type: 'area'\|'line'\|'bars', currency, title?, height=84 }` — dashboard `hero`; daily = spend vs flat even daily budget, pace = cumulative vs budget pace + dotted forecast. Handles future months (no days) and day 1. |
| `SegmentedBudgetBar` | `{ categories: BudgetSegment[], currency, caption?, title?, height=6 }` — one segment per category = spent / Σ(limit + carried), track = remaining; hover replaces `caption` with "name · spent / budget · %". `BudgetSegment` = dashboard `budget.categories` item. |
| `PaceChart` | `{ data: PaceChartData, currency, title?, hideTitle?, height=240 }` — build `data` with `paceFromReport(GET /api/reports/pace)` or `paceFromHero(hero, today)`; y grid + day ticks, "Today" marker, dashed budget pace, dotted forecast + label. |
| `BudgetVsActual` | `{ items: BudgetVsActualRow[], currency, title?, hideTitle? }` — paired bars per category (budget grey above, actual in category colour / over ink below) on one scale; `pct: null` → "—"; warn/over get an alert icon. Report items and dashboard `budget.categories` fit `BudgetVsActualRow` directly; map envelopes with `envelopeToRow(envelope)` (also valid for `SegmentedBudgetBar`). |
| `IncomeVsSpending` | `{ months: CashflowMonth[], currency, selected?, onSelect?(period), title?, hideTitle?, height=220 }` — grouped bars (income accent, spending grey); current month hatched + "so far", future months empty; click / Enter selects a month (others dim). |
| `GoalRing` | `{ saved_minor, target_minor, currency, color_slot? \| color?, size=64, stroke=6, title?, center? }` — ring with floor % (as the goals API); hover/focus bubble "saved / target". |
| `Sparkline` | `{ values: number[], title, format?(v), labels?, height=28, color?, area? }` — tiny trend with crosshair + bubble. |

Building blocks (for custom charts): `ChartFrame { title, hideTitle?, readout?, legend?, table, variant?: 'compact'\|'full', height, children(width), plotProps? }`, `Legend { items: {label,color,kind:'line'\|'dashed'\|'dotted'\|'swatch'\|'hatch',background?}[] }`, `DataTable { title, data:{columns,rows}, visible? }`, `useHoverIndex(count, label)` → `{ index, setIndex, onMove(e, indexAt), plotProps }`.

Pure geometry (unit-tested, no DOM): `heroGeometry(hero, metric, type, w, h)`, `paceGeometry(input, w, h)`, `ivsGeometry(months, w, h)`, `segmentWidths(items)`, `bvaScale(items)`, `ringDash(saved, target, r)`, `barPath(x, y, w, base, r=4)`, `niceMax(v)`, `ticks(max, n)`, `nearestIndex`, `bandIndex`, `linePath`.

CSS classes (`charts.css`): `.ch-line .ch-ref .ch-forecast .ch-grid .ch-axis .ch-cross .ch-dot .ch-bar .ch-hit .ch-label .ch-draw` (use with `pathLength={1}`) `.ch-grow .ch-grow-x .ch-fade .ch-bubble`.
