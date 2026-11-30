import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { CheckCircle2, FileText, ImageUp, KeyRound, ListChecks, Mail as MailIcon, Palette, Send, Server, ShieldCheck, Trash2, XCircle } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { CopyField, EmptyState, ErrorNote, Field, Input, Select, StatusDot, Table, Td, Textarea, Th, Toggle } from '../components/form'
import { Badge, Button, Card, CardHeader, PageHeader, Tabs } from '../components/ui'
import { mailApi, type Branding, type MailSettings, type MailTemplate, type MailView } from '../lib/api'
import { formatDate } from '../lib/format'

type Tab = 'server' | 'templates' | 'log'

function strip(v: MailView): MailSettings {
  return {
    enabled: v.enabled, host: v.host, port: v.port, security: v.security, auth: v.auth, username: v.username, password: v.password ?? '',
    oauth2: { ...v.oauth2 }, fromAddress: v.fromAddress, fromName: v.fromName, replyTo: v.replyTo, heloName: v.heloName,
    skipTlsVerify: v.skipTlsVerify, timeoutSeconds: v.timeoutSeconds, language: v.language, dkim: { ...v.dkim }, branding: { ...v.branding },
  }
}

export function Mail() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['mail'], queryFn: mailApi.get })
  const [s, setS] = useState<MailSettings | null>(null)
  const [tab, setTab] = useState<Tab>('server')
  useEffect(() => {
    if (q.data) setS(strip(q.data))
  }, [q.data])
  const save = useMutation({ mutationFn: mailApi.save, onSuccess: (d) => qc.setQueryData(['mail'], d) })
  const dirty = !!s && !!q.data && JSON.stringify(s) !== JSON.stringify(strip(q.data))
  const set = (p: Partial<MailSettings>) => setS((o) => (o ? { ...o, ...p } : o))
  const v = q.data
  return (
    <>
      <PageHeader
        title={t('mail.title')}
        description={t('mail.desc')}
        actions={
          <div className="flex items-center gap-3">
            {v && (v.enabled ? <Badge tone="success"><StatusDot tone="success" />{t('mail.active')}</Badge> : <Badge tone="warning">{t('mail.inactive')}</Badge>)}
            {dirty && <Button onClick={() => q.data && setS(strip(q.data))}>{t('common.cancel')}</Button>}
            <Button variant="primary" disabled={!dirty} loading={save.isPending} onClick={() => s && save.mutate(s)}>{t('common.save')}</Button>
          </div>
        }
      />
      <Tabs
        value={tab}
        onChange={setTab}
        items={[
          { key: 'server', label: t('mail.tabs.server'), icon: <Server className="size-4" /> },
          { key: 'templates', label: t('mail.tabs.templates'), icon: <Palette className="size-4" /> },
          { key: 'log', label: t('mail.tabs.log'), icon: <ListChecks className="size-4" /> },
        ]}
      />
      <ErrorNote error={q.error ?? save.error} />
      {save.isSuccess && !dirty && <p className="mb-4 text-[13px] text-success">{t('settings.saved')}</p>}
      {s && v && tab === 'server' && <ServerTab s={s} v={v} set={set} />}
      {s && v && tab === 'templates' && <TemplatesTab s={s} v={v} setBranding={(b) => set({ branding: { ...s.branding, ...b } })} />}
      {tab === 'log' && <LogTab />}
    </>
  )
}

const presets = {
  m365: { host: 'smtp.office365.com', port: 587, security: 'starttls', auth: 'login' },
  m365oauth: { host: 'smtp.office365.com', port: 587, security: 'starttls', auth: 'xoauth2', oauth2: { provider: 'microsoft', flow: 'client_credentials' } },
  gmail: { host: 'smtp.gmail.com', port: 587, security: 'starttls', auth: 'plain' },
  smtps: { port: 465, security: 'tls', auth: 'auto' },
  relay: { port: 25, security: 'none', auth: 'none' },
} as const

