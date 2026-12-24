import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertCircle,
  AlertTriangle,
  ArrowRight,
  Bell,
  BookOpen,
  Calendar,
  Check,
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  ExternalLink,
  Gauge,
  Globe,
  MessageSquare,
  QrCode,
  RefreshCw,
  ShoppingBag,
  Smartphone,
  Sparkles,
  Users,
  Wallet,
} from 'lucide-react';
import { toast } from 'sonner';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import {
  createOrder,
  getBulletins,
  getUserAccess,
  getUserSummary,
} from '@/api/portal';
import { ApiError } from '@/api/client';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  EmptyState,
  MarkdownView,
  Modal,
  PageLoader,
  QRCodeModal,
  StatCard,
  copyToClipboard,
  daysUntil,
  formatBytes,
  formatCents,
  formatDate,
  formatDateTime,
} from '@/components/ui';
import { sanitizeSafeUrl } from '@/features/auth/redirect';
import type { BulletinDTO } from '@/types/portal';

type ClientOS = 'windows' | 'macos' | 'ios' | 'android' | 'unknown';
type QuickClientTab = 'clash' | 'shadowrocket' | 'singbox' | 'v2rayn' | 'universal';

interface ClientImporter {
  id: string;
  name: string;
  os: ClientOS[];
  buildUrl: (rawUrl: string, title: string) => string;
}

const OS_DISPLAY_NAME: Record<Exclude<ClientOS, 'unknown'>, string> = {
  windows: 'Windows',
  macos: 'macOS',
  ios: 'iOS',
  android: 'Android',
};

