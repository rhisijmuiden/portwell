import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './App'
import './i18n'
import './index.css'
import { ApiError } from './lib/api'
import { initTheme } from './lib/theme'

initTheme()

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      refetchOnWindowFocus: false,
      retry: (count, err) => !(err instanceof ApiError && err.status < 500) && count < 2,
    },
  },
})

// A 401 anywhere means the session expired: go back to the sign-in screen.
queryClient.getQueryCache().subscribe((e) => {
  const err = e.query.state.error
  if (e.type === 'updated' && err instanceof ApiError && err.status === 401 && e.query.queryKey[0] !== 'session' && e.query.queryKey[0] !== 'public') {
    queryClient.setQueryData(['session'], { authenticated: false })
  }
})

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <App />
    </QueryClientProvider>
  </StrictMode>,
)
