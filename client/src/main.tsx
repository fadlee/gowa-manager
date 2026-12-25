import React, { useEffect } from 'react'
import ReactDOM from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createBrowserRouter, RouterProvider, useRouteError } from 'react-router-dom'
import App from './App'
import { Button } from './components/ui/button'
import { AuthProvider } from './lib/auth'
import { ThemeProvider } from './lib/theme'
import { PreferencesProvider } from './lib/preferences'
import './index.css'

// After an upgrade, a page that was already open asks for chunks the new build
// no longer has. Reload to pick up the new build, but not over and over when the
// chunk stays unavailable: then LoadError is shown.
const RELOADED_AT_KEY = 'chunk-reload-at'
function reloadedRecently() {
  try {
    if (Date.now() - Number(sessionStorage.getItem(RELOADED_AT_KEY)) < 60_000) return true
    sessionStorage.setItem(RELOADED_AT_KEY, String(Date.now()))
    return false
  } catch {
    // Storage is blocked or full: do not reload a page that is itself a reload.
    const [navigation] = performance.getEntriesByType('navigation') as PerformanceNavigationTiming[]
    return navigation?.type === 'reload'
  }
}
window.addEventListener('vite:preloadError', () => {
  if (reloadedRecently()) return
  window.location.reload()
})

function LoadError() {
  const error = useRouteError()
  useEffect(() => console.error(error), [error])
  return (
    <div role="alert" className="flex min-h-screen flex-col items-center justify-center gap-4 p-6 text-center">
      <p className="text-gray-700 dark:text-gray-300">This page could not be loaded. Check the connection to the manager and try again.</p>
      <Button onClick={() => window.location.reload()}>Reload</Button>
    </div>
  )
}

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 30000,
      refetchOnWindowFocus: false,
    },
  },
})

// A data router, so pages can block navigation (useBlocker) while they
// hold unsaved changes. App keeps its own <Routes> under the catch-all route.
const router = createBrowserRouter([
  {
    path: '*',
    errorElement: <LoadError />,
    element: (
      <QueryClientProvider client={queryClient}>
        <AuthProvider>
          <PreferencesProvider>
            <App />
          </PreferencesProvider>
        </AuthProvider>
      </QueryClientProvider>
    ),
  },
])

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ThemeProvider>
      <RouterProvider router={router} />
    </ThemeProvider>
  </React.StrictMode>,
)
