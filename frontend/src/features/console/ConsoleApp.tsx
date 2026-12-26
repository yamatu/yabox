import { Suspense, lazy, useEffect, useState } from 'react';
import { Navigate, Route, Routes, useLocation } from 'react-router-dom';
import { useSessionStore } from '@/stores/session';
import { ConsoleLayout } from '@/components/layout/ConsoleLayout';
import { ErrorBoundary, PageLoader } from '@/components/ui';
import { ConsoleLoginPage } from './ConsoleLoginPage';
import { DashboardPage } from './DashboardPage';
import { SettingsPage } from './SettingsPage';
import { NodesPage } from './NodesPage';
import { HostsPage } from './HostsPage';
import { GroupsRoutesPage } from './GroupsRoutesPage';
import { PlansPage } from './PlansPage';
import { OrdersPage } from './OrdersPage';
import { VouchersPage } from './VouchersPage';
import { GiftCardsPage } from './GiftCardsPage';
import { UsersPage } from './UsersPage';
import { TicketsPage } from './TicketsPage';
import { ContentPage } from './ContentPage';
import { GatewaysPage } from './GatewaysPage';
import { ExtensionsPage } from './ExtensionsPage';
import { MigrationPage } from './MigrationPage';

const LazyReleasesPage = lazy(() => import('./ReleasesPage'));

export function ConsoleApp() {
  const location = useLocation();
  const token = useSessionStore((s) => s.token);
  const role = useSessionStore((s) => s.role);
  const profile = useSessionStore((s) => s.profile);
  const isLoadingProfile = useSessionStore((s) => s.isLoadingProfile);
  const cookieAuthenticated = useSessionStore((s) => s.cookieAuthenticated);
  const hasCheckedSession = useSessionStore((s) => s.hasCheckedSession);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);
  const checkCookieSession = useSessionStore((s) => s.checkCookieSession);

  const [profileRequested, setProfileRequested] = useState(false);

  useEffect(() => {
    if (!token && !hasCheckedSession) {
      void checkCookieSession();
    }
  }, [token, hasCheckedSession, checkCookieSession]);

  useEffect(() => {
    setProfileRequested(false);
  }, [token, cookieAuthenticated]);

  useEffect(() => {
    if ((token || cookieAuthenticated) && !profile && !isLoadingProfile && !profileRequested) {
      setProfileRequested(true);
      void refreshProfile();
    }
  }, [token, cookieAuthenticated, profile, isLoadingProfile, profileRequested, refreshProfile]);

  const checkingCookie = !token && !hasCheckedSession;
  const waitingForRole =
    (Boolean(token) || cookieAuthenticated) && !role && (isLoadingProfile || !profileRequested);

  if (checkingCookie || waitingForRole) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-[var(--surface-canvas)]">
        <PageLoader />
      </div>
    );
  }

  const isAuthorizedOperator =
    (Boolean(token) || cookieAuthenticated) && (role === 'admin' || role === 'staff');

  if (!isAuthorizedOperator) {
    return <ConsoleLoginPage />;
  }

  const routeResetKey = `${location.pathname}${location.search}`;

  return (
    <ConsoleLayout>
      <ErrorBoundary resetKey={routeResetKey} variant="inline">
        <Routes>
          <Route index element={<DashboardPage />} />
          <Route path="settings" element={<SettingsPage />} />
          <Route path="settings/:section" element={<SettingsPage />} />
          <Route
            path="releases"
            element={
              <ErrorBoundary
                key={location.pathname}
                resetKey={routeResetKey}
                variant="inline"
              >
                <Suspense
                  fallback={
                    <div className="flex min-h-[280px] items-center justify-center">
                      <PageLoader />
                    </div>
                  }
                >
                  <LazyReleasesPage />
                </Suspense>
              </ErrorBoundary>
            }
          />
          <Route path="nodes" element={<NodesPage />} />
          <Route path="hosts" element={<HostsPage />} />
          <Route path="groups-routes" element={<GroupsRoutesPage />} />
          <Route path="plans" element={<PlansPage />} />
          <Route path="orders" element={<OrdersPage />} />
          <Route path="vouchers" element={<VouchersPage />} />
          <Route path="gift-cards" element={<GiftCardsPage />} />
          <Route path="users" element={<UsersPage defaultTab="users" />} />
          <Route path="traffic-resets" element={<UsersPage defaultTab="resets" />} />
          <Route path="tickets" element={<TicketsPage />} />
          <Route path="content" element={<ContentPage />} />
          <Route path="gateways" element={<GatewaysPage />} />
          <Route path="extensions" element={<ExtensionsPage defaultTab="extensions" />} />
          <Route path="appearance" element={<ExtensionsPage defaultTab="appearance" />} />
          <Route path="migration" element={<MigrationPage />} />
          <Route path="*" element={<Navigate to="." replace />} />
        </Routes>
      </ErrorBoundary>
    </ConsoleLayout>
  );
}

export default ConsoleApp;
