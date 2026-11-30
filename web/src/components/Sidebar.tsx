import clsx from 'clsx'
import { X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { NavLink } from 'react-router'
import type { NavGroup } from '../nav'
import { LogoMark, Wordmark } from './Logo'

export function Sidebar({ open, onClose, version, navigation }: { open: boolean; onClose: () => void; version?: string; navigation: NavGroup[] }) {
  const { t } = useTranslation()
  return (
    <>
      <div
        className={clsx('fixed inset-0 z-30 bg-black/40 backdrop-blur-[2px] transition-opacity lg:hidden', open ? 'opacity-100' : 'pointer-events-none opacity-0')}
        onClick={onClose}
        aria-hidden
      />
      <aside
        className={clsx(
          'fixed inset-y-0 left-0 z-40 flex w-64 flex-col bg-sidebar text-sidebar-fg transition-transform duration-200 ease-pw',
          'lg:translate-x-0',
          open ? 'translate-x-0' : '-translate-x-full',
        )}
        aria-label="Main"
      >
        <div className="flex h-16 items-center gap-2.5 px-5">
          <LogoMark className="size-8" />
          <Wordmark className="text-sidebar-strong" />
          <button className="ml-auto rounded-md p-1.5 text-sidebar-fg hover:bg-white/5 lg:hidden" onClick={onClose} aria-label={t('nav.closeMenu')}>
            <X className="size-5" />
          </button>
        </div>
        <nav className="flex-1 overflow-y-auto px-3 pb-4">
          {navigation.map((group) => (
            <div key={group.key} className="mt-5 first:mt-2">
              <div className="px-3 pb-1.5 text-[11px] font-semibold tracking-[0.08em] text-[var(--pw-ink-500)] uppercase">
                {t(`nav.sections.${group.key}`)}
              </div>
              <ul className="space-y-0.5">
                {group.items.map((item) => (
                  <li key={item.key}>
                    <NavLink
                      to={item.path}
                      end={item.path === '/'}
                      onClick={onClose}
                      className={({ isActive }) =>
                        clsx(
                          'group relative flex items-center gap-3 rounded-md px-3 py-2 text-[13.5px] font-medium transition-colors duration-150',
                          isActive ? 'bg-sidebar-active text-sidebar-strong' : 'hover:bg-white/[0.04] hover:text-sidebar-strong',
                        )
                      }
                    >
                      {({ isActive }) => (
                        <>
                          {isActive && <span className="absolute inset-y-1.5 left-0 w-[3px] rounded-full bg-harbor-400" aria-hidden />}
                          <item.icon className={clsx('size-[18px]', isActive ? 'text-harbor-300' : 'text-[var(--pw-ink-500)] group-hover:text-sidebar-fg')} strokeWidth={1.75} />
                          {t(`nav.${item.key}`)}
                        </>
                      )}
                    </NavLink>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </nav>
        <div className="border-t border-white/5 px-5 py-3 text-[12px] text-[var(--pw-ink-500)]">
          {t('app.tagline')}
          {version && <span className="float-right font-mono">v{version}</span>}
        </div>
      </aside>
    </>
  )
}
