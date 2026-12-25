import clsx from 'clsx'
import { Check, ChevronDown, SlidersHorizontal } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { Perm } from '../lib/api'

/** All rights, in display order (see docs/dev/permissions-contract.md). */
export const allPerms: Perm[] = ['list', 'download', 'upload', 'append', 'overwrite', 'rename', 'delete', 'mkdir']

export type PresetKey = 'readOnly' | 'uploadOnly' | 'readWrite' | 'full'

export const permPresets: Record<PresetKey, Perm[]> = {
  readOnly: ['list', 'download'],
  uploadOnly: ['list', 'upload', 'mkdir'],
  readWrite: ['list', 'download', 'upload', 'append', 'overwrite', 'rename', 'mkdir'],
  full: allPerms,
}
const presetKeys = Object.keys(permPresets) as PresetKey[]

const sorted = (v: Perm[]) => allPerms.filter((p) => v.includes(p))

/** The preset that exactly matches v, if any. */
export function presetOf(v: Perm[]): PresetKey | null {
  const s = sorted(v).join(',')
  return presetKeys.find((k) => permPresets[k].join(',') === s) ?? null
}

const selectCls =
  'h-8 appearance-none rounded-md border border-border bg-surface pr-8 pl-3 text-[13px] font-medium text-fg outline-none transition-colors hover:border-border-strong focus:border-primary focus:ring-4 focus:ring-[var(--pw-ring)] disabled:cursor-not-allowed disabled:opacity-60'

function PresetSelect({ value, onChange, disabled, label }: { value: Perm[]; onChange: (v: Perm[]) => void; disabled?: boolean; label?: string }) {
  const { t } = useTranslation()
  const preset = presetOf(value)
  return (
    <span className="relative inline-flex">
      <select
        aria-label={label ?? t('perm.preset')}
        className={selectCls}
        disabled={disabled}
        value={preset ?? 'custom'}
        onChange={(e) => {
          const k = e.target.value as PresetKey | 'custom'
          if (k !== 'custom') onChange([...permPresets[k]])
        }}
      >
        {presetKeys.map((k) => (
          <option key={k} value={k}>{t(`perm.presets.${k}`)}</option>
        ))}
        <option value="custom" disabled={preset !== null}>{t('perm.presets.custom')}</option>
      </select>
      <ChevronDown className="pointer-events-none absolute top-1/2 right-2.5 size-3.5 -translate-y-1/2 text-muted" aria-hidden />
    </span>
  )
}

function PermGrid({ value, onChange, disabled }: { value: Perm[]; onChange: (v: Perm[]) => void; disabled?: boolean }) {
  const { t } = useTranslation()
  return (
    <div className="grid gap-1.5 sm:grid-cols-2" role="group" aria-label={t('perm.rights')}>
      {allPerms.map((p) => {
        const on = value.includes(p)
        return (
          <button
            key={p}
            type="button"
            role="checkbox"
            aria-checked={on}
            disabled={disabled}
            title={t(`perm.${p}Desc`)}
            onClick={() => onChange(sorted(on ? value.filter((x) => x !== p) : [...value, p]))}
            className={clsx(
              'group flex items-start gap-2.5 rounded-md border px-2.5 py-2 text-left transition-colors outline-none focus-visible:ring-4 focus-visible:ring-[var(--pw-ring)] disabled:cursor-not-allowed disabled:opacity-50',
              on ? 'border-primary/50 bg-primary-soft/50' : 'border-border bg-surface hover:border-border-strong',
            )}
          >
            <span
              className={clsx(
                'mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-[4px] border transition-colors',
                on ? 'border-primary bg-primary text-white' : 'border-border-strong bg-surface',
              )}
              aria-hidden
            >
              {on && <Check className="size-3" strokeWidth={3} />}
            </span>
            <span className="min-w-0">
              <span className="block text-[13px] font-medium leading-tight">{t(`perm.${p}`)}</span>
              <span className="mt-0.5 block text-[11.5px] leading-snug text-muted">{t(`perm.${p}Desc`)}</span>
            </span>
          </button>
        )
      })}
    </div>
  )
}

/**
 * Permission editor: a preset select plus the eight individual rights.
 * `compact` (for list rows) shows the preset select and opens the grid on
 * demand; the full variant always shows the grid.
 */
export function PermPicker({ value, onChange, disabled, compact, label }: { value: Perm[]; onChange: (v: Perm[]) => void; disabled?: boolean; compact?: boolean; label?: string }) {
  const { t } = useTranslation()
  const id = useId()
  const [open, setOpen] = useState(() => !compact || presetOf(value) === null)
  if (!compact) {
    return (
      <div className="space-y-2.5">
        <div className="flex flex-wrap items-center gap-2">
          <PresetSelect value={value} onChange={onChange} disabled={disabled} label={label} />
          {value.length === 0 && <span className="text-[12.5px] text-muted">{t('perm.none')}</span>}
        </div>
        <PermGrid value={value} onChange={onChange} disabled={disabled} />
      </div>
    )
  }
  return (
    <div className="w-full space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <PresetSelect value={value} onChange={onChange} disabled={disabled} label={label} />
        <button
          type="button"
          aria-expanded={open}
          aria-controls={id}
          onClick={() => setOpen(!open)}
          className="inline-flex h-8 items-center gap-1.5 rounded-md px-2 text-[12.5px] font-medium text-muted transition-colors hover:bg-surface-2 hover:text-fg focus-visible:ring-4 focus-visible:ring-[var(--pw-ring)] focus-visible:outline-none"
        >
          <SlidersHorizontal className="size-3.5" aria-hidden />
          {t('perm.customise')}
        </button>
        {!open && <PermBadges perms={value} />}
      </div>
      {open && (
        <div id={id}>
          <PermGrid value={value} onChange={onChange} disabled={disabled} />
        </div>
      )}
    </div>
  )
}

/** Read-only view: the preset name when it matches one, else each right. */
export function PermBadges({ perms, emptyLabel }: { perms: Perm[]; emptyLabel?: string }) {
  const { t } = useTranslation()
  const chip = 'rounded bg-surface-2 px-1.5 py-0.5 text-[11.5px] font-medium text-muted ring-1 ring-border ring-inset'
  if (perms.length === 0) return <span className="text-[12.5px] text-muted">{emptyLabel ?? t('perm.none')}</span>
  const preset = presetOf(perms)
  if (preset) {
    return (
      <span className={clsx(chip, preset === 'full' && 'bg-primary-soft text-primary-soft-fg ring-0')} title={sorted(perms).map((p) => t(`perm.${p}`)).join(', ')}>
        {t(`perm.presets.${preset}`)}
      </span>
    )
  }
  return (
    <span className="inline-flex flex-wrap gap-1">
      {sorted(perms).map((p) => (
        <span key={p} className={chip} title={t(`perm.${p}Desc`)}>{t(`perm.${p}`)}</span>
      ))}
    </span>
  )
}
