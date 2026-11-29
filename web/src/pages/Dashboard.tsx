import { useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { CircleCheck, CircleDot, Circle, Clock, Database, GitBranch, Rocket } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Badge, Card, CardHeader, PageHeader } from '../components/ui'
import { api } from '../lib/api'
import { formatUptime } from '../lib/format'

export function Dashboard() {
  const { t } = useTranslation()
  const info = useQuery({ queryKey: ['info'], queryFn: api.info, refetchInterval: 60_000 })
  const d = info.data
  const stats = [
    { key: 'version', icon: Rocket, value: d ? <span className="font-mono text-lg font-semibold tracking-normal">v{d.build.version}</span> : '…' },
    { key: 'channel', icon: GitBranch, value: d ? t(`info.channel.${d.channel}`) : '…' },
    { key: 'uptime', icon: Clock, value: d ? formatUptime(d.uptimeSeconds, t) : '…' },
    { key: 'database', icon: Database, value: d ? (d.database === 'postgres' ? 'PostgreSQL' : 'SQLite') : '…' },
  ]
  const phases = [
    { key: 'p1', status: 'done' },
    { key: 'p2', status: 'next' },
    { key: 'p3', status: 'planned' },
    { key: 'p4', status: 'planned' },
  ] as const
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
