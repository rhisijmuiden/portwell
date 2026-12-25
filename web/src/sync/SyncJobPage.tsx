import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, ArrowLeft, ClipboardList, Eye, Pause, Pencil, Play, RefreshCw, RotateCw, ShieldAlert, Square, Trash2, UserX } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router'
import { ConfirmButton, EmptyState, ErrorNote, formatBytes, Modal } from '../components/form'
import { Badge, Button, Card, CardHeader } from '../components/ui'
import { formatDate, relativeTime } from '../lib/format'
import { jobState, syncApi, type SideKey, type SyncConflict, type SyncJob, type SyncRun } from '../lib/sync'
import { Flow, Note, pollJobs, ProgressLine, rulesText, RunStrip, scheduleText, StateBadge } from './parts'
import { RunModal } from './Report'
import { RunTable } from './RunTable'
import { TakeOverButton, useJobActions, useSyncJobs } from './SyncPage'
import { Wizard } from './Wizard'

export function SyncJobPage() {
  const { id = '' } = useParams()
  const { t } = useTranslation()
  const q = useQuery({ queryKey: ['sync-job', id], queryFn: () => syncApi.job(id), refetchInterval: (x) => pollJobs(x.state.data ? [x.state.data] : undefined), retry: false })
  return (
    <>
      <Link to="/sync" className="mb-4 inline-flex items-center gap-1.5 text-[13px] text-muted hover:text-fg"><ArrowLeft className="size-4" />{t('sync.back')}</Link>
      {!q.data && <ErrorNote error={q.error} />}
      {q.data && <Job key={q.data.id} j={q.data} />}
    </>
  )
}

