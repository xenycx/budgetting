// 16px stroke icon set (24×24 grid, currentColor). Category icons match the API `icon` field.
import type { CSSProperties } from 'react'

const circle = (cx: number, cy: number, r: number) => `M${cx - r} ${cy}a${r} ${r} 0 1 0 ${2 * r} 0a${r} ${r} 0 1 0 ${-2 * r} 0`

export const ICON_PATHS = {
  // categories (API `icon` values)
  cart: 'M5 9h14l-1.4 10.2a1 1 0 01-1 .8H7.4a1 1 0 01-1-.8L5 9zM9 9l3-5 3 5M10 13v3M14 13v3',
  bolt: 'M13 2L5 13.5h6L10 22l8-11.5h-6L13 2z',
  bus: 'M5 17v-5.5L7 6.5h10l2 5V17M3.5 11.5h17M5 17h14M6.5 17v2M17.5 17v2M8 14h.01M16 14h.01',
  cup: 'M7 3v8M5 3v5a2 2 0 004 0V3M7 11v10M17 21V3c-2 1-3 3.5-3 7h3',
  ticket: 'M4 7h16v3a2 2 0 000 4v3H4v-3a2 2 0 000-4V7zM14.5 7v10',
  heart: 'M12 20s-7.5-4.6-7.5-10.2A4.2 4.2 0 0112 7.3a4.2 4.2 0 017.5 2.5C19.5 15.4 12 20 12 20zM9 12h2l1-2 1.5 4 1-2h1.5',
  income: 'M12 4v11M7.5 10.5L12 15l4.5-4.5M5 20h14',
  tag: 'M3 12V4h8l10 10-8 8-10-10zM7.5 7.5h.01',
  // UI
  plus: 'M12 5v14M5 12h14',
  minus: 'M5 12h14',
  close: 'M6 6l12 12M18 6L6 18',
  'chevron-left': 'M15 6l-6 6 6 6',
  'chevron-right': 'M9 6l6 6-6 6',
  'chevron-down': 'M6 9l6 6 6-6',
  'chevron-up': 'M6 15l6-6 6 6',
  calendar: 'M5 5h14a2 2 0 012 2v12a2 2 0 01-2 2H5a2 2 0 01-2-2V7a2 2 0 012-2zM3 10h18M8 3v4M16 3v4',
  sparkle: 'M12 3v4M12 17v4M3 12h4M17 12h4M6 6l2.5 2.5M15.5 15.5L18 18M6 18l2.5-2.5M15.5 8.5L18 6',
  check: 'M5 12l5 5L20 7',
  undo: 'M9 14L4 9l5-5M4 9h10.5a5.5 5.5 0 010 11H11',
  image: 'M5 4h14a2 2 0 012 2v12a2 2 0 01-2 2H5a2 2 0 01-2-2V6a2 2 0 012-2zM3 16l5-5 4 4 3-3 6 6M15.5 8.5h.01',
  send: 'M21 3L10 14M21 3l-7 18-4-7-7-4 18-7z',
  settings: 'M4 7h9M17 7h3M4 17h3M11 17h9M15 5v4M9 15v4',
  user: circle(12, 8, 4) + 'M4 21a8 8 0 0116 0',
  users: circle(9, 7.5, 3.5) + 'M2.5 20a6.5 6.5 0 0113 0M16 4.5a3.5 3.5 0 010 6.5M18 14a6 6 0 013.5 6',
  logout: 'M15 4h3a2 2 0 012 2v12a2 2 0 01-2 2h-3M10 17l-5-5 5-5M5 12h11',
  globe: circle(12, 12, 9) + 'M3 12h18M12 3c2.5 2.6 3.8 5.6 3.8 9s-1.3 6.4-3.8 9c-2.5-2.6-3.8-5.6-3.8-9s1.3-6.4 3.8-9z',
  alert: 'M12 4L2.8 19.5a1 1 0 00.9 1.5h16.6a1 1 0 00.9-1.5L12 4zM12 10v4M12 17.5h.01',
  info: circle(12, 12, 9) + 'M12 11v5M12 8h.01',
  search: circle(11, 11, 7) + 'M20 20l-4-4',
  trash: 'M4 7h16M10 11v6M14 11v6M6 7l1 12a2 2 0 002 2h6a2 2 0 002-2l1-12M9 7V4h6v3',
  edit: 'M4 20h4L19 9l-4-4L4 16v4zM13.5 6.5l4 4',
  target: circle(12, 12, 9) + circle(12, 12, 5) + circle(12, 12, 1),
  wallet: 'M4 7a2 2 0 012-2h11v4M4 7v10a2 2 0 002 2h14V9H6a2 2 0 01-2-2zM16 14h.01',
  'arrow-up': 'M12 19V5M5 12l7-7 7 7',
  'arrow-down': 'M12 5v14M19 12l-7 7-7-7',
  'arrow-right': 'M5 12h14M12 5l7 7-7 7',
  palette: circle(12, 12, 9) + circle(8, 10, 1.2) + circle(12, 7.5, 1.2) + circle(16, 10, 1.2) + 'M12 21a2 2 0 010-4h1.5a2.5 2.5 0 002.5-2.5',
  paperclip: 'M21 11l-8.5 8.5a5 5 0 01-7-7L14 4a3.5 3.5 0 015 5l-8.5 8.5a2 2 0 01-3-3L15 7',
  repeat: 'M4 12a8 8 0 0113.7-5.7L20 8.5M20 4v4.5h-4.5',
  clock: circle(12, 12, 9) + 'M12 7v5l3 2',
  menu: 'M4 7h16M4 12h16M4 17h16',
  more: 'M5 12h.01M12 12h.01M19 12h.01',
  table: 'M4 5h16v14H4zM4 10h16M4 15h16M10 5v14',
  chart: 'M4 20V10M10 20V4M16 20v-7M22 20H2',
  home: 'M4 11l8-7 8 7v9a1 1 0 01-1 1h-5v-6h-4v6H5a1 1 0 01-1-1z',
  copy: 'M9 9h10a1 1 0 011 1v10a1 1 0 01-1 1H9a1 1 0 01-1-1V10a1 1 0 011-1zM5 15H4a1 1 0 01-1-1V4a1 1 0 011-1h10a1 1 0 011 1v1',
  link: 'M10 14a4 4 0 005.7 0l3-3a4 4 0 00-5.7-5.7l-1 1M14 10a4 4 0 00-5.7 0l-3 3a4 4 0 005.7 5.7l1-1',
  shield: 'M12 3l8 3v6c0 4.5-3.4 8.3-8 9-4.6-.7-8-4.5-8-9V6l8-3z',
  flag: 'M5 21V4M5 4h11l-2 4 2 4H5',
} as const

