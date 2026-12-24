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
  Gauge,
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
import type { BulletinDTO } from '@/types/portal';

type ClientOS = 'windows' | 'macos' | 'ios' | 'android' | 'unknown';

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
  {
    id: 'v2rayn',
    name: 'V2rayN',
    os: ['windows', 'macos'],
    buildUrl: (raw, title) =>
      `v2rayn://install-sub?url=${encodeURIComponent(raw)}&name=${encodeURIComponent(title)}`,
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

  const [slideIndex, setSlideIndex] = useState(0);
  const [activeNotice, setActiveNotice] = useState<BulletinDTO | null>(null);
  const [importModalOpen, setImportModalOpen] = useState(false);
  const [showAllClients, setShowAllClients] = useState(false);
  const [qrModalOpen, setQrModalOpen] = useState(false);
  const [copiedUrl, setCopiedUrl] = useState(false);
  const [resetConfirmOpen, setResetConfirmOpen] = useState(false);
  const [creatingResetOrder, setCreatingResetOrder] = useState(false);
  const popupShownRef = useRef(false);

  const clientOS = useMemo(() => detectClientOS(), []);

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

  const handleCopyUrl = async (url: string) => {
    const ok = await copyToClipboard(url);
    if (ok) {
      setCopiedUrl(true);
      toast.success(t('common.copied'));
      setTimeout(() => setCopiedUrl(false), 1800);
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

  const currentBulletin = bulletins[slideIndex % Math.max(1, bulletins.length)];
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
        {access?.subscribe_url ? (
          <Button
            variant="primary"
            onClick={() => setImportModalOpen(true)}
            leftIcon={<Download className="h-4 w-4" />}
          >
            {t('dashboard.quickSubscribe')}
          </Button>
        ) : null}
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
        {/* Flat Hero Subscription Card */}
        <Card className="lg:col-span-7">
          <CardHeader>
            <div className="space-y-2">
              <div className="text-xs font-medium text-[var(--ink-muted)]">
                {t('dashboard.mySubscription')}
              </div>
              {access?.plan ? (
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
              ) : null}
            </div>
            {access?.plan_id ? (
              <Link to={`/plans/${access.plan_id}`}>
                <Button size="sm" variant="outline">
                  {t('dashboard.renewSubscription')}
                </Button>
              </Link>
            ) : null}
          </CardHeader>

          <CardContent>
            {access?.plan ? (
              <div className="space-y-5">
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
                      <span className="font-medium text-[var(--ink-primary)]">
                        {Math.round(usagePct)}%
                      </span>
                    </div>
                  </div>

                  <div className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--surface-subtle)]">
                    <div
                      className={cn(
                        'h-full rounded-full transition-all duration-500',
                        usageBarClass,
                      )}
                      style={{ width: `${usagePct}%` }}
                    />
                  </div>

                  <div className="flex flex-wrap items-center gap-x-5 gap-y-1.5 pt-1 text-xs text-[var(--ink-secondary)]">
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

                {/* Streamlined Actions */}
                <div className="flex flex-wrap items-center gap-2 border-t border-[var(--border-default)] pt-4">
                  <Button
                    variant="primary"
                    size="sm"
                    onClick={() => setImportModalOpen(true)}
                    leftIcon={<Download className="h-3.5 w-3.5" />}
                  >
                    {t('dashboard.quickSubscribe')}
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => setQrModalOpen(true)}
                    leftIcon={<QrCode className="h-3.5 w-3.5" />}
                  >
                    {t('dashboard.scanQr')}
                  </Button>
                  {access.subscribe_url ? (
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => handleCopyUrl(access.subscribe_url)}
                      leftIcon={
                        copiedUrl ? (
                          <Check className="h-3.5 w-3.5 text-emerald-500" />
                        ) : (
                          <Copy className="h-3.5 w-3.5" />
                        )
                      }
                    >
                      {t('dashboard.copySubUrl')}
                    </Button>
                  ) : null}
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
              </div>
            ) : (
              <EmptyState
                icon={<Sparkles className="h-5 w-5" />}
                title={t('dashboard.noSubscription')}
                description={t('dashboard.noSubscriptionDesc')}
                action={
                  <Link to="/plans">
                    <Button variant="primary" rightIcon={<ArrowRight className="h-4 w-4" />}>
                      {t('dashboard.buySubscription')}
                    </Button>
                  </Link>
                }
              />
            )}
          </CardContent>
        </Card>

        {/* Notice Card */}
        <Card className="flex flex-col lg:col-span-5">
          <CardHeader>
            <div className="flex items-center gap-2">
              <Bell className="h-4 w-4 text-[var(--ink-muted)]" />
              <CardTitle>{t('dashboard.notices')}</CardTitle>
            </div>
            {bulletins.length > 1 ? (
              <div className="flex items-center gap-1">
                <button
                  type="button"
                  onClick={() =>
                    setSlideIndex((prev) => (prev - 1 + bulletins.length) % bulletins.length)
                  }
                  aria-label={t('dashboard.prevNotice')}
                  className="flex h-7 w-7 items-center justify-center rounded-lg border border-[var(--border-default)] text-[var(--ink-secondary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
                >
                  <ChevronLeft className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  onClick={() => setSlideIndex((prev) => (prev + 1) % bulletins.length)}
                  aria-label={t('dashboard.nextNotice')}
                  className="flex h-7 w-7 items-center justify-center rounded-lg border border-[var(--border-default)] text-[var(--ink-secondary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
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
                className="group relative flex min-h-[164px] w-full flex-col justify-end overflow-hidden rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/55 p-4 text-left transition-colors hover:border-[var(--border-strong)] cursor-pointer"
                style={
                  currentBulletin.img_url
                    ? {
                        backgroundImage: `linear-gradient(to top, rgba(9,9,11,0.86), rgba(9,9,11,0.22)), url(${currentBulletin.img_url})`,
                        backgroundSize: 'cover',
                        backgroundPosition: 'center',
                      }
                    : undefined
                }
              >
                <div className="relative z-10 space-y-2">
                  {(currentBulletin.tags ?? []).length > 0 ? (
                    <div className="flex flex-wrap gap-1.5">
                      {currentBulletin.tags.map((tag) => (
                        <Badge
                          key={tag}
                          variant={currentBulletin.img_url ? 'neutral' : 'primary'}
                          size="sm"
                        >
                          {tag}
                        </Badge>
                      ))}
                    </div>
                  ) : null}
                  <h4
                    className={cn(
                      'line-clamp-2 text-[15px] font-semibold tracking-tight',
                      currentBulletin.img_url ? 'text-white' : 'text-[var(--ink-primary)]',
                    )}
                  >
                    {currentBulletin.title}
                  </h4>
                  <p
                    className={cn(
                      'text-xs tabular-nums',
                      currentBulletin.img_url ? 'text-zinc-300' : 'text-[var(--ink-muted)]',
                    )}
                  >
                    {formatDate(currentBulletin.created_at, locale)}
                  </p>
                </div>
              </button>
            ) : (
              <EmptyState title={t('dashboard.noNotices')} className="min-h-[164px]" />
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
                      'h-1 rounded-full transition-all cursor-pointer',
                      idx === slideIndex % bulletins.length
                        ? 'w-5 bg-[var(--ink-primary)]'
                        : 'w-1.5 bg-[var(--border-strong)]',
                    )}
                  />
                ))}
              </div>
            ) : null}
          </CardContent>
        </Card>
      </div>

      {/* Uncluttered Quick-Stat Strip */}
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
        <h2 className="mb-3 text-xs font-medium text-[var(--ink-muted)]">
          {t('dashboard.shortcuts')}
        </h2>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <Link
            to="/knowledge"
            className="flex items-center justify-between rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] px-4 py-3.5 shadow-[var(--shadow-card)] transition-colors hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]/35"
          >
            <div className="flex items-center gap-3">
              <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-[var(--surface-subtle)] text-[var(--ink-secondary)]">
                <BookOpen className="h-4 w-4" />
              </div>
              <span className="text-sm font-medium text-[var(--ink-primary)]">
                {t('dashboard.viewTutorial')}
              </span>
            </div>
            <ArrowRight className="h-4 w-4 text-[var(--ink-muted)]" />
          </Link>

          <button
            type="button"
            disabled={!access?.subscribe_url}
            onClick={() => setImportModalOpen(true)}
            className="flex items-center justify-between rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] px-4 py-3.5 text-left shadow-[var(--shadow-card)] transition-colors hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]/35 disabled:opacity-50 cursor-pointer"
          >
            <div className="flex items-center gap-3">
              <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-[var(--surface-subtle)] text-[var(--ink-secondary)]">
                <Download className="h-4 w-4" />
              </div>
              <span className="text-sm font-medium text-[var(--ink-primary)]">
                {t('dashboard.quickSubscribe')}
              </span>
            </div>
            <ArrowRight className="h-4 w-4 text-[var(--ink-muted)]" />
          </button>

          <Link
            to="/plans"
            className="flex items-center justify-between rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] px-4 py-3.5 shadow-[var(--shadow-card)] transition-colors hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]/35"
          >
            <div className="flex items-center gap-3">
              <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-[var(--surface-subtle)] text-[var(--ink-secondary)]">
                <ShoppingBag className="h-4 w-4" />
              </div>
              <span className="text-sm font-medium text-[var(--ink-primary)]">
                {access?.plan_id ? t('dashboard.renewSubscription') : t('dashboard.buySubscription')}
              </span>
            </div>
            <ArrowRight className="h-4 w-4 text-[var(--ink-muted)]" />
          </Link>

          <Link
            to="/tickets"
            className="flex items-center justify-between rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] px-4 py-3.5 shadow-[var(--shadow-card)] transition-colors hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]/35"
          >
            <div className="flex items-center gap-3">
              <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-[var(--surface-subtle)] text-[var(--ink-secondary)]">
                <MessageSquare className="h-4 w-4" />
              </div>
              <span className="text-sm font-medium text-[var(--ink-primary)]">
                {t('dashboard.encounteredIssue')}
              </span>
            </div>
            <ArrowRight className="h-4 w-4 text-[var(--ink-muted)]" />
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

      {/* One-Click Import Modal */}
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
                onClick={() => handleCopyUrl(access.subscribe_url)}
                leftIcon={<Copy className="h-4 w-4" />}
              >
                {t('dashboard.copySubUrl')}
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
                    className="flex items-center justify-between rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] px-3.5 py-2.5 text-sm font-medium text-[var(--ink-primary)] transition-colors hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]/50"
                  >
                    <span>{client.name}</span>
                    <ArrowRight className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                  </a>
                ))}
              </div>
            </div>
          </div>
        ) : null}
      </Modal>

      {/* QR Code Modal with Protocol Filter */}
      <QRCodeModal
        open={qrModalOpen}
        onClose={() => setQrModalOpen(false)}
        title={t('dashboard.qrTitle')}
        value={access?.subscribe_url ?? ''}
        enableProtocolFilter
        protocolOptions={access?.available_protocols}
        filterLabel={t('dashboard.qrProtocolFilter')}
        copyLabel={t('dashboard.copySubUrl')}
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
