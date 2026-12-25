import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { ArrowDownUp, ClipboardList, LayoutGrid, MailCheck, Pause, Play, Plus, RefreshCw, Search, ShieldCheck, Square, TriangleAlert, UserCheck, UserX } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'
import { EmptyState, ErrorNote, Field, formatBytes, Input, Modal, Select, Toggle } from '../components/form'
import { Button, Card, PageHeader, Tabs } from '../components/ui'
import { formatDate, relativeTime } from '../lib/format'
import { jobState, needsAttention, syncApi, type SyncDigest, type SyncJob, type SyncRun } from '../lib/sync'
import { Access } from './Access'
import { Flow, Note, pollJobs, ProgressLine, RunStrip, scheduleText, StateBadge, Tile } from './parts'
import { RunModal } from './Report'
import { RunTable } from './RunTable'
import { Wizard } from './Wizard'

type Tab = 'jobs' | 'reports' | 'access'
type Filter = 'all' | 'attention' | 'server' | 'users'

export const useSyncJobs = () => useQuery({ queryKey: ['sync-jobs'], queryFn: syncApi.overview, refetchInterval: (q) => pollJobs(q.state.data?.jobs) })

export function SyncPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [tab, setTab] = useState<Tab>('jobs')
  const [wizard, setWizard] = useState(false)
  const [mail, setMail] = useState(false)
  const [filter, setFilter] = useState<Filter>('all')
  const [q, setQ] = useState('')
  const data = useSyncJobs()
  const opt = data.data?.options
  const jobs = data.data?.jobs ?? []
  const held = jobs.filter((j) => j.held)
  const attention = jobs.filter(needsAttention).length
  const shown = jobs.filter((j) =>
    (filter === 'all' || (filter === 'attention' ? needsAttention(j) : filter === 'server' ? j.ownerId === '' : j.ownerId !== '')) &&
    [j.name, j.ownerName, ...j.labels].some((x) => x.toLowerCase().includes(q.trim().toLowerCase())))
  const add = <Button variant="primary" icon={<Plus className="size-4" />} disabled={!opt?.canCreate} title={opt && !opt.canCreate ? t('sync.limit', { count: opt.maxJobs ?? 0 }) : undefined} onClick={() => setWizard(true)}>{t('sync.add')}</Button>
  const day = data.data?.day
  return (
    <>
      <PageHeader title={t('sync.title')} description={t(opt?.admin ? 'sync.descAdmin' : 'sync.desc')}
        actions={<div className="flex flex-wrap gap-2"><Button icon={<MailCheck className="size-4" />} onClick={() => setMail(true)}>{t('sync.digest.button')}</Button>{add}</div>} />
      <Tabs value={tab} onChange={setTab} items={[
        { key: 'jobs', label: t('sync.tabs.jobs'), icon: <LayoutGrid className="size-4" /> },
        { key: 'reports', label: t('sync.tabs.reports'), icon: <ClipboardList className="size-4" /> },
        ...(opt?.admin ? [{ key: 'access' as const, label: t('sync.tabs.access'), icon: <ShieldCheck className="size-4" /> }] : []),
      ]} />
      <ErrorNote error={data.error} />
      {tab === 'reports' && <Reports jobs={jobs} />}
      {tab === 'access' && <Access />}
      {tab === 'jobs' && data.data && (jobs.length === 0
        ? <Card><EmptyState icon={<RefreshCw className="size-6" />} title={t('sync.empty')} description={t(opt?.admin ? 'sync.emptyDescAdmin' : 'sync.emptyDesc')} action={add} /></Card>
        : <div className="space-y-6">
            <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
              <Tile label={t('sync.tile.jobs')} icon={<RefreshCw className="size-4" />} value={jobs.filter((j) => j.enabled && !j.held).length} sub={t('sync.tile.ofTotal', { count: jobs.length })} />
              <Tile label={t('sync.tile.attention')} icon={<TriangleAlert className="size-4" />} tone={attention ? 'danger' : undefined} value={attention} sub={t(attention ? 'sync.tile.attentionSub' : 'sync.tile.allGood')} />
              <Tile label={t('sync.tile.files')} icon={<ArrowDownUp className="size-4" />} value={day!.files} sub={formatBytes(day!.bytes)} />
              <Tile label={t('sync.tile.runs')} icon={<ClipboardList className="size-4" />} tone={day!.failed ? 'danger' : undefined} value={day!.runs} sub={t('sync.tile.failed', { count: day!.failed })} />
            </div>
            {held.length > 0 && <Held jobs={held} admin={!!opt?.admin} />}
            {jobs.length > 3 && (
              <div className="flex flex-wrap items-center gap-3">
                <div className="relative w-full sm:w-72">
                  <Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted" aria-hidden />
                  <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('sync.search')} aria-label={t('sync.search')} className="pl-9" />
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {(['all', 'attention', ...(opt?.admin ? ['server', 'users'] as const : [])] as Filter[]).map((f) => (
                    <button key={f} type="button" aria-pressed={filter === f} onClick={() => setFilter(f)}
                      className={clsx('h-8 rounded-full border px-3 text-[13px] font-medium', filter === f ? 'border-primary bg-primary-soft text-primary-soft-fg' : 'border-border text-muted hover:border-border-strong')}>{t(`sync.filter.${f}`)}</button>
                  ))}
                </div>
              </div>
            )}
            <div className="grid gap-4 xl:grid-cols-2">{shown.map((j) => <JobCard key={j.id} j={j} admin={!!opt?.admin} />)}</div>
            {shown.length === 0 && <p className="py-8 text-center text-muted">{t('sync.noMatch')}</p>}
          </div>)}
      {wizard && opt && <Wizard options={opt} onClose={() => setWizard(false)} onDone={(j) => navigate(`/sync/${j.id}`)} />}
      {mail && <DigestModal admin={!!opt?.admin} onClose={() => setMail(false)} />}
    </>
  )
}

