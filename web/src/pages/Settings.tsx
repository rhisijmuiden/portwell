import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { DatabaseBackup, Gauge, Link2, Mail, ShieldCheck } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { ErrorNote, Field, Input, Toggle } from '../components/form'
import { Button, Card, CardHeader, PageHeader } from '../components/ui'
import { api, type LinkSettings } from '../lib/api'

export function Settings() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['link-settings'], queryFn: api.linkSettings })
  const [s, setS] = useState<LinkSettings | null>(null)
  useEffect(() => {
    if (q.data) setS(q.data)
  }, [q.data])
  const saveM = useMutation({
    mutationFn: api.saveLinkSettings,
    onSuccess: (d) => {
      qc.setQueryData(['link-settings'], d)
      qc.invalidateQueries({ queryKey: ['link-policy'] })
    },
  })
  const dirty = !!s && !!q.data && JSON.stringify(s) !== JSON.stringify(q.data)
  const set = (patch: Partial<LinkSettings>) => s && setS({ ...s, ...patch })
  return (
    <>
      <PageHeader
        title={t('settings.title')}
        description={t('settings.desc')}
        actions={dirty && <Button variant="primary" loading={saveM.isPending} onClick={() => s && saveM.mutate(s)}>{t('common.save')}</Button>}
      />
      <ErrorNote error={q.error ?? saveM.error} />
      <div className="grid gap-6 xl:grid-cols-5">
        <Card className="xl:col-span-3">
          <CardHeader icon={<Link2 className="size-4" />} title={t('settings.links.title')} description={t('settings.links.desc')} action={<Link to="/links" className="text-[13px] font-medium whitespace-nowrap text-primary hover:underline">{t('settings.links.manage')}</Link>} />
          {s && (
            <div className="space-y-5 p-5">
              <Toggle checked={s.enabled} onChange={(v) => set({ enabled: v })} label={t('settings.links.enabled')} description={t('settings.links.enabledDesc')} />
              <Toggle disabled={!s.enabled} checked={s.allowUpload} onChange={(v) => set({ allowUpload: v })} label={t('settings.links.upload')} description={t('settings.links.uploadDesc')} />
              <Toggle disabled={!s.enabled} checked={s.allowRequests} onChange={(v) => set({ allowRequests: v })} label={t('settings.links.requests')} description={t('settings.links.requestsDesc')} />
              <Toggle disabled={!s.enabled} checked={s.requirePassword} onChange={(v) => set({ requirePassword: v })} label={t('settings.links.password')} description={t('settings.links.passwordDesc')} />
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={t('settings.links.maxDays')} hint={t('settings.links.maxDaysHint')}>
                  <Input type="number" min={0} max={3650} disabled={!s.enabled} value={s.maxDays} onChange={(e) => set({ maxDays: Math.max(0, Number(e.target.value) || 0) })} />
                </Field>
                <Field label={t('settings.links.defaultDays')} hint={t('settings.links.defaultDaysHint')}>
                  <Input type="number" min={0} max={3650} disabled={!s.enabled} value={s.defaultDays} onChange={(e) => set({ defaultDays: Math.max(0, Number(e.target.value) || 0) })} />
                </Field>
              </div>
              {saveM.isSuccess && !dirty && <p className="text-[12.5px] text-success">{t('settings.saved')}</p>}
            </div>
          )}
        </Card>
        <div className="space-y-6 xl:col-span-2">
          {[
            { to: '/mail', icon: Mail, key: 'mail' },
            { to: '/backups', icon: DatabaseBackup, key: 'backups' },
            { to: '/protection', icon: ShieldCheck, key: 'protection' },
            { to: '/quotas', icon: Gauge, key: 'quotas' },
          ].map((x) => (
            <Link key={x.key} to={x.to} className="block">
              <Card className="flex items-start gap-3 p-5 transition-shadow hover:shadow-md">
                <div className="grid size-9 shrink-0 place-items-center rounded-md bg-primary-soft text-primary-soft-fg"><x.icon className="size-4" /></div>
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2 font-semibold">{t(`nav.${x.key}`)}</div>
                  <p className="mt-0.5 text-[13px] text-muted">{t(`settings.later.${x.key}`)}</p>
                </div>
              </Card>
            </Link>
          ))}
        </div>
      </div>
    </>
  )
}
