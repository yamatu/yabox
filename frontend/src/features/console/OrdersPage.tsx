import { useEffect, useState, type FormEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CheckCircle2, Eye, Plus, RotateCcw, Search, X, XCircle } from 'lucide-react';
import { toast } from 'sonner';
import {
  assignOrder,
  cancelConsoleOrder,
  getConsoleOrderDetail,
  getConsoleOrders,
  getConsolePlans,
  markOrderPaid,
  updateOrderCommission,
} from '@/api/console';
import { cn } from '@/lib/cn';
import {
  Badge,
  Button,
  ConfirmDialog,
  DEFAULT_PAGE_SIZE_OPTIONS,
  DataTable,
  Input,
  Modal,
  Select,
  Spinner,
  formatCents,
  formatDateTime,
  usePersistedPageSize,
  type BadgeVariant,
  type DataTableColumn,
} from '@/components/ui';
import {
  ALL_PERIOD_KEYS,
  type CommissionStatus,
  type OrderStatus,
  type OrderType,
  type PeriodKey,
} from '@/types/common';
import type { ConsoleOrderDTO } from '@/types/console';
import {
  ConsolePageHeader,
  centsToMajorInput,
  majorInputToCents,
  showErrorToast,
  useCurrencySymbol,
} from './shared';
import { useOpsT, type OpsTranslationKey } from './consoleI18nOps';

const ORDER_STATUS_META: Record<OrderStatus, { key: OpsTranslationKey; variant: BadgeVariant }> = {
  0: { key: 'orders.status0', variant: 'warning' },
  1: { key: 'orders.status1', variant: 'info' },
  2: { key: 'orders.status2', variant: 'neutral' },
  3: { key: 'orders.status3', variant: 'success' },
  4: { key: 'orders.status4', variant: 'primary' },
};

const ORDER_TYPE_KEY: Record<OrderType, OpsTranslationKey> = {
  1: 'orders.type1',
  2: 'orders.type2',
  3: 'orders.type3',
  4: 'orders.type4',
};

const COMMISSION_STATUS_META: Record<
  CommissionStatus,
  { key: OpsTranslationKey; variant: BadgeVariant }
> = {
  0: { key: 'orders.comm0', variant: 'warning' },
  1: { key: 'orders.comm1', variant: 'info' },
  2: { key: 'orders.comm2', variant: 'success' },
  3: { key: 'orders.comm3', variant: 'danger' },
};

