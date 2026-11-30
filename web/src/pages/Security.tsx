import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Ban, Gauge, Globe, Plus, Save, ShieldAlert, ShieldCheck, Smartphone, Trash2, Unlock } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BandwidthFields } from '../components/Bandwidth'
import { EmptyState, ErrorNote, Field, Input, Select, Table, Td, Textarea, Th, Toggle } from '../components/form'
import { Badge, Button, Card, CardHeader, Mono, PageHeader, Tabs } from '../components/ui'
import { formatDate } from '../lib/format'
import { secApi, secProtocols, type IPRule, type SecProtocol, type SecuritySettings } from '../lib/security'

type Tab = 'access' | 'bruteForce' | 'twoFactor' | 'bandwidth'

/** Toggle chips for a set of protocols. */
function ProtocolChips({ value, onChange, allLabel }: { value: SecProtocol[]; onChange: (v: SecProtocol[]) => void; allLabel?: string }) {
  const { t } = useTranslation()
  return (
    <div className="inline-flex flex-wrap items-center gap-1">
      {secProtocols.map((p) => {
        const on = value.includes(p)
        return (
          <button
            key={p}
            type="button"
            aria-pressed={on}
            onClick={() => onChange(on ? value.filter((x) => x !== p) : secProtocols.filter((x) => x === p || value.includes(x)))}
            className={`h-7 rounded-md px-2.5 text-[12.5px] font-medium ring-1 transition-colors ring-inset ${on ? 'bg-primary-soft text-primary-soft-fg ring-transparent' : 'text-muted ring-border hover:text-fg'}`}
          >
            {t(`security.proto.${p}`)}
          </button>
        )
      })}
      {allLabel && value.length === 0 && <span className="ml-1 text-[12px] text-muted">{allLabel}</span>}
    </div>
  )
}

