import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { ChevronRight, Folder, FolderPlus, HardDrive, House, Link2, Lock, Trash2, Upload } from 'lucide-react'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { SendLinkButton } from '../components/SendLinkModal'
import { Checkbox, ConfirmButton, CopyField, ErrorNote, Field, Input, Modal } from '../components/form'
import { Badge, Button } from '../components/ui'
import { api, type FileEntry, type ShareLink } from '../lib/api'
import { formatDate } from '../lib/format'
import { crumbs, join } from './kinds'

/** Ask for a name (new folder, rename). */
export function NameDialog({ open, title, initial, onClose, onSubmit, submitLabel }: { open: boolean; title: string; initial: string; onClose: () => void; onSubmit: (name: string) => Promise<unknown>; submitLabel: string }) {
  const { t } = useTranslation()
  const [name, setName] = useState(initial)
  const [err, setErr] = useState<unknown>(null)
  const [busy, setBusy] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const pending = useRef(false)
  useEffect(() => {
    if (!open) return
    setName(initial)
    setErr(null)
    pending.current = true
  }, [open, initial])
  // Once the name is in the field, select it without its extension (like Explorer).
  useEffect(() => {
    const el = input.current
    if (!pending.current || !el || el.value !== initial) return
    pending.current = false
    el.focus()
    const dot = initial.lastIndexOf('.')
    el.setSelectionRange(0, dot > 0 ? dot : initial.length)
  })
  const invalid = !name.trim() || /[/\\]/.test(name) || name === '.' || name === '..'
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (invalid) return
    setBusy(true)
    try {
      await onSubmit(name.trim())
      onClose()
    } catch (x) {
      setErr(x)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open={open} onClose={onClose} title={title}>
      <form onSubmit={submit} className="space-y-4" id="name-form">
        <Field label={t('files.name')} error={name && invalid ? t('files.invalidName') : undefined}>
          <Input ref={input} value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <ErrorNote error={err} />
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" variant="primary" loading={busy} disabled={invalid}>{submitLabel}</Button>
        </div>
      </form>
    </Modal>
  )
}

/** Choose a target folder for move or copy. */
export function FolderPicker({ open, title, start, exclude, onClose, onPick, pickLabel }: { open: boolean; title: string; start: string; exclude: string[]; onClose: () => void; onPick: (dir: string) => Promise<unknown>; pickLabel: string }) {
  const { t } = useTranslation()
  const [dir, setDir] = useState(start)
  const [err, setErr] = useState<unknown>(null)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (open) {
      setDir(start)
      setErr(null)
    }
  }, [open, start])
  const list = useQuery({ queryKey: ['files', dir], queryFn: () => api.files(dir), enabled: open })
  const folders = (list.data?.entries ?? []).filter((e) => e.isDir)
  const blocked = (p: string) => exclude.some((x) => p === x || p.startsWith(x + '/'))
  const canWrite = dir !== '/' && list.data?.permissions.includes('upload')
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={title}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>{t('common.cancel')}</Button>
          <Button
            variant="primary"
            loading={busy}
            disabled={!canWrite || blocked(dir)}
            onClick={async () => {
              setBusy(true)
              try {
                await onPick(dir)
                onClose()
              } catch (x) {
                setErr(x)
              } finally {
                setBusy(false)
              }
            }}
          >
            {pickLabel}
          </Button>
        </>
      }
    >
      <nav className="mb-3 flex flex-wrap items-center gap-1 text-[13px]">
        <button className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 font-medium hover:bg-surface-2" onClick={() => setDir('/')}><House className="size-3.5" />{t('files.root')}</button>
        {crumbs(dir).map((c) => (
          <span key={c.path} className="inline-flex items-center gap-1">
            <ChevronRight className="size-3.5 text-muted" />
            <button className="rounded px-1.5 py-0.5 font-medium hover:bg-surface-2" onClick={() => setDir(c.path)}>{c.name}</button>
          </span>
        ))}
      </nav>
      <div className="max-h-80 min-h-40 overflow-y-auto rounded-md border border-border">
        {folders.length === 0 && !list.isLoading && <p className="px-4 py-8 text-center text-[13px] text-muted">{t('files.noSubfolders')}</p>}
        {folders.map((f) => (
          <button
            key={f.path}
            disabled={blocked(f.path)}
            onClick={() => setDir(f.path)}
            className="flex w-full items-center gap-2.5 border-b border-border px-3 py-2 text-left text-[13.5px] last:border-b-0 hover:bg-surface-2 disabled:opacity-40"
          >
            {dir === '/' ? <HardDrive className="size-4 text-primary" /> : <Folder className="size-4 text-[var(--pw-beacon-500)]" />}
            <span className="flex-1 truncate">{f.name}</span>
            <ChevronRight className="size-4 text-muted" />
          </button>
        ))}
      </div>
      {!canWrite && dir !== '/' && list.data && <p className="mt-2 text-[12.5px] text-warning">{t('files.noWriteHere')}</p>}
      {dir === '/' && <p className="mt-2 text-[12.5px] text-muted">{t('files.pickShare')}</p>}
      <div className="mt-3"><ErrorNote error={err} /></div>
    </Modal>
  )
}

