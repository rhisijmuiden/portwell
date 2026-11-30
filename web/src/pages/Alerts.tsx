import type { TFunction } from 'i18next'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { BellRing, Download, FolderOpen, MailWarning, Pencil, Plus, Send, ShieldAlert, Trash2, Wand2 } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Checkbox, ConfirmButton, EmptyState, ErrorNote, Field, Input, Modal, Select, Textarea, Toggle } from '../components/form'
import { Badge, Button, Card, PageHeader } from '../components/ui'
import { insightsApi, type AlertConfig, type AlertInput, type AlertRule } from '../lib/api'
import { relativeTime } from '../lib/format'
import { protocolNames } from './Activity'

const fileActions = ['upload', 'download', 'delete', 'rename', 'mkdir', 'copy', 'login']
const windows = [0, 5, 15, 60, 1440]

type Preset = 'folder' | 'failedLogins' | 'downloads' | 'custom'

const emptyConfig: AlertConfig = { actions: [], paths: [], users: [], protocols: [], onlyFailures: false, recipients: [], lang: '', windowMinutes: 5, threshold: 1 }

function presetConfig(p: Preset, recipients: string[]): AlertConfig {
  switch (p) {
    case 'folder':
      return { ...emptyConfig, recipients, actions: ['upload', 'delete', 'rename', 'mkdir', 'copy'], paths: ['/'] }
    case 'failedLogins':
      return { ...emptyConfig, recipients, actions: ['login'], onlyFailures: true, windowMinutes: 15, threshold: 5 }
    case 'downloads':
      return { ...emptyConfig, recipients, actions: ['download'], paths: ['/'], windowMinutes: 15 }
    default:
      return { ...emptyConfig, recipients }
  }
}

/** Splits a text box (comma or newline) into a clean list. */
const toList = (s: string) => s.split(/[\n,;]+/).map((x) => x.trim()).filter(Boolean)

export function Alerts() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['alerts'], queryFn: insightsApi.alerts })
  const [editing, setEditing] = useState<AlertRule | 'new' | null>(null)
  const save = useMutation({
    mutationFn: (r: AlertRule) => insightsApi.updateAlert(r.id, { name: r.name, enabled: !r.enabled, config: r.config }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['alerts'] }),
  })
  const del = useMutation({ mutationFn: insightsApi.deleteAlert, onSuccess: () => qc.invalidateQueries({ queryKey: ['alerts'] }) })
  const rules = q.data?.rules ?? []

  return (
    <>
      <PageHeader
        title={t('alerts.title')}
        description={t('alerts.desc')}
        actions={<Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>{t('alerts.new')}</Button>}
      />
      <ErrorNote error={q.error || save.error || del.error} />
      {q.data && !q.data.mailEnabled && (
        <div className="mb-4 flex items-start gap-3 rounded-lg border border-warning/30 bg-warning-soft px-4 py-3 text-[13px]">
          <MailWarning className="mt-0.5 size-4 shrink-0 text-warning" />
          <div>
            {t('alerts.noMail')}{' '}
            <Link to="/mail" className="font-medium text-primary hover:underline">{t('alerts.setupMail')}</Link>
          </div>
        </div>
      )}
      <Card>
        {q.data && rules.length === 0 ? (
          <EmptyState
            icon={<BellRing className="size-6" />}
            title={t('alerts.empty')}
            description={t('alerts.emptyDesc')}
            action={<Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setEditing('new')}>{t('alerts.new')}</Button>}
          />
        ) : (
          <ul className="divide-y divide-border">
            {rules.map((r) => (
              <li key={r.id} className="flex flex-wrap items-center gap-4 px-5 py-4">
                <div className={clsx('grid size-9 shrink-0 place-items-center rounded-md', r.enabled ? 'bg-primary-soft text-primary-soft-fg' : 'bg-surface-2 text-muted')}>
                  <BellRing className="size-4" />
                </div>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-semibold">{r.name}</span>
                    {!r.enabled && <Badge>{t('alerts.off')}</Badge>}
                  </div>
                  <p className="mt-0.5 truncate text-[13px] text-muted">{summary(r.config, t)}</p>
                </div>
                <div className="text-right text-[12.5px] text-muted">
                  {r.lastFiredAt ? t('alerts.lastFired', { when: relativeTime(r.lastFiredAt, i18n.language, t), count: r.firedCount }) : t('alerts.neverFired')}
                </div>
                <div className="flex items-center gap-1">
                  <div className="w-12"><Toggle checked={r.enabled} onChange={() => save.mutate(r)} label="" /></div>
                  <Button size="sm" variant="ghost" icon={<Pencil className="size-4" />} onClick={() => setEditing(r)} aria-label={t('common.edit')} />
                  <ConfirmButton icon={<Trash2 className="size-4" />} onConfirm={() => del.mutate(r.id)} loading={del.isPending}>{''}</ConfirmButton>
                </div>
              </li>
            ))}
          </ul>
        )}
      </Card>
      {editing && <RuleEditor rule={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
    </>
  )
}

