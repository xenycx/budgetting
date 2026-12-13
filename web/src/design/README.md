# Design system — `src/design` (owner: A9)

Import everything from `../design` (the index). Styles are global: `tokens.css` (imported by `main.tsx`) `@import`s `ui.css` and `../charts/charts.css`.
Exact values: PLAN.md §6. Money is integer minor units everywhere.

## Stores (no root provider needed)
- `usePreferences()` → `{ prefs, loaded, loading, saving, update(patch), reload() }` — module-level store over `GET/PUT /api/preferences`; first use triggers the load; signed-out (401/409) keeps defaults silently. `update` is optimistic, merges into the latest local state, PUTs the full doc (serialised), reverts + rejects on failure (show a toast).
- `updatePreferences(patch)`, `loadPreferences(force?)`, `getPreferencesSnapshot()` — same store, outside React.
- `PrefsPatch` = `{ theme?, chart?: {metric?, type?}, widgets?: {hero?,budget?,recent?,upcoming?}, locale?, display_currency? }`.
- `useTheme()` → `{ theme, setTheme(id), themes }`; `THEMES` (`id, accent, glow, surf, preview` swatch bg); `applyTheme(id)` puts `th-<id>` on `<html>` (cached in localStorage → no flash).
- `ThemeProvider` — loads prefs + keeps the html class in sync. AppShell mounts it; safe to nest.
- `useToast()` → `{ show({ message, undo?: () => Promise<void>, durationMs = 5000, tone?: 'good'|'info'|'warn'|'over' }) → id, dismiss(id) }`; also `showToast` / `dismissToast`. Draining bar; pauses on hover/focus; JS timer (reduced motion safe); undo failure shows an error toast.
- `ToastHost` — renders toasts (portal). **AppShell mounts one. Pages without AppShell (login, setup) must render `<ToastHost/>` themselves.**

## Money (`money.ts`) — mirrors Go `internal/money`
- `formatMoney(minor, currency, locale, { signed? })` — `3 572,60 ₾` (ka, NBSP groups) / `3,572.60 ₾` (en); `$`/`€` prefix; negative `−` (U+2212) before the prefix; NBSP before ₾.
- `parseAmount(input) → number | null` — minor units; mirrors `money.ParseMinor` (`"12,50"`, `"1 234.56"`, `"1.234,56"`; half-even past 2 decimals; rejects `1e5`, `1,2,3`). Accepts a sign — check `> 0` for entries.
- `formatWhole(minor, locale)` — whole units, half-even, grouped (axis labels). `moneyParts(...)` — pieces for big figures. `minorToDecimal(minor, locale?)` — prefill inputs. `currencySymbol(c)`, `isPrefixCurrency(c)`, `digitGroups(s)`, `CURRENCIES`, types `Currency`, `MoneyLocale`.
- `<Money minor currency size="inherit|sm|md|lg|xl" muted? signed? tone?="good|warn|over" locale? />` — sm 14px / md 22px plain mono; lg 32px / xl 58px digit-group spans (ka: .22em margins, en: commas), small muted decimals, symbol in its own Inter span, baseline aligned; full text for screen readers.

## Dates (`dates.ts`) — API strings, no TZ conversion
`monthLabel('2026-12', t.shell)` "December 2026", `monthShort`, `dayMonth('2026-12-13', t.shell)` "13 Dec", `relativeDay(date, today, t.shell)` Today/Yesterday/13 Dec, `timeOf(rfc3339)` "14:00", `weekday(date)` 0=Mon, `addDays`, `addMonths('2026-12', -1)`, `daysInMonth`, `parseYMD`.

## Palette (`palette.ts`)
`CATEGORY_PALETTE` (slot, slug, color, icon), `categoryColor(slot|slug)`, `categoryDefaultIcon`, `tint(hex, alpha)`, `INK` (good/warn/over/text/muted/dim/neutral), `INCOME_COLOR`, `statusTone(apiStatus) → 'good'|'warn'|'over'` (ok/warning/over, on_pace/under/over, on_track/behind/done), `toneColor`.

