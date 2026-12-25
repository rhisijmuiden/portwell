import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Folder, HardDriveDownload, KeyRound, Laptop, Lock, Plus, Terminal, TriangleAlert } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router'
import { Avatar, Checkbox, ConfirmButton, CopyField, ErrorNote, Field, Input, Modal, PermBadges, Select, Textarea } from '../components/form'
import { Badge, Button, Card, CardHeader, Mono, PageHeader } from '../components/ui'
import { api } from '../lib/api'
import { formatDate, relativeTime } from '../lib/format'
import { MicrosoftLogo } from './Login'
import { DriveDialog } from '../files/DriveDialog'
import { M365Card } from '../components/M365'
import { TwoFactorCard } from '../components/TwoFactor'

export function Account() {
  const { t } = useTranslation()
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const u = me.data?.user
  if (me.data && !u) {
    return (
      <>
        <PageHeader title={t('account.title')} description={t('account.desc')} />
        <Card className="flex items-start gap-3 p-5">
          <TriangleAlert className="mt-0.5 size-5 shrink-0 text-warning" />
          <div>
            <h2 className="font-semibold">{t('account.tokenTitle')}</h2>
            <p className="mt-1 text-[13.5px] text-muted">{t('account.tokenDesc')}</p>
          </div>
        </Card>
      </>
    )
  }
  return (
    <>
      <PageHeader title={t('account.title')} description={t('account.desc')} />
      <ErrorNote error={me.error} />
      {u && me.data && (
        <div className="grid gap-6 xl:grid-cols-5">
          <div className="space-y-6 xl:col-span-3">
            <Card className="p-5">
              <div className="flex items-center gap-4">
                <span className="scale-125"><Avatar name={u.displayName || u.username} /></span>
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2 text-lg font-semibold">
                    {u.displayName || u.username}
                    {me.data.admin && <Badge tone="accent">{t('users.admin')}</Badge>}
                  </div>
                  <div className="text-[13px] text-muted">{u.username}</div>
                </div>
                <div className="ml-auto text-right text-[12.5px] text-muted">
                  {u.source === 'entra' ? <span className="inline-flex items-center gap-1.5"><MicrosoftLogo className="size-3.5" />Microsoft 365</span> : t('users.local')}
                </div>
              </div>
              {me.data.groups && me.data.groups.length > 0 && (
                <div className="mt-4 flex flex-wrap gap-1 border-t border-border pt-4">
                  {me.data.groups.map((g) => <Badge key={g.id}>{g.name}</Badge>)}
                </div>
              )}
            </Card>
            {u.source === 'entra' && <M365Card />}
            <ConnectCard />
            <AppPasswords />
            <SSHKeys />
          </div>
          <div className="space-y-6 xl:col-span-2">
            <MyShares />
            {u.source === 'local' && <ChangePassword hasPassword={!!me.data.hasPassword} />}
            {u.source === 'local' && <TwoFactorCard />}
          </div>
        </div>
      )}
    </>
  )
}

function ConnectCard() {
  const { t } = useTranslation()
  // ?drive=1 reopens the dialog after signing in with Microsoft.
  const [q, setQ] = useSearchParams()
  const [drive, setDrive] = useState(q.has('drive'))
  const closeDrive = () => {
    setDrive(false)
    if (q.has('drive')) setQ({}, { replace: true })
  }
  const c = useQuery({ queryKey: ['connection-info'], queryFn: api.connectionInfo })
  const d = c.data
  if (!d) return null
  const rows: { label: string; value: string }[] = []
  if (d.ftp.enabled) rows.push({ label: d.ftp.tls === 'off' ? 'FTP' : t('account.ftpTls'), value: `${d.host}:${d.ftp.port}` })
  if (d.ftp.implicitEnabled) rows.push({ label: t('account.ftpsImplicit'), value: `${d.host}:${d.ftp.implicitPort}` })
  if (d.sftp.enabled) rows.push({ label: d.sftp.scp ? 'SFTP / SCP' : 'SFTP', value: `sftp://${d.username}@${d.host}:${d.sftp.port}` })
  if (d.webdav.enabled) rows.push({ label: 'WebDAV', value: d.webdav.url })
  return (
    <Card>
      <CardHeader
        icon={<Laptop className="size-4" />}
        title={t('account.connect')}
        description={t('account.connectDesc', { username: d.username })}
        action={d.webdav.enabled ? <Button size="sm" icon={<HardDriveDownload className="size-4" />} onClick={() => setDrive(true)}>{t('files.mapDrive')}</Button> : undefined}
      />
      <DriveDialog open={drive} onClose={closeDrive} />
      <div className="space-y-3 p-5">
        {rows.map((r) => (
          <div key={r.label} className="grid items-center gap-1.5 sm:grid-cols-[140px_1fr]">
            <span className="text-[13px] font-medium">{r.label}</span>
            <CopyField value={r.value} />
          </div>
        ))}
        {d.webdav.enabled && d.webdav.windowsPath && (
          <div className="rounded-md border border-border bg-surface-2 p-4">
            <h3 className="text-[13px] font-semibold">{t('account.windowsTitle')}</h3>
            <ol className="mt-2 list-decimal space-y-1 pl-5 text-[13px] text-muted">
              {(t('account.windowsSteps', { returnObjects: true }) as string[]).map((s) => <li key={s}>{s}</li>)}
            </ol>
            <div className="mt-3"><CopyField value={d.webdav.windowsPath} /></div>
          </div>
        )}
        <p className="text-[12.5px] text-muted">{d.accountPasswordAllowed ? t('account.passwordAllowed') : t('account.appPasswordNeeded')}</p>
      </div>
    </Card>
  )
}