export function Security() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['security'], queryFn: secApi.security, refetchInterval: 15_000 })
  const [tab, setTab] = useState<Tab>('access')
  const [v, setV] = useState<SecuritySettings | null>(null)
  const [dirty, setDirty] = useState(false)
  useEffect(() => {
    if (q.data && !dirty) setV(q.data.settings)
  }, [q.data, dirty])
  const save = useMutation({
    mutationFn: () => secApi.saveSecurity(v!),
    onSuccess: (d) => {
      qc.setQueryData(['security'], d)
      setDirty(false)
      setV(d.settings)
    },
  })
  const unblock = useMutation({ mutationFn: secApi.unblock, onSuccess: (d) => qc.setQueryData(['security'], { ...d, settings: q.data?.settings ?? d.settings }) })

  const header = (
    <PageHeader
      title={t('security.title')}
      description={t('security.desc')}
      actions={<Button variant="primary" icon={<Save className="size-4" />} loading={save.isPending} disabled={!dirty} onClick={() => save.mutate()}>{t('common.save')}</Button>}
    />
  )
  if (!v || !q.data) return <>{header}<ErrorNote error={q.error} /></>
  const set = (fn: (s: SecuritySettings) => SecuritySettings) => {
    setV(fn(v))
    setDirty(true)
  }
  const setRule = (i: number, patch: Partial<IPRule>) => set((s) => ({ ...s, rules: s.rules.map((r, j) => (j === i ? { ...r, ...patch } : r)) }))
  const bf = v.bruteForce
  const blocks = q.data.blocks

  return (
    <>
      {header}
      <Tabs<Tab>
        value={tab}
        onChange={setTab}
        items={[
          { key: 'access', label: t('security.tabs.access'), icon: <Globe className="size-4" /> },
          { key: 'bruteForce', label: <>{t('security.tabs.bruteForce')}{blocks.length > 0 && <Badge tone="danger">{blocks.length}</Badge>}</>, icon: <ShieldAlert className="size-4" /> },
          { key: 'twoFactor', label: t('security.tabs.twoFactor'), icon: <Smartphone className="size-4" /> },
          { key: 'bandwidth', label: t('security.tabs.bandwidth'), icon: <Gauge className="size-4" /> },
        ]}
      />
      {dirty && <p className="mb-4 rounded-md bg-warning-soft px-3 py-2 text-[13px] text-warning">{t('security.unsaved')}</p>}
      <div className="mb-4"><ErrorNote error={save.error ?? unblock.error} /></div>

      {tab === 'access' && (
        <div className="space-y-6">
          <Card>
            <CardHeader
              icon={<Globe className="size-4" />}
              title={t('security.rules.title')}
              description={t('security.rules.desc')}
              action={<Button size="sm" icon={<Plus className="size-4" />} onClick={() => set((s) => ({ ...s, rules: [...s.rules, { cidr: '', action: 'allow', protocols: [], note: '' }] }))}>{t('security.rules.add')}</Button>}
            />
            <div className="border-b border-border px-5 py-3 text-[13px] text-muted">
              {t('security.rules.yourIp')} <Mono className="text-fg">{q.data.yourIp}</Mono>
              <button type="button" className="ml-2 font-medium text-primary hover:underline" onClick={() => set((s) => ({ ...s, rules: [...s.rules, { cidr: q.data.yourIp, action: 'allow', protocols: [], note: t('security.rules.myAddress') }] }))}>
                {t('security.rules.addMine')}
              </button>
            </div>
            {v.rules.length === 0 ? (
              <EmptyState icon={<Globe className="size-6" />} title={t('security.rules.empty')} description={t('security.rules.emptyDesc')} />
            ) : (
              <Table>
                <thead>
                  <tr>
                    <Th>{t('security.rules.col.address')}</Th>
                    <Th>{t('security.rules.col.action')}</Th>
                    <Th>{t('security.rules.col.protocols')}</Th>
                    <Th>{t('security.rules.col.note')}</Th>
                    <Th className="w-0" />
                  </tr>
                </thead>
                <tbody>
                  {v.rules.map((r, i) => (
                    <tr key={i}>
                      <Td className="min-w-44"><Input value={r.cidr} onChange={(e) => setRule(i, { cidr: e.target.value })} placeholder="203.0.113.0/24" className="font-mono text-[13px]" aria-label={t('security.rules.col.address')} /></Td>
                      <Td className="min-w-36">
                        <Select value={r.action} onChange={(e) => setRule(i, { action: e.target.value as IPRule['action'] })} aria-label={t('security.rules.col.action')}>
                          <option value="allow">{t('security.rules.allow')}</option>
                          <option value="deny">{t('security.rules.deny')}</option>
                        </Select>
                      </Td>
                      <Td><ProtocolChips value={r.protocols} onChange={(protocols) => setRule(i, { protocols })} allLabel={t('security.rules.allProtocols')} /></Td>
                      <Td className="min-w-40"><Input value={r.note} onChange={(e) => setRule(i, { note: e.target.value })} placeholder={t('security.rules.notePlaceholder')} aria-label={t('security.rules.col.note')} /></Td>
                      <Td>
                        <Button size="sm" variant="ghost" icon={<Trash2 className="size-4" />} className="hover:text-danger" onClick={() => set((s) => ({ ...s, rules: s.rules.filter((_, j) => j !== i) }))}>
                          <span className="sr-only">{t('common.remove')}</span>
                        </Button>
                      </Td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Card>
          <Card>
            <CardHeader icon={<ShieldCheck className="size-4" />} title={t('security.allowlist.title')} description={t('security.allowlist.desc')} />
            <div className="grid gap-4 p-5 sm:grid-cols-2">
              {secProtocols.map((p) => (
                <Toggle
                  key={p}
                  checked={v.allowlistOnly.includes(p)}
                  onChange={(on) => set((s) => ({ ...s, allowlistOnly: on ? [...s.allowlistOnly, p] : s.allowlistOnly.filter((x) => x !== p) }))}
                  label={t(`security.proto.${p}`)}
                  description={t(`security.allowlist.${p}`)}
                />
              ))}
            </div>
            <p className="border-t border-border px-5 py-3 text-[12.5px] text-muted">{t('security.allowlist.recovery')}</p>
          </Card>
        </div>
      )}

      {tab === 'bruteForce' && (
        <div className="grid gap-6 xl:grid-cols-5">
          <Card className="xl:col-span-2">
            <CardHeader icon={<ShieldAlert className="size-4" />} title={t('security.bf.title')} description={t('security.bf.desc')} action={<Toggle checked={bf.enabled} onChange={(enabled) => set((s) => ({ ...s, bruteForce: { ...s.bruteForce, enabled } }))} label={<span className="sr-only">{t('security.bf.title')}</span>} />} />
            <div className="space-y-4 p-5">
              <div className="grid gap-4 sm:grid-cols-3 xl:grid-cols-1 2xl:grid-cols-3">
                <Field label={t('security.bf.attempts')} hint={t('security.bf.attemptsHint')}>
                  <Input type="number" min={2} disabled={!bf.enabled} value={bf.maxAttempts} onChange={(e) => set((s) => ({ ...s, bruteForce: { ...s.bruteForce, maxAttempts: Number(e.target.value) || 0 } }))} />
                </Field>
                <Field label={t('security.bf.window')}>
                  <Input type="number" min={1} disabled={!bf.enabled} value={bf.windowMinutes} onChange={(e) => set((s) => ({ ...s, bruteForce: { ...s.bruteForce, windowMinutes: Number(e.target.value) || 0 } }))} />
                </Field>
                <Field label={t('security.bf.block')}>
                  <Input type="number" min={1} disabled={!bf.enabled} value={bf.blockMinutes} onChange={(e) => set((s) => ({ ...s, bruteForce: { ...s.bruteForce, blockMinutes: Number(e.target.value) || 0 } }))} />
                </Field>
              </div>
              <Field label={t('security.bf.protocols')}>
                <ProtocolChips value={bf.protocols} onChange={(protocols) => set((s) => ({ ...s, bruteForce: { ...s.bruteForce, protocols } }))} />
              </Field>
              <Field label={t('security.bf.exempt')} hint={t('security.bf.exemptHint')}>
                <Textarea
                  disabled={!bf.enabled}
                  value={bf.exempt.join('\n')}
                  onChange={(e) => set((s) => ({ ...s, bruteForce: { ...s.bruteForce, exempt: e.target.value.split('\n') } }))}
                  className="font-mono text-[12.5px]"
                  placeholder="192.168.0.0/16"
                />
              </Field>
            </div>
          </Card>
          <Card className="xl:col-span-3">
            <CardHeader
              icon={<Ban className="size-4" />}
              title={t('security.blocks.title')}
              description={t('security.blocks.desc')}
              action={blocks.length > 1 && <Button size="sm" icon={<Unlock className="size-4" />} loading={unblock.isPending} onClick={() => unblock.mutate({ all: true })}>{t('security.blocks.unblockAll')}</Button>}
            />
            {blocks.length === 0 ? (
              <EmptyState icon={<ShieldCheck className="size-6" />} title={t('security.blocks.empty')} description={t('security.blocks.emptyDesc')} />
            ) : (
              <Table>
                <thead>
                  <tr>
                    <Th>{t('security.blocks.col.address')}</Th>
                    <Th>{t('security.blocks.col.user')}</Th>
                    <Th>{t('security.blocks.col.protocol')}</Th>
                    <Th>{t('security.blocks.col.until')}</Th>
                    <Th className="w-0" />
                  </tr>
                </thead>
                <tbody>
                  {blocks.map((b) => (
                    <tr key={b.ip + '|' + (b.user ?? '')}>
                      <Td><Mono>{b.ip}</Mono></Td>
                      <Td>{b.user ? b.user : <Badge tone="danger">{t('security.blocks.allUsers')}</Badge>}</Td>
                      <Td>{t(`security.proto.${b.protocol}`, { defaultValue: b.protocol })}</Td>
                      <Td className="text-[13px] whitespace-nowrap text-muted">{formatDate(b.until, i18n.language)}</Td>
                      <Td>
                        <Button size="sm" variant="ghost" icon={<Unlock className="size-4" />} onClick={() => unblock.mutate({ ip: b.ip, user: b.user })}>{t('security.blocks.unblock')}</Button>
                      </Td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Card>
        </div>
      )}

      {tab === 'twoFactor' && (
        <Card>
          <CardHeader icon={<Smartphone className="size-4" />} title={t('security.mfa.title')} description={t('security.mfa.desc')} />
          <div className="grid gap-3 p-5 md:grid-cols-3">
            {(['optional', 'admins', 'all'] as const).map((p) => (
              <button
                key={p}
                type="button"
                onClick={() => set((s) => ({ ...s, twoFactor: { policy: p } }))}
                className={`rounded-lg border px-4 py-3 text-left transition-colors ${v.twoFactor.policy === p ? 'border-primary bg-primary-soft/60 ring-2 ring-[var(--pw-ring)]' : 'border-border hover:border-border-strong'}`}
              >
                <span className="block text-[13.5px] font-medium">{t(`security.mfa.policy.${p}`)}</span>
                <span className="mt-0.5 block text-[12.5px] text-muted">{t(`security.mfa.policy.${p}Desc`)}</span>
              </button>
            ))}
          </div>
          <div className="space-y-1.5 border-t border-border px-5 py-4 text-[13px] text-muted">
            <p>{t('security.mfa.noteEntra')}</p>
            <p>{t('security.mfa.noteProtocols')}</p>
            <p>{t('security.mfa.noteReset')}</p>
          </div>
        </Card>
      )}

      {tab === 'bandwidth' && (
        <Card>
          <CardHeader icon={<Gauge className="size-4" />} title={t('security.bw.title')} description={t('security.bw.desc')} />
          <div className="divide-y divide-border">
            {secProtocols.map((p) => (
              <div key={p} className="grid gap-4 px-5 py-4 lg:grid-cols-3">
                <div>
                  <div className="font-medium">{t(`security.proto.${p}`)}</div>
                  <p className="mt-0.5 text-[12.5px] text-muted">{t(`security.bw.${p}`)}</p>
                </div>
                <div className="lg:col-span-2">
                  <BandwidthFields
                    value={v.bandwidth[p] ?? { upKBps: 0, downKBps: 0 }}
                    onChange={(b) => set((s) => ({ ...s, bandwidth: { ...s.bandwidth, [p]: b } }))}
                  />
                </div>
              </div>
            ))}
          </div>
          <p className="border-t border-border px-5 py-3 text-[12.5px] text-muted">{t('security.bw.perUser')}</p>
        </Card>
      )}
    </>
  )
}
