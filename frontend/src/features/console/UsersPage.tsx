import { useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Activity,
  Ban,
  BarChart2,
  Copy,
  Download,
  Edit3,
  ExternalLink,
  Eye,
  Filter,
  History,
  KeyRound,
  LogIn,
  Mail,
  MoreHorizontal,
  Plus,
  Receipt,
  RotateCcw,
  Trash2,
  UserPlus,
  Users as UsersIcon,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  assignOrder,
  batchBanUsers,
  broadcastUsersMail,
  deleteConsoleUser,
  exportUsersCsv,
  generateConsoleUsers,
  getConsolePlans,
  getConsoleUsers,
  getTrafficResetLogs,
  getTrafficResetStats,
  getUserResetHistory,
  getUserTrafficStats,
  impersonateUser,
  resetUserTraffic,
  rotateUserSecret,
  updateConsoleUser,
} from '@/api/console';
import { runtime } from '@/lib/runtime';
import {
  Badge,
  Button,
  ConfirmDialog,
  DEFAULT_PAGE_SIZE_OPTIONS,
  DataTable,
  Drawer,
  Input,
  Modal,
  Select,
  Spinner,
  Switch,
  Tabs,
  Textarea,
  copyToClipboard,
  daysUntil,
  formatBytes,
  formatCents,
  formatDateTime,
  formatRelativeTime,
  usePersistedPageSize,
  type DataTableColumn,
} from '@/components/ui';
import {
  ALL_PERIOD_KEYS,
  type FilterOperator,
  type FilterRule,
  type PeriodKey,
} from '@/types/common';
import type { ConsoleUserDTO, TrafficResetLogDTO, UserTrafficStatDTO } from '@/types/console';
import {
  ConsolePageHeader,
  centsToMajorInput,
  downloadTextFile,
  fromLocalDateTimeInput,
  majorInputToCents,
  showErrorToast,
  toLocalDateTimeInput,
  useCurrencySymbol,
} from './shared';
import { useOpsT, type OpsTranslationKey } from './consoleI18nOps';

const FILTER_FIELD_KEYS: Array<{ value: string; key: OpsTranslationKey }> = [
  { value: 'email', key: 'users.field.email' },
  { value: 'id', key: 'users.field.id' },
  { value: 'plan_id', key: 'users.field.plan_id' },
  { value: 'group_id', key: 'users.field.group_id' },
  { value: 'transfer_enable', key: 'users.field.transfer_enable' },
  { value: 'total_used', key: 'users.field.total_used' },
  { value: 'online_count', key: 'users.field.online_count' },
  { value: 'expired_at', key: 'users.field.expired_at' },
  { value: 'uuid', key: 'users.field.uuid' },
  { value: 'token', key: 'users.field.token' },
  { value: 'banned', key: 'users.field.banned' },
  { value: 'remarks', key: 'users.field.remarks' },
  { value: 'inviter_email', key: 'users.field.inviter_email' },
  { value: 'invite_user_id', key: 'users.field.invite_user_id' },
  { value: 'is_admin', key: 'users.field.is_admin' },
  { value: 'is_staff', key: 'users.field.is_staff' },
];

const FILTER_OP_KEYS: Array<{ value: FilterOperator; key: OpsTranslationKey }> = [
  { value: 'contains', key: 'users.op.contains' },
  { value: 'eq', key: 'users.op.eq' },
  { value: 'neq', key: 'users.op.neq' },
  { value: 'gt', key: 'users.op.gt' },
  { value: 'gte', key: 'users.op.gte' },
  { value: 'lt', key: 'users.op.lt' },
  { value: 'lte', key: 'users.op.lte' },
  { value: 'null', key: 'users.op.null' },
  { value: 'notnull', key: 'users.op.notnull' },
];

function resolveHandoffUrl(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  if (!trimmed) return trimmed;
  if (/^https?:\/\//i.test(trimmed)) {
    return trimmed;
  }
  if (typeof window !== 'undefined' && window.location?.origin) {
    try {
      return new URL(trimmed, window.location.origin).toString();
    } catch {
      return trimmed;
    }
  }
  return trimmed;
}

export interface UsersPageProps {
  defaultTab?: 'users' | 'resets';
}

