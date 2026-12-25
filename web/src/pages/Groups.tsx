import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, Search, ShieldCheck, Trash2, UsersRound } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BandwidthFields } from '../components/Bandwidth'
import { secApi, type Bandwidth } from '../lib/security'
import { Avatar, Checkbox, ConfirmButton, EmptyState, ErrorNote, Field, Input, Modal, PermBadges, PermPicker, Toggle } from '../components/form'
import { Badge, Button, Card, PageHeader } from '../components/ui'
import { api, type Group, type GroupInput } from '../lib/api'
import { MicrosoftLogo } from './Login'

export function Groups() {
  const { t } = useTranslation()
  const groups = useQuery({ queryKey: ['groups'], queryFn: api.groups })
  const [editing, setEditing] = useState<Group | 'new' | null>(null)
  return (
    <>
      <PageHeader
        title={t('groups.title')}
        description={t('groups.desc')}
        actions={<Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>{t('groups.add')}</Button>}
      />
      <ErrorNote error={groups.error} />
      {groups.data && groups.data.length === 0 && (
        <Card>
          <EmptyState icon={<UsersRound className="size-6" />} title={t('groups.empty')} description={t('groups.emptyDesc')} action={<Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>{t('groups.add')}</Button>} />
        </Card>
      )}
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {groups.data?.map((g) => (
          <button key={g.id} onClick={() => setEditing(g)} className="text-left">
            <Card className="h-full p-5 transition-all duration-150 hover:-translate-y-px hover:border-border-strong hover:shadow-md">
              <div className="flex items-start justify-between gap-3">
                <div className="grid size-10 place-items-center rounded-lg bg-primary-soft text-primary-soft-fg"><UsersRound className="size-5" strokeWidth={1.75} /></div>
                <div className="flex flex-wrap justify-end gap-1">
                  {g.isAdmin && <Badge tone="accent"><ShieldCheck className="size-3" />{t('users.admin')}</Badge>}
                  {g.entraGroupId && <Badge tone="info"><MicrosoftLogo className="size-3" />Entra</Badge>}
                </div>
              </div>
              <h3 className="mt-3 font-semibold">{g.name}</h3>
              <p className="mt-0.5 line-clamp-2 min-h-[2.5em] text-[13px] text-muted">{g.description || t('groups.noDescription')}</p>
              <div className="mt-4 flex items-center justify-between text-[12.5px] text-muted">
                <span>{t('groups.members', { count: g.memberCount })}</span>
                <PermBadges perms={g.defaultPermissions} />
              </div>
            </Card>
          </button>
        ))}
      </div>
      {editing && <GroupModal group={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
    </>
  )
}

function GroupModal({ group, onClose }: { group: Group | null; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [v, setV] = useState<GroupInput>(() =>
    group
      ? { name: group.name, description: group.description, entraGroupId: group.entraGroupId ?? '', isAdmin: group.isAdmin, defaultPerms: group.defaultPermissions }
      : { name: '', description: '', entraGroupId: '', isAdmin: false, defaultPerms: ['list', 'download'] },
  )
  const set = (p: Partial<GroupInput>) => setV((o) => ({ ...o, ...p }))
  const detail = useQuery({ queryKey: ['group', group?.id], queryFn: () => api.group(group!.id), enabled: !!group })
  const users = useQuery({ queryKey: ['users'], queryFn: api.users })
  const entra = useQuery({ queryKey: ['entra'], queryFn: api.entra })
  const [members, setMembers] = useState<string[] | null>(null)
  useEffect(() => {
    if (detail.data && members === null) setMembers((detail.data.members ?? []).filter((m) => m.source === 'manual').map((m) => m.userId))
  }, [detail.data, members])
  const synced = (detail.data?.members ?? []).filter((m) => m.source === 'entra')
  const savedBw = useQuery({ queryKey: ['group-bandwidth', group?.id], queryFn: () => secApi.groupBandwidth(group!.id), enabled: !!group })
  const [bw, setBw] = useState<Bandwidth | null>(null)

  const done = () => {
    qc.invalidateQueries({ queryKey: ['groups'] })
    qc.invalidateQueries({ queryKey: ['users'] })
    qc.invalidateQueries({ queryKey: ['group'] })
    qc.invalidateQueries({ queryKey: ['group-bandwidth'] })
    qc.invalidateQueries({ queryKey: ['user-bandwidth'] })
    onClose()
  }
  const save = useMutation({
    mutationFn: async () => {
      const g = group ? await api.updateGroup(group.id, v) : await api.createGroup(v)
      if (members !== null || !group) await api.setGroupMembers(g.id, members ?? [])
      if (bw !== null) await secApi.setGroupBandwidth(g.id, bw)
      return g
    },
    onSuccess: done,
  })
  const del = useMutation({ mutationFn: () => api.deleteGroup(group!.id), onSuccess: done })

  const [q, setQ] = useState('')
  const [entraQ, setEntraQ] = useState('')
  const entraSearch = useQuery({ queryKey: ['entra-groups', entraQ], queryFn: () => api.searchEntraGroups(entraQ), enabled: entraQ.length >= 2, retry: false })
  const allUsers = (users.data ?? []).filter((u) => !q || u.username.includes(q.toLowerCase()) || u.displayName.toLowerCase().includes(q.toLowerCase()))
  const sel = members ?? []

  return (
    <Modal
      open
      onClose={onClose}
      wide
      title={group ? t('groups.edit') : t('groups.add')}
      description={t('groups.modalDesc')}
      footer={
        <>
          {group && <div className="mr-auto"><ConfirmButton icon={<Trash2 className="size-4" />} loading={del.isPending} onConfirm={() => del.mutate()}>{t('common.delete')}</ConfirmButton></div>}
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant="primary" loading={save.isPending} disabled={!v.name.trim()} onClick={() => save.mutate()}>{t('common.save')}</Button>
        </>
      }
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('groups.field.name')}>
          <Input value={v.name} onChange={(e) => set({ name: e.target.value })} autoFocus={!group} />
        </Field>
        <Field label={t('groups.field.description')}>
          <Input value={v.description} onChange={(e) => set({ description: e.target.value })} />
        </Field>
        <Field label={t('groups.field.defaultPerms')} hint={t('groups.field.defaultPermsHint')} className="sm:col-span-2">
          <PermPicker value={v.defaultPerms} onChange={(defaultPerms) => set({ defaultPerms })} />
        </Field>
        <div className="sm:col-span-2">
          <Toggle checked={v.isAdmin} onChange={(isAdmin) => set({ isAdmin })} label={t('groups.field.admin')} description={t('groups.field.adminDesc')} />
        </div>
        <div className="sm:col-span-2">
          <div className="mb-1.5 text-[13px] font-medium">{t('bandwidth.groupTitle')}</div>
          <p className="mb-3 text-[12.5px] text-muted">{t('bandwidth.groupHint')}</p>
          <BandwidthFields value={bw ?? savedBw.data?.limit ?? { upKBps: 0, downKBps: 0 }} onChange={setBw} />
        </div>
        <Field label={t('groups.field.entra')} hint={t('groups.field.entraHint')} className="sm:col-span-2">
          <Input value={v.entraGroupId} onChange={(e) => set({ entraGroupId: e.target.value })} placeholder="00000000-0000-0000-0000-000000000000" className="font-mono text-[12.5px]" />
        </Field>
        {entra.data?.enabled && entra.data.hasSecret && (
          <div className="sm:col-span-2">
            <div className="relative">
              <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" aria-hidden />
              <Input value={entraQ} onChange={(e) => setEntraQ(e.target.value)} placeholder={t('groups.searchEntra')} className="pl-9" />
            </div>
            {entraSearch.error && <p className="mt-1 text-[12.5px] text-danger">{(entraSearch.error as Error).message}</p>}
            {entraSearch.data && entraSearch.data.length > 0 && (
              <ul className="mt-2 max-h-40 divide-y divide-border overflow-y-auto rounded-md border border-border">
                {entraSearch.data.map((g) => (
                  <li key={g.id}>
                    <button type="button" className="flex w-full items-center justify-between gap-3 px-3 py-2 text-left text-[13px] hover:bg-surface-2" onClick={() => { set({ entraGroupId: g.id, name: v.name || g.displayName }); setEntraQ('') }}>
                      <span className="font-medium">{g.displayName}</span>
                      <span className="truncate font-mono text-[11.5px] text-muted">{g.id}</span>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}

        <div className="sm:col-span-2">
          <div className="mb-1.5 flex items-center justify-between gap-3">
            <span className="text-[13px] font-medium">{t('groups.field.members')}</span>
            <div className="relative w-52">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted" aria-hidden />
              <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('users.search')} className="h-8 pl-8 text-[13px]" />
            </div>
          </div>
          <div className="max-h-56 overflow-y-auto rounded-md border border-border">
            {allUsers.length === 0 && <p className="px-3 py-3 text-[13px] text-muted">{t('groups.noUsers')}</p>}
            {allUsers.map((u) => {
              const viaEntra = synced.some((m) => m.userId === u.id)
              return (
                <div key={u.id} className="flex items-center gap-3 border-b border-border px-3 py-2 last:border-0">
                  <Checkbox
                    checked={viaEntra || sel.includes(u.id)}
                    disabled={viaEntra}
                    onChange={(on) => setMembers(on ? [...sel, u.id] : sel.filter((x) => x !== u.id))}
                    label={<span className="sr-only">{u.username}</span>}
                  />
                  <Avatar name={u.displayName || u.username} />
                  <div className="min-w-0 flex-1 text-[13px]">
                    <div className="truncate font-medium">{u.displayName || u.username}</div>
                    <div className="truncate text-[12px] text-muted">{u.username}</div>
                  </div>
                  {viaEntra && <Badge tone="info">{t('groups.viaEntra')}</Badge>}
                </div>
              )
            })}
          </div>
        </div>
      </div>
      <div className="mt-4"><ErrorNote error={save.error ?? del.error} /></div>
    </Modal>
  )
}
