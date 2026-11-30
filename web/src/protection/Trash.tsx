import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { Bug, Folder, RotateCcw, Search, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Avatar, ConfirmButton, EmptyState, ErrorNote, formatBytes, Input, Table, Td, Th } from '../components/form'
import { Badge, Button, Card, PageHeader } from '../components/ui'
import { kindIcon, kindOf, kindTone, parentOf } from '../files/kinds'
import { formatDate, relativeTime } from '../lib/format'
import { protectionApi, type BinItem } from '../lib/protection'
import { QuotaMeter } from './components'

/** The user's recycle bin: deleted items in the folders they can write to. */
export function Trash() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['my-bin'], queryFn: protectionApi.myBin })
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['my-bin'] })
    qc.invalidateQueries({ queryKey: ['files'] })
    qc.invalidateQueries({ queryKey: ['my-quota'] })
  }
  const restore = useMutation({ mutationFn: protectionApi.restore, onSuccess: refresh })
  const purge = useMutation({ mutationFn: protectionApi.purge, onSuccess: refresh })
  return (
    <>
      <PageHeader
        title={t('trash.title')}
        description={q.data ? (q.data.enabled ? t('trash.desc', { count: q.data.days }) : t('trash.off')) : undefined}
        actions={<QuotaMeter compact />}
      />
      <ErrorNote error={q.error ?? restore.error ?? purge.error} />
      {restore.data && restore.data.restored.length > 0 && (
        <div className="pw-animate-in mb-4 flex flex-wrap items-center gap-2 rounded-md bg-success-soft px-3 py-2 text-[13px] text-success">
          <RotateCcw className="size-4" />
          {t('trash.restoredTo', { count: restore.data.restored.length })}
          {restore.data.restored.slice(0, 3).map((p) => (
            <Link key={p} to={`/files?path=${encodeURIComponent(parentOf(p))}`} className="font-medium underline-offset-2 hover:underline">{p}</Link>
          ))}
        </div>
      )}
      <BinTable
        items={q.data?.items}
        loading={q.isLoading}
        busy={restore.isPending || purge.isPending}
        onRestore={(ids) => restore.mutate(ids)}
        onPurge={(ids) => purge.mutate(ids)}
        emptyTitle={t('trash.empty')}
        emptyDesc={t('trash.emptyDesc')}
      />
    </>
  )
}

