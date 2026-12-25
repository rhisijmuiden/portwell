import { useInfiniteQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { ArrowLeft, ArrowRight, Download, Search } from 'lucide-react'
import { useDeferredValue, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ErrorNote, formatBytes, Input, Modal, Select } from '../components/form'
import { Button } from '../components/ui'
import { formatDate } from '../lib/format'
import { itemActions, perSide, syncApi, type SyncRun } from '../lib/sync'
import { duration, RunBadge } from './parts'

const PAGE = 100

/** What a run did (or, for a preview, would do) on each side, with every file. */
export function RunReport({ run, labels }: { run: SyncRun; labels?: [string, string] }) {
  const { t } = useTranslation()
  const preview = run.kind === 'preview'
  const s = run.summary
  const planned = preview || run.status === 'blocked'
  const sides = perSide(planned ? s?.planned : s?.done)
  return (
    <div className="space-y-4">
      {run.error && <p className={clsx('rounded-md px-3 py-2 text-[13px]', run.status === 'cancelled' ? 'bg-surface-2 text-muted' : 'bg-danger-soft text-danger')}>{run.error}</p>}
      <div className="grid gap-3 sm:grid-cols-2">
        {sides.map((x, i) => (
          <div key={i} className="rounded-lg border border-border p-4">
            <div className="flex items-baseline justify-between gap-3">
              <h4 className="text-[13px] font-semibold">{t(planned ? 'sync.report.wouldOn' : 'sync.report.changedOn', { side: i ? 'B' : 'A' })}</h4>
              {s?.files && <span className="shrink-0 text-[12px] text-muted tabular-nums">{t('sync.report.hasFiles', { count: s.files[i] })}</span>}
            </div>
            {labels && <p className="truncate font-mono text-[12px] text-muted" title={labels[i]}>{labels[i]}</p>}
            <dl className="mt-3 grid grid-cols-3 gap-2 text-center">
              {([['new', x.copies], ['updated', x.updates], ['deleted', x.deletes]] as const).map(([k, n]) => (
                <div key={k} className="rounded-md bg-surface-2/70 py-2">
                  <dd className={clsx('text-lg font-semibold tabular-nums', n === 0 && 'text-muted', k === 'deleted' && n > 0 && 'text-danger')}>{n}</dd>
                  <dt className="text-[12px] text-muted">{t(`sync.report.${k}`)}</dt>
                </div>
              ))}
            </dl>
            <p className="mt-2 text-[12.5px] text-muted tabular-nums">{t(planned ? 'sync.report.toReceive' : 'sync.report.received', { size: formatBytes(x.bytes) })}</p>
          </div>
        ))}
      </div>
      {!!(s?.failed || s?.skipped || s?.planned?.conflicts) && (
        <p className="text-[13px] text-muted">
          {[s.failed && t('sync.report.failed', { count: s.failed }), s.skipped && t('sync.report.skipped', { count: s.skipped }), s.planned?.conflicts && t('sync.report.conflicts', { count: s.planned.conflicts })].filter(Boolean).join(' · ')}
        </p>
      )}
      <ItemList run={run} preview={planned} />
    </div>
  )
}

function ItemList({ run, preview }: { run: SyncRun; preview: boolean }) {
  const { t, i18n } = useTranslation()
  const [action, setAction] = useState('')
  const [q, setQ] = useState('')
  const query = useDeferredValue(q)
  const items = useInfiniteQuery({
    queryKey: ['sync-items', run.id, action, query],
    queryFn: ({ pageParam }) => syncApi.items(run.id, { action, q: query, after: pageParam, limit: PAGE }),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.length === PAGE ? last[last.length - 1].seq : undefined),
    refetchInterval: run.status === 'running' ? 3000 : false,
  })
  const list = items.data?.pages.flat() ?? []
  return (
    <div>
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <div className="relative min-w-44 flex-1">
          <Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted" aria-hidden />
          <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('sync.report.search')} aria-label={t('sync.report.search')} className="pl-9" />
        </div>
        <div className="w-44">
          <Select value={action} onChange={(e) => setAction(e.target.value)} aria-label={t('sync.report.filter')}>
            <option value="">{t('sync.report.all')}</option>
            {itemActions.map((a) => <option key={a} value={a}>{t(`sync.action.${a}`)}</option>)}
          </Select>
        </div>
        <a href={syncApi.exportUrl(run.id)} download className="inline-flex h-9 items-center gap-2 rounded-md border border-border bg-surface px-3 text-[13px] font-medium shadow-sm hover:border-border-strong hover:bg-surface-2"><Download className="size-4" />CSV</a>
      </div>
      <ErrorNote error={items.error} />
      <div className="overflow-hidden rounded-md border border-border">
        {items.isLoading && <p className="px-4 py-6 text-center text-[13px] text-muted">{t('common.loading')}</p>}
        {items.data && list.length === 0 && <p className="px-4 py-6 text-center text-[13px] text-muted">{t(action || query ? 'sync.report.noMatch' : preview ? 'sync.report.nothingToDo' : 'sync.report.nothing')}</p>}
        <ul className="max-h-96 divide-y divide-border overflow-y-auto">
          {list.map((i) => (
            <li key={i.seq} className="flex items-start gap-3 px-3 py-2 text-[13px]">
              <span className={clsx('mt-0.5 inline-flex w-9 shrink-0 items-center gap-0.5 text-[12px] font-semibold', i.ok ? 'text-primary' : 'text-danger')} title={t('sync.side', { side: i.side.toUpperCase() })}>
                {i.side === 'a' ? <><ArrowLeft className="size-3" aria-hidden />A</> : <><ArrowRight className="size-3" aria-hidden />B</>}
              </span>
              <span className="min-w-0 flex-1">
                <span className="block font-mono text-[12.5px] break-all">{i.path}</span>
                <span className={clsx('block text-[12px]', i.ok ? 'text-muted' : 'text-danger')}>
                  {t(`sync.action.${i.action}`, { defaultValue: i.action })}
                  {i.reason && ` · ${t(`sync.reason.${i.reason}`, { defaultValue: i.reason })}`}
                  {i.detail && ` · ${i.detail}`}
                </span>
              </span>
              <span className="shrink-0 text-right text-[12px] text-muted tabular-nums">
                {i.size > 0 && <span className="block">{formatBytes(i.size)}</span>}
                {!preview && <time dateTime={i.at}>{new Date(i.at).toLocaleTimeString(i18n.language)}</time>}
              </span>
            </li>
          ))}
        </ul>
        {items.hasNextPage && <div className="border-t border-border p-2 text-center"><Button size="sm" variant="ghost" loading={items.isFetchingNextPage} onClick={() => items.fetchNextPage()}>{t('sync.report.more')}</Button></div>}
      </div>
    </div>
  )
}

export function RunModal({ run, labels, onClose }: { run: SyncRun; labels?: [string, string]; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  return (
    <Modal open wide onClose={onClose}
      title={<span className="flex flex-wrap items-center gap-2.5">{run.kind === 'preview' ? t('sync.previewTitle') : run.jobName}<RunBadge run={run} /></span>}
      description={`${formatDate(run.startedAt, i18n.language)} · ${duration(run.startedAt, run.finishedAt)} · ${t(`sync.origin.${run.origin}`, { defaultValue: run.origin })}${run.username ? ` · ${run.username}` : ''}`}
    >
      <RunReport run={run} labels={labels} />
    </Modal>
  )
}
