import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { CheckCircle2, Globe, ShieldCheck } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Checkbox, ErrorNote, Field, Input, Textarea, Toggle } from '../components/form'
import { Button, Card, CardHeader } from '../components/ui'
import { api } from '../lib/api'
import { syncApi, type SyncSettings } from '../lib/sync'

/** Who may have sync jobs of their own, and what those may do. */
export function Access() {
  const q = useQuery({ queryKey: ['sync-settings'], queryFn: syncApi.settings, refetchOnWindowFocus: false })
  return <><ErrorNote error={q.error} />{q.data && <Form initial={q.data} />}</>
}

function Form({ initial }: { initial: SyncSettings }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [s, setS] = useState(initial)
  const [networks, setNetworks] = useState(initial.networks.join('\n'))
  const [find, setFind] = useState('')
  const groups = useQuery({ queryKey: ['groups'], queryFn: api.groups })
  const users = useQuery({ queryKey: ['users'], queryFn: api.users })
  const set = (p: Partial<SyncSettings>) => { save.reset(); setS({ ...s, ...p }) }
  const save = useMutation({
    mutationFn: () => syncApi.saveSettings({ ...s, networks: networks.split(/[\n,;]+/).map((x) => x.trim()).filter(Boolean) }),
    onSuccess: (r) => { setS(r); setNetworks(r.networks.join('\n')); qc.setQueryData(['sync-settings'], r) },
  })
  const flip = (list: string[], id: string) => (list.includes(id) ? list.filter((x) => x !== id) : [...list, id])
  const people = (users.data ?? []).filter((u) => !u.effectiveAdmin && `${u.displayName} ${u.username}`.toLowerCase().includes(find.trim().toLowerCase()))
  return (
    <div className="space-y-6">
      <Card>
        <CardHeader icon={<ShieldCheck className="size-4" />} title={t('sync.access.title')} description={t('sync.access.desc')} />
        <div className="space-y-5 p-5">
          <div className="grid gap-3 sm:grid-cols-3" role="radiogroup" aria-label={t('sync.access.title')}>
            {(['nobody', 'selected', 'everyone'] as const).map((a) => (
              <button key={a} type="button" role="radio" aria-checked={s.access === a} onClick={() => set({ access: a })}
                className={clsx('rounded-lg border p-4 text-left', s.access === a ? 'border-primary bg-primary-soft/60 ring-2 ring-[var(--pw-ring)]' : 'border-border hover:border-border-strong')}>
                <span className="block text-[13.5px] font-semibold">{t(`sync.access.${a}`)}</span>
                <span className="mt-0.5 block text-[12.5px] text-muted">{t(`sync.access.${a}Desc`)}</span>
              </button>
            ))}
          </div>
          {s.access === 'selected' && (
            <div className="grid gap-5 sm:grid-cols-2">
              <fieldset>
                <legend className="mb-2 text-[13px] font-medium">{t('sync.access.groups')}</legend>
                <div className="flex max-h-60 flex-col gap-2 overflow-y-auto rounded-md border border-border p-3">
                  {groups.data?.map((g) => <Checkbox key={g.id} checked={s.groups.includes(g.id)} onChange={() => set({ groups: flip(s.groups, g.id) })} label={g.name} />)}
                  {groups.data?.length === 0 && <p className="text-[13px] text-muted">{t('sync.access.noGroups')}</p>}
                </div>
              </fieldset>
              <fieldset>
                <legend className="mb-2 text-[13px] font-medium">{t('sync.access.users')}</legend>
                <div className="rounded-md border border-border">
                  <input value={find} onChange={(e) => setFind(e.target.value)} placeholder={t('sync.access.find')} aria-label={t('sync.access.find')} className="h-9 w-full rounded-t-md border-b border-border bg-transparent px-3 text-[13px] outline-none focus:bg-surface-2" />
                  <div className="flex max-h-[203px] flex-col gap-2 overflow-y-auto p-3">
                    {people.map((u) => <Checkbox key={u.id} checked={s.users.includes(u.id)} onChange={() => set({ users: flip(s.users, u.id) })} label={u.displayName || u.username} />)}
                    {users.data && people.length === 0 && <p className="text-[13px] text-muted">{t('sync.access.noUsers')}</p>}
                  </div>
                </div>
              </fieldset>
            </div>
          )}
          {s.access !== 'nobody' && (
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t('sync.access.minMinutes')} hint={t('sync.access.minMinutesHint')}><Input type="number" min={1} max={1440} value={s.minMinutes || ''} onChange={(e) => set({ minMinutes: Number(e.target.value) || 0 })} /></Field>
              <Field label={t('sync.access.maxJobs')} hint={t('sync.access.maxJobsHint')}><Input type="number" min={1} max={1000} value={s.maxJobs || ''} onChange={(e) => set({ maxJobs: Number(e.target.value) || 0 })} /></Field>
            </div>
          )}
          <p className="text-[13px] text-muted">{t('sync.access.rights')}</p>
        </div>
      </Card>
      {s.access !== 'nobody' && (
        <Card>
          <CardHeader icon={<Globe className="size-4" />} title={t('sync.access.remotes')} description={t('sync.access.remotesDesc')} />
          <div className="space-y-5 p-5">
            <Toggle checked={s.remotes} onChange={(remotes) => set({ remotes })} label={t('sync.access.allowRemotes')} description={t('sync.access.allowRemotesDesc')} />
            {s.remotes && <Field label={t('sync.access.networks')} hint={t('sync.access.networksHint')}><Textarea value={networks} onChange={(e) => { save.reset(); setNetworks(e.target.value) }} placeholder={'192.168.10.20\n10.0.5.0/24'} className="min-h-20 font-mono text-[12.5px]" spellCheck={false} /></Field>}
          </div>
        </Card>
      )}
      <ErrorNote error={save.error} />
      <div className="flex items-center justify-end gap-3">
        {save.isSuccess && <span className="inline-flex items-center gap-1.5 text-[13px] text-success" role="status"><CheckCircle2 className="size-4" />{t('sync.access.saved')}</span>}
        <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
      </div>
    </div>
  )
}
