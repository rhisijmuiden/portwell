import clsx from 'clsx'
import { Check, Copy, X } from 'lucide-react'
import { useEffect, useId, useRef, useState, type InputHTMLAttributes, type ReactNode, type Ref, type SelectHTMLAttributes, type TextareaHTMLAttributes } from 'react'
import { useTranslation } from 'react-i18next'
import type { Perm } from '../lib/api'
import { Button } from './ui'

const control =
  'w-full rounded-md border border-border bg-surface px-3 text-[13.5px] text-fg outline-none transition-colors placeholder:text-[var(--pw-ink-400)] hover:border-border-strong focus:border-primary focus:ring-4 focus:ring-[var(--pw-ring)] disabled:cursor-not-allowed disabled:opacity-60'

export function Input({ className, ...rest }: InputHTMLAttributes<HTMLInputElement> & { ref?: Ref<HTMLInputElement> }) {
  return <input {...rest} className={clsx(control, 'h-9', className)} />
}

export function Textarea({ className, ...rest }: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea {...rest} className={clsx(control, 'min-h-24 py-2', className)} />
}

export function Select({ className, children, ...rest }: SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select {...rest} className={clsx(control, 'h-9 pr-8', className)}>
      {children}
    </select>
  )
}

/** A labelled form row. */
export function Field({ label, hint, error, children, className }: { label: ReactNode; hint?: ReactNode; error?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <label className={clsx('block', className)}>
      <span className="mb-1.5 block text-[13px] font-medium">{label}</span>
      {children}
      {hint && !error && <span className="mt-1 block text-[12.5px] text-muted">{hint}</span>}
      {error && <span className="mt-1 block text-[12.5px] text-danger">{error}</span>}
    </label>
  )
}

export function Toggle({ checked, onChange, label, description, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: ReactNode; description?: ReactNode; disabled?: boolean }) {
  const id = useId()
  return (
    <div className="flex items-start justify-between gap-4">
      <label htmlFor={id} className="min-w-0 cursor-pointer">
        <span className="block text-[13.5px] font-medium">{label}</span>
        {description && <span className="mt-0.5 block text-[12.5px] text-muted">{description}</span>}
      </label>
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className={clsx(
          'relative mt-0.5 inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors duration-150 disabled:opacity-50',
          checked ? 'bg-primary' : 'bg-[var(--pw-ink-300)] dark:bg-[var(--pw-ink-600)]',
        )}
      >
        <span className={clsx('inline-block size-4 rounded-full bg-white shadow transition-transform duration-150', checked ? 'translate-x-[18px]' : 'translate-x-0.5')} />
      </button>
    </div>
  )
}

export function Checkbox({ checked, onChange, label, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: ReactNode; disabled?: boolean }) {
  return (
    <label className={clsx('inline-flex cursor-pointer items-center gap-2 text-[13.5px]', disabled && 'cursor-not-allowed opacity-60')}>
      <input type="checkbox" className="size-4 accent-[var(--pw-primary)]" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  )
}

export const allPerms: Perm[] = ['read', 'write', 'delete']

/** Read / write / delete chips. */
export function PermPicker({ value, onChange, disabled }: { value: Perm[]; onChange: (v: Perm[]) => void; disabled?: boolean }) {
  const { t } = useTranslation()
  return (
    <div className="inline-flex rounded-md border border-border bg-surface p-0.5">
      {allPerms.map((p) => {
        const on = value.includes(p)
        return (
          <button
            key={p}
            type="button"
            disabled={disabled}
            aria-pressed={on}
            onClick={() => onChange(on ? value.filter((x) => x !== p) : allPerms.filter((x) => x === p || value.includes(x)))}
            className={clsx(
              'h-7 rounded-[5px] px-2.5 text-[12.5px] font-medium transition-colors disabled:opacity-50',
              on ? 'bg-primary-soft text-primary-soft-fg' : 'text-muted hover:text-fg',
            )}
          >
            {t(`perm.${p}`)}
          </button>
        )
      })}
    </div>
  )
}

export function PermBadges({ perms }: { perms: Perm[] }) {
  const { t } = useTranslation()
  if (perms.length === 0) return <span className="text-[12.5px] text-muted">{t('perm.none')}</span>
  return (
    <span className="inline-flex flex-wrap gap-1">
      {perms.map((p) => (
        <span key={p} className="rounded bg-surface-2 px-1.5 py-0.5 text-[11.5px] font-medium text-muted ring-1 ring-border ring-inset">
          {t(`perm.${p}`)}
        </span>
      ))}
    </span>
  )
}

