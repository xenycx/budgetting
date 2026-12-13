// Dictionary assembly. Add strings in ./ns/<namespace>.ts (one owner per file), not here.
import { agent } from './ns/agent'
import { budgets } from './ns/budgets'
import { core } from './ns/core'
import { dashboard } from './ns/dashboard'
import { income } from './ns/income'
import { family } from './ns/family'
import { insights } from './ns/insights'
import { settings } from './ns/settings'
import { landing } from './ns/landing'
import { onboarding } from './ns/onboarding'
import { login } from './ns/login'
import { setup } from './ns/setup'
import { shell } from './ns/shell'
import { sms } from './ns/sms'
import type { Widen } from './define'

export const ka = {
  ...core.ka,
  shell: shell.ka,
  dashboard: dashboard.ka,
  budgets: budgets.ka,
  income: income.ka,
  login: login.ka,
  landing: landing.ka,
  family: family.ka,
  insights: insights.ka,
  settings: settings.ka,
  onboarding: onboarding.ka,
  setup: setup.ka,
  agent: agent.ka,
  sms: sms.ka,
}

export type Dict = Widen<typeof ka>
