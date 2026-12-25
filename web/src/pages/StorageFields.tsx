import { useMutation } from '@tanstack/react-query'
import clsx from 'clsx'
import { Check, CloudUpload, ExternalLink, Info, KeyRound, Link2, ShieldCheck, Upload } from 'lucide-react'
import { useId, useState, type ChangeEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ErrorNote, Field, Input, Select, Textarea, Toggle } from '../components/form'
import { Button, Mono } from '../components/ui'
import { api, type BackendConfig, type BackendType, type S3Provider } from '../lib/api'
import { googleDriveId, MASK, regionFromEndpoint, s3Providers, serviceAccountEmail, type Variant } from '../lib/storage'

export interface FieldsProps {
  cfg: BackendConfig
  setCfg: (p: Partial<BackendConfig>) => void
  variant: Variant
  setVariant: (v: Variant) => void
  /** The backend being edited, if any. */
  backendId?: string
  /** onedrive: the app registration of Sign-in & SSO; undefined while loading. */
  sso?: { ready: boolean; clientId: string }
}

const mono = 'font-mono text-[13px]'
const Row = ({ children }: { children: ReactNode }) => <div className="grid gap-4 sm:grid-cols-2">{children}</div>

function OutLink({ href, children }: { href: string; children: ReactNode }) {
  const { t } = useTranslation()
  return (
    <a href={href} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 rounded-sm font-medium text-primary hover:underline">
      {children}
      <ExternalLink className="size-3.5 shrink-0" aria-hidden />
      <span className="sr-only">{t('storage.newTab')}</span>
    </a>
  )
}

/** Short explanation at the top of a form: what to prepare at the provider, and where. */
function Guide({ children, permissions, links }: { children: ReactNode; permissions?: string[]; links?: ReactNode }) {
  const { t } = useTranslation()
  return (
    <div className="flex gap-3 rounded-lg border border-border bg-surface-2 px-4 py-3 text-[13px]">
      <Info className="mt-0.5 size-4 shrink-0 text-primary" aria-hidden />
      <div className="min-w-0 space-y-2">
        <p>{children}</p>
        {permissions && (
          <p className="flex flex-wrap items-center gap-1.5">
            <span className="text-muted">{t('storage.permissions')}</span>
            {permissions.map((p) => <Mono key={p} className="rounded-sm bg-primary-soft px-1.5 py-0.5 break-all text-primary-soft-fg select-all">{p}</Mono>)}
          </p>
        )}
        {links && <div className="flex flex-wrap gap-x-4 gap-y-1">{links}</div>}
      </div>
    </div>
  )
}

/** Radio buttons drawn as cards, for a choice that changes the rest of the form. */
function Choice<K extends string>({ legend, value, onChange, items }: { legend: string; value: K; onChange: (k: K) => void; items: { key: K; label: string; hint?: string }[] }) {
  const name = useId()
  return (
    <fieldset>
      <legend className="mb-1.5 text-[13px] font-medium">{legend}</legend>
      <div className={clsx('grid gap-2', items.length === 3 ? 'sm:grid-cols-3' : 'sm:grid-cols-2')}>
        {items.map((i) => (
          <label
            key={i.key}
            className={clsx(
              'flex cursor-pointer items-start gap-2.5 rounded-md border px-3 py-2.5 transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-primary',
              value === i.key ? 'border-primary bg-primary-soft' : 'border-border hover:border-border-strong',
            )}
          >
            <input type="radio" name={name} checked={value === i.key} onChange={() => onChange(i.key)} className="mt-0.5 size-4 shrink-0 accent-[var(--pw-primary)] outline-none" />
            <span className="min-w-0">
              <span className="block text-[13px] font-medium">{i.label}</span>
              {i.hint && <span className={clsx('mt-0.5 block text-[12px] leading-snug', value === i.key ? 'text-fg' : 'text-muted')}>{i.hint}</span>}
            </span>
          </label>
        ))}
      </div>
    </fieldset>
  )
}

