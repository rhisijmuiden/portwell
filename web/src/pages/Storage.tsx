import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ArrowRight, Boxes, CheckCircle2, Cloud, CloudUpload, Container, FolderOpen, FolderSync, Globe, HardDrive, PackageOpen, Plus, Server, Share2, ShieldAlert, SquareTerminal, Trash2, TriangleAlert, Wifi, XCircle,
} from 'lucide-react'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { ConfirmButton, EmptyState, ErrorNote, Field, formatBytes, Input, Modal, Select, StatusDot, Toggle } from '../components/form'
import { Badge, Button, Card, Mono, PageHeader } from '../components/ui'
import { api, ApiError, type Backend, type BackendConfig, type BackendInput, type BackendType, type TestResult } from '../lib/api'
import { backendDefaults, backendSummary, finalConfig, initialVariant, isCloud, missingFields, typeGroups, type Variant } from '../lib/storage'
import { CloudNote, ProviderFields } from './StorageFields'

export const backendIcons: Record<BackendType, typeof HardDrive> = {
  local: HardDrive, smb: Share2, nfs: Server, ftp: Wifi, sftp: SquareTerminal,
  onedrive: Cloud, gdrive: FolderSync, dropbox: PackageOpen, s3: Boxes, azure: Container, webdav: Globe,
}

export function Storage() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const backends = useQuery({ queryKey: ['backends'], queryFn: api.backends, refetchInterval: (q) => (q.state.data?.some((b) => b.pendingUploads) ? 5_000 : 30_000) })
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
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        {backends.data?.map((b) => {
          const Icon = backendIcons[b.type] ?? HardDrive
          const res = results[b.id]
          const tone = !b.enabled ? 'neutral' : b.status === 'connected' ? 'success' : b.status === 'idle' ? 'neutral' : 'danger'
          return (
            <Card key={b.id} className="flex min-w-0 flex-col p-5">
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
                  <Uploads b={b} />
                  {res && <TestOutcome r={res} />}
                </div>
              </div>
              {b.enabled && b.shareCount === 0 && (
                <div className="mt-4 flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5 rounded-md bg-primary-soft px-3 py-2.5 text-[13px]">
                  <span>{t('storage.nextStep')}</span>
                  <Link to={`/shares?new=${encodeURIComponent(b.id)}`} className="inline-flex items-center gap-1 rounded-sm font-medium text-primary-soft-fg hover:underline">
                    {t('storage.createShare')}<ArrowRight className="size-3.5" aria-hidden />
                  </Link>
                </div>
              )}
              <div className="mt-auto pt-4"><div className="flex justify-end gap-2 border-t border-border pt-3">
                <Button size="sm" loading={test.isPending && test.variables === b.id} onClick={() => test.mutate(b.id)}>{t('storage.test')}</Button>
                <Button size="sm" onClick={() => setEditing(b)}>{t('common.edit')}</Button>
              </div></div>
            </Card>
          )
        })}
      </div>
      {editing && <BackendModal backend={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
    </>
  )
}

/** Files that are on the server but still have to reach the cloud provider. */
function Uploads({ b }: { b: Backend }) {
  const { t } = useTranslation()
  if (!b.pendingUploads) return null
  return (
    <div className="mt-3 space-y-1.5 text-[12.5px]">
      <p className="flex items-start gap-2">
        <CloudUpload className="mt-px size-4 shrink-0 text-primary" aria-hidden />
        {t('storage.pending', { count: b.pendingUploads, size: formatBytes(b.pendingBytes ?? 0) })}
      </p>
      {!!b.failingUploads && (
        <p className="flex items-start gap-2 rounded-md bg-warning-soft px-3 py-2">
          <TriangleAlert className="mt-px size-4 shrink-0 text-warning" aria-hidden />
          {t('storage.failing', { count: b.failingUploads })}
        </p>
      )}
    </div>
  )
}

function TestOutcome({ r, onTrust, changed }: { r: TestResult; onTrust?: (key: string) => void; changed?: boolean }) {
  const { t } = useTranslation()
  if (r.hostKeyUnknown && r.hostKey) {
    return (
      <div role="status" className={`mt-3 flex items-start gap-2 rounded-md px-3 py-2.5 text-[12.5px] ${changed ? 'bg-danger-soft' : 'bg-warning-soft'}`}>
        <ShieldAlert className={`mt-0.5 size-4 shrink-0 ${changed ? 'text-danger' : 'text-warning'}`} aria-hidden />
        <div className="min-w-0">
          <p className="font-medium">{!onTrust ? t('storage.sftp.untrusted') : changed ? t('backups.target.hostKeyChanged') : t('backups.target.hostKeyNew')}</p>
          <Mono className="mt-1 block break-all">{r.hostKey}</Mono>
          {onTrust && <Button size="sm" className="mt-2" onClick={() => onTrust(r.hostKey!)}>{t('backups.target.trust')}</Button>}
        </div>
      </div>
    )
  }
  return r.ok ? (
    <div role="status" className="mt-3 flex items-start gap-2 rounded-md bg-success-soft px-3 py-2 text-[12.5px]">
      <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" aria-hidden />
      <span>
        {t('storage.testOk', { ms: r.latencyMs, entries: r.entries })}
        {' '}{r.writable ? t('storage.writable') : t('storage.readOnly')}{r.writeError ? ` ${r.writeError}` : ''}
        {r.totalBytes ? ` · ${t('storage.free', { free: formatBytes(r.freeBytes ?? 0), total: formatBytes(r.totalBytes) })}` : ''}
      </span>
    </div>
  ) : (
    <div role="status" className="mt-3 flex items-start gap-2 rounded-md bg-danger-soft px-3 py-2 text-[12.5px]">
      <XCircle className="mt-0.5 size-4 shrink-0 text-danger" aria-hidden />
      <span className="min-w-0 break-words">{r.error || t('common.unknownError')}</span>
    </div>
  )
}