function summary(c: AlertConfig, t: TFunction): string {
  const parts: string[] = []
  parts.push(c.actions.length ? c.actions.map((a) => t(`activity.actions.${a}`, { defaultValue: a })).join(', ') : t('alerts.anyAction'))
  if (c.onlyFailures) parts.push(t('alerts.onlyFailuresShort'))
  if (c.paths.length) parts.push(c.paths.join(', '))
  if (c.threshold > 1) parts.push(t('alerts.thresholdShort', { count: c.threshold, minutes: c.windowMinutes }))
  parts.push(`→ ${c.recipients.join(', ')}`)
  return parts.join(' · ')
}

function PresetButton({ active, icon, title, desc, onClick }: { active: boolean; icon: ReactNode; title: string; desc: string; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={clsx(
        'flex items-start gap-3 rounded-lg border p-3 text-left transition-colors',
        active ? 'border-primary bg-primary-soft/60' : 'border-border hover:border-border-strong hover:bg-surface-2',
      )}
    >
      <span className={clsx('mt-0.5 shrink-0', active ? 'text-primary' : 'text-muted')}>{icon}</span>
      <span>
        <span className="block text-[13.5px] font-medium">{title}</span>
        <span className="block text-[12.5px] text-muted">{desc}</span>
      </span>
    </button>
  )
}

