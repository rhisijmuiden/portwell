import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { FolderTree, Gauge, Pencil, RefreshCw, Search, Users, UsersRound } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { EmptyState, ErrorNote, Field, formatBytes, Input, Modal, Table, Td, Th } from '../components/form'
import { Badge, Button, Card, PageHeader, Tabs } from '../components/ui'
import { relativeTime } from '../lib/format'
import { fromGB, protectionApi, toGB, type QuotaScope, type UsageRow } from '../lib/protection'
import { UsageBar } from './components'

type Tab = 'users' | 'groups' | 'shares'
const scopeOf: Record<Tab, QuotaScope> = { users: 'user', groups: 'group', shares: 'share' }

/** Storage quotas for users, groups and shares, with the measured usage. */
export function Quotas() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['quotas'], queryFn: protectionApi.quotas, refetchInterval: 30_000 })
  const [tab, setTab] = useState<Tab>('users')
  const [query, setQuery] = useState('')
  const [edit, setEdit] = useState<{ tab: Tab; row: UsageRow } | null>(null)
  const recount = useMutation({
    mutationFn: protectionApi.recount,
    onSuccess: () => setTimeout(() => qc.invalidateQueries({ queryKey: ['quotas'] }), 1500),
  })
  const warn = q.data?.warnPercent ?? 90
  const o = q.data?.overview
  const rows = useMemo(
    () => (o?.[tab] ?? []).filter((r) => !query || `${r.name} ${r.detail ?? ''}`.toLowerCase().includes(query.toLowerCase())),
    [o, tab, query],
  )
  const limited = (list?: UsageRow[]) => list?.filter((r) => r.limitBytes > 0).length ?? 0
  const near = (o?.users ?? []).concat(o?.shares ?? []).filter((r) => r.limitBytes > 0 && r.usedBytes / r.limitBytes >= warn / 100).length

  return (
    <>
      <PageHeader
        title={t('quotas.title')}
        description={t('quotas.desc')}
        actions={<Button icon={<RefreshCw className={clsx('size-4', recount.isPending && 'animate-spin')} />} loading={recount.isPending} onClick={() => recount.mutate()}>{t('quotas.recount')}</Button>}
      />
      <ErrorNote error={q.error ?? recount.error} />
      <div className="mb-6 grid gap-4 sm:grid-cols-3">
        <Stat icon={<Users className="size-4" />} label={t('quotas.stat.users')} value={limited(o?.users)} />
        <Stat icon={<FolderTree className="size-4" />} label={t('quotas.stat.shares')} value={limited(o?.shares)} />
        <Stat icon={<Gauge className="size-4" />} label={t('quotas.stat.near', { pct: warn })} value={near} tone={near > 0 ? 'warning' : undefined} />
      </div>
      <Tabs
        value={tab}
        onChange={setTab}
        items={[
          { key: 'users', label: t('quotas.tabs.users'), icon: <Users className="size-4" /> },
          { key: 'groups', label: t('quotas.tabs.groups'), icon: <UsersRound className="size-4" /> },
          { key: 'shares', label: t('quotas.tabs.shares'), icon: <FolderTree className="size-4" /> },
        ]}
      />
      <Card>
        <div className="flex flex-wrap items-center gap-3 border-b border-border px-5 py-3">
          <div className="relative w-full sm:w-72">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted" />
            <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t('quotas.search')} className="pl-8" />
          </div>
          <p className="text-[12.5px] text-muted">{t(`quotas.help.${tab}`)}</p>
        </div>
        {o && rows.length === 0 ? (
          <EmptyState icon={<Gauge className="size-6" />} title={t('quotas.empty')} />
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>{t(`quotas.col.${tab}`)}</Th>
                <Th>{t('quotas.col.limit')}</Th>
                {tab !== 'groups' && <Th className="w-[38%]">{t('quotas.col.usage')}</Th>}
                <Th className="w-0" />
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => {
                const pct = r.limitBytes > 0 ? Math.round((r.usedBytes / r.limitBytes) * 100) : 0
                return (
                  <tr key={r.id}>
                    <Td>
                      <div className="font-medium">{r.name}</div>
                      {r.detail && <div className={clsx('max-w-72 truncate text-[12px] text-muted', tab === 'shares' && 'font-mono')}>{r.detail}</div>}
                    </Td>
                    <Td className="whitespace-nowrap">
                      {r.limitBytes > 0 ? <span className="font-medium tabular-nums">{formatBytes(r.limitBytes)}</span> : <span className="text-muted">{t('quotas.unlimited')}</span>}
                      <div className="mt-0.5">
                        {r.source === 'user' && <Badge tone="primary">{t('quotas.own')}</Badge>}
                        {r.source?.startsWith('group:') && <Badge>{t('quotas.fromGroup', { name: r.source.slice(6) })}</Badge>}
                        {r.ownLimit === 0 && tab === 'users' && <Badge tone="info">{t('quotas.override')}</Badge>}
                      </div>
                    </Td>
                    {tab !== 'groups' && (
                      <Td>
                        {r.limitBytes > 0 || r.counted ? (
                          <>
                            <div className="mb-1.5 flex items-baseline justify-between gap-2 text-[12.5px]">
                              <span className="tabular-nums">
                                {r.counted ? formatBytes(r.usedBytes) : t('quotas.notCounted')}
                                {r.limitBytes > 0 && r.counted && <span className="text-muted"> · {pct}%</span>}
                              </span>
                              {r.scannedAt && <span className="text-[11.5px] text-muted">{t('quotas.counted', { when: relativeTime(r.scannedAt, i18n.language, t) })}</span>}
                            </div>
                            {r.limitBytes > 0 && <UsageBar used={r.usedBytes} limit={r.limitBytes} warn={warn} />}
                          </>
                        ) : (
                          <span className="text-[12.5px] text-muted">—</span>
                        )}
                      </Td>
                    )}
                    <Td>
                      <Button size="sm" variant="ghost" icon={<Pencil className="size-4" />} onClick={() => setEdit({ tab, row: r })}>{t('common.edit')}</Button>
                    </Td>
                  </tr>
                )
              })}
            </tbody>
          </Table>
        )}
      </Card>
      <QuotaDialog edit={edit} onClose={() => setEdit(null)} />
    </>
  )
}

