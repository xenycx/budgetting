// PLACEHOLDER (A9) — A10 replaces this file with the real agent drawer.
// Contract used by AppShell: AgentDrawer({ open, onClose }) and useAgentHotkey(open).
import { useEffect, useRef } from 'react'
import { Drawer, EmptyState } from '../design'
import { useI18n } from '../i18n'

export function AgentDrawer({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <Drawer open={open} onClose={onClose} title={t.shell.agentPlaceholder.title}>
      <EmptyState icon="sparkle" title={t.shell.agentPlaceholder.title} body={t.shell.agentPlaceholder.body} />
    </Drawer>
  )
}

/** Opens the agent on ⌘K / Ctrl+K. The only place this shortcut is bound (AppShell just calls it). */
export function useAgentHotkey(open: () => void) {
  const ref = useRef(open)
  ref.current = open
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        ref.current()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
}
