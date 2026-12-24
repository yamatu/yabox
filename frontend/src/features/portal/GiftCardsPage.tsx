import { useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowRight,
  CheckCircle2,
  Gift,
  Search,
  Sparkles,
  XCircle,
} from 'lucide-react';
import { toast } from 'sonner';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import {
  getGiftCardHistory,
  previewGiftCard,
  redeemGiftCard,
} from '@/api/portal';
import { ApiError } from '@/api/client';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  DataTable,
  Input,
  formatBytes,
  formatCents,
  formatDateTime,
  type DataTableColumn,
} from '@/components/ui';
import type {
  GiftCardPreviewDTO,
  GiftCardRedeemResultDTO,
  GiftCardRewardsMap,
  GiftCardUsageDTO,
} from '@/types/portal';

function renderRewardChips(
  rewards: GiftCardRewardsMap | null | undefined,
  currencySymbol: string,
  t: (key: string, vars?: Record<string, string | number>) => string,
): string[] {
  if (!rewards) return [];
  const items: string[] = [];
  if (typeof rewards.balance === 'number' && rewards.balance > 0) {
    items.push(
      t('giftCards.rewardBalance', { value: formatCents(rewards.balance, currencySymbol) }),
    );
  }
  if (typeof rewards.transfer_enable === 'number' && rewards.transfer_enable > 0) {
    items.push(t('giftCards.rewardTraffic', { value: formatBytes(rewards.transfer_enable) }));
  }
  if (typeof rewards.expire_days === 'number' && rewards.expire_days > 0) {
    items.push(t('giftCards.rewardExpireDays', { value: rewards.expire_days }));
  }
  if (typeof rewards.device_limit === 'number' && rewards.device_limit > 0) {
    items.push(t('giftCards.rewardDeviceLimit', { value: rewards.device_limit }));
  }
  if (rewards.reset_package) {
    items.push(t('giftCards.rewardResetPackage'));
  }
  if (rewards.plan_id) {
    items.push(
      t('giftCards.rewardPlan', {
        name: rewards.plan_name || `#${rewards.plan_id}`,
        days: rewards.plan_validity_days ?? 30,
      }),
    );
  }
  return items;
}