function Secret({ label, hint, value, onChange, disabled }: { label: string; hint?: ReactNode; value?: string; onChange: (v: string) => void; disabled?: boolean }) {
  const { t } = useTranslation()
  return (
    <Field label={label} hint={value === MASK ? t('storage.field.passwordKept') : hint}>
      <Input type="password" value={value ?? ''} onChange={(e) => onChange(e.target.value)} autoComplete="new-password" disabled={disabled} />
    </Field>
  )
}

function Sftp({ cfg, setCfg, variant, setVariant }: FieldsProps) {
  const { t } = useTranslation()
  return (
    <>
      <div className="grid gap-4 sm:grid-cols-3">
        <Field label={t('storage.field.host')} className="sm:col-span-2">
          <Input value={cfg.host ?? ''} onChange={(e) => setCfg({ host: e.target.value, hostKey: '' })} placeholder="linux01.contoso.local" />
        </Field>
        <Field label={t('storage.field.port')}>
          <Input inputMode="numeric" value={cfg.port || ''} onChange={(e) => setCfg({ port: Math.max(0, Number(e.target.value) || 0), hostKey: '' })} placeholder="22" />
        </Field>
      </div>
      <Field label={t('storage.field.username')} hint={t('storage.sftp.userHint')}>
        <Input value={cfg.username ?? ''} onChange={(e) => setCfg({ username: e.target.value })} autoComplete="off" />
      </Field>
      <Choice
        legend={t('storage.sftp.auth')}
        value={variant === 'key' ? 'key' : 'password'}
        onChange={setVariant}
        items={[
          { key: 'password', label: t('storage.field.password') },
          { key: 'key', label: t('backups.target.privateKey') },
        ]}
      />
      {variant === 'key' ? (
        <>
          <Field label={t('backups.target.privateKey')} hint={cfg.privateKey === MASK ? t('storage.field.passwordKept') : t('storage.sftp.keyHint')}>
            <Textarea value={cfg.privateKey ?? ''} onChange={(e) => setCfg({ privateKey: e.target.value })} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" className="min-h-20 font-mono text-[12px]" spellCheck={false} autoComplete="off" />
          </Field>
          <Secret label={t('backups.target.keyPassphrase')} hint={t('storage.field.optional')} value={cfg.keyPassphrase} onChange={(keyPassphrase) => setCfg({ keyPassphrase })} />
        </>
      ) : (
        <Secret label={t('storage.field.password')} value={cfg.password} onChange={(password) => setCfg({ password })} />
      )}
      <div className="flex items-start gap-3 rounded-lg border border-border bg-surface-2 px-4 py-3 text-[13px]">
        {cfg.hostKey ? <ShieldCheck className="mt-0.5 size-4 shrink-0 text-success" aria-hidden /> : <KeyRound className="mt-0.5 size-4 shrink-0 text-primary" aria-hidden />}
        <div className="min-w-0 flex-1">
          <p className="font-medium">{t('backups.target.hostKey')}</p>
          {cfg.hostKey ? <Mono className="mt-0.5 block break-all">{cfg.hostKey}</Mono> : <p className="mt-0.5 text-muted">{t('backups.target.hostKeyUnknown')}</p>}
        </div>
        {cfg.hostKey && <Button size="sm" variant="ghost" onClick={() => setCfg({ hostKey: '' })}>{t('storage.sftp.recheck')}</Button>}
      </div>
    </>
  )
}

const entraApps = 'https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade/quickStartType~/null/sourceType/Microsoft_AAD_IAM'

