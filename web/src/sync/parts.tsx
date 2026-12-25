import clsx from 'clsx'
import type { TFunction } from 'i18next'
import { AlertTriangle, ArrowLeftRight, ArrowRight, CheckCircle2, CircleDashed, Clock3, Globe, HardDrive, FolderTree, Loader2, PauseCircle, RotateCw, ShieldAlert, UserX, XCircle } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { formatBytes } from '../components/form'
import { Badge, Card } from '../components/ui'
import { formatDate } from '../lib/format'
import type { JobState, RunStatus, SyncActive, SyncConfig, SyncEndpoint, SyncJob, SyncRun } from '../lib/sync'

type Tone = 'neutral' | 'primary' | 'success' | 'warning' | 'danger' | 'info'

const states: Record<JobState, { tone: Tone; icon: typeof Clock3 }> = {
  ok: { tone: 'success', icon: CheckCircle2 },
  running: { tone: 'info', icon: Loader2 },
  waiting: { tone: 'info', icon: Clock3 },
  retrying: { tone: 'warning', icon: RotateCw },
  failed: { tone: 'danger', icon: XCircle },
  blocked: { tone: 'danger', icon: ShieldAlert },
  held: { tone: 'warning', icon: UserX },
  conflicts: { tone: 'warning', icon: AlertTriangle },
  partial: { tone: 'warning', icon: AlertTriangle },
  cancelled: { tone: 'neutral', icon: CircleDashed },
  paused: { tone: 'neutral', icon: PauseCircle },
  new: { tone: 'neutral', icon: CircleDashed },
}

export function StateBadge({ state, preview }: { state: JobState; preview?: boolean }) {
  const { t } = useTranslation()
  const s = states[state]
  return <Badge tone={s.tone}><s.icon className={clsx('size-3.5', state === 'running' && 'animate-spin')} aria-hidden />{t(preview && state === 'running' ? 'sync.state.preview' : `sync.state.${state}`)}</Badge>
}

const runTone: Record<RunStatus, JobState> = { running: 'running', ok: 'ok', partial: 'partial', failed: 'failed', blocked: 'blocked', cancelled: 'cancelled' }
export function RunBadge({ run }: { run: SyncRun }) {
  const { t } = useTranslation()
  const s = states[runTone[run.status]]
  return <Badge tone={s.tone}><s.icon className={clsx('size-3.5', run.status === 'running' && 'animate-spin')} aria-hidden />{t(`sync.run.${run.status}`)}</Badge>
}

const kindIcon = { storage: HardDrive, share: FolderTree, remote: Globe }

/** Splits "NAS: /Music" into the system and the folder. */
export function splitLabel(label: string, kind: SyncEndpoint['kind'], own: string): [string, string] {
  const i = label.indexOf(': /')
  return i > 0 && (kind !== 'share' || !label.startsWith('/')) ? [label.slice(0, i), label.slice(i + 2)] : [own, label]
}

function Plate({ e, label, letter, end }: { e: SyncEndpoint; label: string; letter: string; end?: boolean }) {
  const { t } = useTranslation()
  const Icon = kindIcon[e.kind]
  const [system, folder] = splitLabel(label, e.kind, t('sync.kind.share'))
  return (
    <div className={clsx('flex min-w-0 flex-1 items-center gap-3 rounded-md border border-border bg-surface-2/60 px-3 py-2.5', end && 'sm:flex-row-reverse sm:text-right')}>
      <span className="grid size-9 shrink-0 place-items-center rounded-md bg-surface text-primary ring-1 ring-border"><Icon className="size-[18px]" strokeWidth={1.75} aria-hidden /></span>
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[13px] font-semibold"><span className="sr-only">{t('sync.side', { side: letter })}: </span>{system}</span>
        <span className="block truncate font-mono text-[12px] text-muted" title={folder}>{folder}</span>
      </span>
    </div>
  )
}

/** The two systems of a job and what flows between them. */
export function Flow({ config: c, labels, active }: { config: SyncConfig; labels: [string, string]; active?: boolean }) {
  const { t } = useTranslation()
  const two = c.mode === 'two_way'
  const Arrow = two ? ArrowLeftRight : ArrowRight
  return (
    <div className="flex flex-col items-stretch sm:flex-row sm:items-center">
      <Plate e={c.a} label={labels[0]} letter="A" />
      <div className={clsx('pw-flow mx-auto sm:mx-0', active && 'pw-flow-on')} title={t(`sync.mode.${c.mode}.name`)}>
        <span className="grid size-7 place-items-center rounded-full border border-border bg-surface text-primary shadow-sm">
          <Arrow className="size-3.5 rotate-90 sm:rotate-0" aria-label={t(`sync.mode.${c.mode}.name`)} />
        </span>
      </div>
      <Plate e={c.b} label={labels[1]} letter="B" end />
    </div>
  )
}

const barColor: Record<RunStatus, string> = {
  ok: 'bg-success', running: 'bg-info', partial: 'bg-warning', failed: 'bg-danger', blocked: 'bg-danger', cancelled: 'bg-[var(--pw-ink-400)]',
}