export function GiftCardsPage() {
  const { t, locale } = useT();
  const queryClient = useQueryClient();
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);
  const currencySymbol = bootstrap?.brand?.currency_symbol || '$';

  const [code, setCode] = useState('');
  const [preview, setPreview] = useState<GiftCardPreviewDTO | null>(null);
  const [redeemResult, setRedeemResult] = useState<GiftCardRedeemResultDTO | null>(null);
  const [checking, setChecking] = useState(false);
  const [redeeming, setRedeeming] = useState(false);
  const [page, setPage] = useState(1);

  const historyQuery = useQuery({
    queryKey: ['portal', 'gift-cards', 'history', page],
    queryFn: () => getGiftCardHistory({ page, per_page: 15 }),
  });

  const handlePreview = async (e: FormEvent) => {
    e.preventDefault();
    const trimmed = code.trim();
    if (!trimmed) return;
    setChecking(true);
    setRedeemResult(null);
    try {
      const res = await previewGiftCard(trimmed);
      setPreview(res);
    } catch (err) {
      setPreview(null);
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setChecking(false);
    }
  };

  const handleRedeem = async () => {
    const trimmed = code.trim();
    if (!trimmed) return;
    setRedeeming(true);
    try {
      const res = await redeemGiftCard(trimmed);
      setRedeemResult(res);
      setPreview(null);
      setCode('');
      toast.success(t('giftCards.redeemedSuccess'));
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['portal', 'gift-cards'] }),
        queryClient.invalidateQueries({ queryKey: ['portal', 'access'] }),
        refreshProfile(),
      ]);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setRedeeming(false);
    }
  };

  const columns: DataTableColumn<GiftCardUsageDTO>[] = [
    {
      key: 'code_masked',
      header: t('giftCards.codeMasked'),
      render: (row) => (
        <span className="font-mono text-xs font-medium text-[var(--ink-primary)]">
          {row.code_masked}
        </span>
      ),
    },
    {
      key: 'template_name',
      header: t('giftCards.templateName'),
      render: (row) => <span className="font-medium">{row.template_name}</span>,
    },
    {
      key: 'rewards_given',
      header: t('giftCards.rewardsGiven'),
      render: (row) => {
        const chips = renderRewardChips(row.rewards_given, currencySymbol, t);
        return (
          <div className="flex flex-wrap gap-1.5">
            {chips.length > 0 ? (
              chips.map((label, idx) => (
                <Badge key={idx} variant="neutral" size="sm">
                  {label}
                </Badge>
              ))
            ) : (
              <span className="text-xs text-[var(--ink-muted)]">—</span>
            )}
          </div>
        );
      },
    },
    {
      key: 'multiplier_applied',
      header: t('giftCards.multiplier'),
      align: 'center',
      render: (row) =>
        row.multiplier_applied && row.multiplier_applied !== 1 ? (
          <Badge variant="warning">{row.multiplier_applied}x</Badge>
        ) : (
          <span className="text-xs text-[var(--ink-muted)] tabular-nums">1x</span>
        ),
    },
    {
      key: 'created_at',
      header: t('giftCards.redeemedAt'),
      align: 'right',
      render: (row) => (
        <span className="text-xs text-[var(--ink-muted)] tabular-nums">
          {formatDateTime(row.created_at, locale)}
        </span>
      ),
    },
  ];

  const previewChips = preview ? renderRewardChips(preview.reward_preview, currencySymbol, t) : [];
  const redeemedChips = redeemResult
    ? renderRewardChips(redeemResult.rewards_given, currencySymbol, t)
    : [];

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-[var(--ink-primary)]">
          {t('giftCards.title')}
        </h1>
        <p className="mt-1 text-sm text-[var(--ink-muted)]">{t('giftCards.subtitle')}</p>
      </div>

      {/* Redemption Input Card */}
      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <Gift className="h-4 w-4 text-[var(--ink-muted)]" />
            <CardTitle>{t('giftCards.inputLabel')}</CardTitle>
          </div>
        </CardHeader>
        <CardContent className="space-y-5">
          <form onSubmit={handlePreview} className="flex flex-col gap-2.5 sm:flex-row">
            <Input
              value={code}
              onChange={(e) => {
                setCode(e.target.value);
                if (preview) setPreview(null);
              }}
              placeholder={t('giftCards.inputPlaceholder')}
              leftAddon={<Gift className="h-4 w-4" />}
              className="font-mono tracking-wide"
              containerClassName="flex-1"
              required
            />
            <Button
              type="submit"
              variant="primary"
              className="h-10 shrink-0"
              loading={checking}
              leftIcon={<Search className="h-4 w-4" />}
            >
              {t('giftCards.previewBtn')}
            </Button>
          </form>

          {/* Live Gift Card Preview */}
          {preview ? (
            <div
              className="ui-scale-in overflow-hidden rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/50"
              style={
                preview.template.theme_color && /^#[0-9a-fA-F]{3,8}$/.test(preview.template.theme_color)
                  ? { borderTopWidth: '3px', borderTopColor: preview.template.theme_color }
                  : undefined
              }
            >
              <div className="space-y-4 p-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div>
                    <div className="flex flex-wrap items-center gap-2">
                      <h3 className="text-[15px] font-semibold text-[var(--ink-primary)]">
                        {preview.template.name}
                      </h3>
                      <Badge variant="neutral" size="sm">
                        {t(`giftCardType.${preview.template.type}`)}
                      </Badge>
                    </div>
                    {preview.template.description ? (
                      <p className="mt-1 text-xs text-[var(--ink-secondary)]">
                        {preview.template.description}
                      </p>
                    ) : null}
                  </div>
                  <Badge variant={preview.can_redeem ? 'success' : 'danger'} dot>
                    {preview.can_redeem
                      ? t('giftCards.eligibilityOk')
                      : t('giftCards.eligibilityFail')}
                  </Badge>
                </div>

                {previewChips.length > 0 ? (
                  <div className="space-y-2">
                    <div className="text-xs font-medium text-[var(--ink-muted)]">
                      {t('giftCards.rewardsPreview')}
                    </div>
                    <div className="flex flex-wrap gap-2">
                      {previewChips.map((chip, idx) => (
                        <Badge key={idx} variant="primary">
                          <Sparkles className="h-3 w-3" />
                          {chip}
                        </Badge>
                      ))}
                    </div>
                  </div>
                ) : null}

                {!preview.can_redeem && preview.reason ? (
                  <div className="flex items-center gap-2 rounded-lg border border-rose-500/25 bg-rose-500/[0.06] px-3.5 py-2.5 text-xs text-rose-700 dark:text-rose-300">
                    <XCircle className="h-4 w-4 shrink-0" />
                    <span>{preview.reason}</span>
                  </div>
                ) : null}

                <div className="flex justify-end">
                  <Button
                    variant="primary"
                    disabled={!preview.can_redeem}
                    loading={redeeming}
                    onClick={handleRedeem}
                    leftIcon={<Gift className="h-4 w-4" />}
                  >
                    {t('giftCards.redeemBtn')}
                  </Button>
                </div>
              </div>
            </div>
          ) : null}

          {/* Post-Redeem Confirmation */}
          {redeemResult ? (
            <div className="ui-scale-in flex flex-wrap items-center justify-between gap-4 rounded-xl border border-emerald-500/25 bg-emerald-500/[0.06] p-4">
              <div className="space-y-2.5">
                <div className="flex items-center gap-2 text-sm font-semibold text-emerald-700 dark:text-emerald-300">
                  <CheckCircle2 className="h-4 w-4" />
                  <span>
                    {t('giftCards.redeemedSuccess')} · {redeemResult.template_name}
                  </span>
                </div>
                {redeemedChips.length > 0 ? (
                  <div className="flex flex-wrap gap-2">
                    {redeemedChips.map((chip, idx) => (
                      <Badge key={idx} variant="success">
                        {chip}
                      </Badge>
                    ))}
                  </div>
                ) : null}
              </div>
              <Link to="/dashboard">
                <Button size="sm" variant="outline" rightIcon={<ArrowRight className="h-3.5 w-3.5" />}>
                  {t('giftCards.goDashboard')}
                </Button>
              </Link>
            </div>
          ) : null}
        </CardContent>
      </Card>

      {/* Redemption History */}
      <Card>
        <CardHeader>
          <CardTitle>{t('giftCards.historyTitle')}</CardTitle>
        </CardHeader>
        <CardContent>
          <DataTable
            data={historyQuery.data?.items ?? []}
            columns={columns}
            rowKey={(r) => r.id}
            loading={historyQuery.isLoading}
            emptyTitle={t('giftCards.noHistory')}
            emptyDescription={t('giftCards.noHistoryDesc')}
            pagination={
              historyQuery.data?.meta
                ? {
                    page: historyQuery.data.meta.page,
                    perPage: historyQuery.data.meta.per_page,
                    total: historyQuery.data.meta.total,
                    onPageChange: setPage,
                  }
                : undefined
            }
          />
        </CardContent>
      </Card>
    </div>
  );
}
