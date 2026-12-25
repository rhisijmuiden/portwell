import i18n from 'i18next'
import LanguageDetector from 'i18next-browser-languagedetector'
import { initReactI18next } from 'react-i18next'
import en from './locales/en.json'
import nl from './locales/nl.json'
import m365En from './locales/m365.en.json'
import m365Nl from './locales/m365.nl.json'
import protectionEn from './locales/protection.en.json'
import protectionNl from './locales/protection.nl.json'

export const languages = [
  { code: 'en', label: 'English' },
  { code: 'nl', label: 'Nederlands' },
] as const

type Tree = { [k: string]: unknown }
const isTree = (v: unknown): v is Tree => typeof v === 'object' && v !== null && !Array.isArray(v)

/** Deep-merges feature translation files into the main ones. */
export function merge(base: Tree, extra: Tree): Tree {
  const out: Tree = { ...base }
  for (const [k, v] of Object.entries(extra)) {
    const b = out[k]
    out[k] = isTree(v) && isTree(b) ? merge(b, v) : v
  }
  return out
}

export const resources = {
  en: { translation: merge(merge(en as Tree, protectionEn as Tree), m365En as Tree) },
  nl: { translation: merge(merge(nl as Tree, protectionNl as Tree), m365Nl as Tree) },
} as const

i18n
  .use(LanguageDetector)
  .use(initReactI18next)
  .init({
    resources,
    fallbackLng: 'en', // English is the default language
    supportedLngs: languages.map((l) => l.code),
    nonExplicitSupportedLngs: true,
    interpolation: { escapeValue: false },
    returnObjects: true,
    detection: { order: ['localStorage', 'navigator'], lookupLocalStorage: 'portwell.lang', caches: ['localStorage'] },
  })

i18n.on('languageChanged', (lng) => {
  document.documentElement.lang = lng
})

export default i18n