function Section({ title, children, icon }: { title: string; children: ReactNode; icon?: ReactNode }) {
  return (
    <div className="space-y-4 border-t border-border px-5 py-5 first:border-t-0">
      <h3 className="flex items-center gap-2 text-[12.5px] font-semibold tracking-wide text-muted uppercase">{icon}{title}</h3>
      {children}
    </div>
  )
}

function ServerTab({ s, v, set }: { s: MailSettings; v: MailView; set: (p: Partial<MailSettings>) => void }) {
  const { t } = useTranslation()
  const o = s.oauth2
  const setO = (p: Partial<MailSettings['oauth2']>) => set({ oauth2: { ...o, ...p } })
  const row = (c: ReactNode) => <div className="grid gap-4 sm:grid-cols-2">{c}</div>
  const kept = (has: boolean, val?: string) => (has && val === '********' ? t('mail.secretKept') : undefined)
  return (
    <div className="grid gap-6 xl:grid-cols-5">
      <Card className="xl:col-span-3">
        <CardHeader icon={<Server className="size-4" />} title={t('mail.server.title')} description={t('mail.server.desc')} />
        <Section title={t('mail.server.connection')}>
          <Toggle checked={s.enabled} onChange={(enabled) => set({ enabled })} label={t('mail.server.enabled')} description={t('mail.server.enabledDesc')} />
          <div className="flex flex-wrap gap-2">
            <span className="self-center text-[12.5px] text-muted">{t('mail.presets.label')}</span>
            {(Object.keys(presets) as (keyof typeof presets)[]).map((k) => (
              <button
                key={k}
                type="button"
                onClick={() => {
                  const p = presets[k] as Partial<MailSettings> & { oauth2?: Partial<MailSettings['oauth2']> }
                  set({ ...p, oauth2: { ...o, ...(p.oauth2 ?? {}) } } as Partial<MailSettings>)
                }}
                className="h-7 rounded-full border border-border px-3 text-[12.5px] font-medium text-muted hover:border-primary hover:text-primary"
              >
                {t(`mail.presets.${k}`)}
              </button>
            ))}
          </div>
          <div className="grid gap-4 sm:grid-cols-4">
            <Field label={t('mail.server.host')} className="sm:col-span-2">
              <Input value={s.host} onChange={(e) => set({ host: e.target.value })} placeholder="smtp.example.com" />
            </Field>
            <Field label={t('mail.server.port')}>
              <Input inputMode="numeric" value={s.port || ''} onChange={(e) => set({ port: Number(e.target.value) || 0 })} />
            </Field>
            <Field label={t('mail.server.security')}>
              <Select value={s.security} onChange={(e) => set({ security: e.target.value as MailSettings['security'], port: e.target.value === 'tls' ? 465 : e.target.value === 'starttls' ? 587 : s.port })}>
                <option value="starttls">STARTTLS</option>
                <option value="tls">{t('mail.server.implicitTls')}</option>
                <option value="none">{t('mail.server.noTls')}</option>
              </Select>
            </Field>
          </div>
          {s.security === 'none' && <p className="rounded-md bg-warning-soft px-3 py-2 text-[12.5px] text-warning">{t('mail.server.noTlsWarn')}</p>}
          {s.security !== 'none' && <Toggle checked={s.skipTlsVerify} onChange={(skipTlsVerify) => set({ skipTlsVerify })} label={t('mail.server.skipVerify')} description={t('mail.server.skipVerifyDesc')} />}
        </Section>

        <Section title={t('mail.auth.title')} icon={<KeyRound className="size-3.5" />}>
          <Field label={t('mail.auth.method')}>
            <Select value={s.auth} onChange={(e) => set({ auth: e.target.value as MailSettings['auth'] })}>
              {(['auto', 'plain', 'login', 'cram-md5', 'scram-sha-256', 'xoauth2', 'none'] as const).map((a) => <option key={a} value={a}>{t(`mail.auth.methods.${a}`)}</option>)}
            </Select>
          </Field>
          {s.auth !== 'none' &&
            row(
              <>
                <Field label={t('mail.auth.username')} hint={s.auth === 'xoauth2' ? t('mail.auth.usernameOauth') : undefined}>
                  <Input value={s.username} onChange={(e) => set({ username: e.target.value })} autoComplete="off" />
                </Field>
                {s.auth !== 'xoauth2' && (
                  <Field label={t('mail.auth.password')} hint={kept(v.hasPassword, s.password) ?? t('mail.auth.passwordHint')}>
                    <Input type="password" value={s.password ?? ''} onChange={(e) => set({ password: e.target.value })} autoComplete="new-password" />
                  </Field>
                )}
              </>,
            )}
          {s.auth === 'xoauth2' && (
            <div className="space-y-4 rounded-lg border border-border bg-surface-2/50 p-4">
              {row(
                <>
                  <Field label={t('mail.oauth.provider')}>
                    <Select value={o.provider} onChange={(e) => setO({ provider: e.target.value as typeof o.provider, flow: e.target.value === 'microsoft' ? 'client_credentials' : 'refresh_token' })}>
                      <option value="microsoft">Microsoft 365</option>
                      <option value="google">Google Workspace / Gmail</option>
                      <option value="custom">{t('mail.oauth.custom')}</option>
                    </Select>
                  </Field>
                  <Field label={t('mail.oauth.flow')}>
                    <Select value={o.flow} onChange={(e) => setO({ flow: e.target.value as typeof o.flow })}>
                      <option value="client_credentials">{t('mail.oauth.clientCredentials')}</option>
                      <option value="refresh_token">{t('mail.oauth.refreshToken')}</option>
                    </Select>
                  </Field>
                </>,
              )}
              {row(
                <>
                  {o.provider === 'microsoft' && (
                    <Field label={t('mail.oauth.tenant')}>
                      <Input value={o.tenantId ?? ''} onChange={(e) => setO({ tenantId: e.target.value })} placeholder="00000000-0000-…" className="font-mono text-[13px]" />
                    </Field>
                  )}
                  <Field label={t('mail.oauth.clientId')}>
                    <Input value={o.clientId} onChange={(e) => setO({ clientId: e.target.value })} className="font-mono text-[13px]" />
                  </Field>
                  <Field label={t('mail.oauth.clientSecret')} hint={kept(v.hasClientSecret, o.clientSecret)}>
                    <Input type="password" value={o.clientSecret ?? ''} onChange={(e) => setO({ clientSecret: e.target.value })} autoComplete="new-password" />
                  </Field>
                  {o.flow === 'refresh_token' && (
                    <Field label={t('mail.oauth.refreshTokenField')} hint={kept(v.hasRefreshToken, o.refreshToken)}>
                      <Input type="password" value={o.refreshToken ?? ''} onChange={(e) => setO({ refreshToken: e.target.value })} autoComplete="off" />
                    </Field>
                  )}
                </>,
              )}
              {o.provider === 'custom' &&
                row(
                  <>
                    <Field label={t('mail.oauth.tokenUrl')}><Input value={o.tokenUrl ?? ''} onChange={(e) => setO({ tokenUrl: e.target.value })} placeholder="https://…/token" /></Field>
                    <Field label={t('mail.oauth.scope')}><Input value={o.scope ?? ''} onChange={(e) => setO({ scope: e.target.value })} /></Field>
                  </>,
                )}
              <p className="text-[12.5px] text-muted">{t(`mail.oauth.help.${o.provider}`)}</p>
            </div>
          )}
        </Section>

        <Section title={t('mail.sender.title')} icon={<MailIcon className="size-3.5" />}>
          {row(
            <>
              <Field label={t('mail.sender.fromName')}><Input value={s.fromName} onChange={(e) => set({ fromName: e.target.value })} placeholder={s.branding.orgName} /></Field>
              <Field label={t('mail.sender.fromAddress')}><Input type="email" value={s.fromAddress} onChange={(e) => set({ fromAddress: e.target.value })} placeholder="files@example.com" /></Field>
              <Field label={t('mail.sender.replyTo')} hint={t('storage.field.optional')}><Input type="email" value={s.replyTo} onChange={(e) => set({ replyTo: e.target.value })} /></Field>
              <Field label={t('mail.sender.language')} hint={t('mail.sender.languageHint')}>
                <Select value={s.language} onChange={(e) => set({ language: e.target.value as 'en' | 'nl' })}>
                  <option value="en">English</option>
                  <option value="nl">Nederlands</option>
                </Select>
              </Field>
              <Field label={t('mail.sender.helo')} hint={t('mail.sender.heloHint')}><Input value={s.heloName} onChange={(e) => set({ heloName: e.target.value })} placeholder="files.example.com" /></Field>
              <Field label={t('mail.sender.timeout')}><Input inputMode="numeric" value={s.timeoutSeconds || ''} onChange={(e) => set({ timeoutSeconds: Number(e.target.value) || 0 })} /></Field>
            </>,
          )}
        </Section>
      </Card>
      <div className="space-y-6 xl:col-span-2">
        <TestCard s={s} />
        <DKIMCard s={s} v={v} set={set} />
      </div>
    </div>
  )
}

