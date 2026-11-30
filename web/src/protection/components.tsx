import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { Download, History, Inbox, Mail, RotateCcw, Trash2, UserRound } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { SendLinkButton } from '../components/SendLinkModal'
import { Checkbox, ConfirmButton, CopyField, ErrorNote, Field, formatBytes, Input, Modal, Textarea } from '../components/form'
import { Badge, Button } from '../components/ui'
import { api, type FileEntry, type ShareLink } from '../lib/api'
import { formatDate, relativeTime } from '../lib/format'
import { protectionApi } from '../lib/protection'

/** A usage bar: teal, amber from the warning level, red when full. */
export function UsageBar({ used, limit, warn = 90, className }: { used: number; limit: number; warn?: number; className?: string }) {
  const pct = limit > 0 ? Math.min(100, (used / limit) * 100) : 0
  const tone = pct >= 100 ? 'bg-danger' : pct >= warn ? 'bg-accent' : 'bg-primary'
  return (
    <div className={clsx('h-1.5 w-full overflow-hidden rounded-full bg-surface-2 ring-1 ring-border ring-inset', className)} role="progressbar" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100}>
      <div className={clsx('h-full rounded-full transition-[width] duration-500', tone)} style={{ width: `${Math.max(pct, used > 0 ? 2 : 0)}%` }} />
    </div>
  )
}

/** The signed-in user's personal storage quota (hidden without a quota). */
export function QuotaMeter({ compact }: { compact?: boolean }) {
  const { t } = useTranslation()
  const q = useQuery({ queryKey: ['my-quota'], queryFn: protectionApi.myQuota, refetchInterval: 60_000, retry: false })
  if (!q.data || q.data.limitBytes <= 0) return null
  const { usedBytes: used, limitBytes: limit, warnPercent } = q.data
  const pct = Math.round((used / limit) * 100)
  return (
    <div className={clsx('min-w-0', compact ? 'w-60' : 'w-full')} title={t('quota.meterTitle', { used: formatBytes(used), limit: formatBytes(limit) })}>
      <div className="mb-1 flex items-baseline justify-between gap-2 text-[11.5px]">
        <span className="font-medium whitespace-nowrap text-muted">{t('quota.personal')}</span>
        <span className={clsx('whitespace-nowrap tabular-nums', pct >= 100 ? 'text-danger' : pct >= warnPercent ? 'text-warning' : 'text-muted')}>
          {formatBytes(used)} / {formatBytes(limit)}
        </span>
      </div>
      <UsageBar used={used} limit={limit} warn={warnPercent} />
    </div>
  )
}

