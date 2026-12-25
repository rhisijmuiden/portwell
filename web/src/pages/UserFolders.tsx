import { useQuery } from '@tanstack/react-query'
import { FolderLock, FolderPlus, X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Field, Input, PermPicker, permPresets, Select } from '../components/form'
import { Button } from '../components/ui'
import { api, type UserFolderInput } from '../lib/api'
import { FolderBrowser } from './Shares'

/** Suggests a folder path for a user, for example /users/jan. */
export function suggestedPath(username: string): string {
  const safe = username.trim().toLowerCase().split('@')[0].replace(/[^a-z0-9._-]+/g, '-').replace(/^-+|-+$/g, '')
  return safe ? `/users/${safe}` : '/users/'
}

/**
 * Editor for the folders an admin assigns directly to one user: a path on
 * a storage backend (for example a file share) with that user's
 * permissions. Changes are saved together with the user.
 */
export function UserFoldersEditor({ username, value, onChange }: { username: string; value: UserFolderInput[]; onChange: (v: UserFolderInput[]) => void }) {
  const { t } = useTranslation()
  const backends = useQuery({ queryKey: ['backends'], queryFn: api.backends })
  const [browsing, setBrowsing] = useState<number | null>(null)
  const update = (i: number, p: Partial<UserFolderInput>) => onChange(value.map((f, j) => (j === i ? { ...f, ...p } : f)))
  const firstBackend = backends.data?.[0]?.id ?? ''

  const add = () => {
    const names = new Set(value.map((f) => f.name.toLowerCase()))
    let name = t('users.folders.defaultName')
    for (let n = 2; names.has(name.toLowerCase()); n++) name = `${t('users.folders.defaultName')} ${n}`
    onChange([...value, { name, backendId: firstBackend, path: suggestedPath(username), permissions: [...permPresets.full] }])
  }

  return (
    <div>
      <div className="mb-2 flex items-center justify-between gap-3">
        <div>
          <h3 className="text-[13.5px] font-semibold">{t('users.folders.title')}</h3>
          <p className="text-[12.5px] text-muted">{t('users.folders.desc')}</p>
        </div>
        <Button size="sm" icon={<FolderPlus className="size-4" />} onClick={add} disabled={!backends.data?.length}>
          {t('users.folders.add')}
        </Button>
      </div>
      {backends.data && backends.data.length === 0 && <p className="text-[13px] text-muted">{t('users.folders.needBackend')}</p>}
      <div className="space-y-3">
        {value.length === 0 && backends.data && backends.data.length > 0 && (
          <div className="flex items-center gap-3 rounded-md border border-dashed border-border px-3 py-3 text-[13px] text-muted">
            <FolderLock className="size-4 shrink-0" />
            {t('users.folders.empty')}
          </div>
        )}
        {value.map((f, i) => (
          <div key={f.id ?? `new-${i}`} className="rounded-lg border border-border bg-surface-2/40 p-3">
            <div className="grid gap-3 sm:grid-cols-[1fr_1fr_auto]">
              <Field label={t('users.folders.name')} hint={t('users.folders.nameHint')}>
                <Input value={f.name} onChange={(e) => update(i, { name: e.target.value })} />
              </Field>
              <Field label={t('shares.field.backend')}>
                <Select value={f.backendId} onChange={(e) => update(i, { backendId: e.target.value })}>
                  {backends.data?.map((b) => <option key={b.id} value={b.id}>{b.name} ({t(`storage.types.${b.type}`)})</option>)}
                </Select>
              </Field>
              <div className="flex items-start justify-end pt-6">
                <button
                  type="button"
                  className="rounded p-1.5 text-muted hover:bg-surface-2 hover:text-danger"
                  aria-label={t('common.remove')}
                  title={t('common.remove')}
                  onClick={() => { onChange(value.filter((_, j) => j !== i)); setBrowsing(null) }}
                >
                  <X className="size-4" />
                </button>
              </div>
              <Field label={t('users.folders.path')} hint={t('users.folders.pathHint')} className="sm:col-span-3">
                <div className="flex gap-2">
                  <Input value={f.path} onChange={(e) => update(i, { path: e.target.value })} className="font-mono text-[13px]" placeholder={suggestedPath(username)} />
                  <Button type="button" onClick={() => setBrowsing(browsing === i ? null : i)} disabled={!f.backendId}>{t('shares.browse')}</Button>
                </div>
              </Field>
              {browsing === i && f.backendId && (
                <div className="sm:col-span-3">
                  <FolderBrowser backendId={f.backendId} start="/" onPick={(p) => { update(i, { path: p }); setBrowsing(null) }} />
                </div>
              )}
              <div className="sm:col-span-3">
                <div className="mb-1.5 text-[13px] font-medium">{t('users.folders.permissions')}</div>
                <PermPicker compact value={f.permissions} onChange={(permissions) => update(i, { permissions })} label={t('users.folders.permissions')} />
                {!f.permissions.includes('list') && <p className="mt-1.5 text-[12.5px] text-danger">{t('users.folders.needRead')}</p>}
              </div>
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}
