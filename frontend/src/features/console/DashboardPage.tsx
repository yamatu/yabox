import { useMemo, useState, type ReactNode } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Area,
  AreaChart,
  Bar,
  BarChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import {
  Activity,
  AlertCircle,
  ArrowDownRight,
  ArrowRight,
  ArrowUpRight,
  BarChart3,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Circle,
  Coins,
  Cpu,
  Database,
  Download,
  Eye,
  FileSearch,
  MessageSquare,
  RefreshCw,
  Rocket,
  Server,
  ShieldCheck,
  Trash2,
  TrendingUp,
  Upload,
  UserPlus,
  Users,
  Wallet,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  clearSystemCache,
  getAuditLogs,
  getConsoleGateways,
  getConsoleNodes,
  getConsoleOverview,
  getConsolePlans,
  getGroups,
  getOpsFailedJobs,
  getOpsQueues,
  getOpsStatus,
  getOrderMetrics,
  getSettings,
  getTrafficRank,
  triggerStatRollup,
} from '@/api/console';
import { cn } from '@/lib/cn';
import { runtime } from '@/lib/runtime';
import { useSessionStore } from '@/stores/session';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  DataTable,
  Input,
  Modal,
  Select,
  Tabs,
  formatBytes,
  formatCents,
  formatDateTime,
  formatRelativeTime,
  type DataTableColumn,
} from '@/components/ui';
import type { AdminAuditLogDTO, OpsFailedJobDTO, TrafficRankItemDTO } from '@/types/console';
import { ConsolePageHeader, formatIsoDate, showErrorToast, useCurrencySymbol } from './shared';
import { useOpsT } from './consoleI18nOps';

type RangePreset = '7d' | '30d' | '90d' | '180d' | '365d' | 'custom';
type RankRange = 'today' | '7d' | '30d';

function computeDateRange(preset: RangePreset, customStart: string, customEnd: string) {
  const now = new Date();
  if (preset === 'custom' && customStart && customEnd) {
    return { start_date: customStart, end_date: customEnd };
  }
  const daysMap: Record<Exclude<RangePreset, 'custom'>, number> = {
    '7d': 7,
    '30d': 30,
    '90d': 90,
    '180d': 180,
    '365d': 365,
  };
  const days = daysMap[preset === 'custom' ? '30d' : preset];
  const start = new Date(now.getTime() - (days - 1) * 86400 * 1000);
  return {
    start_date: formatIsoDate(start),
    end_date: formatIsoDate(now),
  };
}

function computeUnixRange(range: RankRange): { start_time: number; end_time: number } {
  const now = Math.floor(Date.now() / 1000);
  if (range === 'today') {
    const startOfDay = new Date();
    startOfDay.setHours(0, 0, 0, 0);
    return { start_time: Math.floor(startOfDay.getTime() / 1000), end_time: now };
  }
  const days = range === '7d' ? 7 : 30;
  return { start_time: now - days * 86400, end_time: now };
}

interface MetricTileProps {
  title: string;
  value: ReactNode;
  subtitle?: ReactNode;
  icon: ReactNode;
  trend?: number | null;
  highlight?: boolean;
  onClick?: () => void;
}

function MetricTile({
  title,
  value,
  subtitle,
  icon,
  trend,
  highlight = false,
  onClick,
}: MetricTileProps) {
  const Comp = onClick ? 'button' : 'div';
  const showTrend =
    typeof trend === 'number' && Number.isFinite(trend) && Math.abs(trend) >= 0.05;
  const positive = (trend ?? 0) > 0;

  return (
    <Comp
      type={onClick ? 'button' : undefined}
      onClick={onClick}
      className={cn(
        'group w-full rounded-xl border bg-[var(--surface-card)] p-4 text-left transition-colors',
        highlight
          ? 'border-amber-500/40 bg-amber-500/[0.03]'
          : 'border-[var(--border-default)]',
        onClick
          ? 'cursor-pointer hover:border-[var(--accent-primary)]/40 hover:bg-[var(--surface-subtle)]/30'
          : '',
      )}
    >
      <div className="flex items-center justify-between gap-2">
        <span className="truncate text-xs font-medium text-[var(--ink-muted)]">{title}</span>
        <span
          className={cn(
            'shrink-0 text-[var(--ink-muted)] transition-colors',
            highlight ? 'text-amber-600 dark:text-amber-400' : 'group-hover:text-[var(--ink-secondary)]',
          )}
        >
          {icon}
        </span>
      </div>

      <div className="mt-2.5 flex items-baseline gap-2">
        <span className="text-xl font-semibold tracking-tight tabular-nums text-[var(--ink-primary)]">
          {value}
        </span>
        {showTrend ? (
          <span
            className={cn(
              'inline-flex items-center gap-0.5 text-[11px] font-medium tabular-nums',
              positive
                ? 'text-emerald-600 dark:text-emerald-400'
                : 'text-rose-600 dark:text-rose-400',
            )}
          >
            {positive ? (
              <ArrowUpRight className="h-3 w-3" />
            ) : (
              <ArrowDownRight className="h-3 w-3" />
            )}
            {Math.abs(trend as number).toFixed(1)}%
          </span>
        ) : null}
      </div>

      {subtitle ? (
        <div className="mt-1.5 truncate text-[11px] tabular-nums text-[var(--ink-muted)]">
          {subtitle}
        </div>
      ) : null}
    </Comp>
  );
}

const ONBOARDING_HIDDEN_KEY = 'console.onboarding.hidden';