function Job({ j }: { j: SyncJob }) {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const options = useSyncJobs().data?.options
  const act = useJobActions(j.id)
  const [editing, setEditing] = useState(false)
  const [open, setOpen] = useState<SyncRun | null>(null)
  const [preview, setPreview] = useState<string | null>(null) // when it was asked for
  const [choose, setChoose] = useState(false)
  const runs = useQuery({ queryKey: ['sync-runs', j.id], queryFn: () => syncApi.runs({ job: j.id, limit: 100 }), refetchInterval: j.active ? 3000 : 15_000 })
  const del = useMutation({ mutationFn: () => syncApi.remove(j.id), onSuccess: () => { qc.invalidateQueries({ queryKey: ['sync-jobs'] }); navigate('/sync') } })
  const state = jobState(j)
  const last = j.recent[0]
  const c = j.config
  const finished = j.recent.filter((r) => r.status !== 'running')
  const good = finished.filter((r) => r.status === 'ok').length
  return (
    <>
      <div className="mb-6 flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-3"><h1 className="text-2xl font-semibold tracking-tight">{j.name}</h1><StateBadge state={state} preview={j.active?.preview} /></div>
          <p className="mt-1 text-muted">{rulesText(c, t)}</p>
        </div>
        <div className="flex flex-wrap gap-2">
          {!j.held && <Button variant="ghost" icon={j.enabled ? <Pause className="size-4" /> : <Play className="size-4" />} loading={act.enable.isPending} onClick={() => act.enable.mutate(!j.enabled)}>{t(j.enabled ? 'sync.pause' : 'sync.activate')}</Button>}
          {j.own && options && <Button icon={<Pencil className="size-4" />} onClick={() => setEditing(true)}>{t('common.edit')}</Button>}
          {j.active
            ? <Button icon={<Square className="size-4" />} loading={act.cancel.isPending} onClick={() => act.cancel.mutate()}>{t('sync.stop')}</Button>
            : !j.held && <>
                <Button icon={<Eye className="size-4" />} loading={act.run.isPending && !!act.run.variables?.preview} onClick={() => act.run.mutate({ preview: true }, { onSuccess: () => setPreview(new Date().toISOString()) })}>{t('sync.preview')}</Button>
                <Button variant="primary" icon={<RefreshCw className="size-4" />} loading={act.run.isPending && !act.run.variables?.preview} onClick={() => act.run.mutate({})}>{t('sync.runNow')}</Button>
              </>}
        </div>
      </div>
      <div className="space-y-4">
        <ErrorNote error={act.run.error ?? act.enable.error ?? act.cancel.error ?? del.error} />
        {j.held && (
          <Note tone="warning" icon={<UserX className="size-5" />} title={t('sync.held.one')} action={options?.admin && <TakeOverButton j={j} />}>
            {t(`sync.held.${j.holdReason ?? 'disabled'}`, { name: j.ownerName })}. {t(options?.admin ? 'sync.held.descAdmin' : 'sync.held.desc')}
          </Note>
        )}
        {state === 'blocked' && last && (
          <Note tone="danger" icon={<ShieldAlert className="size-5" />} title={t('sync.blocked.title')}
            action={<><Button size="sm" onClick={() => setOpen(last)}>{t('sync.blocked.look')}</Button><ConfirmButton confirmLabel={t('sync.blocked.sure')} loading={act.run.isPending} onConfirm={() => act.run.mutate({ approve: last.id })}>{t('sync.blocked.approve')}</ConfirmButton></>}>
            <p>{t(`sync.blocked.${last.summary?.reason ?? 'deletes'}`, { side: (last.summary?.side ?? 'a').toUpperCase(), count: last.summary?.planned?.[last.summary?.reason === 'replaces' ? 'updates' : 'deletes'][last.summary?.side === 'b' ? 1 : 0] ?? 0 })}</p>
            <p>{t('sync.blocked.help')}</p>
          </Note>
        )}
        {state === 'retrying' && <Note tone="warning" icon={<RotateCw className="size-5" />} title={t('sync.retry.title', { n: j.failures, max: c.retries })}>{last?.error} {j.nextRunAt && t('sync.retry.next', { date: formatDate(j.nextRunAt, i18n.language) })}</Note>}
        {state === 'failed' && <Note tone="danger" icon={<AlertTriangle className="size-5" />} title={t('sync.failedTitle', { count: j.failures })}>{last?.error} {j.enabled && t('sync.failedKeeps')}</Note>}
        {j.conflicts > 0 && <Note tone="warning" icon={<AlertTriangle className="size-5" />} title={t('sync.conflict.title', { count: j.conflicts })} action={!j.held && <Button size="sm" variant="primary" onClick={() => setChoose(true)}>{t('sync.conflict.choose')}</Button>}>{t('sync.conflict.desc')}</Note>}

        <Card className="p-5">
          <Flow config={c} labels={j.labels} active={state === 'running'} />
          {j.active && <div className="mt-4"><ProgressLine a={j.active} /></div>}
          <dl className="mt-5 grid gap-x-8 gap-y-3 border-t border-border pt-4 text-[13px] sm:grid-cols-2 lg:grid-cols-4">
            <Fact k={t('sync.fact.schedule')}>{scheduleText(c, t)}{j.enabled && !j.held && j.nextRunAt && <span className="block text-muted">{t('sync.next', { date: formatDate(j.nextRunAt, i18n.language) })}</span>}</Fact>
            <Fact k={t('sync.fact.safety')}>{t(c.recoverable ? 'sync.fact.recoverable' : 'sync.fact.permanent')}<span className="block text-muted">{c.guardPercent >= 100 ? t('sync.fact.noGuard') : t('sync.fact.guard', { n: c.guardPercent })}</span></Fact>
            <Fact k={t('sync.fact.onError')}>{t('sync.fact.retries', { count: c.retries })}<span className="block text-muted">{c.notify.on === 'never' ? t('sync.fact.noMail') : t(`sync.fact.mail_${c.notify.on}`)}</span></Fact>
            <Fact k={t('sync.fact.owner')}>{j.ownerId ? j.ownerName : t('sync.ownerServer')}{options?.admin && j.ownerId && !j.held && <span className="mt-1 block"><TakeOverButton j={j} /></span>}</Fact>
          </dl>
        </Card>

        <Card className="overflow-hidden">
          <CardHeader icon={<ClipboardList className="size-4" />} title={t('sync.history.title')} description={finished.length ? t('sync.history.score', { good, count: finished.length }) : undefined}
            action={last && <span className="shrink-0 text-[12.5px] text-muted">{relativeTime(last.startedAt, i18n.language, t)}</span>} />
          {finished.length > 0 && <div className="border-b border-border px-5 py-4"><RunStrip tall runs={j.recent} onPick={setOpen} /><p className="mt-2 text-[12px] text-muted">{t('sync.history.legend', { size: formatBytes(j.recent.reduce((n, r) => n + r.bytes, 0)) })}</p></div>}
          <ErrorNote error={runs.error} />
          {runs.data?.length === 0
            ? <EmptyState icon={<ClipboardList className="size-6" />} title={t('sync.neverRan')} description={t('sync.neverRanDesc')} />
            : runs.data && <RunTable runs={runs.data} onPick={setOpen} />}
        </Card>
        <div className="flex justify-end"><ConfirmButton icon={<Trash2 className="size-4" />} loading={del.isPending} onConfirm={() => del.mutate()} confirmLabel={t('sync.deleteConfirm')}>{t('sync.delete')}</ConfirmButton></div>
      </div>
      {editing && options && <Wizard job={j} options={options} onClose={() => setEditing(false)} onDone={() => { setEditing(false); qc.invalidateQueries({ queryKey: ['sync-job', j.id] }); qc.invalidateQueries({ queryKey: ['sync-jobs'] }) }} />}
      {open && <RunModal run={runs.data?.find((r) => r.id === open.id) ?? open} labels={j.labels} onClose={() => setOpen(null)} />}
      {preview && !j.active && <PreviewResult key={preview} id={j.id} labels={j.labels} onClose={() => setPreview(null)} />}
      {choose && <Conflicts j={j} onClose={() => setChoose(false)} />}
    </>
  )
}

