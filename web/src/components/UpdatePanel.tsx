import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { ArrowDownCircle, CircleCheck, Copy, ExternalLink, FlaskConical, RefreshCw, ShieldCheck, TriangleAlert } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type Channel, type SystemInfo, type UpdateStatus } from '../lib/api'
import { relativeTime } from '../lib/format'
import { Badge, Button, Mono } from './ui'

/** Channel switch: production (main) or test (test branch). */
export function ChannelSwitch({ info }: { info: SystemInfo }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const m = useMutation({
    mutationFn: (c: Channel) => api.setChannel(c),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['info'] })
      qc.invalidateQueries({ queryKey: ['update'] })
    },
  })
  const options: { key: Channel; icon: typeof ShieldCheck }[] = [
    { key: 'production', icon: ShieldCheck },
    { key: 'test', icon: FlaskConical },
  ]
  const current = m.isPending ? m.variables : info.channel
  return (
    <div>
      <div className="text-[13px] font-semibold">{t('info.channel.title')}</div>
      <p className="mt-0.5 mb-3 text-[13px] text-muted">{t('info.channel.desc')}</p>
      <div className="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label={t('info.channel.title')}>
        {options.map(({ key, icon: Icon }) => {
          const active = current === key
          return (
            <button
              key={key}
              role="radio"
              aria-checked={active}
              disabled={m.isPending}
              onClick={() => !active && m.mutate(key)}
              className={clsx(
                'flex items-start gap-3 rounded-md border p-3 text-left transition-all duration-150',
                active ? 'border-primary bg-primary-soft ring-2 ring-[var(--pw-ring)]' : 'border-border bg-surface hover:border-border-strong',
              )}
            >
              <Icon className={clsx('mt-0.5 size-[18px]', active ? 'text-primary' : 'text-muted', key === 'test' && active && 'text-warning')} />
              <div>
                <div className="text-[13.5px] font-semibold">{t(`info.channel.${key}`)}</div>
                <div className="text-[12.5px] text-muted">{t(`info.channel.${key}Hint`)}</div>
              </div>
            </button>
          )
        })}
      </div>
    </div>
  )
}