## Icons (`icons.tsx`)
`<Icon name size=16 strokeWidth=1.7 title? color? />` — 24-grid stroke icons. Categories: `cart bolt bus cup ticket heart income tag`. UI: `plus minus close chevron-left/right/up/down calendar sparkle check undo image send settings user users logout globe alert info search trash edit target wallet arrow-up arrow-down arrow-right palette paperclip repeat clock menu more table chart`. Unknown names (and category slugs) resolve via `resolveIcon` (fallback `tag`). `ICON_PATHS`, type `IconName`.

## Primitives (`primitives.tsx`)
- `Glass` — `{ as?, pad?: 'none'|'sm'|'md'|'list', glow?, animateIn?, index? (stagger) }` + HTML attrs; the `.glass` card.
- `Button` — `{ variant?: 'primary'|'ghost'|'subtle'|'glass'|'danger' (default ghost), size?: 'sm'|'md'|'lg', icon?, iconEnd?, loading?, block? }`.
- `IconButton` — `{ icon, label (required, aria + tooltip), size?, variant?: 'subtle'|'primary'|'ghost', iconSize? }`.
- `Kbd`, `modKeyLabel('K')` → "⌘K" / "Ctrl K".
- `CategoryBadge` — `{ colorSlot? | slug?, icon?, income?, size=32, label? }` translucent circle (tint .13).
- `StatusPill` — `{ status: tone | any API status, label? (defaults to localised tone label), outlined?, withIcon? }` — never colour-only.
- `Segmented<T>` — `{ options: {value,label,icon?,ariaLabel?,disabled?}[], value, onChange, label, variant?: 'glass'|'inset'|'subtle', solid?, size?, block?, role? }` (radiogroup, arrow keys). `Tabs<T>` = same with tablist semantics.
- `Spinner { size?, label? }`, `Skeleton { width?, height?, radius? }`, `EmptyState { icon?, title, body?, action?, compact? }`, `Dots` (typing indicator).

## Fields (`fields.tsx`)
- `Field` — `{ label, aside?, hint?, error?, children: one control }`; wires id / `aria-invalid` / `aria-describedby`.
- `Input { size?: 'sm'|'md', mono? }`, `Select { size?, options?: {value,label,disabled?}[] }`, `Textarea`.
- `AmountInput { value: string, onChange(string), currency, size?: 'md'|'lg' }` — decimal text + symbol; convert with `parseAmount` on submit.
- `Switch { checked, onChange, label?, ariaLabel?, description?, disabled? }` (role=switch row).

## Overlays (`overlay.tsx`) — portal to body, focus trap, Esc (topmost only), focus restore, scroll lock
- `Modal { open, onClose, title, description?, children, footer?, size?: 'sm'|'md'|'lg', initialFocus?, dismissible? }` — pop .3s. Put `data-autofocus` on the field to focus first.
- `Drawer { open, onClose, title, headerExtra?, children, footer?, width=460, padded=true, initialFocus?, zIndex=40, ariaLabel? }` — right slide-over .45s `cubic-bezier(.2,.8,.2,1)`.
- `Portal`, `useFocusTrap(ref, active, onEscape?, initialFocus?)`.

## Hooks (`hooks.ts`)
`useAnimatedNumber(target, { durationMs=1100, from=0 })` (ease-out-quart, integer frames, reduced motion → instant), `useMeasure()` (ResizeObserver width/height), `useMediaQuery(q)`, `useReducedMotion` (from motion), `useDismiss(ref, active, handler)` (outside click / Esc), `easeOutQuart`.

## CSS utilities (global)
`.glass`, `.glass-overlay`, `.glow-card`, `.num` (mono tabular), `.latin`, `.muted`, `.dim`, `.sr-only`, `.in` (fade-up; set `--i` for stagger), `.fade-in`, `.pop-in`, `.row-in` (new row highlight), `.bump`, `.bar-anim` (width 1.1s), `.ui-card__title` (13px muted card heading), `.ui-chip` (+`.ui-chip__dot`, `aria-pressed`/`aria-checked`), `.ui-tag`, `.ui-menu` / `.ui-menu__item`. Tokens: `--accent --glow --surf --text --text-2 --muted --dim --border* --fill-* --overlay* --good --warn --over --cat-* --ease --ease-drawer --dur-*`.
