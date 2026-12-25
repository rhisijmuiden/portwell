import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronRight, CornerLeftUp, Folder, FolderTree, Home, Plus, Trash2, User, UsersRound, X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router'
import { Checkbox, ConfirmButton, EmptyState, ErrorNote, Field, Input, Modal, PermBadges, PermPicker, Select, StatusDot, Table, Td, Th, Toggle } from '../components/form'
import { Badge, Button, Card, Mono, PageHeader } from '../components/ui'
import { api, type GrantInput, type Share, type ShareInput } from '../lib/api'
import { backendIcons } from './Storage'

export function Shares() {
  const { t } = useTranslation()
  const shares = useQuery({ queryKey: ['shares'], queryFn: api.shares, refetchInterval: 30_000 })
  const backends = useQuery({ queryKey: ['backends'], queryFn: api.backends })
  // /shares?new=<storage id> opens the form for that storage (link on the Storage page).
  const [params, setParams] = useSearchParams()
  const newOn = params.get('new') ?? ''
  const [editing, setEditing] = useState<Share | 'new' | null>(newOn ? 'new' : null)
  const noBackends = backends.data && backends.data.length === 0
  return (
    <>
      <PageHeader
        title={t('shares.title')}
        description={t('shares.desc')}
        actions={<Button variant="primary" icon={<Plus className="size-4" />} disabled={noBackends} onClick={() => setEditing('new')}>{t('shares.add')}</Button>}
      />
      <ErrorNote error={shares.error} />
      <Card>
        {shares.data && shares.data.length === 0 ? (
          <EmptyState
            icon={<FolderTree className="size-6" />}
            title={t('shares.empty')}
            description={noBackends ? t('shares.needBackend') : t('shares.emptyDesc')}
            action={!noBackends && <Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>{t('shares.add')}</Button>}
          />
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>{t('shares.col.share')}</Th>
                <Th>{t('shares.col.location')}</Th>
                <Th>{t('shares.col.access')}</Th>
                <Th className="w-0" />
              </tr>
            </thead>
            <tbody>
              {shares.data?.map((s) => {
                const Icon = backendIcons[s.backendType] ?? Folder
                return (
                  <tr key={s.id} className="cursor-pointer hover:bg-surface-2/60" onClick={() => setEditing(s)}>
                    <Td>
                      <div className="flex items-center gap-3">
                        <div className="grid size-8 place-items-center rounded-md bg-primary-soft text-primary-soft-fg">{s.personal ? <Home className="size-4" /> : <Folder className="size-4" />}</div>
                        <div className="min-w-0">
                          <div className="flex items-center gap-2 font-medium">
                            {s.name}
                            {!s.enabled && <Badge tone="warning">{t('storage.disabled')}</Badge>}
                            {s.personal && <Badge tone="info">{t('shares.personal')}</Badge>}
                            {s.online > 0 && <span title={t('shares.online', { count: s.online })}><StatusDot tone="success" /></span>}
                          </div>
                          {s.description && <div className="truncate text-[12.5px] text-muted">{s.description}</div>}
                        </div>
                      </div>
                    </Td>
                    <Td>
                      <span className="inline-flex items-center gap-1.5 text-[13px]"><Icon className="size-3.5 text-muted" />{s.backendName}</span>
                      <Mono className="block text-muted">{s.path}</Mono>
                    </Td>
                    <Td>
                      <div className="flex flex-wrap gap-1">
                        {s.grants.length === 0 && <span className="text-[13px] text-muted">{t('shares.noGrants')}</span>}
                        {s.grants.slice(0, 4).map((g) => (
                          <Badge key={g.subjectType + g.subjectId}>{g.subjectType === 'group' ? <UsersRound className="size-3" /> : <User className="size-3" />}{g.subjectName}</Badge>
                        ))}
                        {s.grants.length > 4 && <Badge>+{s.grants.length - 4}</Badge>}
                      </div>
                    </Td>
                    <Td><ChevronRight className="size-4 text-muted" /></Td>
                  </tr>
                )
              })}
            </tbody>
          </Table>
        )}
      </Card>
      {editing && <ShareModal share={editing === 'new' ? null : editing} initialBackend={newOn} onClose={() => { setEditing(null); if (newOn) setParams({}, { replace: true }) }} />}
    </>
  )
}

