import { useInfiniteQuery } from '@tanstack/react-query'
import { CircleCheck, CircleX, Download, FilterX, ScrollText, Search } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Checkbox, EmptyState, ErrorNote, formatBytes, Input, Select, Table, Td, Th } from '../components/form'
import { Badge, Button, Card, Mono, PageHeader } from '../components/ui'
import { insightsApi, type ActivityFilter } from '../lib/api'
import { formatDate } from '../lib/format'

const pageSize = 100

/** Action filters offered in the log; groups are comma-separated lists. */
export const actionFilters: { key: string; actions: string }[] = [
  { key: 'changes', actions: 'upload,delete,rename,mkdir,copy' },
  { key: 'upload', actions: 'upload' },
  { key: 'download', actions: 'download' },
  { key: 'delete', actions: 'delete' },
  { key: 'rename', actions: 'rename' },
  { key: 'login', actions: 'login' },
]

export const protocolNames = ['web', 'ftp', 'ftps', 'sftp', 'scp', 'webdav', 'link']

function useDebounced<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const id = setTimeout(() => setV(value), ms)
    return () => clearTimeout(id)
  }, [value, ms])
  return v
}

export function ActivityPage() {
  const { t, i18n } = useTranslation()
  const [filter, setFilter] = useState<ActivityFilter>({})
  const set = (patch: Partial<ActivityFilter>) => setFilter((f) => ({ ...f, ...patch }))
  const applied = useDebounced(filter)
  const active = Object.values(filter).some((v) => !!v)

  const q = useInfiniteQuery({
    queryKey: ['activity', applied],
    queryFn: ({ pageParam }) => insightsApi.activity(applied, pageSize, pageParam || undefined),
    initialPageParam: '',
    getNextPageParam: (last) => (last.length === pageSize ? last[last.length - 1].at : undefined),
    refetchInterval: 15_000,
  })
  const rows = q.data?.pages.flat() ?? []
  return (
    <>
      <PageHeader
        title={t('activity.title')}
        description={t('activity.desc')}
        actions={
          <div className="flex gap-2">
            <a href={insightsApi.exportUrl(applied, 'csv')} download>
              <Button icon={<Download className="size-4" />}>{t('activity.export.csv')}</Button>
            </a>
            <a href={insightsApi.exportUrl(applied, 'json')} download>
              <Button icon={<Download className="size-4" />}>{t('activity.export.json')}</Button>
            </a>
          </div>
        }
      />
      <ErrorNote error={q.error} />
      <Card className="mb-4 p-4">
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <div className="relative">
            <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
            <Input className="pl-9" placeholder={t('activity.filter.search')} value={filter.q ?? ''} onChange={(e) => set({ q: e.target.value })} aria-label={t('activity.filter.search')} />
          </div>
          <Select value={filter.action ?? ''} onChange={(e) => set({ action: e.target.value })} aria-label={t('activity.filter.action')}>
            <option value="">{t('activity.filter.allActions')}</option>
            {actionFilters.map((a) => (
              <option key={a.key} value={a.actions}>{t(`activity.filter.actions.${a.key}`)}</option>
            ))}
          </Select>
          <Select value={filter.protocol ?? ''} onChange={(e) => set({ protocol: e.target.value })} aria-label={t('activity.filter.protocol')}>
            <option value="">{t('activity.filter.allProtocols')}</option>
            {protocolNames.map((p) => (
              <option key={p} value={p}>{p.toUpperCase()}</option>
            ))}
          </Select>
          <Input placeholder={t('activity.filter.user')} value={filter.username ?? ''} onChange={(e) => set({ username: e.target.value })} aria-label={t('activity.filter.user')} />
          <div className="flex items-center gap-2 lg:col-span-2">
            <Input type="date" value={filter.from ?? ''} onChange={(e) => set({ from: e.target.value })} aria-label={t('activity.filter.from')} title={t('activity.filter.from')} />
            <span className="text-muted">–</span>
            <Input type="date" value={filter.to ?? ''} onChange={(e) => set({ to: e.target.value })} aria-label={t('activity.filter.to')} title={t('activity.filter.to')} />
          </div>
          <div className="flex items-center gap-3 lg:col-span-2">
            <Checkbox checked={!!filter.failed} onChange={(v) => set({ failed: v })} label={t('activity.filter.failed')} />
            {active && (
              <Button size="sm" variant="ghost" icon={<FilterX className="size-4" />} onClick={() => setFilter({})}>
                {t('activity.filter.clear')}
              </Button>
            )}
          </div>
        </div>
      </Card>
      <Card>
        {q.data && rows.length === 0 ? (
          <EmptyState icon={<ScrollText className="size-6" />} title={active ? t('activity.noMatch') : t('activity.empty')} />
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>{t('activity.col.time')}</Th>
                <Th>{t('activity.col.user')}</Th>
                <Th>{t('activity.col.action')}</Th>
                <Th>{t('activity.col.path')}</Th>
                <Th>{t('activity.col.source')}</Th>
              </tr>
            </thead>
            <tbody>
              {rows.map((e) => (
                <tr key={e.id}>
                  <Td className="text-[12.5px] whitespace-nowrap text-muted">{formatDate(e.at, i18n.language)}</Td>
                  <Td className="text-[13px]">{e.username || '—'}</Td>
                  <Td>
                    <span className="inline-flex items-center gap-1.5 text-[13px]">
                      {e.ok ? <CircleCheck className="size-3.5 text-success" /> : <CircleX className="size-3.5 text-danger" />}
                      {t(`activity.actions.${e.action}`, { defaultValue: e.action })}
                    </span>
                    {e.detail && <div className="max-w-64 truncate text-[12px] text-muted" title={e.detail}>{e.detail}</div>}
                  </Td>
                  <Td>
                    {e.path && <Mono className="block max-w-72 truncate">{e.path}{e.target ? ` → ${e.target}` : ''}</Mono>}
                    {e.bytes > 0 && <span className="text-[12px] text-muted">{formatBytes(e.bytes)}</span>}
                  </Td>
                  <Td>
                    <Badge>{e.protocol.toUpperCase() || 'WEB'}</Badge>
                    <Mono className="mt-0.5 block text-muted">{e.remoteAddr}</Mono>
                  </Td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
        {q.hasNextPage && (
          <div className="flex justify-center border-t border-border p-3">
            <Button size="sm" loading={q.isFetchingNextPage} onClick={() => q.fetchNextPage()}>{t('activity.more')}</Button>
          </div>
        )}
      </Card>
    </>
  )
}
