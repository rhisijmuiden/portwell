import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, KeyRound, Link2, Pencil, Plus, Search, Send, ShieldCheck, Trash2, UserPlus, Users as UsersIcon } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Avatar, Checkbox, ConfirmButton, CopyField, EmptyState, ErrorNote, Field, Input, Modal, PermBadges, Select, StatusDot, Table, Td, Textarea, Th, Toggle } from '../components/form'
import { BandwidthFields, rateLabel } from '../components/Bandwidth'
import { UserTwoFactor } from '../components/TwoFactor'
import { secApi, type Bandwidth } from '../lib/security'
import { MicrosoftLogo } from './Login'
import { Badge, Button, Card, PageHeader } from '../components/ui'
import { api, mailApi, type Group, type ShareAccess, type UserFolderInput, type UserInput, type UserView } from '../lib/api'
import { UserFoldersEditor } from './UserFolders'
import { UserGrantsEditor, type UserGrantInput } from './UserGrants'
import { formatDate, relativeTime } from '../lib/format'

const empty: UserInput = { username: '', email: '', displayName: '', source: 'local', isAdmin: false, disabled: false, password: '', groupIds: [] }

export function Users() {
  const { t, i18n } = useTranslation()
  const users = useQuery({ queryKey: ['users'], queryFn: api.users, refetchInterval: 30_000 })
  const groups = useQuery({ queryKey: ['groups'], queryFn: api.groups })
  const [q, setQ] = useState('')
  const [editing, setEditing] = useState<UserView | 'new' | null>(null)
  const [invite, setInvite] = useState<UserView | null>(null)
  const [creds, setCreds] = useState<UserView | null>(null)

  const list = useMemo(() => {
    const s = q.trim().toLowerCase()
    return (users.data ?? []).filter((u) => !s || u.username.includes(s) || u.displayName.toLowerCase().includes(s) || u.email.includes(s))
  }, [users.data, q])

  return (
    <>
      <PageHeader
        title={t('users.title')}
        description={t('users.desc')}
        actions={<Button variant="primary" icon={<UserPlus className="size-4" />} onClick={() => setEditing('new')}>{t('users.add')}</Button>}
      />
      <Card>
        <div className="flex items-center gap-3 border-b border-border px-5 py-3">
          <div className="relative w-full max-w-xs">
            <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" aria-hidden />
            <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('users.search')} className="pl-9" aria-label={t('users.search')} />
          </div>
          <span className="ml-auto text-[13px] text-muted">{t('users.count', { count: users.data?.length ?? 0 })}</span>
        </div>
        <ErrorNote error={users.error} />
        {users.data && list.length === 0 ? (
          <EmptyState
            icon={<UsersIcon className="size-6" />}
            title={q ? t('users.noMatch') : t('users.empty')}
            description={q ? undefined : t('users.emptyDesc')}
            action={!q && <Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>{t('users.add')}</Button>}
          />
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>{t('users.col.user')}</Th>
                <Th>{t('users.col.signIn')}</Th>
                <Th>{t('users.col.groups')}</Th>
                <Th>{t('users.col.lastLogin')}</Th>
                <Th className="w-0" />
              </tr>
            </thead>
            <tbody>
              {list.map((u) => (
                <tr key={u.id} className="group hover:bg-surface-2/60">
                  <Td>
                    <div className="flex items-center gap-3">
                      <Avatar name={u.displayName || u.username} />
                      <div className="min-w-0">
                        <div className="flex items-center gap-2 font-medium">
                          <span className="truncate">{u.displayName || u.username}</span>
                          {u.effectiveAdmin && <Badge tone="accent"><ShieldCheck className="size-3" />{t('users.admin')}</Badge>}
                          {u.disabled && <Badge tone="danger">{t('users.disabled')}</Badge>}
                          {u.online > 0 && <span title={t('users.online', { count: u.online })}><StatusDot tone="success" /></span>}
                        </div>
                        <div className="truncate text-[12.5px] text-muted">{u.username}</div>
                      </div>
                    </div>
                  </Td>
                  <Td>
                    {u.source === 'entra' ? (
                      <span className="inline-flex items-center gap-1.5 text-[13px]"><MicrosoftLogo className="size-3.5" />Microsoft 365</span>
                    ) : (
                      <span className="text-[13px]">{t('users.local')}{!u.hasPassword && <Badge tone="warning" className="ml-2">{t('users.noPassword')}</Badge>}{u.mfa && <Badge tone="success" className="ml-2">2FA</Badge>}</span>
                    )}
                  </Td>
                  <Td>
                    <div className="flex flex-wrap gap-1">
                      {u.groups.length === 0 && <span className="text-[13px] text-muted">—</span>}
                      {u.groups.map((g) => <Badge key={g.id}>{g.name}</Badge>)}
                    </div>
                  </Td>
                  <Td className="text-[13px] whitespace-nowrap text-muted">
                    {u.lastLoginAt ? <span title={formatDate(u.lastLoginAt, i18n.language)}>{relativeTime(u.lastLoginAt, i18n.language, t)}</span> : t('users.never')}
                  </Td>
                  <Td>
                    <div className="flex justify-end gap-1">
                      <Button size="sm" variant="ghost" icon={<Link2 className="size-4" />} onClick={() => setInvite(u)} title={t('users.invite')}>
                        <span className="sr-only">{t('users.invite')}</span>
                      </Button>
                      <Button size="sm" variant="ghost" icon={<KeyRound className="size-4" />} onClick={() => setCreds(u)} title={t('users.credentials')}>
                        <span className="sr-only">{t('users.credentials')}</span>
                      </Button>
                      <Button size="sm" variant="ghost" icon={<Pencil className="size-4" />} onClick={() => setEditing(u)} title={t('common.edit')}>
                        <span className="sr-only">{t('common.edit')}</span>
                      </Button>
                    </div>
                  </Td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>
      {editing && <UserModal user={editing === 'new' ? null : editing} groups={groups.data ?? []} onClose={() => setEditing(null)} />}
      {invite && <InviteModal user={invite} onClose={() => setInvite(null)} />}
      {creds && <CredentialsModal user={creds} onClose={() => setCreds(null)} />}
    </>
  )
}

function UserModal({ user, groups, onClose }: { user: UserView | null; groups: Group[]; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const manualGroups = groups.filter((g) => !g.entraGroupId)
  const [v, setV] = useState<UserInput>(() =>
    user
      ? { username: user.username, email: user.email, displayName: user.displayName, source: user.source, isAdmin: user.isAdmin, disabled: user.disabled, windowsAccount: user.windowsAccount, groupIds: user.groups.map((g) => g.id).filter((id) => manualGroups.some((g) => g.id === id)) }
      : empty,
  )
  const [newPassword, setNewPassword] = useState('')
  const info = useQuery({ queryKey: ['info'], queryFn: api.info })
  const set = (p: Partial<UserInput>) => setV((o) => ({ ...o, ...p }))
  const savedFolders = useQuery({ queryKey: ['user-folders', user?.id], queryFn: () => api.userFolders(user!.id), enabled: !!user })
  const [folders, setFolders] = useState<UserFolderInput[] | null>(null)
  const [bw, setBw] = useState<Bandwidth | null>(null)
  useEffect(() => {
    if (folders === null && savedFolders.data) {
      setFolders(savedFolders.data.map((f) => ({ id: f.id, name: f.name, backendId: f.backendId, path: f.path, permissions: f.permissions })))
    }
  }, [folders, savedFolders.data])
  const folderList = folders ?? []
  // Rights per share set for this user; null until loaded or unchanged.
  const savedGrants = useQuery({ queryKey: ['user-grants', user?.id], queryFn: () => api.userGrants(user!.id), enabled: !!user })
  const [grants, setGrants] = useState<UserGrantInput[] | null>(null)
  const [grantsDirty, setGrantsDirty] = useState(false)
  useEffect(() => {
    if (grants === null && savedGrants.data) setGrants(savedGrants.data.map((g) => ({ shareId: g.shareId, permissions: g.permissions })))
  }, [grants, savedGrants.data])
  const grantList = grants ?? []
  const memberOf = [...new Set([...(user?.groups.map((g) => g.id) ?? []), ...v.groupIds])]
  const foldersValid = folderList.every((f) => f.name.trim() && f.path.trim() && f.backendId && f.permissions.includes('list'))
  // When a new user was created but saving the folders failed, the next
  // save updates that user instead of creating it again.
  const [createdId, setCreatedId] = useState<string | null>(null)
  const done = () => {
    qc.invalidateQueries({ queryKey: ['users'] })
    qc.invalidateQueries({ queryKey: ['groups'] })
    qc.invalidateQueries({ queryKey: ['user-access'] })
    qc.invalidateQueries({ queryKey: ['user-folders'] })
    qc.invalidateQueries({ queryKey: ['user-grants'] })
    qc.invalidateQueries({ queryKey: ['shares'] })
    qc.invalidateQueries({ queryKey: ['user-bandwidth'] })
    onClose()
  }
  const save = useMutation({
    mutationFn: async () => {
      const body = { ...v, password: v.source === 'local' ? v.password : '' }
      let id = user?.id ?? createdId
      let r: UserView
      if (!id) {
        r = await api.createUser(body)
        id = r.id
        setCreatedId(id)
      } else {
        r = await api.updateUser(id, { ...body, password: undefined })
        if (newPassword) await api.setUserPassword(id, newPassword)
      }
      if (folders !== null) await api.setUserFolders(id, folderList)
      if (grantsDirty) await api.setUserGrants(id, grantList)
      if (bw !== null) await secApi.setUserBandwidth(id, bw)
      return r
    },
    onSuccess: done,
  })
  const del = useMutation({ mutationFn: () => api.deleteUser(user!.id), onSuccess: done })
  const access = useQuery({ queryKey: ['user-access', user?.id], queryFn: () => api.userAccess(user!.id), enabled: !!user })
  const savedBw = useQuery({ queryKey: ['user-bandwidth', user?.id], queryFn: () => secApi.userBandwidth(user!.id), enabled: !!user })

  return (
    <Modal
      open
      onClose={onClose}
      wide
      title={user ? t('users.edit') : t('users.add')}
      description={user ? user.username : t('users.addDesc')}
      footer={
        <>
          {user && <div className="mr-auto"><ConfirmButton icon={<Trash2 className="size-4" />} loading={del.isPending} onConfirm={() => del.mutate()}>{t('common.delete')}</ConfirmButton></div>}
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant="primary" loading={save.isPending} disabled={!v.username.trim() || !foldersValid} onClick={() => save.mutate()}>{t('common.save')}</Button>
        </>
      }
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('users.field.source')} className="sm:col-span-2">
          <div className="grid grid-cols-2 gap-2">
            {(['local', 'entra'] as const).map((s) => (
              <button
                key={s}
                type="button"
                onClick={() => set({ source: s })}
                className={`rounded-lg border px-3 py-2.5 text-left transition-colors ${v.source === s ? 'border-primary bg-primary-soft/60 ring-2 ring-[var(--pw-ring)]' : 'border-border hover:border-border-strong'}`}
              >
                <span className="flex items-center gap-2 text-[13.5px] font-medium">
                  {s === 'entra' && <MicrosoftLogo className="size-3.5" />}
                  {t(`users.source.${s}`)}
                </span>
                <span className="mt-0.5 block text-[12px] text-muted">{t(`users.source.${s}Desc`)}</span>
              </button>
            ))}
          </div>
        </Field>
        <Field label={v.source === 'entra' ? t('users.field.email') : t('users.field.username')} hint={v.source === 'entra' ? t('users.field.entraHint') : t('users.field.usernameHint')}>
          <Input value={v.username} onChange={(e) => set({ username: e.target.value })} autoFocus={!user} />
        </Field>
        <Field label={t('users.field.displayName')}>
          <Input value={v.displayName} onChange={(e) => set({ displayName: e.target.value })} />
        </Field>
        {v.source === 'local' && (
          <Field label={t('users.field.contactEmail')} hint={t('users.field.contactEmailHint')}>
            <Input type="email" value={v.email} onChange={(e) => set({ email: e.target.value })} />
          </Field>
        )}
        {v.source === 'local' && (
          <Field label={user ? t('users.field.newPassword') : t('users.field.password')} hint={t('users.field.passwordHint')}>
            {user ? (
              <Input type="password" autoComplete="new-password" value={newPassword} onChange={(e) => setNewPassword(e.target.value)} />
            ) : (
              <Input type="password" autoComplete="new-password" value={v.password} onChange={(e) => set({ password: e.target.value })} />
            )}
          </Field>
        )}
        {info.data?.build.os === 'windows' && (
          <Field label={t('users.field.windowsAccount')} className="sm:col-span-2" hint={t(v.source === 'entra' ? 'users.field.windowsAccountEntraHint' : 'users.field.windowsAccountHint')}>
            <Input value={v.windowsAccount ?? ''} placeholder="DOMAIN\name" autoComplete="off" spellCheck={false} onChange={(e) => set({ windowsAccount: e.target.value })} />
          </Field>
        )}
        <div className="space-y-3 sm:col-span-2">
          <Toggle checked={v.isAdmin} onChange={(isAdmin) => set({ isAdmin })} label={t('users.field.admin')} description={t('users.field.adminDesc')} />
          <Toggle checked={v.disabled} onChange={(disabled) => set({ disabled })} label={t('users.field.disabled')} description={t('users.field.disabledDesc')} />
        </div>
        <Field label={t('users.field.groups')} className="sm:col-span-2" hint={groups.length > manualGroups.length ? t('users.field.entraGroupsHint') : undefined}>
          {manualGroups.length === 0 ? (
            <p className="text-[13px] text-muted">{t('users.field.noGroups')}</p>
          ) : (
            <div className="flex flex-wrap gap-x-5 gap-y-2">
              {manualGroups.map((g) => (
                <Checkbox
                  key={g.id}
                  checked={v.groupIds.includes(g.id)}
                  onChange={(on) => set({ groupIds: on ? [...v.groupIds, g.id] : v.groupIds.filter((x) => x !== g.id) })}
                  label={g.name}
                />
              ))}
            </div>
          )}
        </Field>
        {user && v.source === 'local' && (
          <div className="sm:col-span-2">
            <UserTwoFactor userId={user.id} enabled={!!user.mfa} onReset={() => qc.invalidateQueries({ queryKey: ['users'] })} />
          </div>
        )}
        <div className="border-t border-border pt-4 sm:col-span-2">
          <div className="mb-1.5 text-[13px] font-medium">{t('bandwidth.userTitle')}</div>
          <p className="mb-3 text-[12.5px] text-muted">
            {t('bandwidth.userHint')}
            {savedBw.data && savedBw.data.source === 'group' && (bw === null || (!bw.upKBps && !bw.downKBps)) && (
              <> {t('bandwidth.fromGroups', { up: rateLabel(savedBw.data.effective.upKBps, t), down: rateLabel(savedBw.data.effective.downKBps, t) })}</>
            )}
          </p>
          <BandwidthFields value={bw ?? savedBw.data?.limit ?? { upKBps: 0, downKBps: 0 }} onChange={setBw} />
        </div>
        <div className="border-t border-border pt-4 sm:col-span-2">
          <UserFoldersEditor username={v.username} value={folderList} onChange={setFolders} />
        </div>
        <div className="border-t border-border pt-4 sm:col-span-2">
          <UserGrantsEditor groupIds={memberOf} value={grantList} onChange={(g) => { setGrants(g); setGrantsDirty(true) }} />
        </div>
        {user && access.data && (
          <div className="sm:col-span-2">
            <div className="mb-1.5 text-[13px] font-medium">{t('users.field.access')}</div>
            {access.data.length === 0 ? (
              <p className="text-[13px] text-muted">{t('users.field.noAccess')}</p>
            ) : (
              <ul className="divide-y divide-border rounded-md border border-border">
                {access.data.map((a) => (
                  <li key={a.id} className="flex items-center justify-between gap-3 px-3 py-2 text-[13px]">
                    <span className="flex min-w-0 items-center gap-2">
                      <span className="truncate font-medium">{a.name}</span>
                      <AccessSource access={a} />
                    </span>
                    <PermBadges perms={a.permissions} />
                  </li>
                ))}
              </ul>
            )}
            <p className="mt-1.5 text-[12px] text-muted">{t('users.field.accessHint')}</p>
          </div>
        )}
      </div>
      <div className="mt-4"><ErrorNote error={save.error ?? del.error} /></div>
    </Modal>
  )
}

function AccessSource({ access }: { access: ShareAccess }) {
  const { t } = useTranslation()
  if (access.source === 'folder') return <Badge tone="accent">{t('users.via.folder')}</Badge>
  if (access.source === 'user') return <Badge>{t('users.via.user')}</Badge>
  return <span className="truncate text-[12px] text-muted">{t('users.via.group', { groups: (access.groups ?? []).join(', ') })}</span>
}

function InviteModal({ user, onClose }: { user: UserView; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const status = useQuery({ queryKey: ['mail-status'], queryFn: mailApi.status })
  const mailOn = !!status.data?.enabled
  const [hours, setHours] = useState(72)
  const [send, setSend] = useState(true)
  const [purpose, setPurpose] = useState<'invite' | 'reset'>(user.lastLoginAt ? 'reset' : 'invite')
  const [message, setMessage] = useState('')
  const [lang, setLang] = useState(i18n.language.startsWith('nl') ? 'nl' : 'en')
  useEffect(() => {
    if (status.data?.language) setLang(status.data.language)
  }, [status.data?.language])
  const doSend = mailOn && send && !!user.email
  const create = useMutation({ mutationFn: () => mailApi.invite(user.id, { hours, send: doSend, lang, message, purpose }) })
  const r = create.data
  const entra = user.source === 'entra'
  return (
    <Modal
      open
      onClose={onClose}
      title={entra ? t('users.inviteEntraTitle') : t('users.inviteTitle')}
      description={`${user.displayName || user.username}${user.email ? ` · ${user.email}` : ''}`}
      footer={
        r ? (
          <Button onClick={onClose}>{t('common.close')}</Button>
        ) : (
          <>
            <Button onClick={onClose}>{t('common.cancel')}</Button>
            <Button variant="primary" loading={create.isPending} onClick={() => create.mutate()} icon={doSend ? <Send className="size-4" /> : <Link2 className="size-4" />}>
              {doSend ? t('users.sendInvite') : entra ? t('users.showAddress') : t('users.createLink')}
            </Button>
          </>
        )
      }
    >
      {!r ? (
        <div className="space-y-4">
          <p className="text-[13.5px] text-muted">{entra ? t('users.inviteEntra') : t('users.inviteDesc')}</p>
          {!entra && (
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t('users.invitePurpose')}>
                <Select value={purpose} onChange={(e) => setPurpose(e.target.value as 'invite' | 'reset')}>
                  <option value="invite">{t('users.purposeInvite')}</option>
                  <option value="reset">{t('users.purposeReset')}</option>
                </Select>
              </Field>
              <Field label={t('users.inviteValid')}>
                <Select value={hours} onChange={(e) => setHours(Number(e.target.value))}>
                  {[24, 72, 168, 336].map((h) => <option key={h} value={h}>{t('users.hours', { count: h })}</option>)}
                </Select>
              </Field>
            </div>
          )}
          {mailOn ? (
            user.email ? (
              <div className="space-y-4 rounded-lg border border-border bg-surface-2/50 p-4">
                <Toggle checked={send} onChange={setSend} label={t('users.mailIt', { email: user.email })} description={t('users.mailItDesc')} />
                {send && (
                  <>
                    <Field label={t('users.personalMessage')} hint={t('storage.field.optional')}>
                      <Textarea value={message} onChange={(e) => setMessage(e.target.value)} maxLength={2000} className="min-h-16" />
                    </Field>
                    <Field label={t('sendLink.language')}>
                      <Select value={lang} onChange={(e) => setLang(e.target.value)}><option value="en">English</option><option value="nl">Nederlands</option></Select>
                    </Field>
                  </>
                )}
              </div>
            ) : (
              <p className="rounded-md bg-warning-soft px-3 py-2 text-[12.5px] text-warning">{t('users.noEmail')}</p>
            )
          ) : (
            <p className="rounded-md bg-info-soft px-3 py-2 text-[12.5px] text-info">{t('users.mailOff')} <a href="/mail" className="font-medium underline">{t('nav.mail')}</a></p>
          )}
          <ErrorNote error={create.error} />
        </div>
      ) : (
        <div className="space-y-4">
          {r.sent === true && <p className="flex items-center gap-2 rounded-md bg-success-soft px-3 py-2 text-[13px] text-success"><CheckCircle2 className="size-4" />{t('users.inviteSent', { email: user.email })}</p>}
          {r.sent === false && <p className="rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger">{t('users.inviteMailFailed', { error: r.mailError })}</p>}
          <CopyField value={r.url} />
          {r.expiresAt && <p className="text-[12.5px] text-muted">{t('users.expires', { date: formatDate(r.expiresAt, i18n.language) })}</p>}
        </div>
      )}
    </Modal>
  )
}

function CredentialsModal({ user, onClose }: { user: UserView; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const key = ['user-creds', user.id]
  const creds = useQuery({ queryKey: key, queryFn: () => api.userCredentials(user.id) })
  const revokeAP = useMutation({ mutationFn: (id: string) => api.revokeUserAppPassword(user.id, id), onSuccess: () => qc.invalidateQueries({ queryKey: key }) })
  const revokeKey = useMutation({ mutationFn: (id: string) => api.revokeUserSSHKey(user.id, id), onSuccess: () => qc.invalidateQueries({ queryKey: key }) })
  const d = creds.data
  return (
    <Modal open onClose={onClose} wide title={t('users.credentials')} description={t('users.credentialsDesc', { name: user.displayName || user.username })} footer={<Button onClick={onClose}>{t('common.close')}</Button>}>
      <h3 className="text-[13px] font-semibold">{t('account.appPasswords')}</h3>
      {d && d.appPasswords.length === 0 && <p className="mt-1 text-[13px] text-muted">{t('account.noAppPasswords')}</p>}
      <ul className="mt-2 divide-y divide-border">
        {d?.appPasswords.map((p) => (
          <li key={p.id} className="flex items-center gap-3 py-2 text-[13px]">
            <div className="min-w-0 flex-1">
              <div className="font-medium">{p.name}</div>
              <div className="text-[12px] text-muted">{p.protocols.length ? p.protocols.join(', ').toUpperCase() : t('account.allProtocols')} · {p.lastUsedAt ? t('account.lastUsed', { time: relativeTime(p.lastUsedAt, i18n.language, t) }) : t('account.neverUsed')}</div>
            </div>
            <ConfirmButton onConfirm={() => revokeAP.mutate(p.id)} confirmLabel={t('account.revokeConfirm')}>{t('account.revoke')}</ConfirmButton>
          </li>
        ))}
      </ul>
      <h3 className="mt-5 text-[13px] font-semibold">{t('account.sshKeys')}</h3>
      {d && d.sshKeys.length === 0 && <p className="mt-1 text-[13px] text-muted">{t('account.noSshKeys')}</p>}
      <ul className="mt-2 divide-y divide-border">
        {d?.sshKeys.map((k) => (
          <li key={k.id} className="flex items-center gap-3 py-2 text-[13px]">
            <div className="min-w-0 flex-1">
              <div className="font-medium">{k.name}</div>
              <div className="truncate font-mono text-[12px] text-muted">{k.fingerprint}</div>
            </div>
            <ConfirmButton onConfirm={() => revokeKey.mutate(k.id)} confirmLabel={t('account.revokeConfirm')}>{t('account.revoke')}</ConfirmButton>
          </li>
        ))}
      </ul>
      <ErrorNote error={creds.error ?? revokeAP.error ?? revokeKey.error} />
    </Modal>
  )
}
