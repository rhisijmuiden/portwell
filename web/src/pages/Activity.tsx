import { useInfiniteQuery } from '@tanstack/react-query'
import { CircleCheck, CircleX, ScrollText } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { EmptyState, ErrorNote, formatBytes, Table, Td, Th } from '../components/form'
import { Badge, Button, Card, Mono, PageHeader } from '../components/ui'
import { api } from '../lib/api'
import { formatDate } from '../lib/format'

const pageSize = 100

export function ActivityPage() {
  const { t, i18n } = useTranslation()
  const q = useInfiniteQuery({
    queryKey: ['activity'],
    queryFn: ({ pageParam }) => api.activity(pageSize, pageParam || undefined),
    initialPageParam: '',
    getNextPageParam: (last) => (last.length === pageSize ? last[last.length - 1].at : undefined),
    refetchInterval: 15_000,
  })
  const rows = q.data?.pages.flat() ?? []
  return (
    <>
      <PageHeader title={t('activity.title')} description={t('activity.desc')} />
      <ErrorNote error={q.error} />
      <Card>
        {q.data && rows.length === 0 ? (
          <EmptyState icon={<ScrollText className="size-6" />} title={t('activity.empty')} />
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
                    {e.path && <Mono className="block max-w-72 truncate" >{e.path}{e.target ? ` → ${e.target}` : ''}</Mono>}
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
