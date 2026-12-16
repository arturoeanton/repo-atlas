import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import '@xyflow/react/dist/style.css'
import './styles/base.css'
import { AppRoutes } from './App'
import { ApiError, UNAUTHORIZED_EVENT } from './api/client'
import { FileViewerProvider } from './components/FileViewer'
import { HighlightProvider } from './components/Highlight'
import { AISettingsProvider } from './components/ai/AISettings'

const qc = new QueryClient({
  defaultOptions: {
    queries: {
      refetchOnWindowFocus: false,
      staleTime: 30_000,
      // Client errors (401/403/404/429…) won't change on an immediate retry.
      retry: (n, e) => n < 1 && !(e instanceof ApiError && e.status < 500),
    },
  },
})
// A 401 anywhere re-checks the session: RequireAuth then sends the user to /login?next=….
window.addEventListener(UNAUTHORIZED_EVENT, () => { void qc.invalidateQueries({ queryKey: ['me'] }) })

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={qc}>
      <BrowserRouter>
        <FileViewerProvider>
          <HighlightProvider>
            <AISettingsProvider>
              <AppRoutes />
            </AISettingsProvider>
          </HighlightProvider>
        </FileViewerProvider>
      </BrowserRouter>
    </QueryClientProvider>
  </StrictMode>,
)
