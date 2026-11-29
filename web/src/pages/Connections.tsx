import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity, Folder, Unplug } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Avatar, ConfirmButton, EmptyState, ErrorNote, formatBytes, Table, Td, Th } from '../components/form'
import { Badge, Card, Mono, PageHeader } from '../components/ui'
import { api } from '../lib/api'
import { relativeTime } from '../lib/format'

export function Connections() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const conns = useQuery({ queryKey: ['connections'], queryFn: api.connections, refetchInterval: 3000 })
  const kick = useMutation({ mutationFn: api.kick, onSuccess: () => qc.invalidateQueries({ queryKey: ['connections'] }) })
  return (
    <>
      <PageHeader title={t('connections.title')} description={t('connections.desc')} actions={<Badge tone="success"><span className="size-1.5 animate-pulse rounded-full bg-success" />{t('connections.live')}</Badge>} />
      <ErrorNote error={conns.error ?? kick.error} />
      <Card>
        {conns.data && conns.data.length === 0 ? (
          <EmptyState icon={<Activity className="size-6" />} title={t('connections.empty')} description={t('connections.emptyDesc')} />
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>{t('connections.col.user')}</Th>
                <Th>{t('connections.col.protocol')}</Th>
                <Th>{t('connections.col.folder')}</Th>
                <Th>{t('connections.col.traffic')}</Th>
                <Th>{t('connections.col.active')}</Th>
                <Th className="w-0" />
              </tr>
            </thead>
            <tbody>
              {conns.data?.map((c) => (
                <tr key={c.id}>
                  <Td>
                    <div className="flex items-center gap-3">
                      <Avatar name={c.displayName || c.username} />
                      <div className="min-w-0">
                        <div className="truncate font-medium">{c.displayName || c.username}</div>
                        <Mono className="block truncate text-muted">{c.remoteAddr}</Mono>
                      </div>
                    </div>
                  </Td>
                  <Td>
                    <Badge tone="primary">{c.protocol.toUpperCase()}</Badge>
                    {c.client && <div className="mt-1 max-w-48 truncate text-[12px] text-muted" title={c.client}>{c.client}</div>}
                  </Td>
                  <Td><span className="inline-flex items-center gap-1.5"><Folder className="size-3.5 text-primary" /><Mono>{c.path || '/'}</Mono></span></Td>
                  <Td className="text-[12.5px] whitespace-nowrap text-muted">↑ {formatBytes(c.bytesIn)} · ↓ {formatBytes(c.bytesOut)}</Td>
                  <Td className="text-[12.5px] whitespace-nowrap text-muted">{relativeTime(c.lastActive, i18n.language, t)}</Td>
                  <Td>
                    {c.protocol !== 'web' && (
                      <ConfirmButton icon={<Unplug className="size-4" />} onConfirm={() => kick.mutate(c.id)} confirmLabel={t('connections.kickConfirm')}>
                        {t('connections.kick')}
                      </ConfirmButton>
                    )}
                  </Td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>
    </>
  )
}