function Outcome({ ok, children }: { ok: boolean; children: ReactNode }) {
  return (
    <div className={clsx('flex items-start gap-2 rounded-md px-3 py-2 text-[12.5px]', ok ? 'bg-success-soft text-success' : 'bg-danger-soft text-danger')}>
      {ok ? <CheckCircle2 className="mt-0.5 size-4 shrink-0" /> : <XCircle className="mt-0.5 size-4 shrink-0" />}
      <span className="break-words">{children}</span>
    </div>
  )
}

function TestCard({ s }: { s: MailSettings }) {
  const { t, i18n } = useTranslation()
  const [to, setTo] = useState('')
  const [lang, setLang] = useState(i18n.language.startsWith('nl') ? 'nl' : 'en')
  const test = useMutation({ mutationFn: () => mailApi.test(s, to, lang) })
  return (
    <Card>
      <CardHeader icon={<Send className="size-4" />} title={t('mail.test.title')} description={t('mail.test.desc')} />
      <div className="space-y-4 p-5">
        <div className="flex gap-2">
          <Input type="email" value={to} onChange={(e) => setTo(e.target.value)} placeholder={t('mail.test.to')} />
          <Select value={lang} onChange={(e) => setLang(e.target.value)} className="w-20"><option value="en">EN</option><option value="nl">NL</option></Select>
        </div>
        <Button variant="primary" className="w-full" icon={<Send className="size-4" />} loading={test.isPending} disabled={!to.includes('@') || !s.host} onClick={() => test.mutate()}>{t('mail.test.send')}</Button>
        {test.data && <Outcome ok={test.data.ok}>{test.data.ok ? t('mail.test.ok', { to }) : test.data.error}</Outcome>}
        <ErrorNote error={test.error} />
      </div>
    </Card>
  )
}

