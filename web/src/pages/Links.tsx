import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Folder, Inbox, Link2, Lock, Search, Trash2, Upload } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Avatar, ConfirmButton, CopyField, EmptyState, ErrorNote, Input, Table, Td, Th } from '../components/form'
import { SendLinkButton } from '../components/SendLinkModal'
import { Badge, Card, PageHeader } from '../components/ui'
import { kindIcon, kindOf, kindTone, parentOf } from '../files/kinds'
import { api, type ShareLink } from '../lib/api'
import { formatDate, relativeTime } from '../lib/format'

/** Sharing links: the user's own, or (admin) every link on the server. */
export function Links({ admin }: { admin?: boolean }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const links = useQuery({ queryKey: admin ? ['all-links'] : ['links', 'mine'], queryFn: () => (admin ? api.allLinks() : api.myLinks()) })
  const del = useMutation({
    mutationFn: (id: string) => (admin ? api.revokeLink(id) : api.deleteLink(id)),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['all-links'] })
      qc.invalidateQueries({ queryKey: ['links'] })
    },
  })
  const [q, setQ] = useState('')
  const [state, setState] = useState<'all' | 'active' | 'expired'>('all')
  const rows = (links.data ?? []).filter(
    (l) => (state === 'all' || (state === 'expired') === l.expired) && (!q || `${l.path} ${l.username}`.toLowerCase().includes(q.toLowerCase())),
  )
  const active = links.data?.filter((l) => !l.expired).length ?? 0
  return (
    <>
      <PageHeader
        title={admin ? t('links.adminTitle') : t('links.title')}
        description={admin ? t('links.adminDesc') : t('links.desc')}
        actions={links.data && <Badge tone="primary">{t('links.activeCount', { count: active })}</Badge>}
      />
      <ErrorNote error={links.error ?? del.error} />
      <Card>
        <div className="flex flex-wrap items-center gap-3 border-b border-border px-5 py-3">
          <div className="relative w-full sm:w-72">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted" />
            <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('links.search')} className="pl-8" />
          </div>
          <div className="inline-flex rounded-md border border-border p-0.5">
            {(['all', 'active', 'expired'] as const).map((s) => (
              <button key={s} onClick={() => setState(s)} className={`h-7 rounded-[5px] px-2.5 text-[12.5px] font-medium ${state === s ? 'bg-primary-soft text-primary-soft-fg' : 'text-muted hover:text-fg'}`}>
                {t(`links.filter.${s}`)}
              </button>
            ))}
          </div>
        </div>
        {links.data && rows.length === 0 ? (
          <EmptyState
            icon={<Link2 className="size-6" />}
            title={t('links.empty')}
            description={admin ? t('links.emptyAdmin') : t('links.emptyDesc')}
            action={!admin ? <Link to="/files" className="text-[13.5px] font-medium text-primary hover:underline">{t('links.toFiles')}</Link> : undefined}
          />
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>{t('links.col.item')}</Th>
                {admin && <Th>{t('links.col.owner')}</Th>}
                <Th>{t('links.col.link')}</Th>
                <Th>{t('links.col.expires')}</Th>
                <Th>{t('links.col.downloads')}</Th>
                <Th className="w-0" />
              </tr>
            </thead>
            <tbody>
              {rows.map((l) => <Row key={l.id} l={l} admin={admin} lang={i18n.language} onDelete={() => del.mutate(l.id)} />)}
            </tbody>
          </Table>
        )}
      </Card>
    </>
  )
}

function Row({ l, admin, lang, onDelete }: { l: ShareLink; admin?: boolean; lang: string; onDelete: () => void }) {
  const { t } = useTranslation()
  const k = kindOf({ name: l.name, isDir: l.isDir })
  const Icon = l.kind === 'request' ? Inbox : l.isDir ? Folder : kindIcon[k]
  return (
    <tr className={l.expired ? 'opacity-60' : undefined}>
      <Td>
        <div className="flex min-w-0 items-center gap-3">
          <span className={`grid size-8 shrink-0 place-items-center rounded-lg ${l.kind === 'request' ? 'bg-primary-soft text-primary-soft-fg' : kindTone[k]}`}><Icon className="size-4" /></span>
          <div className="min-w-0">
            {admin ? (
              <div className="max-w-64 truncate font-medium" title={l.path}>{l.name}</div>
            ) : (
              <Link to={`/files?path=${encodeURIComponent(parentOf(l.path))}`} className="block max-w-64 truncate font-medium hover:text-primary hover:underline" title={l.path}>{l.name}</Link>
            )}
            <div className="flex flex-wrap items-center gap-1 text-[12px] text-muted">
              <span className="max-w-56 truncate">{parentOf(l.path)}</span>
              {l.hasPassword && <Lock className="size-3" aria-label={t('share.protected')} />}
              {l.kind === 'request' ? <Badge tone="primary">{t('request.badge')}</Badge> : l.allowUpload && <Upload className="size-3" aria-label={t('share.fileDrop')} />}
            </div>
          </div>
        </div>
      </Td>
      {admin && (
        <Td>
          <div className="flex items-center gap-2"><Avatar name={l.username} /><span className="truncate">{l.username}</span></div>
        </Td>
      )}
      <Td>{l.url && !l.expired ? <div className="w-64 xl:w-80"><CopyField value={l.url} /></div> : <Badge tone="danger">{t('share.expired')}</Badge>}</Td>
      <Td className="whitespace-nowrap text-muted">{l.expiresAt ? formatDate(l.expiresAt, lang) : t('share.noExpiry')}</Td>
      <Td className="whitespace-nowrap text-muted">
        {l.kind === 'request'
          ? l.maxUploads ? t('request.uploadsOf', { n: l.uploads, max: l.maxUploads }) : t('request.uploads', { count: l.uploads })
          : l.maxDownloads ? t('share.downloadsOf', { n: l.downloads, max: l.maxDownloads }) : l.downloads}
        {l.lastUsedAt && <div className="text-[11.5px]">{relativeTime(l.lastUsedAt, lang, t)}</div>}
      </Td>
      <Td>
        <div className="flex items-center gap-1">
          {!admin && <SendLinkButton link={l} />}
          <ConfirmButton onConfirm={onDelete} icon={<Trash2 className="size-4" />} confirmLabel={t('share.revokeConfirm')}>{t('share.revoke')}</ConfirmButton>
        </div>
      </Td>
    </tr>
  )
}
