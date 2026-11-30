import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { Bug, CircleAlert, CircleCheck, Gauge, History, Settings2, ShieldCheck, Trash2 } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { ErrorNote, Field, formatBytes, Input, Select, Toggle } from '../components/form'
import { Badge, Button, Card, CardHeader, PageHeader, Tabs } from '../components/ui'
import { protectionApi, type ProtectionSettings } from '../lib/protection'
import { BinTable } from './Trash'

type Tab = 'settings' | 'trash' | 'quarantine'

/** Admin page: recycle bin, versions, quota warnings and virus scanning. */
export function Protection() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [tab, setTab] = useState<Tab>(() => (window.location.hash === '#quarantine' ? 'quarantine' : 'settings'))
  const stats = useQuery({ queryKey: ['protection-stats'], queryFn: protectionApi.stats, refetchInterval: 30_000 })
  const settings = useQuery({ queryKey: ['protection-settings'], queryFn: protectionApi.settings })
  const [s, setS] = useState<ProtectionSettings | null>(null)
  useEffect(() => {
    if (settings.data) setS(settings.data)
  }, [settings.data])
  const save = useMutation({ mutationFn: protectionApi.saveSettings, onSuccess: (d) => qc.setQueryData(['protection-settings'], d) })
  const dirty = !!s && !!settings.data && JSON.stringify(s) !== JSON.stringify(settings.data)
  const st = stats.data

  return (
    <>
      <PageHeader
        title={t('protection.title')}
        description={t('protection.desc')}
        actions={tab === 'settings' && dirty && <Button variant="primary" loading={save.isPending} onClick={() => s && save.mutate(s)}>{t('common.save')}</Button>}
      />
      <div className="mb-6 grid gap-4 sm:grid-cols-3">
        <StatCard icon={<Trash2 className="size-4" />} label={t('protection.stat.trash')} value={st ? t('protection.stat.items', { count: st.trashItems }) : '…'} sub={st && formatBytes(st.trashBytes)} on={s?.trash.enabled} onClick={() => setTab('trash')} />
        <StatCard icon={<History className="size-4" />} label={t('protection.stat.versions')} value={st ? t('protection.stat.versionCount', { count: st.versionCount }) : '…'} sub={st && formatBytes(st.versionBytes)} on={s?.versions.enabled} />
        <StatCard
          icon={<Bug className="size-4" />}
          label={t('protection.stat.quarantine')}
          value={st ? t('protection.stat.items', { count: st.quarantineItems }) : '…'}
          sub={s?.antivirus.enabled ? t('protection.scanOn') : t('protection.scanOff')}
          on={s?.antivirus.enabled}
          danger={!!st?.quarantineItems}
          onClick={() => setTab('quarantine')}
        />
      </div>
      <Tabs
        value={tab}
        onChange={setTab}
        items={[
          { key: 'settings', label: t('protection.tabs.settings'), icon: <Settings2 className="size-4" /> },
          { key: 'trash', label: t('protection.tabs.trash'), icon: <Trash2 className="size-4" /> },
          { key: 'quarantine', label: t('protection.tabs.quarantine'), icon: <Bug className="size-4" /> },
        ]}
      />
      {tab === 'settings' && (
        <>
          <ErrorNote error={settings.error ?? save.error} />
          {s && <SettingsForm s={s} setS={setS} />}
          {save.isSuccess && !dirty && <p className="mt-3 text-[12.5px] text-success">{t('settings.saved')}</p>}
        </>
      )}
      {tab === 'trash' && <AdminBin kind="trash" />}
      {tab === 'quarantine' && <AdminBin kind="quarantine" />}
    </>
  )
}

function StatCard({ icon, label, value, sub, on, danger, onClick }: { icon: ReactNode; label: string; value: string; sub?: ReactNode; on?: boolean; danger?: boolean; onClick?: () => void }) {
  const { t } = useTranslation()
  return (
    <Card className={clsx('p-4', onClick && 'cursor-pointer transition-shadow hover:shadow-md')} onClick={onClick}>
      <div className="flex items-center gap-3">
        <div className={clsx('grid size-9 place-items-center rounded-md', danger ? 'bg-danger-soft text-danger' : 'bg-primary-soft text-primary-soft-fg')}>{icon}</div>
        <div className="min-w-0 flex-1">
          <div className="text-[12.5px] text-muted">{label}</div>
          <div className="text-lg font-semibold tabular-nums">{value}</div>
        </div>
        {on !== undefined && <Badge tone={on ? 'success' : 'neutral'}>{on ? t('protection.on') : t('protection.off')}</Badge>}
      </div>
      {sub && <div className="mt-2 text-[12px] text-muted">{sub}</div>}
    </Card>
  )
}