/** Table of recycle bin or quarantine entries with bulk restore and delete. */
export function BinTable({
  items, loading, busy, onRestore, onPurge, emptyTitle, emptyDesc, admin, quarantine,
}: {
  items?: BinItem[]
  loading?: boolean
  busy?: boolean
  onRestore: (ids: string[]) => void
  onPurge: (ids: string[]) => void
  emptyTitle: string
  emptyDesc: string
  admin?: boolean
  quarantine?: boolean
}) {
  const { t, i18n } = useTranslation()
  const [query, setQuery] = useState('')
  const [sel, setSel] = useState<Set<string>>(new Set())
  const rows = useMemo(
    () => (items ?? []).filter((i) => !query || `${i.viewPath ?? i.path} ${i.username} ${i.detail ?? ''} ${i.backendName ?? ''}`.toLowerCase().includes(query.toLowerCase())),
    [items, query],
  )
  const selected = rows.filter((r) => sel.has(r.id))
  const canPurgeSel = selected.length > 0 && selected.every((r) => r.canDelete)
  const toggle = (id: string) => setSel((s) => {
    const n = new Set(s)
    if (n.has(id)) n.delete(id)
    else n.add(id)
    return n
  })
  const run = (fn: (ids: string[]) => void, ids: string[]) => {
    fn(ids)
    setSel(new Set())
  }
  const restoreLabel = quarantine ? t('quarantine.release') : t('trash.restore')
  return (
    <Card>
      <div className="flex flex-wrap items-center gap-3 border-b border-border px-5 py-3">
        <div className="relative w-full sm:w-72">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted" />
          <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t('trash.search')} className="pl-8" />
        </div>
        {selected.length > 0 && (
          <div className="pw-animate-in ml-auto flex items-center gap-2">
            <span className="text-[13px] font-semibold">{t('files.selected', { count: selected.length })}</span>
            <Button size="sm" icon={<RotateCcw className="size-4" />} disabled={busy} onClick={() => run(onRestore, selected.map((r) => r.id))}>{restoreLabel}</Button>
            {canPurgeSel && (
              <ConfirmButton icon={<Trash2 className="size-4" />} loading={busy} confirmLabel={t('trash.purgeConfirm')} onConfirm={() => run(onPurge, selected.map((r) => r.id))}>
                {t('trash.purge')}
              </ConfirmButton>
            )}
          </div>
        )}
      </div>
      {!loading && rows.length === 0 ? (
        <EmptyState icon={quarantine ? <Bug className="size-6" /> : <Trash2 className="size-6" />} title={emptyTitle} description={emptyDesc} />
      ) : (
        <Table>
          <thead>
            <tr>
              <Th className="w-0 pr-0">
                <input
                  type="checkbox"
                  aria-label={t('files.selectAll')}
                  className="size-4 accent-[var(--pw-primary)]"
                  checked={rows.length > 0 && selected.length === rows.length}
                  onChange={(e) => setSel(new Set(e.target.checked ? rows.map((r) => r.id) : []))}
                />
              </Th>
              <Th>{t('trash.col.item')}</Th>
              {quarantine && <Th>{t('quarantine.signature')}</Th>}
              <Th>{quarantine ? t('quarantine.uploadedBy') : t('trash.col.deletedBy')}</Th>
              <Th>{quarantine ? t('quarantine.when') : t('trash.col.deleted')}</Th>
              <Th className="text-right">{t('files.col.size')}</Th>
              <Th className="w-0" />
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => {
              const shown = r.viewPath ?? r.path
              const k = r.isDir ? 'folder' : kindOf({ name: r.name, isDir: false })
              const Icon = r.isDir ? Folder : kindIcon[k]
              return (
                <tr key={r.id} className={clsx(sel.has(r.id) && 'bg-primary-soft/40')}>
                  <Td className="pr-0"><input type="checkbox" aria-label={t('files.select', { name: r.name })} className="size-4 accent-[var(--pw-primary)]" checked={sel.has(r.id)} onChange={() => toggle(r.id)} /></Td>
                  <Td>
                    <div className="flex min-w-0 items-center gap-3">
                      <span className={clsx('grid size-8 shrink-0 place-items-center rounded-lg', quarantine ? 'bg-danger-soft text-danger' : kindTone[k])}>
                        {quarantine ? <Bug className="size-4" /> : <Icon className="size-4" />}
                      </span>
                      <div className="min-w-0">
                        <div className="max-w-72 truncate font-medium" title={shown}>{r.name}</div>
                        <div className="max-w-72 truncate text-[12px] text-muted" title={shown}>
                          {admin && r.backendName && <span className="font-medium">{r.backendName}: </span>}
                          {parentOf(shown)}
                        </div>
                      </div>
                    </div>
                  </Td>
                  {quarantine && <Td><Badge tone="danger">{r.detail}</Badge></Td>}
                  <Td>
                    <div className="flex items-center gap-2"><Avatar name={r.username || '?'} /><span className="truncate">{r.username || '—'}</span></div>
                  </Td>
                  <Td className="whitespace-nowrap">
                    <div title={formatDate(r.deletedAt, i18n.language)}>{relativeTime(r.deletedAt, i18n.language, t)}</div>
                    <div className="text-[11.5px] text-muted">{t('trash.until', { date: formatDate(r.expiresAt, i18n.language) })}</div>
                  </Td>
                  <Td className="text-right whitespace-nowrap text-muted tabular-nums">{formatBytes(r.size)}</Td>
                  <Td>
                    <div className="flex items-center justify-end gap-1">
                      <Button size="sm" variant="ghost" icon={<RotateCcw className="size-4" />} disabled={busy} onClick={() => onRestore([r.id])}>{restoreLabel}</Button>
                      {r.canDelete && (
                        <ConfirmButton icon={<Trash2 className="size-4" />} confirmLabel={t('trash.purgeConfirm')} onConfirm={() => onPurge([r.id])}>
                          <span className="sr-only">{t('trash.purge')}</span>
                        </ConfirmButton>
                      )}
                    </div>
                  </Td>
                </tr>
              )
            })}
          </tbody>
        </Table>
      )}
    </Card>
  )
}
