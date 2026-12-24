import { useEffect, useState, type ReactNode } from 'react';
import { Link, NavLink, Outlet, useNavigate } from 'react-router-dom';
import {
  Activity,
  BookOpen,
  Gift,
  LayoutDashboard,
  LogOut,
  Menu,
  MessageSquare,
  PanelLeftClose,
  PanelLeftOpen,
  Receipt,
  Server,
  ShieldCheck,
  ShoppingBag,
  UserCircle,
  Users,
  Wallet,
  X,
} from 'lucide-react';
import { cn } from '@/lib/cn';
import { runtime } from '@/lib/runtime';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import { Badge, ConfirmDialog, formatCents } from '@/components/ui';
import { BrandMark, LocaleSwitcher, ThemeSwitcher, UserAvatar } from './TopControls';

interface NavItem {
  to: string;
  labelKey: string;
  icon: typeof LayoutDashboard;
}

interface NavGroup {
  groupKey?: string;
  items: NavItem[];
}

const PORTAL_NAV: NavGroup[] = [
  {
    items: [
      { to: '/dashboard', labelKey: 'nav.dashboard', icon: LayoutDashboard },
      { to: '/knowledge', labelKey: 'nav.knowledge', icon: BookOpen },
    ],
  },
  {
    groupKey: 'nav.groupSubscribe',
    items: [
      { to: '/plans', labelKey: 'nav.plans', icon: ShoppingBag },
      { to: '/nodes', labelKey: 'nav.nodes', icon: Server },
    ],
  },
  {
    groupKey: 'nav.groupFinance',
    items: [
      { to: '/orders', labelKey: 'nav.orders', icon: Receipt },
      { to: '/referrals', labelKey: 'nav.referrals', icon: Users },
      { to: '/gift-cards', labelKey: 'nav.giftCards', icon: Gift },
    ],
  },
  {
    groupKey: 'nav.groupAccount',
    items: [
      { to: '/profile', labelKey: 'nav.profile', icon: UserCircle },
      { to: '/tickets', labelKey: 'nav.tickets', icon: MessageSquare },
      { to: '/traffic', labelKey: 'nav.traffic', icon: Activity },
    ],
  },
];

export interface PortalLayoutProps {
  children?: ReactNode;
}