function num(v: string, min: number, max: number) {
  const n = Math.round(Number(v))
  return Number.isFinite(n) ? Math.min(max, Math.max(min, n)) : min
}

function SettingsForm({ s, setS }: { s: ProtectionSettings; setS: (s: ProtectionSettings) => void }) {
  const { t } = useTranslation()
  const set = <K extends keyof ProtectionSettings>(k: K, patch: Partial<ProtectionSettings[K]>) => setS({ ...s, [k]: { ...s[k], ...patch } })
  const test = useMutation({ mutationFn: () => protectionApi.testAntivirus(s.antivirus.address) })
  const av = s.antivirus
  return (
    <div className="grid gap-6 xl:grid-cols-2">
      <Card>
        <CardHeader icon={<Trash2 className="size-4" />} title={t('protection.trash.title')} description={t('protection.trash.desc')} />
        <div className="space-y-5 p-5">
          <Toggle checked={s.trash.enabled} onChange={(v) => set('trash', { enabled: v })} label={t('protection.trash.enabled')} description={t('protection.trash.enabledDesc')} />
          <Field label={t('protection.trash.days')} hint={t('protection.trash.daysHint')}>
            <Input type="number" min={1} max={3650} className="w-32" value={s.trash.days} onChange={(e) => set('trash', { days: num(e.target.value, 1, 3650) })} />
          </Field>
        </div>
      </Card>
      <Card>
        <CardHeader icon={<History className="size-4" />} title={t('protection.versions.title')} description={t('protection.versions.desc')} />
        <div className="space-y-5 p-5">
          <Toggle checked={s.versions.enabled} onChange={(v) => set('versions', { enabled: v })} label={t('protection.versions.enabled')} description={t('protection.versions.enabledDesc')} />
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('protection.versions.keep')} hint={t('protection.versions.keepHint')}>
              <Input type="number" min={1} max={1000} value={s.versions.keep} onChange={(e) => set('versions', { keep: num(e.target.value, 1, 1000) })} />
            </Field>
            <Field label={t('protection.versions.days')} hint={t('protection.versions.daysHint')}>
              <Input type="number" min={1} max={3650} value={s.versions.days} onChange={(e) => set('versions', { days: num(e.target.value, 1, 3650) })} />
            </Field>
          </div>
        </div>
      </Card>
      <Card>
        <CardHeader
          icon={<Gauge className="size-4" />}
          title={t('protection.quota.title')}
          description={t('protection.quota.desc')}
          action={<Link to="/quotas" className="text-[13px] font-medium whitespace-nowrap text-primary hover:underline">{t('protection.quota.manage')}</Link>}
        />
        <div className="space-y-5 p-5">
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('protection.quota.warn')} hint={t('protection.quota.warnHint')}>
              <div className="flex items-center gap-2">
                <Input type="number" min={50} max={100} className="w-24" value={s.quota.warnPercent} onChange={(e) => set('quota', { warnPercent: num(e.target.value, 50, 100) })} />
                <span className="text-muted">%</span>
              </div>
            </Field>
            <Field label={t('protection.quota.scan')} hint={t('protection.quota.scanHint')}>
              <Input type="number" min={5} max={1440} value={s.quota.scanMinutes} onChange={(e) => set('quota', { scanMinutes: num(e.target.value, 5, 1440) })} />
            </Field>
          </div>
          <Toggle checked={s.quota.notifyUser} onChange={(v) => set('quota', { notifyUser: v })} label={t('protection.quota.notify')} description={t('protection.quota.notifyDesc')} />
        </div>
      </Card>
      <Card>
        <CardHeader icon={<ShieldCheck className="size-4" />} title={t('protection.av.title')} description={t('protection.av.desc')} />
        <div className="space-y-5 p-5">
          <Toggle checked={av.enabled} onChange={(v) => set('antivirus', { enabled: v })} label={t('protection.av.enabled')} description={t('protection.av.enabledDesc')} />
          <Field label={t('protection.av.address')} hint={t('protection.av.addressHint')}>
            <div className="flex gap-2">
              <Input value={av.address} onChange={(e) => set('antivirus', { address: e.target.value })} className="font-mono text-[13px]" placeholder="tcp://127.0.0.1:3310" />
              <Button loading={test.isPending} disabled={!av.address.trim()} onClick={() => test.mutate()}>{t('protection.av.test')}</Button>
            </div>
          </Field>
          {test.data && (
            <div className={clsx('pw-animate-in flex items-start gap-2 rounded-md px-3 py-2 text-[13px]', test.data.ok && test.data.eicarDetected ? 'bg-success-soft text-success' : 'bg-danger-soft text-danger')}>
              {test.data.ok && test.data.eicarDetected ? <CircleCheck className="mt-0.5 size-4 shrink-0" /> : <CircleAlert className="mt-0.5 size-4 shrink-0" />}
              <span>
                {test.data.ok
                  ? test.data.eicarDetected
                    ? t('protection.av.testOk', { version: test.data.version })
                    : t('protection.av.testNoDetect', { version: test.data.version, error: test.data.scanError ?? '' })
                  : t('protection.av.testFail', { error: test.data.error })}
              </span>
            </div>
          )}
          <ErrorNote error={test.error} />
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('protection.av.action')}>
              <Select value={av.action} onChange={(e) => set('antivirus', { action: e.target.value as 'quarantine' | 'delete' })}>
                <option value="quarantine">{t('protection.av.quarantine')}</option>
                <option value="delete">{t('protection.av.delete')}</option>
              </Select>
            </Field>
            <Field label={t('protection.av.onError')}>
              <Select value={av.onError} onChange={(e) => set('antivirus', { onError: e.target.value as 'allow' | 'block' })}>
                <option value="allow">{t('protection.av.allow')}</option>
                <option value="block">{t('protection.av.block')}</option>
              </Select>
            </Field>
            <Field label={t('protection.av.maxSize')}>
              <div className="flex items-center gap-2">
                <Input type="number" min={1} max={4096} value={av.maxSizeMb} onChange={(e) => set('antivirus', { maxSizeMb: num(e.target.value, 1, 4096) })} />
                <span className="text-muted">MB</span>
              </div>
            </Field>
          </div>
          <Toggle checked={av.notifyAdmins} onChange={(v) => set('antivirus', { notifyAdmins: v })} label={t('protection.av.notify')} description={t('protection.av.notifyDesc')} />
          <p className="rounded-md bg-surface-2 px-3 py-2 text-[12.5px] text-muted">{t('protection.av.howto')}</p>
        </div>
      </Card>
    </div>
  )
}