/** Start, stop, pause: shared by the card and the job page. */
export function useJobActions(id: string) {
  const qc = useQueryClient()
  const onSuccess = () => qc.invalidateQueries({ predicate: (q) => String(q.queryKey[0]).startsWith('sync-') })
  return {
    run: useMutation({ mutationFn: (o: { preview?: boolean; approve?: string }) => syncApi.run(id, o), onSuccess }),
    cancel: useMutation({ mutationFn: () => syncApi.cancel(id), onSuccess }),
    enable: useMutation({ mutationFn: (on: boolean) => syncApi.enable(id, on), onSuccess }),
    takeOver: useMutation({ mutationFn: () => syncApi.takeOver(id), onSuccess }),
  }
}

function JobCard({ j, admin }: { j: SyncJob; admin: boolean }) {
  const { t, i18n } = useTranslation()
  const act = useJobActions(j.id)
  const state = jobState(j)
  const last = j.recent[0]
  return (
    <Card className="flex flex-col p-5 transition-shadow hover:shadow-md">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h3 className="truncate font-semibold"><Link to={`/sync/${j.id}`} className="hover:text-primary hover:underline">{j.name}</Link></h3>
          <p className="truncate text-[12.5px] text-muted">{admin && (j.ownerId ? `${t('sync.ownerUser', { name: j.ownerName })} · ` : `${t('sync.ownerServer')} · `)}{t(`sync.mode.${j.config.mode}.name`)} · {scheduleText(j.config, t)}</p>
        </div>
        <StateBadge state={state} preview={j.active?.preview} />
      </div>
      <div className="mt-4"><Flow config={j.config} labels={j.labels} active={state === 'running'} /></div>
      <div className="mt-4 flex-1">
        {j.active ? <ProgressLine a={j.active} /> : (
          <>
            <RunStrip runs={j.recent} />
            <p className="mt-1.5 flex justify-between gap-3 text-[12.5px] text-muted">
              <span className="min-w-0 truncate">{last ? `${relativeTime(last.finishedAt ?? last.startedAt, i18n.language, t)}: ${last.status === 'ok' ? t('sync.changes', { count: last.changes }) : last.error || t(`sync.run.${last.status}`)}` : t('sync.neverRan')}</span>
              {j.enabled && !j.held && j.nextRunAt && <span className="shrink-0">{t('sync.next', { date: formatDate(j.nextRunAt, i18n.language) })}</span>}
            </p>
          </>
        )}
      </div>
      <ErrorNote error={act.run.error ?? act.enable.error ?? act.cancel.error} />
      <div className="mt-4 flex flex-wrap justify-end gap-2 border-t border-border pt-3">
        {!j.held && <Button size="sm" variant="ghost" icon={j.enabled ? <Pause className="size-3.5" /> : <Play className="size-3.5" />} loading={act.enable.isPending} onClick={() => act.enable.mutate(!j.enabled)}>{t(j.enabled ? 'sync.pause' : 'sync.activate')}</Button>}
        {j.active
          ? <Button size="sm" icon={<Square className="size-3.5" />} loading={act.cancel.isPending} onClick={() => act.cancel.mutate()}>{t('sync.stop')}</Button>
          : !j.held && <Button size="sm" icon={<RefreshCw className="size-3.5" />} loading={act.run.isPending} onClick={() => act.run.mutate({})}>{t('sync.runNow')}</Button>}
        <Link to={`/sync/${j.id}`} className="inline-flex h-8 items-center rounded-md border border-border bg-surface px-3 text-[13px] font-medium shadow-sm hover:border-border-strong hover:bg-surface-2">{t('sync.open')}</Link>
      </div>
    </Card>
  )
}

