import { useMutation, useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { CheckCircle2, CornerLeftUp, Folder, FolderTree, Globe, HardDrive, PlugZap } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Mono } from '../components/ui'
import { Field, Input, Select, Textarea, Toggle } from '../components/form'
import { api } from '../lib/api'
import { hostKeyOf, syncApi, type RemoteType, type SideKey, type SyncEndpoint, type SyncOptions, type SyncRemote } from '../lib/sync'
import { FolderBrowser } from '../pages/Shares'

const icons = { storage: HardDrive, share: FolderTree, remote: Globe }
const emptyRemote = (type: RemoteType): SyncRemote => ({ type, config: { host: '', port: type === 'ftp' ? 21 : 22, username: '', password: '', ...(type === 'ftp' ? { tls: 'explicit' } : {}) } })

/** Chooses one side of a sync job: connected storage, a folder of your own or a server you enter. */
export function FolderPicker({ side, value: e, onChange, options, jobId }: { side: SideKey; value: SyncEndpoint; onChange: (e: SyncEndpoint) => void; options: SyncOptions; jobId?: string }) {
  const { t } = useTranslation()
  const kinds = [...new Set<SyncEndpoint['kind']>([options.admin ? 'storage' : 'share', ...(options.remotes ? ['remote' as const] : []), e.kind])]
  const pick = (kind: SyncEndpoint['kind']) => {
    if (kind !== e.kind) onChange({ kind, path: kind === 'share' ? '' : '/', backendId: kind === 'storage' ? '' : undefined, remote: kind === 'remote' ? emptyRemote('ftp') : undefined })
  }
  return (
    <section className="min-w-0 rounded-lg border border-border p-4">
      <h3 className="flex items-center gap-2.5 text-[14px] font-semibold">
        <span className="grid size-6 place-items-center rounded-md bg-primary text-[12px] font-bold text-primary-fg">{side.toUpperCase()}</span>{t(`sync.where.${side}`)}
      </h3>
      {kinds.length > 1 && (
        <div className="mt-3 flex gap-1 rounded-md bg-surface-2 p-1" role="radiogroup" aria-label={t('sync.where.kind')}>
          {kinds.map((k) => {
            const Icon = icons[k]
            return <button key={k} type="button" role="radio" aria-checked={e.kind === k} onClick={() => pick(k)} className={clsx('flex h-8 min-w-0 flex-1 items-center justify-center gap-1.5 rounded px-2 text-[12.5px] font-medium', e.kind === k ? 'bg-surface text-fg shadow-sm' : 'text-muted hover:text-fg')}><Icon className="size-4 shrink-0" aria-hidden /><span className="truncate">{t(`sync.kind.${k}`)}</span></button>
          })}
        </div>
      )}
      <div className="mt-4 space-y-4">
        {e.kind === 'storage' && <StorageSide e={e} onChange={onChange} />}
        {e.kind === 'share' && <ShareBrowser path={e.path} onChange={(path) => onChange({ ...e, path })} />}
        {e.kind === 'remote' && e.remote && <RemoteSide side={side} e={e} remote={e.remote} onChange={onChange} options={options} jobId={jobId} />}
      </div>
    </section>
  )
}

function StorageSide({ e, onChange }: { e: SyncEndpoint; onChange: (e: SyncEndpoint) => void }) {
  const { t } = useTranslation()
  const backends = useQuery({ queryKey: ['backends'], queryFn: api.backends })
  const [browsing, setBrowsing] = useState(!e.backendId)
  return (
    <>
      <Field label={t('sync.where.storage')} hint={backends.data?.length === 0 ? t('sync.where.noStorage') : undefined}>
        <Select value={e.backendId ?? ''} onChange={(x) => { onChange({ ...e, backendId: x.target.value, path: '/' }); setBrowsing(true) }}>
          <option value="" disabled>{t('sync.where.chooseStorage')}</option>
          {backends.data?.map((b) => <option key={b.id} value={b.id} disabled={!b.enabled}>{b.name} ({t(`storage.types.${b.type}`)})</option>)}
        </Select>
      </Field>
      {e.backendId && (browsing
        ? <FolderBrowser key={e.backendId} backendId={e.backendId} start={e.path} onPick={(path) => { onChange({ ...e, path }); setBrowsing(false) }} />
        : <Chosen path={e.path} onChange={() => setBrowsing(true)} />)}
    </>
  )
}

