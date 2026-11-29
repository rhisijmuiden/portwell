import clsx from 'clsx'
import { Info, Languages, LogOut, Menu, Monitor, Moon, Sun } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { languages } from '../i18n'
import { useTheme, type ThemeChoice } from '../lib/theme'
import { Link } from 'react-router'
import { Avatar } from './form'
import { Badge } from './ui'

export function Topbar({ title, onMenu, onInfo, onLogout, updateAvailable, userName }: { title: string; onMenu: () => void; onInfo: () => void; onLogout: () => void; updateAvailable?: boolean; userName?: string }) {
  const { t, i18n } = useTranslation()
  const { theme, setTheme } = useTheme()
  const themes: { key: ThemeChoice; icon: typeof Sun }[] = [
    { key: 'light', icon: Sun },
    { key: 'dark', icon: Moon },
    { key: 'system', icon: Monitor },
  ]
  return (
    <header className="sticky top-0 z-20 flex h-16 items-center gap-3 border-b border-border bg-[color-mix(in_srgb,var(--pw-surface)_85%,transparent)] px-4 backdrop-blur-md sm:px-6">
      <button className="-ml-1 rounded-md p-2 text-muted hover:bg-surface-2 hover:text-fg lg:hidden" onClick={onMenu} aria-label={t('nav.openMenu')}>
        <Menu className="size-5" />
      </button>
      <div className="min-w-0 flex-1 truncate text-[15px] font-semibold">{title}</div>

      <label className="relative hidden items-center sm:flex" title={t('topbar.language')}>
        <Languages className="pointer-events-none absolute left-2.5 size-4 text-muted" aria-hidden />
        <select
          className="h-9 appearance-none rounded-md border border-border bg-surface pr-3 pl-8 text-[13px] font-medium hover:border-border-strong"
          value={i18n.resolvedLanguage}
          onChange={(e) => i18n.changeLanguage(e.target.value)}
          aria-label={t('topbar.language')}
        >
          {languages.map((l) => (
            <option key={l.code} value={l.code}>{l.label}</option>
          ))}
        </select>
      </label>

      <div className="hidden items-center rounded-md border border-border bg-surface p-0.5 sm:flex" role="radiogroup" aria-label={t('topbar.theme.label')}>
        {themes.map(({ key, icon: Icon }) => (
          <button
            key={key}
            role="radio"
            aria-checked={theme === key}
            title={t(`topbar.theme.${key}`)}
            onClick={() => setTheme(key)}
            className={clsx('grid size-7 place-items-center rounded-[5px] transition-colors', theme === key ? 'bg-primary-soft text-primary-soft-fg' : 'text-muted hover:text-fg')}
          >
            <Icon className="size-4" />
            <span className="sr-only">{t(`topbar.theme.${key}`)}</span>
          </button>
        ))}
      </div>

      <button
        onClick={onInfo}
        className="relative inline-flex h-9 items-center gap-2 rounded-md border border-border bg-surface px-3 text-[13px] font-medium shadow-sm hover:border-border-strong hover:bg-surface-2"
      >
        <Info className="size-4 text-primary" />
        <span className="hidden sm:inline">{t('topbar.info')}</span>
        {updateAvailable && (
          <Badge tone="accent" className="absolute -top-2 -right-2 px-1.5 py-0 text-[10px]">1</Badge>
        )}
      </button>
      {userName && (
        <Link to="/account" className="hidden items-center gap-2 rounded-md py-1 pr-2 pl-1 text-[13px] font-medium hover:bg-surface-2 md:flex" title={t('nav.account')}>
          <Avatar name={userName} />
          <span className="max-w-40 truncate">{userName}</span>
        </Link>
      )}
      <button onClick={onLogout} className="rounded-md p-2 text-muted hover:bg-surface-2 hover:text-fg" title={t('topbar.signOut')} aria-label={t('topbar.signOut')}>
        <LogOut className="size-[18px]" />
      </button>
    </header>
  )
}