export function UsersPage({ defaultTab = 'users' }: UsersPageProps) {
  const { t, isZh, dateLocale, periodLabel } = useOpsT();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const currency = useCurrencySymbol();
  const basePath = runtime.consolePrefix.replace(/\/+$/, '');
  const [searchParams] = useSearchParams();

  const [tab, setTab] = useState<'users' | 'resets'>(defaultTab);
  useEffect(() => {
    setTab(defaultTab);
  }, [defaultTab]);

  // Users query state
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = usePersistedPageSize('console.pageSize.users', 20);
  const [search, setSearch] = useState(searchParams.get('email') ?? '');
  const [sortKey, setSortKey] = useState('id');
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('desc');
  const [filters, setFilters] = useState<FilterRule[]>([]);
  const [filterDrawerOpen, setFilterDrawerOpen] = useState(false);
  const [selectedKeys, setSelectedKeys] = useState<Array<string | number>>([]);
  const [actionMenu, setActionMenu] = useState<{
    user: ConsoleUserDTO;
    top?: number;
    bottom?: number;
    right: number;
  } | null>(null);

  // Edit User Drawer state
  const [editingUser, setEditingUser] = useState<ConsoleUserDTO | null>(null);
  const [uEmail, setUEmail] = useState('');
  const [uPassword, setUPassword] = useState('');
  const [uInviter, setUInviter] = useState('');
  const [uBalance, setUBalance] = useState('');
  const [uCommBal, setUCommBal] = useState('');
  const [uUpGb, setUUpGb] = useState('');
  const [uDownGb, setUDownGb] = useState('');
  const [uTotalGb, setUTotalGb] = useState('');
  const [uExpiredAt, setUExpiredAt] = useState('');
  const [uPlanId, setUPlanId] = useState('');
  const [uBanned, setUBanned] = useState(false);
  const [uCommType, setUCommType] = useState('0');
  const [uCommRate, setUCommRate] = useState('');
  const [uDiscount, setUDiscount] = useState('');
  const [uSpeed, setUSpeed] = useState('');
  const [uDevice, setUDevice] = useState('');
  const [uAdmin, setUAdmin] = useState(false);
  const [uStaff, setUStaff] = useState(false);
  const [uRemarks, setURemarks] = useState('');

  // Row Modals
  const [detailUser, setDetailUser] = useState<ConsoleUserDTO | null>(null);
  const [trafficUser, setTrafficUser] = useState<ConsoleUserDTO | null>(null);
  const [trafficPage, setTrafficPage] = useState(1);
  const [resetUser, setResetUser] = useState<ConsoleUserDTO | null>(null);
  const [resetModalTab, setResetModalTab] = useState<'action' | 'history'>('action');
  const [resetReason, setResetReason] = useState('');
  const [rotateTarget, setRotateTarget] = useState<ConsoleUserDTO | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<ConsoleUserDTO | null>(null);
  const [impersonateData, setImpersonateData] = useState<{ email: string; url: string } | null>(
    null,
  );

  // Assign Order Modal
  const [assignUser, setAssignUser] = useState<ConsoleUserDTO | null>(null);
  const [assignPlanId, setAssignPlanId] = useState('');
  const [assignPeriod, setAssignPeriod] = useState<PeriodKey>('monthly');
  const [assignAmount, setAssignAmount] = useState('');

  // Batch Modals
  const [genOpen, setGenOpen] = useState(false);
  const [genPrefix, setGenPrefix] = useState('');
  const [genDomain, setGenDomain] = useState('example.com');
  const [genPassword, setGenPassword] = useState('');
  const [genPlanId, setGenPlanId] = useState('');
  const [genExpired, setGenExpired] = useState('');
  const [genCount, setGenCount] = useState('5');
  const [generatedUsers, setGeneratedUsers] = useState<
    Array<{ email: string; password: string }> | null
  >(null);

  const [broadcastOpen, setBroadcastOpen] = useState(false);
  const [broadcastSubject, setBroadcastSubject] = useState('');
  const [broadcastContent, setBroadcastContent] = useState('');
  const [batchBanOpen, setBatchBanOpen] = useState(false);
  const [resetStatsOpen, setResetStatsOpen] = useState(false);
  const [resetStatsDays, setResetStatsDays] = useState(30);

  // Traffic Reset Logs Tab state
  const [resetLogsPage, setResetLogsPage] = useState(1);
  const [resetLogsPageSize, setResetLogsPageSize] = usePersistedPageSize(
    'console.pageSize.resetLogs',
    20,
  );
  const [resetLogsQueryText, setResetLogsQueryText] = useState('');
  const [resetLogsType, setResetLogsType] = useState('');
  const [resetLogsSource, setResetLogsSource] = useState('');
  const [resetLogsStart, setResetLogsStart] = useState('');
  const [resetLogsEnd, setResetLogsEnd] = useState('');

  useEffect(() => {
    if (!actionMenu) return;
    const handlePointerDown = (e: MouseEvent) => {
      const target = e.target as HTMLElement | null;
      if (target?.closest('[data-row-action-menu], [data-row-action-trigger]')) {
        return;
      }
      setActionMenu(null);
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setActionMenu(null);
    };
    const handleDismiss = () => setActionMenu(null);
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    window.addEventListener('scroll', handleDismiss, true);
    window.addEventListener('resize', handleDismiss);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
      window.removeEventListener('scroll', handleDismiss, true);
      window.removeEventListener('resize', handleDismiss);
    };
  }, [actionMenu]);

  useEffect(() => {
    setActionMenu(null);
  }, [tab, page, pageSize]);

  const toggleRowActionMenu = (user: ConsoleUserDTO, trigger: HTMLButtonElement) => {
    setActionMenu((prev) => {
      if (prev?.user.id === user.id) return null;
      const rect = trigger.getBoundingClientRect();
      const estimatedMenuHeight = 290;
      const openUp =
        window.innerHeight - rect.bottom < estimatedMenuHeight && rect.top > estimatedMenuHeight;
      const right = Math.max(8, window.innerWidth - rect.right);
      if (openUp) {
        return {
          user,
          bottom: Math.max(8, window.innerHeight - rect.top + 4),
          right,
        };
      }
      return {
        user,
        top: rect.bottom + 4,
        right,
      };
    });
  };

  const filterFieldOptions = useMemo(
    () => FILTER_FIELD_KEYS.map((f) => ({ value: f.value, label: t(f.key) })),
    [t],
  );
  const filterOpOptions = useMemo(
    () => FILTER_OP_KEYS.map((o) => ({ value: o.value, label: t(o.key) })),
    [t],
  );
  const fieldLabelMap = useMemo(
    () => new Map(filterFieldOptions.map((f) => [f.value, f.label])),
    [filterFieldOptions],
  );
  const opLabelMap = useMemo(
    () => new Map(filterOpOptions.map((o) => [o.value, o.label])),
    [filterOpOptions],
  );

  const resetSourceLabel = (src: string) => {
    if (src === 'manual') return t('users.sourceManual');
    if (src === 'cron') return t('users.sourceCron');
    if (src === 'auto') return t('users.sourceAuto');
    if (src === 'api') return t('users.sourceApi');
    if (src === 'user_access') return t('users.sourceUserAccess');
    if (src === 'order') return t('users.sourceOrder');
    if (src === 'gift_card') return t('users.sourceGiftCard');
    return src;
  };

  const resetTypeLabel = (rt: string) => {
    if (rt === 'monthly') return t('users.resetTypeMonthly');
    if (rt === 'first_day_month') return t('users.resetTypeFirstMonth');
    if (rt === 'yearly') return t('users.resetTypeYearly');
    if (rt === 'first_day_year') return t('users.resetTypeFirstYear');
    if (rt === 'manual') return t('users.resetTypeManual');
    if (rt === 'purchase') return t('users.resetTypePurchase');
    return rt;
  };

  const plansQuery = useQuery({ queryKey: ['console', 'plans'], queryFn: getConsolePlans });

  const usersQuery = useQuery({
    queryKey: ['console', 'users', page, pageSize, search, sortKey, sortDir, filters],
    queryFn: () =>
      getConsoleUsers({
        page,
        per_page: pageSize,
        q: search.trim() || undefined,
        sort: `${sortKey}:${sortDir}`,
        filter: filters.length > 0 ? filters : undefined,
      }),
    placeholderData: keepPreviousData,
    enabled: tab === 'users',
  });

  const trafficLogsQuery = useQuery({
    queryKey: ['console', 'user-traffic', trafficUser?.id, trafficPage],
    queryFn: () =>
      getUserTrafficStats({ user_id: trafficUser!.id, page: trafficPage, per_page: 15 }),
    enabled: Boolean(trafficUser),
  });

  const userResetHistoryQuery = useQuery({
    queryKey: ['console', 'user-reset-history', resetUser?.id],
    queryFn: () => getUserResetHistory(resetUser!.id),
    enabled: Boolean(resetUser),
  });

  const resetStatsQuery = useQuery({
    queryKey: ['console', 'reset-stats', resetStatsDays],
    queryFn: () => getTrafficResetStats(resetStatsDays),
    enabled: resetStatsOpen,
  });

  const resetLogsQuery = useQuery({
    queryKey: [
      'console',
      'traffic-reset-logs',
      resetLogsPage,
      resetLogsPageSize,
      resetLogsQueryText,
      resetLogsType,
      resetLogsSource,
      resetLogsStart,
      resetLogsEnd,
    ],
    queryFn: () =>
      getTrafficResetLogs({
        page: resetLogsPage,
        per_page: resetLogsPageSize,
        q: resetLogsQueryText.trim() || undefined,
        reset_type: resetLogsType || undefined,
        trigger_source: resetLogsSource || undefined,
        start_date: resetLogsStart || undefined,
        end_date: resetLogsEnd || undefined,
      }),
    placeholderData: keepPreviousData,
    enabled: tab === 'resets',
  });

  const invalidateUsers = () => {
    void queryClient.invalidateQueries({ queryKey: ['console', 'users'] });
  };

  const updateUserMut = useMutation({
    mutationFn: () => {
      if (!editingUser) throw new Error('No user');
      const gbToBytes = (raw: string) => Math.max(0, Math.round(Number(raw) * 1024 * 1024 * 1024));
      return updateConsoleUser(editingUser.id, {
        email: uEmail.trim(),
        password: uPassword.trim() || undefined,
        inviter_email: uInviter.trim() || null,
        balance: majorInputToCents(uBalance) ?? 0,
        commission_balance: majorInputToCents(uCommBal) ?? 0,
        u: uUpGb.trim() !== '' ? gbToBytes(uUpGb) : undefined,
        d: uDownGb.trim() !== '' ? gbToBytes(uDownGb) : undefined,
        transfer_enable: uTotalGb.trim() !== '' ? gbToBytes(uTotalGb) : undefined,
        expired_at: uExpiredAt.trim() ? fromLocalDateTimeInput(uExpiredAt) : null,
        plan_id: uPlanId ? Number(uPlanId) : null,
        banned: uBanned,
        commission_type: Number(uCommType),
        commission_rate: uCommRate.trim() !== '' ? Number(uCommRate) : null,
        discount: uDiscount.trim() !== '' ? Number(uDiscount) : null,
        speed_limit: uSpeed.trim() !== '' ? Number(uSpeed) : null,
        device_limit: uDevice.trim() !== '' ? Number(uDevice) : null,
        is_admin: uAdmin,
        is_staff: uStaff,
        remarks: uRemarks.trim() || null,
      });
    },
    onSuccess: () => {
      toast.success(t('users.updated'));
      setEditingUser(null);
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('users.updateFailed')),
  });

  const quickBanMut = useMutation({
    mutationFn: ({ id, banned }: { id: number; banned: boolean }) =>
      updateConsoleUser(id, { banned }),
    onSuccess: (_res, vars) => {
      toast.success(vars.banned ? t('users.bannedToast') : t('users.unbannedToast'));
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const rotateSecretMut = useMutation({
    mutationFn: rotateUserSecret,
    onSuccess: () => {
      toast.success(t('users.secretRotated'));
      setRotateTarget(null);
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const impersonateMut = useMutation({
    mutationFn: async (u: ConsoleUserDTO) => {
      const res = await impersonateUser(u.id);
      return { email: u.email, url: resolveHandoffUrl(res.url) };
    },
    onSuccess: (res) => setImpersonateData(res),
    onError: (e) => showErrorToast(e, t('users.impersonateFailed')),
  });

  const resetTrafficMut = useMutation({
    mutationFn: () => resetUserTraffic(resetUser!.id, resetReason.trim() || undefined),
    onSuccess: () => {
      toast.success(t('users.trafficReset'));
      setResetReason('');
      invalidateUsers();
      void queryClient.invalidateQueries({
        queryKey: ['console', 'user-reset-history', resetUser?.id],
      });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const deleteUserMut = useMutation({
    mutationFn: deleteConsoleUser,
    onSuccess: () => {
      toast.success(t('users.deleted'));
      setDeleteTarget(null);
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const assignOrderMut = useMutation({
    mutationFn: assignOrder,
    onSuccess: () => {
      toast.success(t('users.orderAssigned'));
      setAssignUser(null);
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const genUsersMut = useMutation({
    mutationFn: generateConsoleUsers,
    onSuccess: (res) => {
      toast.success(t('users.accountsGenerated', { count: res.users.length }));
      setGenOpen(false);
      setGeneratedUsers(res.users);
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const broadcastMut = useMutation({
    mutationFn: broadcastUsersMail,
    onSuccess: (res) => {
      toast.success(t('users.mailQueued', { count: res.queued }));
      setBroadcastOpen(false);
      setBroadcastSubject('');
      setBroadcastContent('');
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const batchBanMut = useMutation({
    mutationFn: () =>
      batchBanUsers({
        ids: selectedKeys.length > 0 ? selectedKeys.map(Number) : undefined,
        filter: selectedKeys.length === 0 ? filters : undefined,
        banned: true,
      }),
    onSuccess: (res) => {
      toast.success(t('users.batchBanned', { count: res.affected }));
      setBatchBanOpen(false);
      setSelectedKeys([]);
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const openEditDrawer = (u: ConsoleUserDTO) => {
    setEditingUser(u);
    setUEmail(u.email);
    setUPassword('');
    setUInviter(u.inviter_email ?? '');
    setUBalance(centsToMajorInput(u.balance));
    setUCommBal(centsToMajorInput(u.commission_balance));
    setUUpGb(((u.u ?? 0) / 1024 ** 3).toFixed(2));
    setUDownGb(((u.d ?? 0) / 1024 ** 3).toFixed(2));
    setUTotalGb(((u.transfer_enable ?? 0) / 1024 ** 3).toFixed(2));
    setUExpiredAt(toLocalDateTimeInput(u.expired_at));
    setUPlanId(u.plan_id ? String(u.plan_id) : '');
    setUBanned(u.banned);
    setUCommType(String(u.commission_type ?? 0));
    setUCommRate(u.commission_rate != null ? String(u.commission_rate) : '');
    setUDiscount(u.discount != null ? String(u.discount) : '');
    setUSpeed(u.speed_limit != null ? String(u.speed_limit) : '');
    setUDevice(u.device_limit != null ? String(u.device_limit) : '');
    setUAdmin(u.is_admin);
    setUStaff(u.is_staff);
    setURemarks(u.remarks ?? '');
  };

  const userColumns: DataTableColumn<ConsoleUserDTO>[] = [
    {
      key: 'id',
      header: t('common.id'),
      sortable: true,
      headerClassName: 'px-3',
      className: 'px-3 whitespace-nowrap',
      render: (u) => <span className="font-mono text-xs font-semibold tabular-nums">#{u.id}</span>,
    },
    {
      key: 'email',
      header: t('users.colAccount'),
      sortable: true,
      headerClassName: 'px-3',
      className: 'px-3',
      render: (u) => (
        <div className="space-y-0.5">
          <div className="flex items-center gap-1.5">
            <span
              className="max-w-[190px] truncate font-medium text-[var(--ink-primary)]"
              title={u.email}
            >
              {u.email}
            </span>
            {u.is_admin ? (
              <Badge variant="danger" size="sm">
                {t('users.roleAdmin')}
              </Badge>
            ) : u.is_staff ? (
              <Badge variant="warning" size="sm">
                {t('users.roleStaff')}
              </Badge>
            ) : null}
          </div>
          {u.remarks ? (
            <div
              className="max-w-[190px] truncate text-[11px] text-[var(--ink-muted)]"
              title={u.remarks}
            >
              {u.remarks}
            </div>
          ) : null}
        </div>
      ),
    },
    {
      key: 'status',
      header: t('users.colStatusOnline'),
      headerClassName: 'px-3',
      className: 'px-3 whitespace-nowrap',
      render: (u) => (
        <div className="space-y-1 text-xs">
          <Badge variant={u.banned ? 'danger' : 'success'} size="sm" dot>
            {u.banned ? t('users.banned') : t('common.active')}
          </Badge>
          <div className="text-[11px] tabular-nums text-[var(--ink-muted)]">
            {t('users.onlineCount', {
              count: u.device_limit ? `${u.online_count} / ${u.device_limit}` : u.online_count,
            })}
          </div>
        </div>
      ),
    },
    {
      key: 'plan_id',
      header: t('users.colPlan'),
      headerClassName: 'px-3',
      className: 'px-3',
      render: (u) => {
        const planText = u.plan_name || (u.plan_id ? `#${u.plan_id}` : t('common.none'));
        return (
          <div className="text-xs">
            <div className="max-w-[130px] truncate font-medium" title={planText}>
              {planText}
            </div>
            {u.group_name ? (
              <div
                className="max-w-[130px] truncate text-[11px] text-[var(--ink-muted)]"
                title={u.group_name}
              >
                {u.group_name}
              </div>
            ) : null}
          </div>
        );
      },
    },
    {
      key: 'traffic',
      header: t('users.colTraffic'),
      headerClassName: 'px-3',
      className: 'px-3',
      render: (u) => {
        const used = (u.u ?? 0) + (u.d ?? 0);
        const total = u.transfer_enable ?? 0;
        const pct = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;
        return (
          <div className="min-w-[120px] space-y-1">
            <div className="flex justify-between font-mono text-[11px] tabular-nums">
              <span>{formatBytes(used, 1)}</span>
              <span className="text-[var(--ink-muted)]">/ {formatBytes(total, 1)}</span>
            </div>
            <div className="h-1 w-full overflow-hidden rounded-full bg-[var(--surface-subtle)]">
              <div
                className={`h-full rounded-full ${
                  pct >= 95 ? 'bg-rose-500' : pct >= 75 ? 'bg-amber-500' : 'bg-emerald-500'
                }`}
                style={{ width: `${pct}%` }}
              />
            </div>
          </div>
        );
      },
    },
    {
      key: 'expired_at',
      header: t('users.colExpires'),
      sortable: true,
      headerClassName: 'px-3',
      className: 'px-3 whitespace-nowrap',
      render: (u) => {
        if (!u.expired_at) {
          return (
            <Badge variant="neutral" size="sm">
              {t('common.permanent')}
            </Badge>
          );
        }
        const left = daysUntil(u.expired_at);
        return (
          <div className="text-xs whitespace-nowrap tabular-nums">
            <div>{formatDateTime(u.expired_at, dateLocale)}</div>
            <div className={left !== null && left < 0 ? 'text-rose-500' : 'text-[var(--ink-muted)]'}>
              {left !== null
                ? left < 0
                  ? t('users.expiredAgo', { days: Math.abs(left) })
                  : t('users.daysLeft', { days: left })
                : ''}
            </div>
          </div>
        );
      },
    },
    {
      key: 'balance',
      header: t('users.colWallet'),
      sortable: true,
      headerClassName: 'px-3',
      className: 'px-3 whitespace-nowrap',
      render: (u) => (
        <div className="font-mono text-xs tabular-nums">
          <div>{formatCents(u.balance, currency)}</div>
          <div className="text-[11px] text-[var(--ink-muted)]">
            {formatCents(u.commission_balance, currency)}
          </div>
        </div>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      headerClassName: 'px-3',
      className: 'px-3 whitespace-nowrap',
      render: (u) => (
        <div className="flex flex-nowrap items-center justify-end gap-0.5 whitespace-nowrap">
          <Button
            size="icon"
            variant="ghost"
            title={t('users.actEdit')}
            aria-label={t('users.actEdit')}
            onClick={() => openEditDrawer(u)}
            className="h-7 w-7 shrink-0"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('users.actDetails')}
            aria-label={t('users.actDetails')}
            onClick={() => setDetailUser(u)}
            className="h-7 w-7 shrink-0"
          >
            <Eye className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('users.actImpersonate')}
            aria-label={t('users.actImpersonate')}
            loading={impersonateMut.isPending && impersonateMut.variables?.id === u.id}
            onClick={() => impersonateMut.mutate(u)}
            className="h-7 w-7 shrink-0"
          >
            <LogIn className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={u.banned ? t('users.actUnban') : t('users.actBan')}
            aria-label={u.banned ? t('users.actUnban') : t('users.actBan')}
            onClick={() => quickBanMut.mutate({ id: u.id, banned: !u.banned })}
            className={`h-7 w-7 shrink-0 ${u.banned ? 'text-emerald-600' : 'text-amber-600'}`}
          >
            <Ban className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            data-row-action-trigger="true"
            title={t('users.actMore')}
            aria-label={t('users.actMore')}
            aria-haspopup="menu"
            aria-expanded={actionMenu?.user.id === u.id}
            onClick={(e) => toggleRowActionMenu(u, e.currentTarget)}
            className="h-7 w-7 shrink-0"
          >
            <MoreHorizontal className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const resetLogColumns: DataTableColumn<TrafficResetLogDTO>[] = [
    {
      key: 'id',
      header: t('users.colLogId'),
      render: (r) => <span className="font-mono text-xs tabular-nums">#{r.id}</span>,
    },
    {
      key: 'user',
      header: t('users.colUser'),
      render: (r) => <span className="text-xs font-medium">{r.user_email || `#${r.user_id}`}</span>,
    },
    {
      key: 'trigger_source',
      header: t('users.colSource'),
      render: (r) => (
        <Badge
          variant={
            r.trigger_source === 'manual'
              ? 'warning'
              : r.trigger_source === 'cron'
                ? 'info'
                : 'primary'
          }
          size="sm"
        >
          {resetSourceLabel(r.trigger_source)}
        </Badge>
      ),
    },
    {
      key: 'reset_type',
      header: t('users.colResetType'),
      render: (r) => (
        <Badge variant="neutral" size="sm">
          {resetTypeLabel(r.reset_type)}
        </Badge>
      ),
    },
    {
      key: 'cleared',
      header: t('users.colCleared'),
      render: (r) => (
        <div
          className="font-mono text-xs tabular-nums"
          title={t('users.clearedTooltip', {
            up: formatBytes(r.old_upload),
            down: formatBytes(r.old_download),
          })}
        >
          {formatBytes(r.old_total)}
        </div>
      ),
    },
    {
      key: 'reset_time',
      header: t('users.colResetTime'),
      render: (r) => (
        <span className="text-xs whitespace-nowrap tabular-nums">
          {formatDateTime(r.reset_time, dateLocale)}
        </span>
      ),
    },
    {
      key: 'created_at',
      header: t('users.colLogged'),
      render: (r) => (
        <span className="text-xs text-[var(--ink-muted)]">
          {formatRelativeTime(r.created_at, dateLocale)}
        </span>
      ),
    },
  ];

  const trafficLogCols: DataTableColumn<UserTrafficStatDTO>[] = [
    {
      key: 'record_at',
      header: t('users.colDate'),
      render: (r) => (
        <span className="text-xs tabular-nums">{formatDateTime(r.record_at, dateLocale)}</span>
      ),
    },
    {
      key: 'u',
      header: t('users.colUpload'),
      render: (r) => <span className="font-mono text-xs tabular-nums">{formatBytes(r.u)}</span>,
    },
    {
      key: 'd',
      header: t('users.colDownload'),
      render: (r) => <span className="font-mono text-xs tabular-nums">{formatBytes(r.d)}</span>,
    },
    {
      key: 'rate',
      header: t('users.colRate'),
      render: (r) => (
        <Badge variant="neutral" size="sm">
          {r.server_rate}x
        </Badge>
      ),
    },
    {
      key: 'total',
      header: t('users.colDeducted'),
      render: (r) => (
        <span className="font-mono text-xs font-semibold tabular-nums">{formatBytes(r.total)}</span>
      ),
    },
  ];

  const exportResetLogsClientCsv = () => {
    const items = resetLogsQuery.data?.items ?? [];
    const header =
      'id,user_id,user_email,trigger_source,reset_type,old_upload,old_download,old_total,reset_time';
    const rows = items.map(
      (r) =>
        `${r.id},${r.user_id},"${(r.user_email ?? '').replace(/"/g, '""')}",${r.trigger_source},${r.reset_type},${r.old_upload},${r.old_download},${r.old_total},${r.reset_time}`,
    );
    downloadTextFile(
      'traffic-reset-logs.csv',
      [header, ...rows].join('\n'),
      'text/csv;charset=utf-8',
    );
  };

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('users.title')}
        description={t('users.desc')}
        actions={
          tab === 'users' ? (
            <>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setFilterDrawerOpen(true)}
                leftIcon={<Filter className="h-3.5 w-3.5" />}
              >
                {t('users.filtersBtn')} {filters.length > 0 ? `(${filters.length})` : ''}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setResetStatsOpen(true)}
                leftIcon={<BarChart2 className="h-3.5 w-3.5" />}
              >
                {t('users.resetStatsBtn')}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setBroadcastOpen(true)}
                leftIcon={<Mail className="h-3.5 w-3.5" />}
              >
                {t('users.sendMailBtn')}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() =>
                  exportUsersCsv(filters).catch((e) => showErrorToast(e, t('users.csvExportFailed')))
                }
                leftIcon={<Download className="h-3.5 w-3.5" />}
              >
                {t('common.exportCsv')}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setBatchBanOpen(true)}
                leftIcon={<Ban className="h-3.5 w-3.5" />}
              >
                {t('users.batchBanBtn')}
              </Button>
              <Button
                size="sm"
                onClick={() => setGenOpen(true)}
                leftIcon={<UserPlus className="h-3.5 w-3.5" />}
              >
                {t('users.batchGenBtn')}
              </Button>
            </>
          ) : (
            <Button
              size="sm"
              variant="outline"
              onClick={exportResetLogsClientCsv}
              leftIcon={<Download className="h-3.5 w-3.5" />}
            >
              {t('users.exportPageCsv')}
            </Button>
          )
        }
      />

      <Tabs
        value={tab}
        onChange={setTab}
        variant="underline"
        items={[
          { key: 'users', label: t('users.tabUsers'), icon: <UsersIcon className="h-4 w-4" /> },
          { key: 'resets', label: t('users.tabResets'), icon: <History className="h-4 w-4" /> },
        ]}
      />

      {tab === 'users' ? (
        <div className="space-y-3">
          {filters.length > 0 ? (
            <div className="flex flex-wrap items-center gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 px-3 py-2 text-xs">
              <span className="font-medium text-[var(--ink-secondary)]">
                {t('users.activeFilters')}
              </span>
              {filters.map((f, idx) => (
                <Badge key={idx} variant="primary" size="sm" className="gap-1">
                  {idx > 0
                    ? `${(f.logic ?? 'and') === 'or' ? t('common.or') : t('common.and')} `
                    : ''}
                  {fieldLabelMap.get(f.field) ?? f.field} {opLabelMap.get(f.op) ?? f.op}{' '}
                  {f.value !== undefined && f.value !== null ? String(f.value) : ''}
                  <button
                    type="button"
                    onClick={() => {
                      setFilters((prev) => prev.filter((_, i) => i !== idx));
                      setPage(1);
                    }}
                    className="ml-0.5 cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </Badge>
              ))}
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setFilters([]);
                  setPage(1);
                }}
                className="h-6 px-2"
              >
                {t('common.clearAll')}
              </Button>
            </div>
          ) : null}

          <DataTable
            data={usersQuery.data?.items ?? []}
            columns={userColumns}
            rowKey={(u) => u.id}
            loading={usersQuery.isLoading}
            selectable
            selectedKeys={selectedKeys}
            onSelectedKeysChange={setSelectedKeys}
            searchable
            searchValue={search}
            onSearchChange={(q) => {
              setSearch(q);
              setPage(1);
            }}
            searchPlaceholder={t('users.search')}
            emptyTitle={t('users.emptyUsers')}
            sortKey={sortKey}
            sortDir={sortDir}
            onSortChange={(k, d) => {
              setSortKey(k);
              setSortDir(d);
              setPage(1);
            }}
            pagination={
              usersQuery.data
                ? {
                    page,
                    perPage: usersQuery.data.meta.per_page,
                    total: usersQuery.data.meta.total,
                    totalPages: usersQuery.data.meta.total_pages,
                    pageSize,
                    pageSizeOptions: DEFAULT_PAGE_SIZE_OPTIONS,
                    onPageChange: setPage,
                    onPageSizeChange: (next) => {
                      setPageSize(next);
                      setPage(1);
                    },
                  }
                : undefined
            }
          />
        </div>
      ) : (
        <DataTable
          data={resetLogsQuery.data?.items ?? []}
          columns={resetLogColumns}
          rowKey={(r) => r.id}
          loading={resetLogsQuery.isLoading}
          searchable
          searchValue={resetLogsQueryText}
          onSearchChange={(q) => {
            setResetLogsQueryText(q);
            setResetLogsPage(1);
          }}
          searchPlaceholder={t('users.searchResetLogs')}
          emptyTitle={t('users.emptyResetLogs')}
          pagination={
            resetLogsQuery.data
              ? {
                  page: resetLogsPage,
                  perPage: resetLogsQuery.data.meta.per_page,
                  total: resetLogsQuery.data.meta.total,
                  totalPages: resetLogsQuery.data.meta.total_pages,
                  pageSize: resetLogsPageSize,
                  pageSizeOptions: DEFAULT_PAGE_SIZE_OPTIONS,
                  onPageChange: setResetLogsPage,
                  onPageSizeChange: (next) => {
                    setResetLogsPageSize(next);
                    setResetLogsPage(1);
                  },
                }
              : undefined
          }
          toolbar={
            <>
              <Select
                value={resetLogsType}
                onChange={(e) => {
                  setResetLogsType(e.target.value);
                  setResetLogsPage(1);
                }}
                options={[
                  { value: '', label: t('users.resetTypeAll') },
                  { value: 'monthly', label: t('users.resetTypeMonthly') },
                  { value: 'first_day_month', label: t('users.resetTypeFirstMonth') },
                  { value: 'yearly', label: t('users.resetTypeYearly') },
                  { value: 'first_day_year', label: t('users.resetTypeFirstYear') },
                  { value: 'manual', label: t('users.resetTypeManual') },
                  { value: 'purchase', label: t('users.resetTypePurchase') },
                ]}
                className="h-9 text-xs"
              />
              <Select
                value={resetLogsSource}
                onChange={(e) => {
                  setResetLogsSource(e.target.value);
                  setResetLogsPage(1);
                }}
                options={[
                  { value: '', label: t('users.sourceAll') },
                  { value: 'auto', label: t('users.sourceAuto') },
                  { value: 'manual', label: t('users.sourceManual') },
                  { value: 'api', label: t('users.sourceApi') },
                  { value: 'cron', label: t('users.sourceCron') },
                  { value: 'user_access', label: t('users.sourceUserAccess') },
                  { value: 'order', label: t('users.sourceOrder') },
                  { value: 'gift_card', label: t('users.sourceGiftCard') },
                ]}
                className="h-9 text-xs"
              />
              <Input
                type="date"
                value={resetLogsStart}
                onChange={(e) => {
                  setResetLogsStart(e.target.value);
                  setResetLogsPage(1);
                }}
                className="h-9 text-xs"
              />
              <Input
                type="date"
                value={resetLogsEnd}
                onChange={(e) => {
                  setResetLogsEnd(e.target.value);
                  setResetLogsPage(1);
                }}
                className="h-9 text-xs"
              />
            </>
          }
        />
      )}

      {/* 16-Field Multi-Condition Filter Builder Drawer */}
      <Drawer
        open={filterDrawerOpen}
        onClose={() => setFilterDrawerOpen(false)}
        title={t('users.filterDrawerTitle')}
        description={t('users.filterDrawerDesc')}
        size="lg"
        footer={
          <>
            <Button variant="outline" onClick={() => setFilters([])}>
              {t('common.resetAll')}
            </Button>
            <Button
              onClick={() => {
                setPage(1);
                setFilterDrawerOpen(false);
              }}
            >
              {t('users.applyFilters')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          {filters.map((rule, idx) => (
            <div
              key={idx}
              className="grid grid-cols-12 items-end gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-3"
            >
              {idx > 0 ? (
                <Select
                  label={t('users.logic')}
                  value={rule.logic ?? 'and'}
                  onChange={(e) =>
                    setFilters((prev) =>
                      prev.map((r, i) =>
                        i === idx ? { ...r, logic: e.target.value as 'and' | 'or' } : r,
                      ),
                    )
                  }
                  options={[
                    { value: 'and', label: t('common.and') },
                    { value: 'or', label: t('common.or') },
                  ]}
                  containerClassName="col-span-3"
                />
              ) : null}
              <Select
                label={t('users.fieldLabel')}
                value={rule.field}
                onChange={(e) =>
                  setFilters((prev) =>
                    prev.map((r, i) => (i === idx ? { ...r, field: e.target.value } : r)),
                  )
                }
                options={filterFieldOptions}
                containerClassName={idx > 0 ? 'col-span-4' : 'col-span-5'}
              />
              <Select
                label={t('users.operatorLabel')}
                value={rule.op}
                onChange={(e) =>
                  setFilters((prev) =>
                    prev.map((r, i) =>
                      i === idx ? { ...r, op: e.target.value as FilterOperator } : r,
                    ),
                  )
                }
                options={filterOpOptions}
                containerClassName="col-span-4"
              />
              {rule.op !== 'null' && rule.op !== 'notnull' ? (
                <Input
                  label={t('users.valueLabel')}
                  value={String(rule.value ?? '')}
                  onChange={(e) =>
                    setFilters((prev) =>
                      prev.map((r, i) => (i === idx ? { ...r, value: e.target.value } : r)),
                    )
                  }
                  containerClassName="col-span-10"
                />
              ) : (
                <div className="col-span-10" />
              )}
              <div className="col-span-2 flex justify-end pb-1">
                <Button
                  size="icon"
                  variant="ghost"
                  onClick={() => setFilters((prev) => prev.filter((_, i) => i !== idx))}
                >
                  <Trash2 className="h-4 w-4 text-rose-500" />
                </Button>
              </div>
            </div>
          ))}
          <Button
            variant="outline"
            onClick={() =>
              setFilters((prev) => [
                ...prev,
                { field: 'email', op: 'contains', value: '', logic: 'and' },
              ])
            }
            leftIcon={<Plus className="h-3.5 w-3.5" />}
          >
            {t('users.addCondition')}
          </Button>
        </div>
      </Drawer>

      {/* Edit User Drawer */}
      <Drawer
        open={Boolean(editingUser)}
        onClose={() => setEditingUser(null)}
        title={
          editingUser
            ? t('users.editDrawerTitle', { id: editingUser.id, email: editingUser.email })
            : t('users.actEdit')
        }
        size="xl"
        footer={
          <>
            <Button variant="outline" onClick={() => setEditingUser(null)}>
              {t('common.cancel')}
            </Button>
            <Button loading={updateUserMut.isPending} onClick={() => updateUserMut.mutate()}>
              {t('users.saveChanges')}
            </Button>
          </>
        }
      >
        <div className="space-y-6">
          <div className="space-y-3">
            <div className="text-xs font-semibold tracking-wide text-[var(--ink-muted)] uppercase">
              {t('users.sectionAccount')}
            </div>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Input
                label={t('users.email')}
                value={uEmail}
                onChange={(e) => setUEmail(e.target.value)}
              />
              <Input
                label={t('users.newPassword')}
                type="password"
                value={uPassword}
                onChange={(e) => setUPassword(e.target.value)}
              />
              <Input
                label={t('users.inviterEmail')}
                value={uInviter}
                onChange={(e) => setUInviter(e.target.value)}
                placeholder={t('users.inviterPlaceholder')}
              />
              <Select
                label={t('users.subscriptionPlan')}
                value={uPlanId}
                onChange={(e) => setUPlanId(e.target.value)}
                options={[
                  { value: '', label: t('common.none') },
                  ...(plansQuery.data ?? []).map((p) => ({ value: String(p.id), label: p.name })),
                ]}
              />
            </div>
          </div>

          <div className="space-y-3 border-t border-[var(--border-default)] pt-5">
            <div className="text-xs font-semibold tracking-wide text-[var(--ink-muted)] uppercase">
              {t('users.sectionQuota')}
            </div>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Input
                label={t('users.walletBalance', { currency })}
                type="number"
                step="0.01"
                value={uBalance}
                onChange={(e) => setUBalance(e.target.value)}
              />
              <Input
                label={t('users.commBalance', { currency })}
                type="number"
                step="0.01"
                value={uCommBal}
                onChange={(e) => setUCommBal(e.target.value)}
              />
              <Input
                label={t('users.uploadedGb')}
                type="number"
                step="0.01"
                value={uUpGb}
                onChange={(e) => setUUpGb(e.target.value)}
              />
              <Input
                label={t('users.downloadedGb')}
                type="number"
                step="0.01"
                value={uDownGb}
                onChange={(e) => setUDownGb(e.target.value)}
              />
              <Input
                label={t('users.totalQuotaGb')}
                type="number"
                step="0.01"
                value={uTotalGb}
                onChange={(e) => setUTotalGb(e.target.value)}
              />
              <div className="space-y-1.5">
                <Input
                  label={t('users.expiryDate')}
                  type="datetime-local"
                  value={uExpiredAt}
                  onChange={(e) => setUExpiredAt(e.target.value)}
                />
                <div className="flex flex-wrap gap-1">
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => setUExpiredAt('')}
                    className="h-6 px-2 text-[11px]"
                  >
                    {t('common.permanent')}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() =>
                      setUExpiredAt(
                        toLocalDateTimeInput(Math.floor(Date.now() / 1000) + 30 * 86400),
                      )
                    }
                    className="h-6 px-2 text-[11px]"
                  >
                    {isZh ? '+30 天' : '+30d'}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() =>
                      setUExpiredAt(
                        toLocalDateTimeInput(Math.floor(Date.now() / 1000) + 90 * 86400),
                      )
                    }
                    className="h-6 px-2 text-[11px]"
                  >
                    {isZh ? '+90 天' : '+90d'}
                  </Button>
                </div>
              </div>
            </div>
          </div>

          <div className="space-y-3 border-t border-[var(--border-default)] pt-5">
            <div className="text-xs font-semibold tracking-wide text-[var(--ink-muted)] uppercase">
              {t('users.sectionPermissions')}
            </div>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Select
                label={t('users.commMode')}
                value={uCommType}
                onChange={(e) => setUCommType(e.target.value)}
                options={[
                  { value: '0', label: t('users.commDefault') },
                  { value: '1', label: t('users.commRecurring') },
                  { value: '2', label: t('users.commFirstOnly') },
                ]}
              />
              <Input
                label={t('users.customCommRate')}
                type="number"
                value={uCommRate}
                onChange={(e) => setUCommRate(e.target.value)}
              />
              <Input
                label={t('users.vipDiscount')}
                type="number"
                value={uDiscount}
                onChange={(e) => setUDiscount(e.target.value)}
              />
              <Input
                label={t('users.speedLimit')}
                type="number"
                value={uSpeed}
                onChange={(e) => setUSpeed(e.target.value)}
              />
              <Input
                label={t('users.deviceLimit')}
                type="number"
                value={uDevice}
                onChange={(e) => setUDevice(e.target.value)}
              />
            </div>
          </div>

          <Textarea
            label={t('users.remarks')}
            rows={3}
            value={uRemarks}
            onChange={(e) => setURemarks(e.target.value)}
          />

          <div className="grid grid-cols-1 gap-3 border-t border-[var(--border-default)] pt-4 sm:grid-cols-3">
            <Switch checked={uBanned} onChange={setUBanned} label={t('users.accountBanned')} />
            <Switch checked={uAdmin} onChange={setUAdmin} label={t('users.administrator')} />
            <Switch checked={uStaff} onChange={setUStaff} label={t('users.supportStaff')} />
          </div>
        </div>
      </Drawer>

      {/* View User Details Modal */}
      <Modal
        open={Boolean(detailUser)}
        onClose={() => setDetailUser(null)}
        title={
          detailUser
            ? t('users.profileTitle', { id: detailUser.id })
            : t('users.profileFallback')
        }
        size="lg"
      >
        {detailUser ? (
          <div className="space-y-4 text-xs">
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.email')}</div>
                <div className="mt-0.5 font-semibold">{detailUser.email}</div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.planGroup')}</div>
                <div className="mt-0.5 font-semibold">
                  {detailUser.plan_name || t('common.none')} ({detailUser.group_name || '—'})
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.balanceComm')}</div>
                <div className="mt-0.5 font-mono font-semibold tabular-nums">
                  {formatCents(detailUser.balance, currency)} /{' '}
                  {formatCents(detailUser.commission_balance, currency)}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.upDown')}</div>
                <div className="mt-0.5 font-mono tabular-nums">
                  {formatBytes(detailUser.u)} / {formatBytes(detailUser.d)}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.quotaNextReset')}</div>
                <div className="mt-0.5 tabular-nums">
                  {formatBytes(detailUser.transfer_enable)} ·{' '}
                  {formatDateTime(detailUser.next_reset_at, dateLocale)}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.regLastLogin')}</div>
                <div className="mt-0.5 tabular-nums">
                  {formatDateTime(detailUser.created_at, dateLocale)} /{' '}
                  {formatRelativeTime(detailUser.last_login_at, dateLocale)}
                </div>
              </div>
            </div>
            <div className="space-y-2 rounded-xl border border-[var(--border-default)] p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="font-semibold">UUID</span>
                <button
                  type="button"
                  onClick={async () => {
                    if (await copyToClipboard(detailUser.uuid)) toast.success(t('users.uuidCopied'));
                  }}
                  className="inline-flex items-center gap-1 font-mono text-[var(--accent-primary)] cursor-pointer"
                >
                  {detailUser.uuid} <Copy className="h-3 w-3" />
                </button>
              </div>
              {detailUser.subscribe_url ? (
                <div className="flex items-center justify-between gap-2">
                  <span className="font-semibold">{t('users.subscribeUrl')}</span>
                  <button
                    type="button"
                    onClick={async () => {
                      if (await copyToClipboard(detailUser.subscribe_url!)) {
                        toast.success(t('users.subUrlCopied'));
                      }
                    }}
                    className="inline-flex max-w-md items-center gap-1 truncate font-mono text-[var(--accent-primary)] cursor-pointer"
                  >
                    <span className="truncate">{detailUser.subscribe_url}</span>
                    <Copy className="h-3 w-3 shrink-0" />
                  </button>
                </div>
              ) : null}
            </div>
          </div>
        ) : null}
      </Modal>

      {/* Traffic Logs Modal */}
      <Modal
        open={Boolean(trafficUser)}
        onClose={() => setTrafficUser(null)}
        title={
          trafficUser
            ? t('users.trafficLogsTitle', { email: trafficUser.email })
            : t('users.trafficLogsFallback')
        }
        size="lg"
      >
        <DataTable
          data={trafficLogsQuery.data?.items ?? []}
          columns={trafficLogCols}
          rowKey={(r, i) => `${r.record_at}-${i}`}
          loading={trafficLogsQuery.isLoading}
          emptyTitle={t('users.trafficLogsEmpty')}
          pagination={
            trafficLogsQuery.data
              ? {
                  page: trafficPage,
                  perPage: trafficLogsQuery.data.meta.per_page,
                  total: trafficLogsQuery.data.meta.total,
                  onPageChange: setTrafficPage,
                }
              : undefined
          }
        />
      </Modal>

      {/* Traffic Reset 2-Tab Modal */}
      <Modal
        open={Boolean(resetUser)}
        onClose={() => setResetUser(null)}
        title={
          resetUser
            ? t('users.resetModalTitle', { email: resetUser.email })
            : t('users.resetModalFallback')
        }
        size="md"
      >
        <div className="space-y-4">
          <Tabs
            value={resetModalTab}
            onChange={setResetModalTab}
            items={[
              { key: 'action', label: t('users.manualResetTab') },
              { key: 'history', label: t('users.resetHistoryTab') },
            ]}
          />
          {resetModalTab === 'action' ? (
            <div className="space-y-4">
              <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 p-3 text-xs tabular-nums">
                {t('users.currentUsed')}{' '}
                <strong>{formatBytes((resetUser?.u ?? 0) + (resetUser?.d ?? 0))}</strong> /{' '}
                {formatBytes(resetUser?.transfer_enable)}
              </div>
              <Textarea
                label={t('users.auditReason')}
                rows={3}
                value={resetReason}
                onChange={(e) => setResetReason(e.target.value)}
                placeholder={t('users.auditReasonPlaceholder')}
              />
              <div className="flex justify-end">
                <Button
                  loading={resetTrafficMut.isPending}
                  onClick={() => resetTrafficMut.mutate()}
                  leftIcon={<RotateCcw className="h-3.5 w-3.5" />}
                >
                  {t('users.resetNowBtn')}
                </Button>
              </div>
            </div>
          ) : userResetHistoryQuery.isLoading ? (
            <Spinner />
          ) : (
            <div className="max-h-72 space-y-2 overflow-y-auto">
              {(userResetHistoryQuery.data ?? []).length === 0 ? (
                <div className="py-6 text-center text-xs text-[var(--ink-muted)]">
                  {t('users.noResetHistory')}
                </div>
              ) : (
                (userResetHistoryQuery.data ?? []).map((h) => (
                  <div
                    key={h.id}
                    className="flex items-center justify-between rounded-xl border border-[var(--border-default)] p-2.5 text-xs"
                  >
                    <div>
                      <Badge variant="neutral" size="sm">
                        {resetSourceLabel(h.trigger_source)} · {resetTypeLabel(h.reset_type)}
                      </Badge>
                      <div className="mt-1 tabular-nums text-[var(--ink-muted)]">
                        {formatDateTime(h.reset_time, dateLocale)}
                      </div>
                    </div>
                    <div className="font-mono font-semibold tabular-nums">
                      {formatBytes(h.old_total)}
                    </div>
                  </div>
                ))
              )}
            </div>
          )}
        </div>
      </Modal>

      {/* Impersonate Handoff Modal */}
      <Modal
        open={Boolean(impersonateData)}
        onClose={() => setImpersonateData(null)}
        title={t('users.quickLoginTitle', { email: impersonateData?.email ?? '' })}
        description={t('users.quickLoginDesc')}
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setImpersonateData(null)}>
              {t('common.close')}
            </Button>
            <Button
              variant="outline"
              onClick={async () => {
                if (impersonateData && (await copyToClipboard(impersonateData.url))) {
                  toast.success(t('users.handoffCopied'));
                }
              }}
              leftIcon={<Copy className="h-3.5 w-3.5" />}
            >
              {t('users.copyUrl')}
            </Button>
            <Button
              onClick={() =>
                impersonateData && window.open(impersonateData.url, '_blank', 'noopener')
              }
              leftIcon={<ExternalLink className="h-3.5 w-3.5" />}
            >
              {t('users.openSession')}
            </Button>
          </>
        }
      >
        <div className="break-all rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)] p-3 font-mono text-xs">
          {impersonateData?.url}
        </div>
      </Modal>

      {/* Assign Order Modal */}
      <Modal
        open={Boolean(assignUser)}
        onClose={() => setAssignUser(null)}
        title={t('users.assignTitle', { email: assignUser?.email ?? '' })}
        size="sm"
        footer={
          <>
            <Button variant="outline" onClick={() => setAssignUser(null)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={assignOrderMut.isPending}
              onClick={() => {
                const cents = majorInputToCents(assignAmount);
                if (!assignUser || !assignPlanId || cents === null) {
                  toast.error(t('users.assignRequired'));
                  return;
                }
                assignOrderMut.mutate({
                  email: assignUser.email,
                  plan_id: Number(assignPlanId),
                  period: assignPeriod,
                  total_amount: cents,
                });
              }}
            >
              {t('users.assignBtn')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Select
            label={t('orders.plan')}
            value={assignPlanId}
            onChange={(e) => setAssignPlanId(e.target.value)}
            options={(plansQuery.data ?? []).map((p) => ({ value: String(p.id), label: p.name }))}
          />
          <Select
            label={t('orders.period')}
            value={assignPeriod}
            onChange={(e) => setAssignPeriod(e.target.value as PeriodKey)}
            options={ALL_PERIOD_KEYS.map((p) => ({ value: p, label: periodLabel(p) }))}
          />
          <Input
            label={t('users.amountLabel', { currency })}
            type="number"
            step="0.01"
            value={assignAmount}
            onChange={(e) => setAssignAmount(e.target.value)}
          />
        </div>
      </Modal>

      {/* Batch Generate Users Modal */}
      <Modal
        open={genOpen}
        onClose={() => setGenOpen(false)}
        title={t('users.batchGenTitle')}
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setGenOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={genUsersMut.isPending}
              onClick={() =>
                genUsersMut.mutate({
                  email_prefix: genPrefix.trim() || undefined,
                  email_domain: genDomain.trim() || undefined,
                  password: genPassword.trim() || undefined,
                  plan_id: genPlanId ? Number(genPlanId) : null,
                  expired_at: genExpired ? fromLocalDateTimeInput(genExpired) : null,
                  generate_count: Math.max(1, Number(genCount) || 1),
                })
              }
            >
              {t('gc.genBtn')}
            </Button>
          </>
        }
      >
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Input
            label={t('users.emailPrefix')}
            value={genPrefix}
            onChange={(e) => setGenPrefix(e.target.value)}
            placeholder="member"
          />
          <Input
            label={t('users.emailDomain')}
            value={genDomain}
            onChange={(e) => setGenDomain(e.target.value)}
            placeholder="example.com"
          />
          <Input
            label={t('users.passwordAuto')}
            value={genPassword}
            onChange={(e) => setGenPassword(e.target.value)}
          />
          <Input
            label={t('users.count')}
            type="number"
            min={1}
            max={500}
            value={genCount}
            onChange={(e) => setGenCount(e.target.value)}
          />
          <Select
            label={t('users.assignPlanOpt')}
            value={genPlanId}
            onChange={(e) => setGenPlanId(e.target.value)}
            options={[
              { value: '', label: t('common.none') },
              ...(plansQuery.data ?? []).map((p) => ({ value: String(p.id), label: p.name })),
            ]}
          />
          <Input
            label={t('users.expiryOpt')}
            type="datetime-local"
            value={genExpired}
            onChange={(e) => setGenExpired(e.target.value)}
          />
        </div>
      </Modal>

      {/* Generated Users Output */}
      <Modal
        open={Boolean(generatedUsers)}
        onClose={() => setGeneratedUsers(null)}
        title={t('users.generatedAccountsTitle', { count: generatedUsers?.length ?? 0 })}
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setGeneratedUsers(null)}>
              {t('common.close')}
            </Button>
            <Button
              onClick={() => {
                if (!generatedUsers) return;
                const csv = [
                  'email,password',
                  ...generatedUsers.map((u) => `${u.email},${u.password}`),
                ].join('\n');
                downloadTextFile('generated-users.csv', csv, 'text/csv;charset=utf-8');
              }}
              leftIcon={<Download className="h-3.5 w-3.5" />}
            >
              {t('users.downloadCsv')}
            </Button>
          </>
        }
      >
        <pre className="max-h-72 overflow-auto rounded-xl bg-slate-950 p-3.5 font-mono text-xs text-slate-100">
          {(generatedUsers ?? []).map((u) => `${u.email} | ${u.password}`).join('\n')}
        </pre>
      </Modal>

      {/* Broadcast Mail Modal */}
      <Modal
        open={broadcastOpen}
        onClose={() => setBroadcastOpen(false)}
        title={t('users.broadcastTitle')}
        description={
          filters.length > 0
            ? t('users.broadcastFilteredDesc', { count: filters.length })
            : t('users.broadcastAllDesc')
        }
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setBroadcastOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={broadcastMut.isPending}
              onClick={() => {
                if (!broadcastSubject.trim() || !broadcastContent.trim()) {
                  toast.error(t('users.mailRequired'));
                  return;
                }
                broadcastMut.mutate({
                  subject: broadcastSubject.trim(),
                  content: broadcastContent.trim(),
                  filter: filters.length > 0 ? filters : undefined,
                });
              }}
            >
              {t('users.queueEmail')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Input
            label={t('users.mailSubject')}
            required
            value={broadcastSubject}
            onChange={(e) => setBroadcastSubject(e.target.value)}
          />
          <Textarea
            label={t('users.mailContent')}
            required
            rows={6}
            value={broadcastContent}
            onChange={(e) => setBroadcastContent(e.target.value)}
          />
        </div>
      </Modal>

      {/* Traffic Reset Stats Modal */}
      <Modal
        open={resetStatsOpen}
        onClose={() => setResetStatsOpen(false)}
        title={t('users.resetStatsTitle')}
        size="md"
      >
        <div className="space-y-4">
          <Select
            label={t('users.window')}
            value={String(resetStatsDays)}
            onChange={(e) => setResetStatsDays(Number(e.target.value))}
            options={[
              { value: '7', label: t('dash.range7d') },
              { value: '30', label: t('dash.range30d') },
              { value: '90', label: t('dash.range90d') },
              { value: '365', label: t('dash.range365d') },
            ]}
          />
          {resetStatsQuery.isLoading ? (
            <div className="flex justify-center py-6">
              <Spinner />
            </div>
          ) : (
            <div className="grid grid-cols-2 gap-3">
              {[
                { label: t('users.statTotalResets'), val: resetStatsQuery.data?.total_resets ?? 0 },
                { label: t('users.statAutoResets'), val: resetStatsQuery.data?.auto_resets ?? 0 },
                {
                  label: t('users.statManualResets'),
                  val: resetStatsQuery.data?.manual_resets ?? 0,
                },
                { label: t('users.statCronResets'), val: resetStatsQuery.data?.cron_resets ?? 0 },
              ].map((item) => (
                <div
                  key={item.label}
                  className="rounded-xl border border-[var(--border-default)] p-3.5"
                >
                  <div className="text-xs text-[var(--ink-muted)]">{item.label}</div>
                  <div className="mt-1.5 text-xl font-semibold tabular-nums text-[var(--ink-primary)]">
                    {item.val}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </Modal>

      <ConfirmDialog
        open={Boolean(rotateTarget)}
        onClose={() => setRotateTarget(null)}
        onConfirm={() => {
          if (rotateTarget) rotateSecretMut.mutate(rotateTarget.id);
        }}
        title={t('users.rotateTitle')}
        description={t('users.rotateDesc', { email: rotateTarget?.email ?? '' })}
        confirmLabel={t('users.rotateConfirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={rotateSecretMut.isPending}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) deleteUserMut.mutate(deleteTarget.id);
        }}
        title={t('users.deleteTitle')}
        description={t('users.deleteDesc', { email: deleteTarget?.email ?? '' })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteUserMut.isPending}
      />

      <ConfirmDialog
        open={batchBanOpen}
        onClose={() => setBatchBanOpen(false)}
        onConfirm={() => batchBanMut.mutate()}
        title={t('users.batchBanTitle')}
        description={
          selectedKeys.length > 0
            ? t('users.batchBanSelectedDesc', { count: selectedKeys.length })
            : t('users.batchBanFilterDesc')
        }
        confirmLabel={t('users.batchBanConfirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={batchBanMut.isPending}
      />

      {actionMenu && typeof document !== 'undefined'
        ? createPortal(
            <div
              data-row-action-menu="true"
              role="menu"
              style={{
                position: 'fixed',
                right: actionMenu.right,
                ...(actionMenu.top !== undefined ? { top: actionMenu.top } : {}),
                ...(actionMenu.bottom !== undefined ? { bottom: actionMenu.bottom } : {}),
              }}
              className="z-50 min-w-[188px] rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-1 text-xs shadow-[var(--shadow-elevated)]"
            >
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setAssignUser(target);
                  setAssignPlanId(plansQuery.data?.[0] ? String(plansQuery.data[0].id) : '');
                  setAssignAmount('');
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <Plus className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actAssignOrder')}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  navigate(`${basePath}/orders?user_id=${target.id}`);
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <Receipt className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actOrders')}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setFilters([
                    { field: 'invite_user_id', op: 'eq', value: target.id, logic: 'and' },
                  ]);
                  setPage(1);
                  toast.info(t('users.filteredInvitees', { email: target.email }));
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <UsersIcon className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actInvitees')}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setTrafficUser(target);
                  setTrafficPage(1);
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <Activity className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actTrafficLogs')}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setResetUser(target);
                  setResetModalTab('action');
                  setResetReason('');
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <RotateCcw className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actReset')}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setRotateTarget(target);
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <KeyRound className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actRotate')}</span>
              </button>
              <div className="my-1 border-t border-[var(--border-default)]" />
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setDeleteTarget(target);
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-rose-600 transition-colors hover:bg-rose-500/10 cursor-pointer"
              >
                <Trash2 className="h-3.5 w-3.5" />
                <span>{t('users.actDelete')}</span>
              </button>
            </div>,
            document.body,
          )
        : null}
    </div>
  );
}
