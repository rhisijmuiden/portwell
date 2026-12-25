import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { ArrowLeft, ArrowLeftRight, ArrowRight, Check, Copy, Eye, Play, Repeat, ShieldPlus } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ErrorNote, Field, Input, Modal, Select, Textarea, Toggle } from '../components/form'
import { Button } from '../components/ui'
import { api } from '../lib/api'
import { defaultConfig, minuteSteps, syncApi, type ConflictRule, type SyncConfig, type SyncEndpoint, type SyncJob, type SyncMode, type SyncOptions } from '../lib/sync'
import { FolderPicker } from './FolderPicker'
import { Flow, ProgressLine, rulesText, scheduleText } from './parts'
import { RunReport } from './Report'

const steps = ['where', 'how', 'rules', 'when', 'check'] as const
type Step = (typeof steps)[number]
const modeIcon: Record<SyncMode, typeof Copy> = { two_way: ArrowLeftRight, backup: ShieldPlus, mirror: Copy }

const complete = (e: SyncEndpoint) => (e.kind === 'storage' ? !!e.backendId : e.kind === 'share' ? !!e.path && e.path !== '/' : !!e.remote?.config.host)

/** Creates or changes a sync job, one question at a time. */
export function Wizard({ job, options, onClose, onDone }: { job?: SyncJob; options: SyncOptions; onClose: () => void; onDone: (j: SyncJob) => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [step, setStep] = useState<Step>('where')
  const [c, setC] = useState<SyncConfig>(() => job?.config ?? defaultConfig(options.admin, options.defaultExclude, options.minMinutes))
  const [name, setName] = useState(job?.name ?? '')
  const [emails, setEmails] = useState((job?.config.notify.emails ?? []).join(', '))
  const [exclude, setExclude] = useState((job?.config.exclude ?? options.defaultExclude).join('\n'))
  const [draft, setDraft] = useState<SyncJob | null>(null) // saved, still switched off
  const backends = useQuery({ queryKey: ['backends'], queryFn: api.backends, enabled: options.admin })
  const set = (p: Partial<SyncConfig>) => setC((o) => ({ ...o, ...p }))
  const setS = (p: Partial<SyncConfig['schedule']>) => setC((o) => ({ ...o, schedule: { ...o.schedule, ...p } }))
  const at = steps.indexOf(step)
  const ready = complete(c.a) && complete(c.b)

  const label = (e: SyncEndpoint) =>
    e.kind === 'share' ? e.path : `${e.kind === 'remote' ? e.remote?.config.host || t('sync.kind.remote') : backends.data?.find((b) => b.id === e.backendId)?.name ?? t('sync.kind.storage')}: ${e.path || '/'}`
  const labels: [string, string] = [label(c.a), label(c.b)]
  const suggestion = labels.map((l) => l.split('/').filter(Boolean).pop()?.replace(/: *$/, '') ?? l).join(c.mode === 'two_way' ? ' ↔ ' : ' → ')

  const save = useMutation({
    mutationFn: (enabled: boolean) => {
      const input = {
        name: name.trim() || suggestion, enabled,
        config: { ...c, exclude: exclude.split('\n').map((x) => x.trim()).filter(Boolean), notify: { ...c.notify, emails: emails.split(/[,;\s]+/).filter(Boolean) } },
      }
      const id = job?.id ?? draft?.id
      return id ? syncApi.update(id, input) : syncApi.create(input)
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: ['sync-jobs'] }),
  })
  const preview = useMutation({
    mutationFn: async () => {
      const j = await save.mutateAsync(false)
      setDraft(j)
      return syncApi.run(j.id, { preview: true })
    },
  })
  const go = (s: Step) => { save.reset(); preview.reset(); setStep(s) }
  const finish = () => save.mutate(job ? job.enabled : true, { onSuccess: onDone })
  const swap = () => setC((o) => ({ ...o, a: o.b, b: o.a, deleteOnA: o.deleteOnB, deleteOnB: o.deleteOnA, conflict: o.conflict === 'a' ? 'b' : o.conflict === 'b' ? 'a' : o.conflict }))

  return (
    <Modal open wide onClose={onClose} title={job ? t('sync.wizard.edit', { name: job.name }) : t('sync.wizard.title')}
      footer={
        <>
          {at > 0 && <Button className="mr-auto" icon={<ArrowLeft className="size-4" />} onClick={() => go(steps[at - 1])}>{t('sync.wizard.back')}</Button>}
          {job && step !== 'check' && <Button loading={save.isPending} disabled={!ready} onClick={finish}>{t('common.save')}</Button>}
          {step !== 'check'
            ? <Button variant="primary" disabled={!ready} onClick={() => go(steps[at + 1])}>{t('sync.wizard.next')}<ArrowRight className="size-4" /></Button>
            : <Button variant="primary" icon={job ? <Check className="size-4" /> : <Play className="size-4" />} loading={save.isPending && !preview.isPending} disabled={preview.isPending} onClick={finish}>{t(job ? 'common.save' : 'sync.wizard.activate')}</Button>}
        </>
      }
    >
      <ol className="mb-6 flex gap-2" aria-label={t('sync.wizard.steps')}>
        {steps.map((s, i) => (
          <li key={s} className="min-w-0 flex-1">
            <button type="button" disabled={i > at && !ready} aria-current={s === step ? 'step' : undefined} onClick={() => go(s)} className="w-full text-left disabled:cursor-not-allowed">
              <span className={clsx('block h-1 rounded-full', i <= at ? 'bg-primary' : 'bg-border')} />
              <span className={clsx('mt-1.5 block truncate text-[12.5px]', s === step ? 'font-semibold' : 'text-muted')}><span className="hidden sm:inline">{i + 1}. </span>{t(`sync.wizard.step.${s}`)}</span>
            </button>
          </li>
        ))}
      </ol>

      {step === 'where' && (
        <div className="space-y-4">
          <p className="text-[13.5px] text-muted">{t('sync.where.intro')}</p>
          <div className="grid items-start gap-4 md:grid-cols-2">
            <FolderPicker side="a" value={c.a} onChange={(a) => set({ a })} options={options} jobId={job?.id ?? draft?.id} />
            <FolderPicker side="b" value={c.b} onChange={(b) => set({ b })} options={options} jobId={job?.id ?? draft?.id} />
          </div>
        </div>
      )}

      {step === 'how' && (
        <div className="space-y-6">
          <div className="grid gap-3 sm:grid-cols-3" role="radiogroup" aria-label={t('sync.wizard.step.how')}>
            {(['two_way', 'backup', 'mirror'] as const).map((m) => {
              const Icon = modeIcon[m]
              return (
                <button key={m} type="button" role="radio" aria-checked={c.mode === m} onClick={() => set({ mode: m })}
                  className={clsx('flex flex-col items-start rounded-lg border p-4 text-left', c.mode === m ? 'border-primary bg-primary-soft/60 ring-2 ring-[var(--pw-ring)]' : 'border-border hover:border-border-strong')}>
                  <Icon className="size-5 text-primary" strokeWidth={1.75} aria-hidden />
                  <span className="mt-2 block text-[13.5px] font-semibold">{t(`sync.mode.${m}.name`)}</span>
                  <span className="mt-0.5 block text-[12.5px] text-muted">{t(`sync.mode.${m}.desc`)}</span>
                </button>
              )
            })}
          </div>
          <Flow config={c} labels={labels} />
          {c.mode !== 'two_way' && <div className="text-center"><Button size="sm" icon={<Repeat className="size-3.5" />} onClick={swap}>{t('sync.wizard.swap')}</Button></div>}
          {c.mode === 'two_way' && (
            <Group title={t('sync.deletes.title')} desc={t('sync.deletes.desc')}>
              <Toggle checked={c.deleteOnB} onChange={(deleteOnB) => set({ deleteOnB })} label={t('sync.deletes.fromA')} description={t(c.deleteOnB ? 'sync.deletes.fromAOn' : 'sync.deletes.fromAOff')} />
              <Toggle checked={c.deleteOnA} onChange={(deleteOnA) => set({ deleteOnA })} label={t('sync.deletes.fromB')} description={t(c.deleteOnA ? 'sync.deletes.fromBOn' : 'sync.deletes.fromBOff')} />
            </Group>
          )}
          {c.mode === 'mirror' && <p className="rounded-md bg-warning-soft px-3 py-2 text-[13px]">{t('sync.mode.mirror.warn')}</p>}
        </div>
      )}

      {step === 'rules' && (
        <div className="space-y-6">
          {c.mode === 'two_way' && (
            <Field label={t('sync.rules.conflict')} hint={t(`sync.rules.conflictHint.${c.conflict}`)}>
              <Select value={c.conflict} onChange={(e) => set({ conflict: e.target.value as ConflictRule })}>{(['keep_both', 'newest', 'ask', 'a', 'b'] as const).map((x) => <option key={x} value={x}>{t(`sync.rules.conflicts.${x}`)}</option>)}</Select>
            </Field>
          )}
          <Group title={t('sync.rules.safety')}>
            {options.admin && <Toggle checked={c.recoverable} onChange={(recoverable) => set({ recoverable })} label={t('sync.rules.recoverable')} description={t('sync.rules.recoverableDesc')} />}
            <Toggle checked={c.guardPercent < 100} onChange={(on) => set({ guardPercent: on ? 25 : 100 })} label={t('sync.rules.guard')} description={t('sync.rules.guardDesc')} />
            {c.guardPercent < 100 && <Field label={t('sync.rules.guardPercent')} className="max-w-60"><Input type="number" min={1} max={99} value={c.guardPercent || ''} onChange={(e) => set({ guardPercent: Math.min(99, Number(e.target.value) || 0) })} /></Field>}
          </Group>
          <Group title={t('sync.rules.files')}>
            <Field label={t('sync.rules.exclude')} hint={t('sync.rules.excludeHint')}><Textarea value={exclude} onChange={(e) => setExclude(e.target.value)} className="min-h-28 font-mono text-[12.5px]" spellCheck={false} /></Field>
            <Toggle checked={c.verify} onChange={(verify) => set({ verify })} label={t('sync.rules.verify')} description={t('sync.rules.verifyDesc')} />
            <Field label={t('sync.rules.limit')} hint={t('sync.rules.limitHint')} className="max-w-60"><Input type="number" min={0} step={0.5} value={c.limitKBps ? Math.round((c.limitKBps / 1024) * 100) / 100 : ''} placeholder={t('sync.rules.noLimit')} onChange={(e) => set({ limitKBps: Math.round(Math.max(0, Number(e.target.value) || 0) * 1024) })} /></Field>
          </Group>
        </div>
      )}

      {step === 'when' && (
        <div className="space-y-6">
          <Group title={t('sync.when.schedule')}>
            <div className="grid gap-4 sm:grid-cols-3">
              <Field label={t('backups.schedule.mode')}>
                <Select value={c.schedule.mode} onChange={(e) => { const mode = e.target.value as SyncConfig['schedule']['mode']; setS({ mode, every: mode === 'minutes' ? Math.max(15, options.minMinutes) : 1 }) }}>
                  {(['minutes', 'hourly', 'daily', 'weekly', 'manual'] as const).map((m) => <option key={m} value={m}>{t(`sync.when.modes.${m}`)}</option>)}
                </Select>
              </Field>
              {c.schedule.mode === 'minutes' && <Field label={t('backups.schedule.every')} hint={options.minMinutes > 1 ? t('sync.when.min', { count: options.minMinutes }) : undefined}><Select value={c.schedule.every} onChange={(e) => setS({ every: Number(e.target.value) })}>{[...new Set([...minuteSteps, options.minMinutes, c.schedule.every ?? 15])].filter((m) => m >= options.minMinutes).sort((a, b) => a - b).map((m) => <option key={m} value={m}>{t('sync.schedule.everyMinutes', { count: m })}</option>)}</Select></Field>}
              {c.schedule.mode === 'hourly' && <Field label={t('backups.schedule.every')}><Select value={c.schedule.every} onChange={(e) => setS({ every: Number(e.target.value) })}>{[1, 2, 3, 4, 6, 8, 12, 24].map((h) => <option key={h} value={h}>{t('backups.schedule.everyHours', { count: h })}</option>)}</Select></Field>}
              {(c.schedule.mode === 'daily' || c.schedule.mode === 'weekly') && <Field label={t('backups.schedule.time')}><Input type="time" value={c.schedule.time ?? '02:00'} onChange={(e) => setS({ time: e.target.value })} /></Field>}
            </div>
            {c.schedule.mode === 'weekly' && (
              <div className="flex flex-wrap gap-1.5">
                {[1, 2, 3, 4, 5, 6, 0].map((d) => {
                  const on = !!c.schedule.weekdays?.includes(d)
                  return <button key={d} type="button" aria-pressed={on} aria-label={t(`backups.weekdays.${d}`)} onClick={() => setS({ weekdays: on ? c.schedule.weekdays!.filter((x) => x !== d) : [...(c.schedule.weekdays ?? []), d] })} className={clsx('h-8 min-w-12 rounded-md border px-2 text-[12.5px] font-medium', on ? 'border-primary bg-primary-soft text-primary-soft-fg' : 'border-border text-muted hover:border-border-strong')}>{t(`backups.weekdaysShort.${d}`)}</button>
                })}
              </div>
            )}
          </Group>
          <Group title={t('sync.when.retry')} desc={t('sync.when.retryDesc')}>
            <div className="grid gap-4 sm:grid-cols-3">
              <Field label={t('sync.when.retries')}><Input type="number" min={0} max={20} value={c.retries} onChange={(e) => set({ retries: Math.min(20, Math.max(0, Number(e.target.value) || 0)) })} /></Field>
              <Field label={t('sync.when.retryMinutes')}><Input type="number" min={1} max={1440} value={c.retryMinutes || ''} onChange={(e) => set({ retryMinutes: Number(e.target.value) || 0 })} /></Field>
            </div>
          </Group>
          <Group title={t('sync.when.mail')}>
            <div className="grid gap-4 sm:grid-cols-3">
              <Field label={t('sync.when.mailWhen')}><Select value={c.notify.on} onChange={(e) => set({ notify: { ...c.notify, on: e.target.value as SyncConfig['notify']['on'] } })}>{(['failure', 'always', 'never'] as const).map((x) => <option key={x} value={x}>{t(`sync.when.mail_${x}`)}</option>)}</Select></Field>
              {options.admin ? <Field label={t('backups.notify.emails')} hint={t('sync.when.emailsHintAdmin')} className="sm:col-span-2"><Input value={emails} onChange={(e) => setEmails(e.target.value)} placeholder="studio@example.com" disabled={c.notify.on === 'never'} /></Field> : <p className="self-end pb-2 text-[13px] text-muted sm:col-span-2">{t('sync.when.emailsHint')}</p>}
            </div>
          </Group>
        </div>
      )}

      {step === 'check' && (
        <div className="space-y-5">
          <Field label={t('sync.wizard.name')}><Input value={name} onChange={(e) => setName(e.target.value)} placeholder={suggestion} maxLength={100} /></Field>
          <div className="rounded-lg border border-border p-4">
            <Flow config={c} labels={labels} />
            <p className="mt-4 text-[13.5px]">{rulesText(c, t)} {scheduleText(c, t)}. {t(c.recoverable ? 'sync.fact.recoverable' : 'sync.fact.permanent')}.</p>
          </div>
          {!job && !draft && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg bg-info-soft px-4 py-3">
              <p className="min-w-0 flex-1 basis-60 text-[13px]">{t('sync.wizard.previewDesc')}</p>
              <Button icon={<Eye className="size-4" />} loading={preview.isPending} onClick={() => preview.mutate()}>{t('sync.preview')}</Button>
            </div>
          )}
          {draft && <DraftPreview id={draft.id} started={preview.submittedAt} busy={preview.isPending} labels={labels} onAgain={() => preview.mutate()} />}
        </div>
      )}
      <div className="mt-4"><ErrorNote error={save.error ?? preview.error} /></div>
    </Modal>
  )
}

