import { useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'
import { createBrowserRouter, Navigate, RouterProvider } from 'react-router'
import { Layout } from './components/Layout'
import { LogoMark } from './components/Logo'
import { api } from './lib/api'
import { Account } from './pages/Account'
import { ActivityPage } from './pages/Activity'
import { Alerts } from './pages/Alerts'
import { Backups } from './pages/Backups'
import { Mail } from './pages/Mail'
import { Connect } from './pages/Connect'
import { Connections } from './pages/Connections'
import { Dashboard } from './pages/Dashboard'
import { Files } from './pages/Files'
import { Groups } from './pages/Groups'
import { InfoPage } from './pages/InfoPage'
import { Invite } from './pages/Invite'
import { Links } from './pages/Links'
import { Login } from './pages/Login'
import { Protocols } from './pages/Protocols'
import { PublicLink } from './pages/PublicLink'
import { Security } from './pages/Security'
import { Settings } from './pages/Settings'
import { Shares } from './pages/Shares'
import { Statistics } from './pages/Statistics'
import { SignIn } from './pages/SignIn'
import { Storage } from './pages/Storage'
import { Users } from './pages/Users'
import { Protection } from './protection/Protection'
import { Quotas } from './protection/Quotas'
import { Trash } from './protection/Trash'
import { SyncJobPage } from './sync/SyncJobPage'
import { SyncPage } from './sync/SyncPage'

function adminRouter() {
  return createBrowserRouter([
    {
      path: '/',
      element: <Layout />,
      children: [
        { index: true, element: <Dashboard /> },
        { path: 'connections', element: <Connections /> },
        { path: 'files', element: <Files /> },
        { path: 'links', element: <Links admin /> },
        { path: 'sync', element: <SyncPage /> },
        { path: 'sync/:id', element: <SyncJobPage /> },
        { path: 'settings', element: <Settings /> },
        { path: 'users', element: <Users /> },
        { path: 'groups', element: <Groups /> },
        { path: 'sign-in', element: <SignIn /> },
        { path: 'security', element: <Security /> },
        { path: 'storage', element: <Storage /> },
        { path: 'shares', element: <Shares /> },
        { path: 'protocols', element: <Protocols /> },
        { path: 'activity', element: <ActivityPage /> },
        { path: 'alerts', element: <Alerts /> },
        { path: 'statistics', element: <Statistics /> },
        { path: 'account', element: <Account /> },
        { path: 'connect', element: <Connect /> },
        { path: 'info', element: <InfoPage /> },
        { path: 'mail', element: <Mail /> },
        { path: 'backups', element: <Backups /> },
        { path: 'trash', element: <Trash /> },
        { path: 'quotas', element: <Quotas /> },
        { path: 'protection', element: <Protection /> },
        { path: '*', element: <Dashboard /> },
      ],
    },
  ])
}

function userRouter(sync: boolean) {
  return createBrowserRouter([
    {
      path: '/',
      element: <Layout />,
      children: [
        { index: true, element: <Navigate to="/files" replace /> },
        { path: 'files', element: <Files /> },
        { path: 'links', element: <Links /> },
        ...(sync ? [{ path: 'sync', element: <SyncPage /> }, { path: 'sync/:id', element: <SyncJobPage /> }] : []),
        { path: 'trash', element: <Trash /> },
        { path: 'account', element: <Account /> },
        { path: 'connect', element: <Connect /> },
        { path: 'info', element: <InfoPage /> },
        { path: '*', element: <Navigate to="/files" replace /> },
      ],
    },
  ])
}

const inviteMatch = window.location.pathname.match(/^\/invite\/([^/]+)$/)
const linkMatch = window.location.pathname.match(/^\/s\/([^/]+)\/?$/)

export function App() {
  if (linkMatch) return <PublicLink token={decodeURIComponent(linkMatch[1])} />
  return <SignedIn />
}

function SignedIn() {
  const session = useQuery({ queryKey: ['session'], queryFn: api.session })
  const admin = !!session.data?.admin
  const authenticated = !!session.data?.authenticated
  const sync = !!session.data?.sync
  const router = useMemo(() => (authenticated ? (admin ? adminRouter() : userRouter(sync)) : null), [authenticated, admin, sync])
  if (inviteMatch && !authenticated) return <Invite token={decodeURIComponent(inviteMatch[1])} />
  if (session.isLoading) {
    return (
      <div className="grid h-full place-items-center bg-sidebar">
        <LogoMark className="size-12 animate-pulse" />
      </div>
    )
  }
  if (!router) return <Login />
  return <RouterProvider router={router} />
}
