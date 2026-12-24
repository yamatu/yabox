import { useEffect, type ReactNode } from 'react';
import { Navigate, Route, Routes, useLocation } from 'react-router-dom';
import { useSessionStore } from '@/stores/session';
import { PortalLayout } from '@/components/layout/PortalLayout';
import { PageLoader } from '@/components/ui';
import {
  AuthCallbackPage,
  LoginPage,
  RecoverPage,
  RegisterPage,
} from '@/features/auth';
import { DashboardPage } from './DashboardPage';
import { PlansPage } from './PlansPage';
import { OrdersPage } from './OrdersPage';
import { NodesPage } from './NodesPage';
import { TrafficPage } from './TrafficPage';
import { ReferralsPage } from './ReferralsPage';
import { GiftCardsPage } from './GiftCardsPage';
import { TicketsPage } from './TicketsPage';
import { KnowledgePage } from './KnowledgePage';
import { ProfilePage } from './ProfilePage';

export function RequireAuth({ children }: { children: ReactNode }) {
  const token = useSessionStore((s) => s.token);
  const cookieAuthenticated = useSessionStore((s) => s.cookieAuthenticated);
  const hasCheckedSession = useSessionStore((s) => s.hasCheckedSession);
  const checkCookieSession = useSessionStore((s) => s.checkCookieSession);
  const location = useLocation();

  const isAuthenticated = Boolean(token || cookieAuthenticated);

  useEffect(() => {
    if (!isAuthenticated && !hasCheckedSession) {
      void checkCookieSession();
    }
  }, [isAuthenticated, hasCheckedSession, checkCookieSession]);

  if (!isAuthenticated && !hasCheckedSession) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-[var(--surface-canvas)]">
        <PageLoader />
      </div>
    );
  }

  if (!isAuthenticated) {
    const redirect = encodeURIComponent(`${location.pathname}${location.search}`);
    return <Navigate to={`/login?redirect=${redirect}`} replace />;
  }

  return <>{children}</>;
}

export function GuestOnly({ children }: { children: ReactNode }) {
  const token = useSessionStore((s) => s.token);
  const cookieAuthenticated = useSessionStore((s) => s.cookieAuthenticated);

  if (token || cookieAuthenticated) {
    return <Navigate to="/dashboard" replace />;
  }
  return <>{children}</>;
}

export const PORTAL_PAGE_MAP = {
  DashboardPage,
  PlansPage,
  OrdersPage,
  NodesPage,
  TrafficPage,
  ReferralsPage,
  GiftCardsPage,
  TicketsPage,
  KnowledgePage,
  ProfilePage,
  LoginPage,
  RegisterPage,
  RecoverPage,
  AuthCallbackPage,
} as const;

/**
 * Mountable route tree for Auth + User Portal.
 * Can be rendered directly as a fallback wildcard route in App.tsx:
 *   <Route path="/*" element={<PortalRoutes />} />
 */
export function PortalRoutes() {
  return (
    <Routes>
      {/* Public / Auth routes */}
      <Route
        path="/login"
        element={
          <GuestOnly>
            <LoginPage />
          </GuestOnly>
        }
      />
      <Route
        path="/register"
        element={
          <GuestOnly>
            <RegisterPage />
          </GuestOnly>
        }
      />
      <Route
        path="/recover"
        element={
          <GuestOnly>
            <RecoverPage />
          </GuestOnly>
        }
      />
      <Route path="/auth/exchange" element={<AuthCallbackPage />} />

      {/* Authenticated User Portal routes */}
      <Route
        element={
          <RequireAuth>
            <PortalLayout />
          </RequireAuth>
        }
      >
        <Route path="/" element={<Navigate to="/dashboard" replace />} />
        <Route path="/dashboard" element={<DashboardPage />} />
        <Route path="/plans" element={<PlansPage />} />
        <Route path="/plans/:planId" element={<PlansPage />} />
        <Route path="/orders" element={<OrdersPage />} />
        <Route path="/orders/:tradeNo" element={<OrdersPage />} />
        <Route path="/nodes" element={<NodesPage />} />
        <Route path="/traffic" element={<TrafficPage />} />
        <Route path="/referrals" element={<ReferralsPage />} />
        <Route path="/gift-cards" element={<GiftCardsPage />} />
        <Route path="/tickets" element={<TicketsPage />} />
        <Route path="/tickets/:ticketId" element={<TicketsPage />} />
        <Route path="/knowledge" element={<KnowledgePage />} />
        <Route path="/profile" element={<ProfilePage />} />
      </Route>

      <Route path="*" element={<Navigate to="/dashboard" replace />} />
    </Routes>
  );
}