function toBase64UrlUtf8(input: string): string {
  const bytes = new TextEncoder().encode(input);
  let binary = '';
  for (let i = 0; i < bytes.length; i += 1) {
    binary += String.fromCharCode(bytes[i]);
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function detectClientOS(): ClientOS {
  if (typeof navigator === 'undefined') return 'unknown';
  const ua = navigator.userAgent.toLowerCase();
  if (/iphone|ipad|ipod/.test(ua)) return 'ios';
  if (/android/.test(ua)) return 'android';
  if (/macintosh|mac os x/.test(ua)) return 'macos';
  if (/windows/.test(ua)) return 'windows';
  return 'unknown';
}

const CLIENT_IMPORTERS: ClientImporter[] = [
  {
    id: 'clash',
    name: 'Clash / Mihomo',
    os: ['windows', 'macos', 'android'],
    buildUrl: (raw, title) =>
      `clash://install-config?url=${encodeURIComponent(raw)}&name=${encodeURIComponent(title)}`,
  },
  {
    id: 'shadowrocket',
    name: 'Shadowrocket',
    os: ['ios', 'macos'],
    buildUrl: (raw, title) =>
      `shadowrocket://add/sub://${toBase64UrlUtf8(raw)}?remark=${encodeURIComponent(title)}`,
  },
  {
    id: 'singbox',
    name: 'Sing-box',
    os: ['ios', 'macos', 'android', 'windows'],
    buildUrl: (raw, title) =>
      `sing-box://import-remote-profile?url=${encodeURIComponent(raw)}#${encodeURIComponent(title)}`,
  },
  {
    id: 'v2rayn',
    name: 'V2rayN',
    os: ['windows', 'macos'],
    buildUrl: (raw, title) =>
      `v2rayn://install-sub?url=${encodeURIComponent(raw)}&name=${encodeURIComponent(title)}`,
  },
  {
    id: 'surge',
    name: 'Surge',
    os: ['ios', 'macos'],
    buildUrl: (raw, title) =>
      `surge:///install-config?url=${encodeURIComponent(raw)}&name=${encodeURIComponent(title)}`,
  },
  {
    id: 'stash',
    name: 'Stash',
    os: ['ios', 'macos'],
    buildUrl: (raw, title) =>
      `stash://install-config?url=${encodeURIComponent(raw)}&name=${encodeURIComponent(title)}`,
  },
  {
    id: 'loon',
    name: 'Loon',
    os: ['ios', 'macos'],
    buildUrl: (raw) => `loon://import?sub=${encodeURIComponent(raw)}`,
  },
  {
    id: 'quantumultx',
    name: 'Quantumult X',
    os: ['ios', 'macos'],
    buildUrl: (raw, title) => {
      const cfg = JSON.stringify({ server_remote: [`${raw}, tag=${title}`] });
      return `quantumult-x:///update-configuration?remote-resource=${encodeURIComponent(cfg)}`;
    },
  },
  {
    id: 'surfboard',
    name: 'Surfboard',
    os: ['android'],
    buildUrl: (raw, title) =>
      `surfboard:///install-config?url=${encodeURIComponent(raw)}&name=${encodeURIComponent(title)}`,
  },
];

export function DashboardPage() {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const profile = useSessionStore((s) => s.profile);
  const bootstrap = useSessionStore((s) => s.bootstrap);

  const brandName = bootstrap?.brand?.name || t('common.portal');
  const currencySymbol = bootstrap?.brand?.currency_symbol || '$';

  const clientOS = useMemo(() => detectClientOS(), []);
  const [selectedClientTab, setSelectedClientTab] = useState<QuickClientTab>(() =>
    clientOS === 'ios' ? 'shadowrocket' : 'clash',
  );
  const [slideIndex, setSlideIndex] = useState(0);
  const [activeNotice, setActiveNotice] = useState<BulletinDTO | null>(null);
  const [importModalOpen, setImportModalOpen] = useState(false);
  const [showAllClients, setShowAllClients] = useState(false);
  const [qrModalOpen, setQrModalOpen] = useState(false);
  const [copiedUrl, setCopiedUrl] = useState(false);
  const [resetConfirmOpen, setResetConfirmOpen] = useState(false);
  const [creatingResetOrder, setCreatingResetOrder] = useState(false);
  const popupShownRef = useRef(false);

  const accessQuery = useQuery({
    queryKey: ['portal', 'access'],
    queryFn: getUserAccess,
  });

  const summaryQuery = useQuery({
    queryKey: ['portal', 'summary'],
    queryFn: getUserSummary,
  });

  const bulletinsQuery = useQuery({
    queryKey: ['portal', 'bulletins'],
    queryFn: () => getBulletins({ page: 1, per_page: 10 }),
  });

  const bulletins = bulletinsQuery.data?.items ?? [];

  // Auto-open popup-tagged notice once per dashboard mount
  useEffect(() => {
    if (popupShownRef.current || bulletins.length === 0) return;
    const popupNotice = bulletins.find((b) =>
      (b.tags ?? []).some((tag) => tag === '弹窗' || tag.toLowerCase() === 'popup'),
    );
    if (popupNotice) {
      popupShownRef.current = true;
      setActiveNotice(popupNotice);
    }
  }, [bulletins]);

  // Auto-advance notice carousel every 7s
  useEffect(() => {
    if (bulletins.length <= 1) return;
    const id = window.setInterval(() => {
      setSlideIndex((prev) => (prev + 1) % bulletins.length);
    }, 7000);
    return () => window.clearInterval(id);
  }, [bulletins.length]);

  const access = accessQuery.data;
  const summary = summaryQuery.data;

  const usedBytes = (access?.u ?? 0) + (access?.d ?? 0);
  const totalBytes = access?.transfer_enable ?? 0;
  const remainingBytes = Math.max(0, totalBytes - usedBytes);
  const usagePct = totalBytes > 0 ? Math.min(100, (usedBytes / totalBytes) * 100) : 0;
  const remainDays = daysUntil(access?.expired_at);
  const isExpired = remainDays !== null && remainDays <= 0;
  const hasResetPrice = Boolean(
    access?.plan?.prices?.reset_traffic !== null &&
      access?.plan?.prices?.reset_traffic !== undefined,
  );
  const hasHysteria2 = (access?.available_protocols ?? []).some((p) =>
    p.toLowerCase().includes('hysteria'),
  );

  const visibleClients = useMemo(() => {
    if (showAllClients || clientOS === 'unknown') return CLIENT_IMPORTERS;
    const matched = CLIENT_IMPORTERS.filter((c) => c.os.includes(clientOS));
    return matched.length > 0 ? matched : CLIENT_IMPORTERS;
  }, [showAllClients, clientOS]);

  const quickClientTabs: Array<{ id: QuickClientTab; label: string }> = [
    { id: 'clash', label: 'Clash / Mihomo' },
    { id: 'shadowrocket', label: 'Shadowrocket' },
    { id: 'singbox', label: 'Sing-box' },
    { id: 'v2rayn', label: 'V2rayN' },
    { id: 'universal', label: t('dashboard.clientUniversal') },
  ];

  const activeImporter = useMemo(
    () => CLIENT_IMPORTERS.find((c) => c.id === selectedClientTab) ?? null,
    [selectedClientTab],
  );

  const handleCopyUrl = async (url: string) => {
    const ok = await copyToClipboard(url);
    if (ok) {
      setCopiedUrl(true);
      toast.success(t('common.copied'));
      setTimeout(() => setCopiedUrl(false), 2000);
    }
  };

  const handleResetTrafficOrder = async () => {
    if (!access?.plan_id) return;
    setCreatingResetOrder(true);
    try {
      const order = await createOrder({
        plan_id: access.plan_id,
        period: 'reset_traffic',
      });
      await queryClient.invalidateQueries({ queryKey: ['portal', 'orders'] });
      await queryClient.invalidateQueries({ queryKey: ['portal', 'summary'] });
      setResetConfirmOpen(false);
      navigate(`/orders/${encodeURIComponent(order.trade_no)}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setCreatingResetOrder(false);
    }
  };

  if (accessQuery.isLoading && !access) {
    return <PageLoader label={t('common.loading')} />;
  }

  const activeSlideIndex = bulletins.length > 0 ? slideIndex % bulletins.length : 0;
  const currentBulletin = bulletins[activeSlideIndex];
  const safeBulletinImg = sanitizeSafeUrl(currentBulletin?.img_url);

  const usageBarClass =
    usagePct >= 95
      ? 'bg-rose-500'
      : usagePct >= 75
        ? 'bg-amber-500'
        : 'bg-[var(--accent-primary)]';

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ink-primary)]">
            {t('dashboard.title')}
          </h1>
          <p className="mt-1 text-sm text-[var(--ink-muted)]">{t('dashboard.subtitle')}</p>
        </div>
        {access?.plan && access?.subscribe_url ? (
          <Button
            variant="primary"
            onClick={() => setImportModalOpen(true)}
            leftIcon={<Download className="h-4 w-4" />}
          >
            {t('dashboard.quickSubscribe')}
          </Button>
        ) : (
          <Link to="/plans">
            <Button variant="primary" rightIcon={<ArrowRight className="h-4 w-4" />}>
              {t('dashboard.buyPlanCta')}
            </Button>
          </Link>
        )}
      </div>

      {/* Conditional Alert Banners */}
      {(summary?.pending_orders ?? 0) > 0 ||
      (summary?.open_cases ?? 0) > 0 ||
      (access?.plan_id && isExpired) ||
      (access?.plan_id && !isExpired && usagePct >= 75) ? (
        <div className="space-y-2">
          {(summary?.pending_orders ?? 0) > 0 ? (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-rose-500/25 bg-rose-500/[0.06] px-4 py-3 text-sm text-rose-700 dark:text-rose-300">
              <div className="flex items-center gap-2.5">
                <AlertCircle className="h-4 w-4 shrink-0" />
                <span>{t('dashboard.pendingOrdersAlert', { count: summary!.pending_orders })}</span>
              </div>
              <Link to="/orders">
                <Button size="sm" variant="danger">
                  {t('dashboard.payNow')}
                </Button>
              </Link>
            </div>
          ) : null}

          {(summary?.open_cases ?? 0) > 0 ? (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-500/25 bg-amber-500/[0.06] px-4 py-3 text-sm text-amber-800 dark:text-amber-300">
              <div className="flex items-center gap-2.5">
                <MessageSquare className="h-4 w-4 shrink-0" />
                <span>{t('dashboard.openTicketsAlert', { count: summary!.open_cases })}</span>
              </div>
              <Link to="/tickets">
                <Button size="sm" variant="outline">
                  {t('dashboard.viewNow')}
                </Button>
              </Link>
            </div>
          ) : null}

          {access?.plan_id && isExpired ? (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-rose-500/25 bg-rose-500/[0.06] px-4 py-3 text-sm text-rose-700 dark:text-rose-300">
              <div className="flex items-center gap-2.5">
                <AlertTriangle className="h-4 w-4 shrink-0" />
                <span>{t('dashboard.expiredAlert')}</span>
              </div>
              <Link to={`/plans/${access.plan_id}`}>
                <Button size="sm" variant="primary">
                  {t('dashboard.renewSubscription')}
                </Button>
              </Link>
            </div>
          ) : null}

          {access?.plan_id && !isExpired && usagePct >= 75 ? (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-sky-500/25 bg-sky-500/[0.06] px-4 py-3 text-sm text-sky-800 dark:text-sky-300">
              <div className="flex items-center gap-2.5">
                <AlertTriangle className="h-4 w-4 shrink-0" />
                <span>{t('dashboard.highTrafficAlert', { percent: Math.round(usagePct) })}</span>
              </div>
              {hasResetPrice ? (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => setResetConfirmOpen(true)}
                  leftIcon={<RefreshCw className="h-3.5 w-3.5" />}
                >
                  {t('dashboard.resetTraffic')}
                </Button>
              ) : null}
            </div>
          ) : null}
        </div>
      ) : null}

      {/* Main Grid: Hero Subscription + Announcements */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
        {/* Hero Subscription Card */}
        <Card className="lg:col-span-7">
          {access?.plan ? (
            <>
              <CardHeader>
                <div className="space-y-2">
                  <div className="text-xs font-medium text-[var(--ink-muted)]">
                    {t('dashboard.mySubscription')}
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="text-lg font-semibold tracking-tight text-[var(--ink-primary)]">
                      {access.plan.name}
                    </h2>
                    <Badge variant={isExpired ? 'danger' : 'success'} dot>
                      {isExpired ? t('common.expired') : t('common.active')}
                    </Badge>
                    {access.speed_limit ? (
                      <Badge variant="neutral">
                        <Gauge className="h-3 w-3" />
                        {access.speed_limit} Mbps
                      </Badge>
                    ) : null}
                    {access.device_limit ? (
                      <Badge variant="neutral">
                        <Smartphone className="h-3 w-3" />
                        {t('dashboard.onlineDevices', {
                          online: access.online_count ?? 0,
                          limit: access.device_limit,
                        })}
                      </Badge>
                    ) : null}
                  </div>
                </div>
                {access.plan_id ? (
                  <Link to={`/plans/${access.plan_id}`}>
                    <Button size="sm" variant="outline">
                      {t('dashboard.renewSubscription')}
                    </Button>
                  </Link>
                ) : null}
              </CardHeader>

              <CardContent className="space-y-5">
                {/* Traffic Usage Bar */}
                <div className="space-y-2.5">
                  <div className="flex flex-wrap items-baseline justify-between gap-2">
                    <div className="flex items-baseline gap-2 tabular-nums">
                      <span className="text-2xl font-semibold tracking-tight text-[var(--ink-primary)]">
                        {formatBytes(usedBytes)}
                      </span>
                      <span className="text-xs text-[var(--ink-muted)]">
                        / {formatBytes(totalBytes)}
                      </span>
                    </div>
                    <div className="flex items-center gap-3 text-xs text-[var(--ink-muted)] tabular-nums">
                      <span>
                        {t('dashboard.remainingTraffic')} {formatBytes(remainingBytes)}
                      </span>
                      <span className="font-semibold text-[var(--ink-primary)]">
                        {Math.round(usagePct)}%
                      </span>
                    </div>
                  </div>

                  <div className="h-2 w-full overflow-hidden rounded-full bg-[var(--surface-subtle)]">
                    <div
                      className={cn(
                        'h-full rounded-full transition-all duration-500',
                        usageBarClass,
                      )}
                      style={{ width: `${usagePct}%` }}
                    />
                  </div>

                  <div className="flex flex-wrap items-center gap-x-5 gap-y-1.5 pt-0.5 text-xs text-[var(--ink-secondary)]">
                    <span className="inline-flex items-center gap-1.5 tabular-nums">
                      <Calendar className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                      {access.expired_at === null
                        ? t('common.permanent')
                        : isExpired
                          ? t('common.expiredAgo', { days: Math.abs(remainDays ?? 0) })
                          : `${formatDate(access.expired_at, locale)} · ${t('common.daysLeft', {
                              days: remainDays ?? 0,
                            })}`}
                    </span>
                    {access.next_reset_at ? (
                      <span className="inline-flex items-center gap-1.5 tabular-nums">
                        <RefreshCw className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                        {t('dashboard.resetsAt', {
                          date: formatDateTime(access.next_reset_at, locale),
                        })}
                      </span>
                    ) : null}
                  </div>
                </div>

                {/* Inline Client Selector & Instant Subscribe Panel */}
                {access.subscribe_url ? (
                  <div className="space-y-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/45 p-3.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div
                        role="tablist"
                        aria-label={t('dashboard.quickSubscribe')}
                        className="flex flex-wrap items-center gap-1"
                      >
                        {quickClientTabs.map((tab) => {
                          const active = selectedClientTab === tab.id;
                          return (
                            <button
                              key={tab.id}
                              type="button"
                              role="tab"
                              aria-selected={active}
                              onClick={() => setSelectedClientTab(tab.id)}
                              className={cn(
                                'rounded-lg px-2.5 py-1 text-xs font-medium transition-all duration-150 cursor-pointer',
                                active
                                  ? 'bg-[var(--surface-card)] text-[var(--ink-primary)] shadow-[0_1px_2px_rgba(0,0,0,0.06)] ring-1 ring-[var(--border-default)]'
                                  : 'text-[var(--ink-secondary)] hover:bg-[var(--surface-card)]/60 hover:text-[var(--ink-primary)]',
                              )}
                            >
                              {tab.label}
                            </button>
                          );
                        })}
                      </div>

                      <button
                        type="button"
                        onClick={() => setImportModalOpen(true)}
                        className="text-xs font-medium text-[var(--accent-primary)] transition-opacity hover:underline cursor-pointer"
                      >
                        {t('dashboard.moreClients')}
                      </button>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                      {activeImporter ? (
                        <a
                          href={activeImporter.buildUrl(access.subscribe_url, brandName)}
                          className="inline-flex"
                        >
                          <Button
                            variant="primary"
                            size="sm"
                            leftIcon={<Download className="h-3.5 w-3.5" />}
                          >
                            {t('dashboard.importToClient', { client: activeImporter.name })}
                          </Button>
                        </a>
                      ) : (
                        <Button
                          variant="primary"
                          size="sm"
                          onClick={() => void handleCopyUrl(access.subscribe_url)}
                          leftIcon={
                            copiedUrl ? (
                              <Check className="h-3.5 w-3.5 text-emerald-400 dark:text-emerald-600" />
                            ) : (
                              <Copy className="h-3.5 w-3.5" />
                            )
                          }
                        >
                          {copiedUrl ? `${t('common.copiedShort')} ✓` : t('dashboard.copySubUrl')}
                        </Button>
                      )}

                      {activeImporter ? (
                        <Button
                          variant="outline"
                          size="sm"
                          onClick={() => void handleCopyUrl(access.subscribe_url)}
                          leftIcon={
                            copiedUrl ? (
                              <Check className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                            ) : (
                              <Copy className="h-3.5 w-3.5" />
                            )
                          }
                        >
                          {copiedUrl ? `${t('common.copiedShort')} ✓` : t('dashboard.copySubUrl')}
                        </Button>
                      ) : null}

                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => setQrModalOpen(true)}
                        leftIcon={<QrCode className="h-3.5 w-3.5" />}
                      >
                        {t('dashboard.scanQr')}
                      </Button>

                      {hasResetPrice ? (
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={() => setResetConfirmOpen(true)}
                          leftIcon={<RefreshCw className="h-3.5 w-3.5" />}
                        >
                          {t('dashboard.resetTraffic')}
                        </Button>
                      ) : null}
                    </div>

                    <div className="flex items-center gap-2 rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] px-2.5 py-1.5">
                      <Globe className="h-3.5 w-3.5 shrink-0 text-[var(--ink-muted)]" />
                      <span className="min-w-0 flex-1 truncate font-mono text-[11px] text-[var(--ink-secondary)]">
                        {access.subscribe_url}
                      </span>
                      <button
                        type="button"
                        onClick={() => void handleCopyUrl(access.subscribe_url)}
                        className="inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium text-[var(--ink-secondary)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
                      >
                        {copiedUrl ? (
                          <>
                            <Check className="h-3 w-3 text-emerald-600 dark:text-emerald-400" />
                            <span className="text-emerald-600 dark:text-emerald-400">
                              {t('common.copiedShort')} ✓
                            </span>
                          </>
                        ) : (
                          <>
                            <Copy className="h-3 w-3" />
                            <span>{t('common.copy')}</span>
                          </>
                        )}
                      </button>
                    </div>
                  </div>
                ) : null}
              </CardContent>
            </>
          ) : (
            /* Welcoming First-Visit Onboarding Hero Card when user has NO active subscription */
            <CardContent className="flex h-full flex-col justify-between gap-6 p-6">
              <div className="space-y-3">
                <div className="inline-flex h-10 w-10 items-center justify-center rounded-xl border border-[var(--accent-primary)]/25 bg-[var(--accent-soft)] text-[var(--accent-primary)]">
                  <Sparkles className="h-5 w-5" />
                </div>
                <div>
                  <h2 className="text-lg font-semibold tracking-tight text-[var(--ink-primary)]">
                    {t('dashboard.heroWelcomeTitle')}
                  </h2>
                  <p className="mt-1 max-w-lg text-sm leading-relaxed text-[var(--ink-secondary)]">
                    {t('dashboard.heroWelcomeDesc')}
                  </p>
                </div>
              </div>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                {[
                  { num: '01', label: t('dashboard.heroStep1') },
                  { num: '02', label: t('dashboard.heroStep2') },
                  { num: '03', label: t('dashboard.heroStep3') },
                ].map((step) => (
                  <div
                    key={step.num}
                    className="flex items-center gap-2.5 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/55 px-3 py-2.5"
                  >
                    <span className="font-mono text-[11px] font-semibold text-[var(--accent-primary)]">
                      {step.num}
                    </span>
                    <span className="text-xs font-medium text-[var(--ink-primary)]">
                      {step.label}
                    </span>
                  </div>
                ))}
              </div>

              <div className="flex flex-wrap items-center gap-2.5">
                <Link to="/plans">
                  <Button
                    variant="primary"
                    size="lg"
                    rightIcon={<ArrowRight className="h-4 w-4" />}
                  >
                    {t('dashboard.buyPlanCta')}
                  </Button>
                </Link>
                <Link to="/knowledge">
                  <Button
                    variant="outline"
                    size="lg"
                    leftIcon={<BookOpen className="h-4 w-4" />}
                  >
                    {t('dashboard.viewTutorial')}
                  </Button>
                </Link>
              </div>
            </CardContent>
          )}
        </Card>

        {/* Notice Card */}
        <Card className="flex flex-col lg:col-span-5">
          <CardHeader>
            <div className="flex items-center gap-2">
              <Bell className="h-4 w-4 text-[var(--ink-muted)]" />
              <CardTitle>{t('dashboard.notices')}</CardTitle>
              {bulletins.length > 1 ? (
                <span className="rounded-full bg-[var(--surface-subtle)] px-2 py-0.5 text-[11px] font-medium text-[var(--ink-muted)] tabular-nums">
                  {activeSlideIndex + 1} / {bulletins.length}
                </span>
              ) : null}
            </div>
            {bulletins.length > 1 ? (
              <div className="flex items-center gap-1">
                <button
                  type="button"
                  onClick={() =>
                    setSlideIndex((prev) => (prev - 1 + bulletins.length) % bulletins.length)
                  }
                  aria-label={t('dashboard.prevNotice')}
                  className="flex h-7 w-7 items-center justify-center rounded-lg border border-[var(--border-default)] text-[var(--ink-secondary)] transition-colors duration-150 hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)] cursor-pointer"
                >
                  <ChevronLeft className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  onClick={() => setSlideIndex((prev) => (prev + 1) % bulletins.length)}
                  aria-label={t('dashboard.nextNotice')}
                  className="flex h-7 w-7 items-center justify-center rounded-lg border border-[var(--border-default)] text-[var(--ink-secondary)] transition-colors duration-150 hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)] cursor-pointer"
                >
                  <ChevronRight className="h-3.5 w-3.5" />
                </button>
              </div>
            ) : null}
          </CardHeader>

          <CardContent className="flex flex-1 flex-col justify-between">
            {currentBulletin ? (
              <button
                type="button"
                onClick={() => setActiveNotice(currentBulletin)}
                className="group relative flex min-h-[188px] w-full flex-col justify-between overflow-hidden rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/55 p-4 text-left transition-all duration-150 hover:border-[var(--border-strong)] hover:shadow-[var(--shadow-card-hover)] cursor-pointer"
                style={
                  safeBulletinImg
                    ? {
                        backgroundImage: `linear-gradient(to top, rgba(9,9,11,0.9), rgba(9,9,11,0.28)), url("${safeBulletinImg}")`,
                        backgroundSize: 'cover',
                        backgroundPosition: 'center',
                      }
                    : undefined
                }
              >
                <div className="relative z-10 flex flex-wrap gap-1.5">
                  {(currentBulletin.tags ?? []).map((tag) => (
                    <Badge
                      key={tag}
                      variant={safeBulletinImg ? 'neutral' : 'primary'}
                      size="sm"
                      className={
                        safeBulletinImg
                          ? 'border-white/20 bg-black/45 text-white backdrop-blur-xs'
                          : undefined
                      }
                    >
                      {tag}
                    </Badge>
                  ))}
                </div>

                <div className="relative z-10 mt-6 space-y-2">
                  <h4
                    className={cn(
                      'line-clamp-2 text-[15px] font-semibold tracking-tight',
                      safeBulletinImg ? 'text-white' : 'text-[var(--ink-primary)]',
                    )}
                  >
                    {currentBulletin.title}
                  </h4>
                  <div className="flex items-center justify-between gap-2">
                    <p
                      className={cn(
                        'text-xs tabular-nums',
                        safeBulletinImg ? 'text-zinc-300' : 'text-[var(--ink-muted)]',
                      )}
                    >
                      {formatDate(currentBulletin.created_at, locale)}
                    </p>
                    <span
                      className={cn(
                        'inline-flex items-center gap-1 text-xs font-medium transition-transform duration-150 group-hover:translate-x-0.5',
                        safeBulletinImg ? 'text-white/90' : 'text-[var(--accent-primary)]',
                      )}
                    >
                      {t('dashboard.noticeReadMore')}
                      <ArrowRight className="h-3 w-3" />
                    </span>
                  </div>
                </div>
              </button>
            ) : (
              <EmptyState title={t('dashboard.noNotices')} className="min-h-[188px]" />
            )}

            {bulletins.length > 1 ? (
              <div className="mt-3 flex items-center justify-center gap-1.5">
                {bulletins.map((item, idx) => (
                  <button
                    key={item.id}
                    type="button"
                    aria-label={t('dashboard.slideLabel', { index: idx + 1 })}
                    onClick={() => setSlideIndex(idx)}
                    className={cn(
                      'h-1.5 rounded-full transition-all duration-200 cursor-pointer',
                      idx === activeSlideIndex
                        ? 'w-5 bg-[var(--accent-primary)]'
                        : 'w-1.5 bg-[var(--border-strong)] hover:bg-[var(--ink-muted)]',
                    )}
                  />
                ))}
              </div>
            ) : null}
          </CardContent>
        </Card>
      </div>

      {/* Quick-Stat Strip */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard
          title={t('dashboard.statsBalance')}
          value={formatCents(profile?.balance ?? 0, currencySymbol)}
          icon={<Wallet className="h-4 w-4" />}
          onClick={() => navigate('/profile')}
        />
        <StatCard
          title={t('dashboard.statsPendingOrders')}
          value={summary?.pending_orders ?? 0}
          highlight={(summary?.pending_orders ?? 0) > 0}
          icon={<ShoppingBag className="h-4 w-4" />}
          onClick={() => navigate('/orders')}
        />
        <StatCard
          title={t('dashboard.statsOpenTickets')}
          value={summary?.open_cases ?? 0}
          highlight={(summary?.open_cases ?? 0) > 0}
          icon={<MessageSquare className="h-4 w-4" />}
          onClick={() => navigate('/tickets')}
        />
        <StatCard
          title={t('dashboard.statsInvitedUsers')}
          value={summary?.invited_users ?? 0}
          icon={<Users className="h-4 w-4" />}
          onClick={() => navigate('/referrals')}
        />
      </div>

      {/* Shortcuts Strip */}
      <div>
        <h2 className="mb-3 text-xs font-semibold tracking-wider text-[var(--ink-muted)] uppercase">
          {t('dashboard.shortcuts')}
        </h2>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <Link
            to="/knowledge"
            className="group flex items-start justify-between gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4 shadow-[var(--shadow-card)] transition-all duration-150 hover:-translate-y-[1px] hover:border-[var(--border-strong)] hover:shadow-[var(--shadow-card-hover)]"
          >
            <div className="flex items-start gap-3">
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-subtle)] text-[var(--ink-secondary)] group-hover:text-[var(--accent-primary)]">
                <BookOpen className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="text-sm font-medium text-[var(--ink-primary)]">
                  {t('dashboard.viewTutorial')}
                </div>
                <p className="mt-0.5 line-clamp-1 text-xs text-[var(--ink-muted)]">
                  {t('dashboard.shortcutTutorialDesc')}
                </p>
              </div>
            </div>
            <ArrowRight className="mt-1 h-4 w-4 shrink-0 text-[var(--ink-muted)] transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-[var(--ink-primary)]" />
          </Link>

          <button
            type="button"
            disabled={!access?.subscribe_url}
            onClick={() => setImportModalOpen(true)}
            className="group flex items-start justify-between gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4 text-left shadow-[var(--shadow-card)] transition-all duration-150 hover:-translate-y-[1px] hover:border-[var(--border-strong)] hover:shadow-[var(--shadow-card-hover)] disabled:pointer-events-none disabled:opacity-50 cursor-pointer"
          >
            <div className="flex items-start gap-3">
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-subtle)] text-[var(--ink-secondary)] group-hover:text-[var(--accent-primary)]">
                <Download className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="text-sm font-medium text-[var(--ink-primary)]">
                  {t('dashboard.quickSubscribe')}
                </div>
                <p className="mt-0.5 line-clamp-1 text-xs text-[var(--ink-muted)]">
                  {t('dashboard.shortcutSubscribeDesc')}
                </p>
              </div>
            </div>
            <ArrowRight className="mt-1 h-4 w-4 shrink-0 text-[var(--ink-muted)] transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-[var(--ink-primary)]" />
          </button>

          <Link
            to="/plans"
            className="group flex items-start justify-between gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4 shadow-[var(--shadow-card)] transition-all duration-150 hover:-translate-y-[1px] hover:border-[var(--border-strong)] hover:shadow-[var(--shadow-card-hover)]"
          >
            <div className="flex items-start gap-3">
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-subtle)] text-[var(--ink-secondary)] group-hover:text-[var(--accent-primary)]">
                <ShoppingBag className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="text-sm font-medium text-[var(--ink-primary)]">
                  {access?.plan_id ? t('dashboard.renewSubscription') : t('dashboard.buyPlanCta')}
                </div>
                <p className="mt-0.5 line-clamp-1 text-xs text-[var(--ink-muted)]">
                  {t('dashboard.shortcutPlansDesc')}
                </p>
              </div>
            </div>
            <ArrowRight className="mt-1 h-4 w-4 shrink-0 text-[var(--ink-muted)] transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-[var(--ink-primary)]" />
          </Link>

          <Link
            to="/tickets"
            className="group flex items-start justify-between gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4 shadow-[var(--shadow-card)] transition-all duration-150 hover:-translate-y-[1px] hover:border-[var(--border-strong)] hover:shadow-[var(--shadow-card-hover)]"
          >
            <div className="flex items-start gap-3">
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-subtle)] text-[var(--ink-secondary)] group-hover:text-[var(--accent-primary)]">
                <MessageSquare className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="text-sm font-medium text-[var(--ink-primary)]">
                  {t('dashboard.encounteredIssue')}
                </div>
                <p className="mt-0.5 line-clamp-1 text-xs text-[var(--ink-muted)]">
                  {t('dashboard.shortcutTicketsDesc')}
                </p>
              </div>
            </div>
            <ArrowRight className="mt-1 h-4 w-4 shrink-0 text-[var(--ink-muted)] transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-[var(--ink-primary)]" />
          </Link>
        </div>
      </div>

      {/* Notice Detail Modal */}
      <Modal
        open={Boolean(activeNotice)}
        onClose={() => setActiveNotice(null)}
        title={activeNotice?.title}
        description={activeNotice ? formatDateTime(activeNotice.created_at, locale) : undefined}
        size="lg"
        footer={
          <Button variant="primary" onClick={() => setActiveNotice(null)}>
            {t('common.close')}
          </Button>
        }
      >
        {activeNotice ? <MarkdownView content={activeNotice.content} /> : null}
      </Modal>

      {/* One-Click Import Modal (Full Client List) */}
      <Modal
        open={importModalOpen}
        onClose={() => setImportModalOpen(false)}
        title={t('dashboard.importModalTitle')}
        description={t('dashboard.importModalDesc')}
        size="md"
        footer={
          <div className="flex w-full items-center justify-between gap-2">
            <Link
              to="/knowledge"
              onClick={() => setImportModalOpen(false)}
              className="text-xs font-medium text-[var(--accent-primary)] hover:underline"
            >
              {t('dashboard.needHelpTutorial')}
            </Link>
            <Button variant="outline" onClick={() => setImportModalOpen(false)}>
              {t('common.close')}
            </Button>
          </div>
        }
      >
        {access?.subscribe_url ? (
          <div className="space-y-4">
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <Button
                variant="primary"
                className="justify-start"
                onClick={() => void handleCopyUrl(access.subscribe_url)}
                leftIcon={
                  copiedUrl ? (
                    <Check className="h-4 w-4 text-emerald-400 dark:text-emerald-600" />
                  ) : (
                    <Copy className="h-4 w-4" />
                  )
                }
              >
                {copiedUrl ? `${t('common.copiedShort')} ✓` : t('dashboard.copySubUrl')}
              </Button>
              <Button
                variant="outline"
                className="justify-start"
                onClick={() => {
                  setImportModalOpen(false);
                  setQrModalOpen(true);
                }}
                leftIcon={<QrCode className="h-4 w-4" />}
              >
                {t('dashboard.scanQr')}
              </Button>
              {hasHysteria2 ? (
                <Button
                  variant="outline"
                  className="justify-start sm:col-span-2"
                  onClick={() => {
                    const sep = access.subscribe_url.includes('?') ? '&' : '?';
                    void handleCopyUrl(`${access.subscribe_url}${sep}types=hysteria2`);
                  }}
                  leftIcon={<Copy className="h-4 w-4" />}
                >
                  {t('dashboard.copyHy2Url')}
                </Button>
              ) : null}
            </div>

            <div className="space-y-2.5">
              <div className="flex items-center justify-between text-xs">
                <span className="font-medium text-[var(--ink-secondary)]">
                  {clientOS !== 'unknown' && !showAllClients
                    ? t('dashboard.osDetected', { os: OS_DISPLAY_NAME[clientOS] })
                    : t('common.all')}
                </span>
                {clientOS !== 'unknown' ? (
                  <button
                    type="button"
                    onClick={() => setShowAllClients((v) => !v)}
                    className="font-medium text-[var(--accent-primary)] hover:underline cursor-pointer"
                  >
                    {showAllClients
                      ? t('dashboard.showRecommended')
                      : t('dashboard.showAllClients')}
                  </button>
                ) : null}
              </div>

              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                {visibleClients.map((client) => (
                  <a
                    key={client.id}
                    href={client.buildUrl(access.subscribe_url, brandName)}
                    className="group flex items-center justify-between rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] px-3.5 py-2.5 text-sm font-medium text-[var(--ink-primary)] transition-all duration-150 hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]/60"
                  >
                    <span>{client.name}</span>
                    <ExternalLink className="h-3.5 w-3.5 text-[var(--ink-muted)] transition-colors group-hover:text-[var(--accent-primary)]" />
                  </a>
                ))}
              </div>
            </div>
          </div>
        ) : null}
      </Modal>

      {/* QR Code Modal with Protocol Filter & PNG/SVG Download */}
      <QRCodeModal
        open={qrModalOpen}
        onClose={() => setQrModalOpen(false)}
        title={t('dashboard.qrTitle')}
        value={access?.subscribe_url ?? ''}
        enableProtocolFilter
        protocolOptions={access?.available_protocols}
        filterLabel={t('dashboard.qrProtocolFilter')}
        copyLabel={t('dashboard.copySubUrl')}
        fileName="subscription-qr"
      />

      {/* Reset Traffic Confirmation */}
      <ConfirmDialog
        open={resetConfirmOpen}
        onClose={() => setResetConfirmOpen(false)}
        onConfirm={handleResetTrafficOrder}
        title={t('dashboard.resetTraffic')}
        description={t('dashboard.resetTrafficConfirm')}
        confirmLabel={t('common.confirm')}
        cancelLabel={t('common.cancel')}
        loading={creatingResetOrder}
      />
    </div>
  );
}
