import { ChevronLeft, ChevronRight, Download, Loader2, X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { formatBytes } from '../components/form'
import type { FileEntry } from '../lib/api'
import { formatDate } from '../lib/format'
import { kindIcon, kindOf, kindTone, previewable } from './kinds'

const TEXT_LIMIT = 512 * 1024

function TextView({ url }: { url: string }) {
  const { t } = useTranslation()
  const [text, setText] = useState<string | null>(null)
  const [cut, setCut] = useState(false)
  const [err, setErr] = useState(false)
  useEffect(() => {
    const ctl = new AbortController()
    setText(null)
    fetch(url, { headers: { Range: `bytes=0-${TEXT_LIMIT - 1}` }, credentials: 'same-origin', signal: ctl.signal })
      .then(async (r) => {
        if (!r.ok && r.status !== 206) throw new Error(String(r.status))
        const total = Number((r.headers.get('Content-Range') ?? '').split('/')[1])
        setCut(r.status === 206 && total > TEXT_LIMIT)
        setText(await r.text())
      })
      .catch((e) => e.name !== 'AbortError' && setErr(true))
    return () => ctl.abort()
  }, [url])
  if (err) return <p className="text-sidebar-fg">{t('preview.failed')}</p>
  if (text === null) return <Loader2 className="size-6 animate-spin text-sidebar-fg" />
  return (
    <div className="flex h-full w-full max-w-5xl flex-col overflow-hidden rounded-lg border border-white/10 bg-[var(--pw-ink-950,#0b1416)]">
      <pre className="flex-1 overflow-auto p-5 font-mono text-[12.5px] leading-relaxed whitespace-pre-wrap text-[#d7e3e4]">{text}</pre>
      {cut && <div className="border-t border-white/10 px-5 py-2 text-[12px] text-sidebar-fg">{t('preview.truncated')}</div>}
    </div>
  )
}

/** Full-screen preview with keyboard navigation between files. */
export function Preview({ files, index, onIndex, onClose, url }: { files: FileEntry[]; index: number; onIndex: (i: number) => void; onClose: () => void; url: (e: FileEntry, inline: boolean) => string }) {
  const { t, i18n } = useTranslation()
  const e = files[index]
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    ref.current?.focus()
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') onClose()
      if (ev.key === 'ArrowRight' && index < files.length - 1) onIndex(index + 1)
      if (ev.key === 'ArrowLeft' && index > 0) onIndex(index - 1)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [index, files.length, onClose, onIndex])
  if (!e) return null
  const kind = kindOf(e)
  const Icon = kindIcon[kind]
  const svg = e.name.toLowerCase().endsWith('.svg')
  const src = url(e, true)
  let body
  if (!previewable(e)) {
    body = (
      <div className="flex flex-col items-center text-center text-sidebar-fg">
        <div className={`grid size-20 place-items-center rounded-2xl ${kindTone[kind]}`}><Icon className="size-10" strokeWidth={1.4} /></div>
        <p className="mt-5 text-[15px] font-medium text-white">{t('preview.none')}</p>
        <a href={url(e, false)} className="mt-4 inline-flex h-9 items-center gap-2 rounded-md bg-primary px-4 text-sm font-medium text-primary-fg hover:bg-primary-hover">
          <Download className="size-4" />{t('files.download')}
        </a>
      </div>
    )
  } else if (kind === 'image' && !svg) {
    body = <img key={src} src={src} alt={e.name} className="pw-animate-in max-h-full max-w-full rounded-md object-contain shadow-2xl" />
  } else if (kind === 'video') {
    body = <video key={src} src={src} controls autoPlay className="max-h-full max-w-full rounded-md bg-black shadow-2xl" />
  } else if (kind === 'audio') {
    body = (
      <div className="flex w-full max-w-md flex-col items-center gap-6">
        <div className={`grid size-28 place-items-center rounded-3xl ${kindTone.audio}`}><Icon className="size-14" strokeWidth={1.3} /></div>
        <audio key={src} src={src} controls autoPlay className="w-full" />
      </div>
    )
  } else if (kind === 'pdf') {
    body = <iframe key={src} src={src} title={e.name} className="h-full w-full max-w-5xl rounded-md bg-white shadow-2xl" />
  } else {
    body = <TextView url={src} />
  }
  return (
    <div ref={ref} tabIndex={-1} role="dialog" aria-modal aria-label={e.name} className="fixed inset-0 z-50 flex flex-col bg-[rgb(6_14_16/0.94)] backdrop-blur-sm outline-none">
      <div className="flex h-14 shrink-0 items-center gap-3 px-4 text-white sm:px-6">
        <div className={`grid size-8 place-items-center rounded-md ${kindTone[kind]}`}><Icon className="size-4" /></div>
        <div className="min-w-0 flex-1">
          <div className="truncate text-[14px] font-semibold">{e.name}</div>
          <div className="text-[12px] text-sidebar-fg">{formatBytes(e.size)} · {formatDate(e.modTime, i18n.language)} · {index + 1} / {files.length}</div>
        </div>
        <a href={url(e, false)} className="inline-flex h-9 items-center gap-2 rounded-md bg-white/10 px-3 text-[13px] font-medium hover:bg-white/15">
          <Download className="size-4" /><span className="hidden sm:inline">{t('files.download')}</span>
        </a>
        <button onClick={onClose} className="rounded-md p-2 hover:bg-white/10" aria-label={t('common.close')}><X className="size-5" /></button>
      </div>
      <div className="relative flex min-h-0 flex-1 items-center justify-center px-4 pb-6 sm:px-16" onClick={(ev) => ev.target === ev.currentTarget && onClose()}>
        {body}
        {index > 0 && (
          <button onClick={() => onIndex(index - 1)} className="absolute top-1/2 left-2 -translate-y-1/2 rounded-full bg-white/10 p-2.5 text-white hover:bg-white/20 sm:left-4" aria-label={t('preview.previous')}>
            <ChevronLeft className="size-5" />
          </button>
        )}
        {index < files.length - 1 && (
          <button onClick={() => onIndex(index + 1)} className="absolute top-1/2 right-2 -translate-y-1/2 rounded-full bg-white/10 p-2.5 text-white hover:bg-white/20 sm:right-4" aria-label={t('preview.next')}>
            <ChevronRight className="size-5" />
          </button>
        )}
      </div>
    </div>
  )
}