function toLocalInput(d: Date) {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

/** Create and manage sharing links for one file or folder. */
export function ShareDialog({ entry, onClose }: { entry: FileEntry | null; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const open = !!entry
  const policy = useQuery({ queryKey: ['link-policy'], queryFn: api.linkPolicy, enabled: open })
  const links = useQuery({ queryKey: ['links', entry?.path], queryFn: () => api.myLinks(entry!.path), enabled: open })
  const [usePw, setUsePw] = useState(false)
  const [pw, setPw] = useState('')
  const [useExp, setUseExp] = useState(true)
  const [exp, setExp] = useState('')
  const [limit, setLimit] = useState(0)
  const [upload, setUpload] = useState(false)
  const p = policy.data
  useEffect(() => {
    if (!open || !p) return
    const days = p.defaultDays || p.maxDays || 7
    setExp(toLocalInput(new Date(Date.now() + days * 86400_000)))
    setUseExp(p.maxDays > 0 || p.defaultDays > 0)
    setUsePw(p.requirePassword)
    setPw('')
    setLimit(0)
    setUpload(false)
  }, [open, p])
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['links'] })
    qc.invalidateQueries({ queryKey: ['all-links'] })
  }
  const create = useMutation({
    mutationFn: () =>
      api.createLink({
        path: entry!.path,
        password: usePw ? pw : null,
        expiresAt: useExp && exp ? new Date(`${exp}T23:59:59`).toISOString() : null,
        maxDownloads: limit,
        allowUpload: upload,
      }),
    onSuccess: refresh,
  })
  const del = useMutation({ mutationFn: api.deleteLink, onSuccess: refresh })
  const maxDate = p?.maxDays ? toLocalInput(new Date(Date.now() + p.maxDays * 86400_000)) : undefined
  const invalid = (usePw && pw.length < 4) || (useExp && !exp)
  return (
    <Modal open={open} onClose={onClose} title={t('share.title', { name: entry?.name ?? '' })} description={entry?.isDir ? t('share.descFolder') : t('share.descFile')} wide>
      {p && !p.enabled ? (
        <p className="rounded-md bg-warning-soft px-3 py-2 text-[13px] text-warning">{t('share.disabled')}</p>
      ) : (
        <div className="grid gap-6 md:grid-cols-2">
          <div className="space-y-4">
            <h3 className="text-[13px] font-semibold tracking-wide text-muted uppercase">{t('share.new')}</h3>
            <div className="space-y-2">
              <Checkbox checked={usePw} disabled={p?.requirePassword} onChange={setUsePw} label={<span className="inline-flex items-center gap-1.5"><Lock className="size-3.5" />{t('share.password')}</span>} />
              {usePw && <Input type="password" autoComplete="new-password" placeholder={t('share.passwordHint')} value={pw} onChange={(e) => setPw(e.target.value)} />}
            </div>
            <div className="space-y-2">
              <Checkbox checked={useExp} disabled={!!p?.maxDays} onChange={setUseExp} label={t('share.expires')} />
              {useExp && <Input type="date" value={exp} min={toLocalInput(new Date())} max={maxDate} onChange={(e) => setExp(e.target.value)} />}
            </div>
            <Field label={t('share.limit')} hint={t('share.limitHint')}>
              <Input type="number" min={0} value={limit} onChange={(e) => setLimit(Math.max(0, Number(e.target.value) || 0))} />
            </Field>
            {entry?.isDir && p?.allowUpload && (
              <div className="rounded-md border border-border bg-surface-2/60 p-3">
                <Checkbox checked={upload} onChange={setUpload} label={<span className="inline-flex items-center gap-1.5 font-medium"><Upload className="size-3.5" />{t('share.allowUpload')}</span>} />
                <p className="mt-1 pl-6 text-[12.5px] text-muted">{t('share.allowUploadHint')}</p>
              </div>
            )}
            <ErrorNote error={create.error} />
            <Button variant="primary" icon={<Link2 className="size-4" />} loading={create.isPending} disabled={invalid} onClick={() => create.mutate()} className="w-full">
              {t('share.create')}
            </Button>
          </div>
          <div>
            <h3 className="mb-3 text-[13px] font-semibold tracking-wide text-muted uppercase">{t('share.existing')}</h3>
            {links.data?.filter((l) => l.kind !== 'request').length === 0 && <p className="rounded-md border border-dashed border-border px-4 py-8 text-center text-[13px] text-muted">{t('share.none')}</p>}
            <ul className="space-y-3">
              {links.data?.filter((l) => l.kind !== 'request').map((l) => <LinkRow key={l.id} link={l} lang={i18n.language} onDelete={() => del.mutate(l.id)} fresh={create.data?.id === l.id} />)}
            </ul>
          </div>
        </div>
      )}
    </Modal>
  )
}

