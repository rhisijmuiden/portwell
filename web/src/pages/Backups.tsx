import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import {
  ArchiveRestore, CalendarClock, CheckCircle2, CircleSlash, DatabaseBackup, FolderInput, HardDrive, History, KeyRound, Lock, Play, Plus, RefreshCw, Server, ShieldAlert, Trash2, Wifi, XCircle,
} from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { Checkbox, ConfirmButton, EmptyState, ErrorNote, Field, formatBytes, Input, Modal, Select, Table, Td, Textarea, Th, Toggle } from '../components/form'
import { Badge, Button, Card, CardHeader, Mono, PageHeader, Tabs } from '../components/ui'
import { api, backupApi, type BackupJob, type BackupProgress, type BackupRun, type JobConfig, type RestoreRequest, type SetInfo, type TargetConfig, type TargetRef, type TargetTest, type TargetType } from '../lib/api'
import { formatDate, relativeTime } from '../lib/format'

type Tab = 'jobs' | 'restore' | 'history'

const targetIcons: Record<TargetType, typeof Server> = { ftp: Wifi, ftps: Lock, sftp: KeyRound, scp: Server, local: HardDrive }

export function targetSummary(c: TargetConfig): string {
  if (c.type === 'local') return c.path ?? ''
  return `${c.type}://${c.username ? c.username + '@' : ''}${c.host}${c.port ? ':' + c.port : ''}${c.path ? (c.path.startsWith('/') ? '' : '/') + c.path : ''}`
}