function TypePicker({ current, onPick }: { current: BackendType; onPick: (type: BackendType) => void }) {
  const { t } = useTranslation()
  return (
    <div className="space-y-6">
      {typeGroups.map((g) => (
        <section key={g.key} aria-label={t(`storage.groups.${g.key}`)}>
          <h3 className="mb-2 text-[12px] font-semibold tracking-wide text-muted uppercase">{t(`storage.groups.${g.key}`)}</h3>
          <div className="grid gap-2 sm:grid-cols-2 md:grid-cols-3">
            {g.types.map((type) => {
              const Icon = backendIcons[type]
              return (
                <button
                  key={type}
                  type="button"
                  autoFocus={type === current}
                  data-autofocus={type === current || undefined}
                  onClick={() => onPick(type)}
                  className="group flex items-start gap-3 rounded-lg border border-border p-3 text-left transition-colors hover:border-primary hover:bg-primary-soft"
                >
                  <span className="grid size-9 shrink-0 place-items-center rounded-md bg-primary-soft text-primary-soft-fg"><Icon className="size-[18px]" strokeWidth={1.75} aria-hidden /></span>
                  <span className="min-w-0">
                    <span className="block text-[13px] font-medium">{t(`storage.types.${type}`)}</span>
                    <span className="mt-0.5 block text-[12px] leading-snug text-muted group-hover:text-fg">{t(`storage.typeDesc.${type}`)}</span>
                  </span>
                </button>
              )
            })}
          </div>
        </section>
      ))}
    </div>
  )
}

/** Labels of config fields whose name differs from the key. */
const fieldLabels: Partial<Record<keyof BackendConfig, string>> = { privateKey: 'backups.target.privateKey', token: 'storage.dropbox.token' }

