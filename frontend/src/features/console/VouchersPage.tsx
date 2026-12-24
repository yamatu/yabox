import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Copy, Download, Edit3, Layers, Plus, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import {
  batchGenerateVouchers,
  batchGenerateVouchersCsv,
  createVoucher,
  deleteVoucher,
  getConsolePlans,
  getVouchers,
  toggleVoucher,
  updateVoucher,
} from '@/api/console';
import {
  Badge,
  Button,
  ConfirmDialog,
  DataTable,
  Input,
  Modal,
  Select,
  Switch,
  copyToClipboard,
  daysUntil,
  formatCents,
  formatDateTime,
  type DataTableColumn,
} from '@/components/ui';
import { ALL_PERIOD_KEYS, type CouponType, type PeriodKey } from '@/types/common';
import type { ConsoleVoucherDTO, ConsoleVoucherSavePayload } from '@/types/console';
import {
  ConsolePageHeader,
  centsToMajorInput,
  fromLocalDateTimeInput,
  majorInputToCents,
  showErrorToast,
  toLocalDateTimeInput,
  useCurrencySymbol,
} from './shared';
import { useOpsT, type OpsTranslationKey } from './consoleI18nOps';

const VALIDITY_PRESETS: Array<{ key: OpsTranslationKey; days: number }> = [
  { key: 'vouchers.preset1w', days: 7 },
  { key: 'vouchers.preset2w', days: 14 },
  { key: 'vouchers.preset1m', days: 30 },
  { key: 'vouchers.preset3m', days: 90 },
  { key: 'vouchers.preset6m', days: 180 },
  { key: 'vouchers.preset1y', days: 365 },
];

