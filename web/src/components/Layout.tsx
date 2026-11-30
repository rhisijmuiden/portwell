import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Outlet, useLocation } from 'react-router'
import { api } from '../lib/api'
import { navigation, userNavigation } from '../nav'
import { InfoDialog } from './InfoDialog'
import { Sidebar } from './Sidebar'
import { Topbar } from './Topbar'

export function Layout() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { pathname } = useLocation()
  const [menuOpen, setMenuOpen] = useState(false)
  const [infoOpen, setInfoOpen] = useState(false)
  const session = useQuery({ queryKey: ['session'], queryFn: api.session })
  const admin = !!session.data?.admin
  const nav = admin ? navigation : userNavigation
  const info = useQuery({ queryKey: ['info'], queryFn: api.info })
  const update = useQuery({
    queryKey: ['update', info.data?.channel],
    queryFn: () => api.checkUpdate(),
    enabled: !!info.data && admin,
    retry: false,
    staleTime: 10 * 60_000,
  })

  const items = nav.flatMap((g) => g.items)
  const current = items.find((i) => (i.path === '/' ? pathname === '/' : pathname.startsWith(i.path))) ?? (pathname === '/' && !admin ? items.find((i) => i.key === 'files') : undefined)

  return (
    <div className="min-h-full">
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded focus:bg-surface focus:px-3 focus:py-2">
        {t('app.skipToContent')}
      </a>
      <Sidebar open={menuOpen} onClose={() => setMenuOpen(false)} version={info.data?.build.version} navigation={nav} />
      <div className="lg:pl-64">
        <Topbar
          title={current ? t(`nav.${current.key}`) : t('app.name')}
          onMenu={() => setMenuOpen(true)}
          onInfo={() => setInfoOpen(true)}
          updateAvailable={admin && update.data?.updateAvailable}
          userName={session.data?.user ? session.data.user.displayName || session.data.user.username : t('topbar.tokenSession')}
          onLogout={async () => {
            await api.logout()
            qc.invalidateQueries({ queryKey: ['session'] })
          }}
        />
        <main id="main" className={pathname.startsWith('/files') || (!admin && pathname === '/') ? 'mx-auto max-w-[1400px] px-4 py-6 sm:px-8 sm:py-8' : 'mx-auto max-w-6xl px-4 py-6 sm:px-8 sm:py-8'}>
          <Outlet />
        </main>
      </div>
      <InfoDialog open={infoOpen} onClose={() => setInfoOpen(false)} admin={admin} />
    </div>
  )
}
