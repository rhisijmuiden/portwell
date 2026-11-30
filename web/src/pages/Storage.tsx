import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, FolderOpen, HardDrive, Plus, Server, Share2, Trash2, Wifi, XCircle } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ConfirmButton, EmptyState, ErrorNote, Field, formatBytes, Input, Modal, Select, StatusDot, Toggle } from '../components/form'
import { Badge, Button, Card, Mono, PageHeader } from '../components/ui'
import { api, type Backend, type BackendConfig, type BackendInput, type BackendType, type TestResult } from '../lib/api'

export const backendIcons: Record<BackendType, typeof HardDrive> = { local: HardDrive, smb: Share2, nfs: Server, ftp: Wifi }

export function backendSummary(b: { type: BackendType; config: BackendConfig }): string {
  const c = b.config
  switch (b.type) {
    case 'local':
      return c.path ?? ''
    case 'smb':
      return `\\\\${c.host}\\${c.share}${c.root && c.root !== '/' ? c.root.replaceAll('/', '\\') : ''}`
    case 'nfs':
      return `${c.host}:${c.export}${c.root && c.root !== '/' ? c.root : ''}`
    case 'ftp':
      return `ftp${c.tls && c.tls !== 'none' ? 's' : ''}://${c.username ? c.username + '@' : ''}${c.host}${c.port ? ':' + c.port : ''}${c.root ?? ''}`
  }
}

