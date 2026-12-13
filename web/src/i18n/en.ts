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
import type { Dict } from './ka'

export const en: Dict = {
  ...core.en,
  shell: shell.en,
  dashboard: dashboard.en,
  budgets: budgets.en,
  income: income.en,
  login: login.en,
  landing: landing.en,
  family: family.en,
  insights: insights.en,
  settings: settings.en,
  onboarding: onboarding.en,
  setup: setup.en,
  agent: agent.en,
  sms: sms.en,
}