/** One bar per run, oldest first: height is the number of changes, colour the outcome. */
export function RunStrip({ runs, slots = 20, tall, onPick }: { runs: SyncRun[]; slots?: number; tall?: boolean; onPick?: (r: SyncRun) => void }) {
  const { t, i18n } = useTranslation()
  const list = runs.slice(0, slots).reverse()
  const top = Math.max(...list.map((r) => Math.log1p(r.changes)), Math.log1p(10))
  return (
    <div className={clsx('flex items-end gap-[3px]', tall ? 'h-16' : 'h-7')} role="list" aria-label={t('sync.lastRuns')}>
      {Array.from({ length: slots - list.length }, (_, i) => <span key={i} className="h-1 min-w-0 flex-1 rounded-[2px] bg-border" aria-hidden />)}
      {list.map((r) => {
        const text = `${formatDate(r.startedAt, i18n.language)}: ${t(`sync.run.${r.status}`)}, ${t('sync.changes', { count: r.changes })}${r.bytes ? `, ${formatBytes(r.bytes)}` : ''}`
        const bad = r.status === 'failed' || r.status === 'blocked'
        const bar = <span className={clsx('block w-full rounded-t-[3px] rounded-b-[1px] transition-opacity group-hover:opacity-75', barColor[r.status])} style={{ height: `${bad ? 100 : Math.max(16, (Math.log1p(r.changes) / top) * 100)}%` }} />
        return (
          <span role="listitem" key={r.id} className="h-full min-w-0 flex-1">
            {onPick
              ? <button type="button" title={text} aria-label={text} onClick={() => onPick(r)} className="group flex h-full w-full items-end">{bar}</button>
              : <span title={text} aria-label={text} className="group flex h-full w-full items-end">{bar}</span>}
          </span>
        )
      })}
    </div>
  )
}

export function scheduleText(c: SyncConfig, t: TFunction): string {
  const s = c.schedule
  switch (s.mode) {
    case 'minutes': return t('sync.schedule.everyMinutes', { count: s.every ?? 1 })
    case 'hourly': return t('backups.schedule.everyHours', { count: s.every ?? 1 })
    case 'daily': return t('backups.schedule.dailyAt', { time: s.time })
    case 'weekly': return t('backups.schedule.weeklyAt', { days: (s.weekdays ?? []).map((d) => t(`backups.weekdays.${d}`)).join(', '), time: s.time })
  }
  return t('sync.schedule.manual')
}

/** What the job does, in one or two sentences. */
export function rulesText(c: SyncConfig, t: TFunction): string {
  if (c.mode !== 'two_way') return t(`sync.mode.${c.mode}.rule`)
  const key = c.deleteOnA && c.deleteOnB ? 'both' : c.deleteOnA ? 'onA' : c.deleteOnB ? 'onB' : 'none'
  return `${t('sync.mode.two_way.rule')} ${t(`sync.deletes.${key}`)}`
}

export function ProgressLine({ a }: { a: SyncActive }) {
  const { t } = useTranslation()
  const p = a.progress
  const pct = p && p.total > 0 ? Math.min(100, Math.round((p.bytesTotal > 0 ? p.bytesDone / p.bytesTotal : p.done / p.total) * 100)) : null
  return (
    <div aria-live="polite">
      <div className="h-1.5 overflow-hidden rounded-full bg-primary-soft">
        {pct === null
          ? <div className="h-full w-1/3 animate-[pw-slide_1.4s_ease-in-out_infinite] rounded-full bg-primary" />
          : <div className="h-full rounded-full bg-primary transition-[width] duration-500" style={{ width: `${pct}%` }} />}
      </div>
      <div className="mt-1.5 flex justify-between gap-4 text-[12.5px] text-muted">
        <span className="min-w-0 truncate">
          {a.waiting ? t('sync.waitingText') : t(`sync.phase.${p?.phase ?? 'connect'}`)}
          {p?.phase === 'scan' && ` · ${t('sync.scanned', { a: p.scanned[0], b: p.scanned[1] })}`}
          {p?.current && <span className="font-mono text-[12px]"> · {p.current}</span>}
        </span>
        {pct !== null && p && <span className="shrink-0 tabular-nums">{p.done} / {p.total}{p.bytesTotal > 0 && ` · ${formatBytes(p.bytesDone)} / ${formatBytes(p.bytesTotal)}`}</span>}
      </div>
    </div>
  )
}

export function Note({ tone, icon, title, children, action }: { tone: 'warning' | 'danger' | 'info'; icon: ReactNode; title: ReactNode; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className={clsx('flex flex-wrap items-start gap-3 rounded-lg border px-4 py-3', tone === 'warning' && 'border-warning/30 bg-warning-soft', tone === 'danger' && 'border-danger/30 bg-danger-soft', tone === 'info' && 'border-info/30 bg-info-soft')}>
      <span className={clsx('mt-0.5 shrink-0', tone === 'warning' && 'text-warning', tone === 'danger' && 'text-danger', tone === 'info' && 'text-info')}>{icon}</span>
      <div className="min-w-0 flex-1 basis-60">
        <p className="text-[13.5px] font-semibold">{title}</p>
        {children && <div className="mt-0.5 text-[13px] text-muted">{children}</div>}
      </div>
      {action && <div className="flex flex-wrap gap-2 self-center">{action}</div>}
    </div>
  )
}

export function Tile({ label, value, sub, icon, tone }: { label: string; value: ReactNode; sub?: ReactNode; icon: ReactNode; tone?: 'danger' }) {
  return (
    <Card className="p-5">
      <div className="flex items-center justify-between text-[13px] text-muted">{label}<span className={tone === 'danger' ? 'text-danger' : 'text-primary'}>{icon}</span></div>
      <div className="mt-2 text-2xl font-semibold tracking-tight tabular-nums">{value}</div>
      {sub && <div className="mt-0.5 text-[12.5px] text-muted">{sub}</div>}
    </Card>
  )
}

export function duration(a: string, b?: string) {
  const s = Math.max(0, Math.round(((b ? new Date(b).getTime() : Date.now()) - new Date(a).getTime()) / 1000))
  if (s < 60) return `${s}s`
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`
}

export const pollJobs = (jobs?: SyncJob[]) => (jobs?.some((j) => j.active) ? 1500 : 15_000)