function DKIMCard({ s, v, set }: { s: MailSettings; v: MailView; set: (p: Partial<MailSettings>) => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const domain = s.dkim.domain || s.fromAddress.split('@')[1] || ''
  const gen = useMutation({ mutationFn: () => mailApi.dkim(domain, s.dkim.selector || 'portwell'), onSuccess: (d) => qc.setQueryData(['mail'], d) })
  return (
    <Card>
      <CardHeader icon={<ShieldCheck className="size-4" />} title={t('mail.dkim.title')} description={t('mail.dkim.desc')} />
      <div className="space-y-4 p-5">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('mail.dkim.domain')}><Input value={s.dkim.domain} onChange={(e) => set({ dkim: { ...s.dkim, domain: e.target.value } })} placeholder={domain || 'example.com'} /></Field>
          <Field label={t('mail.dkim.selector')}><Input value={s.dkim.selector} onChange={(e) => set({ dkim: { ...s.dkim, selector: e.target.value } })} /></Field>
        </div>
        {v.hasDkimKey && v.dkimRecordName && (
          <div className="space-y-2">
            <p className="text-[12.5px] text-muted">{t('mail.dkim.dns')}</p>
            <CopyField label={t('mail.dkim.recordName')} value={v.dkimRecordName} />
            <CopyField label={t('mail.dkim.recordValue')} value={v.dkimRecordValue ?? ''} />
            <Toggle checked={s.dkim.enabled} onChange={(enabled) => set({ dkim: { ...s.dkim, enabled } })} label={t('mail.dkim.enable')} description={t('mail.dkim.enableDesc')} />
          </div>
        )}
        <Button icon={<KeyRound className="size-4" />} loading={gen.isPending} disabled={!domain} onClick={() => gen.mutate()}>{v.hasDkimKey ? t('mail.dkim.regenerate') : t('mail.dkim.generate')}</Button>
        <ErrorNote error={gen.error} />
      </div>
    </Card>
  )
}