function OneDrive({ cfg, setCfg, sso }: FieldsProps) {
  const { t } = useTranslation()
  const site = cfg.driveKind === 'site'
  const useSso = !!cfg.useSso
  const clientId = (useSso ? sso?.clientId : cfg.clientId)?.trim()
  const appUrl = clientId && /^[0-9a-f-]{36}$/i.test(clientId) ? `https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/CallAnAPI/appId/${clientId}` : entraApps
  return (
    <>
      <Choice
        legend={t('storage.onedrive.place')}
        value={site ? 'site' : 'user'}
        onChange={(driveKind) => setCfg({ driveKind })}
        items={[
          { key: 'user', label: t('storage.onedrive.user'), hint: t('storage.onedrive.userHint') },
          { key: 'site', label: t('storage.onedrive.site'), hint: t('storage.onedrive.siteHint') },
        ]}
      />
      {site ? (
        <Row>
          <Field label={t('storage.field.siteUrl')} hint={t('storage.onedrive.siteUrlHint')}>
            <Input type="url" value={cfg.siteUrl ?? ''} onChange={(e) => setCfg({ siteUrl: e.target.value })} placeholder="https://contoso.sharepoint.com/sites/Sales" />
          </Field>
          <Field label={t('storage.field.library')} hint={t('storage.onedrive.libraryHint')}>
            <Input value={cfg.library ?? ''} onChange={(e) => setCfg({ library: e.target.value })} placeholder="Documents" />
          </Field>
        </Row>
      ) : (
        <Field label={t('storage.field.driveUser')} hint={t('storage.onedrive.driveUserHint')}>
          <Input type="email" value={cfg.driveUser ?? ''} onChange={(e) => setCfg({ driveUser: e.target.value })} placeholder="sanne@contoso.com" autoComplete="off" />
        </Field>
      )}
      <div className="rounded-lg border border-border px-4 py-3">
        <Toggle
          checked={useSso}
          onChange={(v) => setCfg({ useSso: v })}
          disabled={!useSso && !sso?.ready}
          label={t('storage.onedrive.useSso')}
          description={sso && !sso.ready ? t('storage.onedrive.ssoMissing') : t('storage.onedrive.useSsoDesc')}
        />
      </div>
      {!useSso && sso && (
        <>
          <Row>
            <Field label={t('storage.field.tenantId')} hint={t('storage.onedrive.tenantHint')}>
              <Input value={cfg.tenantId ?? ''} onChange={(e) => setCfg({ tenantId: e.target.value })} className={mono} placeholder="00000000-0000-0000-0000-000000000000" />
            </Field>
            <Field label={t('storage.field.clientId')} hint={t('storage.onedrive.clientHint')}>
              <Input value={cfg.clientId ?? ''} onChange={(e) => setCfg({ clientId: e.target.value })} className={mono} placeholder="00000000-0000-0000-0000-000000000000" />
            </Field>
          </Row>
          <Secret label={t('storage.field.clientSecret')} hint={t('storage.onedrive.secretHint')} value={cfg.clientSecret} onChange={(clientSecret) => setCfg({ clientSecret })} />
        </>
      )}
      <Guide permissions={[site ? 'Sites.ReadWrite.All' : 'Files.ReadWrite.All']} links={<OutLink href={appUrl}>{t('storage.link.entra')}</OutLink>}>
        {site ? t('storage.onedrive.guideSite') : t('storage.onedrive.guideUser')}
      </Guide>
    </>
  )
}

function S3({ cfg, setCfg }: FieldsProps) {
  const { t } = useTranslation()
  const p = s3Providers[cfg.provider ?? 'Other']
  const aws = cfg.provider === 'AWS'
  return (
    <>
      <Row>
        <Field label={t('storage.field.provider')}>
          <Select value={cfg.provider} onChange={(e) => { const provider = e.target.value as S3Provider; setCfg({ provider, endpoint: '', region: s3Providers[provider].defaultRegion ?? '' }) }}>
            {(Object.keys(s3Providers) as S3Provider[]).map((k) => <option key={k} value={k}>{s3Providers[k].label || t('storage.s3.other')}</option>)}
          </Select>
        </Field>
        <Field label={t('storage.field.bucket')} hint={t('storage.s3.bucketHint')}>
          <Input value={cfg.bucket ?? ''} onChange={(e) => setCfg({ bucket: e.target.value })} placeholder="contoso-files" />
        </Field>
      </Row>
      <Row>
        {!aws && (
          <Field label={t('storage.field.endpoint')} hint={t('storage.s3.endpointHint')}>
            <Input
              value={cfg.endpoint ?? ''}
              onChange={(e) => { const region = regionFromEndpoint(e.target.value); setCfg({ endpoint: e.target.value, ...(region ? { region } : {}) }) }}
              placeholder={p.endpoint}
            />
          </Field>
        )}
        <Field label={t('storage.field.region')} hint={p.regionRequired ? t('storage.s3.regionHint') : t('storage.s3.regionOptional')} className={aws ? 'sm:col-span-2' : undefined}>
          <Input value={cfg.region ?? ''} onChange={(e) => setCfg({ region: e.target.value })} placeholder={p.region} />
        </Field>
      </Row>
      <Guide links={p.keysUrl && <OutLink href={p.keysUrl}>{t('storage.link.keys', { provider: p.label })}</OutLink>}>{t('storage.s3.guide')}</Guide>
      <Row>
        <Field label={t('storage.field.accessKey')}>
          <Input value={cfg.accessKey ?? ''} onChange={(e) => setCfg({ accessKey: e.target.value })} className={mono} autoComplete="off" />
        </Field>
        <Secret label={t('storage.field.secretKey')} value={cfg.secretKey} onChange={(secretKey) => setCfg({ secretKey })} />
      </Row>
    </>
  )
}