function duration(a: string, b?: string) {
  const s = Math.max(0, Math.round(((b ? new Date(b).getTime() : Date.now()) - new Date(a).getTime()) / 1000))
  if (s < 60) return `${s}s`
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`
}

export function Backups() {
  const { t } = useTranslation()
  const [tab, setTab] = useState<Tab>('jobs')
  const [editing, setEditing] = useState<BackupJob | 'new' | null>(null)
  const jobs = useQuery({ queryKey: ['backup-jobs'], queryFn: backupApi.jobs, refetchInterval: (q) => (q.state.data?.progress ? 2000 : 30_000) })
  const progress = jobs.data?.progress ?? null
  return (
    <>
      <PageHeader
        title={t('backups.title')}
        description={t('backups.desc')}
        actions={<Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>{t('backups.add')}</Button>}
      />
      {progress && <ProgressCard p={progress} />}
      <Tabs
        value={tab}
        onChange={setTab}
        items={[
          { key: 'jobs', label: t('backups.tabs.jobs'), icon: <DatabaseBackup className="size-4" /> },
          { key: 'restore', label: t('backups.tabs.restore'), icon: <ArchiveRestore className="size-4" /> },
          { key: 'history', label: t('backups.tabs.history'), icon: <History className="size-4" /> },
        ]}
      />
      <ErrorNote error={jobs.error} />
      {tab === 'jobs' && jobs.data && <JobsTab jobs={jobs.data.jobs} busy={!!progress} onEdit={setEditing} onNew={() => setEditing('new')} />}
      {tab === 'restore' && jobs.data && <RestoreTab jobs={jobs.data.jobs} busy={!!progress} />}
      {tab === 'history' && <HistoryTab />}
      {editing && <JobModal job={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
    </>
  )
}

function ProgressCard({ p }: { p: BackupProgress }) {
  const { t } = useTranslation()
  return (
    <Card className="mb-6 overflow-hidden">
      <div className="h-1 w-full overflow-hidden bg-primary-soft"><div className="h-full w-1/3 animate-[pw-slide_1.4s_ease-in-out_infinite] bg-primary" /></div>
      <div className="flex flex-wrap items-center gap-4 p-4">
        <RefreshCw className="size-5 animate-spin text-primary" />
        <div className="min-w-0 flex-1">
          <div className="font-semibold">{p.kind === 'restore' ? t('backups.progress.restoring') : t('backups.progress.running', { kind: t(`backups.kind.${p.kind}`) })} {p.jobName && <span className="text-muted">· {p.jobName}</span>}</div>
          <div className="truncate text-[12.5px] text-muted">{t(`backups.phase.${p.phase}`, { defaultValue: p.phase })}{p.current && ` · ${p.current}`}</div>
        </div>
        <div className="text-right text-[13px] tabular-nums">
          <div className="font-semibold">{t('backups.files', { count: p.files })}</div>
          <div className="text-muted">{formatBytes(p.bytes)} · {duration(p.startedAt)}</div>
        </div>
      </div>
    </Card>
  )
}

function scheduleText(c: JobConfig, t: TFunction) {
  const s = c.schedule
  switch (s.mode) {
    case 'hourly':
      return t('backups.schedule.everyHours', { count: s.every ?? 1 })
    case 'daily':
      return t('backups.schedule.dailyAt', { time: s.time })
    case 'weekly':
      return t('backups.schedule.weeklyAt', { days: (s.weekdays ?? []).map((d) => t(`backups.weekdays.${d}`)).join(', '), time: s.time })
  }
  return t('backups.schedule.manual')
}

function RunBadge({ r }: { r?: BackupRun }) {
  const { t, i18n } = useTranslation()
  if (!r) return <Badge>{t('backups.never')}</Badge>
  if (r.status === 'running') return <Badge tone="info">{t('backups.status.running')}</Badge>
  return (
    <span className="inline-flex items-center gap-2">
      <Badge tone={r.status === 'ok' ? 'success' : 'danger'}>{t(`backups.status.${r.status}`)}</Badge>
      <span className="text-[12.5px] text-muted">{relativeTime(r.finishedAt ?? r.startedAt, i18n.language, t)}</span>
    </span>
  )
}

function JobsTab({ jobs, busy, onEdit, onNew }: { jobs: BackupJob[]; busy: boolean; onEdit: (j: BackupJob) => void; onNew: () => void }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const backends = useQuery({ queryKey: ['backends'], queryFn: api.backends })
  const run = useMutation({ mutationFn: ({ id, kind }: { id: string; kind: 'auto' | 'full' }) => backupApi.run(id, kind), onSuccess: () => qc.invalidateQueries({ queryKey: ['backup-jobs'] }) })
  if (jobs.length === 0) {
    return (
      <Card>
        <EmptyState icon={<DatabaseBackup className="size-6" />} title={t('backups.empty')} description={t('backups.emptyDesc')} action={<Button variant="primary" icon={<Plus className="size-4" />} onClick={onNew}>{t('backups.add')}</Button>} />
      </Card>
    )
  }
  const name = (id: string) => backends.data?.find((b) => b.id === id)?.name ?? id.slice(0, 8)
  return (
    <>
      <ErrorNote error={run.error} />
      <div className="grid gap-4 lg:grid-cols-2">
        {jobs.map((j) => {
          const Icon = targetIcons[j.config.target.type]
          const what = [j.config.system ? t('backups.what.system') : null, ...(j.config.storage.includes('*') ? [t('backups.what.allStorage')] : j.config.storage.map(name))].filter(Boolean)
          return (
            <Card key={j.id} className="p-5">
              <div className="flex items-start gap-4">
                <div className="grid size-11 shrink-0 place-items-center rounded-lg bg-primary-soft text-primary-soft-fg"><Icon className="size-5" strokeWidth={1.75} /></div>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="font-semibold">{j.name}</h3>
                    <Badge>{t(`backups.types.${j.config.target.type}`)}</Badge>
                    {j.config.passphrase && <Badge tone="success"><Lock className="size-3" />{t('backups.encrypted')}</Badge>}
                    {!j.enabled && <Badge tone="warning">{t('backups.paused')}</Badge>}
                  </div>
                  <Mono className="mt-1 block truncate text-muted">{targetSummary(j.config.target)}</Mono>
                  <dl className="mt-3 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-[13px]">
                    <dt className="text-muted">{t('backups.col.what')}</dt>
                    <dd className="truncate">{what.join(', ')}</dd>
                    <dt className="text-muted">{t('backups.col.schedule')}</dt>
                    <dd>{scheduleText(j.config, t)}{j.enabled && j.nextRunAt && <span className="text-muted"> · {t('backups.next', { date: formatDate(j.nextRunAt, i18n.language) })}</span>}</dd>
                    <dt className="text-muted">{t('backups.col.retention')}</dt>
                    <dd>{t('backups.retentionText', { keep: j.config.keepFull, every: j.config.fullEvery })}</dd>
                    <dt className="text-muted">{t('backups.col.last')}</dt>
                    <dd><RunBadge r={j.lastRun} /></dd>
                  </dl>
                  {j.lastRun?.status === 'failed' && <p className="mt-2 line-clamp-2 rounded-md bg-danger-soft px-3 py-1.5 text-[12.5px] text-danger">{j.lastRun.error}</p>}
                </div>
              </div>
              <div className="mt-4 flex flex-wrap justify-end gap-2 border-t border-border pt-3">
                <Button size="sm" variant="ghost" disabled={busy} onClick={() => run.mutate({ id: j.id, kind: 'full' })}>{t('backups.runFull')}</Button>
                <Button size="sm" icon={<Play className="size-3.5" />} disabled={busy} loading={run.isPending && run.variables?.id === j.id} onClick={() => run.mutate({ id: j.id, kind: 'auto' })}>{t('backups.runNow')}</Button>
                <Button size="sm" onClick={() => onEdit(j)}>{t('common.edit')}</Button>
              </div>
            </Card>
          )
        })}
      </div>
    </>
  )
}

// ---------------------------------------------------------------- target form

const targetDefaults: Record<TargetType, TargetConfig> = {
  ftp: { type: 'ftp', host: '', port: 21, username: '', password: '', path: '/backups/portwell' },
  ftps: { type: 'ftps', host: '', port: 21, tls: 'explicit', username: '', password: '', path: '/backups/portwell' },
  sftp: { type: 'sftp', host: '', port: 22, username: '', password: '', privateKey: '', path: 'backups/portwell' },
  scp: { type: 'scp', host: '', port: 22, username: '', password: '', privateKey: '', path: 'backups/portwell' },
  local: { type: 'local', path: '' },
}

function TargetForm({ value: c, onChange, jobId, masked }: { value: TargetConfig; onChange: (c: TargetConfig) => void; jobId?: string; masked?: boolean }) {
  const { t } = useTranslation()
  const set = (p: Partial<TargetConfig>) => onChange({ ...c, ...p })
  const test = useMutation({ mutationFn: () => backupApi.test({ jobId, target: c }) })
  const ssh = c.type === 'sftp' || c.type === 'scp'
  const row = (ch: ReactNode) => <div className="grid gap-4 sm:grid-cols-2">{ch}</div>
  const kept = (v?: string) => (masked && v === '********' ? t('mail.secretKept') : undefined)
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-5">
        {(Object.keys(targetDefaults) as TargetType[]).map((type) => {
          const Icon = targetIcons[type]
          return (
            <button
              key={type}
              type="button"
              onClick={() => type !== c.type && onChange({ ...targetDefaults[type], host: c.host, username: c.username })}
              className={clsx('flex flex-col items-start gap-1.5 rounded-lg border p-3 text-left transition-colors', c.type === type ? 'border-primary bg-primary-soft/60 ring-2 ring-[var(--pw-ring)]' : 'border-border hover:border-border-strong')}
            >
              <Icon className="size-5 text-primary" strokeWidth={1.75} />
              <span className="text-[13px] font-medium">{t(`backups.types.${type}`)}</span>
              <span className="text-[11px] leading-snug text-muted">{t(`backups.typeDesc.${type}`)}</span>
            </button>
          )
        })}
      </div>
      {c.type === 'local' ? (
        <Field label={t('backups.target.folder')} hint={t('backups.target.folderHint')}>
          <Input value={c.path ?? ''} onChange={(e) => set({ path: e.target.value })} placeholder="/mnt/nas/portwell  ·  E:\Backups" className="font-mono text-[13px]" />
        </Field>
      ) : (
        <>
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('storage.field.host')} className="sm:col-span-2"><Input value={c.host ?? ''} onChange={(e) => set({ host: e.target.value, hostKey: '' })} placeholder="backup.example.com" /></Field>
            <Field label={t('storage.field.port')}><Input inputMode="numeric" value={c.port || ''} onChange={(e) => set({ port: Number(e.target.value) || 0 })} /></Field>
          </div>
          {c.type === 'ftps' &&
            row(
              <>
                <Field label={t('storage.field.tls')}>
                  <Select value={c.tls} onChange={(e) => set({ tls: e.target.value as 'explicit' | 'implicit', port: e.target.value === 'implicit' ? 990 : 21 })}>
                    <option value="explicit">{t('storage.tls.explicit')}</option>
                    <option value="implicit">{t('storage.tls.implicit')}</option>
                  </Select>
                </Field>
                <div className="flex items-end pb-1"><Toggle checked={!!c.skipTlsVerify} onChange={(skipTlsVerify) => set({ skipTlsVerify })} label={t('storage.field.skipVerify')} /></div>
              </>,
            )}
          {row(
            <>
              <Field label={t('storage.field.username')}><Input value={c.username ?? ''} onChange={(e) => set({ username: e.target.value })} autoComplete="off" /></Field>
              <Field label={t('storage.field.password')} hint={kept(c.password) ?? (ssh ? t('backups.target.passwordOrKey') : undefined)}>
                <Input type="password" value={c.password ?? ''} onChange={(e) => set({ password: e.target.value })} autoComplete="new-password" />
              </Field>
            </>,
          )}
          {ssh && (
            <>
              <Field label={t('backups.target.privateKey')} hint={kept(c.privateKey) ?? t('backups.target.privateKeyHint')}>
                <Textarea value={c.privateKey ?? ''} onChange={(e) => set({ privateKey: e.target.value })} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" className="min-h-20 font-mono text-[12px]" spellCheck={false} />
              </Field>
              {c.privateKey && c.privateKey !== '********' && (
                <Field label={t('backups.target.keyPassphrase')} hint={t('storage.field.optional')}>
                  <Input type="password" value={c.keyPassphrase ?? ''} onChange={(e) => set({ keyPassphrase: e.target.value })} autoComplete="off" />
                </Field>
              )}
              <div className="rounded-md border border-border bg-surface-2/60 px-3 py-2.5 text-[12.5px]">
                <div className="flex items-center gap-2 font-medium"><ShieldAlert className="size-4 text-primary" />{t('backups.target.hostKey')}</div>
                {c.hostKey ? <Mono className="mt-1 block break-all">{c.hostKey}</Mono> : <p className="mt-1 text-muted">{t('backups.target.hostKeyUnknown')}</p>}
              </div>
            </>
          )}
          <Field label={t('backups.target.path')} hint={c.type === 'scp' ? t('backups.target.scpHint') : t('backups.target.pathHint')}>
            <Input value={c.path ?? ''} onChange={(e) => set({ path: e.target.value })} className="font-mono text-[13px]" />
          </Field>
        </>
      )}
      <div className="flex flex-wrap items-center gap-3">
        <Button loading={test.isPending} onClick={() => test.mutate()} icon={<RefreshCw className="size-4" />}>{t('backups.target.test')}</Button>
        <ErrorNote error={test.error} />
      </div>
      {test.data && <TestOutcome r={test.data} onTrust={(k) => { set({ hostKey: k }); test.reset() }} />}
    </div>
  )
}

function TestOutcome({ r, onTrust }: { r: TargetTest; onTrust: (k: string) => void }) {
  const { t } = useTranslation()
  return (
    <div className="space-y-2">
      {(r.hostKeyNew || r.hostKeyDiff) && r.hostKey && (
        <div className={clsx('rounded-md px-3 py-2.5 text-[12.5px]', r.hostKeyDiff ? 'bg-danger-soft text-danger' : 'bg-warning-soft text-warning')}>
          <p className="font-medium">{r.hostKeyDiff ? t('backups.target.hostKeyChanged') : t('backups.target.hostKeyNew')}</p>
          <Mono className="mt-1 block break-all">{r.hostKey}</Mono>
          <Button size="sm" className="mt-2" onClick={() => onTrust(r.hostKey!)}>{t('backups.target.trust')}</Button>
        </div>
      )}
      <div className={clsx('flex items-start gap-2 rounded-md px-3 py-2 text-[12.5px]', r.ok ? 'bg-success-soft text-success' : 'bg-danger-soft text-danger')}>
        {r.ok ? <CheckCircle2 className="mt-0.5 size-4 shrink-0" /> : <XCircle className="mt-0.5 size-4 shrink-0" />}
        <span className="break-words">{r.ok ? t('backups.target.ok', { count: r.sets }) : r.error}</span>
      </div>
    </div>
  )
}

// ---------------------------------------------------------------- job modal

const defaultJob: JobConfig = {
  target: targetDefaults.sftp, system: true, storage: [], exclude: [], schedule: { mode: 'daily', time: '02:00', every: 6, weekdays: [0] },
  fullEvery: 6, keepFull: 4, passphrase: '', notify: { on: 'failure', emails: [] },
}

function JobModal({ job, onClose }: { job: BackupJob | null; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const backends = useQuery({ queryKey: ['backends'], queryFn: api.backends })
  const [name, setName] = useState(job?.name ?? '')
  const [enabled, setEnabled] = useState(job?.enabled ?? true)
  const [c, setC] = useState<JobConfig>(() => (job ? { ...defaultJob, ...job.config, schedule: { ...defaultJob.schedule, ...job.config.schedule } } : defaultJob))
  const [emails, setEmails] = useState((job?.config.notify.emails ?? []).join(', '))
  const [exclude, setExclude] = useState((job?.config.exclude ?? []).join('\n'))
  const set = (p: Partial<JobConfig>) => setC((o) => ({ ...o, ...p }))
  const setS = (p: Partial<JobConfig['schedule']>) => setC((o) => ({ ...o, schedule: { ...o.schedule, ...p } }))
  const done = () => {
    qc.invalidateQueries({ queryKey: ['backup-jobs'] })
    onClose()
  }
  const payload = (): JobConfig => ({
    ...c,
    exclude: exclude.split(/\n|,/).map((x) => x.trim()).filter(Boolean),
    notify: { ...c.notify, emails: emails.split(/[,;\s]+/).map((x) => x.trim()).filter(Boolean) },
  })
  const save = useMutation({ mutationFn: () => (job ? backupApi.update(job.id, name, enabled, payload()) : backupApi.create(name, enabled, payload())), onSuccess: done })
  const del = useMutation({ mutationFn: () => backupApi.remove(job!.id), onSuccess: done })
  const all = c.storage.includes('*')
  const toggleStorage = (id: string, on: boolean) => set({ storage: on ? [...c.storage.filter((x) => x !== '*'), id] : c.storage.filter((x) => x !== id) })
  return (
    <Modal
      open
      onClose={onClose}
      wide
      title={job ? t('backups.edit') : t('backups.add')}
      description={t('backups.modalDesc')}
      footer={
        <>
          {job && <div className="mr-auto"><ConfirmButton icon={<Trash2 className="size-4" />} loading={del.isPending} onConfirm={() => del.mutate()} confirmLabel={t('backups.deleteConfirm')}>{t('common.delete')}</ConfirmButton></div>}
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant="primary" loading={save.isPending} disabled={!name.trim()} onClick={() => save.mutate()}>{t('common.save')}</Button>
        </>
      }
    >
      <div className="space-y-6">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('backups.field.name')}><Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t('backups.field.namePlaceholder')} autoFocus={!job} /></Field>
          <div className="flex items-end pb-1.5"><Toggle checked={enabled} onChange={setEnabled} label={t('backups.field.enabled')} description={t('backups.field.enabledDesc')} /></div>
        </div>

        <Group title={t('backups.section.target')}>
          <TargetForm value={c.target} onChange={(target) => set({ target })} jobId={job?.id} masked={!!job} />
        </Group>

        <Group title={t('backups.section.what')}>
          <Toggle checked={c.system} onChange={(system) => set({ system })} label={t('backups.what.system')} description={t('backups.what.systemDesc')} />
          <div className="space-y-2">
            <span className="block text-[13.5px] font-medium">{t('backups.what.storage')}</span>
            <Checkbox checked={all} onChange={(v) => set({ storage: v ? ['*'] : [] })} label={t('backups.what.allStorage')} />
            {!all && backends.data?.map((b) => <Checkbox key={b.id} checked={c.storage.includes(b.id)} onChange={(v) => toggleStorage(b.id, v)} label={<span>{b.name} <span className="text-muted">· {t(`storage.types.${b.type}`)}</span></span>} />)}
            {backends.data?.length === 0 && <p className="text-[12.5px] text-muted">{t('backups.what.noStorage')}</p>}
          </div>
          <Field label={t('backups.what.exclude')} hint={t('backups.what.excludeHint')}>
            <Textarea value={exclude} onChange={(e) => setExclude(e.target.value)} placeholder={'*.tmp\nThumbs.db\n~$*'} className="min-h-16 font-mono text-[12.5px]" />
          </Field>
        </Group>

        <Group title={t('backups.section.schedule')}>
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('backups.schedule.mode')}>
              <Select value={c.schedule.mode} onChange={(e) => setS({ mode: e.target.value as JobConfig['schedule']['mode'] })}>
                {(['manual', 'hourly', 'daily', 'weekly'] as const).map((m) => <option key={m} value={m}>{t(`backups.schedule.modes.${m}`)}</option>)}
              </Select>
            </Field>
            {c.schedule.mode === 'hourly' && (
              <Field label={t('backups.schedule.every')}>
                <Select value={c.schedule.every} onChange={(e) => setS({ every: Number(e.target.value) })}>
                  {[1, 2, 3, 4, 6, 8, 12, 24].map((h) => <option key={h} value={h}>{t('backups.schedule.everyHours', { count: h })}</option>)}
                </Select>
              </Field>
            )}
            {(c.schedule.mode === 'daily' || c.schedule.mode === 'weekly') && (
              <Field label={t('backups.schedule.time')}><Input type="time" value={c.schedule.time} onChange={(e) => setS({ time: e.target.value })} /></Field>
            )}
          </div>
          {c.schedule.mode === 'weekly' && (
            <div className="flex flex-wrap gap-1.5">
              {[1, 2, 3, 4, 5, 6, 0].map((d) => {
                const on = c.schedule.weekdays?.includes(d)
                return (
                  <button key={d} type="button" onClick={() => setS({ weekdays: on ? c.schedule.weekdays!.filter((x) => x !== d) : [...(c.schedule.weekdays ?? []), d] })}
                    className={clsx('h-8 min-w-12 rounded-md border px-2 text-[12.5px] font-medium', on ? 'border-primary bg-primary-soft text-primary-soft-fg' : 'border-border text-muted hover:border-border-strong')}>
                    {t(`backups.weekdaysShort.${d}`)}
                  </button>
                )
              })}
            </div>
          )}
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('backups.field.fullEvery')} hint={t('backups.field.fullEveryHint')}>
              <Input type="number" min={0} max={365} value={c.fullEvery} onChange={(e) => set({ fullEvery: Math.max(0, Number(e.target.value) || 0) })} />
            </Field>
            <Field label={t('backups.field.keepFull')} hint={t('backups.field.keepFullHint')}>
              <Input type="number" min={1} max={365} value={c.keepFull} onChange={(e) => set({ keepFull: Math.max(1, Number(e.target.value) || 1) })} />
            </Field>
          </div>
        </Group>

        <Group title={t('backups.section.security')}>
          <Field label={t('backups.field.passphrase')} hint={job && c.passphrase === '********' ? t('mail.secretKept') : t('backups.field.passphraseHint')}>
            <Input type="password" value={c.passphrase ?? ''} onChange={(e) => set({ passphrase: e.target.value })} autoComplete="new-password" />
          </Field>
          {c.passphrase && c.passphrase !== '********' && <p className="rounded-md bg-warning-soft px-3 py-2 text-[12.5px] text-warning">{t('backups.field.passphraseWarn')}</p>}
          {!c.passphrase && <p className="rounded-md bg-info-soft px-3 py-2 text-[12.5px] text-info">{t('backups.field.noPassphrase')}</p>}
        </Group>

        <Group title={t('backups.section.notify')}>
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('backups.notify.on')}>
              <Select value={c.notify.on} onChange={(e) => set({ notify: { ...c.notify, on: e.target.value as JobConfig['notify']['on'] } })}>
                {(['failure', 'always', 'never'] as const).map((x) => <option key={x} value={x}>{t(`backups.notify.${x}`)}</option>)}
              </Select>
            </Field>
            <Field label={t('backups.notify.emails')} hint={t('backups.notify.emailsHint')} className="sm:col-span-2">
              <Input value={emails} onChange={(e) => setEmails(e.target.value)} placeholder="it@example.com" disabled={c.notify.on === 'never'} />
            </Field>
          </div>
        </Group>
        <ErrorNote error={save.error ?? del.error} />
      </div>
    </Modal>
  )
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-4">
      <h3 className="border-b border-border pb-2 text-[12.5px] font-semibold tracking-wide text-muted uppercase">{title}</h3>
      {children}
    </section>
  )
}

// ---------------------------------------------------------------- restore

function RestoreTab({ jobs, busy }: { jobs: BackupJob[]; busy: boolean }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [source, setSource] = useState<string>(jobs[0]?.id ?? 'other')
  const [target, setTarget] = useState<TargetConfig>(targetDefaults.sftp)
  const [pass, setPass] = useState('')
  const [picked, setPicked] = useState<SetInfo | null>(null)
  const ref: TargetRef = source === 'other' ? { target, passphrase: pass } : { jobId: source, passphrase: pass }
  const sets = useMutation({ mutationFn: () => backupApi.sets(ref) })
  const del = useMutation({ mutationFn: (setId: string) => backupApi.deleteSet({ ...ref, setId }), onSuccess: () => sets.mutate() })
  useEffect(() => {
    sets.reset()
  }, [source])
  const job = jobs.find((j) => j.id === source)
  return (
    <div className="grid gap-6 xl:grid-cols-5">
      <Card className="xl:col-span-2">
        <CardHeader icon={<FolderInput className="size-4" />} title={t('backups.restore.from')} description={t('backups.restore.fromDesc')} />
        <div className="space-y-4 p-5">
          <Field label={t('backups.restore.source')}>
            <Select value={source} onChange={(e) => setSource(e.target.value)}>
              {jobs.map((j) => <option key={j.id} value={j.id}>{j.name} · {t(`backups.types.${j.config.target.type}`)}</option>)}
              <option value="other">{t('backups.restore.other')}</option>
            </Select>
          </Field>
          {source === 'other' ? <TargetForm value={target} onChange={setTarget} /> : job && <Mono className="block truncate text-muted">{targetSummary(job.config.target)}</Mono>}
          <Field label={t('backups.restore.passphrase')} hint={source !== 'other' && job?.config.passphrase ? t('backups.restore.passphraseJob') : t('backups.restore.passphraseHint')}>
            <Input type="password" value={pass} onChange={(e) => setPass(e.target.value)} autoComplete="off" />
          </Field>
          <Button variant="primary" className="w-full" icon={<RefreshCw className="size-4" />} loading={sets.isPending} onClick={() => sets.mutate()}>{t('backups.restore.load')}</Button>
          <ErrorNote error={sets.error ?? del.error} />
        </div>
      </Card>
      <Card className="xl:col-span-3">
        <CardHeader icon={<ArchiveRestore className="size-4" />} title={t('backups.restore.sets')} description={t('backups.restore.setsDesc')} />
        {!sets.data ? (
          <EmptyState icon={<CircleSlash className="size-6" />} title={t('backups.restore.notLoaded')} description={t('backups.restore.notLoadedDesc')} />
        ) : sets.data.length === 0 ? (
          <EmptyState icon={<DatabaseBackup className="size-6" />} title={t('backups.restore.none')} description={t('backups.restore.noneDesc')} />
        ) : (
          <Table>
            <thead>
              <tr><Th>{t('backups.col.date')}</Th><Th>{t('backups.col.type')}</Th><Th>{t('backups.col.contents')}</Th><Th>{t('backups.col.size')}</Th><Th className="w-0" /></tr>
            </thead>
            <tbody>
              {sets.data.map((s) => (
                <tr key={s.id}>
                  <Td>
                    <div className="font-medium whitespace-nowrap">{formatDate(s.createdAt, i18n.language)}</div>
                    <div className="text-[12px] text-muted">{s.jobName} · v{s.version}</div>
                  </Td>
                  <Td>
                    <div className="flex flex-wrap gap-1">
                      <Badge tone={s.kind === 'full' ? 'primary' : 'neutral'}>{t(`backups.kind.${s.kind}`)}</Badge>
                      {s.encrypted && <Badge tone="success"><Lock className="size-3" /></Badge>}
                    </div>
                  </Td>
                  <Td className="text-[12.5px]">
                    <div className="max-w-56 truncate">{s.sources.map((x) => (x.type === 'system' ? t('backups.what.system') : x.name)).join(', ')}</div>
                    <div className="text-muted">{t('backups.files', { count: s.totalFiles })}</div>
                  </Td>
                  <Td className="whitespace-nowrap text-[12.5px] tabular-nums">
                    <div>{formatBytes(s.stored)}</div>
                    <div className="text-muted">{t('backups.changed', { size: formatBytes(s.bytes) })}</div>
                  </Td>
                  <Td>
                    <div className="flex gap-1">
                      <Button size="sm" variant="primary" disabled={busy} onClick={() => setPicked(s)}>{t('backups.restore.restore')}</Button>
                      <ConfirmButton icon={<Trash2 className="size-4" />} onConfirm={() => del.mutate(s.id)} confirmLabel={s.kind === 'full' ? t('backups.restore.deleteChain') : t('backups.restore.deleteConfirm')}>
                        <span className="sr-only">{t('common.delete')}</span>
                      </ConfirmButton>
                    </div>
                  </Td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>
      {picked && (
        <RestoreModal
          set={picked}
          refBase={ref}
          onClose={() => setPicked(null)}
          onStarted={() => {
            setPicked(null)
            qc.invalidateQueries({ queryKey: ['backup-jobs'] })
          }}
        />
      )}
    </div>
  )
}

function RestoreModal({ set: s, refBase, onClose, onStarted }: { set: SetInfo; refBase: TargetRef; onClose: () => void; onStarted: () => void }) {
  const { t, i18n } = useTranslation()
  const backends = useQuery({ queryKey: ['backends'], queryFn: api.backends })
  const summary = useQuery({ queryKey: ['set-summary', s.id, refBase.jobId], queryFn: () => backupApi.summary({ ...refBase, setId: s.id }) })
  const [system, setSystem] = useState(false)
  const [storage, setStorage] = useState<Record<string, string>>({})
  const [where, setWhere] = useState<'original' | 'folder'>('folder')
  const [folder, setFolder] = useState(() => `/Restored ${new Date(s.createdAt).toISOString().slice(0, 10)}`)
  const [prefix, setPrefix] = useState('')
  const [overwrite, setOverwrite] = useState(false)
  const [restart, setRestart] = useState(true)
  const req = (): RestoreRequest => ({
    ...refBase, setId: s.id, system, storage: Object.entries(storage).map(([source, dest]) => ({ source, dest })),
    prefix: prefix.trim() || undefined, subfolder: where === 'folder' ? folder : undefined, overwrite, restart,
  })
  const start = useMutation({ mutationFn: () => backupApi.restore(req()), onSuccess: onStarted })
  const nothing = !system && Object.keys(storage).length === 0
  return (
    <Modal
      open
      onClose={onClose}
      wide
      title={t('backups.restore.title')}
      description={t('backups.restore.desc', { date: formatDate(s.createdAt, i18n.language), kind: t(`backups.kind.${s.kind}`) })}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant={system ? 'danger' : 'primary'} icon={<ArchiveRestore className="size-4" />} loading={start.isPending} disabled={nothing || !summary.data} onClick={() => start.mutate()}>{t('backups.restore.start')}</Button>
        </>
      }
    >
      <ErrorNote error={summary.error} />
      {summary.isLoading && <p className="text-[13px] text-muted">{t('common.loading')}</p>}
      {summary.data && (
        <div className="space-y-5">
          {summary.data.chain.length > 1 && <p className="rounded-md bg-info-soft px-3 py-2 text-[12.5px] text-info">{t('backups.restore.chain', { count: summary.data.chain.length })}</p>}
          <div className="divide-y divide-border rounded-lg border border-border">
            {summary.data.sources.map((src) => {
              const isSys = src.type === 'system'
              const id = src.id ?? ''
              const on = isSys ? system : id in storage
              return (
                <div key={src.type + id} className="flex flex-wrap items-center gap-3 p-3">
                  <Checkbox checked={on} onChange={(v) => (isSys ? setSystem(v) : setStorage((o) => { const n = { ...o }; if (v) n[id] = id; else delete n[id]; return n }))} label={<span className="font-medium">{isSys ? t('backups.what.system') : src.name}</span>} />
                  <span className="text-[12.5px] text-muted">{t('backups.files', { count: src.files })} · {formatBytes(src.bytes)}</span>
                  {!isSys && on && (
                    <div className="ml-auto flex items-center gap-2 text-[12.5px]">
                      <span className="text-muted">{t('backups.restore.into')}</span>
                      <Select value={storage[id]} onChange={(e) => setStorage((o) => ({ ...o, [id]: e.target.value }))} className="h-8 w-auto">
                        {backends.data?.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}
                        {!backends.data?.some((b) => b.id === id) && <option value={id}>{src.name} ({t('backups.restore.missing')})</option>}
                      </Select>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
          {system && (
            <div className="space-y-2 rounded-md bg-danger-soft px-3 py-2.5 text-[12.5px] text-danger">
              <p className="font-medium">{t('backups.restore.systemWarn')}</p>
              <Toggle checked={restart} onChange={setRestart} label={<span className="text-[13px] text-fg">{t('backups.restore.restart')}</span>} description={t('backups.restore.restartDesc')} />
            </div>
          )}
          {Object.keys(storage).length > 0 && (
            <div className="space-y-4">
              <div className="grid gap-2 sm:grid-cols-2">
                {(['folder', 'original'] as const).map((w) => (
                  <button key={w} type="button" onClick={() => setWhere(w)} className={clsx('rounded-lg border p-3 text-left', where === w ? 'border-primary bg-primary-soft/60 ring-2 ring-[var(--pw-ring)]' : 'border-border hover:border-border-strong')}>
                    <div className="text-[13px] font-medium">{t(`backups.restore.where.${w}`)}</div>
                    <div className="text-[12px] text-muted">{t(`backups.restore.whereDesc.${w}`)}</div>
                  </button>
                ))}
              </div>
              <div className="grid gap-4 sm:grid-cols-2">
                {where === 'folder' && <Field label={t('backups.restore.folder')}><Input value={folder} onChange={(e) => setFolder(e.target.value)} className="font-mono text-[13px]" /></Field>}
                <Field label={t('backups.restore.prefix')} hint={t('backups.restore.prefixHint')}><Input value={prefix} onChange={(e) => setPrefix(e.target.value)} placeholder="/Team/Projects" className="font-mono text-[13px]" /></Field>
              </div>
              <Toggle checked={overwrite} onChange={setOverwrite} label={t('backups.restore.overwrite')} description={t('backups.restore.overwriteDesc')} />
            </div>
          )}
          <ErrorNote error={start.error} />
        </div>
      )}
    </Modal>
  )
}

// ---------------------------------------------------------------- history

function HistoryTab() {
  const { t, i18n } = useTranslation()
  const runs = useQuery({ queryKey: ['backup-runs'], queryFn: () => backupApi.runs(), refetchInterval: (q) => (q.state.data?.progress ? 2000 : 30_000) })
  const [open, setOpen] = useState<string | null>(null)
  return (
    <Card>
      <CardHeader icon={<CalendarClock className="size-4" />} title={t('backups.history.title')} description={t('backups.history.desc')} />
      <ErrorNote error={runs.error} />
      {runs.data && runs.data.runs.length === 0 ? (
        <EmptyState icon={<History className="size-6" />} title={t('backups.history.empty')} />
      ) : (
        <Table>
          <thead>
            <tr><Th>{t('backups.col.started')}</Th><Th>{t('backups.col.job')}</Th><Th>{t('backups.col.type')}</Th><Th>{t('backups.col.result')}</Th><Th>{t('backups.col.size')}</Th><Th className="w-0" /></tr>
          </thead>
          <tbody>
            {runs.data?.runs.map((r) => (
              <tr key={r.id}>
                <Td className="whitespace-nowrap">{formatDate(r.startedAt, i18n.language)}<div className="text-[12px] text-muted">{duration(r.startedAt, r.finishedAt)}</div></Td>
                <Td>{r.jobName || <span className="text-muted">{t('backups.restore.other')}</span>}</Td>
                <Td><Badge tone={r.kind === 'restore' ? 'accent' : r.kind === 'full' ? 'primary' : 'neutral'}>{t(`backups.kind.${r.kind}`)}</Badge></Td>
                <Td>
                  <Badge tone={r.status === 'ok' ? 'success' : r.status === 'failed' ? 'danger' : 'info'}>{t(`backups.status.${r.status}`)}</Badge>
                  {r.error && <div className="mt-1 max-w-72 truncate text-[12px] text-danger" title={r.error}>{r.error}</div>}
                </Td>
                <Td className="whitespace-nowrap text-[12.5px] tabular-nums">{t('backups.files', { count: r.files })}<div className="text-muted">{formatBytes(r.bytes)}</div></Td>
                <Td><Button size="sm" variant="ghost" onClick={() => setOpen(r.id)}>{t('backups.history.log')}</Button></Td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
      {open && <LogModal id={open} onClose={() => setOpen(null)} />}
    </Card>
  )
}

function LogModal({ id, onClose }: { id: string; onClose: () => void }) {
  const { t } = useTranslation()
  const run = useQuery({ queryKey: ['backup-run', id], queryFn: () => backupApi.getRun(id), refetchInterval: (q) => (q.state.data?.status === 'running' ? 2000 : false) })
  return (
    <Modal open onClose={onClose} wide title={t('backups.history.log')} description={run.data?.setId} footer={<Button onClick={onClose}>{t('common.close')}</Button>}>
      <ErrorNote error={run.error} />
      <pre className="max-h-[60vh] overflow-auto rounded-md bg-[var(--pw-ink-950)] p-4 font-mono text-[12px] leading-relaxed whitespace-pre-wrap text-[var(--pw-ink-100)]">{run.data?.log || run.data?.error || t('common.loading')}</pre>
    </Modal>
  )
}