function LinkRow({ link: l, lang, onDelete, fresh }: { link: ShareLink; lang: string; onDelete: () => void; fresh: boolean }) {
  const { t } = useTranslation()
  return (
    <li className={clsx('rounded-lg border p-3', fresh ? 'border-primary bg-primary-soft/40' : 'border-border')}>
      {l.url && <CopyField value={l.url} />}
      <div className="mt-2 flex flex-wrap items-center gap-1.5 text-[12px]">
        {l.expired ? <Badge tone="danger">{t('share.expired')}</Badge> : <Badge tone="success">{t('share.active')}</Badge>}
        {l.hasPassword && <Badge><Lock className="size-3" />{t('share.protected')}</Badge>}
        {l.allowUpload && <Badge tone="info"><Upload className="size-3" />{t('share.fileDrop')}</Badge>}
        <span className="text-muted">{l.expiresAt ? t('share.until', { date: formatDate(l.expiresAt, lang) }) : t('share.noExpiry')}</span>
        <span className="text-muted">· {l.maxDownloads ? t('share.downloadsOf', { n: l.downloads, max: l.maxDownloads }) : t('share.downloads', { count: l.downloads })}</span>
        <span className="ml-auto flex items-center gap-1"><SendLinkButton link={l} /><ConfirmButton onConfirm={onDelete} icon={<Trash2 className="size-3.5" />} confirmLabel={t('share.revokeConfirm')}>{t('share.revoke')}</ConfirmButton></span>
      </div>
    </li>
  )
}

export function NewFolderButton({ onClick, disabled }: { onClick: () => void; disabled?: boolean }) {
  const { t } = useTranslation()
  return <Button icon={<FolderPlus className="size-4" />} onClick={onClick} disabled={disabled}>{t('files.newFolder')}</Button>
}

export { join }