function Azure({ cfg, setCfg }: FieldsProps) {
  const { t } = useTranslation()
  return (
    <>
      <Row>
        <Field label={t('storage.field.account')} hint={t('storage.azure.accountHint')}>
          <Input value={cfg.account ?? ''} onChange={(e) => setCfg({ account: e.target.value })} placeholder="contosofiles" />
        </Field>
        <Field label={t('storage.field.container')} hint={t('storage.azure.containerHint')}>
          <Input value={cfg.container ?? ''} onChange={(e) => setCfg({ container: e.target.value })} placeholder="portwell" />
        </Field>
      </Row>
      <Guide links={<OutLink href="https://portal.azure.com/#browse/Microsoft.Storage%2FStorageAccounts">{t('storage.link.azure')}</OutLink>}>{t('storage.azure.guide')}</Guide>
      <Secret label={t('storage.field.accountKey')} value={cfg.secretKey} onChange={(secretKey) => setCfg({ secretKey })} />
    </>
  )
}

function GoogleDrive({ cfg, setCfg, variant, setVariant }: FieldsProps) {
  const { t } = useTranslation()
  const json = cfg.serviceAccount ?? ''
  const email = serviceAccountEmail(json)
  const bad = json.trim() !== '' && json !== MASK && !email
  const pickFile = async (e: ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0]
    e.target.value = ''
    if (f && f.size < 100_000) setCfg({ serviceAccount: await f.text() })
  }
  return (
    <>
      <Guide
        links={
          <>
            <OutLink href="https://console.cloud.google.com/iam-admin/serviceaccounts">{t('storage.link.googleAccounts')}</OutLink>
            <OutLink href="https://console.cloud.google.com/apis/library/drive.googleapis.com">{t('storage.link.googleApi')}</OutLink>
          </>
        }
      >
        {t('storage.gdrive.guide')}
      </Guide>
      <div>
        <Field
          label={t('storage.field.serviceAccount')}
          hint={json === MASK ? t('storage.field.passwordKept') : email ? t('storage.gdrive.account', { email }) : t('storage.gdrive.jsonHint')}
          error={bad && t('storage.gdrive.badJson')}
        >
          <Textarea value={json} onChange={(e) => setCfg({ serviceAccount: e.target.value })} placeholder={'{ "type": "service_account", … }'} className="min-h-20 font-mono text-[12px]" spellCheck={false} autoComplete="off" aria-invalid={bad} />
        </Field>
        <label className="relative mt-2 inline-flex h-8 cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-3 text-[13px] font-medium shadow-sm transition-colors hover:border-border-strong hover:bg-surface-2 has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-primary">
          <Upload className="size-4" aria-hidden />
          {t('storage.gdrive.pickFile')}
          <input type="file" accept="application/json,.json" className="sr-only" onChange={(e) => void pickFile(e)} />
        </label>
      </div>
      <Choice
        legend={t('storage.gdrive.place')}
        value={variant as 'sharedDrive' | 'impersonate' | 'folderId'}
        onChange={setVariant}
        items={[
          { key: 'sharedDrive', label: t('storage.gdrive.shared'), hint: t('storage.gdrive.sharedDesc') },
          { key: 'impersonate', label: t('storage.gdrive.user'), hint: t('storage.gdrive.userDesc') },
          { key: 'folderId', label: t('storage.gdrive.folder'), hint: t('storage.gdrive.folderDesc') },
        ]}
      />
      {variant === 'sharedDrive' && (
        <Field label={t('storage.field.sharedDrive')} hint={t('storage.gdrive.sharedHint')}>
          <Input value={cfg.sharedDrive ?? ''} onChange={(e) => setCfg({ sharedDrive: googleDriveId(e.target.value) })} className={mono} placeholder="0AbCdEfGhIjKlUk9PVA" />
        </Field>
      )}
      {variant === 'impersonate' && (
        <>
          <Field label={t('storage.field.impersonate')}>
            <Input type="email" value={cfg.impersonate ?? ''} onChange={(e) => setCfg({ impersonate: e.target.value })} placeholder="sanne@contoso.com" autoComplete="off" />
          </Field>
          <Guide permissions={['https://www.googleapis.com/auth/drive']} links={<OutLink href="https://admin.google.com/ac/owl/domainwidedelegation">{t('storage.link.googleDelegation')}</OutLink>}>{t('storage.gdrive.userGuide')}</Guide>
        </>
      )}
      {variant === 'folderId' && (
        <Field label={t('storage.field.folderId')} hint={t('storage.gdrive.folderHint')}>
          <Input value={cfg.folderId ?? ''} onChange={(e) => setCfg({ folderId: googleDriveId(e.target.value) })} className={mono} placeholder="1AbCdEfGhIjKlMnOpQrStUvWxYz" />
        </Field>
      )}
    </>
  )
}