function Group({ title, desc, children }: { title: string; desc?: string; children: ReactNode }) {
  return (
    <section className="space-y-4">
      <div className="border-b border-border pb-2"><h3 className="text-[13.5px] font-semibold">{title}</h3>{desc && <p className="text-[12.5px] text-muted">{desc}</p>}</div>
      {children}
    </section>
  )
}

/** Follows the preview of a job that was just saved and shows the outcome. */
function DraftPreview({ id, started, busy, labels, onAgain }: { id: string; started: number; busy: boolean; labels: [string, string]; onAgain: () => void }) {
  const { t } = useTranslation()
  const job = useQuery({ queryKey: ['sync-job', id, started], queryFn: () => syncApi.job(id), enabled: !busy, refetchInterval: (q) => (!q.state.data || q.state.data.active ? 1000 : false) })
  const done = !busy && !!job.data && !job.data.active
  const run = useQuery({ queryKey: ['sync-preview', id, started], queryFn: () => syncApi.preview(id), enabled: done })
  useEffect(() => { document.getElementById('pw-preview')?.scrollIntoView({ block: 'nearest' }) }, [run.data])
  return (
    <section id="pw-preview" className="space-y-3">
      <div className="flex items-center justify-between gap-3"><h3 className="text-[13.5px] font-semibold">{t('sync.previewTitle')}</h3>{done && <Button size="sm" variant="ghost" onClick={onAgain}>{t('sync.wizard.again')}</Button>}</div>
      {!done && <ProgressLine a={job.data?.active ?? { preview: true, waiting: false }} />}
      <ErrorNote error={job.error ?? run.error} />
      {done && run.data && <RunReport run={run.data} labels={labels} />}
    </section>
  )
}
