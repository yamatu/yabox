import { useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowRightLeft,
  Banknote,
  Check,
  Copy,
  Percent,
  Plus,
  TrendingUp,
  Users,
  Wallet,
} from 'lucide-react';
import { toast } from 'sonner';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import {
  createInviteCode,
  getReferralLedger,
  getReferrals,
  getUserPrefs,
  requestWithdrawal,
  transferCommission,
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
  Modal,
  PageLoader,
  Select,
  StatCard,
  copyToClipboard,
  formatCents,
  formatDateTime,
  type DataTableColumn,
} from '@/components/ui';
import type { InviteCodeDTO, ReferralLedgerEntryDTO } from '@/types/portal';

export function ReferralsPage() {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);

  const currency = bootstrap?.brand?.currency || 'USD';
  const currencySymbol = bootstrap?.brand?.currency_symbol || '$';

  const [ledgerPage, setLedgerPage] = useState(1);
  const [generating, setGenerating] = useState(false);
  const [copiedCode, setCopiedCode] = useState<string | null>(null);

  const [transferOpen, setTransferOpen] = useState(false);
  const [transferMajor, setTransferMajor] = useState('');
  const [transferring, setTransferring] = useState(false);

  const [withdrawOpen, setWithdrawOpen] = useState(false);
  const [withdrawMethod, setWithdrawMethod] = useState('');
  const [withdrawAccount, setWithdrawAccount] = useState('');
  const [withdrawing, setWithdrawing] = useState(false);

  const referralsQuery = useQuery({
    queryKey: ['portal', 'referrals'],
    queryFn: getReferrals,
  });

  const prefsQuery = useQuery({
    queryKey: ['portal', 'prefs'],
    queryFn: getUserPrefs,
  });

  const ledgerQuery = useQuery({
    queryKey: ['portal', 'referrals', 'ledger', ledgerPage],
    queryFn: () => getReferralLedger({ page: ledgerPage, per_page: 15 }),
  });

  const stats = referralsQuery.data?.stats;
  const codes = referralsQuery.data?.codes ?? [];
  const prefs = prefsQuery.data;

  const availableCents = stats?.available_commission_cents ?? 0;
  const withdrawMethods = prefs?.withdraw_methods ?? [];
  const withdrawClosed = Boolean(prefs?.withdraw_closed);

  const handleGenerateCode = async () => {
    setGenerating(true);
    try {
      await createInviteCode();
      toast.success(t('referrals.codeGenerated'));
      await queryClient.invalidateQueries({ queryKey: ['portal', 'referrals'] });
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setGenerating(false);
    }
  };

  const handleCopyInviteLink = async (code: string) => {
    const url = `${window.location.origin}/register?code=${encodeURIComponent(code)}`;
    const ok = await copyToClipboard(url);
    if (ok) {
      setCopiedCode(code);
      toast.success(t('common.copied'));
      setTimeout(() => {
        setCopiedCode((prev) => (prev === code ? null : prev));
      }, 2000);
    }
  };

  const handleTransferSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const numeric = Number(transferMajor);
    if (!Number.isFinite(numeric) || numeric <= 0) return;
    const cents = Math.round(numeric * 100);
    setTransferring(true);
    try {
      await transferCommission(cents);
      toast.success(t('referrals.transferSuccess'));
      setTransferOpen(false);
      setTransferMajor('');
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['portal', 'referrals'] }),
        refreshProfile(),
      ]);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setTransferring(false);
    }
  };

  const handleWithdrawSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const method = withdrawMethod || withdrawMethods[0] || '';
    if (!method || !withdrawAccount.trim()) return;
    setWithdrawing(true);
    try {
      await requestWithdrawal({
        method,
        account: withdrawAccount.trim(),
      });
      toast.success(t('referrals.withdrawSuccess'));
      setWithdrawOpen(false);
      setWithdrawAccount('');
      await queryClient.invalidateQueries({ queryKey: ['portal', 'cases'] });
      navigate('/tickets');
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setWithdrawing(false);
    }
  };

  const codeColumns: DataTableColumn<InviteCodeDTO>[] = [
    {
      key: 'code',
      header: t('referrals.code'),
      render: (row) => (
        <span className="rounded-md border border-[var(--border-subtle)] bg-[var(--surface-subtle)] px-2 py-0.5 font-mono text-xs font-medium text-[var(--ink-primary)]">
          {row.code}
        </span>
      ),
    },
    {
      key: 'pv',
      header: t('referrals.views'),
      align: 'center',
      render: (row) => <Badge variant="neutral">{row.pv}</Badge>,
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
      render: (row) => {
        const isCopied = copiedCode === row.code;
        return (
          <Button
            size="sm"
            variant="outline"
            onClick={() => void handleCopyInviteLink(row.code)}
            leftIcon={
              isCopied ? (
                <Check className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
              ) : (
                <Copy className="h-3.5 w-3.5" />
              )
            }
          >
            {isCopied ? `${t('common.copiedShort')} ✓` : t('referrals.copyInviteLink')}
          </Button>
        );
      },
    },
  ];

  const ledgerColumns: DataTableColumn<ReferralLedgerEntryDTO>[] = [
    {
      key: 'created_at',
      header: t('referrals.payoutTime'),
      render: (row) => (
        <span className="text-xs text-[var(--ink-secondary)] tabular-nums">
          {formatDateTime(row.created_at, locale)}
        </span>
      ),
    },
    {
      key: 'trade_no',
      header: t('orders.tradeNo'),
      render: (row) => <span className="font-mono text-xs">{row.trade_no}</span>,
    },
    {
      key: 'order_amount',
      header: t('referrals.orderAmount'),
      align: 'right',
      render: (row) => formatCents(row.order_amount, currencySymbol),
    },
    {
      key: 'get_amount',
      header: t('referrals.commissionAmount'),
      align: 'right',
      render: (row) => (
        <span className="font-semibold text-emerald-600 dark:text-emerald-400 tabular-nums">
          +{formatCents(row.get_amount, currencySymbol)}
        </span>
      ),
    },
  ];

  if (referralsQuery.isLoading && !stats) {
    return <PageLoader label={t('common.loading')} />;
  }

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-[var(--ink-primary)]">
          {t('referrals.title')}
        </h1>
        <p className="mt-1 text-sm text-[var(--ink-muted)]">{t('referrals.subtitle')}</p>
      </div>

      {/* Commission Hero Card */}
      <Card>
        <CardContent className="flex flex-wrap items-center justify-between gap-5 pt-5">
          <div>
            <div className="text-xs font-medium text-[var(--ink-muted)]">
              {t('referrals.commissionBalance')}
            </div>
            <div className="mt-1 text-3xl font-semibold tracking-tight text-[var(--ink-primary)] tabular-nums">
              {formatCents(availableCents, currencySymbol)}
            </div>
            {withdrawClosed ? (
              <p className="mt-1.5 text-xs text-[var(--ink-muted)]">
                {t('referrals.withdrawClosed')}
              </p>
            ) : null}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="primary"
              disabled={availableCents <= 0}
              onClick={() => {
                setTransferMajor((availableCents / 100).toFixed(2));
                setTransferOpen(true);
              }}
              leftIcon={<ArrowRightLeft className="h-4 w-4" />}
            >
              {t('referrals.transferToBalance')}
            </Button>
            {!withdrawClosed ? (
              <Button
                variant="outline"
                disabled={availableCents <= 0 || withdrawMethods.length === 0}
                onClick={() => {
                  setWithdrawMethod(withdrawMethods[0] ?? '');
                  setWithdrawOpen(true);
                }}
                leftIcon={<Banknote className="h-4 w-4" />}
              >
                {t('referrals.withdrawCommission')}
              </Button>
            ) : null}
          </div>
        </CardContent>
      </Card>

      {/* 4 KPI Cards */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard
          title={t('referrals.registeredUsers')}
          value={stats?.invited_count ?? 0}
          icon={<Users className="h-4 w-4" />}
        />
        <StatCard
          title={t('referrals.commissionRate')}
          value={`${stats?.commission_rate ?? 0}%`}
          subtitle={
            prefs?.multi_tier_enabled && prefs.tier_rates
              ? `${t('referrals.tierRates')}: ${prefs.tier_rates.map((r) => `${r}%`).join(' / ')}`
              : undefined
          }
          icon={<Percent className="h-4 w-4" />}
        />
        <StatCard
          title={t('referrals.pendingCommission')}
          value={formatCents(stats?.pending_commission_cents ?? 0, currencySymbol)}
          icon={<Wallet className="h-4 w-4" />}
        />
        <StatCard
          title={t('referrals.totalEarned')}
          value={formatCents(stats?.valid_commission_cents ?? 0, currencySymbol)}
          icon={<TrendingUp className="h-4 w-4" />}
        />
      </div>

      {/* Invite Codes */}
      <Card>
        <CardHeader>
          <CardTitle>{t('referrals.inviteCodes')}</CardTitle>
          <Button
            size="sm"
            variant="primary"
            loading={generating}
            onClick={handleGenerateCode}
            leftIcon={<Plus className="h-3.5 w-3.5" />}
          >
            {t('referrals.generateCode')}
          </Button>
        </CardHeader>
        <CardContent>
          <DataTable
            data={codes}
            columns={codeColumns}
            rowKey={(r) => r.code}
            emptyTitle={t('referrals.noCodes')}
            emptyDescription={t('referrals.noCodesDesc')}
            emptyAction={
              <Button
                size="sm"
                variant="primary"
                loading={generating}
                onClick={handleGenerateCode}
                leftIcon={<Plus className="h-3.5 w-3.5" />}
              >
                {t('referrals.generateCode')}
              </Button>
            }
          />
        </CardContent>
      </Card>

      {/* Commission History */}
      <Card>
        <CardHeader>
          <CardTitle>{t('referrals.ledgerTitle')}</CardTitle>
        </CardHeader>
        <CardContent>
          <DataTable
            data={ledgerQuery.data?.items ?? []}
            columns={ledgerColumns}
            rowKey={(r) => r.id}
            loading={ledgerQuery.isLoading}
            emptyTitle={t('referrals.noLedger')}
            emptyDescription={t('referrals.noLedgerDesc')}
            pagination={
              ledgerQuery.data?.meta
                ? {
                    page: ledgerQuery.data.meta.page,
                    perPage: ledgerQuery.data.meta.per_page,
                    total: ledgerQuery.data.meta.total,
                    onPageChange: setLedgerPage,
                  }
                : undefined
            }
          />
        </CardContent>
      </Card>

      {/* Transfer to Balance Modal */}
      <Modal
        open={transferOpen}
        onClose={() => setTransferOpen(false)}
        title={t('referrals.transferModalTitle')}
        description={t('referrals.transferDesc')}
        size="sm"
      >
        <form onSubmit={handleTransferSubmit} className="space-y-4">
          <Input
            type="number"
            step="0.01"
            min="0.01"
            max={(availableCents / 100).toFixed(2)}
            label={t('referrals.transferAmount', { currency })}
            hint={t('referrals.transferMax', {
              amount: formatCents(availableCents, currencySymbol),
            })}
            value={transferMajor}
            onChange={(e) => setTransferMajor(e.target.value)}
            rightAddon={
              <button
                type="button"
                onClick={() => setTransferMajor((availableCents / 100).toFixed(2))}
                className="rounded px-1.5 py-0.5 text-[11px] font-medium text-[var(--accent-primary)] hover:bg-[var(--accent-soft)] cursor-pointer"
              >
                {t('referrals.transferAll')}
              </button>
            }
            required
          />
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setTransferOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" variant="primary" loading={transferring}>
              {t('common.confirm')}
            </Button>
          </div>
        </form>
      </Modal>

      {/* Withdraw Modal */}
      <Modal
        open={withdrawOpen}
        onClose={() => setWithdrawOpen(false)}
        title={t('referrals.withdrawModalTitle')}
        description={
          prefs?.withdraw_min_cents
            ? t('referrals.withdrawMinHint', {
                min: formatCents(prefs.withdraw_min_cents, currencySymbol),
              })
            : undefined
        }
        size="sm"
      >
        <form onSubmit={handleWithdrawSubmit} className="space-y-4">
          <Select
            label={t('referrals.withdrawMethod')}
            value={withdrawMethod}
            onChange={(e) => setWithdrawMethod(e.target.value)}
            options={withdrawMethods.map((m) => ({ label: m, value: m }))}
            required
          />
          <Input
            label={t('referrals.withdrawAccount')}
            placeholder={t('referrals.withdrawAccountPlaceholder')}
            value={withdrawAccount}
            onChange={(e) => setWithdrawAccount(e.target.value)}
            required
          />
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setWithdrawOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" variant="primary" loading={withdrawing}>
              {t('common.submit')}
            </Button>
          </div>
        </form>
      </Modal>
    </div>
  );
}
