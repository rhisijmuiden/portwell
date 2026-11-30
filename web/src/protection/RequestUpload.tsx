import clsx from 'clsx'
import { CircleCheck, CloudUpload, Inbox, Loader2 } from 'lucide-react'
import { useRef, useState, type DragEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Field, formatBytes, Input } from '../components/form'
import { Button, Card } from '../components/ui'
import type { PublicLink } from '../lib/api'
import { requestUploadUrl } from '../lib/protection'
import { readDrop, readInput, uploads, useUploads, type Dropped } from '../lib/upload'

function load(key: string) {
  try {
    return localStorage.getItem(key) ?? ''
  } catch {
    return ''
  }
}
function save(key: string, v: string) {
  try {
    localStorage.setItem(key, v)
  } catch {
    /* private mode */
  }
}

/** What an outside party sees on an upload request link: a drop zone, never the folder. */
export function RequestUpload({ token, d }: { token: string; d: PublicLink }) {
  const { t } = useTranslation()
  const [name, setName] = useState(() => load('pw.request.name'))
  const [email, setEmail] = useState(() => load('pw.request.email'))
  const [drag, setDrag] = useState(0)
  const input = useRef<HTMLInputElement>(null)
  const items = useUploads()
  const needName = !!d.requireName && !name.trim()
  const emailBad = !!email && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)
  const blocked = needName || emailBad || !d.allowUpload || d.uploadsLeft === 0
  const send = (files: Dropped[]) => {
    if (blocked || files.length === 0) return
    save('pw.request.name', name.trim())
    save('pw.request.email', email.trim())
    uploads.add(files, '/', (dest) => requestUploadUrl(token, dest, name.trim(), email.trim()))
  }
  const onDrop = async (e: DragEvent) => {
    e.preventDefault()
    setDrag(0)
    send((await readDrop(e.dataTransfer)).files)
  }
  const done = items.filter((i) => i.status === 'done')
  const busy = items.some((i) => i.status === 'uploading' || i.status === 'queued')
  return (
    <div className="grid gap-6 lg:grid-cols-5">
      <Card className="p-6 lg:col-span-2">
        <div className="grid size-11 place-items-center rounded-xl bg-primary-soft text-primary-soft-fg"><Inbox className="size-5" /></div>
        <h2 className="mt-4 text-lg font-semibold tracking-tight">{t('requestPage.heading', { name: d.owner })}</h2>
        {d.message ? (
          <p className="mt-3 rounded-r-lg border-l-[3px] border-accent bg-surface-2 px-4 py-3 text-[13.5px] whitespace-pre-line">{d.message}</p>
        ) : (
          <p className="mt-2 text-[13.5px] text-muted">{t('requestPage.intro')}</p>
        )}
        <div className="mt-5 space-y-4">
          <Field label={d.requireName ? t('requestPage.name') : t('requestPage.nameOptional')}>
            <Input value={name} maxLength={120} autoComplete="name" onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label={t('requestPage.email')} hint={t('requestPage.emailHint')} error={emailBad ? t('requestPage.emailBad') : undefined}>
            <Input type="email" value={email} maxLength={200} autoComplete="email" onChange={(e) => setEmail(e.target.value)} />
          </Field>
        </div>
        <p className="mt-5 text-[12px] text-muted">{t('requestPage.privacy')}</p>
      </Card>

      <div className="space-y-4 lg:col-span-3">
        <button
          type="button"
          disabled={blocked}
          onClick={() => input.current?.click()}
          onDragEnter={(e) => { e.preventDefault(); setDrag((x) => x + 1) }}
          onDragLeave={() => setDrag((x) => Math.max(0, x - 1))}
          onDragOver={(e) => e.preventDefault()}
          onDrop={onDrop}
          className={clsx(
            'flex min-h-64 w-full flex-col items-center justify-center rounded-xl border-2 border-dashed px-6 py-10 text-center transition-colors',
            blocked ? 'cursor-not-allowed border-border bg-surface opacity-70' : drag > 0 ? 'border-primary bg-primary-soft/60' : 'border-border-strong bg-surface hover:border-primary hover:bg-primary-soft/30',
          )}
        >
          <CloudUpload className={clsx('size-12', blocked ? 'text-muted' : 'text-primary')} strokeWidth={1.5} />
          <div className="mt-4 text-lg font-semibold">{t('requestPage.drop')}</div>
          <div className="mt-1 text-[13px] text-muted">
            {d.uploadsLeft === 0 ? t('requestPage.full') : needName ? t('requestPage.nameFirst') : t('requestPage.dropDesc')}
          </div>
          {d.uploadsLeft !== undefined && d.uploadsLeft > 0 && <div className="mt-3 text-[12px] text-muted">{t('requestPage.left', { count: d.uploadsLeft })}</div>}
        </button>
        <input ref={input} type="file" multiple hidden onChange={(e) => { send(readInput(e.target.files)); e.target.value = '' }} />

        {items.length > 0 && (
          <Card className="pw-animate-in overflow-hidden">
            <div className="flex items-center gap-2 border-b border-border px-4 py-3 text-[13.5px] font-semibold">
              {busy ? <Loader2 className="size-4 animate-spin text-primary" /> : <CircleCheck className="size-4 text-success" />}
              {busy ? t('requestPage.sending') : t('requestPage.sent', { count: done.length })}
            </div>
            <ul className="max-h-72 overflow-y-auto">
              {items.map((i) => (
                <li key={i.id} className="flex items-center gap-3 border-b border-border px-4 py-2 text-[13px] last:border-b-0">
                  <span className="min-w-0 flex-1 truncate">{i.savedAs ?? i.name}</span>
                  <span className="text-[12px] text-muted tabular-nums">{formatBytes(i.size)}</span>
                  <span className={clsx('w-28 text-right text-[12px]', i.status === 'error' ? 'text-danger' : i.status === 'done' ? 'text-success' : 'text-muted')}>
                    {i.status === 'error' ? (i.code && ['quota_exceeded', 'infected', 'scan_failed'].includes(i.code) ? t(`uploadErrors.${i.code}`) : i.error) : i.status === 'uploading' ? `${Math.round((i.loaded / Math.max(i.size, 1)) * 100)}%` : t(`uploads.status.${i.status}`)}
                  </span>
                </li>
              ))}
            </ul>
            {!busy && done.length > 0 && (
              <div className="border-t border-border bg-success-soft/50 px-4 py-3 text-[13px]">
                {t('requestPage.thanks', { name: d.owner })}
                <Button size="sm" variant="ghost" className="ml-2" onClick={() => input.current?.click()} disabled={blocked}>{t('requestPage.more')}</Button>
              </div>
            )}
          </Card>
        )}
      </div>
    </div>
  )
}