export function PortalLayout({ children }: PortalLayoutProps) {
  const { t } = useT();
  const navigate = useNavigate();
  const [collapsed, setCollapsed] = useState(false);
  const [mobileOpen, setMobileOpen] = useState(false);
  const [signOutOpen, setSignOutOpen] = useState(false);
  const [signingOut, setSigningOut] = useState(false);

  const profile = useSessionStore((s) => s.profile);
  const role = useSessionStore((s) => s.role);
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const token = useSessionStore((s) => s.token);
  const cookieAuthenticated = useSessionStore((s) => s.cookieAuthenticated);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);
  const loadBootstrap = useSessionStore((s) => s.loadBootstrap);
  const signout = useSessionStore((s) => s.signout);

  useEffect(() => {
    if (!bootstrap) {
      void loadBootstrap();
    }
    if ((token || cookieAuthenticated) && !profile) {
      void refreshProfile();
    }
  }, [bootstrap, loadBootstrap, token, cookieAuthenticated, profile, refreshProfile]);

  useEffect(() => {
    if (!mobileOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setMobileOpen(false);
    };
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [mobileOpen]);

  const brandName = bootstrap?.brand?.name || t('common.portal');
  const currencySymbol = bootstrap?.brand?.currency_symbol || '$';
  const isOperator = role === 'admin' || role === 'staff';

  const handleConfirmSignOut = async () => {
    setSigningOut(true);
    try {
      await signout();
      navigate('/login', { replace: true });
    } finally {
      setSigningOut(false);
      setSignOutOpen(false);
    }
  };

  const renderSidebarContent = (isMobile = false) => (
    <div className="flex h-full flex-col">
      <div className="flex h-14 items-center justify-between gap-2 border-b border-[var(--border-default)] px-4">
        <Link
          to="/dashboard"
          onClick={() => isMobile && setMobileOpen(false)}
          className="min-w-0 flex-1"
        >
          <BrandMark
            name={brandName}
            logoUrl={bootstrap?.brand?.logo_url}
            collapsed={!isMobile && collapsed}
          />
        </Link>
        {isMobile ? (
          <button
            type="button"
            onClick={() => setMobileOpen(false)}
            aria-label={t('common.close')}
            className="flex h-7 w-7 items-center justify-center rounded-lg text-[var(--ink-muted)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        ) : (
          <button
            type="button"
            onClick={() => setCollapsed((c) => !c)}
            aria-label={t('nav.toggleSidebar')}
            title={t('nav.toggleSidebar')}
            className="flex h-7 w-7 items-center justify-center rounded-lg text-[var(--ink-muted)] transition-colors duration-150 hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
          >
            {collapsed ? (
              <PanelLeftOpen className="h-4 w-4" />
            ) : (
              <PanelLeftClose className="h-4 w-4" />
            )}
          </button>
        )}
      </div>

      <nav className="flex-1 space-y-5 overflow-y-auto px-3 py-4" aria-label={t('common.portal')}>
        {PORTAL_NAV.map((group, idx) => (
          <div key={group.groupKey ?? `top-${idx}`} className="space-y-0.5">
            {group.groupKey && (isMobile || !collapsed) ? (
              <div className="px-2.5 pb-1.5 text-[11px] font-semibold tracking-wider text-[var(--ink-muted)] uppercase">
                {t(group.groupKey)}
              </div>
            ) : null}
            {group.items.map(({ to, labelKey, icon: Icon }) => (
              <NavLink
                key={to}
                to={to}
                onClick={() => isMobile && setMobileOpen(false)}
                title={!isMobile && collapsed ? t(labelKey) : undefined}
                className={({ isActive }) =>
                  cn(
                    'group relative flex items-center gap-2.5 rounded-lg px-2.5 py-2 text-[13.5px] transition-all duration-150',
                    !isMobile && collapsed ? 'justify-center px-2' : '',
                    isActive
                      ? 'bg-[var(--accent-soft)] font-medium text-[var(--ink-primary)]'
                      : 'text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]/80 hover:text-[var(--ink-primary)]',
                  )
                }
              >
                {({ isActive }) => (
                  <>
                    {isActive && (isMobile || !collapsed) ? (
                      <span
                        aria-hidden="true"
                        className="absolute top-1/2 left-0.5 h-4 w-[3px] -translate-y-1/2 rounded-full bg-[var(--accent-primary)]"
                      />
                    ) : null}
                    <Icon
                      className={cn(
                        'h-4 w-4 shrink-0 transition-colors',
                        isActive
                          ? 'text-[var(--accent-primary)]'
                          : 'opacity-75 group-hover:opacity-100',
                      )}
                    />
                    {isMobile || !collapsed ? <span className="truncate">{t(labelKey)}</span> : null}
                  </>
                )}
              </NavLink>
            ))}
          </div>
        ))}

        {isOperator ? (
          <div className="border-t border-[var(--border-default)] pt-4">
            <Link
              to={runtime.consolePrefix}
              onClick={() => isMobile && setMobileOpen(false)}
              title={!isMobile && collapsed ? t('nav.operatorConsole') : undefined}
              className={cn(
                'flex items-center gap-2.5 rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 px-2.5 py-2 text-[13px] font-medium text-[var(--ink-primary)] transition-all duration-150 hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]',
                !isMobile && collapsed ? 'justify-center px-2' : '',
              )}
            >
              <ShieldCheck className="h-4 w-4 shrink-0 text-[var(--accent-primary)]" />
              {isMobile || !collapsed ? (
                <span className="truncate">{t('nav.operatorConsole')}</span>
              ) : null}
            </Link>
          </div>
        ) : null}
      </nav>

      {profile && (isMobile || !collapsed) ? (
        <div className="border-t border-[var(--border-default)] p-3">
          <Link
            to="/profile"
            onClick={() => isMobile && setMobileOpen(false)}
            className="block rounded-xl border border-[var(--border-subtle)] bg-[var(--surface-subtle)]/65 px-3 py-2.5 transition-colors duration-150 hover:border-[var(--border-default)] hover:bg-[var(--surface-subtle)]"
          >
            <div className="flex items-center justify-between text-xs text-[var(--ink-muted)]">
              <span className="inline-flex items-center gap-1.5">
                <Wallet className="h-3.5 w-3.5" />
                {t('dashboard.statsBalance')}
              </span>
              <span className="font-semibold text-[var(--ink-primary)] tabular-nums">
                {formatCents(profile.balance, currencySymbol)}
              </span>
            </div>
            <div className="mt-1.5 truncate text-[11px] text-[var(--ink-muted)]">
              {profile.email}
            </div>
          </Link>
        </div>
      ) : null}
    </div>
  );

  return (
    <div className="flex min-h-screen bg-[var(--surface-canvas)] text-[var(--ink-primary)]">
      {/* Desktop Sidebar */}
      <aside
        className={cn(
          'hidden shrink-0 border-r border-[var(--border-default)] bg-[var(--surface-card)] transition-all duration-200 lg:sticky lg:top-0 lg:block lg:h-screen',
          collapsed ? 'w-16' : 'w-60',
        )}
      >
        {renderSidebarContent(false)}
      </aside>

      {/* Mobile Drawer */}
      {mobileOpen ? (
        <div className="fixed inset-0 z-50 flex lg:hidden" role="dialog" aria-modal="true">
          <div
            className="ui-fade-in fixed inset-0 bg-black/50 backdrop-blur-[3px]"
            onClick={() => setMobileOpen(false)}
          />
          <aside className="ui-slide-in-left relative z-10 h-full w-64 max-w-[82vw] border-r border-[var(--border-default)] bg-[var(--surface-elevated)] shadow-[var(--shadow-elevated)]">
            {renderSidebarContent(true)}
          </aside>
        </div>
      ) : null}

      {/* Main Content Area */}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 flex h-14 items-center justify-between gap-3 border-b border-[var(--border-default)] bg-[var(--surface-card)]/85 px-4 backdrop-blur-md lg:px-6">
          <div className="flex min-w-0 items-center gap-2.5">
            <button
              type="button"
              onClick={() => setMobileOpen(true)}
              aria-label={t('nav.openMenu')}
              className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-[var(--border-default)] text-[var(--ink-secondary)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] lg:hidden cursor-pointer"
            >
              <Menu className="h-4 w-4" />
            </button>
            <div className="min-w-0 lg:hidden">
              <BrandMark name={brandName} logoUrl={bootstrap?.brand?.logo_url} />
            </div>
            {profile ? (
              <Link
                to="/plans"
                className="hidden items-center gap-1.5 rounded-lg border border-[var(--border-default)] bg-[var(--surface-canvas)] px-2.5 py-1 text-xs font-medium text-[var(--ink-secondary)] transition-all duration-150 hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)] sm:inline-flex"
              >
                <Wallet className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span className="tabular-nums">{formatCents(profile.balance, currencySymbol)}</span>
              </Link>
            ) : null}
          </div>

          <div className="flex shrink-0 items-center gap-1">
            <LocaleSwitcher />
            <ThemeSwitcher />
            <div className="mx-1 hidden h-4 w-px bg-[var(--border-default)] sm:block" />
            <Link
              to="/profile"
              className="hidden items-center gap-2 rounded-lg border border-transparent px-2 py-1 transition-all duration-150 hover:border-[var(--border-default)] hover:bg-[var(--surface-subtle)]/70 sm:flex"
            >
              <UserAvatar email={profile?.email} />
              {profile?.email ? (
                <span className="max-w-[160px] truncate text-xs font-medium text-[var(--ink-secondary)]">
                  {profile.email}
                </span>
              ) : null}
              {isOperator ? (
                <Badge variant="primary" size="sm">
                  {t('common.operator')}
                </Badge>
              ) : null}
            </Link>
            <button
              type="button"
              onClick={() => setSignOutOpen(true)}
              aria-label={t('common.signOut')}
              title={t('common.signOut')}
              className="flex h-8 w-8 items-center justify-center rounded-lg text-[var(--ink-secondary)] transition-colors duration-150 hover:bg-rose-500/10 hover:text-rose-600 dark:hover:text-rose-400 cursor-pointer"
            >
              <LogOut className="h-4 w-4" />
            </button>
          </div>
        </header>

        <main className="mx-auto w-full max-w-6xl flex-1 px-4 py-6 lg:px-8 lg:py-8">
          {children ?? <Outlet />}
        </main>
      </div>

      <ConfirmDialog
        open={signOutOpen}
        onClose={() => setSignOutOpen(false)}
        onConfirm={handleConfirmSignOut}
        title={t('common.signOut')}
        description={t('common.signOutConfirm')}
        confirmLabel={t('common.signOut')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={signingOut}
      />
    </div>
  );
}