function Step({ n, done, title, children }: { n: number; done: boolean; title: string; children: ReactNode }) {
  return (
    <li className="flex gap-3">
      <span className={clsx('grid size-6 shrink-0 place-items-center rounded-full text-[12px] font-semibold', done ? 'bg-primary text-primary-fg' : 'bg-primary-soft text-primary-soft-fg')} aria-hidden>
        {done ? <Check className="size-3.5" strokeWidth={3} /> : n}
      </span>
      <div className="min-w-0 flex-1 space-y-3">
        <h3 className="pt-0.5 text-[13.5px] font-semibold">{title}</h3>
        {children}
      </div>
    </li>
  )
}

function Dropbox({ cfg, setCfg, backendId }: FieldsProps) {
  const { t } = useTranslation()
  const [code, setCode] = useState('')
  const appKey = cfg.appKey?.trim() ?? ''
  const ready = !!appKey && !!cfg.appSecret
  const linked = !!cfg.token
  const link = useMutation({
    mutationFn: () => api.dropboxToken({ appKey, appSecret: cfg.appSecret ?? '', code: code.trim(), id: backendId }),
    onSuccess: ({ token }) => {
      setCfg({ token })
      setCode('')
    },
  })
  const authorize = `https://www.dropbox.com/oauth2/authorize?${new URLSearchParams({ client_id: appKey, response_type: 'code', token_access_type: 'offline' })}`
  return (
    <>
      <ol className="space-y-5">
        <Step n={1} done={ready} title={t('storage.dropbox.step1')}>
          <Guide permissions={['account_info.read', 'files.metadata.write', 'files.content.read', 'files.content.write']} links={<OutLink href="https://www.dropbox.com/developers/apps">{t('storage.link.dropbox')}</OutLink>}>
            {t('storage.dropbox.guide')}
          </Guide>
          <Row>
            <Field label={t('storage.field.appKey')}>
              <Input value={cfg.appKey ?? ''} onChange={(e) => setCfg({ appKey: e.target.value, token: '' })} className={mono} autoComplete="off" disabled={link.isPending} />
            </Field>
            <Secret label={t('storage.field.appSecret')} value={cfg.appSecret} onChange={(appSecret) => setCfg({ appSecret, token: '' })} disabled={link.isPending} />
          </Row>
        </Step>
        <Step n={2} done={linked} title={t('storage.dropbox.step2')}>
          <p className="text-[13px] text-muted">{t('storage.dropbox.step2Desc')}</p>
          <Button size="sm" icon={<ExternalLink className="size-4" />} disabled={!ready} onClick={() => window.open(authorize, '_blank', 'noopener,noreferrer')}>
            {t('storage.dropbox.open')}
            <span className="sr-only">{t('storage.newTab')}</span>
          </Button>
        </Step>
        <Step n={3} done={linked} title={t('storage.dropbox.step3')}>
          {linked && <p className="flex items-center gap-2 text-[13px]" role="status"><Check className="size-4 shrink-0 text-success" aria-hidden />{t('storage.dropbox.linked')}</p>}
          <div className="flex items-end gap-2">
            <Field label={t('storage.dropbox.code')} className="min-w-0 flex-1">
              <Input
                value={code}
                onChange={(e) => setCode(e.target.value)}
                onKeyDown={(e) => { if (e.key === 'Enter' && ready && code.trim() && !link.isPending) { e.preventDefault(); link.mutate() } }}
                disabled={!ready}
                className={mono}
                autoComplete="off"
              />
            </Field>
            <Button icon={<Link2 className="size-4" />} loading={link.isPending} disabled={!ready || !code.trim()} onClick={() => link.mutate()}>{linked ? t('storage.dropbox.relink') : t('storage.dropbox.link')}</Button>
          </div>
          <ErrorNote error={link.error} />
        </Step>
      </ol>
      <Toggle checked={!!cfg.teamSpace} onChange={(teamSpace) => setCfg({ teamSpace })} label={t('storage.dropbox.team')} description={t('storage.dropbox.teamDesc')} />
    </>
  )
}