export function OrdersPage() {
  const { t, dateLocale, periodLabel } = useOpsT();
  const queryClient = useQueryClient();
  const currency = useCurrencySymbol();
  const [searchParams] = useSearchParams();

  const initialQ = searchParams.get('q') ?? '';
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = usePersistedPageSize('console.pageSize.orders', 20);
  const [searchInput, setSearchInput] = useState(initialQ);
  const [search, setSearch] = useState(initialQ);
  const [userIdFilter, setUserIdFilter] = useState(searchParams.get('user_id') ?? '');
  const [statusFilter, setStatusFilter] = useState<OrderStatus | ''>(() => {
    const raw = searchParams.get('status');
    return raw !== null && raw !== '' ? (Number(raw) as OrderStatus) : '';
  });
  const [typeFilter, setTypeFilter] = useState<OrderType | ''>('');
  const [commFilter, setCommFilter] = useState<CommissionStatus | ''>(() => {
    const raw = searchParams.get('commission_status');
    return raw !== null && raw !== '' ? (Number(raw) as CommissionStatus) : '';
  });
  const [startDate, setStartDate] = useState('');
  const [endDate, setEndDate] = useState('');

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setSearch((prev) => {
        if (prev !== searchInput) setPage(1);
        return searchInput;
      });
    }, 300);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  // Modals
  const [detailId, setDetailId] = useState<string | null>(null);
  const [markPaidTarget, setMarkPaidTarget] = useState<ConsoleOrderDTO | null>(null);
  const [callbackNoInput, setCallbackNoInput] = useState('');
  const [cancelTarget, setCancelTarget] = useState<ConsoleOrderDTO | null>(null);

  // Assign Order Modal
  const [assignOpen, setAssignOpen] = useState(false);
  const [assignEmail, setAssignEmail] = useState('');
  const [assignPlanId, setAssignPlanId] = useState('');
  const [assignPeriod, setAssignPeriod] = useState<PeriodKey>('monthly');
  const [assignAmount, setAssignAmount] = useState('');
  const [assignErrors, setAssignErrors] = useState<Record<string, string>>({});

  const hasFilters = Boolean(
    userIdFilter || statusFilter !== '' || typeFilter !== '' || commFilter !== '' || startDate || endDate,
  );

  const ordersQuery = useQuery({
    queryKey: [
      'console',
      'orders',
      page,
      pageSize,
      search,
      userIdFilter,
      statusFilter,
      typeFilter,
      commFilter,
      startDate,
      endDate,
    ],
    queryFn: () =>
      getConsoleOrders({
        page,
        per_page: pageSize,
        q: search.trim() || undefined,
        user_id: userIdFilter.trim() || undefined,
        status: statusFilter,
        type: typeFilter,
        commission_status: commFilter,
        start_date: startDate || undefined,
        end_date: endDate || undefined,
      }),
    placeholderData: keepPreviousData,
  });

  const plansQuery = useQuery({ queryKey: ['console', 'plans'], queryFn: getConsolePlans });

  const detailQuery = useQuery({
    queryKey: ['console', 'order-detail', detailId],
    queryFn: () => getConsoleOrderDetail(detailId!),
    enabled: Boolean(detailId),
  });

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ['console', 'orders'] });
    if (detailId) {
      void queryClient.invalidateQueries({ queryKey: ['console', 'order-detail', detailId] });
    }
  };

  const assignMut = useMutation({
    mutationFn: assignOrder,
    onSuccess: () => {
      toast.success(t('orders.assigned'));
      setAssignOpen(false);
      setAssignEmail('');
      setAssignAmount('');
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('orders.assignFailed')),
  });

  const paidMut = useMutation({
    mutationFn: ({ tradeNo, cb }: { tradeNo: string; cb?: string }) => markOrderPaid(tradeNo, cb),
    onSuccess: () => {
      toast.success(t('orders.markedPaid'));
      setMarkPaidTarget(null);
      setCallbackNoInput('');
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('orders.markPaidFailed')),
  });

  const cancelMut = useMutation({
    mutationFn: cancelConsoleOrder,
    onSuccess: () => {
      toast.success(t('orders.cancelled'));
      setCancelTarget(null);
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('orders.cancelFailed')),
  });

  const commMut = useMutation({
    mutationFn: ({ tradeNo, status }: { tradeNo: string; status: CommissionStatus }) =>
      updateOrderCommission(tradeNo, status),
    onSuccess: () => {
      toast.success(t('orders.commUpdated'));
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const columns: DataTableColumn<ConsoleOrderDTO>[] = [
    {
      key: 'trade_no',
      header: t('orders.colOrderNo'),
      render: (o) => (
        <button
          type="button"
          onClick={() => setDetailId(o.trade_no)}
          className="text-left font-mono text-xs font-medium text-[var(--accent-primary)] hover:underline cursor-pointer"
        >
          <div className="tabular-nums">{o.trade_no}</div>
          <div className="font-sans text-[11px] font-normal text-[var(--ink-muted)]">
            {o.user_email || t('orders.userFallback', { id: o.user_id })}
          </div>
        </button>
      ),
    },
    {
      key: 'type',
      header: t('common.type'),
      render: (o) => (
        <Badge variant="neutral" size="sm">
          {ORDER_TYPE_KEY[o.type] ? t(ORDER_TYPE_KEY[o.type]) : String(o.type)}
        </Badge>
      ),
    },
    {
      key: 'plan',
      header: t('orders.colPlanPeriod'),
      render: (o) => (
        <div className="text-xs">
          <div className="font-medium text-[var(--ink-primary)]">
            {o.plan_name || t('orders.planFallback', { id: o.plan_id })}
          </div>
          <div className="text-[var(--ink-muted)]">{periodLabel(o.period)}</div>
        </div>
      ),
    },
    {
      key: 'total_amount',
      header: t('orders.colAmount'),
      render: (o) => (
        <span className="font-mono text-xs font-semibold tabular-nums">
          {formatCents(o.total_amount, currency)}
        </span>
      ),
    },
    {
      key: 'status',
      header: t('orders.colOrderStatus'),
      render: (o) => {
        const meta = ORDER_STATUS_META[o.status];
        return (
          <Badge variant={meta?.variant ?? 'neutral'} size="sm" dot>
            {meta ? t(meta.key) : String(o.status)}
          </Badge>
        );
      },
    },
    {
      key: 'commission',
      header: t('orders.colCommission'),
      render: (o) => {
        if (!o.commission_balance) {
          return <span className="text-xs text-[var(--ink-muted)]">—</span>;
        }
        const meta = COMMISSION_STATUS_META[o.commission_status];
        return (
          <div className="space-y-1">
            <div className="font-mono text-xs font-medium tabular-nums">
              {formatCents(o.commission_balance, currency)}
            </div>
            {o.status === 3 && o.commission_status === 0 ? (
              <div className="flex items-center gap-1">
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => commMut.mutate({ tradeNo: o.trade_no, status: 2 })}
                  className="h-6 px-2 text-[11px] text-emerald-600"
                >
                  {t('orders.approve')}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => commMut.mutate({ tradeNo: o.trade_no, status: 3 })}
                  className="h-6 px-2 text-[11px] text-rose-600"
                >
                  {t('orders.reject')}
                </Button>
              </div>
            ) : (
              <Badge variant={meta?.variant ?? 'neutral'} size="sm">
                {meta ? t(meta.key) : String(o.commission_status)}
              </Badge>
            )}
          </div>
        );
      },
    },
    {
      key: 'created_at',
      header: t('orders.colCreated'),
      render: (o) => (
        <span className="text-xs whitespace-nowrap tabular-nums text-[var(--ink-muted)]">
          {formatDateTime(o.created_at, dateLocale)}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (o) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            size="icon"
            variant="ghost"
            title={t('orders.inspectOrder')}
            onClick={() => setDetailId(o.trade_no)}
            className="h-8 w-8"
          >
            <Eye className="h-3.5 w-3.5" />
          </Button>
          {o.status === 0 ? (
            <>
              <Button
                size="icon"
                variant="ghost"
                title={t('orders.markPaid')}
                onClick={() => {
                  setMarkPaidTarget(o);
                  setCallbackNoInput('');
                }}
                className="h-8 w-8 text-emerald-600"
              >
                <CheckCircle2 className="h-3.5 w-3.5" />
              </Button>
              <Button
                size="icon"
                variant="ghost"
                title={t('orders.cancelOrder')}
                onClick={() => setCancelTarget(o)}
                className="h-8 w-8 text-rose-600"
              >
                <XCircle className="h-3.5 w-3.5" />
              </Button>
            </>
          ) : null}
        </div>
      ),
    },
  ];

  const openAssignModal = () => {
    const firstPlan = plansQuery.data?.[0];
    const nextPlanId = firstPlan ? String(firstPlan.id) : '';
    const defaultPrice = firstPlan?.prices?.[assignPeriod];
    setAssignPlanId(nextPlanId);
    setAssignAmount(typeof defaultPrice === 'number' ? centsToMajorInput(defaultPrice) : '');
    setAssignErrors({});
    setAssignOpen(true);
  };

  const handleAssignSubmit = (e?: FormEvent) => {
    e?.preventDefault();
    const errs: Record<string, string> = {};
    if (!assignEmail.trim() || !assignEmail.includes('@')) {
      errs.email = t('orders.emailInvalid');
    }
    if (!assignPlanId) {
      errs.planId = t('orders.planRequired');
    }
    const amountCents = majorInputToCents(assignAmount);
    if (amountCents === null) {
      errs.amount = t('orders.amountInvalid');
    }
    if (Object.keys(errs).length > 0) {
      setAssignErrors(errs);
      return;
    }
    setAssignErrors({});
    assignMut.mutate({
      email: assignEmail.trim(),
      plan_id: Number(assignPlanId),
      period: assignPeriod,
      total_amount: amountCents!,
    });
  };

  const activeQuickChip =
    statusFilter === 0 && commFilter === ''
      ? 'pending'
      : statusFilter === 3 && commFilter === ''
        ? 'completed'
        : statusFilter === 2 && commFilter === ''
          ? 'cancelled'
          : statusFilter === 3 && commFilter === 0
            ? 'pending_comm'
            : statusFilter === '' && commFilter === ''
              ? 'all'
              : 'custom';

  const d = detailQuery.data;

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('orders.title')}
        description={t('orders.desc')}
        actions={
          <Button
            size="sm"
            onClick={openAssignModal}
            leftIcon={<Plus className="h-3.5 w-3.5" />}
          >
            {t('orders.assignBtn')}
          </Button>
        }
      />

      {/* Quick Status Chips + Debounced Search */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="relative min-w-[240px] flex-1 max-w-md">
          <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--ink-muted)]" />
          <input
            type="text"
            value={searchInput}
            onChange={(e) => setSearchInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                setSearch(searchInput);
                setPage(1);
              }
            }}
            placeholder={t('orders.search')}
            className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] pl-9 pr-8 text-sm text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]/80 transition-colors focus:border-[var(--ink-primary)]/45 focus:outline-none focus:ring-2 focus:ring-[var(--accent-primary)]/15"
          />
          {searchInput ? (
            <button
              type="button"
              onClick={() => {
                setSearchInput('');
                setSearch('');
                setPage(1);
              }}
              aria-label={t('common.clearSearch')}
              className="absolute right-2 top-1/2 flex h-5 w-5 -translate-y-1/2 items-center justify-center rounded-md text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          ) : null}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {(
            [
              {
                key: 'all',
                label: t('orders.quickAll'),
                apply: () => {
                  setStatusFilter('');
                  setCommFilter('');
                },
              },
              {
                key: 'pending',
                label: t('orders.quickPending'),
                apply: () => {
                  setStatusFilter(0);
                  setCommFilter('');
                },
              },
              {
                key: 'completed',
                label: t('orders.quickCompleted'),
                apply: () => {
                  setStatusFilter(3);
                  setCommFilter('');
                },
              },
              {
                key: 'cancelled',
                label: t('orders.quickCancelled'),
                apply: () => {
                  setStatusFilter(2);
                  setCommFilter('');
                },
              },
              {
                key: 'pending_comm',
                label: t('orders.quickPendingComm'),
                apply: () => {
                  setStatusFilter(3);
                  setCommFilter(0);
                },
              },
            ] as const
          ).map((chip) => {
            const active = activeQuickChip === chip.key;
            return (
              <button
                key={chip.key}
                type="button"
                onClick={() => {
                  chip.apply();
                  setPage(1);
                }}
                className={cn(
                  'rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors cursor-pointer',
                  active
                    ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                    : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]',
                )}
              >
                {chip.label}
              </button>
            );
          })}
        </div>
      </div>

      <DataTable
        data={ordersQuery.data?.items ?? []}
        columns={columns}
        rowKey={(o) => o.trade_no}
        loading={ordersQuery.isLoading}
        emptyTitle={t('orders.empty')}
        emptyDescription={t('orders.emptyDesc')}
        emptyAction={
          hasFilters || search ? (
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                setSearchInput('');
                setSearch('');
                setUserIdFilter('');
                setStatusFilter('');
                setTypeFilter('');
                setCommFilter('');
                setStartDate('');
                setEndDate('');
                setPage(1);
              }}
              leftIcon={<RotateCcw className="h-3.5 w-3.5" />}
            >
              {t('common.clearAll')}
            </Button>
          ) : (
            <Button
              size="sm"
              onClick={openAssignModal}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('orders.assignBtn')}
            </Button>
          )
        }
        pagination={
          ordersQuery.data
            ? {
                page,
                perPage: ordersQuery.data.meta.per_page,
                total: ordersQuery.data.meta.total,
                totalPages: ordersQuery.data.meta.total_pages,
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
        toolbar={
          <div className="flex flex-wrap items-center gap-2">
            <Input
              placeholder={t('orders.userIdPlaceholder')}
              value={userIdFilter}
              onChange={(e) => {
                setUserIdFilter(e.target.value);
                setPage(1);
              }}
              className="h-9 w-24 text-xs"
            />
            <Select
              value={statusFilter === '' ? '' : String(statusFilter)}
              onChange={(e) => {
                setStatusFilter(e.target.value === '' ? '' : (Number(e.target.value) as OrderStatus));
                setPage(1);
              }}
              options={[
                { value: '', label: t('orders.allStatus') },
                { value: '0', label: t('orders.status0') },
                { value: '1', label: t('orders.status1') },
                { value: '2', label: t('orders.status2') },
                { value: '3', label: t('orders.status3') },
                { value: '4', label: t('orders.status4') },
              ]}
              className="h-9 text-xs"
            />
            <Select
              value={typeFilter === '' ? '' : String(typeFilter)}
              onChange={(e) => {
                setTypeFilter(e.target.value === '' ? '' : (Number(e.target.value) as OrderType));
                setPage(1);
              }}
              options={[
                { value: '', label: t('orders.allTypes') },
                { value: '1', label: t('orders.type1') },
                { value: '2', label: t('orders.type2') },
                { value: '3', label: t('orders.type3') },
                { value: '4', label: t('orders.type4') },
              ]}
              className="h-9 text-xs"
            />
            <Select
              value={commFilter === '' ? '' : String(commFilter)}
              onChange={(e) => {
                setCommFilter(
                  e.target.value === '' ? '' : (Number(e.target.value) as CommissionStatus),
                );
                setPage(1);
              }}
              options={[
                { value: '', label: t('orders.allCommissions') },
                { value: '0', label: t('orders.comm0') },
                { value: '1', label: t('orders.comm1') },
                { value: '2', label: t('orders.comm2') },
                { value: '3', label: t('orders.comm3') },
              ]}
              className="h-9 text-xs"
            />
            <Input
              type="date"
              value={startDate}
              onChange={(e) => {
                setStartDate(e.target.value);
                setPage(1);
              }}
              className="h-9 text-xs"
            />
            <Input
              type="date"
              value={endDate}
              onChange={(e) => {
                setEndDate(e.target.value);
                setPage(1);
              }}
              className="h-9 text-xs"
            />
            {hasFilters ? (
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setUserIdFilter('');
                  setStatusFilter('');
                  setTypeFilter('');
                  setCommFilter('');
                  setStartDate('');
                  setEndDate('');
                  setPage(1);
                }}
                leftIcon={<RotateCcw className="h-3.5 w-3.5" />}
              >
                {t('common.clear')}
              </Button>
            ) : null}
          </div>
        }
      />

      {/* Order Detail Modal */}
      <Modal
        open={Boolean(detailId)}
        onClose={() => setDetailId(null)}
        title={detailId ? t('orders.detailTitle', { tradeNo: detailId }) : t('orders.detailFallback')}
        size="lg"
      >
        {detailQuery.isLoading ? (
          <div className="flex h-48 items-center justify-center">
            <Spinner />
          </div>
        ) : d ? (
          <div className="space-y-4 text-xs">
            <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
              <div className="space-y-2 rounded-xl border border-[var(--border-default)] p-3.5">
                <div className="font-semibold text-[var(--ink-primary)]">{t('orders.basicInfo')}</div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.user')}</span>
                  <span className="font-medium">{d.user_email || `#${d.user_id}`}</span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.planPeriod')}</span>
                  <span>
                    {d.plan_name || `#${d.plan_id}`} ({periodLabel(d.period)})
                  </span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.gateway')}</span>
                  <span>{d.payment_name || '—'}</span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.callbackRef')}</span>
                  <span className="font-mono">{d.callback_no || '—'}</span>
                </div>
              </div>

              <div className="space-y-2 rounded-xl border border-[var(--border-default)] p-3.5">
                <div className="font-semibold text-[var(--ink-primary)]">{t('orders.financial')}</div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.totalDue')}</span>
                  <span className="font-mono font-bold tabular-nums">
                    {formatCents(d.total_amount, currency)}
                  </span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.handlingFee')}</span>
                  <span className="font-mono tabular-nums">
                    {formatCents(d.handling_amount, currency)}
                  </span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.balanceApplied')}</span>
                  <span className="font-mono tabular-nums">
                    {formatCents(d.balance_amount, currency)}
                  </span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.discountSurplus')}</span>
                  <span className="font-mono tabular-nums">
                    {formatCents(d.discount_amount, currency)} /{' '}
                    {formatCents(d.surplus_amount, currency)}
                  </span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.refunded')}</span>
                  <span className="font-mono tabular-nums">
                    {formatCents(d.refund_amount, currency)}
                  </span>
                </div>
              </div>

              <div className="space-y-2 rounded-xl border border-[var(--border-default)] p-3.5">
                <div className="font-semibold text-[var(--ink-primary)]">
                  {t('orders.timestamps')}
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.createdAt')}</span>
                  <span className="tabular-nums">{formatDateTime(d.created_at, dateLocale)}</span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.paidAt')}</span>
                  <span className="tabular-nums">{formatDateTime(d.paid_at, dateLocale)}</span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.updatedAt')}</span>
                  <span className="tabular-nums">{formatDateTime(d.updated_at, dateLocale)}</span>
                </div>
              </div>

              <div className="space-y-2 rounded-xl border border-[var(--border-default)] p-3.5">
                <div className="font-semibold text-[var(--ink-primary)]">
                  {t('orders.referralComm')}
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.referrer')}</span>
                  <span>
                    {d.invite_user_email ||
                      (d.invite_user_id ? `#${d.invite_user_id}` : t('common.none'))}
                  </span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.colCommission')}</span>
                  <span className="font-mono tabular-nums">
                    {formatCents(d.commission_balance, currency)}
                  </span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('orders.actualPayout')}</span>
                  <span className="font-mono tabular-nums">
                    {formatCents(d.actual_commission_balance ?? d.commission_balance, currency)}
                  </span>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ink-muted)]">{t('common.status')}</span>
                  <Badge
                    variant={COMMISSION_STATUS_META[d.commission_status]?.variant ?? 'neutral'}
                    size="sm"
                  >
                    {COMMISSION_STATUS_META[d.commission_status]
                      ? t(COMMISSION_STATUS_META[d.commission_status].key)
                      : String(d.commission_status)}
                  </Badge>
                </div>
              </div>
            </div>
          </div>
        ) : null}
      </Modal>

      {/* Assign Manual Order Modal */}
      <Modal
        open={assignOpen}
        onClose={() => setAssignOpen(false)}
        title={t('orders.assignTitle')}
        description={t('orders.assignDesc')}
        size="sm"
        footer={
          <>
            <Button variant="outline" onClick={() => setAssignOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button loading={assignMut.isPending} onClick={() => handleAssignSubmit()}>
              {t('orders.assignSubmit')}
            </Button>
          </>
        }
      >
        <form onSubmit={handleAssignSubmit} className="space-y-4">
          <Input
            label={t('orders.userEmail')}
            type="email"
            required
            value={assignEmail}
            error={assignErrors.email}
            onChange={(e) => {
              setAssignEmail(e.target.value);
              setAssignErrors((prev) => ({ ...prev, email: '' }));
            }}
            placeholder="user@example.com"
          />
          <Select
            label={t('orders.plan')}
            required
            value={assignPlanId}
            error={assignErrors.planId}
            onChange={(e) => {
              const nextId = e.target.value;
              setAssignPlanId(nextId);
              const plan = (plansQuery.data ?? []).find((p) => String(p.id) === nextId);
              const priceCents = plan?.prices?.[assignPeriod];
              if (typeof priceCents === 'number') {
                setAssignAmount(centsToMajorInput(priceCents));
              }
              setAssignErrors((prev) => ({ ...prev, planId: '' }));
            }}
            options={(plansQuery.data ?? []).map((p) => ({
              value: String(p.id),
              label: `#${p.id} ${p.name}`,
            }))}
          />
          <Select
            label={t('orders.period')}
            value={assignPeriod}
            onChange={(e) => {
              const nextPeriod = e.target.value as PeriodKey;
              setAssignPeriod(nextPeriod);
              const plan = (plansQuery.data ?? []).find((p) => String(p.id) === assignPlanId);
              const priceCents = plan?.prices?.[nextPeriod];
              if (typeof priceCents === 'number') {
                setAssignAmount(centsToMajorInput(priceCents));
              }
            }}
            options={ALL_PERIOD_KEYS.map((p) => ({ value: p, label: periodLabel(p) }))}
          />
          <Input
            label={t('orders.totalAmount', { currency })}
            type="number"
            step="0.01"
            min={0}
            required
            value={assignAmount}
            error={assignErrors.amount}
            onChange={(e) => {
              setAssignAmount(e.target.value);
              setAssignErrors((prev) => ({ ...prev, amount: '' }));
            }}
            placeholder="19.99"
          />
          <button type="submit" className="hidden" aria-hidden="true" />
        </form>
      </Modal>

      {/* Mark Paid Modal */}
      <Modal
        open={Boolean(markPaidTarget)}
        onClose={() => setMarkPaidTarget(null)}
        title={t('orders.markPaidTitle')}
        description={t('orders.markPaidDesc', { tradeNo: markPaidTarget?.trade_no ?? '' })}
        size="sm"
        footer={
          <>
            <Button variant="outline" onClick={() => setMarkPaidTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={paidMut.isPending}
              onClick={() =>
                markPaidTarget &&
                paidMut.mutate({
                  tradeNo: markPaidTarget.trade_no,
                  cb: callbackNoInput.trim() || undefined,
                })
              }
            >
              {t('orders.confirmPayment')}
            </Button>
          </>
        }
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (markPaidTarget && !paidMut.isPending) {
              paidMut.mutate({
                tradeNo: markPaidTarget.trade_no,
                cb: callbackNoInput.trim() || undefined,
              });
            }
          }}
        >
          <Input
            label={t('orders.callbackInput')}
            value={callbackNoInput}
            onChange={(e) => setCallbackNoInput(e.target.value)}
            placeholder="manual_settlement_ref"
          />
          <button type="submit" className="hidden" aria-hidden="true" />
        </form>
      </Modal>

      <ConfirmDialog
        open={Boolean(cancelTarget)}
        onClose={() => setCancelTarget(null)}
        onConfirm={() => {
          if (cancelTarget) cancelMut.mutate(cancelTarget.trade_no);
        }}
        title={t('orders.cancelTitle')}
        description={t('orders.cancelDesc', { tradeNo: cancelTarget?.trade_no ?? '' })}
        confirmLabel={t('orders.cancelOrder')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={cancelMut.isPending}
      />
    </div>
  );
}
