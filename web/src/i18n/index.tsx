import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { en } from './en'
import { ka, type Dict } from './ka'

export type Locale = 'ka' | 'en'
export type { Dict }

const dicts: Record<Locale, Dict> = { ka, en }

interface I18nValue {
  locale: Locale
  t: Dict
  setLocale: (l: Locale) => void
}

const I18nCtx = createContext<I18nValue | null>(null)

const STORAGE_KEY = 'budgetting.locale'

export function I18nProvider({ children, initial }: { children: ReactNode; initial?: Locale }) {
  const [locale, setLocaleState] = useState<Locale>(() => {
    const saved = (typeof localStorage !== 'undefined' && localStorage.getItem(STORAGE_KEY)) as Locale | null
    return initial ?? (saved === 'en' || saved === 'ka' ? saved : 'ka')
  })
  useEffect(() => {
    document.documentElement.lang = locale
  }, [locale])
  const setLocale = useCallback((l: Locale) => {
    localStorage.setItem(STORAGE_KEY, l)
    setLocaleState(l)
  }, [])
  const value = useMemo(() => ({ locale, t: dicts[locale], setLocale }), [locale, setLocale])
  return <I18nCtx.Provider value={value}>{children}</I18nCtx.Provider>
}

export function useI18n(): I18nValue {
  const v = useContext(I18nCtx)
  if (!v) throw new Error('useI18n outside I18nProvider')
  return v
}
