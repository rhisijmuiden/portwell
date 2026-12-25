import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, KeyRound, RefreshCw, Save, ShieldCheck, TriangleAlert, XCircle } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CopyField, ErrorNote, Field, Input, Select, Toggle } from '../components/form'
import { Badge, Button, Card, CardHeader, PageHeader } from '../components/ui'
import { api, type EntraSettings } from '../lib/api'
import { formatDate } from '../lib/format'
import { MicrosoftLogo } from './Login'

export function SignIn() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const entra = useQuery({ queryKey: ['entra'], queryFn: api.entra, refetchInterval: (q) => (q.state.data?.sync.running ? 2000 : false) })
  const groups = useQuery({ queryKey: ['groups'], queryFn: api.groups })
  const auth = useQuery({ queryKey: ['auth-settings'], queryFn: api.authSettings })
  const [v, setV] = useState<EntraSettings | null>(null)
  const [domains, setDomains] = useState('')
  useEffect(() => {
    if (entra.data && !v) {
      setV(entra.data)
      setDomains(entra.data.allowedDomains.join(', '))
    }
  }, [entra.data, v])
  const body = (): EntraSettings => ({ ...v!, allowedDomains: domains.split(/[\s,;]+/).map((d) => d.trim()).filter(Boolean) })
  const save = useMutation({
    mutationFn: () => api.saveEntra(body()),
    onSuccess: (d) => {
      qc.setQueryData(['entra'], d)
      qc.invalidateQueries({ queryKey: ['auth-methods'] })
      setV(d)
    },
  })
  const test = useMutation({ mutationFn: () => api.testEntra(body()) })
  const sync = useMutation({ mutationFn: api.syncEntra, onSettled: () => { qc.invalidateQueries({ queryKey: ['entra'] }); qc.invalidateQueries({ queryKey: ['users'] }); qc.invalidateQueries({ queryKey: ['groups'] }) } })
  const token = useMutation({ mutationFn: (on: boolean) => api.saveAuthSettings(on), onSuccess: (d) => qc.setQueryData(['auth-settings'], d) })

  const d = entra.data
  const set = (p: Partial<EntraSettings>) => setV((o) => (o ? { ...o, ...p } : o))
  const st = d?.sync

  return (
    <>
      <PageHeader title={t('signIn.title')} description={t('signIn.desc')} />
      <ErrorNote error={entra.error} />
      {v && d && (
        <div className="grid gap-6 xl:grid-cols-5">
          <Card className="xl:col-span-3">
            <CardHeader
              icon={<MicrosoftLogo className="size-4" />}
              title={t('signIn.entra')}
              description={t('signIn.entraDesc')}
              action={<Toggle checked={v.enabled} onChange={(enabled) => set({ enabled })} label={<span className="sr-only">{t('signIn.entra')}</span>} />}
            />
            <div className="space-y-4 p-5">
              <Field label={t('signIn.redirectUri')} hint={t('signIn.redirectUriHint')}>
                <CopyField value={d.redirectUri} />
              </Field>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={t('signIn.tenantId')}>
                  <Input value={v.tenantId} onChange={(e) => set({ tenantId: e.target.value })} placeholder="contoso.onmicrosoft.com" className="font-mono text-[12.5px]" />
                </Field>
                <Field label={t('signIn.clientId')}>
                  <Input value={v.clientId} onChange={(e) => set({ clientId: e.target.value })} placeholder="00000000-0000-0000-0000-000000000000" className="font-mono text-[12.5px]" />
                </Field>
              </div>
              <Field label={t('signIn.clientSecret')} hint={d.hasSecret ? t('signIn.secretKept') : t('signIn.secretHint')}>
                <Input type="password" autoComplete="new-password" value={v.clientSecret} onChange={(e) => set({ clientSecret: e.target.value })} />
              </Field>
              <Toggle checked={v.requireMfa} onChange={(requireMfa) => set({ requireMfa })} label={t('signIn.requireMfa')} description={t('signIn.requireMfaDesc')} />
              <Toggle checked={v.autoProvision} onChange={(autoProvision) => set({ autoProvision })} label={t('signIn.autoProvision')} description={t('signIn.autoProvisionDesc')} />
              <Field label={t('signIn.domains')} hint={t('signIn.domainsHint')}>
                <Input value={domains} onChange={(e) => setDomains(e.target.value)} placeholder="contoso.com, contoso.nl" />
              </Field>
              <Field label={t('signIn.defaultGroup')} hint={t('signIn.defaultGroupHint')}>
                <Select value={v.defaultGroupId} onChange={(e) => set({ defaultGroupId: e.target.value })}>
                  <option value="">{t('signIn.noDefaultGroup')}</option>
                  {groups.data?.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
                </Select>
              </Field>
              <div className="border-t border-border pt-4">
                <Toggle checked={v.groupSync} onChange={(groupSync) => set({ groupSync })} label={t('signIn.groupSync')} description={t('signIn.groupSyncDesc')} />
                {v.groupSync && (
                  <Field label={t('signIn.interval')} className="mt-3 max-w-48">
                    <Input inputMode="numeric" value={v.syncIntervalMinutes} onChange={(e) => set({ syncIntervalMinutes: Math.max(0, Number(e.target.value) || 0) })} />
                  </Field>
                )}
              </div>
              <div className="space-y-4 border-t border-border pt-4">
                <Toggle checked={!!v.fileAccess} onChange={(fileAccess) => set({ fileAccess })} label={t('m365.admin.fileAccess')} description={t('m365.admin.fileAccessDesc')} />
                {v.fileAccess && (
                  <div className="space-y-4 border-l-2 border-border pl-4">
                    <p className="text-[12.5px] text-muted">{t('m365.admin.consent')}</p>
                    <Field label={t('m365.admin.interval')} hint={t('m365.admin.intervalHint')} className="max-w-md">
                      <Input
                        type="number"
                        min={5}
                        max={1440}
                        className="max-w-32"
                        value={v.fileAccessCheckMinutes || ''}
                        onChange={(e) => set({ fileAccessCheckMinutes: Number(e.target.value) || 0 })}
                        onBlur={() => set({ fileAccessCheckMinutes: Math.min(1440, Math.max(5, Math.round(v.fileAccessCheckMinutes) || 60)) })}
                      />
                    </Field>
                    <Toggle checked={!!v.fileAccessStrict} onChange={(fileAccessStrict) => set({ fileAccessStrict })} label={t('m365.admin.strict')} description={t('m365.admin.strictDesc')} />
                    {v.fileAccessStrict && (
                      <p className="flex items-start gap-2 rounded-md bg-warning-soft px-3 py-2 text-[13px] text-warning" role="status">
                        <TriangleAlert className="mt-0.5 size-4 shrink-0" />{t('m365.admin.strictWarn')}
                      </p>
                    )}
                  </div>
                )}
              </div>
              {test.data && (
                test.data.ok ? (
                  <p className="flex items-center gap-2 rounded-md bg-success-soft px-3 py-2 text-[13px] text-success"><CheckCircle2 className="size-4" />{t('signIn.testOk')}</p>
                ) : (
                  <p className="flex items-start gap-2 rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger"><XCircle className="mt-0.5 size-4 shrink-0" /><span className="break-words">{test.data.error}</span></p>
                )
              )}
              <ErrorNote error={save.error ?? test.error} />
              <div className="flex justify-end gap-2">
                <Button loading={test.isPending} onClick={() => test.mutate()} disabled={!v.tenantId || !v.clientId}>{t('signIn.test')}</Button>
                <Button variant="primary" icon={<Save className="size-4" />} loading={save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
              </div>
            </div>
          </Card>

          <div className="space-y-6 xl:col-span-2">
            <Card>
              <CardHeader icon={<ShieldCheck className="size-4" />} title={t('signIn.setup')} />
              <ol className="list-decimal space-y-2 py-4 pr-5 pl-10 text-[13px]">
                {(t('signIn.steps', { returnObjects: true }) as string[]).map((s) => <li key={s}>{s}</li>)}
              </ol>
              <div className="space-y-2 border-t border-border px-5 py-4 text-[12.5px]">
                <div><span className="font-medium">{t('signIn.permSignIn')}</span><p className="text-muted">{d.permissions.signIn}</p></div>
                <div><span className="font-medium">{t('signIn.permSync')}</span><p className="text-muted">{d.permissions.groupSync}</p></div>
              </div>
            </Card>

            {d.groupSync && (
              <Card>
                <CardHeader
                  icon={<RefreshCw className="size-4" />}
                  title={t('signIn.syncTitle')}
                  action={<Button size="sm" loading={sync.isPending || st?.running} onClick={() => sync.mutate()}>{t('signIn.syncNow')}</Button>}
                />
                <div className="space-y-1.5 px-5 py-4 text-[13px]">
                  {!st?.lastRun || new Date(st.lastRun).getFullYear() < 2000 ? (
                    <p className="text-muted">{t('signIn.neverSynced')}</p>
                  ) : (
                    <>
                      <div className="flex items-center gap-2">
                        {st.lastOk ? <Badge tone="success">{t('signIn.syncOk')}</Badge> : <Badge tone="danger">{t('signIn.syncFailed')}</Badge>}
                        <span className="text-muted">{formatDate(st.lastRun, i18n.language)}</span>
                      </div>
                      {st.error && <p className="text-danger">{st.error}</p>}
                      <p className="text-muted">{t('signIn.syncStats', { groups: st.groups, users: st.users, created: st.created, disabled: st.disabled })}</p>
                    </>
                  )}
                  {sync.data && !sync.data.ok && <p className="text-danger">{sync.data.error}</p>}
                </div>
              </Card>
            )}

            <Card>
              <CardHeader icon={<KeyRound className="size-4" />} title={t('signIn.tokenTitle')} description={t('signIn.tokenDesc')} />
              <div className="space-y-3 p-5">
                {auth.data && (
                  <Toggle
                    checked={auth.data.tokenLogin}
                    onChange={(on) => token.mutate(on)}
                    disabled={token.isPending}
                    label={t('signIn.tokenLogin')}
                    description={t('signIn.tokenAdmins', { count: auth.data.adminAccounts })}
                  />
                )}
                <ErrorNote error={token.error} />
              </div>
            </Card>
          </div>
        </div>
      )}
    </>
  )
}