function Stat({ icon, label, value, tone }: { icon: React.ReactNode; label: string; value: number; tone?: 'warning' }) {
  return (
    <Card className="flex items-center gap-3 p-4">
      <div className={clsx('grid size-9 place-items-center rounded-md', tone === 'warning' ? 'bg-warning-soft text-warning' : 'bg-primary-soft text-primary-soft-fg')}>{icon}</div>
      <div>
        <div className="text-xl font-semibold tabular-nums">{value}</div>
        <div className="text-[12.5px] text-muted">{label}</div>
      </div>
    </Card>
  )
}

function QuotaDialog({ edit, onClose }: { edit: { tab: Tab; row: UsageRow } | null; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [mode, setMode] = useState<'inherit' | 'limit' | 'unlimited'>('inherit')
  const [gb, setGb] = useState('10')
  useEffect(() => {
    if (!edit) return
    const own = edit.row.ownLimit
    setMode(own === undefined ? 'inherit' : own === 0 ? 'unlimited' : 'limit')
    setGb(own ? String(toGB(own)) : '10')
  }, [edit])
  const save = useMutation({
    mutationFn: () => {
      const scope = scopeOf[edit!.tab]
      const limit = mode === 'inherit' ? null : mode === 'unlimited' ? 0 : fromGB(Number(gb))
      return protectionApi.setQuota(scope, edit!.row.id, limit)
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['quotas'] })
      onClose()
    },
  })
  if (!edit) return <Modal open={false} onClose={onClose} title="">{null}</Modal>
  const isUser = edit.tab === 'users'
  const invalid = mode === 'limit' && !(Number(gb) > 0)
  const options: { key: typeof mode; label: string; desc: string }[] = [
    { key: 'inherit', label: isUser ? t('quotas.mode.inherit') : t('quotas.mode.none'), desc: isUser ? t('quotas.mode.inheritDesc') : t(`quotas.mode.noneDesc.${edit.tab}`) },
    { key: 'limit', label: t('quotas.mode.limit'), desc: t(`quotas.mode.limitDesc.${edit.tab}`) },
  ]
  if (isUser) options.push({ key: 'unlimited', label: t('quotas.mode.unlimited'), desc: t('quotas.mode.unlimitedDesc') })
  return (
    <Modal
      open
      onClose={onClose}
      title={t('quotas.editTitle', { name: edit.row.name })}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant="primary" loading={save.isPending} disabled={invalid} onClick={() => save.mutate()}>{t('common.save')}</Button>
        </>
      }
    >
      <div className="space-y-2" role="radiogroup">
        {options.map((o) => (
          <label key={o.key} className={clsx('flex cursor-pointer gap-3 rounded-lg border p-3 transition-colors', mode === o.key ? 'border-primary bg-primary-soft/40' : 'border-border hover:bg-surface-2')}>
            <input type="radio" name="quota-mode" className="mt-0.5 size-4 accent-[var(--pw-primary)]" checked={mode === o.key} onChange={() => setMode(o.key)} />
            <span>
              <span className="block text-[13.5px] font-medium">{o.label}</span>
              <span className="block text-[12.5px] text-muted">{o.desc}</span>
            </span>
          </label>
        ))}
      </div>
      {mode === 'limit' && (
        <Field label={t('quotas.sizeGb')} className="mt-4">
          <div className="flex items-center gap-2">
            <Input type="number" min={0.1} step={0.5} value={gb} onChange={(e) => setGb(e.target.value)} className="w-36" data-autofocus />
            <span className="text-[13px] text-muted">GB</span>
            <div className="ml-2 flex flex-wrap gap-1">
              {[1, 5, 10, 50, 100].map((n) => (
                <button key={n} type="button" onClick={() => setGb(String(n))} className={clsx('rounded-md border px-2 py-1 text-[12px] font-medium', Number(gb) === n ? 'border-primary bg-primary-soft text-primary-soft-fg' : 'border-border text-muted hover:text-fg')}>
                  {n} GB
                </button>
              ))}
            </div>
          </div>
        </Field>
      )}
      <ErrorNote error={save.error} />
    </Modal>
  )
}
