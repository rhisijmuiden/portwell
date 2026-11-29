import { useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { Activity, CircleCheck, CircleDot, Circle, Clock, Database, FolderTree, GitBranch, HardDrive, Rocket, Users } from 'lucide-react'
import { Link } from 'react-router'
import { StatusDot } from '../components/form'
import { useTranslation } from 'react-i18next'
import { Badge, Card, CardHeader, PageHeader } from '../components/ui'
import { api } from '../lib/api'
import { formatUptime } from '../lib/format'
import { protocolTone } from './Protocols'

export function Dashboard() {
  const { t } = useTranslation()
  const info = useQuery({ queryKey: ['info'], queryFn: api.info, refetchInterval: 60_000 })
  const d = info.data
  const ov = useQuery({ queryKey: ['overview'], queryFn: api.overview, refetchInterval: 10_000 })
  const o = ov.data
  const counts = [
    { key: 'users', icon: Users, to: '/users', value: o?.users },
    { key: 'shares', icon: FolderTree, to: '/shares', value: o?.shares },
    { key: 'backends', icon: HardDrive, to: '/storage', value: o?.backends },
    { key: 'connections', icon: Activity, to: '/connections', value: o?.connections },
  ]
  const stats = [
    { key: 'version', icon: Rocket, value: d ? <span className="font-mono text-lg font-semibold tracking-normal">v{d.build.version}</span> : '…' },
    { key: 'channel', icon: GitBranch, value: d ? t(`info.channel.${d.channel}`) : '…' },
    { key: 'uptime', icon: Clock, value: d ? formatUptime(d.uptimeSeconds, t) : '…' },
    { key: 'database', icon: Database, value: d ? (d.database === 'postgres' ? 'PostgreSQL' : 'SQLite') : '…' },
  ]
  const phases = [
    { key: 'p1', status: 'done' },
    { key: 'p2', status: 'done' },
    { key: 'p3', status: 'done' },
    { key: 'p4', status: 'next' },
  ] as { key: string; status: 'done' | 'next' | 'planned' }[]
  return (
    <>
      <PageHeader title={t('dashboard.title')} description={t('dashboard.subtitle')} />
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        {stats.map((s) => (
          <Card key={s.key} className="p-5 transition-shadow duration-200 hover:shadow-md">
            <div className="flex items-center justify-between text-[13px] text-muted">
              {t(`dashboard.cards.${s.key}`)}
              <s.icon className="size-4 text-primary" strokeWidth={1.75} />
            </div>
            <div className="mt-2 flex items-center gap-2 text-xl font-semibold tracking-tight">{s.value}</div>
          </Card>
        ))}
      </div>

      <div className="mt-4 grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        {counts.map((c) => (
          <Link key={c.key} to={c.to}>
            <Card className="p-5 transition-all duration-200 hover:-translate-y-px hover:shadow-md">
              <div className="flex items-center justify-between text-[13px] text-muted">
                {t(`dashboard.cards.${c.key}`)}
                <c.icon className="size-4 text-primary" strokeWidth={1.75} />
              </div>
              <div className="mt-2 text-2xl font-semibold tracking-tight">{c.value ?? '…'}</div>
            </Card>
          </Link>
        ))}
      </div>

      {o && o.protocols.length > 0 && (
        <Card className="mt-6">
          <CardHeader title={t('dashboard.services.title')} description={t('dashboard.services.subtitle')} action={<Link to="/protocols" className="text-[13px] font-medium text-primary hover:underline">{t('dashboard.services.manage')}</Link>} />
          <div className="grid gap-px bg-border sm:grid-cols-2 xl:grid-cols-4">
            {o.protocols.map((p) => (
              <div key={p.name} className="bg-surface px-5 py-4">
                <div className="flex items-center gap-2 font-medium">
                  <StatusDot tone={protocolTone(p)} />
                  {t(`protocols.names.${p.name}`)}
                  {(o.connectionsByProtocol[p.name] ?? 0) > 0 && <Badge tone="primary" className="ml-auto">{o.connectionsByProtocol[p.name]}</Badge>}
                </div>
                <div className="mt-1 truncate text-[12.5px] text-muted">
                  {!p.enabled ? t('protocols.off') : p.running ? p.addr ?? t('protocols.running') : <span className="text-danger">{p.error || t('protocols.stopped')}</span>}
                </div>
              </div>
            ))}
          </div>
        </Card>
      )}

      <Card className="mt-6">
        <CardHeader title={t('dashboard.roadmap.title')} description={t('dashboard.roadmap.subtitle')} />
        <ol className="divide-y divide-border">
          {phases.map((p, i) => {
            const Icon = p.status === 'done' ? CircleCheck : p.status === 'next' ? CircleDot : Circle
            return (
              <li key={p.key} className="flex gap-4 px-5 py-4">
                <Icon className={clsx('mt-0.5 size-5 shrink-0', p.status === 'done' && 'text-success', p.status === 'next' && 'text-primary', p.status === 'planned' && 'text-[var(--pw-ink-300)] dark:text-[var(--pw-ink-600)]')} />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-[12px] text-muted">0{i + 1}</span>
                    <span className="font-semibold">{t(`dashboard.roadmap.${p.key}.title`)}</span>
                    <Badge tone={p.status === 'done' ? 'success' : p.status === 'next' ? 'primary' : 'neutral'}>{t(`dashboard.status.${p.status}`)}</Badge>
                  </div>
                  <p className="mt-0.5 text-[13px] text-muted">{t(`dashboard.roadmap.${p.key}.desc`)}</p>
                </div>
              </li>
            )
          })}
        </ol>
      </Card>
    </>
  )
}