const protocolChoices = ['ftp', 'sftp', 'webdav'] as const

function AppPasswords() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const list = useQuery({ queryKey: ['app-passwords'], queryFn: api.appPasswords })
  const del = useMutation({ mutationFn: api.deleteAppPassword, onSuccess: () => qc.invalidateQueries({ queryKey: ['app-passwords'] }) })
  const [open, setOpen] = useState(false)
  return (
    <Card>
      <CardHeader
        icon={<KeyRound className="size-4" />}
        title={t('account.appPasswords')}
        description={t('account.appPasswordsDesc')}
        action={<Button size="sm" icon={<Plus className="size-4" />} onClick={() => setOpen(true)}>{t('account.newAppPassword')}</Button>}
      />
      <ul className="divide-y divide-border">
        {list.data?.length === 0 && <li className="px-5 py-4 text-[13px] text-muted">{t('account.noAppPasswords')}</li>}
        {list.data?.map((p) => (
          <li key={p.id} className="flex items-center gap-3 px-5 py-3">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2 text-[13.5px] font-medium">
                {p.name}
                {p.linked && <Badge><MicrosoftLogo className="size-3" />{t('m365.linked')}</Badge>}
              </div>
              <div className="text-[12px] text-muted">
                {p.protocols.length ? p.protocols.join(', ').toUpperCase() : t('account.allProtocols')}
                {' · '}
                {p.lastUsedAt ? t('account.lastUsed', { time: relativeTime(p.lastUsedAt, i18n.language, t) }) : t('account.neverUsed')}
                {p.expiresAt && ` · ${t('account.expiresOn', { date: formatDate(p.expiresAt, i18n.language) })}`}
              </div>
            </div>
            <ConfirmButton onConfirm={() => del.mutate(p.id)} confirmLabel={t('account.revokeConfirm')}>{t('account.revoke')}</ConfirmButton>
          </li>
        ))}
      </ul>
      {open && <NewAppPassword onClose={() => setOpen(false)} />}
    </Card>
  )
}

function NewAppPassword({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [name, setName] = useState('')
  const [protos, setProtos] = useState<string[]>([])
  const [days, setDays] = useState(0)
  const create = useMutation({
    mutationFn: () => api.createAppPassword(name.trim(), protos, days ? new Date(Date.now() + days * 86400_000).toISOString() : null),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['app-passwords'] }),
  })
  const r = create.data
  return (
    <Modal
      open
      onClose={onClose}
      title={t('account.newAppPassword')}
      description={t('account.newAppPasswordDesc')}
      footer={
        r ? (
          <Button variant="primary" onClick={onClose}>{t('account.done')}</Button>
        ) : (
          <>
            <Button onClick={onClose}>{t('common.cancel')}</Button>
            <Button variant="primary" loading={create.isPending} disabled={!name.trim()} onClick={() => create.mutate()}>{t('account.create')}</Button>
          </>
        )
      }
    >
      {r ? (
        <div className="space-y-3">
          <p className="rounded-md bg-warning-soft px-3 py-2 text-[13px] text-warning">{t('account.copyNow')}</p>
          <Field label={t('login.username')}><CopyField value={r.username} /></Field>
          <Field label={t('login.password')}><CopyField value={r.password} /></Field>
        </div>
      ) : (
        <div className="space-y-4">
          <Field label={t('account.field.name')} hint={t('account.field.nameHint')}>
            <Input value={name} onChange={(e) => setName(e.target.value)} autoFocus placeholder="FileZilla laptop" />
          </Field>
          <Field label={t('account.field.protocols')} hint={t('account.field.protocolsHint')}>
            <div className="flex gap-5">
              {protocolChoices.map((p) => (
                <Checkbox key={p} checked={protos.includes(p)} onChange={(on) => setProtos(on ? [...protos, p] : protos.filter((x) => x !== p))} label={p.toUpperCase()} />
              ))}
            </div>
          </Field>
          <Field label={t('account.field.expires')}>
            <Select value={days} onChange={(e) => setDays(Number(e.target.value))}>
              <option value={0}>{t('account.never')}</option>
              {[30, 90, 365].map((d) => <option key={d} value={d}>{t('account.days', { count: d })}</option>)}
            </Select>
          </Field>
          <ErrorNote error={create.error} />
        </div>
      )}
    </Modal>
  )
}

