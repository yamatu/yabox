import { useEffect, useMemo, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Check,
  CheckCircle2,
  Clock,
  CreditCard,
  ExternalLink,
  ShoppingBag,
  XCircle,
} from 'lucide-react';
import { toast } from 'sonner';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import {
  cancelOrder,
  getGateways,
  getOrderDetail,
  getOrders,
  getOrderState,
  payOrder,
} from '@/api/portal';
import { ApiError } from '@/api/client';
import {
  Badge,
  Button,
  ConfirmDialog,
  DataTable,
  Drawer,
  PageLoader,
  QRCodeModal,
  Spinner,
  Tabs,
  formatCents,
  formatDateTime,
  type BadgeVariant,
  type DataTableColumn,
} from '@/components/ui';
import { sanitizeSafeUrl } from '@/features/auth/redirect';
import type { OrderStatus } from '@/types/common';
import type { OrderDTO } from '@/types/portal';

function getOrderStatusVariant(status: OrderStatus): BadgeVariant {
  switch (status) {
    case 0:
      return 'warning';
    case 1:
      return 'info';
    case 2:
      return 'neutral';
    case 3:
      return 'success';
    case 4:
      return 'primary';
  }
}

function OrderProgressStepper({ status }: { status: OrderStatus }) {
  const { t } = useT();
  if (status === 2) return null;

  const currentStep = status === 0 ? 0 : status === 1 ? 1 : 2;
  const steps = [
    { key: 'pending', label: t('orders.stepPending') },
    { key: 'processing', label: t('orders.stepProcessing') },
    { key: 'completed', label: t('orders.stepCompleted') },
  ];

  return (
    <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 px-4 py-3.5">
      <div className="flex items-center justify-between gap-2">
        {steps.map((step, idx) => {
          const done = idx < currentStep || currentStep === 2;
          const active = idx === currentStep && currentStep < 2;
          return (
            <div key={step.key} className="flex flex-1 items-center gap-2 last:flex-none">
              <div className="flex items-center gap-2">
                <div
                  className={cn(
                    'flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold transition-colors',
                    done
                      ? 'bg-emerald-500 text-white'
                      : active
                        ? 'bg-[var(--accent-primary)] text-white'
                        : 'border border-[var(--border-strong)] bg-[var(--surface-card)] text-[var(--ink-muted)]',
                  )}
                >
                  {done ? (
                    <Check className="h-3.5 w-3.5" />
                  ) : active && idx === 1 ? (
                    <Spinner size="xs" className="text-white" />
                  ) : (
                    idx + 1
                  )}
                </div>
                <span
                  className={cn(
                    'text-xs font-medium whitespace-nowrap',
                    done || active ? 'text-[var(--ink-primary)]' : 'text-[var(--ink-muted)]',
                  )}
                >
                  {step.label}
                </span>
              </div>
              {idx < steps.length - 1 ? (
                <div
                  className={cn(
                    'mx-1 h-[2px] flex-1 rounded-full',
                    idx < currentStep ? 'bg-emerald-500' : 'bg-[var(--border-default)]',
                  )}
                />
              ) : null}
            </div>
          );
        })}
      </div>
    </div>
  );
}