function Held({ jobs, admin }: { jobs: SyncJob[]; admin: boolean }) {
  const { t } = useTranslation()
  return (
    <Note tone="warning" icon={<UserX className="size-5" />} title={t('sync.held.title', { count: jobs.length })}>
      <p>{t(admin ? 'sync.held.descAdmin' : 'sync.held.desc')}</p>
      {admin && <ul className="mt-2 space-y-1.5">{jobs.map((j) => <HeldRow key={j.id} j={j} />)}</ul>}
    </Note>
  )
}

function HeldRow({ j }: { j: SyncJob }) {
  const { t } = useTranslation()
  return (
    <li className="flex flex-wrap items-center justify-between gap-2 rounded-md bg-surface px-3 py-2">
      <span className="min-w-0 text-[13px]"><Link to={`/sync/${j.id}`} className="font-medium text-fg hover:underline">{j.name}</Link> · {t(`sync.held.${j.holdReason ?? 'disabled'}`, { name: j.ownerName })}</span>
      <TakeOverButton j={j} />
    </li>
  )
}

export function TakeOverButton({ j }: { j: SyncJob }) {
  const { t } = useTranslation()
  const [ask, setAsk] = useState(false)
  const { takeOver } = useJobActions(j.id)
  return (
    <>
      <Button size="sm" variant="primary" icon={<UserCheck className="size-3.5" />} onClick={() => setAsk(true)}>{t('sync.takeOver.button')}</Button>
      {ask && (
        <Modal open onClose={() => setAsk(false)} title={t('sync.takeOver.title', { name: j.name })}
          footer={<><Button onClick={() => setAsk(false)}>{t('common.cancel')}</Button><Button variant="primary" loading={takeOver.isPending} onClick={() => takeOver.mutate(undefined, { onSuccess: () => setAsk(false) })}>{t('sync.takeOver.button')}</Button></>}>
          <div className="space-y-4">
            <p className="text-[13.5px]">{t('sync.takeOver.text', { name: j.ownerName })}</p>
            <Flow config={j.config} labels={j.labels} />
            <p className="text-[13px] text-muted">{t('sync.takeOver.after')}</p>
            <ErrorNote error={takeOver.error} />
          </div>
        </Modal>
      )}
    </>
  )
}