function TemplatesTab({ s, v, setBranding }: { s: MailSettings; v: MailView; setBranding: (b: Partial<Branding>) => void }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const b = s.branding
  const [tpl, setTpl] = useState<MailTemplate>('invite')
  const [lang, setLang] = useState(i18n.language.startsWith('nl') ? 'nl' : 'en')
  const [debounced, setDebounced] = useState(b)
  const [logoRev, setLogoRev] = useState(0)
  useEffect(() => {
    const h = setTimeout(() => setDebounced(b), 300)
    return () => clearTimeout(h)
  }, [b])
  const preview = useQuery({ queryKey: ['mail-preview', debounced, tpl, lang, logoRev], queryFn: () => mailApi.preview(debounced, tpl, lang), placeholderData: (p) => p })
  const file = useRef<HTMLInputElement>(null)
  const upload = useMutation({
    mutationFn: mailApi.uploadLogo,
    onSuccess: () => {
      setLogoRev((n) => n + 1)
      qc.invalidateQueries({ queryKey: ['mail'] })
    },
  })
  const removeLogo = useMutation({
    mutationFn: mailApi.deleteLogo,
    onSuccess: () => {
      setLogoRev((n) => n + 1)
      qc.invalidateQueries({ queryKey: ['mail'] })
    },
  })
  const srcDoc = useMemo(() => preview.data?.html ?? '', [preview.data])
  const color = (key: 'primaryColor' | 'accentColor') => (
    <Field label={t(`mail.brand.${key}`)}>
      <div className="flex gap-2">
        <input type="color" value={b[key]} onChange={(e) => setBranding({ [key]: e.target.value.toUpperCase() })} className="h-9 w-12 cursor-pointer rounded-md border border-border bg-surface p-1" aria-label={t(`mail.brand.${key}`)} />
        <Input value={b[key]} onChange={(e) => setBranding({ [key]: e.target.value })} className="font-mono text-[13px]" maxLength={7} />
      </div>
    </Field>
  )
  return (
    <div className="grid gap-6 xl:grid-cols-5">
      <Card className="xl:col-span-2">
        <CardHeader icon={<Palette className="size-4" />} title={t('mail.brand.title')} description={t('mail.brand.desc')} />
        <div className="space-y-4 p-5">
          <Field label={t('mail.brand.orgName')}><Input value={b.orgName} onChange={(e) => setBranding({ orgName: e.target.value })} /></Field>
          <div className="grid gap-4 sm:grid-cols-2">{color('primaryColor')}{color('accentColor')}</div>
          <div>
            <span className="mb-1.5 block text-[13px] font-medium">{t('mail.brand.logo')}</span>
            <div className="flex items-center gap-3">
              <img src={`/api/v1/public/brand/logo?v=${logoRev}`} alt="" className="size-12 rounded-lg border border-border bg-surface-2 object-contain p-1" />
              <input ref={file} type="file" accept="image/png,image/jpeg,image/gif,image/webp" className="hidden" onChange={(e) => e.target.files?.[0] && upload.mutate(e.target.files[0])} />
              <Button size="sm" icon={<ImageUp className="size-4" />} loading={upload.isPending} onClick={() => file.current?.click()}>{t('mail.brand.upload')}</Button>
              {v.hasLogo && <Button size="sm" variant="ghost" icon={<Trash2 className="size-4" />} onClick={() => removeLogo.mutate()}>{t('mail.brand.useDefault')}</Button>}
            </div>
            <p className="mt-1 text-[12.5px] text-muted">{t('mail.brand.logoHint')}</p>
            <ErrorNote error={upload.error} />
          </div>
          <Field label={t('mail.brand.logoUrl')} hint={t('mail.brand.logoUrlHint')}><Input value={b.logoUrl} onChange={(e) => setBranding({ logoUrl: e.target.value })} placeholder="https://www.example.com/logo.png" /></Field>
          <Field label={t('mail.brand.footer')}><Textarea value={b.footerText} onChange={(e) => setBranding({ footerText: e.target.value })} className="min-h-16" /></Field>
          <Field label={t('mail.brand.support')} hint={t('storage.field.optional')}><Input type="email" value={b.supportEmail} onChange={(e) => setBranding({ supportEmail: e.target.value })} placeholder="helpdesk@example.com" /></Field>
          <p className="rounded-md bg-info-soft px-3 py-2 text-[12.5px] text-info">{t('mail.brand.saveHint')}</p>
        </div>
      </Card>
      <Card className="flex flex-col xl:col-span-3">
        <CardHeader icon={<FileText className="size-4" />} title={t('mail.preview.title')} description={t('mail.preview.desc')} />
        <div className="flex flex-wrap items-center gap-2 border-b border-border px-5 py-3">
          <Select value={tpl} onChange={(e) => setTpl(e.target.value as MailTemplate)} className="w-auto">
            {v.templates.map((k) => <option key={k} value={k}>{t(`mail.templates.${k}`)}</option>)}
          </Select>
          <div className="inline-flex rounded-md border border-border p-0.5">
            {['en', 'nl'].map((l) => (
              <button key={l} onClick={() => setLang(l)} className={clsx('h-7 rounded-[5px] px-2.5 text-[12.5px] font-medium uppercase', lang === l ? 'bg-primary-soft text-primary-soft-fg' : 'text-muted hover:text-fg')}>{l}</button>
            ))}
          </div>
          <span className="ml-auto text-[12.5px] text-muted">{t(`mail.templateUse.${tpl}`)}</span>
        </div>
        {preview.data && (
          <div className="border-b border-border px-5 py-3 text-[13px]">
            <span className="text-muted">{t('mail.preview.subject')}: </span>
            <span className="font-medium">{preview.data.subject}</span>
          </div>
        )}
        <iframe title={t('mail.preview.title')} sandbox="" srcDoc={srcDoc} className="min-h-[640px] w-full flex-1 rounded-b-lg bg-[#F4F7F9]" />
        <ErrorNote error={preview.error} />
      </Card>
    </div>
  )
}

