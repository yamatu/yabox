import { useEffect, useMemo, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  ArrowRight,
  Check,
  Gauge,
  HardDrive,
  Smartphone,
  Sparkles,
  Tag,
  Wallet,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import {
  cancelOrder,
  createOrder,
  getOrders,
  getPortalPlans,
  getUserAccess,
  verifyVoucher,
} from '@/api/portal';
import { ApiError } from '@/api/client';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardFooter,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  EmptyState,
  Input,
  MarkdownView,
  Modal,
  PageLoader,
  Tabs,
  formatCents,
  getLowestPriceCents,
} from '@/components/ui';
import {
  ALL_PERIOD_KEYS,
  RECURRING_PERIOD_KEYS,
  type PeriodKey,
} from '@/types/common';
import type {
  PlanDTO,
  PlanFeatureItem,
  VoucherVerifyResponse,
} from '@/types/portal';

const PERIOD_MONTHS: Partial<Record<PeriodKey, number>> = {
  monthly: 1,
  quarterly: 3,
  half_yearly: 6,
  yearly: 12,
  two_yearly: 24,
  three_yearly: 36,
};

function parsePlanFeatures(content: string | null): PlanFeatureItem[] | null {
  if (!content) return null;
  const trimmed = content.trim();
  if (!trimmed.startsWith('[')) return null;
  try {
    const parsed = JSON.parse(trimmed) as unknown;
    if (
      Array.isArray(parsed) &&
      parsed.every(
        (item) =>
          typeof item === 'object' &&
          item !== null &&
          'feature' in item &&
          typeof (item as PlanFeatureItem).feature === 'string',
      )
    ) {
      return parsed as PlanFeatureItem[];
    }
    return null;
  } catch {
    return null;
  }
}

