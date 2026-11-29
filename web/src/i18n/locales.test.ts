import { describe, expect, it } from 'vitest'
import en from './locales/en.json'
import nl from './locales/nl.json'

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
  })
})
