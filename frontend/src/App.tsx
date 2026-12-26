import { Suspense, lazy, useEffect } from 'react';
import { BrowserRouter, Route, Routes, useLocation } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Toaster } from 'sonner';
import { runtime } from '@/lib/runtime';
import {
  applyLocaleToDom,
  applyThemeToDom,
  useSessionStore,
} from '@/stores/session';
import { PortalRoutes } from '@/features/portal';
import { ErrorBoundary, PageLoader } from '@/components/ui';

// Operator console is code-split into separate lazy chunks so unauthenticated
// visitors on / never download console modules.
const LazyConsoleApp = lazy(() => import('@/features/console/ConsoleApp'));

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: 1,
      staleTime: 30_000,
      refetchOnWindowFocus: false,
    },
  },
});

function AppRuntimeSync() {
  const theme = useSessionStore((s) => s.theme);
  const locale = useSessionStore((s) => s.locale);
  const token = useSessionStore((s) => s.token);
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const loadBootstrap = useSessionStore((s) => s.loadBootstrap);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);

  useEffect(() => {
    applyThemeToDom(theme);
    if (theme !== 'system' || typeof window === 'undefined' || !window.matchMedia) {
      return;
    }
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = () => applyThemeToDom('system');
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, [theme]);

  useEffect(() => {
    applyLocaleToDom(locale);
  }, [locale]);

  useEffect(() => {
    if (!bootstrap) {
      void loadBootstrap();
    }
  }, [bootstrap, loadBootstrap]);

  useEffect(() => {
    if (token) {
      void refreshProfile();
    }
  }, [token, refreshProfile]);

  return null;
}

function AppRoutes() {
  const location = useLocation();
  const consoleBase = runtime.consolePrefix.replace(/\/+$/, '');
  const consoleRoutePattern = `${consoleBase}/*`;

  return (
    <ErrorBoundary resetKey={`${location.pathname}${location.search}`}>
      <Routes>
        <Route
          path={consoleRoutePattern}
          element={
            <Suspense
              fallback={
                <div className="flex min-h-screen items-center justify-center bg-[var(--surface-canvas)]">
                  <PageLoader />
                </div>
              }
            >
              <LazyConsoleApp />
            </Suspense>
          }
        />
        <Route path="/*" element={<PortalRoutes />} />
      </Routes>
    </ErrorBoundary>
  );
}

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <AppRuntimeSync />
      <BrowserRouter>
        <AppRoutes />
      </BrowserRouter>
      <Toaster position="top-right" richColors />
    </QueryClientProvider>
  );
}

export default App;