export function OrdersPage() {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const { tradeNo: routeTradeNo } = useParams<{ tradeNo?: string }>();
  const queryClient = useQueryClient();
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);
  const currencySymbol = bootstrap?.brand?.currency_symbol || '$';

  const [statusFilter, setStatusFilter] = useState<'all' | '0' | '1' | '3' | '2'>('all');
  const [page, setPage] = useState(1);
  const [activeTradeNo, setActiveTradeNo] = useState<string | null>(routeTradeNo ?? null);
  const [selectedGatewayId, setSelectedGatewayId] = useState<number | null>(null);
  const [paying, setPaying] = useState(false);
  const [qrPayload, setQrPayload] = useState<string | null>(null);
  const [redirectUrl, setRedirectUrl] = useState<string | null>(null);
  const [cancelTarget, setCancelTarget] = useState<string | null>(null);
  const [cancelling, setCancelling] = useState(false);

  useEffect(() => {
    if (routeTradeNo) {
      setActiveTradeNo(routeTradeNo);
    }
  }, [routeTradeNo]);

  const ordersQuery = useQuery({
    queryKey: ['portal', 'orders', statusFilter, page],
    queryFn: () =>
      getOrders({
        status: statusFilter === 'all' ? '' : (Number(statusFilter) as OrderStatus),
        page,
        per_page: 15,
      }),
  });

  const detailQuery = useQuery({
    queryKey: ['portal', 'order', activeTradeNo],
    queryFn: () => getOrderDetail(activeTradeNo!),
    enabled: Boolean(activeTradeNo),
  });

  const gatewaysQuery = useQuery({
    queryKey: ['portal', 'gateways'],
    queryFn: getGateways,
    enabled: Boolean(activeTradeNo),
  });

  const orderDetail = detailQuery.data;
  const gateways = gatewaysQuery.data ?? [];

  useEffect(() => {
    if (gateways.length > 0 && selectedGatewayId === null) {
      setSelectedGatewayId(gateways[0].id);
    }
  }, [gateways, selectedGatewayId]);

  const shouldPoll = Boolean(
    activeTradeNo && orderDetail && (orderDetail.status === 0 || orderDetail.status === 1),
  );

  // 1.5s status polling while order is pending/processing
  const statePollQuery = useQuery({
    queryKey: ['portal', 'order-state', activeTradeNo],
    queryFn: () => getOrderState(activeTradeNo!),
    enabled: shouldPoll,
    refetchInterval: 1500,
  });

  useEffect(() => {
    const polled = statePollQuery.data;
    if (!polled || !orderDetail) return;
    if (polled.status !== orderDetail.status) {
      void queryClient.invalidateQueries({ queryKey: ['portal', 'order', activeTradeNo] });
      void queryClient.invalidateQueries({ queryKey: ['portal', 'orders'] });
      void queryClient.invalidateQueries({ queryKey: ['portal', 'summary'] });
      void queryClient.invalidateQueries({ queryKey: ['portal', 'access'] });
      void refreshProfile();
      if (polled.status === 3) {
        setQrPayload(null);
        setRedirectUrl(null);
        toast.success(t('orders.paidSuccess'));
      }
    }
  }, [statePollQuery.data, orderDetail, activeTradeNo, queryClient, refreshProfile, t]);

  const selectedGateway = useMemo(
    () => gateways.find((g) => g.id === selectedGatewayId) ?? null,
    [gateways, selectedGatewayId],
  );

  const computedFeeCents = useMemo(() => {
    if (!orderDetail || !selectedGateway || orderDetail.total_amount <= 0) return 0;
    const pctFee = Math.round(
      (orderDetail.total_amount * (selectedGateway.handling_fee_percent || 0)) / 100,
    );
    return pctFee + (selectedGateway.handling_fee_fixed || 0);
  }, [orderDetail, selectedGateway]);

  const payableWithFee = (orderDetail?.total_amount ?? 0) + computedFeeCents;

  const openOrder = (tradeNo: string) => {
    setActiveTradeNo(tradeNo);
    setQrPayload(null);
    setRedirectUrl(null);
  };

  const closeDrawer = () => {
    setActiveTradeNo(null);
    setQrPayload(null);
    setRedirectUrl(null);
    if (routeTradeNo) {
      navigate('/orders', { replace: true });
    }
  };

  const handleCheckout = async () => {
    if (!orderDetail) return;
    const gwId = orderDetail.total_amount > 0 ? selectedGatewayId : selectedGatewayId ?? 0;
    if (orderDetail.total_amount > 0 && !gwId) {
      toast.error(t('orders.noGateways'));
      return;
    }

    setPaying(true);
    try {
      const res = await payOrder(orderDetail.trade_no, { gateway_id: gwId ?? 0 });
      if (res.mode === 'settled' || res.payload === true) {
        toast.success(t('orders.settledInstant'));
        await Promise.all([
          queryClient.invalidateQueries({ queryKey: ['portal', 'order', orderDetail.trade_no] }),
          queryClient.invalidateQueries({ queryKey: ['portal', 'orders'] }),
          queryClient.invalidateQueries({ queryKey: ['portal', 'access'] }),
          queryClient.invalidateQueries({ queryKey: ['portal', 'summary'] }),
          refreshProfile(),
        ]);
      } else if (res.mode === 'qr' && typeof res.payload === 'string') {
        setQrPayload(res.payload);
      } else if (res.mode === 'redirect' && typeof res.payload === 'string') {
        const safePayUrl = sanitizeSafeUrl(res.payload);
        if (!safePayUrl || (!safePayUrl.startsWith('https://') && !safePayUrl.startsWith('http://'))) {
          toast.error(t('common.errorGeneric'));
          return;
        }
        setRedirectUrl(safePayUrl);
        toast.info(t('orders.redirectingNotice'));
        window.location.href = safePayUrl;
      }
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setPaying(false);
    }
  };

  const handleConfirmCancel = async () => {
    if (!cancelTarget) return;
    setCancelling(true);
    try {
      await cancelOrder(cancelTarget);
      toast.success(t('orders.cancelSuccess'));
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['portal', 'orders'] }),
        queryClient.invalidateQueries({ queryKey: ['portal', 'order', cancelTarget] }),
        queryClient.invalidateQueries({ queryKey: ['portal', 'summary'] }),
        refreshProfile(),
      ]);
      setCancelTarget(null);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setCancelling(false);
    }
  };

  const columns: DataTableColumn<OrderDTO>[] = [
    {
      key: 'trade_no',
      header: t('orders.tradeNo'),
      render: (row) => (
        <button
          type="button"
          onClick={() => openOrder(row.trade_no)}
          className="font-mono text-xs font-medium text-[var(--accent-primary)] hover:underline cursor-pointer"
        >
          {row.trade_no}
        </button>
      ),
    },
    {
      key: 'plan',
      header: t('orders.plan'),
      render: (row) => (
        <div>
          <div className="font-medium text-[var(--ink-primary)]">
            {row.plan?.name || row.plan_name || `#${row.plan_id}`}
          </div>
          <div className="text-xs text-[var(--ink-muted)]">{t(`orderType.${row.type}`)}</div>
        </div>
      ),
    },
    {
      key: 'period',
      header: t('orders.period'),
      render: (row) => <Badge variant="neutral">{t(`period.${row.period}`)}</Badge>,
    },
    {
      key: 'total_amount',
      header: t('orders.amount'),
      align: 'right',
      render: (row) => (
        <span className="font-semibold text-[var(--ink-primary)] tabular-nums">
          {formatCents(row.total_amount, currencySymbol)}
        </span>
      ),
    },
    {
      key: 'status',
      header: t('common.status'),
      render: (row) => (
        <Badge variant={getOrderStatusVariant(row.status)} dot>
          {t(`orderStatus.${row.status}`)}
        </Badge>
      ),
    },
    {
      key: 'created_at',
      header: t('common.createdAt'),
      render: (row) => (
        <span className="text-xs text-[var(--ink-muted)] tabular-nums">
          {formatDateTime(row.created_at, locale)}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (row) => (
        <div className="inline-flex items-center gap-1.5">
          <Button
            size="sm"
            variant={row.status === 0 ? 'primary' : 'outline'}
            onClick={() => openOrder(row.trade_no)}
          >
            {row.status === 0 ? t('dashboard.payNow') : t('orders.viewDetails')}
          </Button>
          {row.status === 0 ? (
            <Button
              size="sm"
              variant="ghost"
              className="text-rose-600 hover:bg-rose-500/10 hover:text-rose-600 dark:text-rose-400"
              onClick={() => setCancelTarget(row.trade_no)}
            >
              {t('common.cancel')}
            </Button>
          ) : null}
        </div>
      ),
    },
  ];

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ink-primary)]">
            {t('orders.title')}
          </h1>
          <p className="mt-1 text-sm text-[var(--ink-muted)]">{t('orders.subtitle')}</p>
        </div>

        <Tabs
          value={statusFilter}
          onChange={(v) => {
            setStatusFilter(v);
            setPage(1);
          }}
          items={[
            { key: 'all', label: t('common.all') },
            { key: '0', label: t('orderStatus.0') },
            { key: '1', label: t('orderStatus.1') },
            { key: '3', label: t('orderStatus.3') },
            { key: '2', label: t('orderStatus.2') },
          ]}
        />
      </div>

      <DataTable
        data={ordersQuery.data?.items ?? []}
        columns={columns}
        rowKey={(r) => r.trade_no}
        loading={ordersQuery.isLoading}
        emptyTitle={t('orders.noOrders')}
        emptyDescription={t('orders.noOrdersDesc')}
        emptyAction={
          statusFilter !== 'all' ? (
            <Button variant="outline" size="sm" onClick={() => setStatusFilter('all')}>
              {t('common.clearFilters')}
            </Button>
          ) : (
            <Link to="/plans">
              <Button variant="primary" leftIcon={<ShoppingBag className="h-4 w-4" />}>
                {t('orders.browsePlans')}
              </Button>
            </Link>
          )
        }
        pagination={
          ordersQuery.data?.meta
            ? {
                page: ordersQuery.data.meta.page,
                perPage: ordersQuery.data.meta.per_page,
                total: ordersQuery.data.meta.total,
                onPageChange: setPage,
              }
            : undefined
        }
      />

      {/* Order Cashier Drawer */}
      <Drawer
        open={Boolean(activeTradeNo)}
        onClose={closeDrawer}
        title={t('orders.cashierTitle')}
        description={activeTradeNo ?? undefined}
        size="lg"
      >
        {detailQuery.isLoading || !orderDetail ? (
          <PageLoader label={t('common.loading')} />
        ) : (
          <div className="space-y-5">
            {/* Step Progress Indicator */}
            <OrderProgressStepper status={orderDetail.status} />

            {/* Status Banner */}
            {orderDetail.status === 3 ? (
              <div className="flex items-start gap-3 rounded-xl border border-emerald-500/25 bg-emerald-500/[0.06] p-4 text-emerald-700 dark:text-emerald-300">
                <CheckCircle2 className="mt-0.5 h-5 w-5 shrink-0" />
                <div className="flex-1">
                  <div className="font-semibold">{t('orders.orderCompleted')}</div>
                  <p className="mt-0.5 text-xs">{t('orders.orderCompletedDesc')}</p>
                  <div className="mt-3 flex flex-wrap gap-2">
                    <Link to="/dashboard" onClick={closeDrawer}>
                      <Button size="sm" variant="primary">
                        {t('nav.dashboard')}
                      </Button>
                    </Link>
                    <Link to="/knowledge" onClick={closeDrawer}>
                      <Button size="sm" variant="outline">
                        {t('dashboard.viewTutorial')}
                      </Button>
                    </Link>
                  </div>
                </div>
              </div>
            ) : orderDetail.status === 2 ? (
              <div className="flex items-start gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/60 p-4 text-[var(--ink-secondary)]">
                <XCircle className="mt-0.5 h-5 w-5 shrink-0" />
                <div>
                  <div className="font-semibold text-[var(--ink-primary)]">
                    {t('orders.orderCancelled')}
                  </div>
                  <p className="mt-0.5 text-xs">{t('orders.orderCancelledDesc')}</p>
                </div>
              </div>
            ) : orderDetail.status === 1 ? (
              <div className="flex items-start gap-3 rounded-xl border border-sky-500/25 bg-sky-500/[0.06] p-4 text-sky-700 dark:text-sky-300">
                <Spinner size="sm" className="mt-0.5 shrink-0" />
                <div>
                  <div className="font-semibold">{t('orders.orderProcessing')}</div>
                  <p className="mt-0.5 text-xs">{t('orders.orderProcessingDesc')}</p>
                </div>
              </div>
            ) : (
              <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-500/25 bg-amber-500/[0.06] px-4 py-3 text-xs text-amber-800 dark:text-amber-300">
                <span className="inline-flex items-center gap-2 font-medium">
                  <Clock className="h-4 w-4 shrink-0" />
                  <span>{t('orders.waitingPayment')}</span>
                  <span className="hidden text-[11px] opacity-80 sm:inline">
                    · {t('orders.pollingStatus')}
                  </span>
                </span>
                <Button
                  size="sm"
                  variant="ghost"
                  className="text-rose-600 hover:bg-rose-500/10 dark:text-rose-400"
                  onClick={() => setCancelTarget(orderDetail.trade_no)}
                >
                  {t('orders.cancelOrder')}
                </Button>
              </div>
            )}

            {/* Product Info */}
            <div className="space-y-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4">
              <div className="text-xs font-semibold tracking-wider text-[var(--ink-muted)] uppercase">
                {t('orders.productInfo')}
              </div>
              <div className="flex justify-between text-sm">
                <span className="text-[var(--ink-secondary)]">{t('orders.plan')}</span>
                <span className="font-medium text-[var(--ink-primary)]">
                  {orderDetail.plan?.name || orderDetail.plan_name || `#${orderDetail.plan_id}`}
                </span>
              </div>
              <div className="flex justify-between text-sm">
                <span className="text-[var(--ink-secondary)]">{t('orders.period')}</span>
                <span>{t(`period.${orderDetail.period}`)}</span>
              </div>
              {orderDetail.plan?.transfer_enable ? (
                <div className="flex justify-between text-sm tabular-nums">
                  <span className="text-[var(--ink-secondary)]">{t('dashboard.trafficTotal')}</span>
                  <span>{orderDetail.plan.transfer_enable} GB</span>
                </div>
              ) : null}
            </div>

            {/* Order Info Breakdown */}
            <div className="space-y-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4 text-sm">
              <div className="text-xs font-semibold tracking-wider text-[var(--ink-muted)] uppercase">
                {t('orders.orderInfo')}
              </div>
              <div className="flex justify-between">
                <span className="text-[var(--ink-secondary)]">{t('orders.tradeNo')}</span>
                <span className="font-mono text-xs">{orderDetail.trade_no}</span>
              </div>
              <div className="flex justify-between">
                <span className="text-[var(--ink-secondary)]">{t('common.createdAt')}</span>
                <span className="text-xs tabular-nums">
                  {formatDateTime(orderDetail.created_at, locale)}
                </span>
              </div>
              {(orderDetail.discount_amount ?? 0) > 0 ? (
                <div className="flex justify-between text-emerald-600 dark:text-emerald-400 tabular-nums">
                  <span>{t('orders.discountAmount')}</span>
                  <span>-{formatCents(orderDetail.discount_amount, currencySymbol)}</span>
                </div>
              ) : null}
              {(orderDetail.surplus_amount ?? 0) > 0 ? (
                <div className="flex justify-between text-emerald-600 dark:text-emerald-400 tabular-nums">
                  <span>{t('orders.surplusAmount')}</span>
                  <span>-{formatCents(orderDetail.surplus_amount, currencySymbol)}</span>
                </div>
              ) : null}
              {(orderDetail.balance_amount ?? 0) > 0 ? (
                <div className="flex justify-between tabular-nums">
                  <span className="text-[var(--ink-secondary)]">{t('orders.balanceAmount')}</span>
                  <span>-{formatCents(orderDetail.balance_amount, currencySymbol)}</span>
                </div>
              ) : null}
              {(orderDetail.refund_amount ?? 0) > 0 ? (
                <div className="flex justify-between tabular-nums">
                  <span className="text-[var(--ink-secondary)]">{t('orders.refundAmount')}</span>
                  <span>{formatCents(orderDetail.refund_amount, currencySymbol)}</span>
                </div>
              ) : null}
              {orderDetail.status === 0 && computedFeeCents > 0 ? (
                <div className="flex justify-between tabular-nums">
                  <span className="text-[var(--ink-secondary)]">{t('orders.handlingFee')}</span>
                  <span>+{formatCents(computedFeeCents, currencySymbol)}</span>
                </div>
              ) : (orderDetail.handling_amount ?? 0) > 0 ? (
                <div className="flex justify-between tabular-nums">
                  <span className="text-[var(--ink-secondary)]">{t('orders.handlingFee')}</span>
                  <span>+{formatCents(orderDetail.handling_amount, currencySymbol)}</span>
                </div>
              ) : null}
              <div className="flex justify-between border-t border-[var(--border-default)] pt-2.5 text-base font-semibold">
                <span>{t('orders.payableTotal')}</span>
                <span className="text-[var(--ink-primary)] tabular-nums">
                  {formatCents(
                    orderDetail.status === 0 ? payableWithFee : orderDetail.total_amount,
                    currencySymbol,
                  )}
                </span>
              </div>
            </div>

            {/* Payment Methods (only when Pending) */}
            {orderDetail.status === 0 ? (
              <div className="space-y-3">
                {orderDetail.total_amount > 0 ? (
                  <>
                    <div className="text-[13px] font-medium text-[var(--ink-primary)]">
                      {t('orders.paymentMethod')}
                    </div>
                    {gateways.length === 0 ? (
                      <div className="rounded-xl border border-dashed border-[var(--border-default)] p-4 text-center text-xs text-[var(--ink-muted)]">
                        {t('orders.noGateways')}
                      </div>
                    ) : (
                      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                        {gateways.map((gw) => {
                          const active = selectedGatewayId === gw.id;
                          const hasFee =
                            (gw.handling_fee_percent || 0) > 0 || (gw.handling_fee_fixed || 0) > 0;
                          const feeParts: string[] = [];
                          if (gw.handling_fee_percent) feeParts.push(`${gw.handling_fee_percent}%`);
                          if (gw.handling_fee_fixed) {
                            feeParts.push(formatCents(gw.handling_fee_fixed, currencySymbol));
                          }
                          return (
                            <button
                              key={gw.id}
                              type="button"
                              onClick={() => setSelectedGatewayId(gw.id)}
                              className={cn(
                                'flex items-center gap-3 rounded-xl border px-3.5 py-3 text-left transition-all duration-150 cursor-pointer',
                                active
                                  ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)]/70 ring-1 ring-[var(--accent-primary)]/30'
                                  : 'border-[var(--border-default)] bg-[var(--surface-card)] hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]/40',
                              )}
                            >
                              {gw.icon ? (
                                <img
                                  src={gw.icon}
                                  alt={gw.name}
                                  className="h-8 w-8 shrink-0 rounded-lg border border-[var(--border-subtle)] bg-white object-contain p-1"
                                />
                              ) : (
                                <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-subtle)] text-[var(--ink-secondary)]">
                                  <CreditCard className="h-4 w-4" />
                                </div>
                              )}
                              <div className="min-w-0 flex-1">
                                <div className="truncate text-sm font-medium text-[var(--ink-primary)]">
                                  {gw.name}
                                </div>
                                <div
                                  className={cn(
                                    'text-[11px] tabular-nums',
                                    hasFee
                                      ? 'text-[var(--ink-muted)]'
                                      : 'text-emerald-600 dark:text-emerald-400',
                                  )}
                                >
                                  {hasFee
                                    ? t('orders.feeDetail', { fee: `+${feeParts.join(' + ')}` })
                                    : t('orders.feeFree')}
                                </div>
                              </div>
                              <div
                                className={cn(
                                  'flex h-5 w-5 shrink-0 items-center justify-center rounded-full border transition-colors',
                                  active
                                    ? 'border-[var(--accent-primary)] bg-[var(--accent-primary)] text-white'
                                    : 'border-[var(--border-strong)]',
                                )}
                              >
                                {active ? <Check className="h-3 w-3" /> : null}
                              </div>
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </>
                ) : null}

                {redirectUrl ? (
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-sky-500/25 bg-sky-500/[0.06] px-3.5 py-2.5 text-xs text-sky-800 dark:text-sky-300">
                    <span>{t('orders.redirectingNotice')}</span>
                    <a href={redirectUrl} target="_blank" rel="noopener noreferrer">
                      <Button
                        size="sm"
                        variant="outline"
                        rightIcon={<ExternalLink className="h-3.5 w-3.5" />}
                      >
                        {t('orders.openPaymentPage')}
                      </Button>
                    </a>
                  </div>
                ) : null}

                <Button
                  variant="primary"
                  size="lg"
                  className="w-full tabular-nums"
                  loading={paying}
                  disabled={orderDetail.total_amount > 0 && gateways.length === 0}
                  onClick={handleCheckout}
                  rightIcon={<ExternalLink className="h-4 w-4" />}
                >
                  {t('orders.checkoutBtn')} · {formatCents(payableWithFee, currencySymbol)}
                </Button>
              </div>
            ) : null}
          </div>
        )}
      </Drawer>

      {/* Payment QR Code Modal */}
      <QRCodeModal
        open={Boolean(qrPayload)}
        onClose={() => setQrPayload(null)}
        title={t('orders.qrModalTitle')}
        description={t('orders.qrModalHint')}
        value={qrPayload ?? ''}
        copyLabel={t('common.copy')}
        fileName={`order-${activeTradeNo ?? 'payment'}-qr`}
      />

      {/* Cancel Order Confirm */}
      <ConfirmDialog
        open={Boolean(cancelTarget)}
        onClose={() => setCancelTarget(null)}
        onConfirm={handleConfirmCancel}
        title={t('orders.cancelOrder')}
        description={t('orders.cancelConfirm')}
        confirmLabel={t('common.confirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={cancelling}
      />
    </div>
  );
}