export function Storage() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const backends = useQuery({ queryKey: ['backends'], queryFn: api.backends, refetchInterval: 30_000 })
  const [editing, setEditing] = useState<Backend | 'new' | null>(null)
  const [results, setResults] = useState<Record<string, TestResult>>({})
  const test = useMutation({
    mutationFn: async (id: string) => ({ id, r: await api.testSavedBackend(id) }),
    onSuccess: ({ id, r }) => {
      setResults((o) => ({ ...o, [id]: r }))
      qc.invalidateQueries({ queryKey: ['backends'] })
    },
  })
  return (
    <>
      <PageHeader
        title={t('storage.title')}
        description={t('storage.desc')}
        actions={<Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>{t('storage.add')}</Button>}
      />
      <ErrorNote error={backends.error} />
      {backends.data && backends.data.length === 0 && (
        <Card>
          <EmptyState icon={<HardDrive className="size-6" />} title={t('storage.empty')} description={t('storage.emptyDesc')} action={<Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>{t('storage.add')}</Button>} />
        </Card>
      )}
      <div className="grid gap-4 lg:grid-cols-2">
        {backends.data?.map((b) => {
          const Icon = backendIcons[b.type]
          const res = results[b.id]
          const tone = !b.enabled ? 'neutral' : b.status === 'connected' ? 'success' : b.status === 'idle' ? 'neutral' : 'danger'
          return (
            <Card key={b.id} className="p-5">
              <div className="flex items-start gap-4">
                <div className="grid size-11 shrink-0 place-items-center rounded-lg bg-primary-soft text-primary-soft-fg"><Icon className="size-5" strokeWidth={1.75} /></div>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="font-semibold">{b.name}</h3>
                    <Badge>{t(`storage.types.${b.type}`)}</Badge>
                    {!b.enabled && <Badge tone="warning">{t('storage.disabled')}</Badge>}
                  </div>
                  <Mono className="mt-1 block truncate text-muted">{backendSummary(b)}</Mono>
                  <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-[12.5px] text-muted">
                    <span className="inline-flex items-center gap-1.5">
                      <StatusDot tone={tone} />
                      {b.status === 'connected' || b.status === 'idle' ? t(`storage.status.${b.status}`) : <span className="text-danger">{b.status}</span>}
                    </span>
                    <span>{t('storage.shareCount', { count: b.shareCount })}</span>
                  </div>
                  {res && <TestOutcome r={res} />}
                </div>
              </div>
              <div className="mt-4 flex justify-end gap-2 border-t border-border pt-3">
                <Button size="sm" loading={test.isPending && test.variables === b.id} onClick={() => test.mutate(b.id)}>{t('storage.test')}</Button>
                <Button size="sm" onClick={() => setEditing(b)}>{t('common.edit')}</Button>
              </div>
            </Card>
          )
        })}
      </div>
      {editing && <BackendModal backend={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
    </>
  )
}

function TestOutcome({ r }: { r: TestResult }) {
  const { t } = useTranslation()
  return r.ok ? (
    <div className="mt-3 flex items-start gap-2 rounded-md bg-success-soft px-3 py-2 text-[12.5px] text-success">
      <CheckCircle2 className="mt-0.5 size-4 shrink-0" />
      <span>
        {t('storage.testOk', { ms: r.latencyMs, entries: r.entries })}
        {' '}{r.writable ? t('storage.writable') : t('storage.readOnly')}
        {r.totalBytes ? ` · ${t('storage.free', { free: formatBytes(r.freeBytes ?? 0), total: formatBytes(r.totalBytes) })}` : ''}
      </span>
    </div>
  ) : (
    <div className="mt-3 flex items-start gap-2 rounded-md bg-danger-soft px-3 py-2 text-[12.5px] text-danger">
      <XCircle className="mt-0.5 size-4 shrink-0" />
      <span className="break-words">{r.error}</span>
    </div>
  )
}

const defaults: Record<BackendType, BackendConfig> = {
  local: { path: '' },
  smb: { host: '', port: 445, share: '', domain: '', username: '', password: '', root: '/' },
  nfs: { host: '', port: 0, export: '', uid: 0, gid: 0, root: '/' },
  ftp: { host: '', port: 21, username: '', password: '', tls: 'explicit', skipTlsVerify: false, maxConnections: 4, root: '/' },
}

function BackendModal({ backend, onClose }: { backend: Backend | null; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [v, setV] = useState<BackendInput>(() =>
    backend ? { name: backend.name, type: backend.type, enabled: backend.enabled, config: { ...defaults[backend.type], ...backend.config } } : { name: '', type: 'local', enabled: true, config: defaults.local },
  )
  const cfg = v.config
  const setCfg = (p: Partial<BackendConfig>) => setV((o) => ({ ...o, config: { ...o.config, ...p } }))
  const done = () => {
    qc.invalidateQueries({ queryKey: ['backends'] })
    qc.invalidateQueries({ queryKey: ['shares'] })
    onClose()
  }
  const save = useMutation({ mutationFn: () => (backend ? api.updateBackend(backend.id, v) : api.createBackend(v)), onSuccess: done })
  const del = useMutation({ mutationFn: () => api.deleteBackend(backend!.id), onSuccess: done })
  const test = useMutation({ mutationFn: () => api.testBackend({ ...v, id: backend?.id }) })
  const num = (s: string) => (s === '' ? 0 : Math.max(0, Number(s) || 0))
  const row = (children: ReactNode) => <div className="grid gap-4 sm:grid-cols-2">{children}</div>

  return (
    <Modal
      open
      onClose={onClose}
      wide
      title={backend ? t('storage.edit') : t('storage.add')}
      description={t('storage.modalDesc')}
      footer={
        <>
          {backend && (
            <div className="mr-auto">
              <ConfirmButton icon={<Trash2 className="size-4" />} loading={del.isPending} onConfirm={() => del.mutate()}>{t('common.delete')}</ConfirmButton>
            </div>
          )}
          <Button loading={test.isPending} onClick={() => test.mutate()}>{t('storage.test')}</Button>
          <Button variant="primary" loading={save.isPending} disabled={!v.name.trim()} onClick={() => save.mutate()}>{t('common.save')}</Button>
        </>
      }
    >
      <div className="space-y-4">
        {!backend && (
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            {(Object.keys(defaults) as BackendType[]).map((type) => {
              const Icon = backendIcons[type]
              return (
                <button
                  key={type}
                  type="button"
                  onClick={() => setV((o) => ({ ...o, type, config: defaults[type] }))}
                  className={`flex flex-col items-start gap-2 rounded-lg border p-3 text-left transition-colors ${v.type === type ? 'border-primary bg-primary-soft/60 ring-2 ring-[var(--pw-ring)]' : 'border-border hover:border-border-strong'}`}
                >
                  <Icon className="size-5 text-primary" strokeWidth={1.75} />
                  <span className="text-[13px] font-medium">{t(`storage.types.${type}`)}</span>
                  <span className="text-[11.5px] leading-snug text-muted">{t(`storage.typeDesc.${type}`)}</span>
                </button>
              )
            })}
          </div>
        )}
        {row(
          <>
            <Field label={t('storage.field.name')}>
              <Input value={v.name} onChange={(e) => setV({ ...v, name: e.target.value })} autoFocus={!backend} placeholder={t('storage.field.namePlaceholder')} />
            </Field>
            <div className="flex items-end pb-1.5">
              <Toggle checked={v.enabled} onChange={(enabled) => setV({ ...v, enabled })} label={t('storage.field.enabled')} />
            </div>
          </>,
        )}

        {v.type === 'local' && (
          <Field label={t('storage.field.path')} hint={t('storage.field.pathHint')}>
            <Input value={cfg.path} onChange={(e) => setCfg({ path: e.target.value })} placeholder="/srv/portwell  ·  D:\Data" className="font-mono text-[13px]" />
          </Field>
        )}

        {v.type !== 'local' &&
          row(
            <>
              <Field label={t('storage.field.host')}>
                <Input value={cfg.host} onChange={(e) => setCfg({ host: e.target.value })} placeholder="fileserver.local" />
              </Field>
              <Field label={t('storage.field.port')} hint={v.type === 'nfs' ? t('storage.field.nfsPortHint') : undefined}>
                <Input inputMode="numeric" value={cfg.port || ''} onChange={(e) => setCfg({ port: num(e.target.value) })} placeholder={v.type === 'smb' ? '445' : v.type === 'ftp' ? '21' : '2049'} />
              </Field>
            </>,
          )}

        {v.type === 'smb' &&
          row(
            <>
              <Field label={t('storage.field.share')}>
                <Input value={cfg.share} onChange={(e) => setCfg({ share: e.target.value })} placeholder="Data" />
              </Field>
              <Field label={t('storage.field.domain')} hint={t('storage.field.optional')}>
                <Input value={cfg.domain} onChange={(e) => setCfg({ domain: e.target.value })} placeholder="CONTOSO" />
              </Field>
            </>,
          )}

        {v.type === 'nfs' && (
          <>
            <Field label={t('storage.field.export')}>
              <Input value={cfg.export} onChange={(e) => setCfg({ export: e.target.value })} placeholder="/exports/data" className="font-mono text-[13px]" />
            </Field>
            {row(
              <>
                <Field label="UID" hint={t('storage.field.uidHint')}>
                  <Input inputMode="numeric" value={cfg.uid ?? 0} onChange={(e) => setCfg({ uid: num(e.target.value) })} />
                </Field>
                <Field label="GID">
                  <Input inputMode="numeric" value={cfg.gid ?? 0} onChange={(e) => setCfg({ gid: num(e.target.value) })} />
                </Field>
              </>,
            )}
            <p className="rounded-md bg-info-soft px-3 py-2 text-[12.5px] text-info">{t('storage.nfsNote')}</p>
          </>
        )}

        {(v.type === 'smb' || v.type === 'ftp') &&
          row(
            <>
              <Field label={t('storage.field.username')}>
                <Input value={cfg.username} onChange={(e) => setCfg({ username: e.target.value })} autoComplete="off" />
              </Field>
              <Field label={t('storage.field.password')} hint={backend && cfg.password === '********' ? t('storage.field.passwordKept') : undefined}>
                <Input type="password" value={cfg.password} onChange={(e) => setCfg({ password: e.target.value })} autoComplete="new-password" />
              </Field>
            </>,
          )}

        {v.type === 'ftp' && (
          <>
            {row(
              <>
                <Field label={t('storage.field.tls')}>
                  <Select value={cfg.tls} onChange={(e) => setCfg({ tls: e.target.value })}>
                    <option value="explicit">{t('storage.tls.explicit')}</option>
                    <option value="implicit">{t('storage.tls.implicit')}</option>
                    <option value="none">{t('storage.tls.none')}</option>
                  </Select>
                </Field>
                <Field label={t('storage.field.maxConnections')}>
                  <Input inputMode="numeric" value={cfg.maxConnections || ''} onChange={(e) => setCfg({ maxConnections: num(e.target.value) })} placeholder="4" />
                </Field>
              </>,
            )}
            {cfg.tls !== 'none' && <Toggle checked={!!cfg.skipTlsVerify} onChange={(skipTlsVerify) => setCfg({ skipTlsVerify })} label={t('storage.field.skipVerify')} description={t('storage.field.skipVerifyDesc')} />}
          </>
        )}

        {v.type !== 'local' && (
          <Field label={t('storage.field.root')} hint={t('storage.field.rootHint')}>
            <Input value={cfg.root} onChange={(e) => setCfg({ root: e.target.value })} placeholder="/" className="font-mono text-[13px]" />
          </Field>
        )}

        {test.data && <TestOutcome r={test.data} />}
        <ErrorNote error={test.error ?? save.error ?? del.error} />
        {backend && (
          <p className="flex items-center gap-1.5 text-[12.5px] text-muted"><FolderOpen className="size-3.5" />{t('storage.sharesHint', { count: backend.shareCount })}</p>
        )}
      </div>
    </Modal>
  )
}
