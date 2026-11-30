import { ArrowDownToLine, ArrowUpFromLine } from 'lucide-react'
import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import type { Bandwidth } from '../lib/security'
import { Field, Input } from './form'

/** Human-readable rate for a KiB/s value. */
export function rateLabel(kbps: number, t: TFunction): string {
  if (!kbps) return t('bandwidth.unlimited')
  if (kbps >= 1024) return `${(kbps / 1024).toFixed(kbps % 1024 ? 1 : 0)} MB/s`
  return `${kbps} KB/s`
}

/** Upload and download limit inputs (KB/s, 0 = no limit). */
export function BandwidthFields({ value, onChange, disabled }: { value: Bandwidth; onChange: (b: Bandwidth) => void; disabled?: boolean }) {
  const { t } = useTranslation()
  const num = (s: string) => Math.max(0, Math.floor(Number(s) || 0))
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      <Field label={<span className="inline-flex items-center gap-1.5"><ArrowUpFromLine className="size-3.5" />{t('bandwidth.up')}</span>} hint={rateLabel(value.upKBps, t)}>
        <Input type="number" min={0} inputMode="numeric" disabled={disabled} value={value.upKBps || ''} placeholder="0" onChange={(e) => onChange({ ...value, upKBps: num(e.target.value) })} />
      </Field>
      <Field label={<span className="inline-flex items-center gap-1.5"><ArrowDownToLine className="size-3.5" />{t('bandwidth.down')}</span>} hint={rateLabel(value.downKBps, t)}>
        <Input type="number" min={0} inputMode="numeric" disabled={disabled} value={value.downKBps || ''} placeholder="0" onChange={(e) => onChange({ ...value, downKBps: num(e.target.value) })} />
      </Field>
    </div>
  )
}