function LogTab() {
  const { t, i18n } = useTranslation()
  const log = useQuery({ queryKey: ['mail-log'], queryFn: mailApi.log, refetchInterval: 15_000 })
  return (
    <Card>
      <CardHeader icon={<ListChecks className="size-4" />} title={t('mail.log.title')} description={t('mail.log.desc')} />
      <ErrorNote error={log.error} />
      {log.data && log.data.length === 0 ? (
        <EmptyState icon={<MailIcon className="size-6" />} title={t('mail.log.empty')} description={t('mail.log.emptyDesc')} />
      ) : (
        <Table>
          <thead>
            <tr><Th>{t('mail.log.time')}</Th><Th>{t('mail.log.to')}</Th><Th>{t('mail.log.subject')}</Th><Th>{t('mail.log.status')}</Th></tr>
          </thead>
          <tbody>
            {log.data?.map((e) => (
              <tr key={e.id}>
                <Td className="whitespace-nowrap text-muted">{formatDate(e.createdAt, i18n.language)}</Td>
                <Td><span className="block max-w-56 truncate" title={e.recipients}>{e.recipients}</span></Td>
                <Td><div className="max-w-80 truncate font-medium" title={e.subject}>{e.subject}</div><div className="text-[12px] text-muted">{t(`mail.templates.${e.template}`)}</div></Td>
                <Td>{e.ok ? <Badge tone="success">{t('mail.log.sent')}</Badge> : <span title={e.error}><Badge tone="danger">{t('mail.log.failed')}</Badge><div className="mt-1 max-w-72 truncate text-[12px] text-danger">{e.error}</div></span>}</Td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  )
}