function Reports({ jobs }: { jobs: SyncJob[] }) {
  const { t } = useTranslation()
  const [job, setJob] = useState('')
  const [changes, setChanges] = useState(true)
  const [open, setOpen] = useState<SyncRun | null>(null)
  const runs = useQuery({ queryKey: ['sync-runs', job, changes], queryFn: () => syncApi.runs({ job, changes, limit: 200 }), refetchInterval: 15_000 })
  return (
    <>
      <div className="mb-4 flex flex-wrap items-center gap-x-6 gap-y-3">
        <div className="w-64"><Select value={job} onChange={(e) => setJob(e.target.value)} aria-label={t('sync.col.job')}><option value="">{t('sync.allJobs')}</option>{jobs.map((j) => <option key={j.id} value={j.id}>{j.name}</option>)}</Select></div>
        <Toggle checked={changes} onChange={setChanges} label={t('sync.onlyChanges')} />
      </div>
      <ErrorNote error={runs.error} />
      <Card className="overflow-hidden">
        {runs.data?.length === 0
          ? <EmptyState icon={<ClipboardList className="size-6" />} title={t('sync.noRuns')} description={t('sync.noRunsDesc')} />
          : runs.data && <RunTable runs={runs.data} showJob={!job} onPick={setOpen} />}
      </Card>
      {open && <RunModal run={open} labels={jobs.find((j) => j.id === open.jobId)?.labels} onClose={() => setOpen(null)} />}
    </>
  )
}

function DigestModal({ admin, onClose }: { admin: boolean; onClose: () => void }) {
  const { t } = useTranslation()
  const q = useQuery({ queryKey: ['sync-digest'], queryFn: syncApi.digest, staleTime: 0, gcTime: 0 })
  return (
    <Modal open onClose={onClose} title={t('sync.digest.title')} description={t('sync.digest.desc')}>
      <ErrorNote error={q.error} />
      {q.data === null && <p className="text-[13.5px] text-muted">{t('sync.digest.token')}</p>}
      {q.data && <DigestForm initial={q.data} admin={admin} onClose={onClose} />}
    </Modal>
  )
}

function DigestForm({ initial, admin, onClose }: { initial: SyncDigest; admin: boolean; onClose: () => void }) {
  const { t } = useTranslation()
  const [d, setD] = useState(initial)
  const set = (p: Partial<SyncDigest>) => setD({ ...d, ...p })
  const save = useMutation({ mutationFn: () => syncApi.saveDigest(d), onSuccess: onClose })
  return (
    <div className="space-y-5">
      {!d.mail && <p className="rounded-md bg-warning-soft px-3 py-2 text-[13px]">{t('sync.digest.noMail')}</p>}
      <div className="grid gap-4 sm:grid-cols-3">
        <Field label={t('sync.digest.every')}>
          <Select value={d.every} onChange={(e) => set({ every: e.target.value as SyncDigest['every'] })}>{(['off', 'daily', 'weekly'] as const).map((x) => <option key={x} value={x}>{t(`sync.digest.${x}`)}</option>)}</Select>
        </Field>
        {d.every === 'weekly' && <Field label={t('sync.digest.weekday')}><Select value={d.weekday} onChange={(e) => set({ weekday: Number(e.target.value) })}>{[1, 2, 3, 4, 5, 6, 0].map((x) => <option key={x} value={x}>{t(`backups.weekdays.${x}`)}</option>)}</Select></Field>}
        {d.every !== 'off' && <Field label={t('sync.digest.time')}><Input type="time" value={d.time} onChange={(e) => set({ time: e.target.value })} /></Field>}
      </div>
      {d.every !== 'off' && admin && <Toggle checked={d.all} onChange={(all) => set({ all })} label={t('sync.digest.all')} description={t('sync.digest.allDesc')} />}
      {d.every !== 'off' && <p className="text-[13px] text-muted">{d.email ? t('sync.digest.to', { email: d.email }) : t('sync.digest.noEmail')}</p>}
      <ErrorNote error={save.error} />
      <div className="flex justify-end gap-2"><Button onClick={onClose}>{t('common.cancel')}</Button><Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button></div>
    </div>
  )
}