function AdminBin({ kind }: { kind: 'trash' | 'quarantine' }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['admin-bin', kind], queryFn: () => protectionApi.allBin(kind) })
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['admin-bin'] })
    qc.invalidateQueries({ queryKey: ['protection-stats'] })
  }
  const restore = useMutation({ mutationFn: protectionApi.adminRestore, onSuccess: refresh })
  const purge = useMutation({ mutationFn: protectionApi.adminPurge, onSuccess: refresh })
  return (
    <>
      <ErrorNote error={q.error ?? restore.error ?? purge.error} />
      {kind === 'quarantine' && <p className="mb-4 rounded-md bg-warning-soft px-3 py-2 text-[13px] text-warning">{t('quarantine.warning')}</p>}
      <BinTable
        admin
        quarantine={kind === 'quarantine'}
        items={q.data}
        loading={q.isLoading}
        busy={restore.isPending || purge.isPending}
        onRestore={(ids) => restore.mutate(ids)}
        onPurge={(ids) => purge.mutate(ids)}
        emptyTitle={kind === 'quarantine' ? t('quarantine.empty') : t('trash.emptyAdmin')}
        emptyDesc={kind === 'quarantine' ? t('quarantine.emptyDesc') : t('trash.emptyAdminDesc')}
      />
    </>
  )
}