function SSHKeys() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const list = useQuery({ queryKey: ['ssh-keys'], queryFn: api.sshKeys })
  const del = useMutation({ mutationFn: api.deleteSSHKey, onSuccess: () => qc.invalidateQueries({ queryKey: ['ssh-keys'] }) })
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const [key, setKey] = useState('')
  const add = useMutation({
    mutationFn: () => api.addSSHKey(name.trim(), key.trim()),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['ssh-keys'] })
      setOpen(false)
      setName('')
      setKey('')
    },
  })
  return (
    <Card>
      <CardHeader
        icon={<Terminal className="size-4" />}
        title={t('account.sshKeys')}
        description={t('account.sshKeysDesc')}
        action={<Button size="sm" icon={<Plus className="size-4" />} onClick={() => setOpen(true)}>{t('account.addKey')}</Button>}
      />
      <ul className="divide-y divide-border">
        {list.data?.length === 0 && <li className="px-5 py-4 text-[13px] text-muted">{t('account.noSshKeys')}</li>}
        {list.data?.map((k) => (
          <li key={k.id} className="flex items-center gap-3 px-5 py-3">
            <div className="min-w-0 flex-1">
              <div className="text-[13.5px] font-medium">{k.name}</div>
              <Mono className="block truncate text-muted">{k.fingerprint}</Mono>
              <div className="text-[12px] text-muted">{k.lastUsedAt ? t('account.lastUsed', { time: relativeTime(k.lastUsedAt, i18n.language, t) }) : t('account.neverUsed')}</div>
            </div>
            <ConfirmButton onConfirm={() => del.mutate(k.id)} confirmLabel={t('account.revokeConfirm')}>{t('account.revoke')}</ConfirmButton>
          </li>
        ))}
      </ul>
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={t('account.addKey')}
        description={t('account.addKeyDesc')}
        footer={
          <>
            <Button onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
            <Button variant="primary" loading={add.isPending} disabled={!key.trim()} onClick={() => add.mutate()}>{t('account.addKey')}</Button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label={t('account.field.name')}>
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="Laptop" />
          </Field>
          <Field label={t('account.field.publicKey')} hint={t('account.field.publicKeyHint')}>
            <Textarea value={key} onChange={(e) => setKey(e.target.value)} placeholder="ssh-ed25519 AAAAC3… user@laptop" className="font-mono text-[12px]" />
          </Field>
          <ErrorNote error={add.error} />
        </div>
      </Modal>
    </Card>
  )
}

function MyShares() {
  const { t } = useTranslation()
  const shares = useQuery({ queryKey: ['my-shares'], queryFn: api.myShares })
  return (
    <Card>
      <CardHeader icon={<Folder className="size-4" />} title={t('account.shares')} description={t('account.sharesDesc')} />
      <ul className="divide-y divide-border">
        {shares.data?.length === 0 && <li className="px-5 py-4 text-[13px] text-muted">{t('account.noShares')}</li>}
        {shares.data?.map((s) => (
          <li key={s.id} className="flex items-center justify-between gap-3 px-5 py-3">
            <div className="min-w-0">
              <div className="text-[13.5px] font-medium">/{s.name}</div>
              {s.description && <div className="truncate text-[12px] text-muted">{s.description}</div>}
            </div>
            <PermBadges perms={s.permissions} />
          </li>
        ))}
      </ul>
    </Card>
  )
}

function ChangePassword({ hasPassword }: { hasPassword: boolean }) {
  const { t } = useTranslation()
  const [cur, setCur] = useState('')
  const [next, setNext] = useState('')
  const [rep, setRep] = useState('')
  const change = useMutation({
    mutationFn: () => api.changePassword(cur, next),
    onSuccess: () => {
      setCur('')
      setNext('')
      setRep('')
    },
  })
  return (
    <Card>
      <CardHeader icon={<Lock className="size-4" />} title={t('account.password')} description={t('account.passwordRules')} />
      <form
        className="space-y-3 p-5"
        onSubmit={(e) => {
          e.preventDefault()
          change.mutate()
        }}
      >
        {hasPassword && (
          <Field label={t('account.current')}>
            <Input type="password" autoComplete="current-password" value={cur} onChange={(e) => setCur(e.target.value)} />
          </Field>
        )}
        <Field label={t('account.new')}>
          <Input type="password" autoComplete="new-password" value={next} onChange={(e) => setNext(e.target.value)} />
        </Field>
        <Field label={t('invite.repeat')} error={rep && rep !== next ? t('invite.mismatch') : undefined}>
          <Input type="password" autoComplete="new-password" value={rep} onChange={(e) => setRep(e.target.value)} />
        </Field>
        <ErrorNote error={change.error} />
        {change.isSuccess && <p className="text-[13px] text-success">{t('account.passwordChanged')}</p>}
        <div className="flex justify-end">
          <Button type="submit" variant="primary" loading={change.isPending} disabled={!next || next !== rep}>{t('account.changePassword')}</Button>
        </div>
      </form>
    </Card>
  )
}
