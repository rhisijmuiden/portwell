import { useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'
import { createBrowserRouter, RouterProvider } from 'react-router'
import { Layout } from './components/Layout'
import { LogoMark } from './components/Logo'
import { api } from './lib/api'
import { placeholderPages } from './nav'
import { Account } from './pages/Account'
import { ActivityPage } from './pages/Activity'
import { Connections } from './pages/Connections'
import { Dashboard } from './pages/Dashboard'
import { Groups } from './pages/Groups'
import { InfoPage } from './pages/InfoPage'
import { Invite } from './pages/Invite'
import { Login } from './pages/Login'
import { Placeholder } from './pages/Placeholder'
import { Protocols } from './pages/Protocols'
import { Shares } from './pages/Shares'
import { SignIn } from './pages/SignIn'
import { Storage } from './pages/Storage'
import { Users } from './pages/Users'

function adminRouter() {
  return createBrowserRouter([
    {
      path: '/',
      element: <Layout />,
      children: [
        { index: true, element: <Dashboard /> },
        { path: 'connections', element: <Connections /> },
        { path: 'users', element: <Users /> },
        { path: 'groups', element: <Groups /> },
        { path: 'sign-in', element: <SignIn /> },
        { path: 'storage', element: <Storage /> },
        { path: 'shares', element: <Shares /> },
        { path: 'protocols', element: <Protocols /> },
        { path: 'activity', element: <ActivityPage /> },
        { path: 'account', element: <Account /> },
        { path: 'info', element: <InfoPage /> },
        ...placeholderPages.map((item) => ({ path: item.path.slice(1), element: <Placeholder item={item} /> })),
        { path: '*', element: <Dashboard /> },
      ],
    },
  ])
}

function userRouter() {
  return createBrowserRouter([
    {
      path: '/',
      element: <Layout />,
      children: [
        { index: true, element: <Account /> },
        { path: 'account', element: <Account /> },
        { path: 'info', element: <InfoPage /> },
        { path: '*', element: <Account /> },
      ],
    },
  ])
}

const inviteMatch = window.location.pathname.match(/^\/invite\/([^/]+)$/)

export function App() {
  const session = useQuery({ queryKey: ['session'], queryFn: api.session })
  const admin = !!session.data?.admin
  const authenticated = !!session.data?.authenticated
  const router = useMemo(() => (authenticated ? (admin ? adminRouter() : userRouter()) : null), [authenticated, admin])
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
