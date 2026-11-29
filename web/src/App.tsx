import { useQuery } from '@tanstack/react-query'
import { createBrowserRouter, RouterProvider } from 'react-router'
import { Layout } from './components/Layout'
import { LogoMark } from './components/Logo'
import { api } from './lib/api'
import { placeholderPages } from './nav'
import { Dashboard } from './pages/Dashboard'
import { InfoPage } from './pages/InfoPage'
import { Login } from './pages/Login'
import { Placeholder } from './pages/Placeholder'

const router = createBrowserRouter([
  {
    path: '/',
    element: <Layout />,
    children: [
      { index: true, element: <Dashboard /> },
      { path: 'info', element: <InfoPage /> },
      ...placeholderPages.map((item) => ({ path: item.path.slice(1), element: <Placeholder item={item} /> })),
      { path: '*', element: <Dashboard /> },
    ],
  },
])

export function App() {
  const session = useQuery({ queryKey: ['session'], queryFn: api.session })
  if (session.isLoading) {
    return (
      <div className="grid h-full place-items-center bg-sidebar">
        <LogoMark className="size-12 animate-pulse" />
      </div>
    )
  }
  if (!session.data?.authenticated) return <Login />
  return <RouterProvider router={router} />
}
