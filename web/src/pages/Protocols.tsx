import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { FileLock2, Globe, HardDriveDownload, Lock, Network, Save, Terminal } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ErrorNote, Field, Input, Select, StatusDot, Toggle } from '../components/form'
import { Badge, Button, Card, CardHeader, Mono, PageHeader } from '../components/ui'
import { api, type ProtocolSettings, type ProtocolStatus } from '../lib/api'
import { formatDate } from '../lib/format'

export function protocolTone(s?: ProtocolStatus): 'success' | 'danger' | 'neutral' {
  if (!s || !s.enabled) return 'neutral'
  return s.running ? 'success' : 'danger'
}

export function Protocols() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['protocols'], queryFn: api.protocols, refetchInterval: 15_000 })
  const [v, setV] = useState<ProtocolSettings | null>(null)
  const [dirty, setDirty] = useState(false)
  useEffect(() => {
    if (q.data && !dirty) setV(q.data.settings)
  }, [q.data, dirty])
  const save = useMutation({
    mutationFn: () => api.saveProtocols(v!),
    onSuccess: (d) => {
      qc.setQueryData(['protocols'], d)
      setDirty(false)
      setV(d.settings)
    },
  })
  if (!v || !q.data) return <><PageHeader title={t('protocols.title')} description={t('protocols.desc')} /><ErrorNote error={q.error} /></>

  const set = (fn: (s: ProtocolSettings) => ProtocolSettings) => {
    setV(fn(v))
    setDirty(true)
  }
  const status = (name: string) => q.data.status.find((s) => s.name === name)
  const num = (s: string) => Math.max(0, Number(s) || 0)
  const cert = q.data.certificate as { subject?: string; notAfter?: string; selfSigned?: boolean; dnsNames?: string[]; file?: string } | null

  return (
    <>
      <PageHeader
        title={t('protocols.title')}
        description={t('protocols.desc')}
        actions={
          <Button variant="primary" icon={<Save className="size-4" />} loading={save.isPending} disabled={!dirty} onClick={() => save.mutate()}>
            {t('protocols.apply')}
          </Button>
        }
      />
      <div className="mb-6 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        {['ftp', 'ftps', 'sftp', 'webdav'].map((n) => {
          const s = status(n)
          return (
            <Card key={n} className="px-4 py-3">
              <div className="flex items-center justify-between">
                <span className="font-semibold">{t(`protocols.names.${n}`)}</span>
                <StatusDot tone={protocolTone(s)} />
              </div>
              <div className="mt-1 truncate text-[12.5px] text-muted">
                {!s || !s.enabled ? t('protocols.off') : s.running ? (s.addr ? <Mono>{s.addr}</Mono> : t('protocols.running')) : <span className="text-danger">{s.error || t('protocols.stopped')}</span>}
              </div>
            </Card>
          )
        })}
      </div>
      {dirty && <p className="mb-4 rounded-md bg-warning-soft px-3 py-2 text-[13px] text-warning">{t('protocols.unsaved')}</p>}
      <ErrorNote error={save.error} />

      <div className="grid gap-6 xl:grid-cols-2">
        <Card>
          <CardHeader icon={<Globe className="size-4" />} title={t('protocols.general')} description={t('protocols.generalDesc')} />
          <div className="space-y-4 p-5">
            <Field label={t('protocols.field.publicHost')} hint={t('protocols.field.publicHostHint')}>
              <Input value={v.publicHost} onChange={(e) => set((s) => ({ ...s, publicHost: e.target.value }))} placeholder="files.example.com" />
            </Field>
            <Toggle
              checked={v.allowAccountPassword}
              onChange={(allowAccountPassword) => set((s) => ({ ...s, allowAccountPassword }))}
              label={t('protocols.field.accountPassword')}
              description={t('protocols.field.accountPasswordDesc')}
            />
          </div>
        </Card>

        <Card>
          <CardHeader icon={<FileLock2 className="size-4" />} title={t('protocols.tls')} description={t('protocols.tlsDesc')} />
          <div className="space-y-4 p-5">
            {cert?.subject && (
              <div className="rounded-md border border-border bg-surface-2 px-3 py-2.5 text-[13px]">
                <div className="flex flex-wrap items-center gap-2 font-medium">
                  <Lock className="size-3.5 text-primary" />
                  {cert.subject}
                  {cert.selfSigned && <Badge tone="warning">{t('protocols.selfSigned')}</Badge>}
                </div>
                {cert.notAfter && <div className="mt-0.5 text-[12.5px] text-muted">{t('protocols.validUntil', { date: formatDate(cert.notAfter, i18n.language) })}</div>}
              </div>
            )}
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t('protocols.field.certFile')}>
                <Input value={v.tls.certFile} onChange={(e) => set((s) => ({ ...s, tls: { ...s.tls, certFile: e.target.value } }))} placeholder={t('protocols.field.certAuto')} className="font-mono text-[12.5px]" />
              </Field>
              <Field label={t('protocols.field.keyFile')}>
                <Input value={v.tls.keyFile} onChange={(e) => set((s) => ({ ...s, tls: { ...s.tls, keyFile: e.target.value } }))} placeholder={t('protocols.field.certAuto')} className="font-mono text-[12.5px]" />
              </Field>
            </div>
            <p className="text-[12.5px] text-muted">{t('protocols.tlsHint')}</p>
          </div>
        </Card>

        <Card className="xl:col-span-2">
          <CardHeader
            icon={<HardDriveDownload className="size-4" />}
            title={t('protocols.ftp')}
            description={t('protocols.ftpDesc')}
            action={<Toggle checked={v.ftp.enabled} onChange={(enabled) => set((s) => ({ ...s, ftp: { ...s.ftp, enabled } }))} label={<span className="sr-only">FTP</span>} />}
          />
          <div className="grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-3">
            <Field label={t('protocols.field.listen')} hint={t('protocols.field.listenHint')}>
              <Input value={v.ftp.listen} onChange={(e) => set((s) => ({ ...s, ftp: { ...s.ftp, listen: e.target.value } }))} className="font-mono text-[13px]" />
            </Field>
            <Field label={t('protocols.field.ftpTls')}>
              <Select value={v.ftp.tls} onChange={(e) => set((s) => ({ ...s, ftp: { ...s.ftp, tls: e.target.value } }))}>
                <option value="optional">{t('protocols.ftpTls.optional')}</option>
                <option value="required">{t('protocols.ftpTls.required')}</option>
                <option value="off">{t('protocols.ftpTls.off')}</option>
              </Select>
            </Field>
            <Field label={t('protocols.field.passive')} hint={t('protocols.field.passiveHint')}>
              <div className="flex items-center gap-2">
                <Input inputMode="numeric" value={v.ftp.passivePortStart} onChange={(e) => set((s) => ({ ...s, ftp: { ...s.ftp, passivePortStart: num(e.target.value) } }))} />
                <span className="text-muted">–</span>
                <Input inputMode="numeric" value={v.ftp.passivePortEnd} onChange={(e) => set((s) => ({ ...s, ftp: { ...s.ftp, passivePortEnd: num(e.target.value) } }))} />
              </div>
            </Field>
            <Field label={t('protocols.field.passiveIp')} hint={t('protocols.field.passiveIpHint')}>
              <Input value={v.ftp.passiveIp} onChange={(e) => set((s) => ({ ...s, ftp: { ...s.ftp, passiveIp: e.target.value } }))} placeholder="203.0.113.10" className="font-mono text-[13px]" />
            </Field>
            <Field label={t('protocols.field.idle')}>
              <Input inputMode="numeric" value={v.ftp.idleTimeout} onChange={(e) => set((s) => ({ ...s, ftp: { ...s.ftp, idleTimeout: num(e.target.value) } }))} />
            </Field>
            <Field label={t('protocols.field.banner')}>
              <Input value={v.ftp.banner} onChange={(e) => set((s) => ({ ...s, ftp: { ...s.ftp, banner: e.target.value } }))} />
            </Field>
            <div className="space-y-3 sm:col-span-2 lg:col-span-3">
              <Toggle checked={v.ftp.proxyProtocol} onChange={(proxyProtocol) => set((s) => ({ ...s, ftp: { ...s.ftp, proxyProtocol } }))} label={t('protocols.field.proxy')} description={t('protocols.field.proxyDesc')} />
              <Toggle checked={v.ftp.implicitEnabled} onChange={(implicitEnabled) => set((s) => ({ ...s, ftp: { ...s.ftp, implicitEnabled } }))} label={t('protocols.field.implicit')} description={t('protocols.field.implicitDesc')} />
            </div>
            {v.ftp.implicitEnabled && (
              <Field label={t('protocols.field.implicitListen')}>
                <Input value={v.ftp.implicitListen} onChange={(e) => set((s) => ({ ...s, ftp: { ...s.ftp, implicitListen: e.target.value } }))} className="font-mono text-[13px]" />
              </Field>
            )}
          </div>
        </Card>

        <Card>
          <CardHeader
            icon={<Terminal className="size-4" />}
            title={t('protocols.sftp')}
            description={t('protocols.sftpDesc')}
            action={<Toggle checked={v.sftp.enabled} onChange={(enabled) => set((s) => ({ ...s, sftp: { ...s.sftp, enabled } }))} label={<span className="sr-only">SFTP</span>} />}
          />
          <div className="space-y-4 p-5">
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t('protocols.field.listen')}>
                <Input value={v.sftp.listen} onChange={(e) => set((s) => ({ ...s, sftp: { ...s.sftp, listen: e.target.value } }))} className="font-mono text-[13px]" />
              </Field>
              <Field label={t('protocols.field.idle')}>
                <Input inputMode="numeric" value={v.sftp.idleTimeout} onChange={(e) => set((s) => ({ ...s, sftp: { ...s.sftp, idleTimeout: num(e.target.value) } }))} />
              </Field>
            </div>
            <Toggle checked={v.sftp.scp} onChange={(scp) => set((s) => ({ ...s, sftp: { ...s.sftp, scp } }))} label={t('protocols.field.scp')} description={t('protocols.field.scpDesc')} />
            <Toggle checked={v.sftp.proxyProtocol} onChange={(proxyProtocol) => set((s) => ({ ...s, sftp: { ...s.sftp, proxyProtocol } }))} label={t('protocols.field.proxy')} description={t('protocols.field.proxyDesc')} />
          </div>
        </Card>

        <Card>
          <CardHeader
            icon={<Network className="size-4" />}
            title={t('protocols.webdav')}
            description={t('protocols.webdavDesc')}
            action={<Toggle checked={v.webdav.enabled} onChange={(enabled) => set((s) => ({ ...s, webdav: { ...s.webdav, enabled } }))} label={<span className="sr-only">WebDAV</span>} />}
          />
          <div className="space-y-4 p-5">
            <Field label={t('protocols.field.prefix')} hint={t('protocols.field.prefixHint')}>
              <Input value={v.webdav.prefix} onChange={(e) => set((s) => ({ ...s, webdav: { ...s.webdav, prefix: e.target.value } }))} className="font-mono text-[13px]" />
            </Field>
            <Hint>{t('protocols.webdavHint')}</Hint>
          </div>
        </Card>
      </div>
      {q.data.docker && <p className="mt-6 text-[12.5px] text-muted">{t('protocols.dockerNote')}</p>}
    </>
  )
}

function Hint({ children }: { children: ReactNode }) {
  return <p className="rounded-md bg-info-soft px-3 py-2 text-[12.5px] text-info">{children}</p>
}