/** Earlier versions of a file, with download and restore. */
export function VersionsDialog({ entry, onClose, onRestored }: { entry: FileEntry | null; onClose: () => void; onRestored: () => void }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const open = !!entry
  const q = useQuery({ queryKey: ['versions', entry?.path], queryFn: () => protectionApi.versions(entry!.path), enabled: open })
  const restore = useMutation({
    mutationFn: (id: string) => protectionApi.restoreVersion(id, entry!.path),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['versions'] })
      onRestored()
    },
  })
  const d = q.data
  return (
    <Modal open={open} onClose={onClose} title={t('versions.title', { name: entry?.name ?? '' })} description={d ? t('versions.desc', { keep: d.keep, days: d.days }) : undefined} wide>
      <ErrorNote error={q.error ?? restore.error} />
      {d && !d.enabled && <p className="mb-4 rounded-md bg-warning-soft px-3 py-2 text-[13px] text-warning">{t('versions.off')}</p>}
      {d && (
        <ol className="relative space-y-0 border-l-2 border-border pl-5">
          <li className="relative pb-5">
            <span className="absolute top-1 -left-[27px] grid size-3 place-items-center rounded-full bg-primary ring-4 ring-surface" />
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-semibold">{t('versions.current')}</span>
              <Badge tone="primary">{t('versions.now')}</Badge>
            </div>
            <div className="mt-0.5 text-[12.5px] text-muted">
              {d.current.modTime && formatDate(d.current.modTime, i18n.language)} · {formatBytes(d.current.size ?? 0)}
            </div>
          </li>
          {d.versions.length === 0 && (
            <li className="relative pb-2 text-[13px] text-muted">
              <span className="absolute top-1 -left-[27px] size-3 rounded-full bg-border ring-4 ring-surface" />
              {t('versions.none')}
            </li>
          )}
          {d.versions.map((v) => (
            <li key={v.id} className="group relative pb-5 last:pb-1">
              <span className="absolute top-1.5 -left-[26px] size-2.5 rounded-full bg-surface ring-2 ring-border-strong" />
              <div className="flex flex-wrap items-start gap-3">
                <div className="min-w-0 flex-1">
                  <div className="font-medium">{formatDate(v.modTime, i18n.language)}</div>
                  <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-[12.5px] text-muted">
                    <span>{formatBytes(v.size)}</span>
                    <span>·</span>
                    <span className="inline-flex items-center gap-1"><UserRound className="size-3" />{t('versions.replacedBy', { name: v.username || '—', when: relativeTime(v.createdAt, i18n.language, t) })}</span>
                  </div>
                </div>
                <div className="flex items-center gap-1">
                  <a href={protectionApi.versionUrl(v.id, entry!.path)} className="inline-flex h-8 items-center gap-2 rounded-md px-3 text-[13px] font-medium text-muted hover:bg-surface-2 hover:text-fg">
                    <Download className="size-4" />
                    <span className="hidden sm:inline">{t('files.download')}</span>
                  </a>
                  {d.canRestore && (
                    <Button size="sm" icon={<RotateCcw className="size-4" />} loading={restore.isPending && restore.variables === v.id} onClick={() => restore.mutate(v.id)}>
                      {t('versions.restore')}
                    </Button>
                  )}
                </div>
              </div>
            </li>
          ))}
        </ol>
      )}
      {restore.isSuccess && <p className="mt-3 text-[12.5px] text-success">{t('versions.restored')}</p>}
    </Modal>
  )
}