export function VouchersPage() {
  const { t, dateLocale, periodLabel } = useOpsT();
  const queryClient = useQueryClient();
  const currency = useCurrencySymbol();

  const [page, setPage] = useState(1);
  const [search, setSearch] = useState('');
  const [typeFilter, setTypeFilter] = useState<1 | 2 | ''>('');
  const [deleteTarget, setDeleteTarget] = useState<ConsoleVoucherDTO | null>(null);

  // Create/Edit/Batch modal
  const [modalOpen, setModalOpen] = useState(false);
  const [batchMode, setBatchMode] = useState(false);
  const [editing, setEditing] = useState<ConsoleVoucherDTO | null>(null);
  const [name, setName] = useState('');
  const [type, setType] = useState<CouponType>(2);
  const [valueInput, setValueInput] = useState('10');
  const [code, setCode] = useState('');
  const [limitUse, setLimitUse] = useState('');
  const [limitPerUser, setLimitPerUser] = useState('1');
  const [limitPlans, setLimitPlans] = useState<number[]>([]);
  const [limitPeriods, setLimitPeriods] = useState<PeriodKey[]>([]);
  const [startedAt, setStartedAt] = useState('');
  const [endedAt, setEndedAt] = useState('');
  const [generateCount, setGenerateCount] = useState('20');
  const [downloadCsv, setDownloadCsv] = useState(true);
  const [generatedCodes, setGeneratedCodes] = useState<string[] | null>(null);

  const vouchersQuery = useQuery({
    queryKey: ['console', 'vouchers', page, search, typeFilter],
    queryFn: () =>
      getVouchers({
        page,
        per_page: 20,
        q: search.trim() || undefined,
        type: typeFilter,
      }),
  });

  const plansQuery = useQuery({ queryKey: ['console', 'plans'], queryFn: getConsolePlans });

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ['console', 'vouchers'] });
  };

  const saveMut = useMutation({
    mutationFn: (payload: ConsoleVoucherSavePayload) =>
      payload.id ? updateVoucher(payload.id, payload) : createVoucher(payload),
    onSuccess: () => {
      toast.success(editing ? t('vouchers.updated') : t('vouchers.created'));
      setModalOpen(false);
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('vouchers.saveFailed')),
  });

  const batchMut = useMutation({
    mutationFn: async (payload: ConsoleVoucherSavePayload) => {
      if (downloadCsv) {
        await batchGenerateVouchersCsv(payload);
        return null;
      }
      return batchGenerateVouchers(payload);
    },
    onSuccess: (res) => {
      toast.success(downloadCsv ? t('vouchers.batchCsvDone') : t('vouchers.batchDone'));
      setModalOpen(false);
      if (res?.codes) setGeneratedCodes(res.codes);
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('vouchers.batchFailed')),
  });

  const toggleMut = useMutation({
    mutationFn: toggleVoucher,
    onSuccess: invalidate,
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const deleteMut = useMutation({
    mutationFn: deleteVoucher,
    onSuccess: () => {
      toast.success(t('vouchers.deleted'));
      setDeleteTarget(null);
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const openModal = (v: ConsoleVoucherDTO | null, isBatch = false) => {
    setEditing(v);
    setBatchMode(isBatch);
    if (v) {
      setName(v.name);
      setType(v.type);
      setValueInput(v.type === 1 ? centsToMajorInput(v.value) : String(v.value));
      setCode(v.code);
      setLimitUse(v.limit_use != null ? String(v.limit_use) : '');
      setLimitPerUser(v.limit_use_with_user != null ? String(v.limit_use_with_user) : '');
      setLimitPlans(v.limit_plan_ids ?? []);
      setLimitPeriods(v.limit_period ?? []);
      setStartedAt(toLocalDateTimeInput(v.started_at));
      setEndedAt(toLocalDateTimeInput(v.ended_at));
    } else {
      const now = Math.floor(Date.now() / 1000);
      setName('');
      setType(2);
      setValueInput('15');
      setCode('');
      setLimitUse('');
      setLimitPerUser('1');
      setLimitPlans([]);
      setLimitPeriods([]);
      setStartedAt(toLocalDateTimeInput(now));
      setEndedAt(toLocalDateTimeInput(now + 30 * 86400));
      setGenerateCount('20');
      setDownloadCsv(true);
    }
    setModalOpen(true);
  };

  const applyPreset = (days: number) => {
    const startSec = fromLocalDateTimeInput(startedAt) ?? Math.floor(Date.now() / 1000);
    setStartedAt(toLocalDateTimeInput(startSec));
    setEndedAt(toLocalDateTimeInput(startSec + days * 86400));
  };

  const handleSubmit = () => {
    const startSec = fromLocalDateTimeInput(startedAt);
    const endSec = fromLocalDateTimeInput(endedAt);
    if (!name.trim() || !startSec || !endSec || endSec <= startSec) {
      toast.error(t('vouchers.invalidWindow'));
      return;
    }
    const parsedValue =
      type === 1 ? majorInputToCents(valueInput) : Math.round(Number(valueInput));
    if (parsedValue === null || !Number.isFinite(parsedValue) || parsedValue <= 0) {
      toast.error(t('vouchers.invalidValue'));
      return;
    }

    const payload: ConsoleVoucherSavePayload = {
      id: editing?.id,
      name: name.trim(),
      type,
      value: parsedValue,
      code: batchMode ? undefined : code.trim() || undefined,
      limit_use: limitUse.trim() ? Number(limitUse) : null,
      limit_use_with_user: limitPerUser.trim() ? Number(limitPerUser) : null,
      limit_plan_ids: limitPlans.length > 0 ? limitPlans : null,
      limit_period: limitPeriods.length > 0 ? limitPeriods : null,
      started_at: startSec,
      ended_at: endSec,
      generate_count: batchMode ? Math.max(1, Number(generateCount) || 1) : undefined,
    };

    if (batchMode) {
      batchMut.mutate(payload);
    } else {
      saveMut.mutate(payload);
    }
  };

  const columns: DataTableColumn<ConsoleVoucherDTO>[] = [
    {
      key: 'id',
      header: t('common.id'),
      render: (v) => <span className="font-mono text-xs font-semibold tabular-nums">#{v.id}</span>,
    },
    {
      key: 'show',
      header: t('vouchers.colActive'),
      render: (v) => <Switch checked={v.show} onChange={() => toggleMut.mutate(v.id)} />,
    },
    {
      key: 'name',
      header: t('vouchers.colVoucher'),
      render: (v) => <span className="font-medium text-[var(--ink-primary)]">{v.name}</span>,
    },
    {
      key: 'code',
      header: t('vouchers.colCode'),
      render: (v) => (
        <button
          type="button"
          onClick={async () => {
            const ok = await copyToClipboard(v.code);
            if (ok) toast.success(t('vouchers.codeCopied'));
          }}
          className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/60 px-2 py-1 font-mono text-xs font-medium hover:border-[var(--accent-primary)]/40 hover:text-[var(--accent-primary)] cursor-pointer"
        >
          {v.code}
          <Copy className="h-3 w-3 opacity-60" />
        </button>
      ),
    },
    {
      key: 'value',
      header: t('vouchers.colDiscount'),
      render: (v) => (
        <Badge variant={v.type === 1 ? 'primary' : 'info'} size="sm">
          {v.type === 1
            ? formatCents(v.value, currency)
            : t('vouchers.percentOff', { val: v.value })}
        </Badge>
      ),
    },
    {
      key: 'uses',
      header: t('vouchers.colUsage'),
      render: (v) => (
        <div className="text-xs tabular-nums">
          <div>
            {t('vouchers.totalLimit', {
              val: v.limit_use != null ? `${v.used_count ?? 0} / ${v.limit_use}` : t('common.unlimited'),
            })}
          </div>
          <div className="text-[var(--ink-muted)]">
            {t('vouchers.perUserLimit', {
              val: v.limit_use_with_user ?? t('common.unlimited'),
            })}
          </div>
        </div>
      ),
    },
    {
      key: 'validity',
      header: t('vouchers.colValidity'),
      render: (v) => {
        const now = Math.floor(Date.now() / 1000);
        if (now < v.started_at) {
          return (
            <Badge variant="info" size="sm">
              {t('vouchers.startsAt', { time: formatDateTime(v.started_at, dateLocale) })}
            </Badge>
          );
        }
        const left = daysUntil(v.ended_at);
        if (left !== null && left < 0) {
          return (
            <Badge variant="danger" size="sm">
              {t('vouchers.expiredAgo', { days: Math.abs(left) })}
            </Badge>
          );
        }
        return (
          <Badge variant="success" size="sm">
            {t('vouchers.daysLeft', { days: left ?? 0 })}
          </Badge>
        );
      },
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (v) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            size="icon"
            variant="ghost"
            onClick={() => openModal(v, false)}
            className="h-8 w-8"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            onClick={() => setDeleteTarget(v)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('vouchers.title')}
        description={t('vouchers.desc')}
        actions={
          <>
            <Button
              size="sm"
              variant="outline"
              onClick={() => openModal(null, true)}
              leftIcon={<Layers className="h-3.5 w-3.5" />}
            >
              {t('vouchers.batchGen')}
            </Button>
            <Button
              size="sm"
              onClick={() => openModal(null, false)}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('vouchers.addVoucher')}
            </Button>
          </>
        }
      />

      <DataTable
        data={vouchersQuery.data?.items ?? []}
        columns={columns}
        rowKey={(v) => v.id}
        loading={vouchersQuery.isLoading}
        searchable
        searchValue={search}
        onSearchChange={(q) => {
          setSearch(q);
          setPage(1);
        }}
        searchPlaceholder={t('vouchers.search')}
        emptyTitle={t('vouchers.empty')}
        pagination={
          vouchersQuery.data
            ? {
                page,
                perPage: vouchersQuery.data.meta.per_page,
                total: vouchersQuery.data.meta.total,
                onPageChange: setPage,
              }
            : undefined
        }
        toolbar={
          <Select
            value={typeFilter === '' ? '' : String(typeFilter)}
            onChange={(e) => {
              setTypeFilter(e.target.value === '' ? '' : (Number(e.target.value) as 1 | 2));
              setPage(1);
            }}
            options={[
              { value: '', label: t('vouchers.allTypes') },
              { value: '1', label: t('vouchers.fixedAmount') },
              { value: '2', label: t('vouchers.percentage') },
            ]}
            className="h-9 text-xs"
          />
        }
      />

      {/* Create / Edit / Batch Modal */}
      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title={
          batchMode
            ? t('vouchers.batchTitle')
            : editing
              ? t('vouchers.editTitle', { id: editing.id })
              : t('vouchers.createTitle')
        }
        size="lg"
        footer={
          <>
            <Button variant="outline" onClick={() => setModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={saveMut.isPending || batchMut.isPending}
              onClick={handleSubmit}
              leftIcon={batchMode && downloadCsv ? <Download className="h-3.5 w-3.5" /> : undefined}
            >
              {batchMode
                ? downloadCsv
                  ? t('vouchers.genCsvBtn')
                  : t('vouchers.genBatchBtn')
                : t('common.save')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <Input
              label={t('vouchers.name')}
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={t('vouchers.namePlaceholder')}
            />
            {!batchMode ? (
              <Input
                label={t('vouchers.customCode')}
                value={code}
                onChange={(e) => setCode(e.target.value)}
                placeholder="SAVE20"
              />
            ) : (
              <Input
                label={t('vouchers.batchQty')}
                type="number"
                min={1}
                max={1000}
                value={generateCount}
                onChange={(e) => setGenerateCount(e.target.value)}
              />
            )}
            <Select
              label={t('vouchers.discountType')}
              value={String(type)}
              onChange={(e) => setType(Number(e.target.value) as CouponType)}
              options={[
                { value: '2', label: t('vouchers.percentage') },
                { value: '1', label: t('vouchers.fixedLabel', { currency }) },
              ]}
            />
            <Input
              label={
                type === 1
                  ? t('vouchers.discountAmount', { currency })
                  : t('vouchers.discountPercent')
              }
              type="number"
              step={type === 1 ? '0.01' : '1'}
              min={0}
              max={type === 2 ? 100 : undefined}
              value={valueInput}
              onChange={(e) => setValueInput(e.target.value)}
            />
            <Input
              label={t('vouchers.maxTotalUses')}
              type="number"
              min={1}
              value={limitUse}
              onChange={(e) => setLimitUse(e.target.value)}
            />
            <Input
              label={t('vouchers.maxUserUses')}
              type="number"
              min={1}
              value={limitPerUser}
              onChange={(e) => setLimitPerUser(e.target.value)}
            />
          </div>

          <div className="space-y-2.5 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-3.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-semibold text-[var(--ink-primary)]">
                {t('vouchers.validityWindow')}
              </span>
              <div className="flex flex-wrap gap-1">
                {VALIDITY_PRESETS.map((p) => (
                  <Button
                    key={p.key}
                    size="sm"
                    variant="outline"
                    onClick={() => applyPreset(p.days)}
                    className="h-6 px-2 text-[11px]"
                  >
                    {t(p.key)}
                  </Button>
                ))}
              </div>
            </div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Input
                label={t('vouchers.startLabel')}
                type="datetime-local"
                value={startedAt}
                onChange={(e) => setStartedAt(e.target.value)}
              />
              <Input
                label={t('vouchers.endLabel')}
                type="datetime-local"
                value={endedAt}
                onChange={(e) => setEndedAt(e.target.value)}
              />
            </div>
          </div>

          <div className="space-y-1.5">
            <div className="text-xs font-medium text-[var(--ink-primary)]">
              {t('vouchers.restrictPlans')}
            </div>
            <div className="flex flex-wrap gap-1.5">
              {(plansQuery.data ?? []).map((p) => {
                const active = limitPlans.includes(p.id);
                return (
                  <button
                    key={p.id}
                    type="button"
                    onClick={() =>
                      setLimitPlans((prev) =>
                        active ? prev.filter((id) => id !== p.id) : [...prev, p.id],
                      )
                    }
                    className={`rounded-lg border px-2.5 py-1 text-xs transition-colors cursor-pointer ${
                      active
                        ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                        : 'border-[var(--border-default)] text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]'
                    }`}
                  >
                    {p.name}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="space-y-1.5">
            <div className="text-xs font-medium text-[var(--ink-primary)]">
              {t('vouchers.restrictPeriods')}
            </div>
            <div className="flex flex-wrap gap-1.5">
              {ALL_PERIOD_KEYS.map((period) => {
                const active = limitPeriods.includes(period);
                return (
                  <button
                    key={period}
                    type="button"
                    onClick={() =>
                      setLimitPeriods((prev) =>
                        active ? prev.filter((p) => p !== period) : [...prev, period],
                      )
                    }
                    className={`rounded-lg border px-2.5 py-1 text-xs transition-colors cursor-pointer ${
                      active
                        ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                        : 'border-[var(--border-default)] text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]'
                    }`}
                  >
                    {periodLabel(period)}
                  </button>
                );
              })}
            </div>
          </div>

          {batchMode ? (
            <Switch
              checked={downloadCsv}
              onChange={setDownloadCsv}
              label={t('vouchers.downloadCsvToggle')}
            />
          ) : null}
        </div>
      </Modal>

      {/* Generated Codes Result Modal */}
      <Modal
        open={Boolean(generatedCodes)}
        onClose={() => setGeneratedCodes(null)}
        title={t('vouchers.generatedTitle', { count: generatedCodes?.length ?? 0 })}
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setGeneratedCodes(null)}>
              {t('common.close')}
            </Button>
            <Button
              onClick={async () => {
                if (!generatedCodes) return;
                const ok = await copyToClipboard(generatedCodes.join('\n'));
                if (ok) toast.success(t('vouchers.allCopied'));
              }}
              leftIcon={<Copy className="h-3.5 w-3.5" />}
            >
              {t('common.copyAll')}
            </Button>
          </>
        }
      >
        <pre className="max-h-72 overflow-auto rounded-xl bg-slate-950 p-3.5 font-mono text-xs text-slate-100">
          {(generatedCodes ?? []).join('\n')}
        </pre>
      </Modal>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) deleteMut.mutate(deleteTarget.id);
        }}
        title={t('vouchers.deleteTitle')}
        description={t('vouchers.deleteDesc', {
          name: deleteTarget?.name ?? '',
          code: deleteTarget?.code ?? '',
        })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteMut.isPending}
      />
    </div>
  );
}
