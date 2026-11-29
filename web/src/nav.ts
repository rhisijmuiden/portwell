import type { LucideIcon } from 'lucide-react'
import {
  Activity, CircleUser, DatabaseBackup, FolderTree, HardDrive, Info, KeyRound, LayoutDashboard, Mail, Network, ScrollText, Settings, Users, UsersRound,
} from 'lucide-react'

export interface NavItem {
  key: string // translation key under nav.* and route segment
  path: string
  icon: LucideIcon
}

export interface NavGroup {
  key: string
  items: NavItem[]
}

/** Admin menu (left sidebar). */
export const navigation: NavGroup[] = [
  {
    key: 'overview',
    items: [
      { key: 'dashboard', path: '/', icon: LayoutDashboard },
      { key: 'connections', path: '/connections', icon: Activity },
    ],
  },
  {
    key: 'access',
    items: [
      { key: 'users', path: '/users', icon: Users },
      { key: 'groups', path: '/groups', icon: UsersRound },
      { key: 'signIn', path: '/sign-in', icon: KeyRound },
    ],
  },
  {
    key: 'files',
    items: [
      { key: 'storage', path: '/storage', icon: HardDrive },
      { key: 'shares', path: '/shares', icon: FolderTree },
    ],
  },
  { key: 'services', items: [{ key: 'protocols', path: '/protocols', icon: Network }] },
  {
    key: 'system',
    items: [
      { key: 'mail', path: '/mail', icon: Mail },
      { key: 'backups', path: '/backups', icon: DatabaseBackup },
      { key: 'activity', path: '/activity', icon: ScrollText },
      { key: 'settings', path: '/settings', icon: Settings },
      { key: 'info', path: '/info', icon: Info },
    ],
  },
  { key: 'personal', items: [{ key: 'account', path: '/account', icon: CircleUser }] },
]

/** Menu for users without admin rights. */
export const userNavigation: NavGroup[] = [
  { key: 'personal', items: [{ key: 'account', path: '/account', icon: CircleUser }] },
  { key: 'system', items: [{ key: 'info', path: '/info', icon: Info }] },
]

/** Pages that later phases fill in. */
const later = new Set(['mail', 'backups', 'settings'])
export const placeholderPages = navigation.flatMap((g) => g.items).filter((i) => later.has(i.key))
