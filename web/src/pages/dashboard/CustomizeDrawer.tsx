import type { ChartMetric, ChartType, WidgetId } from '../../api/prefs'
import { Drawer, Segmented, Switch, THEMES, showToast, usePreferences, type PrefsPatch } from '../../design'
import { useI18n } from '../../i18n'

/** Customize panel: theme, hero chart metric + style, widget visibility — saved to /api/preferences. */
export function CustomizeDrawer({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const c = t.dashboard.cust
  const { prefs, update } = usePreferences()
  const save = (patch: PrefsPatch) => update(patch).catch(() => showToast({ message: t.shell.prefsError, tone: 'over' }))

  const widgets: [WidgetId, string][] = [
    ['hero', c.wHero],
    ['budget', c.wBudget],
    ['recent', c.wRecent],
    ['upcoming', c.wUpcoming],
  ]

  return (
    <Drawer open={open} onClose={onClose} title={c.title} width={380} zIndex={44}>
      <section className="cust-group" aria-labelledby="cust-theme">
        <h3 id="cust-theme" className="cust-label">
          {c.theme}
        </h3>
        <div className="cust-themes" role="radiogroup" aria-labelledby="cust-theme">
          {THEMES.map((th) => {
            const on = prefs.theme === th.id
            return (
              <button key={th.id} type="button" role="radio" aria-checked={on} className="cust-theme" onClick={() => save({ theme: th.id })}>
                <span className="cust-theme__preview" style={{ background: th.preview }}>
                  <span className="cust-theme__line" style={{ background: th.accent }} />
                  <span className="cust-theme__dot" style={{ background: th.accent }} />
                </span>
                <span>{t.shell.themes[th.id]}</span>
              </button>
            )
          })}
        </div>
      </section>

      <section className="cust-group">
        <h3 className="cust-label">{c.metric}</h3>
        <Segmented<ChartMetric>
          label={c.metric}
          variant="inset"
          block
          size="lg"
          value={prefs.chart.metric}
          onChange={(m) => save({ chart: { metric: m } })}
          options={[
            { value: 'daily', label: c.daily },
            { value: 'pace', label: c.pace },
          ]}
        />
        <h3 className="cust-label" style={{ marginTop: 4 }}>
          {c.type}
        </h3>
        <Segmented<ChartType>
          label={c.type}
          variant="inset"
          block
          size="lg"
          value={prefs.chart.type}
          onChange={(v) => save({ chart: { type: v } })}
          options={[
            { value: 'area', label: c.area },
            { value: 'line', label: c.line },
            { value: 'bars', label: c.bars },
          ]}
        />
      </section>

      <section className="cust-group" style={{ gap: 4 }}>
        <h3 className="cust-label" style={{ marginBottom: 4 }}>
          {c.widgets}
        </h3>
        {widgets.map(([id, label]) => (
          <Switch key={id} label={label} checked={prefs.widgets[id]} onChange={(v) => save({ widgets: { [id]: v } })} />
        ))}
      </section>

      <p className="cust-note">{c.note}</p>
    </Drawer>
  )
}
