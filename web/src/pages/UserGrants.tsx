import { useQuery } from '@tanstack/react-query'
import { FolderTree, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { PermBadges, PermPicker, permPresets, Select } from '../components/form'
import { api, type Perm, type Share } from '../lib/api'

export interface UserGrantInput { shareId: string; permissions: Perm[] }

const order: Perm[] = permPresets.full

/** What a member of these groups gets on a share through its group grants. */
export function viaGroups(share: Share | undefined, groupIds: string[]): Perm[] {
  if (!share) return []
  const got = new Set<Perm>()
  for (const g of share.grants) {
    if (g.subjectType === 'group' && groupIds.includes(g.subjectId)) for (const p of g.effective ?? []) got.add(p)
  }
  return order.filter((p) => got.has(p))
}

/**
 * Rights per share for one user. A row here replaces what the user gets on
 * that share through groups; removing the row falls back to the groups.
 */
export function UserGrantsEditor({ groupIds, value, onChange }: { groupIds: string[]; value: UserGrantInput[]; onChange: (v: UserGrantInput[]) => void }) {
  const { t } = useTranslation()
  const shares = useQuery({ queryKey: ['shares'], queryFn: api.shares })
  const byId = new Map((shares.data ?? []).map((s) => [s.id, s]))
  const taken = new Set(value.map((g) => g.shareId))
  const free = (shares.data ?? []).filter((s) => !taken.has(s.id))

  return (
    <div>
      <div className="mb-2 flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <h3 className="text-[13.5px] font-semibold">{t('users.grants.title')}</h3>
          <p className="text-[12.5px] text-muted">{t('users.grants.desc')}</p>
        </div>
        <Select
          value=""
          className="w-56"
          aria-label={t('users.grants.add')}
          disabled={free.length === 0}
          onChange={(e) => {
            const id = e.target.value
            if (!id) return
            const inherited = viaGroups(byId.get(id), groupIds)
            onChange([...value, { shareId: id, permissions: inherited.length ? inherited : [...permPresets.readOnly] }])
          }}
        >
          <option value="">{t('users.grants.add')}</option>
          {free.map((s) => {
            const via = viaGroups(s, groupIds)
            return (
              <option key={s.id} value={s.id}>
                {s.name}{via.length ? ` · ${t('users.grants.hasViaGroups')}` : ''}
              </option>
            )
          })}
        </Select>
      </div>
      {shares.data && shares.data.length === 0 && <p className="text-[13px] text-muted">{t('users.grants.noShares')}</p>}
      <div className="rounded-md border border-border">
        {value.length === 0 && (
          <div className="flex items-center gap-3 px-3 py-3 text-[13px] text-muted">
            <FolderTree className="size-4 shrink-0" aria-hidden />
            {t('users.grants.empty')}
          </div>
        )}
        {value.map((g, i) => {
          const share = byId.get(g.shareId)
          const via = viaGroups(share, groupIds)
          return (
            <div key={g.shareId} className="border-b border-border px-3 py-3 last:border-0">
              <div className="mb-2 flex items-center gap-3">
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-[13.5px] font-medium">{share?.name ?? g.shareId}</span>
                  <span className="flex flex-wrap items-center gap-1.5 text-[12px] text-muted">
                    {t('users.grants.viaGroups')} <PermBadges perms={via} emptyLabel={t('users.grants.nothingViaGroups')} />
                  </span>
                </span>
                <button
                  type="button"
                  className="rounded p-1.5 text-muted hover:bg-surface-2 hover:text-danger"
                  aria-label={t('users.grants.remove')}
                  title={t('users.grants.remove')}
                  onClick={() => onChange(value.filter((_, j) => j !== i))}
                >
                  <X className="size-4" />
                </button>
              </div>
              <PermPicker compact label={share?.name} value={g.permissions} onChange={(permissions) => onChange(value.map((x, j) => (j === i ? { ...x, permissions } : x)))} />
              {g.permissions.length === 0 && <p className="mt-1.5 text-[12.5px] text-warning">{t('users.grants.noAccess')}</p>}
            </div>
          )
        })}
      </div>
    </div>
  )
}