export function PlansPage() {
  const { t } = useT();
  const navigate = useNavigate();
  const { planId } = useParams<{ planId?: string }>();
  const queryClient = useQueryClient();
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const profile = useSessionStore((s) => s.profile);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);
  const currencySymbol = bootstrap?.brand?.currency_symbol || '$';

  const [filterTab, setFilterTab] = useState<'all' | 'recurring' | 'onetime'>('all');
  const [selectedPlan, setSelectedPlan] = useState<PlanDTO | null>(null);
  const [selectedPeriod, setSelectedPeriod] = useState<PeriodKey>('monthly');
  const [voucherInput, setVoucherInput] = useState('');
  const [appliedVoucher, setAppliedVoucher] = useState<VoucherVerifyResponse | null>(null);
  const [verifyingVoucher, setVerifyingVoucher] = useState(false);
  const [submittingOrder, setSubmittingOrder] = useState(false);
  const [cancelPendingTarget, setCancelPendingTarget] = useState<string | null>(null);
  const [cancellingPending, setCancellingPending] = useState(false);

  const plansQuery = useQuery({
    queryKey: ['portal', 'plans'],
    queryFn: getPortalPlans,
  });

  const accessQuery = useQuery({
    queryKey: ['portal', 'access'],
    queryFn: getUserAccess,
  });

  const pendingOrdersQuery = useQuery({
    queryKey: ['portal', 'orders', 'pending'],
    queryFn: () => getOrders({ status: 0, page: 1, per_page: 5 }),
  });

  const plans = plansQuery.data ?? [];
  const access = accessQuery.data;
  const pendingOrders = pendingOrdersQuery.data?.items ?? [];
  const latestPendingOrder = pendingOrders[0] ?? null;
  const hasPendingOrder = pendingOrders.length > 0;
  const walletBalanceCents = Math.max(0, profile?.balance ?? 0);

  const getAvailablePeriods = (plan: PlanDTO): PeriodKey[] =>
    ALL_PERIOD_KEYS.filter(
      (key) => typeof plan.prices?.[key] === 'number' && (plan.prices[key] as number) >= 0,
    );

  const openCheckout = (plan: PlanDTO) => {
    const periods = getAvailablePeriods(plan);
    setSelectedPlan(plan);
    setSelectedPeriod(periods[0] ?? 'monthly');
    setVoucherInput('');
    setAppliedVoucher(null);
  };

  // Auto-open checkout if navigated to /plans/:planId
  useEffect(() => {
    if (!planId || plans.length === 0) return;
    const match = plans.find((p) => String(p.id) === planId);
    if (match && selectedPlan?.id !== match.id) {
      openCheckout(match);
    }
  }, [planId, plans]);

  const filteredPlans = useMemo(() => {
    return plans.filter((plan) => {
      if (filterTab === 'all') return true;
      if (filterTab === 'recurring') {
        return RECURRING_PERIOD_KEYS.some(
          (k) => typeof plan.prices?.[k] === 'number' && (plan.prices[k] as number) >= 0,
        );
      }
      return typeof plan.prices?.onetime === 'number' && plan.prices.onetime >= 0;
    });
  }, [plans, filterTab]);

  const subtotalCents = useMemo(() => {
    if (!selectedPlan) return 0;
    const raw = selectedPlan.prices?.[selectedPeriod];
    return typeof raw === 'number' ? raw : 0;
  }, [selectedPlan, selectedPeriod]);

  const discountCents = useMemo(() => {
    if (!appliedVoucher) return 0;
    if (typeof appliedVoucher.discount_preview_cents === 'number') {
      return Math.min(subtotalCents, Math.max(0, appliedVoucher.discount_preview_cents));
    }
    if (appliedVoucher.type === 1) {
      return Math.min(subtotalCents, Math.max(0, appliedVoucher.value));
    }
    return Math.min(subtotalCents, Math.round((subtotalCents * appliedVoucher.value) / 100));
  }, [appliedVoucher, subtotalCents]);

  const afterVoucherCents = Math.max(0, subtotalCents - discountCents);
  const estimatedBalanceDeduction = Math.min(afterVoucherCents, walletBalanceCents);
  const estimatedPayableCents = Math.max(0, afterVoucherCents - estimatedBalanceDeduction);

  const handleVerifyVoucher = async () => {
    if (!selectedPlan || !voucherInput.trim()) return;
    setVerifyingVoucher(true);
    try {
      const res = await verifyVoucher({
        code: voucherInput.trim(),
        plan_id: selectedPlan.id,
        period: selectedPeriod,
      });
      setAppliedVoucher(res);
      toast.success(t('plans.voucherApplied', { name: res.name }));
    } catch (err) {
      setAppliedVoucher(null);
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setVerifyingVoucher(false);
    }
  };

  const handlePlaceOrder = async () => {
    if (!selectedPlan) return;
    setSubmittingOrder(true);
    try {
      const order = await createOrder({
        plan_id: selectedPlan.id,
        period: selectedPeriod,
        voucher_code: appliedVoucher?.code,
      });
      await queryClient.invalidateQueries({ queryKey: ['portal', 'orders'] });
      await queryClient.invalidateQueries({ queryKey: ['portal', 'summary'] });
      setSelectedPlan(null);
      navigate(`/orders/${encodeURIComponent(order.trade_no)}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setSubmittingOrder(false);
    }
  };

  const handleConfirmCancelOldOrder = async () => {
    if (!cancelPendingTarget) return;
    setCancellingPending(true);
    try {
      await cancelOrder(cancelPendingTarget);
      toast.success(t('orders.cancelSuccess'));
      setCancelPendingTarget(null);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['portal', 'orders'] }),
        queryClient.invalidateQueries({ queryKey: ['portal', 'summary'] }),
        refreshProfile(),
      ]);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setCancellingPending(false);
    }
  };

  const renderPendingOrderBanner = (compact = false) => {
    if (!latestPendingOrder) return null;
    return (
      <div
        className={cn(
          'flex flex-wrap items-center justify-between gap-3 rounded-xl border border-rose-500/25 bg-rose-500/[0.06] text-rose-700 dark:text-rose-300',
          compact ? 'p-3.5 text-xs' : 'px-4 py-3.5 text-sm',
        )}
      >
        <div className="flex min-w-0 items-start gap-2.5">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <div className="min-w-0">
            <div className="font-semibold">{t('plans.pendingOrderTitle')}</div>
            <p className="mt-0.5 text-xs opacity-90">
              {t('plans.pendingBannerDesc', {
                tradeNo: latestPendingOrder.trade_no,
                amount: formatCents(latestPendingOrder.total_amount, currencySymbol),
              })}
            </p>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Link
            to={`/orders/${encodeURIComponent(latestPendingOrder.trade_no)}`}
            onClick={() => setSelectedPlan(null)}
          >
            <Button size="sm" variant="primary" rightIcon={<ArrowRight className="h-3.5 w-3.5" />}>
              {t('plans.continuePayOrder')}
            </Button>
          </Link>
          <Button
            size="sm"
            variant="outline"
            className="border-rose-500/35 text-rose-700 hover:bg-rose-500/10 dark:text-rose-300"
            onClick={() => setCancelPendingTarget(latestPendingOrder.trade_no)}
          >
            {t('plans.cancelOldOrder')}
          </Button>
        </div>
      </div>
    );
  };

  if (plansQuery.isLoading) {
    return <PageLoader label={t('common.loading')} />;
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ink-primary)]">
            {t('plans.title')}
          </h1>
          <p className="mt-1 text-sm text-[var(--ink-muted)]">{t('plans.subtitle')}</p>
        </div>

        <Tabs
          value={filterTab}
          onChange={setFilterTab}
          items={[
            { key: 'all', label: t('plans.filterAll') },
            { key: 'recurring', label: t('plans.filterRecurring') },
            { key: 'onetime', label: t('plans.filterOnetime') },
          ]}
        />
      </div>

      {/* Prominent Pending Order Guidance Banner */}
      {hasPendingOrder ? renderPendingOrderBanner(false) : null}

      {filteredPlans.length === 0 ? (
        <EmptyState
          title={t('plans.noPlans')}
          action={
            filterTab !== 'all' ? (
              <Button variant="outline" size="sm" onClick={() => setFilterTab('all')}>
                {t('plans.filterAll')}
              </Button>
            ) : undefined
          }
        />
      ) : (
        <div className="grid grid-cols-1 gap-5 md:grid-cols-2 xl:grid-cols-3">
          {filteredPlans.map((plan) => {
            const lowest = getLowestPriceCents(plan.prices);
            const features = parsePlanFeatures(plan.content);
            const soldOut =
              plan.capacity_limit !== null &&
              plan.remaining_capacity !== undefined &&
              plan.remaining_capacity !== null &&
              plan.remaining_capacity <= 0;
            const isCurrent = access?.plan_id === plan.id;

            // Compute best monthly equivalent savings if yearly or half_yearly exists alongside monthly
            const monthlyCents = plan.prices?.monthly;
            const yearlyCents = plan.prices?.yearly;
            const yearlySavePct =
              typeof monthlyCents === 'number' &&
              monthlyCents > 0 &&
              typeof yearlyCents === 'number' &&
              yearlyCents > 0
                ? Math.round((1 - yearlyCents / (monthlyCents * 12)) * 100)
                : 0;

            return (
              <Card
                key={plan.id}
                className={cn(
                  'flex flex-col transition-all duration-150 hover:-translate-y-[1px] hover:border-[var(--border-strong)] hover:shadow-[var(--shadow-card-hover)]',
                  isCurrent ? 'border-[var(--accent-primary)]/50 ring-1 ring-[var(--accent-primary)]/20' : '',
                )}
              >
                <CardHeader>
                  <div className="space-y-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <CardTitle className="text-base">{plan.name}</CardTitle>
                      {isCurrent ? (
                        <Badge variant="primary" size="sm" dot>
                          {t('plans.currentPlanBadge')}
                        </Badge>
                      ) : null}
                      {soldOut ? (
                        <Badge variant="danger" size="sm">
                          {t('plans.soldOut')}
                        </Badge>
                      ) : plan.remaining_capacity !== undefined &&
                        plan.remaining_capacity !== null ? (
                        <Badge variant="warning" size="sm">
                          {t('plans.remainingSlots', { count: plan.remaining_capacity })}
                        </Badge>
                      ) : null}
                    </div>

                    {(plan.tags ?? []).length > 0 ? (
                      <div className="flex flex-wrap gap-1.5">
                        {plan.tags.map((tag) => (
                          <Badge key={tag} variant="neutral" size="sm">
                            {tag}
                          </Badge>
                        ))}
                      </div>
                    ) : null}
                  </div>
                </CardHeader>

                <CardContent className="flex-1 space-y-5">
                  {lowest ? (
                    <div className="space-y-1">
                      <div className="flex flex-wrap items-baseline gap-1.5 tabular-nums">
                        <span className="text-3xl font-semibold tracking-tight text-[var(--ink-primary)]">
                          {formatCents(lowest.cents, currencySymbol)}
                        </span>
                        <span className="text-xs text-[var(--ink-muted)]">
                          / {t(`period.${lowest.period}`)}
                        </span>
                        {yearlySavePct >= 5 ? (
                          <Badge variant="success" size="sm" className="ml-auto">
                            <Sparkles className="h-3 w-3" />
                            {t('plans.savePercent', { percent: yearlySavePct })}
                          </Badge>
                        ) : null}
                      </div>
                      {yearlyCents && yearlyCents > 0 ? (
                        <div className="text-xs text-[var(--ink-muted)] tabular-nums">
                          {t('period.yearly')} ·{' '}
                          {t('plans.perMonthApprox', {
                            price: formatCents(Math.round(yearlyCents / 12), currencySymbol),
                          })}
                        </div>
                      ) : null}
                    </div>
                  ) : null}

                  {/* Core Specs Strip */}
                  <div className="flex flex-wrap gap-1.5 text-xs text-[var(--ink-secondary)]">
                    <span className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-subtle)] px-2.5 py-1 tabular-nums">
                      <HardDrive className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                      {t('plans.trafficQuota', { gb: plan.transfer_enable })}
                    </span>
                    <span className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-subtle)] px-2.5 py-1 tabular-nums">
                      <Gauge className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                      {plan.speed_limit ? `${plan.speed_limit} Mbps` : t('plans.unlimitedSpeed')}
                    </span>
                    <span className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-subtle)] px-2.5 py-1 tabular-nums">
                      <Smartphone className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                      {plan.device_limit
                        ? t('plans.deviceLimitValue', { count: plan.device_limit })
                        : t('plans.unlimitedDevices')}
                    </span>
                  </div>

                  {/* Feature List or Markdown Description */}
                  {features ? (
                    <ul className="space-y-2 border-t border-[var(--border-default)] pt-4 text-[13px]">
                      {features.map((item, i) => (
                        <li key={i} className="flex items-start gap-2.5">
                          {item.support ? (
                            <Check className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
                          ) : (
                            <X className="mt-0.5 h-4 w-4 shrink-0 text-[var(--ink-muted)]/50" />
                          )}
                          <span
                            className={
                              item.support
                                ? 'text-[var(--ink-primary)]'
                                : 'text-[var(--ink-muted)] line-through'
                            }
                          >
                            {item.feature}
                          </span>
                        </li>
                      ))}
                    </ul>
                  ) : plan.content ? (
                    <div className="border-t border-[var(--border-default)] pt-4">
                      <MarkdownView content={plan.content} className="text-xs leading-6" />
                    </div>
                  ) : null}
                </CardContent>

                <CardFooter>
                  <Button
                    variant={isCurrent ? 'outline' : 'primary'}
                    className="w-full"
                    disabled={soldOut}
                    onClick={() => openCheckout(plan)}
                  >
                    {soldOut
                      ? t('plans.soldOut')
                      : isCurrent
                        ? t('dashboard.renewSubscription')
                        : t('plans.subscribeNow')}
                  </Button>
                </CardFooter>
              </Card>
            );
          })}
        </div>
      )}

      {/* Checkout Configurator Modal */}
      <Modal
        open={Boolean(selectedPlan)}
        onClose={() => {
          setSelectedPlan(null);
          if (planId) navigate('/plans', { replace: true });
        }}
        title={selectedPlan ? `${t('plans.checkoutTitle')} · ${selectedPlan.name}` : undefined}
        size="lg"
      >
        {selectedPlan ? (
          <div className="space-y-5">
            {hasPendingOrder ? renderPendingOrderBanner(true) : null}

            {access?.plan_id && access.plan_id !== selectedPlan.id ? (
              <div className="flex items-start gap-2.5 rounded-xl border border-amber-500/25 bg-amber-500/[0.06] p-3.5 text-xs text-amber-800 dark:text-amber-300">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                <span>{t('plans.planChangeWarning')}</span>
              </div>
            ) : null}

            {/* Billing Period Selector with Monthly Equivalent & Savings Badges */}
            <div className="space-y-2.5">
              <div className="text-[13px] font-medium text-[var(--ink-primary)]">
                {t('plans.selectCycle')}
              </div>
              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                {(() => {
                  const available = getAvailablePeriods(selectedPlan);
                  const baseMonthly =
                    typeof selectedPlan.prices?.monthly === 'number' &&
                    selectedPlan.prices.monthly > 0
                      ? selectedPlan.prices.monthly
                      : null;
                  const recommendedPeriod: PeriodKey | null = available.includes('yearly')
                    ? 'yearly'
                    : available.includes('half_yearly')
                      ? 'half_yearly'
                      : null;

                  return available.map((period) => {
                    const cents = selectedPlan.prices[period] as number;
                    const active = selectedPeriod === period;
                    const months = PERIOD_MONTHS[period];
                    const perMonthCents =
                      months && months > 1 ? Math.round(cents / months) : null;
                    const savePct =
                      baseMonthly && months && months > 1 && cents > 0
                        ? Math.round((1 - cents / (baseMonthly * months)) * 100)
                        : 0;
                    const isRecommended = recommendedPeriod === period && available.length > 1;

                    return (
                      <button
                        key={period}
                        type="button"
                        onClick={() => {
                          setSelectedPeriod(period);
                          setAppliedVoucher(null);
                        }}
                        className={cn(
                          'flex flex-col gap-1.5 rounded-xl border px-3.5 py-3 text-left transition-all duration-150 cursor-pointer',
                          active
                            ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)]/70 ring-1 ring-[var(--accent-primary)]/30'
                            : 'border-[var(--border-default)] bg-[var(--surface-card)] hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]/40',
                        )}
                      >
                        <div className="flex w-full items-center justify-between gap-2">
                          <div className="flex items-center gap-1.5">
                            <span className="text-sm font-medium text-[var(--ink-primary)]">
                              {t(`period.${period}`)}
                            </span>
                            {isRecommended ? (
                              <Badge variant="primary" size="sm">
                                {t('plans.recommendedBadge')}
                              </Badge>
                            ) : null}
                          </div>
                          <span className="text-sm font-semibold text-[var(--ink-primary)] tabular-nums">
                            {formatCents(cents, currencySymbol)}
                          </span>
                        </div>

                        {perMonthCents !== null || savePct >= 5 ? (
                          <div className="flex w-full items-center justify-between gap-2 text-[11px] tabular-nums">
                            <span className="text-[var(--ink-muted)]">
                              {perMonthCents !== null
                                ? t('plans.perMonthApprox', {
                                    price: formatCents(perMonthCents, currencySymbol),
                                  })
                                : ''}
                            </span>
                            {savePct >= 5 ? (
                              <Badge variant="success" size="sm">
                                {t('plans.savePercent', { percent: savePct })}
                              </Badge>
                            ) : null}
                          </div>
                        ) : null}
                      </button>
                    );
                  });
                })()}
              </div>
            </div>

            {/* Voucher Input */}
            <div className="space-y-2">
              <div className="text-[13px] font-medium text-[var(--ink-primary)]">
                {t('plans.voucherCode')}
              </div>
              <div className="flex items-center gap-2">
                <Input
                  value={voucherInput}
                  onChange={(e) => setVoucherInput(e.target.value)}
                  placeholder={t('plans.voucherPlaceholder')}
                  leftAddon={<Tag className="h-4 w-4" />}
                  containerClassName="flex-1"
                  disabled={Boolean(appliedVoucher)}
                />
                {appliedVoucher ? (
                  <Button
                    variant="outline"
                    className="h-10"
                    onClick={() => {
                      setAppliedVoucher(null);
                      setVoucherInput('');
                    }}
                  >
                    {t('plans.removeVoucher')}
                  </Button>
                ) : (
                  <Button
                    variant="secondary"
                    className="h-10"
                    loading={verifyingVoucher}
                    disabled={!voucherInput.trim()}
                    onClick={handleVerifyVoucher}
                  >
                    {t('plans.applyVoucher')}
                  </Button>
                )}
              </div>
              {appliedVoucher ? (
                <p className="text-xs font-medium text-emerald-600 dark:text-emerald-400">
                  {t('plans.voucherApplied', { name: appliedVoucher.name })}
                </p>
              ) : null}
            </div>

            {/* Crystal-Clear Order Breakdown */}
            <div className="space-y-2.5 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/50 p-4">
              <div className="text-xs font-semibold tracking-wider text-[var(--ink-muted)] uppercase">
                {t('plans.orderSummary')}
              </div>
              <div className="flex items-center justify-between text-sm">
                <span className="text-[var(--ink-secondary)]">
                  {t('plans.subtotal')} ({selectedPlan.name} · {t(`period.${selectedPeriod}`)})
                </span>
                <span className="font-medium text-[var(--ink-primary)] tabular-nums">
                  {formatCents(subtotalCents, currencySymbol)}
                </span>
              </div>
              {discountCents > 0 ? (
                <div className="flex items-center justify-between text-sm text-emerald-600 dark:text-emerald-400 tabular-nums">
                  <span>{t('plans.discount')}</span>
                  <span>-{formatCents(discountCents, currencySymbol)}</span>
                </div>
              ) : null}
              {estimatedBalanceDeduction > 0 ? (
                <div className="flex items-center justify-between text-sm text-[var(--ink-secondary)] tabular-nums">
                  <span className="inline-flex items-center gap-1.5">
                    <Wallet className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                    {t('plans.balanceDeduction')}
                    <span className="text-xs text-[var(--ink-muted)]">
                      ({t('plans.balanceAvailableHint', {
                        amount: formatCents(walletBalanceCents, currencySymbol),
                      })})
                    </span>
                  </span>
                  <span className="font-medium text-emerald-600 dark:text-emerald-400">
                    -{formatCents(estimatedBalanceDeduction, currencySymbol)}
                  </span>
                </div>
              ) : null}
              <div className="flex items-center justify-between border-t border-[var(--border-default)] pt-2.5 text-base font-semibold">
                <span>{t('plans.estimatedPayable')}</span>
                <span className="text-[var(--ink-primary)] tabular-nums">
                  {formatCents(estimatedPayableCents, currencySymbol)}
                </span>
              </div>
            </div>

            <div className="flex items-center justify-end gap-2">
              <Button
                variant="outline"
                onClick={() => {
                  setSelectedPlan(null);
                  if (planId) navigate('/plans', { replace: true });
                }}
              >
                {t('common.cancel')}
              </Button>
              <Button
                variant="primary"
                loading={submittingOrder}
                disabled={hasPendingOrder}
                onClick={handlePlaceOrder}
              >
                {t('plans.placeOrder')}
              </Button>
            </div>
          </div>
        ) : null}
      </Modal>

      {/* Cancel Existing Pending Order Confirmation */}
      <ConfirmDialog
        open={Boolean(cancelPendingTarget)}
        onClose={() => setCancelPendingTarget(null)}
        onConfirm={handleConfirmCancelOldOrder}
        title={t('orders.cancelOrder')}
        description={t('orders.cancelConfirm')}
        confirmLabel={t('common.confirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={cancellingPending}
      />
    </div>
  );
}