function Fact({ k, children }: { k: string; children: ReactNode }) {
  return <div><dt className="text-[12px] text-muted">{k}</dt><dd className="mt-0.5">{children}</dd></div>
}

function PreviewResult({ id, labels, onClose }: { id: string; labels: [string, string]; onClose: () => void }) {
  const q = useQuery({ queryKey: ['sync-preview', id], queryFn: () => syncApi.preview(id), staleTime: 0, gcTime: 0 })
  return q.data ? <RunModal run={q.data} labels={labels} onClose={onClose} /> : <ErrorNote error={q.error} />
}

function Conflicts({ j, onClose }: { j: SyncJob; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['sync-conflicts', j.id], queryFn: () => syncApi.conflicts(j.id) })
  const list = (q.data ?? []).filter((x) => !x.resolution)
  const resolve = useMutation({
    mutationFn: ({ keys, choice }: { keys: string[]; choice: SideKey | 'both' }) => syncApi.resolve(j.id, keys, choice),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['sync-conflicts', j.id] }); qc.invalidateQueries({ queryKey: ['sync-job', j.id] }) },
  })
  const version = (c: SyncConflict, i: 0 | 1) => {
    const f = c.data.files[i]
    const other = c.data.files[1 - i]
    return (
      <div className="min-w-0 flex-1 rounded-md bg-surface-2/70 px-3 py-2 text-[12.5px]">
        <p className="flex items-center gap-2 font-medium">{t('sync.side', { side: i ? 'B' : 'A' })}{f?.m && other?.m && f.m > other.m ? <Badge tone="primary">{t('sync.conflict.newest')}</Badge> : null}</p>
        <p className="text-muted tabular-nums">{f ? `${formatBytes(f.s ?? 0)} · ${f.m ? formatDate(new Date(f.m).toISOString(), i18n.language) : ''}` : t('sync.conflict.gone')}</p>
      </div>
    )
  }
  const buttons = (keys: string[]) => (['a', 'b', 'both'] as const).map((choice) => <Button key={choice} size="sm" disabled={resolve.isPending} onClick={() => resolve.mutate({ keys, choice })}>{t(`sync.conflict.keep_${choice}`)}</Button>)
  return (
    <Modal open wide onClose={onClose} title={t('sync.conflict.title', { count: list.length })} description={t('sync.conflict.modalDesc')}>
      <ErrorNote error={q.error ?? resolve.error} />
      {q.data && list.length === 0 && <p className="py-6 text-center text-muted">{t('sync.conflict.done')}</p>}
      {list.length > 1 && <div className="mb-4 flex flex-wrap items-center gap-2 border-b border-border pb-4"><span className="mr-auto text-[13px] font-medium">{t('sync.conflict.forAll')}</span>{buttons(list.map((x) => x.key))}</div>}
      <ul className="space-y-4">
        {list.map((c) => (
          <li key={c.key} className="rounded-lg border border-border p-4">
            <p className="font-mono text-[12.5px] break-all">{c.data.path}</p>
            <div className="mt-2 flex flex-col gap-2 sm:flex-row">{version(c, 0)}{version(c, 1)}</div>
            <div className="mt-3 flex flex-wrap justify-end gap-2">{buttons([c.key])}</div>
          </li>
        ))}
      </ul>
    </Modal>
  )
}
