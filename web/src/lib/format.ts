import type { TFunction } from 'i18next'

export function formatUptime(seconds: number, t: TFunction): string {
  const d = Math.floor(seconds / 86400)
  const h = Math.floor((seconds % 86400) / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  if (d > 0) return `${t('time.days', { count: d })} ${t('time.hours', { count: h })}`
  if (h > 0) return `${t('time.hours', { count: h })} ${t('time.minutes', { count: m })}`
  return t('time.minutes', { count: Math.max(m, 1) })
}

export function formatDate(iso: string, lang: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime()) || d.getFullYear() < 2000) return iso
  return new Intl.DateTimeFormat(lang, { dateStyle: 'medium', timeStyle: 'short' }).format(d)
}

export function relativeTime(iso: string, lang: string, t: TFunction): string {
  const diff = (new Date(iso).getTime() - Date.now()) / 1000
  if (Math.abs(diff) < 45) return t('time.justNow')
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: 'auto' })
  if (Math.abs(diff) < 3600) return rtf.format(Math.round(diff / 60), 'minute')
  if (Math.abs(diff) < 86400) return rtf.format(Math.round(diff / 3600), 'hour')
  return rtf.format(Math.round(diff / 86400), 'day')
}
