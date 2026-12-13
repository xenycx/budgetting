import { agent } from './ns/agent'
import { budgets } from './ns/budgets'
import { core } from './ns/core'
import { dashboard } from './ns/dashboard'
import { income } from './ns/income'
import { login } from './ns/login'
import { setup } from './ns/setup'
import { shell } from './ns/shell'
import type { Dict } from './ka'

export const en: Dict = {
  ...core.en,
  shell: shell.en,
  dashboard: dashboard.en,
  budgets: budgets.en,
  income: income.en,
  login: login.en,
  setup: setup.en,
  agent: agent.en,
}
