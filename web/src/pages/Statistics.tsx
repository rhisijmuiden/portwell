import { useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { Activity, ArrowDownToLine, ArrowUpFromLine, Database, Gauge, HardDrive, RefreshCw, ShieldAlert, Users } from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { EmptyState, ErrorNote, formatBytes, Table, Td, Th } from '../components/form'
import { Badge, Button, Card, CardHeader, PageHeader, Tabs } from '../components/ui'
import { insightsApi, type StatsRange, type TrafficPoint } from '../lib/api'

// Two series, validated for colour-vision deficiency on light and dark
// surfaces: harbor-500 for uploads (in), beacon-600 for downloads (out).
const IN = 'var(--pw-harbor-500)'
const OUT = 'var(--pw-beacon-600)'

function Tile({ label, value, sub, icon, tone }: { label: string; value: ReactNode; sub?: ReactNode; icon: ReactNode; tone?: 'danger' }) {
  return (
    <Card className="p-5">
      <div className="flex items-center justify-between text-[13px] text-muted">
        {label}
        <span className={clsx(tone === 'danger' ? 'text-danger' : 'text-primary')}>{icon}</span>
      </div>
      <div className="mt-2 text-2xl font-semibold tracking-tight tabular-nums">{value}</div>
      {sub && <div className="mt-0.5 text-[12.5px] text-muted">{sub}</div>}
    </Card>
  )
}

const rate = (n: number) => `${formatBytes(Math.round(n))}/s`

/** Groups hourly points into local days for the longer ranges. */
function bucketize(points: TrafficPoint[], daily: boolean): TrafficPoint[] {
  if (!daily) return points
  const out: TrafficPoint[] = []
  const idx = new Map<string, TrafficPoint>()
  for (const p of points) {
    const d = new Date(p.t)
    const key = `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`
    let b = idx.get(key)
    if (!b) {
      b = { t: new Date(d.getFullYear(), d.getMonth(), d.getDate()).toISOString(), in: 0, out: 0, peak: 0 }
      idx.set(key, b)
      out.push(b)
    }
    b.in += p.in
    b.out += p.out
    b.peak = Math.max(b.peak, p.peak)
  }
  return out
}

function niceMax(n: number): number {
  if (n <= 0) return 1024
  const exp = 1024 ** Math.floor(Math.log(n) / Math.log(1024))
  const m = n / exp
  const step = [1, 2, 2.5, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000].find((s) => s >= m) ?? 1024
  return step * exp
}

function TrafficChart({ points, daily }: { points: TrafficPoint[]; daily: boolean }) {
  const { t, i18n } = useTranslation()
  const [hover, setHover] = useState<number | null>(null)
  const max = niceMax(Math.max(...points.map((p) => Math.max(p.in, p.out)), 0))
  const label = (iso: string, long = false) =>
    new Intl.DateTimeFormat(i18n.language, daily ? { weekday: long ? 'long' : undefined, day: 'numeric', month: 'short' } : { hour: '2-digit', minute: '2-digit', ...(long ? { day: 'numeric', month: 'short' } : {}) }).format(new Date(iso))
  const every = Math.ceil(points.length / 8)
  const h = hover !== null ? points[hover] : null
  return (
    <div className="px-5 pt-4 pb-5">
      <div className="mb-3 flex flex-wrap items-center gap-4 text-[12.5px] text-muted">
        <span className="inline-flex items-center gap-1.5"><span className="size-2.5 rounded-[3px]" style={{ background: IN }} />{t('stats.uploaded')}</span>
        <span className="inline-flex items-center gap-1.5"><span className="size-2.5 rounded-[3px]" style={{ background: OUT }} />{t('stats.downloaded')}</span>
        <span className="ml-auto min-h-5 text-fg">
          {h && (
            <>
              <span className="font-medium">{label(h.t, true)}</span> · {t('stats.uploaded')} {formatBytes(h.in)} · {t('stats.downloaded')} {formatBytes(h.out)} · {t('stats.peak', { count: h.peak })}
            </>
          )}
        </span>
      </div>
      <div className="flex gap-3">
        <div className="relative flex h-52 w-14 shrink-0 flex-col justify-between text-right text-[11.5px] text-muted tabular-nums">
          <span className="-translate-y-1/2">{formatBytes(max)}</span>
          <span>{formatBytes(max / 2)}</span>
          <span className="translate-y-1/2">0</span>
        </div>
        <div className="relative min-w-0 flex-1">
          <div className="pointer-events-none absolute inset-x-0 top-0 h-52">
            <div className="absolute inset-x-0 top-0 border-t border-dashed border-border" />
            <div className="absolute inset-x-0 top-1/2 border-t border-dashed border-border" />
          </div>
          <div className="relative flex h-52 items-end border-b border-border-strong" onMouseLeave={() => setHover(null)}>
            {points.map((p, i) => (
              <div
                key={p.t}
                className={clsx('flex h-full flex-1 items-end justify-center gap-[2px] px-[1px]', hover === i && 'bg-surface-2')}
                onMouseEnter={() => setHover(i)}
                aria-label={`${label(p.t, true)}: ${formatBytes(p.in)} / ${formatBytes(p.out)}`}
              >
                {[p.in, p.out].map((v, k) => (
                  <div
                    key={k}
                    className="w-full max-w-3 rounded-t-[4px] transition-[height] duration-300"
                    style={{ height: v > 0 ? `max(2px, ${(v / max) * 100}%)` : 0, background: k === 0 ? IN : OUT }}
                  />
                ))}
              </div>
            ))}
          </div>
          <div className="mt-1.5 flex text-[11.5px] text-muted">
            {points.map((p, i) => (
              <div key={p.t} className="flex-1 truncate text-center">{i % every === 0 ? label(p.t) : ''}</div>
            ))}
          </div>
        </div>
      </div>
    </div>
  )
}

function Meter({ used, total }: { used: number; total: number }) {
  const pct = total > 0 ? Math.min(100, (used / total) * 100) : 0
  return (
    <div className="h-2 w-full overflow-hidden rounded-full bg-surface-2 ring-1 ring-border ring-inset">
      <div className={clsx('h-full rounded-full', pct > 95 ? 'bg-danger' : pct > 85 ? 'bg-warning' : 'bg-primary')} style={{ width: `${pct}%` }} />
    </div>
  )
}

export function Statistics() {
  const { t } = useTranslation()
  const [range, setRange] = useState<StatsRange>('24h')
  const [refresh, setRefresh] = useState(0)
  const q = useQuery({
    queryKey: ['stats', range, refresh],
    queryFn: () => insightsApi.stats(range, refresh > 0),
    refetchInterval: 15_000,
  })
  const s = q.data
  const points = useMemo(() => (s ? bucketize(s.traffic.series, range !== '24h') : []), [s, range])
  const protoMax = Math.max(1, ...(s?.traffic.byProtocol.map((p) => p.in + p.out) ?? [1]))
  return (
    <>
      <PageHeader
        title={t('stats.title')}
        description={t('stats.desc')}
        actions={<Button icon={<RefreshCw className="size-4" />} loading={q.isFetching} onClick={() => setRefresh((n) => n + 1)}>{t('stats.refresh')}</Button>}
      />
      <Tabs value={range} onChange={setRange} items={(['24h', '7d', '30d'] as StatsRange[]).map((k) => ({ key: k, label: t(`stats.ranges.${k}`) }))} />
      <ErrorNote error={q.error} />

      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-5">
        <Link to="/connections">
          <Tile label={t('stats.live')} icon={<Activity className="size-4" />} value={s?.live.connections ?? '…'} sub={s ? t('stats.liveUsers', { count: s.live.users }) : undefined} />
        </Link>
        <Tile label={t('stats.throughput')} icon={<Gauge className="size-4" />} value={s?.live.rate ? rate(s.live.rate.in + s.live.rate.out) : '…'} sub={s?.live.rate ? `↑ ${rate(s.live.rate.in)} · ↓ ${rate(s.live.rate.out)}` : undefined} />
        <Tile label={t('stats.uploaded')} icon={<ArrowUpFromLine className="size-4" />} value={s ? formatBytes(s.traffic.totalIn) : '…'} sub={s ? t('stats.files', { count: s.summary.uploads }) : undefined} />
        <Tile label={t('stats.downloaded')} icon={<ArrowDownToLine className="size-4" />} value={s ? formatBytes(s.traffic.totalOut) : '…'} sub={s ? t('stats.files', { count: s.summary.downloads }) : undefined} />
        <Link to="/activity">
          <Tile label={t('stats.failedLogins')} icon={<ShieldAlert className="size-4" />} tone={s && s.summary.failedLogins > 0 ? 'danger' : undefined} value={s?.summary.failedLogins ?? '…'} sub={s ? t('stats.changes', { count: s.summary.changes }) : undefined} />
        </Link>
      </div>

      <Card className="mt-6">
        <CardHeader title={t('stats.traffic')} description={t(`stats.trafficDesc.${range}`)} />
        {s && <TrafficChart points={points} daily={range !== '24h'} />}
      </Card>

      <div className="mt-6 grid gap-6 xl:grid-cols-2">
        <Card>
          <CardHeader title={t('stats.storage')} description={t('stats.storageDesc')} icon={<HardDrive className="size-4" />} />
          {s && s.storage.backends.length === 0 ? (
            <EmptyState icon={<HardDrive className="size-6" />} title={t('stats.noStorage')} />
          ) : (
            <ul className="divide-y divide-border">
              {s?.storage.backends.map((b) => (
                <li key={b.id} className="px-5 py-3.5">
                  <div className="mb-1.5 flex items-center gap-2">
                    <span className="font-medium">{b.name}</span>
                    <Badge>{t(`storage.types.${b.type}`)}</Badge>
                    <span className="ml-auto text-[12.5px] text-muted tabular-nums">
                      {!b.enabled ? t('stats.disabled') : b.error ? <span className="text-danger">{b.error}</span> : b.supported && b.total > 0 ? t('stats.freeOf', { free: formatBytes(b.free), total: formatBytes(b.total) }) : t('stats.unknownSize')}
                    </span>
                  </div>
                  {b.supported && b.total > 0 && <Meter used={b.total - b.free} total={b.total} />}
                </li>
              ))}
              {s && (
                <li className="flex items-center gap-2 px-5 py-3.5 text-[13px]">
                  <Database className="size-4 text-primary" />
                  {t('stats.database', { driver: s.storage.database.driver === 'postgres' ? 'PostgreSQL' : 'SQLite' })}
                  <span className="ml-auto text-muted tabular-nums">{formatBytes(s.storage.database.size)}</span>
                </li>
              )}
            </ul>
          )}
        </Card>

        <Card>
          <CardHeader title={t('stats.byProtocol')} description={t('stats.byProtocolDesc')} icon={<Activity className="size-4" />} />
          <ul className="divide-y divide-border">
            {s && s.traffic.byProtocol.length === 0 && <li className="px-5 py-6 text-center text-[13px] text-muted">{t('stats.noTraffic')}</li>}
            {s?.traffic.byProtocol.map((p) => (
              <li key={p.protocol} className="px-5 py-3">
                <div className="mb-1.5 flex items-center gap-2 text-[13px]">
                  <Badge>{p.protocol.toUpperCase()}</Badge>
                  {(s.live.byProtocol[p.protocol] ?? 0) > 0 && <Badge tone="primary">{t('stats.open', { count: s.live.byProtocol[p.protocol] })}</Badge>}
                  <span className="ml-auto text-muted tabular-nums">↑ {formatBytes(p.in)} · ↓ {formatBytes(p.out)}</span>
                </div>
                <div className="flex h-2 gap-[2px] overflow-hidden rounded-full">
                  <div className="rounded-l-full" style={{ width: `${(p.in / protoMax) * 100}%`, background: IN }} />
                  <div className="rounded-r-full" style={{ width: `${(p.out / protoMax) * 100}%`, background: OUT }} />
                </div>
              </li>
            ))}
          </ul>
        </Card>
      </div>

      <Card className="mt-6">
        <CardHeader title={t('stats.topUsers')} description={t('stats.topUsersDesc')} icon={<Users className="size-4" />} />
        {s && s.topUsers.length === 0 ? (
          <p className="px-5 py-6 text-center text-[13px] text-muted">{t('stats.noTraffic')}</p>
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>{t('activity.col.user')}</Th>
                <Th className="text-right">{t('stats.uploaded')}</Th>
                <Th className="text-right">{t('stats.downloaded')}</Th>
                <Th className="text-right">{t('stats.transfers')}</Th>
              </tr>
            </thead>
            <tbody>
              {s?.topUsers.map((u) => (
                <tr key={u.username}>
                  <Td className="font-medium">{u.username}</Td>
                  <Td className="text-right tabular-nums">{formatBytes(u.uploaded)}</Td>
                  <Td className="text-right tabular-nums">{formatBytes(u.downloaded)}</Td>
                  <Td className="text-right tabular-nums">{u.transfers}</Td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>
    </>
  )
}