function WebDav({ cfg, setCfg }: FieldsProps) {
  const { t } = useTranslation()
  const vendor = cfg.vendor ?? 'other'
  return (
    <>
      <Field label={t('storage.field.vendor')}>
        <Select value={vendor} onChange={(e) => setCfg({ vendor: e.target.value as BackendConfig['vendor'] })}>
          <option value="nextcloud">Nextcloud</option>
          <option value="owncloud">ownCloud</option>
          <option value="other">{t('storage.webdav.other')}</option>
        </Select>
      </Field>
      <Field label={t('storage.field.url')} hint={t(`storage.webdav.urlHint.${vendor}`)}>
        <Input
          type="url"
          value={cfg.url ?? ''}
          onChange={(e) => setCfg({ url: e.target.value })}
          placeholder={{ nextcloud: 'https://cloud.contoso.com/remote.php/dav/files/portwell/', owncloud: 'https://cloud.contoso.com/remote.php/webdav/', other: 'https://files.contoso.com/dav/' }[vendor]}
        />
      </Field>
      <Row>
        <Field label={t('storage.field.username')}>
          <Input value={cfg.username ?? ''} onChange={(e) => setCfg({ username: e.target.value })} autoComplete="off" />
        </Field>
        <Secret label={t('storage.field.password')} hint={vendor === 'other' ? undefined : t('storage.webdav.appPassword')} value={cfg.password} onChange={(password) => setCfg({ password })} />
      </Row>
    </>
  )
}

const forms: Partial<Record<BackendType, (p: FieldsProps) => ReactNode>> = { sftp: Sftp, onedrive: OneDrive, s3: S3, azure: Azure, gdrive: GoogleDrive, dropbox: Dropbox, webdav: WebDav }

/** The fields of the types that are not a disk or a classic file server. */
export function ProviderFields({ type, ...p }: FieldsProps & { type: BackendType }) {
  const Form = forms[type]
  return Form ? <Form {...p} /> : null
}

export function CloudNote() {
  const { t } = useTranslation()
  return (
    <p className="flex items-start gap-2 text-[12.5px] text-muted">
      <CloudUpload className="mt-0.5 size-4 shrink-0" aria-hidden />
      {t('storage.cloudNote')}
    </p>
  )
}
