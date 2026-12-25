import type { LucideIcon } from 'lucide-react'
import {
  Activity, BarChart3, BellRing, CircleUser, DatabaseBackup, FolderOpen, FolderTree, Gauge, Link2, HardDrive, Info, KeyRound, LayoutDashboard, LockKeyhole, Mail, Network, RefreshCw, ScrollText, Settings, ShieldCheck, Trash2, Users, UsersRound,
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
      { key: 'statistics', path: '/statistics', icon: BarChart3 },
      { key: 'connections', path: '/connections', icon: Activity },
    ],
  },
  {
    key: 'access',
    items: [
      { key: 'users', path: '/users', icon: Users },
      { key: 'groups', path: '/groups', icon: UsersRound },
      { key: 'signIn', path: '/sign-in', icon: KeyRound },
      { key: 'security', path: '/security', icon: LockKeyhole },
    ],
  },
  {
    key: 'files',
    items: [
      { key: 'files', path: '/files', icon: FolderOpen },
      { key: 'sync', path: '/sync', icon: RefreshCw },
      { key: 'storage', path: '/storage', icon: HardDrive },
      { key: 'shares', path: '/shares', icon: FolderTree },
      { key: 'links', path: '/links', icon: Link2 },
      { key: 'trash', path: '/trash', icon: Trash2 },
      { key: 'quotas', path: '/quotas', icon: Gauge },
      { key: 'protection', path: '/protection', icon: ShieldCheck },
    ],
  },
  { key: 'services', items: [{ key: 'protocols', path: '/protocols', icon: Network }] },
  {
    key: 'system',
    items: [
      { key: 'mail', path: '/mail', icon: Mail },
      { key: 'backups', path: '/backups', icon: DatabaseBackup },
      { key: 'activity', path: '/activity', icon: ScrollText },
      { key: 'alerts', path: '/alerts', icon: BellRing },
      { key: 'settings', path: '/settings', icon: Settings },
      { key: 'info', path: '/info', icon: Info },
    ],
  },
  { key: 'personal', items: [{ key: 'account', path: '/account', icon: CircleUser }] },
]

/** Menu for users without admin rights. */
export const userNavigation: NavGroup[] = [
  {
    key: 'files',
    items: [
      { key: 'files', path: '/files', icon: FolderOpen },
      { key: 'myLinks', path: '/links', icon: Link2 },
      { key: 'sync', path: '/sync', icon: RefreshCw },
      { key: 'trash', path: '/trash', icon: Trash2 },
    ],
  },
  { key: 'personal', items: [{ key: 'account', path: '/account', icon: CircleUser }] },
  { key: 'system', items: [{ key: 'info', path: '/info', icon: Info }] },
]