function ShareModal({ share, initialBackend, onClose }: { share: Share | null; initialBackend: string; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const backends = useQuery({ queryKey: ['backends'], queryFn: api.backends })
  const users = useQuery({ queryKey: ['users'], queryFn: api.users })
  const groups = useQuery({ queryKey: ['groups'], queryFn: api.groups })
  const [v, setV] = useState<ShareInput>(() =>
    share
      ? { name: share.name, backendId: share.backendId, path: share.path, description: share.description, enabled: share.enabled }
      : { name: '', backendId: initialBackend, path: '/', description: '', enabled: true },
  )
  const [grants, setGrants] = useState<GrantInput[]>(() => (share?.grants ?? []).map((g) => ({ subjectType: g.subjectType, subjectId: g.subjectId, permissions: g.permissions })))
  const [browsing, setBrowsing] = useState(false)
  const backendId = v.backendId || backends.data?.[0]?.id || ''
  const done = () => {
    qc.invalidateQueries({ queryKey: ['shares'] })
    qc.invalidateQueries({ queryKey: ['backends'] })
    onClose()
  }
  const save = useMutation({
    mutationFn: () => {
      const body = { ...v, backendId, grants }
      return share ? api.updateShare(share.id, body) : api.createShare(body)
    },
    onSuccess: done,
  })
  const del = useMutation({ mutationFn: () => api.deleteShare(share!.id), onSuccess: done })
  const [adding, setAdding] = useState('')

  const nameOf = (g: GrantInput) =>
    g.subjectType === 'group'
      ? groups.data?.find((x) => x.id === g.subjectId)?.name ?? g.subjectId
      : (() => {
          const u = users.data?.find((x) => x.id === g.subjectId)
          return u ? u.displayName || u.username : g.subjectId
        })()
  const groupDefault = (id: string) => groups.data?.find((x) => x.id === id)?.defaultPermissions ?? []
  const taken = new Set(grants.map((g) => g.subjectType + ':' + g.subjectId))

  return (
    <Modal
      open
      onClose={onClose}
      wide
      title={share ? t('shares.edit') : t('shares.add')}
      description={t('shares.modalDesc')}
      footer={
        <>
          {share && <div className="mr-auto"><ConfirmButton icon={<Trash2 className="size-4" />} loading={del.isPending} onConfirm={() => del.mutate()}>{t('common.delete')}</ConfirmButton></div>}
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant="primary" loading={save.isPending} disabled={!v.name.trim() || !backendId} onClick={() => save.mutate()}>{t('common.save')}</Button>
        </>
      }
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('shares.field.name')} hint={t('shares.field.nameHint')}>
          <Input value={v.name} onChange={(e) => setV({ ...v, name: e.target.value })} autoFocus={!share} placeholder="Projects" />
        </Field>
        <Field label={t('shares.field.backend')}>
          <Select value={backendId} onChange={(e) => setV({ ...v, backendId: e.target.value, path: '/' })}>
            {backends.data?.map((b) => <option key={b.id} value={b.id}>{b.name} ({t(`storage.types.${b.type}`)})</option>)}
          </Select>
        </Field>
        <Field label={t('shares.field.path')} hint={t('shares.field.pathHint')} className="sm:col-span-2">
          <div className="flex gap-2">
            <Input value={v.path} onChange={(e) => setV({ ...v, path: e.target.value })} className="font-mono text-[13px]" />
            <Button type="button" onClick={() => setBrowsing(!browsing)} disabled={!backendId}>{t('shares.browse')}</Button>
          </div>
        </Field>
        {browsing && backendId && (
          <div className="sm:col-span-2">
            <FolderBrowser backendId={backendId} start={v.path.includes('{') ? '/' : v.path} onPick={(p) => { setV({ ...v, path: p }); setBrowsing(false) }} />
          </div>
        )}
        <Field label={t('shares.field.description')} className="sm:col-span-2">
          <Input value={v.description} onChange={(e) => setV({ ...v, description: e.target.value })} />
        </Field>
        <div className="sm:col-span-2">
          <Toggle checked={v.enabled} onChange={(enabled) => setV({ ...v, enabled })} label={t('shares.field.enabled')} description={t('shares.field.enabledDesc')} />
        </div>
      </div>

      <div className="mt-6">
        <div className="mb-2 flex items-center justify-between gap-3">
          <div>
            <h3 className="text-[13.5px] font-semibold">{t('shares.grants')}</h3>
            <p className="text-[12.5px] text-muted">{t('shares.grantsDesc')}</p>
          </div>
          <Select
            value={adding}
            onChange={(e) => {
              const [type, id] = e.target.value.split(':')
              if (id) setGrants([...grants, { subjectType: type as 'user' | 'group', subjectId: id, permissions: type === 'group' ? null : ['list', 'download'] }])
              setAdding('')
            }}
            className="w-56"
            aria-label={t('shares.addGrant')}
          >
            <option value="">{t('shares.addGrant')}</option>
            <optgroup label={t('nav.groups')}>
              {groups.data?.filter((g) => !taken.has('group:' + g.id)).map((g) => <option key={g.id} value={`group:${g.id}`}>{g.name}</option>)}
            </optgroup>
            <optgroup label={t('nav.users')}>
              {users.data?.filter((u) => !taken.has('user:' + u.id)).map((u) => <option key={u.id} value={`user:${u.id}`}>{u.displayName ? `${u.displayName} (${u.username})` : u.username}</option>)}
            </optgroup>
          </Select>
        </div>
        <div className="rounded-md border border-border">
          {grants.length === 0 && <p className="px-3 py-3 text-[13px] text-muted">{t('shares.noGrants')}</p>}
          {grants.map((g, i) => (
            <div key={g.subjectType + g.subjectId} className="flex flex-wrap items-center gap-3 border-b border-border px-3 py-2.5 last:border-0">
              {g.subjectType === 'group' ? <UsersRound className="size-4 text-muted" /> : <User className="size-4 text-muted" />}
              <span className="min-w-0 flex-1 truncate text-[13.5px] font-medium">{nameOf(g)}</span>
              {g.subjectType === 'group' && (
                <Checkbox
                  checked={g.permissions === null}
                  onChange={(on) => setGrants(grants.map((x, j) => (j === i ? { ...x, permissions: on ? null : groupDefault(x.subjectId) } : x)))}
                  label={<span className="text-[12.5px] text-muted">{t('shares.useDefault')}</span>}
                />
              )}
              {g.permissions === null ? (
                <PermBadges perms={groupDefault(g.subjectId)} />
              ) : (
                <PermPicker compact value={g.permissions} onChange={(p) => setGrants(grants.map((x, j) => (j === i ? { ...x, permissions: p } : x)))} />
              )}
              <button type="button" className="rounded p-1 text-muted hover:bg-surface-2 hover:text-danger" aria-label={t('common.remove')} onClick={() => setGrants(grants.filter((_, j) => j !== i))}>
                <X className="size-4" />
              </button>
            </div>
          ))}
        </div>
      </div>
      <div className="mt-4"><ErrorNote error={save.error ?? del.error} /></div>
    </Modal>
  )
}