function toLocalInput(d: Date) {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

/** Create and manage upload requests for a folder. */
export function RequestDialog({ entry, onClose }: { entry: FileEntry | null; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const open = !!entry
  const policy = useQuery({ queryKey: ['link-policy'], queryFn: api.linkPolicy, enabled: open })
  const links = useQuery({ queryKey: ['links', entry?.path], queryFn: () => api.myLinks(entry!.path), enabled: open })
  const [title, setTitle] = useState('')
  const [message, setMessage] = useState('')
  const [requireName, setRequireName] = useState(true)
  const [notify, setNotify] = useState(true)
  const [useExp, setUseExp] = useState(true)
  const [exp, setExp] = useState('')
  const [usePw, setUsePw] = useState(false)
  const [pw, setPw] = useState('')
  const [max, setMax] = useState(0)
  const p = policy.data
  useEffect(() => {
    if (!open || !p) return
    const days = p.defaultDays || p.maxDays || 14
    setTitle(entry?.name ?? '')
    setMessage('')
    setExp(toLocalInput(new Date(Date.now() + days * 86400_000)))
    setUseExp(true)
    setUsePw(p.requirePassword)
    setPw('')
    setMax(0)
    setRequireName(true)
    setNotify(true)
  }, [open, p, entry])
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['links'] })
    qc.invalidateQueries({ queryKey: ['all-links'] })
  }
  const create = useMutation({
    mutationFn: () =>
      api.createLink({
        path: entry!.path, kind: 'request', title, message, requireName, notify, maxUploads: max,
        password: usePw ? pw : null, expiresAt: useExp && exp ? new Date(`${exp}T23:59:59`).toISOString() : null,
        maxDownloads: 0, allowUpload: true,
      }),
    onSuccess: refresh,
  })
  const del = useMutation({ mutationFn: api.deleteLink, onSuccess: refresh })
  const requests = (links.data ?? []).filter((l) => l.kind === 'request')
  const maxDate = p?.maxDays ? toLocalInput(new Date(Date.now() + p.maxDays * 86400_000)) : undefined
  const off = p && (!p.enabled || !p.allowRequests)
  const invalid = (usePw && pw.length < 4) || (useExp && !exp)
  return (
    <Modal open={open} onClose={onClose} title={t('request.title', { name: entry?.name ?? '' })} description={t('request.desc')} wide>
      {off ? (
        <p className="rounded-md bg-warning-soft px-3 py-2 text-[13px] text-warning">{t('request.disabled')}</p>
      ) : (
        <div className="grid gap-6 md:grid-cols-2">
          <div className="space-y-4">
            <Field label={t('request.titleField')} hint={t('request.titleHint')}>
              <Input value={title} maxLength={200} onChange={(e) => setTitle(e.target.value)} />
            </Field>
            <Field label={t('request.message')} hint={t('request.messageHint')}>
              <Textarea rows={3} maxLength={4000} value={message} onChange={(e) => setMessage(e.target.value)} placeholder={t('request.messagePlaceholder')} />
            </Field>
            <div className="space-y-2.5 rounded-md border border-border bg-surface-2/60 p-3">
              <Checkbox checked={requireName} onChange={setRequireName} label={t('request.requireName')} />
              <Checkbox checked={notify} onChange={setNotify} label={<span className="inline-flex items-center gap-1.5"><Mail className="size-3.5" />{t('request.notify')}</span>} />
            </div>
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-2">
                <Checkbox checked={useExp} disabled={!!p?.maxDays} onChange={setUseExp} label={t('share.expires')} />
                {useExp && <Input type="date" value={exp} min={toLocalInput(new Date())} max={maxDate} onChange={(e) => setExp(e.target.value)} />}
              </div>
              <Field label={t('request.maxUploads')} hint={t('share.limitHint')}>
                <Input type="number" min={0} value={max} onChange={(e) => setMax(Math.max(0, Number(e.target.value) || 0))} />
              </Field>
            </div>
            <div className="space-y-2">
              <Checkbox checked={usePw} disabled={p?.requirePassword} onChange={setUsePw} label={t('share.password')} />
              {usePw && <Input type="password" autoComplete="new-password" placeholder={t('share.passwordHint')} value={pw} onChange={(e) => setPw(e.target.value)} />}
            </div>
            <ErrorNote error={create.error} />
            <Button variant="primary" icon={<Inbox className="size-4" />} loading={create.isPending} disabled={invalid} onClick={() => create.mutate()} className="w-full">
              {t('request.create')}
            </Button>
          </div>
          <div>
            <h3 className="mb-3 text-[13px] font-semibold tracking-wide text-muted uppercase">{t('request.existing')}</h3>
            {links.data && requests.length === 0 && <p className="rounded-md border border-dashed border-border px-4 py-8 text-center text-[13px] text-muted">{t('request.none')}</p>}
            <ul className="space-y-3">
              {requests.map((l) => <RequestRow key={l.id} link={l} lang={i18n.language} fresh={create.data?.id === l.id} onDelete={() => del.mutate(l.id)} />)}
            </ul>
          </div>
        </div>
      )}
    </Modal>
  )
}

function RequestRow({ link: l, lang, fresh, onDelete }: { link: ShareLink; lang: string; fresh: boolean; onDelete: () => void }) {
  const { t } = useTranslation()
  return (
    <li className={clsx('rounded-lg border p-3', fresh ? 'border-primary bg-primary-soft/40' : 'border-border')}>
      {l.title && <div className="mb-2 truncate text-[13.5px] font-semibold">{l.title}</div>}
      {l.url && <CopyField value={l.url} />}
      <div className="mt-2 flex flex-wrap items-center gap-1.5 text-[12px]">
        {l.expired ? <Badge tone="danger">{t('share.expired')}</Badge> : <Badge tone="success">{t('share.active')}</Badge>}
        <span className="text-muted">{l.expiresAt ? t('share.until', { date: formatDate(l.expiresAt, lang) }) : t('share.noExpiry')}</span>
        <span className="text-muted">· {l.maxUploads ? t('request.uploadsOf', { n: l.uploads, max: l.maxUploads }) : t('request.uploads', { count: l.uploads })}</span>
        <span className="ml-auto flex items-center gap-1">
          <SendLinkButton link={l} />
          <ConfirmButton onConfirm={onDelete} icon={<Trash2 className="size-3.5" />} confirmLabel={t('share.revokeConfirm')}>{t('share.revoke')}</ConfirmButton>
        </span>
      </div>
    </li>
  )
}

export const VersionsIcon = History
export const RequestIcon = Inbox
