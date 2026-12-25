import { useTranslation } from 'react-i18next'
import { formatBytes, Table, Td, Th } from '../components/form'
import { formatDate } from '../lib/format'
import { perSide, type SyncRun } from '../lib/sync'
import { duration, RunBadge } from './parts'

export function RunTable({ runs, showJob, onPick }: { runs: SyncRun[]; showJob?: boolean; onPick: (r: SyncRun) => void }) {
  const { t, i18n } = useTranslation()
  return (
    <Table>
      <thead><tr>
        <Th>{t('sync.col.when')}</Th>
        {showJob && <Th>{t('sync.col.job')}</Th>}
        <Th>{t('sync.col.result')}</Th>
        <Th className="text-right">{t('sync.col.toA')}</Th>
        <Th className="text-right">{t('sync.col.toB')}</Th>
        <Th className="text-right">{t('sync.col.data')}</Th>
        <Th className="text-right">{t('sync.col.took')}</Th>
      </tr></thead>
      <tbody>
        {runs.map((r) => {
          const n = perSide(r.summary?.done).map((x) => x.copies + x.updates + x.deletes)
          return (
            <tr key={r.id} className="cursor-pointer hover:bg-surface-2/60" onClick={() => onPick(r)}>
              <Td><button type="button" className="text-left font-medium whitespace-nowrap hover:text-primary hover:underline">{formatDate(r.startedAt, i18n.language)}</button></Td>
              {showJob && <Td className="max-w-56 truncate">{r.jobName}</Td>}
              <Td className="max-w-72">
                <RunBadge run={r} />
                {r.error && r.status !== 'ok' && <span className="mt-1 line-clamp-1 text-[12.5px] text-muted" title={r.error}>{r.error}</span>}
              </Td>
              {n.map((x, i) => <Td key={i} className={`text-right tabular-nums ${x ? '' : 'text-muted'}`}>{x}</Td>)}
              <Td className="text-right whitespace-nowrap text-muted tabular-nums">{formatBytes(r.bytes)}</Td>
              <Td className="text-right whitespace-nowrap text-muted tabular-nums">{duration(r.startedAt, r.finishedAt)}</Td>
            </tr>
          )
        })}
      </tbody>
    </Table>
  )
}