export function FolderBrowser({ backendId, start, onPick }: { backendId: string; start: string; onPick: (p: string) => void }) {
  const { t } = useTranslation()
  const [path, setPath] = useState(start || '/')
  const q = useQuery({ queryKey: ['browse', backendId, path], queryFn: () => api.browseBackend(backendId, path), retry: false })
  const join = (a: string, b: string) => (a === '/' ? '/' + b : `${a}/${b}`)
  return (
    <div className="overflow-hidden rounded-md border border-border">
      <div className="flex items-center gap-2 border-b border-border bg-surface-2 px-3 py-2">
        <button type="button" className="rounded p-1 text-muted hover:bg-surface hover:text-fg disabled:opacity-40" disabled={path === '/'} onClick={() => setPath(q.data?.parent ?? '/')} aria-label={t('shares.up')}>
          <CornerLeftUp className="size-4" />
        </button>
        <Mono className="min-w-0 flex-1 truncate">{path}</Mono>
        <Button size="sm" variant="primary" onClick={() => onPick(path)}>{t('shares.useFolder')}</Button>
      </div>
      <div className="max-h-56 overflow-y-auto">
        {q.isLoading && <p className="px-3 py-3 text-[13px] text-muted">{t('common.loading')}</p>}
        {q.error && <p className="px-3 py-3 text-[13px] text-danger">{(q.error as Error).message}</p>}
        {q.data && q.data.folders.length === 0 && <p className="px-3 py-3 text-[13px] text-muted">{t('shares.noFolders')}</p>}
        {q.data?.folders.filter((f) => f !== '.portwell').map((f) => (
          <button key={f} type="button" onClick={() => setPath(join(path, f))} className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-[13px] hover:bg-surface-2">
            <Folder className="size-4 text-primary" />
            {f}
          </button>
        ))}
      </div>
    </div>
  )
}
