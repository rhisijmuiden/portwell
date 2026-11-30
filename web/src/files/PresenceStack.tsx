import clsx from 'clsx'
import { useTranslation } from 'react-i18next'
import type { PresenceConn } from '../lib/api'
import { byPerson } from '../lib/presence'

const hues = [184, 32, 262, 340, 150, 210, 12, 290]

function hueOf(id: string) {
  let h = 0
  for (const ch of id) h = (h * 31 + ch.charCodeAt(0)) >>> 0
  return hues[h % hues.length]
}

function initials(name: string) {
  return (
    name
      .split(/[\s@._-]+/)
      .filter(Boolean)
      .slice(0, 2)
      .map((p) => p[0]?.toUpperCase())
      .join('') || '?'
  )
}

export const protocolLabel: Record<string, string> = { web: 'Web', ftp: 'FTP', ftps: 'FTPS', sftp: 'SFTP', scp: 'SCP', webdav: 'WebDAV' }

/** Overlapping avatars of the people in a folder, with a live ring. */
export function PresenceStack({ conns, max = 4, size = 'md', className }: { conns: PresenceConn[]; max?: number; size?: 'sm' | 'md'; className?: string }) {
  const { t } = useTranslation()
  const people = byPerson(conns)
  if (people.length === 0) return null
  const shown = people.slice(0, max)
  const rest = people.length - shown.length
  const dim = size === 'sm' ? 'size-6 text-[10px]' : 'size-8 text-[11.5px]'
  return (
    <div className={clsx('flex items-center -space-x-2', className)} aria-label={t('presence.here', { count: people.length })}>
      {shown.map((p) => {
        const h = hueOf(p.userId)
        const label = `${p.name} · ${p.protocols.map((x) => protocolLabel[x] ?? x).join(', ')}`
        return (
          <span
            key={p.userId}
            title={label}
            className={clsx('pw-presence relative grid shrink-0 place-items-center rounded-full font-semibold text-white ring-2 ring-surface', dim)}
            style={{ background: `linear-gradient(135deg, hsl(${h} 70% 48%), hsl(${(h + 24) % 360} 72% 38%))` }}
          >
            {initials(p.name)}
            {size === 'md' && p.protocols.some((x) => x !== 'web') && (
              <span className="absolute -right-1 -bottom-1 rounded-[4px] bg-sidebar px-1 text-[8.5px] leading-[13px] font-bold tracking-wide text-harbor-300 ring-1 ring-surface">
                {(protocolLabel[p.protocols.find((x) => x !== 'web')!] ?? '').slice(0, 4)}
              </span>
            )}
          </span>
        )
      })}
      {rest > 0 && (
        <span className={clsx('relative grid shrink-0 place-items-center rounded-full bg-surface-2 font-semibold text-muted ring-2 ring-surface', dim)}>+{rest}</span>
      )}
    </div>
  )
}
