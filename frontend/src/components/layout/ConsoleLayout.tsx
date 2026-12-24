import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { Link, NavLink, Outlet, useNavigate } from 'react-router-dom';
import {
  ArrowLeft,
  ArrowRightLeft,
  CreditCard,
  FileText,
  Gift,
  HardDrive,
  History,
  LayoutDashboard,
  LogOut,
  Menu,
  MessageSquare,
  Network,
  Package,
  Palette,
  PanelLeftClose,
  PanelLeftOpen,
  Plug,
  Receipt,
  Search,
  Server,
  Settings,
  TicketPercent,
  Users,
  X,
} from 'lucide-react';
import { cn } from '@/lib/cn';
import { runtime } from '@/lib/runtime';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import { ConfirmDialog, Modal } from '@/components/ui';
import { BrandMark, LocaleSwitcher, ThemeSwitcher, UserAvatar } from './TopControls';

export interface ConsoleNavItem {
  path: string;
  labelKey: string;
  icon: typeof LayoutDashboard;
  end?: boolean;
}

export interface ConsoleNavGroup {
  groupKey: string;
  items: ConsoleNavItem[];
}

export const DEFAULT_CONSOLE_NAV: ConsoleNavGroup[] = [
  {
    groupKey: 'console.groupOverview',
    items: [{ path: '', labelKey: 'console.dashboard', icon: LayoutDashboard, end: true }],
  },
  {
    groupKey: 'console.groupFinance',
    items: [
      { path: 'plans', labelKey: 'console.plans', icon: Package },
      { path: 'orders', labelKey: 'console.orders', icon: Receipt },
      { path: 'vouchers', labelKey: 'console.vouchers', icon: TicketPercent },
      { path: 'gift-cards', labelKey: 'console.giftCards', icon: Gift },
    ],
  },
  {
    groupKey: 'console.groupOperations',
    items: [
      { path: 'users', labelKey: 'console.users', icon: Users },
      { path: 'traffic-resets', labelKey: 'console.trafficResets', icon: History },
      { path: 'tickets', labelKey: 'console.tickets', icon: MessageSquare },
      { path: 'content', labelKey: 'console.content', icon: FileText },
    ],
  },
  {
    groupKey: 'console.groupInfrastructure',
    items: [
      { path: 'hosts', labelKey: 'console.hosts', icon: HardDrive },
      { path: 'nodes', labelKey: 'console.nodes', icon: Server },
      { path: 'groups-routes', labelKey: 'console.groupsRoutes', icon: Network },
    ],
  },
  {
    groupKey: 'console.groupSystem',
    items: [
      { path: 'settings', labelKey: 'console.settings', icon: Settings },
      { path: 'gateways', labelKey: 'console.gateways', icon: CreditCard },
      { path: 'extensions', labelKey: 'console.extensions', icon: Plug },
      { path: 'appearance', labelKey: 'console.appearance', icon: Palette },
      { path: 'migration', labelKey: 'console.migration', icon: ArrowRightLeft },
    ],
  },
];

export interface ConsoleLayoutProps {
  basePath?: string;
  navGroups?: ConsoleNavGroup[];
  children?: ReactNode;
}

