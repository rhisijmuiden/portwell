import clsx from 'clsx'
import { Check, ChevronDown, CircleAlert, CloudUpload, RotateCcw, X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { formatBytes } from '../components/form'
import { uploads, useUploads } from '../lib/upload'

/** Floating panel with the upload queue (bottom right). */
export function UploadPanel() {
  const { t } = useTranslation()
  const items = useUploads()
  const [collapsed, setCollapsed] = useState(false)
  if (items.length === 0) return null
  const active = items.filter((i) => i.status === 'uploading' || i.status === 'queued')
  const conflicts = items.filter((i) => i.status === 'conflict')
  const total = items.reduce((n, i) => n + (i.status === 'cancelled' ? 0 : i.size), 0)
  const loaded = items.reduce((n, i) => n + (i.status === 'cancelled' ? 0 : i.loaded), 0)
  const pct = total ? Math.round((loaded / total) * 100) : 100
  const done = active.length === 0 && conflicts.length === 0
  return (
    <div className="pw-animate-in fixed right-4 bottom-4 z-40 w-[min(380px,calc(100vw-32px))] overflow-hidden rounded-xl border border-border bg-surface shadow-lg">
      <div className="flex items-center gap-3 border-b border-border px-4 py-3">
        <div className={clsx('grid size-8 place-items-center rounded-lg', done ? 'bg-success-soft text-success' : 'bg-primary-soft text-primary-soft-fg')}>
          {done ? <Check className="size-4" /> : <CloudUpload className="size-4" />}
        </div>
        <div className="min-w-0 flex-1">
          <div className="text-[13.5px] font-semibold">
            {done
              ? t('uploads.done', { count: items.filter((i) => i.status === 'done').length })
              : active.length === 0
                ? t('uploads.waiting', { count: conflicts.length })
                : t('uploads.running', { count: active.length })}
          </div>
          <div className="text-[12px] text-muted">{formatBytes(loaded)} / {formatBytes(total)} · {pct}%</div>
        </div>
        <button className="rounded-md p-1.5 text-muted hover:bg-surface-2 hover:text-fg" onClick={() => setCollapsed(!collapsed)} aria-label={t('uploads.toggle')}>
          <ChevronDown className={clsx('size-4 transition-transform', collapsed && 'rotate-180')} />
        </button>
        <button
          className="rounded-md p-1.5 text-muted hover:bg-surface-2 hover:text-fg"
          onClick={() => (done ? uploads.clearFinished() : uploads.cancel())}
          aria-label={done ? t('common.close') : t('uploads.cancelAll')}
          title={done ? t('common.close') : t('uploads.cancelAll')}
        >
          <X className="size-4" />
        </button>
      </div>
      <div className="h-1 bg-surface-2">
        <div className="h-full bg-primary transition-[width] duration-300" style={{ width: `${pct}%` }} />
      </div>
      {conflicts.length > 0 && (
        <div className="border-b border-border bg-warning-soft/60 px-4 py-2.5 text-[12.5px]">
          <div className="font-medium text-warning">{t('uploads.conflicts', { count: conflicts.length })}</div>
          <div className="mt-1.5 flex flex-wrap gap-1.5">
            <button className="rounded-md bg-surface px-2 py-1 font-medium ring-1 ring-border hover:ring-border-strong" onClick={() => uploads.resolve('', 'overwrite', true)}>{t('uploads.replaceAll')}</button>
            <button className="rounded-md bg-surface px-2 py-1 font-medium ring-1 ring-border hover:ring-border-strong" onClick={() => uploads.resolve('', 'rename', true)}>{t('uploads.keepAll')}</button>
            <button className="rounded-md px-2 py-1 text-muted hover:text-fg" onClick={() => uploads.resolve('', 'skip', true)}>{t('uploads.skipAll')}</button>
          </div>
        </div>
      )}
      {!collapsed && (
        <ul className="max-h-72 divide-y divide-border overflow-y-auto">
          {items.map((i) => (
            <li key={i.id} className="flex items-center gap-3 px-4 py-2">
              <div className="min-w-0 flex-1">
                <div className="truncate text-[13px] font-medium" title={i.dest}>{i.savedAs && !i.name.endsWith(i.savedAs) ? `${i.name} → ${i.savedAs}` : i.name}</div>
                {i.status === 'uploading' ? (
                  <div className="mt-1 h-1 overflow-hidden rounded-full bg-surface-2">
                    <div className="h-full rounded-full bg-primary transition-[width]" style={{ width: `${i.size ? (i.loaded / i.size) * 100 : 100}%` }} />
                  </div>
                ) : (
                  <div className={clsx('text-[11.5px]', i.status === 'error' ? 'text-danger' : i.status === 'conflict' ? 'text-warning' : 'text-muted')}>
                    {i.status === 'error' ? (i.code && ['quota_exceeded', 'infected', 'scan_failed'].includes(i.code) ? t(`uploadErrors.${i.code}`) : i.error) : t(`uploads.status.${i.status}`)} · {formatBytes(i.size)}
                  </div>
                )}
              </div>
              {i.status === 'done' && <Check className="size-4 text-success" />}
              {i.status === 'conflict' && (
                <div className="flex gap-1 text-[11.5px]">
                  <button className="rounded px-1.5 py-0.5 font-medium text-primary hover:bg-primary-soft" onClick={() => uploads.resolve(i.id, 'overwrite')}>{t('uploads.replace')}</button>
                  <button className="rounded px-1.5 py-0.5 font-medium text-primary hover:bg-primary-soft" onClick={() => uploads.resolve(i.id, 'rename')}>{t('uploads.keep')}</button>
                </div>
              )}
              {(i.status === 'error' || i.status === 'cancelled') && (
                <button className="rounded p-1 text-muted hover:text-fg" onClick={() => uploads.retry(i.id)} title={t('common.retry')} aria-label={t('common.retry')}>
                  {i.status === 'error' ? <CircleAlert className="size-4 text-danger" /> : <RotateCcw className="size-4" />}
                </button>
              )}
              {(i.status === 'uploading' || i.status === 'queued') && (
                <button className="rounded p-1 text-muted hover:text-fg" onClick={() => uploads.cancel(i.id)} aria-label={t('common.cancel')}>
                  <X className="size-3.5" />
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