/** Update check, install button and live progress. */
export function UpdateBox({ info }: { info: SystemInfo }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [confirm, setConfirm] = useState(false)
  const [polling, setPolling] = useState(false)
  const check = useQuery({ queryKey: ['update', info.channel], queryFn: () => api.checkUpdate(), retry: false, staleTime: 60_000 })
  const refresh = useMutation({
    mutationFn: () => api.checkUpdate(true),
    onSuccess: (d) => qc.setQueryData(['update', info.channel], d),
  })
  const apply = useMutation({ mutationFn: api.applyUpdate, onSuccess: () => setPolling(true) })
  const [restartTarget, setRestartTarget] = useState<string>()
  const [done, setDone] = useState(false)
  const status = useQuery({
    queryKey: ['update-status'],
    queryFn: api.updateStatus,
    enabled: polling && !restartTarget,
    refetchInterval: 1000,
    retry: true,
  })

  useEffect(() => {
    if (status.data?.state === 'restarting') setRestartTarget(status.data.target)
  }, [status.data])

  // After "restarting", wait until the server answers with the new version, then reload.
  useEffect(() => {
    if (!restartTarget) return
    const id = setInterval(async () => {
      try {
        const h = await api.health()
        if (h.version === restartTarget) {
          clearInterval(id)
          setDone(true)
          setTimeout(() => window.location.reload(), 1200)
        }
      } catch {
        /* server is restarting */
      }
    }, 1500)
    return () => clearInterval(id)
  }, [restartTarget])

  const data = refresh.data ?? check.data
  const err = refresh.error ?? check.error
  const busyState: UpdateStatus['state'] | undefined = restartTarget ? 'restarting' : polling ? status.data?.state : undefined
  const running = polling && busyState !== 'failed'

  return (
    <div>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
        <div>
          <div className="text-[13px] font-semibold">{t('info.updates.title')}</div>
          {data && <div className="text-[12.5px] text-muted">{t('info.updates.lastChecked', { time: relativeTime(data.checkedAt, i18n.language, t) })}</div>}
        </div>
        <Button size="sm" icon={<RefreshCw className="size-4" />} loading={refresh.isPending || check.isLoading} onClick={() => refresh.mutate()} disabled={running}>
          {refresh.isPending || check.isLoading ? t('info.updates.checking') : t('info.updates.check')}
        </Button>
      </div>

      {err && !data && (
        <Notice tone="danger" icon={<TriangleAlert className="size-5" />} title={t('info.updates.failed')}>
          {(err as Error).message}
        </Notice>
      )}

      {data && running && (
        <Notice tone="info" icon={<RefreshCw className="size-5 animate-spin" />} title={done ? t('info.updates.states.done') : t(`info.updates.states.${busyState ?? 'downloading'}`)}>
          <Progress state={done ? 'done' : busyState} />
        </Notice>
      )}

      {data && polling && busyState === 'failed' && (
        <Notice tone="danger" icon={<TriangleAlert className="size-5" />} title={t('info.updates.states.failed')}>
          {status.data?.error}
        </Notice>
      )}

      {data && !running && busyState !== 'failed' && (
        <>
          {!data.latest && <Notice tone="neutral" icon={<CircleCheck className="size-5" />} title={t('info.updates.upToDate')}>{t('info.updates.noReleases')}</Notice>}
          {data.latest && !data.updateAvailable && (
            <Notice tone="success" icon={<CircleCheck className="size-5" />} title={t('info.updates.upToDate')}>
              {t('info.updates.upToDateDesc', { version: data.currentVersion, channel: t(`info.channel.${data.channel}`) })}
            </Notice>
          )}
          {data.latest && data.updateAvailable && (
            <Notice
              tone="accent"
              icon={<ArrowDownCircle className="size-5" />}
              title={
                <span className="flex flex-wrap items-center gap-2">
                  {t('info.updates.available')} <Badge tone={data.latest.prerelease ? 'warning' : 'primary'}>v{data.latest.version}</Badge>
                </span>
              }
            >
              <p>{data.downgrade ? t('info.updates.downgradeDesc', { version: data.latest.version }) : t('info.updates.availableDesc', { version: data.latest.version })}</p>
              {data.latest.notes && (
                <details className="mt-2">
                  <summary className="cursor-pointer text-[13px] font-medium text-primary">{t('info.updates.releaseNotes')}</summary>
                  <pre className="mt-2 max-h-48 overflow-auto rounded-md bg-surface-2 p-3 font-mono text-[12px] whitespace-pre-wrap">{data.latest.notes}</pre>
                </details>
              )}
              <div className="mt-3 flex flex-wrap items-center gap-2">
                {data.canSelfUpdate && !confirm && (
                  <Button variant="primary" icon={<ArrowDownCircle className="size-4" />} onClick={() => setConfirm(true)}>
                    {data.downgrade ? t('info.updates.installDowngrade', { version: data.latest.version }) : t('info.updates.install')}
                  </Button>
                )}
                <a href={data.latest.url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-[13px] font-medium text-primary hover:underline">
                  {t('info.updates.viewOnGitHub')} <ExternalLink className="size-3.5" />
                </a>
              </div>
              {confirm && (
                <div className="pw-animate-in mt-3 rounded-md border border-border bg-surface p-3">
                  <div className="text-[13.5px] font-semibold">{t('info.updates.confirmTitle')}</div>
                  <p className="mt-1 text-[13px] text-muted">{t('info.updates.confirm', { version: data.latest.version })}</p>
                  {apply.error && <p className="mt-2 text-[13px] text-danger">{(apply.error as Error).message}</p>}
                  <div className="mt-3 flex gap-2">
                    <Button variant="primary" loading={apply.isPending} onClick={() => apply.mutate()}>{t('info.updates.install')}</Button>
                    <Button variant="ghost" onClick={() => setConfirm(false)}>{t('info.updates.cancel')}</Button>
                  </div>
                </div>
              )}
              {data.installMode === 'docker' && data.dockerImage && <DockerHint image={data.dockerImage} />}
              {!data.canSelfUpdate && data.installMode !== 'docker' && <p className="mt-2 text-[13px] text-muted">{t('info.updates.notSupported')}</p>}
            </Notice>
          )}
        </>
      )}
    </div>
  )
}

function DockerHint({ image }: { image: string }) {
  const { t } = useTranslation()
  const cmd = `docker pull ${image}\ndocker compose up -d`
  const [copied, setCopied] = useState(false)
  return (
    <div className="mt-3">
      <div className="text-[13px] font-semibold">{t('info.updates.dockerTitle')}</div>
      <p className="text-[13px] text-muted">{t('info.updates.dockerDesc')}</p>
      <div className="relative mt-2 rounded-md bg-[var(--pw-ink-950)] p-3 pr-10 text-[var(--pw-ink-100)]">
        <pre className="font-mono text-[12px] whitespace-pre-wrap">{cmd}</pre>
        <button
          className="absolute top-2 right-2 rounded p-1 text-[var(--pw-ink-400)] hover:text-white"
          onClick={() => navigator.clipboard.writeText(cmd).then(() => setCopied(true))}
          aria-label="Copy"
        >
          {copied ? <CircleCheck className="size-4 text-harbor-300" /> : <Copy className="size-4" />}
        </button>
      </div>
    </div>
  )
}

const steps = ['downloading', 'verifying', 'installing', 'restarting', 'done'] as const

function Progress({ state }: { state?: string }) {
  const idx = Math.max(0, steps.indexOf((state ?? 'downloading') as (typeof steps)[number]))
  return (
    <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-[color-mix(in_srgb,var(--pw-info)_18%,transparent)]">
      <div className="h-full rounded-full bg-info transition-all duration-500" style={{ width: `${((idx + 1) / steps.length) * 100}%` }} />
    </div>
  )
}

function Notice({ tone, icon, title, children }: { tone: 'success' | 'danger' | 'info' | 'accent' | 'neutral'; icon: React.ReactNode; title: React.ReactNode; children?: React.ReactNode }) {
  return (
    <div
      className={clsx(
        'pw-animate-in flex gap-3 rounded-md border p-4',
        tone === 'success' && 'border-[color-mix(in_srgb,var(--pw-success)_30%,transparent)] bg-success-soft',
        tone === 'danger' && 'border-[color-mix(in_srgb,var(--pw-danger)_30%,transparent)] bg-danger-soft',
        tone === 'info' && 'border-[color-mix(in_srgb,var(--pw-info)_30%,transparent)] bg-info-soft',
        tone === 'accent' && 'border-[color-mix(in_srgb,var(--pw-beacon-400)_45%,transparent)] bg-[color-mix(in_srgb,var(--pw-beacon-400)_10%,var(--pw-surface))]',
        tone === 'neutral' && 'border-border bg-surface-2',
      )}
    >
      <div
        className={clsx(
          'mt-px',
          tone === 'success' && 'text-success',
          tone === 'danger' && 'text-danger',
          tone === 'info' && 'text-info',
          tone === 'accent' && 'text-[var(--pw-beacon-600)] dark:text-[var(--pw-beacon-400)]',
          tone === 'neutral' && 'text-muted',
        )}
      >
        {icon}
      </div>
      <div className="min-w-0 flex-1 text-[13px]">
        <div className="text-[14px] font-semibold">{title}</div>
        <div className="mt-0.5 text-muted">{children}</div>
      </div>
    </div>
  )
}

export function VersionFacts({ info }: { info: SystemInfo }) {
  const { t } = useTranslation()
  const rows: [string, React.ReactNode][] = [
    [t('info.version'), <span className="flex items-center gap-2"><Mono className="text-[13px] font-semibold">v{info.build.version}</Mono>{info.build.buildChannel === 'test' && <Badge tone="warning">{t('info.channel.test')}</Badge>}</span>],
    [t('info.commit'), <Mono>{info.build.commit.slice(0, 12)}</Mono>],
    [t('info.platform'), <Mono>{info.build.os}/{info.build.arch} · {info.build.goVersion}</Mono>],
    [t('info.installMode'), t(`info.installModes.${info.installMode}`, { defaultValue: info.installMode })],
    [t('info.database'), info.database === 'postgres' ? 'PostgreSQL' : 'SQLite'],
    [t('info.license'), 'Apache License 2.0'],
    [t('info.repository'), <a className="inline-flex items-center gap-1 text-primary hover:underline" href={info.repository} target="_blank" rel="noreferrer">{info.repository.replace('https://', '')}<ExternalLink className="size-3.5" /></a>],
  ]
  return (
    <dl className="grid grid-cols-[minmax(110px,auto)_1fr] gap-x-6 gap-y-2.5 text-[13px]">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 truncate">{v}</dd>
        </div>
      ))}
    </dl>
  )
}