export function DashboardPage() {
  const { t, dateLocale } = useOpsT();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const currency = useCurrencySymbol();
  const role = useSessionStore((s) => s.role);
  const basePath = runtime.consolePrefix.replace(/\/+$/, '');

  const [onboardingDismissed, setOnboardingDismissed] = useState<boolean>(() => {
    try {
      return localStorage.getItem(ONBOARDING_HIDDEN_KEY) === '1';
    } catch {
      return false;
    }
  });
  const [onboardingCollapsed, setOnboardingCollapsed] = useState(false);

  const shouldCheckOnboarding = role === 'admin' && !onboardingDismissed;

  const siteSettingsQuery = useQuery({
    queryKey: ['console', 'onboarding', 'settings-site'],
    queryFn: () => getSettings('site'),
    enabled: shouldCheckOnboarding,
    staleTime: 60_000,
    retry: false,
  });

  const onboardingGroupsQuery = useQuery({
    queryKey: ['console', 'groups'],
    queryFn: getGroups,
    enabled: shouldCheckOnboarding,
    staleTime: 60_000,
    retry: false,
  });

  const onboardingPlansQuery = useQuery({
    queryKey: ['console', 'plans'],
    queryFn: getConsolePlans,
    enabled: shouldCheckOnboarding,
    staleTime: 60_000,
    retry: false,
  });

  const onboardingNodesQuery = useQuery({
    queryKey: ['console', 'onboarding', 'nodes'],
    queryFn: () => getConsoleNodes(),
    enabled: shouldCheckOnboarding,
    staleTime: 60_000,
    retry: false,
  });

  const onboardingGatewaysQuery = useQuery({
    queryKey: ['console', 'gateways'],
    queryFn: getConsoleGateways,
    enabled: shouldCheckOnboarding,
    staleTime: 60_000,
    retry: false,
  });

  const onboardingChecks = useMemo(() => {
    const rawAppUrl = String(siteSettingsQuery.data?.app_url ?? '').trim();
    const appUrlReady = /^https?:\/\/[^/\s]+/i.test(rawAppUrl);
    const groupsReady = (onboardingGroupsQuery.data?.length ?? 0) > 0;
    const plansReady = (onboardingPlansQuery.data?.length ?? 0) > 0;
    const nodesReady = (onboardingNodesQuery.data?.length ?? 0) > 0;
    const gateways = onboardingGatewaysQuery.data ?? [];
    const gatewaysReady = gateways.some((g) => g.enable);

    return [
      {
        key: 'site',
        ready: appUrlReady,
        title: t('dash.onboardSiteTitle'),
        desc: t('dash.onboardSiteDesc'),
        cta: t('dash.onboardSiteBtn'),
        path: `${basePath}/settings`,
      },
      {
        key: 'groups',
        ready: groupsReady,
        title: t('dash.onboardGroupsTitle'),
        desc: t('dash.onboardGroupsDesc'),
        cta: t('dash.onboardGroupsBtn'),
        path: `${basePath}/groups-routes`,
      },
      {
        key: 'plans',
        ready: plansReady,
        title: t('dash.onboardPlansTitle'),
        desc: t('dash.onboardPlansDesc'),
        cta: t('dash.onboardPlansBtn'),
        path: `${basePath}/plans`,
      },
      {
        key: 'nodes',
        ready: nodesReady,
        title: t('dash.onboardNodesTitle'),
        desc: t('dash.onboardNodesDesc'),
        cta: t('dash.onboardNodesBtn'),
        path: `${basePath}/nodes`,
      },
      {
        key: 'gateways',
        ready: gatewaysReady,
        title: t('dash.onboardGatewaysTitle'),
        desc:
          !gatewaysReady && gateways.length > 0
            ? t('dash.onboardGatewaysDisabledHint', { count: gateways.length })
            : t('dash.onboardGatewaysDesc'),
        cta: t('dash.onboardGatewaysBtn'),
        path: `${basePath}/gateways`,
      },
    ];
  }, [
    siteSettingsQuery.data,
    onboardingGroupsQuery.data,
    onboardingPlansQuery.data,
    onboardingNodesQuery.data,
    onboardingGatewaysQuery.data,
    basePath,
    t,
  ]);

  const onboardingLoading =
    siteSettingsQuery.isLoading ||
    onboardingGroupsQuery.isLoading ||
    onboardingPlansQuery.isLoading ||
    onboardingNodesQuery.isLoading ||
    onboardingGatewaysQuery.isLoading;
  const onboardingReadyCount = onboardingChecks.filter((c) => c.ready).length;
  const showOnboardingCard =
    shouldCheckOnboarding &&
    !onboardingLoading &&
    onboardingReadyCount < onboardingChecks.length;

  const dismissOnboarding = () => {
    setOnboardingDismissed(true);
    try {
      localStorage.setItem(ONBOARDING_HIDDEN_KEY, '1');
    } catch {
      // ignore storage errors
    }
  };

  const [orderRange, setOrderRange] = useState<RangePreset>('30d');
  const [customStart, setCustomStart] = useState(() => {
    const d = new Date(Date.now() - 29 * 86400 * 1000);
    return formatIsoDate(d);
  });
  const [customEnd, setCustomEnd] = useState(() => formatIsoDate(new Date()));
  const [chartMode, setChartMode] = useState<'amount' | 'count'>('amount');

  const [nodeRankRange, setNodeRankRange] = useState<RankRange>('today');
  const [userRankRange, setUserRankRange] = useState<RankRange>('today');

  const [failedJobsOpen, setFailedJobsOpen] = useState(false);
  const [failedJobsPage, setFailedJobsPage] = useState(1);
  const [selectedJob, setSelectedJob] = useState<OpsFailedJobDTO | null>(null);

  const [auditOpen, setAuditOpen] = useState(false);
  const [auditPage, setAuditPage] = useState(1);
  const [auditQuery, setAuditQuery] = useState('');

  const overviewQuery = useQuery({
    queryKey: ['console', 'overview'],
    queryFn: getConsoleOverview,
    refetchInterval: 300_000,
  });

  const orderDates = useMemo(
    () => computeDateRange(orderRange, customStart, customEnd),
    [orderRange, customStart, customEnd],
  );

  const orderMetricsQuery = useQuery({
    queryKey: ['console', 'order-metrics', orderDates],
    queryFn: () => getOrderMetrics(orderDates),
    refetchInterval: 30_000,
  });

  const nodeRankWindow = useMemo(() => computeUnixRange(nodeRankRange), [nodeRankRange]);
  const userRankWindow = useMemo(() => computeUnixRange(userRankRange), [userRankRange]);

  const nodeRankQuery = useQuery({
    queryKey: ['console', 'traffic-rank', 'node', nodeRankRange],
    queryFn: () => getTrafficRank({ type: 'node', ...nodeRankWindow, limit: 15 }),
    refetchInterval: 30_000,
  });

  const userRankQuery = useQuery({
    queryKey: ['console', 'traffic-rank', 'user', userRankRange],
    queryFn: () => getTrafficRank({ type: 'user', ...userRankWindow, limit: 15 }),
    refetchInterval: 30_000,
  });

  const opsStatusQuery = useQuery({
    queryKey: ['console', 'ops-status'],
    queryFn: getOpsStatus,
    refetchInterval: 30_000,
  });

  const queueStatsQuery = useQuery({
    queryKey: ['console', 'ops-queues'],
    queryFn: getOpsQueues,
    refetchInterval: 30_000,
  });

  const failedJobsQuery = useQuery({
    queryKey: ['console', 'ops-failed-jobs', failedJobsPage],
    queryFn: () => getOpsFailedJobs({ page: failedJobsPage, per_page: 15 }),
    enabled: failedJobsOpen,
  });

  const auditLogsQuery = useQuery({
    queryKey: ['console', 'ops-audit-logs', auditPage, auditQuery],
    queryFn: () => getAuditLogs({ page: auditPage, per_page: 20, q: auditQuery || undefined }),
    enabled: auditOpen,
  });

  const clearCacheMut = useMutation({
    mutationFn: clearSystemCache,
    onSuccess: () => {
      toast.success(t('dash.cacheCleared'));
      void queryClient.invalidateQueries({ queryKey: ['console'] });
    },
    onError: (e) => showErrorToast(e, t('dash.cacheClearFailed')),
  });

  const rollupMut = useMutation({
    mutationFn: triggerStatRollup,
    onSuccess: () => {
      toast.success(t('dash.rollupTriggered'));
      void queryClient.invalidateQueries({ queryKey: ['console', 'overview'] });
      void queryClient.invalidateQueries({ queryKey: ['console', 'order-metrics'] });
    },
    onError: (e) => showErrorToast(e, t('dash.rollupFailed')),
  });

  const ov = overviewQuery.data;
  const orderSeries = useMemo(
    () =>
      (orderMetricsQuery.data?.series ?? []).map((pt) => ({
        ...pt,
        paid_major: Number((pt.paid_total / 100).toFixed(2)),
        commission_major: Number((pt.commission_total / 100).toFixed(2)),
      })),
    [orderMetricsQuery.data],
  );
  const hasOrderChartData = useMemo(
    () =>
      orderSeries.some(
        (pt) =>
          pt.paid_total > 0 ||
          pt.commission_total > 0 ||
          pt.paid_count > 0 ||
          pt.commission_count > 0,
      ),
    [orderSeries],
  );
  const summary = orderMetricsQuery.data?.summary;
  const queue = queueStatsQuery.data;
  const sys = opsStatusQuery.data;

  const formatUptime = (seconds: number | undefined): string => {
    if (!seconds || seconds < 0) return '—';
    const d = Math.floor(seconds / 86400);
    const h = Math.floor((seconds % 86400) / 3600);
    const m = Math.floor((seconds % 3600) / 60);
    if (d > 0) return t('dash.uptimeDays', { d, h, m });
    if (h > 0) return t('dash.uptimeHours', { h, m });
    return t('dash.uptimeMins', { m });
  };

  const queueStatusLabel =
    queue?.status === 'normal'
      ? t('dash.queueNormal')
      : queue?.status === 'degraded'
        ? t('dash.queueDegraded')
        : queue?.status
          ? t('dash.queueDown')
          : t('dash.queueUnknown');

  const failedJobColumns: DataTableColumn<OpsFailedJobDTO>[] = [
    {
      key: 'id',
      header: t('common.id'),
      render: (r) => <span className="font-mono text-xs tabular-nums">{String(r.id)}</span>,
    },
    {
      key: 'failed_at',
      header: t('dash.colTime'),
      render: (r) => (
        <span className="text-xs whitespace-nowrap tabular-nums">
          {formatDateTime(r.failed_at, dateLocale)}
        </span>
      ),
    },
    {
      key: 'queue',
      header: t('dash.colQueue'),
      render: (r) => <Badge variant="neutral">{r.queue}</Badge>,
    },
    {
      key: 'job_name',
      header: t('dash.colJob'),
      render: (r) => (
        <span className="block max-w-[220px] truncate font-mono text-xs" title={r.job_name}>
          {r.job_name}
        </span>
      ),
    },
    {
      key: 'exception',
      header: t('dash.colException'),
      render: (r) => (
        <span
          className="block max-w-[260px] truncate text-xs text-rose-600 dark:text-rose-400"
          title={r.exception}
        >
          {r.exception.split('\n')[0]}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('dash.colInspect'),
      align: 'right',
      render: (r) => (
        <Button
          size="sm"
          variant="ghost"
          onClick={() => setSelectedJob(r)}
          leftIcon={<Eye className="h-3.5 w-3.5" />}
        >
          {t('common.details')}
        </Button>
      ),
    },
  ];

  const auditColumns: DataTableColumn<AdminAuditLogDTO>[] = [
    {
      key: 'created_at',
      header: t('dash.colTime'),
      render: (r) => (
        <span className="text-xs whitespace-nowrap tabular-nums">
          {formatDateTime(r.created_at, dateLocale)}
        </span>
      ),
    },
    {
      key: 'admin',
      header: t('dash.colOperator'),
      render: (r) => <span className="text-xs font-medium">{r.admin_email || `#${r.admin_id}`}</span>,
    },
    {
      key: 'method',
      header: t('dash.colAction'),
      render: (r) => (
        <div className="flex items-center gap-2">
          <Badge
            variant={r.method === 'DELETE' ? 'danger' : r.method === 'POST' ? 'primary' : 'info'}
            size="sm"
          >
            {r.method}
          </Badge>
          <span className="max-w-[240px] truncate font-mono text-xs">{r.path}</span>
        </div>
      ),
    },
    {
      key: 'status_code',
      header: t('common.status'),
      render: (r) => (
        <Badge variant={r.status_code < 400 ? 'success' : 'danger'} size="sm">
          {r.status_code}
        </Badge>
      ),
    },
    {
      key: 'ip',
      header: t('common.ip'),
      render: (r) => <span className="font-mono text-xs text-[var(--ink-muted)]">{r.ip}</span>,
    },
    {
      key: 'summary',
      header: t('dash.colSummary'),
      render: (r) => (
        <span className="block max-w-[220px] truncate text-xs text-[var(--ink-secondary)]">
          {r.summary || '—'}
        </span>
      ),
    },
  ];

  const renderRankList = (
    items: TrafficRankItemDTO[] | undefined,
    loading: boolean,
    emptyLabel: string,
  ) => {
    if (loading) {
      return (
        <div className="space-y-2.5 py-1">
          {Array.from({ length: 5 }).map((_, idx) => (
            <div key={idx} className="h-9 animate-pulse rounded-lg bg-[var(--surface-subtle)]" />
          ))}
        </div>
      );
    }
    if (!items || items.length === 0) {
      return (
        <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-[var(--border-default)] bg-[var(--surface-subtle)]/25 py-10 text-center text-xs text-[var(--ink-muted)]">
          {emptyLabel}
        </div>
      );
    }
    const maxVal = Math.max(...items.map((i) => i.total), 1);
    return (
      <div className="max-h-[360px] space-y-2 overflow-y-auto pr-1">
        {items.map((item, idx) => {
          const pct = Math.max(3, Math.round((item.total / maxVal) * 100));
          const showDelta =
            typeof item.change_rate === 'number' &&
            Number.isFinite(item.change_rate) &&
            Math.abs(item.change_rate) >= 0.05;
          const positive = item.change_rate > 0;
          return (
            <div
              key={`${item.id}-${idx}`}
              title={t('dash.rankTooltip', {
                total: formatBytes(item.total),
                prev: formatBytes(item.previous_total),
                up: formatBytes(item.upload),
                down: formatBytes(item.download),
              })}
              className="rounded-xl border border-[var(--border-default)] px-3 py-2.5 transition-colors hover:border-[var(--accent-primary)]/35"
            >
              <div className="flex items-center justify-between gap-2 text-xs">
                <div className="flex min-w-0 items-center gap-2">
                  <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-md bg-[var(--surface-subtle)] font-mono text-[11px] font-semibold tabular-nums text-[var(--ink-secondary)]">
                    {idx + 1}
                  </span>
                  <span className="truncate font-medium text-[var(--ink-primary)]">
                    {item.name}
                  </span>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <span className="font-mono font-semibold tabular-nums text-[var(--ink-primary)]">
                    {formatBytes(item.total)}
                  </span>
                  {showDelta ? (
                    <span
                      className={cn(
                        'inline-flex items-center gap-0.5 text-[11px] font-medium tabular-nums',
                        positive
                          ? 'text-emerald-600 dark:text-emerald-400'
                          : 'text-rose-600 dark:text-rose-400',
                      )}
                    >
                      {positive ? (
                        <ArrowUpRight className="h-3 w-3" />
                      ) : (
                        <ArrowDownRight className="h-3 w-3" />
                      )}
                      {Math.abs(item.change_rate).toFixed(1)}%
                    </span>
                  ) : null}
                </div>
              </div>
              <div className="mt-2 h-1 w-full overflow-hidden rounded-full bg-[var(--surface-subtle)]">
                <div
                  className="h-full rounded-full bg-[var(--accent-primary)]/80 transition-all"
                  style={{ width: `${pct}%` }}
                />
              </div>
            </div>
          );
        })}
      </div>
    );
  };

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('dash.title')}
        description={t('dash.desc')}
        actions={
          <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-1">
            <Button
              variant="ghost"
              size="sm"
              onClick={() => setAuditOpen(true)}
              leftIcon={<FileSearch className="h-3.5 w-3.5" />}
            >
              {t('dash.auditLogs')}
            </Button>
            <Button
              variant="ghost"
              size="sm"
              loading={rollupMut.isPending}
              onClick={() => rollupMut.mutate()}
              leftIcon={<TrendingUp className="h-3.5 w-3.5" />}
            >
              {t('dash.statRollup')}
            </Button>
            <Button
              variant="ghost"
              size="sm"
              loading={clearCacheMut.isPending}
              onClick={() => clearCacheMut.mutate()}
              leftIcon={<Trash2 className="h-3.5 w-3.5" />}
            >
              {t('dash.clearCache')}
            </Button>
            <div className="mx-0.5 hidden h-4 w-px bg-[var(--border-default)] sm:block" />
            <Button
              variant="secondary"
              size="sm"
              onClick={() => {
                void queryClient.invalidateQueries({ queryKey: ['console'] });
              }}
              leftIcon={<RefreshCw className="h-3.5 w-3.5" />}
            >
              {t('dash.refresh')}
            </Button>
          </div>
        }
      />

      {/* Collapsible Admin Onboarding & Readiness Checklist (auto-hides when all 5 items are ready) */}
      {showOnboardingCard ? (
        <Card className="border-[var(--accent-primary)]/25 bg-gradient-to-br from-[var(--accent-soft)]/35 via-[var(--surface-card)] to-[var(--surface-card)]">
          <CardHeader className="flex-col gap-3 pb-3 sm:flex-row sm:items-center">
            <div className="flex items-start gap-3">
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-[var(--accent-soft)] text-[var(--accent-primary)]">
                <Rocket className="h-4.5 w-4.5" />
              </div>
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <CardTitle>{t('dash.onboardTitle')}</CardTitle>
                  <Badge variant="primary" size="sm">
                    {t('dash.onboardProgress', {
                      done: onboardingReadyCount,
                      total: onboardingChecks.length,
                    })}
                  </Badge>
                </div>
                <CardDescription className="mt-0.5">{t('dash.onboardDesc')}</CardDescription>
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              <Button
                size="sm"
                variant="ghost"
                onClick={() => setOnboardingCollapsed((prev) => !prev)}
                leftIcon={
                  onboardingCollapsed ? (
                    <ChevronDown className="h-3.5 w-3.5" />
                  ) : (
                    <ChevronUp className="h-3.5 w-3.5" />
                  )
                }
              >
                {onboardingCollapsed ? t('dash.onboardExpand') : t('dash.onboardCollapse')}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                onClick={dismissOnboarding}
                leftIcon={<X className="h-3.5 w-3.5" />}
                className="text-[var(--ink-muted)]"
              >
                {t('dash.onboardDismiss')}
              </Button>
            </div>
          </CardHeader>

          <CardContent className="space-y-3 pt-0">
            <div className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--surface-subtle)]">
              <div
                className="h-full rounded-full bg-[var(--accent-primary)] transition-all duration-300"
                style={{
                  width: `${Math.round((onboardingReadyCount / onboardingChecks.length) * 100)}%`,
                }}
              />
            </div>

            {!onboardingCollapsed ? (
              <div className="grid grid-cols-1 gap-2.5 md:grid-cols-2 xl:grid-cols-5">
                {onboardingChecks.map((step, idx) => (
                  <div
                    key={step.key}
                    className={cn(
                      'flex flex-col justify-between gap-3 rounded-xl border p-3.5 transition-colors',
                      step.ready
                        ? 'border-emerald-500/25 bg-emerald-500/[0.03]'
                        : 'border-[var(--border-default)] bg-[var(--surface-card)] hover:border-[var(--accent-primary)]/40',
                    )}
                  >
                    <div className="space-y-1.5">
                      <div className="flex items-center justify-between gap-2">
                        <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--ink-primary)]">
                          {step.ready ? (
                            <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-500" />
                          ) : (
                            <Circle className="h-4 w-4 shrink-0 text-[var(--ink-muted)]/60" />
                          )}
                          <span>
                            {idx + 1}. {step.title}
                          </span>
                        </span>
                        <Badge variant={step.ready ? 'success' : 'warning'} size="sm">
                          {step.ready ? t('dash.onboardDone') : t('dash.onboardTodo')}
                        </Badge>
                      </div>
                      <p className="text-[11px] leading-relaxed text-[var(--ink-muted)]">
                        {step.desc}
                      </p>
                    </div>
                    <Button
                      size="sm"
                      variant={step.ready ? 'ghost' : 'outline'}
                      onClick={() => navigate(step.path)}
                      rightIcon={<ArrowRight className="h-3 w-3" />}
                      className="h-7 w-full justify-between px-2.5 text-xs"
                    >
                      {step.cta}
                    </Button>
                  </div>
                ))}
              </div>
            ) : null}
          </CardContent>
        </Card>
      ) : null}

      {/* 8 Hairline KPI Tiles */}
      <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2 xl:grid-cols-4">
        <MetricTile
          title={t('dash.todayIncome')}
          value={formatCents(ov?.today_income, currency)}
          trend={ov?.day_income_growth}
          subtitle={t('dash.yesterdaySub', { val: formatCents(ov?.yesterday_income, currency) })}
          icon={<Wallet className="h-4 w-4" />}
        />
        <MetricTile
          title={t('dash.monthIncome')}
          value={formatCents(ov?.month_income, currency)}
          trend={ov?.month_income_growth}
          subtitle={t('dash.lastMonthSub', { val: formatCents(ov?.last_month_income, currency) })}
          icon={<TrendingUp className="h-4 w-4" />}
        />
        <MetricTile
          title={t('dash.pendingTickets')}
          value={ov?.pending_tickets ?? 0}
          highlight={(ov?.pending_tickets ?? 0) > 0}
          subtitle={t('dash.openSupportQueue')}
          icon={<MessageSquare className="h-4 w-4" />}
          onClick={() => navigate(`${basePath}/tickets`)}
        />
        <MetricTile
          title={t('dash.pendingCommission')}
          value={formatCents(ov?.pending_commission, currency)}
          highlight={(ov?.pending_commission ?? 0) > 0}
          subtitle={t('dash.reviewCommissions')}
          icon={<Coins className="h-4 w-4" />}
          onClick={() => navigate(`${basePath}/orders?commission_status=0&status=3`)}
        />
        <MetricTile
          title={t('dash.monthNewUsers')}
          value={ov?.month_new_users ?? 0}
          trend={ov?.user_growth}
          subtitle={t('dash.lastMonthUsersSub', { val: ov?.last_month_new_users ?? 0 })}
          icon={<UserPlus className="h-4 w-4" />}
        />
        <MetricTile
          title={t('dash.totalActiveUsers')}
          value={ov?.total_users ?? 0}
          subtitle={t('dash.activeUsersSub', { val: ov?.active_users ?? 0 })}
          icon={<Users className="h-4 w-4" />}
          onClick={() => navigate(`${basePath}/users`)}
        />
        <MetricTile
          title={t('dash.monthUpload')}
          value={formatBytes(ov?.month_upload)}
          subtitle={t('dash.todaySub', { val: formatBytes(ov?.today_upload) })}
          icon={<Upload className="h-4 w-4" />}
        />
        <MetricTile
          title={t('dash.monthDownload')}
          value={formatBytes(ov?.month_download)}
          subtitle={t('dash.todaySub', { val: formatBytes(ov?.today_download) })}
          icon={<Download className="h-4 w-4" />}
        />
      </div>

      {/* Revenue & Orders Chart */}
      <Card>
        <CardHeader className="flex-col sm:flex-row sm:items-center">
          <div>
            <CardTitle>{t('dash.revenueTitle')}</CardTitle>
            <CardDescription>{t('dash.revenueDesc')}</CardDescription>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Select
              value={orderRange}
              onChange={(e) => setOrderRange(e.target.value as RangePreset)}
              options={[
                { value: '7d', label: t('dash.range7d') },
                { value: '30d', label: t('dash.range30d') },
                { value: '90d', label: t('dash.range90d') },
                { value: '180d', label: t('dash.range180d') },
                { value: '365d', label: t('dash.range365d') },
                { value: 'custom', label: t('dash.rangeCustom') },
              ]}
              className="h-9 text-xs"
            />
            {orderRange === 'custom' ? (
              <div className="flex items-center gap-1.5">
                <Input
                  type="date"
                  value={customStart}
                  onChange={(e) => setCustomStart(e.target.value)}
                  className="h-9 text-xs"
                />
                <span className="text-xs text-[var(--ink-muted)]">–</span>
                <Input
                  type="date"
                  value={customEnd}
                  onChange={(e) => setCustomEnd(e.target.value)}
                  className="h-9 text-xs"
                />
              </div>
            ) : null}
            <Tabs
              value={chartMode}
              onChange={setChartMode}
              items={[
                { key: 'amount', label: t('dash.modeAmount') },
                { key: 'count', label: t('dash.modeCount') },
              ]}
            />
          </div>
        </CardHeader>
        <CardContent className="space-y-4">
          {/* Summary Strip */}
          <div className="grid grid-cols-2 gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-3.5 sm:grid-cols-3 lg:grid-cols-6">
            <div>
              <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.totalIncome')}</div>
              <div className="mt-0.5 text-sm font-semibold tabular-nums text-[var(--ink-primary)]">
                {formatCents(summary?.paid_total, currency)}
              </div>
            </div>
            <div>
              <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.paidOrders')}</div>
              <div className="mt-0.5 text-sm font-semibold tabular-nums text-[var(--ink-primary)]">
                {summary?.paid_count ?? 0}
              </div>
            </div>
            <div>
              <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.avgOrder')}</div>
              <div className="mt-0.5 text-sm font-semibold tabular-nums text-[var(--ink-primary)]">
                {formatCents(summary?.avg_paid_amount, currency)}
              </div>
            </div>
            <div>
              <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.totalCommission')}</div>
              <div className="mt-0.5 text-sm font-semibold tabular-nums text-[var(--ink-primary)]">
                {formatCents(summary?.commission_total, currency)}
              </div>
            </div>
            <div>
              <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.commissionTxns')}</div>
              <div className="mt-0.5 text-sm font-semibold tabular-nums text-[var(--ink-primary)]">
                {summary?.commission_count ?? 0}
              </div>
            </div>
            <div>
              <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.commissionRate')}</div>
              <div className="mt-0.5 text-sm font-semibold tabular-nums text-[var(--ink-primary)]">
                {(summary?.commission_rate ?? 0).toFixed(2)}%
              </div>
            </div>
          </div>

          {orderMetricsQuery.isLoading ? (
            <div className="h-44 animate-pulse rounded-xl bg-[var(--surface-subtle)]/60" />
          ) : !hasOrderChartData ? (
            <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-[var(--border-default)] bg-[var(--surface-subtle)]/25 px-6 py-10 text-center">
              <BarChart3 className="h-5 w-5 text-[var(--ink-muted)] opacity-60" />
              <p className="mt-2 text-xs font-medium text-[var(--ink-secondary)]">
                {t('dash.chartEmptyTitle')}
              </p>
              <p className="mt-1 text-[11px] text-[var(--ink-muted)]">
                {t('dash.chartEmptyDesc')}
              </p>
            </div>
          ) : (
            <div className="h-[290px] w-full">
              <ResponsiveContainer width="100%" height="100%">
                {chartMode === 'amount' ? (
                  <AreaChart data={orderSeries} margin={{ top: 8, right: 12, left: 0, bottom: 0 }}>
                    <defs>
                      <linearGradient id="incomeGrad" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="5%" stopColor="#4f46e5" stopOpacity={0.22} />
                        <stop offset="95%" stopColor="#4f46e5" stopOpacity={0.01} />
                      </linearGradient>
                      <linearGradient id="commGrad" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="5%" stopColor="#f59e0b" stopOpacity={0.2} />
                        <stop offset="95%" stopColor="#f59e0b" stopOpacity={0.01} />
                      </linearGradient>
                    </defs>
                    <CartesianGrid
                      vertical={false}
                      strokeDasharray="3 3"
                      stroke="var(--border-default)"
                    />
                    <XAxis dataKey="date" tick={{ fontSize: 11 }} stroke="var(--ink-muted)" />
                    <YAxis tick={{ fontSize: 11 }} stroke="var(--ink-muted)" />
                    <Tooltip
                      contentStyle={{
                        backgroundColor: 'var(--surface-card)',
                        borderColor: 'var(--border-default)',
                        borderRadius: '10px',
                        fontSize: '12px',
                      }}
                      formatter={(val: unknown, name: unknown) => [
                        `${currency}${Number(val ?? 0).toFixed(2)}`,
                        name === 'paid_major' ? t('dash.paidIncome') : t('dash.commission'),
                      ]}
                    />
                    <Area
                      type="monotone"
                      dataKey="paid_major"
                      name="paid_major"
                      stroke="#4f46e5"
                      strokeWidth={2}
                      fill="url(#incomeGrad)"
                    />
                    <Area
                      type="monotone"
                      dataKey="commission_major"
                      name="commission_major"
                      stroke="#f59e0b"
                      strokeWidth={2}
                      fill="url(#commGrad)"
                    />
                  </AreaChart>
                ) : (
                  <BarChart data={orderSeries} margin={{ top: 8, right: 12, left: 0, bottom: 0 }}>
                    <CartesianGrid
                      vertical={false}
                      strokeDasharray="3 3"
                      stroke="var(--border-default)"
                    />
                    <XAxis dataKey="date" tick={{ fontSize: 11 }} stroke="var(--ink-muted)" />
                    <YAxis tick={{ fontSize: 11 }} stroke="var(--ink-muted)" allowDecimals={false} />
                    <Tooltip
                      contentStyle={{
                        backgroundColor: 'var(--surface-card)',
                        borderColor: 'var(--border-default)',
                        borderRadius: '10px',
                        fontSize: '12px',
                      }}
                    />
                    <Bar
                      dataKey="paid_count"
                      name={t('dash.paidOrders')}
                      fill="#4f46e5"
                      radius={[5, 5, 0, 0]}
                    />
                    <Bar
                      dataKey="commission_count"
                      name={t('dash.commissionOrders')}
                      fill="#f59e0b"
                      radius={[5, 5, 0, 0]}
                    />
                  </BarChart>
                )}
              </ResponsiveContainer>
            </div>
          )}
        </CardContent>
      </Card>

      {/* Node & User Traffic Ranking */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <div>
              <CardTitle>{t('dash.nodeRankTitle')}</CardTitle>
              <CardDescription>{t('dash.nodeRankDesc')}</CardDescription>
            </div>
            <Select
              value={nodeRankRange}
              onChange={(e) => setNodeRankRange(e.target.value as RankRange)}
              options={[
                { value: 'today', label: t('dash.rangeToday') },
                { value: '7d', label: t('dash.range7d') },
                { value: '30d', label: t('dash.range30d') },
              ]}
              className="h-8 text-xs"
            />
          </CardHeader>
          <CardContent>
            {renderRankList(nodeRankQuery.data, nodeRankQuery.isLoading, t('dash.nodeRankEmpty'))}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <div>
              <CardTitle>{t('dash.userRankTitle')}</CardTitle>
              <CardDescription>{t('dash.userRankDesc')}</CardDescription>
            </div>
            <Select
              value={userRankRange}
              onChange={(e) => setUserRankRange(e.target.value as RankRange)}
              options={[
                { value: 'today', label: t('dash.rangeToday') },
                { value: '7d', label: t('dash.range7d') },
                { value: '30d', label: t('dash.range30d') },
              ]}
              className="h-8 text-xs"
            />
          </CardHeader>
          <CardContent>
            {renderRankList(userRankQuery.data, userRankQuery.isLoading, t('dash.userRankEmpty'))}
          </CardContent>
        </Card>
      </div>

      {/* Worker Queue & Runtime Health */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <div>
              <CardTitle className="flex items-center gap-2">
                <Activity className="h-4 w-4 text-[var(--ink-muted)]" />
                {t('dash.workerTitle')}
              </CardTitle>
              <CardDescription>{t('dash.workerDesc')}</CardDescription>
            </div>
            <Badge
              variant={
                queue?.status === 'normal'
                  ? 'success'
                  : queue?.status === 'degraded'
                    ? 'warning'
                    : queue?.status
                      ? 'danger'
                      : 'neutral'
              }
              dot
            >
              {queueStatusLabel}
            </Badge>
          </CardHeader>
          <CardContent className="space-y-3.5">
            <div className="grid grid-cols-3 gap-2.5">
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.queueWait')}</div>
                <div className="mt-1 text-base font-semibold tabular-nums text-[var(--ink-primary)]">
                  {queue?.wait_seconds ?? 0}s
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.recentJobs')}</div>
                <div className="mt-1 text-base font-semibold tabular-nums text-[var(--ink-primary)]">
                  {queue?.recent_jobs ?? 0}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.jobsPerMin')}</div>
                <div className="mt-1 text-base font-semibold tabular-nums text-[var(--ink-primary)]">
                  {queue?.jobs_per_minute ?? 0}
                </div>
              </div>
            </div>

            <div className="space-y-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/30 p-3.5">
              <div className="flex items-center justify-between text-xs">
                <span className="text-[var(--ink-secondary)]">{t('dash.activeWorkers')}</span>
                <span className="font-mono font-semibold tabular-nums">
                  {queue?.active_workers ?? 0} / {queue?.total_workers ?? 0}
                </span>
              </div>
              <div className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--surface-subtle)]">
                <div
                  className="h-full rounded-full bg-[var(--accent-primary)] transition-all"
                  style={{
                    width: `${
                      queue?.total_workers
                        ? Math.min(100, Math.round((queue.active_workers / queue.total_workers) * 100))
                        : 0
                    }%`,
                  }}
                />
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2 pt-1 text-xs text-[var(--ink-muted)]">
                <span>
                  {t('dash.longestQueue')}{' '}
                  <strong className="font-medium text-[var(--ink-primary)]">
                    {queue?.longest_queue || '—'}
                  </strong>{' '}
                  ({queue?.longest_queue_sec ?? 0}s)
                </span>
                <button
                  type="button"
                  onClick={() => setFailedJobsOpen(true)}
                  className={cn(
                    'inline-flex items-center gap-1 font-medium hover:underline cursor-pointer tabular-nums',
                    (queue?.failed_jobs_7d ?? 0) > 0
                      ? 'text-rose-600 dark:text-rose-400'
                      : 'text-[var(--ink-secondary)]',
                  )}
                >
                  <AlertCircle className="h-3.5 w-3.5" />
                  {t('dash.failedJobs7d', { count: queue?.failed_jobs_7d ?? 0 })}
                </button>
              </div>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <div>
              <CardTitle className="flex items-center gap-2">
                <ShieldCheck className="h-4 w-4 text-[var(--ink-muted)]" />
                {t('dash.runtimeTitle')}
              </CardTitle>
              <CardDescription>{t('dash.runtimeDesc')}</CardDescription>
            </div>
            <Badge variant={sys?.scheduler_healthy ? 'success' : 'warning'} dot>
              {sys?.scheduler_healthy ? t('dash.schedulerHealthy') : t('dash.schedulerCheck')}
            </Badge>
          </CardHeader>
          <CardContent className="grid grid-cols-2 gap-2.5 sm:grid-cols-3">
            <div className="rounded-xl border border-[var(--border-default)] p-3">
              <div className="flex items-center gap-1.5 text-[11px] text-[var(--ink-muted)]">
                <Cpu className="h-3.5 w-3.5" /> {t('dash.uptime')}
              </div>
              <div className="mt-1 text-sm font-semibold tabular-nums text-[var(--ink-primary)]">
                {formatUptime(sys?.uptime_sec)}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--border-default)] p-3">
              <div className="flex items-center gap-1.5 text-[11px] text-[var(--ink-muted)]">
                <Database className="h-3.5 w-3.5" /> {t('dash.database')}
              </div>
              <div className="mt-1 text-sm font-semibold uppercase text-[var(--ink-primary)]">
                {sys?.db_driver || '—'}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--border-default)] p-3">
              <div className="flex items-center gap-1.5 text-[11px] text-[var(--ink-muted)]">
                <Activity className="h-3.5 w-3.5" /> {t('dash.cache')}
              </div>
              <div className="mt-1 text-sm font-semibold text-[var(--ink-primary)]">
                {sys?.cache_driver
                  ? sys.cache_driver.toLowerCase() === 'memory'
                    ? t('dash.cacheMemory')
                    : sys.cache_driver.toUpperCase()
                  : '—'}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--border-default)] p-3">
              <div className="flex items-center gap-1.5 text-[11px] text-[var(--ink-muted)]">
                <Server className="h-3.5 w-3.5" /> {t('dash.wsStreams')}
              </div>
              <div className="mt-1 text-sm font-semibold tabular-nums text-[var(--ink-primary)]">
                {sys?.ws_connections ?? 0}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--border-default)] p-3">
              <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.lastCron')}</div>
              <div className="mt-1 text-sm font-semibold text-[var(--ink-primary)]">
                {formatRelativeTime(sys?.last_cron_at, dateLocale)}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--border-default)] p-3">
              <div className="text-[11px] text-[var(--ink-muted)]">{t('dash.runtime')}</div>
              <div className="mt-1 text-sm font-semibold text-[var(--ink-primary)]">
                {sys?.go_version || t('dash.nativeRuntime')}
              </div>
            </div>
          </CardContent>
        </Card>
      </div>

      {/* Failed Jobs Modal */}
      <Modal
        open={failedJobsOpen}
        onClose={() => setFailedJobsOpen(false)}
        title={t('dash.failedJobsTitle')}
        description={t('dash.failedJobsDesc')}
        size="xl"
      >
        <DataTable
          data={failedJobsQuery.data?.items ?? []}
          columns={failedJobColumns}
          rowKey={(r) => String(r.id)}
          loading={failedJobsQuery.isLoading}
          emptyTitle={t('dash.failedJobsEmpty')}
          pagination={
            failedJobsQuery.data
              ? {
                  page: failedJobsPage,
                  perPage: failedJobsQuery.data.meta.per_page,
                  total: failedJobsQuery.data.meta.total,
                  onPageChange: setFailedJobsPage,
                }
              : undefined
          }
        />
      </Modal>

      {/* Individual Failed Job Detail Modal */}
      <Modal
        open={Boolean(selectedJob)}
        onClose={() => setSelectedJob(null)}
        title={
          selectedJob
            ? t('dash.jobDetailTitle', { id: String(selectedJob.id) })
            : t('dash.jobDetailFallback')
        }
        size="lg"
      >
        {selectedJob ? (
          <div className="space-y-4">
            <div className="grid grid-cols-2 gap-3 text-xs">
              <div className="rounded-lg bg-[var(--surface-subtle)] p-2.5">
                <div className="text-[var(--ink-muted)]">{t('dash.queueConn')}</div>
                <div className="mt-0.5 font-mono font-semibold">
                  {selectedJob.queue} ({selectedJob.connection})
                </div>
              </div>
              <div className="rounded-lg bg-[var(--surface-subtle)] p-2.5">
                <div className="text-[var(--ink-muted)]">{t('dash.failedAt')}</div>
                <div className="mt-0.5 font-semibold tabular-nums">
                  {formatDateTime(selectedJob.failed_at, dateLocale)}
                </div>
              </div>
            </div>
            <div>
              <div className="mb-1 text-xs font-semibold text-[var(--ink-primary)]">
                {t('dash.jobName')}
              </div>
              <div className="rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)] p-2.5 font-mono text-xs">
                {selectedJob.job_name}
              </div>
            </div>
            <div>
              <div className="mb-1 text-xs font-semibold text-rose-600 dark:text-rose-400">
                {t('dash.exceptionTrace')}
              </div>
              <pre className="max-h-52 overflow-auto rounded-xl border border-rose-500/25 bg-rose-500/5 p-3 font-mono text-xs text-rose-600 dark:text-rose-300">
                {selectedJob.exception}
              </pre>
            </div>
            <div>
              <div className="mb-1 text-xs font-semibold text-[var(--ink-primary)]">
                {t('dash.payload')}
              </div>
              <pre className="max-h-52 overflow-auto rounded-xl border border-[var(--border-default)] bg-slate-950 p-3 font-mono text-xs text-slate-200">
                {typeof selectedJob.payload === 'string'
                  ? selectedJob.payload
                  : JSON.stringify(selectedJob.payload, null, 2)}
              </pre>
            </div>
          </div>
        ) : null}
      </Modal>

      {/* Audit Log Modal */}
      <Modal
        open={auditOpen}
        onClose={() => setAuditOpen(false)}
        title={t('dash.auditTitle')}
        description={t('dash.auditDesc')}
        size="xl"
      >
        <DataTable
          data={auditLogsQuery.data?.items ?? []}
          columns={auditColumns}
          rowKey={(r) => r.id}
          loading={auditLogsQuery.isLoading}
          searchable
          searchValue={auditQuery}
          onSearchChange={(q) => {
            setAuditQuery(q);
            setAuditPage(1);
          }}
          searchPlaceholder={t('dash.auditSearch')}
          emptyTitle={t('dash.auditEmpty')}
          pagination={
            auditLogsQuery.data
              ? {
                  page: auditPage,
                  perPage: auditLogsQuery.data.meta.per_page,
                  total: auditLogsQuery.data.meta.total,
                  onPageChange: setAuditPage,
                }
              : undefined
          }
        />
      </Modal>
    </div>
  );
}