export type IconName = keyof typeof ICON_PATHS

const ALIASES: Record<string, IconName> = {
  groceries: 'cart',
  utilities: 'bolt',
  transport: 'bus',
  dining: 'cup',
  tickets: 'ticket',
  health: 'heart',
  x: 'close',
  'chevron-l': 'chevron-left',
  'chevron-r': 'chevron-right',
  warning: 'alert',
}

export function resolveIcon(name: string | null | undefined): IconName {
  if (!name) return 'tag'
  if (name in ICON_PATHS) return name as IconName
  return ALIASES[name] ?? 'tag'
}

export interface IconProps {
  /** Icon name; unknown strings (e.g. a new API icon) fall back to "tag". Category slugs are accepted too. */
  name: IconName | (string & {})
  size?: number
  strokeWidth?: number
  /** Accessible label; without it the icon is decorative (aria-hidden). */
  title?: string
  color?: string
  className?: string
  style?: CSSProperties
}

export function Icon({ name, size = 16, strokeWidth = 1.7, title, color = 'currentColor', className, style }: IconProps) {
  const d = ICON_PATHS[resolveIcon(name)]
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke={color}
      strokeWidth={strokeWidth}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
      style={{ flex: 'none', ...style }}
      role={title ? 'img' : undefined}
      aria-label={title}
      aria-hidden={title ? undefined : true}
      focusable="false"
    >
      <path d={d} />
    </svg>
  )
}