function Chosen({ path, onChange }: { path: string; onChange: () => void }) {
  const { t } = useTranslation()
  return (
    <div className="flex items-center gap-2 rounded-md border border-border bg-primary-soft/50 px-3 py-2">
      <CheckCircle2 className="size-4 shrink-0 text-primary" aria-hidden /><Mono className="min-w-0 flex-1 truncate">{path}</Mono>
      <Button size="sm" variant="ghost" onClick={onChange}>{t('sync.where.change')}</Button>
    </div>
  )
}

function List({ path, names, loading, error, onOpen, onUp, onPick, canPick = true }: { path: string; names?: string[]; loading: boolean; error: unknown; onOpen: (n: string) => void; onUp: () => void; onPick: () => void; canPick?: boolean }) {
  const { t } = useTranslation()
  return (
    <div className="overflow-hidden rounded-md border border-border">
      <div className="flex items-center gap-2 border-b border-border bg-surface-2 px-3 py-2">
        <button type="button" className="rounded p-1 text-muted hover:bg-surface hover:text-fg disabled:opacity-40" disabled={path === '/'} onClick={onUp} aria-label={t('shares.up')}><CornerLeftUp className="size-4" /></button>
        <Mono className="min-w-0 flex-1 truncate">{path}</Mono>
        <Button size="sm" variant="primary" disabled={!canPick || loading || !!error} onClick={onPick}>{t('shares.useFolder')}</Button>
      </div>
      <div className="max-h-56 overflow-y-auto">
        {loading && <p className="px-3 py-3 text-[13px] text-muted">{t('common.loading')}</p>}
        {!!error && <p className="px-3 py-3 text-[13px] text-danger">{(error as Error).message}</p>}
        {!loading && !error && names?.length === 0 && <p className="px-3 py-3 text-[13px] text-muted">{t('shares.noFolders')}</p>}
        {!loading && !error && names?.map((n) => <button key={n} type="button" onClick={() => onOpen(n)} className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-[13px] hover:bg-surface-2"><Folder className="size-4 shrink-0 text-primary" aria-hidden /><span className="truncate">{n}</span></button>)}
      </div>
    </div>
  )
}

const join = (a: string, b: string) => (a === '/' ? '/' + b : `${a}/${b}`)
const up = (p: string) => p.slice(0, p.lastIndexOf('/')) || '/'

/** Folders the signed-in user has rights on. */
function ShareBrowser({ path, onChange }: { path: string; onChange: (p: string) => void }) {
  const [at, setAt] = useState(path || '/')
  const [browsing, setBrowsing] = useState(!path)
  const q = useQuery({ queryKey: ['files', at], queryFn: () => api.files(at), retry: false, enabled: browsing })
  if (!browsing) return <Chosen path={path} onChange={() => setBrowsing(true)} />
  return <List path={at} names={q.data?.entries.filter((x) => x.isDir).map((x) => x.name)} loading={q.isLoading} error={q.error} canPick={at !== '/'}
    onOpen={(n) => setAt(join(at, n))} onUp={() => setAt(up(at))} onPick={() => { onChange(at); setBrowsing(false) }} />
}

function RemoteSide({ side, e, remote, onChange, options, jobId }: { side: SideKey; e: SyncEndpoint; remote: SyncRemote; onChange: (e: SyncEndpoint) => void; options: SyncOptions; jobId?: string }) {
  const { t } = useTranslation()
  const c = remote.config
  const [at, setAt] = useState(e.path || '/')
  const list = useMutation({ mutationFn: ({ path, hostKey }: { path: string; hostKey?: string }) => syncApi.browse({ jobId, side, remote: hostKey ? { ...remote, config: { ...c, hostKey } } : remote, path }), onMutate: ({ path }) => setAt(path) })
  const trust = hostKeyOf(list.error)
  const set = (p: Partial<typeof c>) => { list.reset(); onChange({ ...e, remote: { ...remote, config: { ...c, ...p } } }) }
  return (
    <>
      {options.remoteTypes.length > 1 && <Field label={t('sync.remote.type')}><Select value={remote.type} onChange={(x) => { list.reset(); onChange({ ...e, remote: { ...emptyRemote(x.target.value as RemoteType), config: { ...emptyRemote(x.target.value as RemoteType).config, host: c.host, username: c.username } } }) }}>{options.remoteTypes.map((x) => <option key={x} value={x}>{t(`sync.remote.${x}`)}</option>)}</Select></Field>}
      <div className="grid grid-cols-[1fr_84px] gap-3">
        <Field label={t('storage.field.host')}><Input value={c.host ?? ''} onChange={(x) => set({ host: x.target.value, hostKey: undefined })} placeholder="ftp.example.com" autoComplete="off" spellCheck={false} /></Field>
        <Field label={t('storage.field.port')}><Input inputMode="numeric" value={c.port || ''} onChange={(x) => set({ port: Number(x.target.value) || 0, hostKey: undefined })} /></Field>
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t('storage.field.username')}><Input value={c.username ?? ''} onChange={(x) => set({ username: x.target.value })} autoComplete="off" /></Field>
        <Field label={t('storage.field.password')} hint={c.password === '********' ? t('mail.secretKept') : undefined}><Input type="password" value={c.password ?? ''} onChange={(x) => set({ password: x.target.value })} autoComplete="new-password" /></Field>
      </div>
      {remote.type === 'sftp' && (
        <>
          <Field label={t('backups.target.privateKey')} hint={c.privateKey === '********' ? t('mail.secretKept') : t('sync.remote.keyHint')}><Textarea value={c.privateKey ?? ''} onChange={(x) => set({ privateKey: x.target.value })} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" className="min-h-16 font-mono text-[12px]" spellCheck={false} autoComplete="off" /></Field>
          {c.privateKey && <Field label={t('backups.target.keyPassphrase')} hint={t('storage.field.optional')}><Input type="password" value={c.keyPassphrase ?? ''} onChange={(x) => set({ keyPassphrase: x.target.value })} autoComplete="new-password" /></Field>}
          {c.hostKey && <p className="text-[12.5px] text-muted">{t('sync.remote.trusted')} <Mono className="break-all">{c.hostKey}</Mono></p>}
        </>
      )}
      {remote.type === 'ftp' && (
        <>
          <Field label={t('storage.field.tls')} error={!c.tls || c.tls === 'none' ? t('sync.remote.plain') : undefined}>
            <Select value={c.tls || 'none'} onChange={(x) => set({ tls: x.target.value, port: x.target.value === 'implicit' ? 990 : c.port === 990 ? 21 : c.port })}>
              {(['explicit', 'implicit', 'none'] as const).map((x) => <option key={x} value={x}>{t(`storage.tls.${x}`)}</option>)}
            </Select>
          </Field>
          {c.tls && c.tls !== 'none' && <Toggle checked={!!c.skipTlsVerify} onChange={(skipTlsVerify) => set({ skipTlsVerify })} label={t('storage.field.skipVerify')} />}
        </>
      )}
      {trust && (
        <div className={clsx('rounded-md px-3 py-2.5 text-[13px]', trust.changed ? 'bg-danger-soft' : 'bg-warning-soft')} role="alert">
          <p className="font-medium">{t(trust.changed ? 'sync.remote.keyChanged' : 'sync.remote.keyNew')}</p>
          <Mono className="mt-1 block break-all">{trust.key}</Mono>
          <Button size="sm" className="mt-2" onClick={() => { onChange({ ...e, remote: { ...remote, config: { ...c, hostKey: trust.key } } }); list.mutate({ path: at, hostKey: trust.key }) }}>{t('sync.remote.trust')}</Button>
        </div>
      )}
      {trust ? null : !list.isIdle
        ? <List path={at} names={list.data?.map((x) => x.name)} loading={list.isPending} error={list.error} onOpen={(n) => list.mutate({ path: join(at, n) })} onUp={() => list.mutate({ path: up(at) })} onPick={() => { onChange({ ...e, path: at }); list.reset() }} />
        : (
          <>
            <Field label={t('sync.remote.folder')}><Input value={e.path} onChange={(x) => onChange({ ...e, path: x.target.value })} className="font-mono text-[13px]" spellCheck={false} /></Field>
            <Button icon={<PlugZap className="size-4" />} disabled={!c.host} onClick={() => list.mutate({ path: e.path || '/' })}>{t('sync.remote.connect')}</Button>
          </>
        )}
      {list.isError && !trust && <Button size="sm" onClick={() => list.mutate({ path: at })}>{t('common.retry')}</Button>}
      {options.admin ? null : <p className="text-[12.5px] text-muted">{t('sync.remote.private')}</p>}
    </>
  )
}