function RuleEditor({ rule, onClose }: { rule: AlertRule | null; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [preset, setPreset] = useState<Preset>(rule ? 'custom' : 'folder')
  const [name, setName] = useState(rule?.name ?? t('alerts.presets.folder.name'))
  const [enabled, setEnabled] = useState(rule?.enabled ?? true)
  const [cfg, setCfg] = useState<AlertConfig>(rule?.config ?? presetConfig('folder', []))
  const [paths, setPaths] = useState((rule?.config.paths ?? ['/']).join('\n'))
  const [users, setUsers] = useState((rule?.config.users ?? []).join(', '))
  const [recipients, setRecipients] = useState((rule?.config.recipients ?? []).join(', '))
  const [testResult, setTestResult] = useState<{ ok: boolean; error?: string } | null>(null)
  const set = (p: Partial<AlertConfig>) => setCfg((c) => ({ ...c, ...p }))

  const input = (): AlertInput => ({
    name: name.trim(),
    enabled,
    config: { ...cfg, paths: toList(paths), users: toList(users), recipients: toList(recipients) },
  })
  const save = useMutation({
    mutationFn: () => (rule ? insightsApi.updateAlert(rule.id, input()) : insightsApi.createAlert(input())),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['alerts'] })
      onClose()
    },
  })
  const test = useMutation({ mutationFn: () => insightsApi.testAlert({ ...input(), name: name.trim() || t('alerts.title') }), onSuccess: setTestResult })

  const choose = (p: Preset) => {
    setPreset(p)
    const c = presetConfig(p, toList(recipients))
    setCfg(c)
    setPaths(c.paths.join('\n'))
    if (!name || !rule) setName(p === 'custom' ? '' : t(`alerts.presets.${p}.name`))
  }
  const toggle = (list: string[], v: string) => (list.includes(v) ? list.filter((x) => x !== v) : [...list, v])

  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={rule ? t('alerts.edit') : t('alerts.new')}
      description={t('alerts.editorDesc')}
      footer={
        <>
          <Button icon={<Send className="size-4" />} loading={test.isPending} onClick={() => test.mutate()} className="mr-auto">{t('alerts.sendTest')}</Button>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
        </>
      }
    >
      <div className="space-y-5">
        {!rule && (
          <div className="grid gap-2 sm:grid-cols-2">
            <PresetButton active={preset === 'folder'} icon={<FolderOpen className="size-5" />} title={t('alerts.presets.folder.title')} desc={t('alerts.presets.folder.desc')} onClick={() => choose('folder')} />
            <PresetButton active={preset === 'failedLogins'} icon={<ShieldAlert className="size-5" />} title={t('alerts.presets.failedLogins.title')} desc={t('alerts.presets.failedLogins.desc')} onClick={() => choose('failedLogins')} />
            <PresetButton active={preset === 'downloads'} icon={<Download className="size-5" />} title={t('alerts.presets.downloads.title')} desc={t('alerts.presets.downloads.desc')} onClick={() => choose('downloads')} />
            <PresetButton active={preset === 'custom'} icon={<Wand2 className="size-5" />} title={t('alerts.presets.custom.title')} desc={t('alerts.presets.custom.desc')} onClick={() => choose('custom')} />
          </div>
        )}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('alerts.f.name')}>
            <Input value={name} onChange={(e) => setName(e.target.value)} data-autofocus />
          </Field>
          <Field label={t('alerts.f.recipients')} hint={t('alerts.f.recipientsHint')}>
            <Input value={recipients} onChange={(e) => setRecipients(e.target.value)} placeholder="it@example.com" />
          </Field>
        </div>
        <Field label={t('alerts.f.paths')} hint={t('alerts.f.pathsHint')}>
          <Textarea className="min-h-20 font-mono text-[12.5px]" value={paths} onChange={(e) => setPaths(e.target.value)} placeholder={'/Projects/Contracts\n/Teams/*/Finance'} />
        </Field>
        <div>
          <span className="mb-1.5 block text-[13px] font-medium">{t('alerts.f.actions')}</span>
          <div className="flex flex-wrap gap-x-5 gap-y-2">
            {fileActions.map((a) => (
              <Checkbox key={a} checked={cfg.actions.includes(a)} onChange={() => set({ actions: toggle(cfg.actions, a) })} label={t(`activity.actions.${a}`)} />
            ))}
          </div>
          <span className="mt-1 block text-[12.5px] text-muted">{t('alerts.f.actionsHint')}</span>
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('alerts.f.users')} hint={t('alerts.f.usersHint')}>
            <Input value={users} onChange={(e) => setUsers(e.target.value)} placeholder="alex, sam" />
          </Field>
          <div>
            <span className="mb-1.5 block text-[13px] font-medium">{t('alerts.f.protocols')}</span>
            <div className="flex flex-wrap gap-x-4 gap-y-2">
              {protocolNames.map((p) => (
                <Checkbox key={p} checked={cfg.protocols.includes(p)} onChange={() => set({ protocols: toggle(cfg.protocols, p) })} label={p.toUpperCase()} />
              ))}
            </div>
          </div>
        </div>
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label={t('alerts.f.window')} hint={t('alerts.f.windowHint')}>
            <Select value={cfg.windowMinutes} onChange={(e) => set({ windowMinutes: Number(e.target.value) })}>
              {windows.map((w) => (
                <option key={w} value={w}>{t(`alerts.windows.${w}`)}</option>
              ))}
            </Select>
          </Field>
          <Field label={t('alerts.f.threshold')} hint={t('alerts.f.thresholdHint')}>
            <Input type="number" min={1} max={10000} value={cfg.threshold} onChange={(e) => set({ threshold: Math.max(1, Number(e.target.value) || 1) })} />
          </Field>
          <Field label={t('alerts.f.lang')}>
            <Select value={cfg.lang} onChange={(e) => set({ lang: e.target.value as AlertConfig['lang'] })}>
              <option value="">{t('alerts.f.langDefault')}</option>
              <option value="en">English</option>
              <option value="nl">Nederlands</option>
            </Select>
          </Field>
        </div>
        <div className="space-y-3 rounded-lg border border-border p-4">
          <Toggle checked={cfg.onlyFailures} onChange={(v) => set({ onlyFailures: v })} label={t('alerts.f.onlyFailures')} description={t('alerts.f.onlyFailuresHint')} />
          <Toggle checked={enabled} onChange={setEnabled} label={t('alerts.f.enabled')} />
        </div>
        {testResult && (
          <p className={clsx('rounded-md px-3 py-2 text-[13px]', testResult.ok ? 'bg-success-soft text-success' : 'bg-danger-soft text-danger')}>
            {testResult.ok ? t('alerts.testOk') : testResult.error}
          </p>
        )}
        <ErrorNote error={save.error || test.error} />
      </div>
    </Modal>
  )
}