export function ConsoleLayout({
  basePath = runtime.consolePrefix,
  navGroups = DEFAULT_CONSOLE_NAV,
  children,
}: ConsoleLayoutProps) {
  const { t } = useT();
  const navigate = useNavigate();

  const [collapsed, setCollapsed] = useState<boolean>(() => {
    try {
      return localStorage.getItem('console-sidebar-collapsed') === '1';
    } catch {
      return false;
    }
  });
  const [mobileOpen, setMobileOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [paletteQuery, setPaletteQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const [signOutOpen, setSignOutOpen] = useState(false);
  const [signingOut, setSigningOut] = useState(false);

  const profile = useSessionStore((s) => s.profile);
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const loadBootstrap = useSessionStore((s) => s.loadBootstrap);
  const signout = useSessionStore((s) => s.signout);

  const normalizedBase = basePath.replace(/\/+$/, '');
  const resolveRoute = (subPath: string) =>
    subPath ? `${normalizedBase}/${subPath.replace(/^\/+/, '')}` : normalizedBase;

  useEffect(() => {
    if (!bootstrap) {
      void loadBootstrap();
    }
  }, [bootstrap, loadBootstrap]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setPaletteOpen((prev) => !prev);
        setPaletteQuery('');
        setActiveIndex(0);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  const toggleCollapsed = () => {
    setCollapsed((prev) => {
      const next = !prev;
      try {
        localStorage.setItem('console-sidebar-collapsed', next ? '1' : '0');
      } catch {
        // ignore storage error
      }
      return next;
    });
  };

  const allCommands = useMemo(() => {
    const list: Array<{
      to: string;
      label: string;
      group: string;
      icon: typeof LayoutDashboard;
    }> = [];
    for (const g of navGroups) {
      const groupLabel = t(g.groupKey);
      for (const item of g.items) {
        list.push({
          to: resolveRoute(item.path),
          label: t(item.labelKey),
          group: groupLabel,
          icon: item.icon,
        });
      }
    }
    return list;
  }, [navGroups, normalizedBase, t]);

  const filteredCommands = useMemo(() => {
    const q = paletteQuery.trim().toLowerCase();
    if (!q) return allCommands;
    return allCommands.filter(
      (cmd) =>
        cmd.label.toLowerCase().includes(q) ||
        cmd.group.toLowerCase().includes(q) ||
        cmd.to.toLowerCase().includes(q),
    );
  }, [allCommands, paletteQuery]);

  const handleSelectCommand = (to: string) => {
    setPaletteOpen(false);
    setPaletteQuery('');
    navigate(to);
  };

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

  const brandName = bootstrap?.brand?.name
    ? `${bootstrap.brand.name} · ${t('console.brandSuffix')}`
    : t('console.brandDefault');

  const renderSidebar = (isMobile = false) => (
    <div className="flex h-full flex-col">
      <div className="flex h-14 items-center justify-between gap-2 border-b border-[var(--border-default)] px-4">
        <Link
          to={normalizedBase}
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
            className="flex h-7 w-7 items-center justify-center rounded-lg text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        ) : (
          <button
            type="button"
            onClick={toggleCollapsed}
            aria-label={t('nav.toggleSidebar')}
            title={t('nav.toggleSidebar')}
            className="flex h-7 w-7 items-center justify-center rounded-lg text-[var(--ink-muted)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
          >
            {collapsed ? (
              <PanelLeftOpen className="h-4 w-4" />
            ) : (
              <PanelLeftClose className="h-4 w-4" />
            )}
          </button>
        )}
      </div>

      <nav className="flex-1 space-y-5 overflow-y-auto px-3 py-4">
        {navGroups.map((group) => (
          <div key={group.groupKey} className="space-y-0.5">
            {isMobile || !collapsed ? (
              <div className="px-2.5 pb-1.5 text-[11px] font-medium text-[var(--ink-muted)]">
                {t(group.groupKey)}
              </div>
            ) : null}
            {group.items.map(({ path, labelKey, icon: Icon, end }) => (
              <NavLink
                key={path || 'index'}
                to={resolveRoute(path)}
                end={end}
                onClick={() => isMobile && setMobileOpen(false)}
                title={!isMobile && collapsed ? t(labelKey) : undefined}
                className={({ isActive }) =>
                  cn(
                    'flex items-center gap-2.5 rounded-lg px-2.5 py-2 text-[13.5px] transition-colors',
                    !isMobile && collapsed ? 'justify-center px-2' : '',
                    isActive
                      ? 'bg-[var(--surface-subtle)] font-medium text-[var(--ink-primary)]'
                      : 'text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]/60 hover:text-[var(--ink-primary)]',
                  )
                }
              >
                <Icon className="h-4 w-4 shrink-0 opacity-80" />
                {isMobile || !collapsed ? <span className="truncate">{t(labelKey)}</span> : null}
              </NavLink>
            ))}
          </div>
        ))}
      </nav>

      <div className="border-t border-[var(--border-default)] p-3">
        <Link
          to="/dashboard"
          onClick={() => isMobile && setMobileOpen(false)}
          title={!isMobile && collapsed ? t('nav.portalHome') : undefined}
          className={cn(
            'flex items-center gap-2 rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] px-2.5 py-2 text-xs font-medium text-[var(--ink-secondary)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)]',
            !isMobile && collapsed ? 'justify-center px-2' : '',
          )}
        >
          <ArrowLeft className="h-3.5 w-3.5 shrink-0" />
          {isMobile || !collapsed ? <span className="truncate">{t('nav.portalHome')}</span> : null}
        </Link>
      </div>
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
        {renderSidebar(false)}
      </aside>

      {/* Mobile Drawer */}
      {mobileOpen ? (
        <div className="fixed inset-0 z-50 flex lg:hidden">
          <div
            className="fixed inset-0 bg-black/40 backdrop-blur-[2px]"
            onClick={() => setMobileOpen(false)}
          />
          <aside className="relative z-10 h-full w-64 max-w-[82vw] border-r border-[var(--border-default)] bg-[var(--surface-card)] shadow-[var(--shadow-elevated)]">
            {renderSidebar(true)}
          </aside>
        </div>
      ) : null}

      {/* Main Content */}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 flex h-14 items-center justify-between gap-3 border-b border-[var(--border-default)] bg-[var(--surface-card)]/85 px-4 backdrop-blur-md lg:px-6">
          <div className="flex items-center gap-3">
            <button
              type="button"
              onClick={() => setMobileOpen(true)}
              aria-label={t('nav.openMenu')}
              className="flex h-8 w-8 items-center justify-center rounded-lg border border-[var(--border-default)] text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)] lg:hidden cursor-pointer"
            >
              <Menu className="h-4 w-4" />
            </button>

            <button
              type="button"
              onClick={() => {
                setPaletteOpen(true);
                setPaletteQuery('');
                setActiveIndex(0);
              }}
              className="flex h-8 w-48 items-center justify-between gap-2 rounded-lg border border-[var(--border-default)] bg-[var(--surface-canvas)] px-2.5 text-xs text-[var(--ink-muted)] transition-colors hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)] sm:w-64 cursor-pointer"
            >
              <span className="inline-flex items-center gap-2 truncate">
                <Search className="h-3.5 w-3.5 shrink-0" />
                <span className="truncate">{t('console.commandPalette')}</span>
              </span>
              <kbd className="rounded border border-[var(--border-default)] bg-[var(--surface-card)] px-1.5 py-0.5 font-mono text-[10px] font-medium text-[var(--ink-muted)]">
                {t('console.shortcutHint')}
              </kbd>
            </button>
          </div>

          <div className="flex items-center gap-1">
            <LocaleSwitcher />
            <ThemeSwitcher />
            <div className="mx-1 hidden h-4 w-px bg-[var(--border-default)] sm:block" />
            <div className="hidden items-center gap-2 px-1.5 sm:flex">
              <UserAvatar email={profile?.email} />
              {profile?.email ? (
                <span className="max-w-[160px] truncate text-xs font-medium text-[var(--ink-secondary)]">
                  {profile.email}
                </span>
              ) : null}
            </div>
            <button
              type="button"
              onClick={() => setSignOutOpen(true)}
              aria-label={t('common.signOut')}
              title={t('common.signOut')}
              className="flex h-8 w-8 items-center justify-center rounded-lg text-[var(--ink-secondary)] transition-colors hover:bg-rose-500/10 hover:text-rose-600 cursor-pointer"
            >
              <LogOut className="h-4 w-4" />
            </button>
          </div>
        </header>

        <main className="mx-auto w-full max-w-[1400px] flex-1 px-4 py-6 lg:px-8 lg:py-8">
          {children ?? <Outlet />}
        </main>
      </div>

      {/* Command Palette Modal */}
      <Modal
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        hideCloseButton
        size="md"
        className="p-0"
      >
        <div className="-mx-6 -my-5">
          <div className="flex items-center gap-2.5 border-b border-[var(--border-default)] px-4 py-3">
            <Search className="h-4 w-4 shrink-0 text-[var(--ink-muted)]" />
            <input
              autoFocus
              type="text"
              value={paletteQuery}
              onChange={(e) => {
                setPaletteQuery(e.target.value);
                setActiveIndex(0);
              }}
              onKeyDown={(e) => {
                if (e.key === 'ArrowDown') {
                  e.preventDefault();
                  setActiveIndex((i) =>
                    filteredCommands.length ? (i + 1) % filteredCommands.length : 0,
                  );
                } else if (e.key === 'ArrowUp') {
                  e.preventDefault();
                  setActiveIndex((i) =>
                    filteredCommands.length
                      ? (i - 1 + filteredCommands.length) % filteredCommands.length
                      : 0,
                  );
                } else if (e.key === 'Enter' && filteredCommands[activeIndex]) {
                  e.preventDefault();
                  handleSelectCommand(filteredCommands[activeIndex].to);
                }
              }}
              placeholder={t('console.commandPalette')}
              className="w-full bg-transparent text-sm text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] focus:outline-none"
            />
          </div>
          <div className="max-h-80 overflow-y-auto p-1.5">
            {filteredCommands.length === 0 ? (
              <div className="py-8 text-center text-xs text-[var(--ink-muted)]">
                {t('console.noCommandResults')}
              </div>
            ) : (
              filteredCommands.map((cmd, idx) => {
                const Icon = cmd.icon;
                const active = idx === activeIndex;
                return (
                  <button
                    key={cmd.to}
                    type="button"
                    onMouseEnter={() => setActiveIndex(idx)}
                    onClick={() => handleSelectCommand(cmd.to)}
                    className={cn(
                      'flex w-full items-center justify-between rounded-lg px-3 py-2 text-left text-sm transition-colors cursor-pointer',
                      active
                        ? 'bg-[var(--surface-subtle)] text-[var(--ink-primary)]'
                        : 'text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]/60 hover:text-[var(--ink-primary)]',
                    )}
                  >
                    <span className="inline-flex items-center gap-2.5">
                      <Icon className="h-4 w-4 shrink-0 opacity-75" />
                      <span className="font-medium">{cmd.label}</span>
                    </span>
                    <span className="text-[11px] text-[var(--ink-muted)]">{cmd.group}</span>
                  </button>
                );
              })
            )}
          </div>
        </div>
      </Modal>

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
