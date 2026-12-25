import { describe, expect, it } from 'vitest'
import en from './locales/en.json'
import nl from './locales/nl.json'
import m365En from './locales/m365.en.json'
import m365Nl from './locales/m365.nl.json'
import protectionEn from './locales/protection.en.json'
import protectionNl from './locales/protection.nl.json'
import syncEn from './locales/sync.en.json'
import syncNl from './locales/sync.nl.json'

function keys(obj: unknown, prefix = ''): string[] {
  if (Array.isArray(obj)) return [`${prefix}[${obj.length}]`]
  if (obj && typeof obj === 'object') {
    return Object.entries(obj).flatMap(([k, v]) => keys(v, prefix ? `${prefix}.${k}` : k))
  }
  return [prefix]
}

describe('translations', () => {
  it('Dutch has exactly the same keys as English', () => {
    expect(keys(nl).sort()).toEqual(keys(en).sort())
    expect(keys(protectionNl).sort()).toEqual(keys(protectionEn).sort())
    expect(keys(m365Nl).sort()).toEqual(keys(m365En).sort())
    expect(keys(syncNl).sort()).toEqual(keys(syncEn).sort())
  })

  it('feature files do not override existing keys', () => {
    const base = new Set(keys(en))
    expect(keys(protectionEn).filter((k) => base.has(k))).toEqual([])
    expect(keys(m365En).filter((k) => base.has(k))).toEqual([])
    expect(keys(syncEn).filter((k) => base.has(k))).toEqual([])
  })
})