function BackendModal({ backend, onClose }: { backend: Backend | null; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [v, setV] = useState<BackendInput>(() =>
    backend
      ? { name: backend.name, type: backend.type, enabled: backend.enabled, config: { ...backendDefaults[backend.type], ...backend.config, ...(backend.type === 'onedrive' ? { useSso: !!backend.config.useSso } : {}) } }
      : { name: '', type: 'local', enabled: true, config: backendDefaults.local },
  )
  const [picking, setPicking] = useState(!backend)
  const [variant, setVariantState] = useState<Variant>(() => initialVariant(v.type, v.config))
  const entra = useQuery({ queryKey: ['entra'], queryFn: api.entra, enabled: v.type === 'onedrive' })
  const sso = entra.data ? { ready: !!(entra.data.tenantId && entra.data.clientId && entra.data.hasSecret), clientId: entra.data.clientId } : entra.isError ? { ready: false, clientId: '' } : undefined
  const cfg: BackendConfig = v.type === 'onedrive' ? { ...v.config, useSso: v.config.useSso ?? sso?.ready ?? false } : v.config
  const done = () => {
    qc.invalidateQueries({ queryKey: ['backends'] })
    qc.invalidateQueries({ queryKey: ['shares'] })
    onClose()
  }
  const input: BackendInput = { ...v, name: v.name.trim(), config: finalConfig(v.type, cfg, variant) }
  const save = useMutation({ mutationFn: () => (backend ? api.updateBackend(backend.id, input) : api.createBackend(input)), onSuccess: done })
  const del = useMutation({ mutationFn: () => api.deleteBackend(backend!.id), onSuccess: done })
  const test = useMutation({ mutationFn: (b: BackendInput) => api.testBackend({ ...b, id: backend?.id }) })
  // A test result only says something about the values it was made with.
  const setCfg = (p: Partial<BackendConfig>) => {
    test.reset()
    setV((o) => ({ ...o, config: { ...o.config, ...p } }))
  }
  const setVariant = (x: Variant) => {
    test.reset()
    setVariantState(x)
  }
  const pick = (type: BackendType) => {
    if (type !== v.type) {
      setCfg({})
      save.reset()
      setV((o) => ({ ...o, type, config: backendDefaults[type] }))
      setVariantState(initialVariant(type, backendDefaults[type]))
    }
    setPicking(false)
  }
  const trust = (hostKey: string) => {
    setCfg({ hostKey })
    test.mutate({ ...input, config: { ...input.config, hostKey } })
  }
  const missing = missingFields(v.type, input.config, variant).map((k) => t(fieldLabels[k] ?? (v.type === 'azure' && k === 'secretKey' ? 'storage.field.accountKey' : `storage.field.${k}`)))
  const todo = [...(input.name ? [] : [t('storage.field.name')]), ...missing]
  const needsTrust = v.type === 'sftp' && !cfg.hostKey
  const todoText = todo.length > 0 ? t('storage.stillNeeded', { fields: todo.join(', ') }) : needsTrust ? t('storage.sftp.trustFirst') : ''
  const todoId = useId()
  const outcome = useRef<HTMLDivElement>(null)
  const failed = test.error ?? save.error ?? del.error
  useEffect(() => {
    if (test.data || failed) outcome.current?.scrollIntoView({ block: 'nearest' })
  }, [test.data, failed])
  const TypeIcon = backendIcons[v.type]
  const num = (s: string) => (s === '' ? 0 : Math.max(0, Number(s) || 0))
  const row = (children: ReactNode) => <div className="grid gap-4 sm:grid-cols-2">{children}</div>

  return (
    <Modal
      open
      onClose={onClose}
      wide
      title={backend ? t('storage.edit') : t('storage.add')}
      description={picking ? t('storage.pickDesc') : t('storage.modalDesc')}
      footer={picking ? <Button onClick={onClose}>{t('common.cancel')}</Button> : (
        <div className="flex w-full flex-wrap items-center justify-end gap-2">
          {todoText && <p id={todoId} className="order-first basis-full text-[12.5px] text-muted sm:order-none sm:flex-1 sm:basis-0">{todoText}</p>}
          {backend && (
            <div className="order-first mr-auto">
              <ConfirmButton icon={<Trash2 className="size-4" />} loading={del.isPending} onConfirm={() => del.mutate()}>{t('common.delete')}</ConfirmButton>
            </div>
          )}
          <Button loading={test.isPending} disabled={missing.length > 0} aria-describedby={todoText ? todoId : undefined} onClick={() => test.mutate(input)}>{t('storage.test')}</Button>
          <Button variant="primary" loading={save.isPending} disabled={todo.length > 0 || needsTrust} aria-describedby={todoText ? todoId : undefined} onClick={() => save.mutate()}>{t('common.save')}</Button>
        </div>
      )}
    >
      {picking ? <TypePicker current={v.type} onPick={pick} /> : <div className="space-y-4">
        <div className="flex items-center gap-3 rounded-lg border border-border bg-surface-2 px-3 py-2.5">
          <span className="grid size-9 shrink-0 place-items-center rounded-md bg-primary-soft text-primary-soft-fg"><TypeIcon className="size-[18px]" strokeWidth={1.75} aria-hidden /></span>
          <div className="min-w-0 flex-1">
            <p className="text-[13.5px] font-medium">{t(`storage.types.${v.type}`)}</p>
            <p className="hidden text-[12.5px] text-muted sm:block">{t(`storage.typeDesc.${v.type}`)}</p>
          </div>
          {!backend && <Button size="sm" onClick={() => setPicking(true)}>{t('storage.changeType')}</Button>}
        </div>
        {!!backend?.pendingUploads && (
          <p className="flex items-start gap-2 rounded-md bg-warning-soft px-3 py-2 text-[12.5px]">
            <CloudUpload className="mt-px size-4 shrink-0 text-warning" aria-hidden />{t('storage.uploadsPending')}
          </p>
        )}
        {row(
          <>
            <Field label={t('storage.field.name')}>
              <Input value={v.name} onChange={(e) => setV({ ...v, name: e.target.value })} autoFocus={!backend} placeholder={t(`storage.nameExample.${v.type}`)} />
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

        <ProviderFields type={v.type} cfg={cfg} setCfg={setCfg} variant={variant} setVariant={setVariant} backendId={backend?.id} sso={sso} />

        {(v.type === 'smb' || v.type === 'nfs' || v.type === 'ftp') &&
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
          <Field label={t('storage.field.root')} hint={isCloud(v.type) ? t('storage.field.rootHintCloud') : t('storage.field.rootHint')}>
            <Input value={cfg.root} onChange={(e) => setCfg({ root: e.target.value })} placeholder="/" className="font-mono text-[13px]" />
          </Field>
        )}

        {isCloud(v.type) && <CloudNote />}

        <div ref={outcome} className="scroll-mb-5 space-y-3 empty:hidden">
          {test.data && <TestOutcome r={test.data} changed={!!cfg.hostKey} onTrust={trust} />}
          <ErrorNote error={failed instanceof ApiError && failed.code === 'uploads_pending' ? t('storage.uploadsPending') : failed} />
        </div>
        {backend && (
          <p className="flex items-center gap-1.5 text-[12.5px] text-muted"><FolderOpen className="size-3.5" />{t('storage.sharesHint', { count: backend.shareCount })}</p>
        )}
      </div>}
    </Modal>
  )
}