/** A modal dialog using the native <dialog> element. */
export function Modal({ open, onClose, title, description, children, footer, wide }: { open: boolean; onClose: () => void; title: ReactNode; description?: ReactNode; children: ReactNode; footer?: ReactNode; wide?: boolean }) {
  const { t } = useTranslation()
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) {
      d.showModal()
      d.querySelector<HTMLElement>('[data-autofocus]')?.focus()
    }
    if (!open && d.open) d.close()
  }, [open])
  return (
    <dialog
      ref={ref}
      onClose={onClose}
      onMouseDown={(e) => e.target === ref.current && onClose()}
      className={clsx(
        'm-auto rounded-xl border border-border bg-surface p-0 text-fg shadow-lg backdrop:bg-black/45 backdrop:backdrop-blur-[2px]',
        wide ? 'w-[min(760px,calc(100vw-24px))]' : 'w-[min(520px,calc(100vw-24px))]',
      )}
    >
      {open && (
        <div className="pw-animate-in flex max-h-[85vh] flex-col">
          <div className="flex items-start justify-between gap-4 border-b border-border px-6 py-4">
            <div>
              <h2 className="text-[16px] font-semibold tracking-tight">{title}</h2>
              {description && <p className="mt-0.5 text-[13px] text-muted">{description}</p>}
            </div>
            <button type="button" onClick={onClose} className="-mr-2 rounded-md p-1.5 text-muted hover:bg-surface-2 hover:text-fg" aria-label={t('common.close')}>
              <X className="size-5" />
            </button>
          </div>
          <div className="flex-1 overflow-y-auto px-6 py-5">{children}</div>
          {footer && <div className="flex justify-end gap-2 border-t border-border bg-surface-2/50 px-6 py-3">{footer}</div>}
        </div>
      )}
    </dialog>
  )
}

/** Button that asks for confirmation inline before running onConfirm. */
export function ConfirmButton({ onConfirm, children, confirmLabel, loading, size = 'sm', icon }: { onConfirm: () => void; children: ReactNode; confirmLabel?: ReactNode; loading?: boolean; size?: 'sm' | 'md'; icon?: ReactNode }) {
  const { t } = useTranslation()
  const [armed, setArmed] = useState(false)
  useEffect(() => {
    if (!armed) return
    const id = setTimeout(() => setArmed(false), 4000)
    return () => clearTimeout(id)
  }, [armed])
  return armed ? (
    <Button type="button" size={size} variant="danger" loading={loading} onClick={() => { setArmed(false); onConfirm() }}>
      {confirmLabel ?? t('common.confirmDelete')}
    </Button>
  ) : (
    <Button type="button" size={size} variant="ghost" icon={icon} onClick={() => setArmed(true)} className="hover:text-danger">
      {children}
    </Button>
  )
}

export function CopyField({ value, label }: { value: string; label?: string }) {
  const { t } = useTranslation()
  const [copied, setCopied] = useState(false)
  return (
    <div className="flex items-stretch overflow-hidden rounded-md border border-border bg-surface-2">
      <code className="min-w-0 flex-1 truncate px-3 py-2 font-mono text-[12.5px] select-all" title={value} aria-label={label}>{value}</code>
      <button
        type="button"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(value)
            setCopied(true)
            setTimeout(() => setCopied(false), 1500)
          } catch {
            /* clipboard not available */
          }
        }}
        className="border-l border-border px-3 text-muted hover:bg-surface hover:text-fg"
        aria-label={t('common.copy')}
        title={t('common.copy')}
      >
        {copied ? <Check className="size-4 text-success" /> : <Copy className="size-4" />}
      </button>
    </div>
  )
}

export function ErrorNote({ error }: { error: unknown }) {
  if (!error) return null
  const msg = error instanceof Error ? error.message : String(error)
  return <p className="rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger" role="alert">{msg}</p>
}

export function EmptyState({ icon, title, description, action }: { icon: ReactNode; title: ReactNode; description?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center px-6 py-14 text-center">
      <div className="grid size-12 place-items-center rounded-xl bg-primary-soft text-primary-soft-fg">{icon}</div>
      <h3 className="mt-4 font-semibold">{title}</h3>
      {description && <p className="mt-1 max-w-sm text-[13px] text-muted">{description}</p>}
      {action && <div className="mt-5">{action}</div>}
    </div>
  )
}

/** Simple table primitives with the house style. */
export function Table({ children }: { children: ReactNode }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-left text-[13.5px]">{children}</table>
    </div>
  )
}

export function Th({ children, className }: { children?: ReactNode; className?: string }) {
  return <th className={clsx('border-b border-border px-5 py-2.5 text-[12px] font-semibold tracking-wide text-muted uppercase', className)}>{children}</th>
}

export function Td({ children, className }: { children?: ReactNode; className?: string }) {
  return <td className={clsx('border-b border-border px-5 py-3 align-middle', className)}>{children}</td>
}

export function StatusDot({ tone }: { tone: 'success' | 'danger' | 'neutral' | 'warning' }) {
  return (
    <span
      className={clsx(
        'inline-block size-2 rounded-full',
        tone === 'success' && 'bg-success shadow-[0_0_0_3px_var(--pw-success-soft)]',
        tone === 'danger' && 'bg-danger shadow-[0_0_0_3px_var(--pw-danger-soft)]',
        tone === 'warning' && 'bg-warning',
        tone === 'neutral' && 'bg-[var(--pw-ink-400)]',
      )}
    />
  )
}

export function Avatar({ name }: { name: string }) {
  const initials = name
    .split(/[\s@._-]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((p) => p[0]?.toUpperCase())
    .join('')
  return (
    <span className="grid size-8 shrink-0 place-items-center rounded-full bg-primary-soft text-[12px] font-semibold text-primary-soft-fg" aria-hidden>
      {initials || '?'}
    </span>
  )
}

export function formatBytes(n: number): string {
  if (!n) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  const i = Math.min(Math.floor(Math.log(n) / Math.log(1024)), u.length - 1)
  return `${(n / 1024 ** i).toFixed(i ? 1 : 0)} ${u[i]}`
}
