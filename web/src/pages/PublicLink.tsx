import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { ChevronRight, CloudUpload, Download, Eye, Folder, Languages, Loader2, Lock, Upload } from 'lucide-react'
import { useCallback, useMemo, useRef, useState, type DragEvent, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { ErrorNote, formatBytes } from '../components/form'
import { LogoMark, Wordmark } from '../components/Logo'
import { Button, Card } from '../components/ui'
import { crumbs, kindIcon, kindOf, kindTone, previewable } from '../files/kinds'
import { Preview } from '../files/Preview'
import { UploadPanel } from '../files/UploadPanel'
import { languages } from '../i18n'
import { api, ApiError, fileUrl, type FileEntry } from '../lib/api'
import { formatDate, relativeTime } from '../lib/format'
import { readDrop, readInput, uploads, type Dropped } from '../lib/upload'
import { RequestUpload } from '../protection/RequestUpload'

/** The page a recipient sees when opening a sharing link (/s/<token>). */
export function PublicLink({ token }: { token: string }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const info = useQuery({ queryKey: ['public', token], queryFn: () => api.publicLink(token), retry: false })
  const d = info.data
  const [sub, setSub] = useState('/')
  const unlocked = !!d?.unlocked
  const isRequest = d?.kind === 'request'
  const list = useQuery({ queryKey: ['public', token, 'list', sub], queryFn: () => api.publicList(token, sub), enabled: !!d?.isDir && unlocked && !isRequest })
  const [pw, setPw] = useState('')
  const unlock = useMutation({ mutationFn: () => api.unlockLink(token, pw), onSuccess: () => qc.invalidateQueries({ queryKey: ['public', token] }) })
  const [preview, setPreview] = useState<number | null>(null)
  const [drag, setDrag] = useState(0)
  const input = useRef<HTMLInputElement>(null)

  const entries = list.data?.entries ?? []
  const files = useMemo(() => entries.filter((e) => !e.isDir), [entries])
  const refresh = useCallback(() => qc.invalidateQueries({ queryKey: ['public', token, 'list'] }), [qc, token])
  const upload = (dropped: Dropped[]) => uploads.add(dropped, sub, (dest) => fileUrl.publicUpload(token, dest), refresh)
  const onDrop = async (e: DragEvent) => {
    e.preventDefault()
    setDrag(0)
    if (!d?.allowUpload || !unlocked || isRequest) return
    upload((await readDrop(e.dataTransfer)).files)
  }
  const notFound = info.error instanceof ApiError && info.error.status === 404

  return (
    <div
      className="min-h-full bg-bg"
      onDragEnter={(e) => d?.allowUpload && !isRequest && e.dataTransfer.types.includes('Files') && setDrag((x) => x + 1)}
      onDragLeave={() => setDrag((x) => Math.max(0, x - 1))}
      onDragOver={(e) => e.preventDefault()}
      onDrop={onDrop}
    >
      <header className="relative overflow-hidden bg-sidebar text-white">
        <div className="pointer-events-none absolute -top-32 -left-24 size-96 rounded-full bg-harbor-500/25 blur-3xl" aria-hidden />
        <div className="pointer-events-none absolute -right-16 -bottom-40 size-80 rounded-full bg-[var(--pw-beacon-400)]/10 blur-3xl" aria-hidden />
        <div className="relative mx-auto flex max-w-5xl items-center gap-3 px-4 py-4 sm:px-8">
          <LogoMark className="size-8" />
          <Wordmark className="text-sidebar-strong" />
          <label className="relative ml-auto flex items-center">
            <Languages className="pointer-events-none absolute left-2.5 size-4 text-sidebar-fg" aria-hidden />
            <select className="h-8 appearance-none rounded-md border border-white/10 bg-white/5 pr-3 pl-8 text-[13px] text-white" value={i18n.resolvedLanguage} onChange={(e) => i18n.changeLanguage(e.target.value)} aria-label={t('topbar.language')}>
              {languages.map((l) => <option key={l.code} value={l.code} className="text-black">{l.label}</option>)}
            </select>
          </label>
        </div>
        {d && (
          <div className="relative mx-auto max-w-5xl px-4 pt-6 pb-10 sm:px-8">
            <p className="text-[13px] text-sidebar-fg">{isRequest ? t('requestPage.from', { name: d.owner }) : t('public.sharedBy', { name: d.owner })}</p>
            <h1 className="mt-1 flex items-center gap-3 text-2xl font-semibold tracking-tight break-all sm:text-3xl">{isRequest ? d.title || d.name : d.name}</h1>
            <p className="mt-2 text-[13px] text-sidebar-fg">
              {isRequest ? t('requestPage.sub') : d.isDir ? t('public.folder') : `${formatBytes(d.size ?? 0)} · ${d.modTime ? formatDate(d.modTime, i18n.language) : ''}`}
              {d.expiresAt && ` · ${t('public.expires', { date: formatDate(d.expiresAt, i18n.language) })}`}
            </p>
          </div>
        )}
      </header>

      <main className="relative mx-auto -mt-6 max-w-5xl px-4 pb-16 sm:px-8">
        {info.isLoading && <Card className="grid place-items-center py-16"><Loader2 className="size-6 animate-spin text-muted" /></Card>}
        {(notFound || (info.error && !notFound)) && (
          <Card className="mt-10 px-6 py-14 text-center">
            <h1 className="text-lg font-semibold">{t('public.goneTitle')}</h1>
            <p className="mt-1 text-[13.5px] text-muted">{t('public.gone')}</p>
          </Card>
        )}

        {d && !unlocked && (
          <Card className="mx-auto max-w-sm p-6">
            <div className="mx-auto grid size-12 place-items-center rounded-xl bg-primary-soft text-primary-soft-fg"><Lock className="size-6" /></div>
            <h2 className="mt-4 text-center font-semibold">{t('public.locked')}</h2>
            <p className="mt-1 text-center text-[13px] text-muted">{t('public.lockedDesc')}</p>
            <form
              className="mt-5 space-y-3"
              onSubmit={(e: FormEvent) => {
                e.preventDefault()
                unlock.mutate()
              }}
            >
              <input type="password" autoFocus value={pw} onChange={(e) => setPw(e.target.value)} placeholder={t('login.password')} className="h-10 w-full rounded-md border border-border bg-surface px-3 text-[13.5px] outline-none focus:border-primary focus:ring-4 focus:ring-[var(--pw-ring)]" />
              <ErrorNote error={unlock.error} />
              <Button type="submit" variant="primary" className="w-full" loading={unlock.isPending} disabled={!pw}>{t('public.unlock')}</Button>
            </form>
          </Card>
        )}

        {d && unlocked && !d.isDir && (
          <Card className="flex flex-col items-center px-6 py-10 text-center">
            {(() => {
              const e: FileEntry = { name: d.name, path: '/', isDir: false, size: d.size ?? 0, modTime: d.modTime ?? '' }
              const k = kindOf(e)
              const Icon = kindIcon[k]
              return (
                <>
                  {k === 'image' && !d.name.toLowerCase().endsWith('.svg') ? (
                    <img src={fileUrl.publicDownload(token, '/', true)} alt={d.name} className="max-h-[55vh] max-w-full rounded-lg object-contain shadow-md" />
                  ) : (
                    <div className={clsx('grid size-20 place-items-center rounded-2xl', kindTone[k])}><Icon className="size-10" strokeWidth={1.4} /></div>
                  )}
                  <div className="mt-6 flex flex-wrap justify-center gap-2">
                    <a href={fileUrl.publicDownload(token)} className="inline-flex h-10 items-center gap-2 rounded-md bg-primary px-5 text-sm font-medium text-primary-fg shadow-sm hover:bg-primary-hover">
                      <Download className="size-4" />{t('public.download', { size: formatBytes(d.size ?? 0) })}
                    </a>
                    {previewable(e) && k !== 'image' && (
                      <Button icon={<Eye className="size-4" />} onClick={() => setPreview(0)} className="h-10">{t('files.preview')}</Button>
                    )}
                  </div>
                  {preview !== null && <Preview files={[e]} index={0} onIndex={() => {}} onClose={() => setPreview(null)} url={(_, inline) => fileUrl.publicDownload(token, '/', inline)} />}
                </>
              )
            })()}
          </Card>
        )}

        {d && unlocked && isRequest && <RequestUpload token={token} d={d} />}

        {d && unlocked && d.isDir && !isRequest && (
          <Card className="overflow-hidden">
            <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3">
              <nav className="flex min-w-0 flex-1 flex-wrap items-center gap-0.5 text-[14px]">
                <button className={clsx('rounded-md px-2 py-1', sub === '/' ? 'font-semibold' : 'text-muted hover:bg-surface-2')} onClick={() => setSub('/')}>{d.name}</button>
                {crumbs(sub).map((c) => (
                  <span key={c.path} className="inline-flex items-center gap-0.5">
                    <ChevronRight className="size-4 text-muted" />
                    <button className={clsx('rounded-md px-2 py-1', c.path === sub ? 'font-semibold' : 'text-muted hover:bg-surface-2')} onClick={() => setSub(c.path)}>{c.name}</button>
                  </span>
                ))}
              </nav>
              {d.allowUpload && <Button size="sm" variant="primary" icon={<Upload className="size-4" />} onClick={() => input.current?.click()}>{t('files.upload')}</Button>}
              <a href={fileUrl.publicZip(token, sub)} className="inline-flex h-8 items-center gap-2 rounded-md border border-border bg-surface px-3 text-[13px] font-medium shadow-sm hover:bg-surface-2">
                <Download className="size-4" />{t('public.downloadAll')}
              </a>
            </div>
            {d.allowUpload && (
              <button onClick={() => input.current?.click()} className="flex w-full items-center gap-3 border-b border-dashed border-border bg-primary-soft/30 px-4 py-3 text-left text-[13px] hover:bg-primary-soft/60">
                <CloudUpload className="size-5 text-primary" />
                <span><span className="font-medium">{t('public.dropTitle')}</span> <span className="text-muted">{t('public.dropDesc')}</span></span>
              </button>
            )}
            {list.isLoading && <div className="grid place-items-center py-16"><Loader2 className="size-6 animate-spin text-muted" /></div>}
            {list.data && entries.length === 0 && <p className="px-4 py-14 text-center text-[13.5px] text-muted">{t('public.emptyFolder')}</p>}
            <ul>
              {entries.map((e) => {
                const k = kindOf(e)
                const Icon = kindIcon[k]
                return (
                  <li key={e.path} className="flex items-center gap-3 border-b border-border px-4 py-2.5 last:border-b-0 hover:bg-surface-2/60">
                    <span className={clsx('grid size-8 shrink-0 place-items-center rounded-lg', kindTone[k])}>{e.isDir ? <Folder className="size-4" /> : <Icon className="size-4" />}</span>
                    <button
                      className="min-w-0 flex-1 truncate text-left text-[13.5px] font-medium hover:text-primary"
                      onClick={() => (e.isDir ? setSub(e.path) : previewable(e) ? setPreview(files.indexOf(e)) : (window.location.href = fileUrl.publicDownload(token, e.path)))}
                    >
                      {e.name}
                    </button>
                    <span className="hidden w-24 text-right text-[12.5px] text-muted tabular-nums sm:block">{e.isDir ? '' : formatBytes(e.size)}</span>
                    <span className="hidden w-28 text-[12.5px] text-muted md:block">{relativeTime(e.modTime, i18n.language, t)}</span>
                    <a href={e.isDir ? fileUrl.publicZip(token, e.path) : fileUrl.publicDownload(token, e.path)} className="rounded-md p-1.5 text-muted hover:bg-surface hover:text-fg" aria-label={t('files.download')} title={t('files.download')}>
                      <Download className="size-4" />
                    </a>
                  </li>
                )
              })}
            </ul>
            {preview !== null && (
              <Preview files={files} index={preview} onIndex={setPreview} onClose={() => setPreview(null)} url={(e, inline) => fileUrl.publicDownload(token, e.path, inline)} />
            )}
          </Card>
        )}
        <p className="mt-8 text-center text-[12px] text-muted">{t('public.footer')}</p>
      </main>

      {drag > 0 && d?.allowUpload && unlocked && !isRequest && (
        <div className="pointer-events-none fixed inset-0 z-30 grid place-items-center bg-[color-mix(in_srgb,var(--pw-harbor-950)_55%,transparent)] backdrop-blur-[2px]">
          <div className="pw-animate-in flex flex-col items-center rounded-2xl border-2 border-dashed border-harbor-300 bg-surface/95 px-14 py-10 text-center">
            <CloudUpload className="size-10 text-primary" />
            <div className="mt-3 text-lg font-semibold">{t('public.dropTitle')}</div>
          </div>
        </div>
      )}
      <input ref={input} type="file" multiple hidden onChange={(e) => { upload(readInput(e.target.files)); e.target.value = '' }} />
      {!isRequest && <UploadPanel />}
    </div>
  )
}
