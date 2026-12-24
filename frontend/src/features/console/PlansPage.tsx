import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Calculator,
  Edit3,
  Eye,
  Plus,
  Save,
  Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  createPlan,
  deletePlan,
  getConsolePlans,
  getGroups,
  patchPlanFlags,
  reorderPlans,
  updatePlan,
} from '@/api/console';
import {
  Badge,
  Button,
  ConfirmDialog,
  DataTable,
  Input,
  MarkdownView,
  Modal,
  Select,
  Switch,
  Textarea,
  formatCents,
  type DataTableColumn,
} from '@/components/ui';
import {
  ALL_PERIOD_KEYS,
  type PeriodKey,
  type PlanPrices,
  type ResetTrafficMethod,
} from '@/types/common';
import type { ConsolePlanDTO, ConsolePlanSavePayload } from '@/types/console';
import {
  ConsolePageHeader,
  TagChipInput,
  centsToMajorInput,
  majorInputToCents,
  moveArrayItem,
  showErrorToast,
  useCurrencySymbol,
} from './shared';
import { useOpsT } from './consoleI18nOps';

export function PlansPage() {
  const { t, periodLabel } = useOpsT();
  const queryClient = useQueryClient();
  const currency = useCurrencySymbol();

  const [sortMode, setSortMode] = useState(false);
  const [orderedPlans, setOrderedPlans] = useState<ConsolePlanDTO[]>([]);
  const [deleteTarget, setDeleteTarget] = useState<ConsolePlanDTO | null>(null);

  // Create / Edit modal state
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<ConsolePlanDTO | null>(null);
  const [name, setName] = useState('');
  const [groupId, setGroupId] = useState('');
  const [transferGb, setTransferGb] = useState('100');
  const [speedLimit, setSpeedLimit] = useState('');
  const [deviceLimit, setDeviceLimit] = useState('');
  const [capacityLimit, setCapacityLimit] = useState('');
  const [resetMethod, setResetMethod] = useState<string>('');
  const [tags, setTags] = useState<string[]>([]);
  const [content, setContent] = useState('');
  const [showPreview, setShowPreview] = useState(true);
  const [showFlag, setShowFlag] = useState(true);
  const [sellFlag, setSellFlag] = useState(true);
  const [renewFlag, setRenewFlag] = useState(true);
  const [forceUpdate, setForceUpdate] = useState(false);
  const [baseMonthly, setBaseMonthly] = useState('');
  const [priceInputs, setPriceInputs] = useState<Record<PeriodKey, string>>({
    monthly: '',
    quarterly: '',
    half_yearly: '',
    yearly: '',
    two_yearly: '',
    three_yearly: '',
    onetime: '',
    reset_traffic: '',
  });

  const plansQuery = useQuery({ queryKey: ['console', 'plans'], queryFn: getConsolePlans });
  const groupsQuery = useQuery({ queryKey: ['console', 'groups'], queryFn: getGroups });

  const groupMap = useMemo(() => {
    const m = new Map<number, string>();
    for (const g of groupsQuery.data ?? []) m.set(g.id, g.name);
    return m;
  }, [groupsQuery.data]);

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ['console', 'plans'] });
  };

  const saveMut = useMutation({
    mutationFn: (payload: ConsolePlanSavePayload) =>
      payload.id ? updatePlan(payload.id, payload) : createPlan(payload),
    onSuccess: () => {
      toast.success(editing ? t('plans.updated') : t('plans.created'));
      setModalOpen(false);
      setEditing(null);
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('plans.saveFailed')),
  });

  const patchFlagsMut = useMutation({
    mutationFn: ({
      id,
      flags,
    }: {
      id: number;
      flags: { show?: boolean; sell?: boolean; renew?: boolean };
    }) => patchPlanFlags(id, flags),
    onSuccess: invalidate,
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const deleteMut = useMutation({
    mutationFn: deletePlan,
    onSuccess: () => {
      toast.success(t('plans.deleted'));
      setDeleteTarget(null);
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('plans.deleteFailed')),
  });

  const reorderMut = useMutation({
    mutationFn: reorderPlans,
    onSuccess: () => {
      toast.success(t('plans.orderSaved'));
      setSortMode(false);
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const openModal = (plan: ConsolePlanDTO | null) => {
    setEditing(plan);
    setForceUpdate(false);
    setBaseMonthly('');
    if (plan) {
      setName(plan.name);
      setGroupId(String(plan.group_id));
      setTransferGb(String(plan.transfer_enable));
      setSpeedLimit(plan.speed_limit != null ? String(plan.speed_limit) : '');
      setDeviceLimit(plan.device_limit != null ? String(plan.device_limit) : '');
      setCapacityLimit(plan.capacity_limit != null ? String(plan.capacity_limit) : '');
      setResetMethod(plan.reset_traffic_method != null ? String(plan.reset_traffic_method) : '');
      setTags(plan.tags ?? []);
      setContent(plan.content ?? '');
      setShowFlag(plan.show);
      setSellFlag(plan.sell);
      setRenewFlag(plan.renew);
      const nextPrices = {} as Record<PeriodKey, string>;
      for (const p of ALL_PERIOD_KEYS) {
        nextPrices[p] = centsToMajorInput(plan.prices?.[p]);
      }
      setPriceInputs(nextPrices);
    } else {
      setName('');
      setGroupId(groupsQuery.data?.[0] ? String(groupsQuery.data[0].id) : '');
      setTransferGb('100');
      setSpeedLimit('');
      setDeviceLimit('');
      setCapacityLimit('');
      setResetMethod('');
      setTags([]);
      setContent('');
      setShowFlag(true);
      setSellFlag(true);
      setRenewFlag(true);
      setPriceInputs({
        monthly: '',
        quarterly: '',
        half_yearly: '',
        yearly: '',
        two_yearly: '',
        three_yearly: '',
        onetime: '',
        reset_traffic: '',
      });
    }
    setModalOpen(true);
  };

  const applyMonthlyAutoCalc = () => {
    const base = Number(baseMonthly);
    if (!Number.isFinite(base) || base <= 0) {
      toast.error(t('plans.invalidMonthly'));
      return;
    }
    setPriceInputs((prev) => ({
      ...prev,
      monthly: base.toFixed(2),
      quarterly: (base * 3 * 0.95).toFixed(2),
      half_yearly: (base * 6 * 0.9).toFixed(2),
      yearly: (base * 12 * 0.82).toFixed(2),
      two_yearly: (base * 24 * 0.78).toFixed(2),
      three_yearly: (base * 36 * 0.72).toFixed(2),
    }));
  };

  const handleSave = () => {
    if (!name.trim() || !groupId) {
      toast.error(t('plans.requiredFields'));
      return;
    }
    const prices: PlanPrices = {};
    for (const p of ALL_PERIOD_KEYS) {
      const c = majorInputToCents(priceInputs[p]);
      prices[p] = c;
    }
    saveMut.mutate({
      id: editing?.id,
      group_id: Number(groupId),
      name: name.trim(),
      content: content.trim() || null,
      transfer_enable: Number(transferGb) || 0,
      speed_limit: speedLimit.trim() ? Number(speedLimit) : null,
      device_limit: deviceLimit.trim() ? Number(deviceLimit) : null,
      capacity_limit: capacityLimit.trim() ? Number(capacityLimit) : null,
      reset_traffic_method: resetMethod === '' ? null : (Number(resetMethod) as ResetTrafficMethod),
      tags,
      show: showFlag,
      sell: sellFlag,
      renew: renewFlag,
      prices,
      force_update: editing ? forceUpdate : undefined,
    });
  };

  const columns: DataTableColumn<ConsolePlanDTO>[] = [
    ...(sortMode
      ? [
          {
            key: 'order',
            header: t('common.order'),
            render: (_r: ConsolePlanDTO, idx: number) => (
              <div className="flex items-center gap-1">
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={idx === 0}
                  onClick={() => setOrderedPlans((prev) => moveArrayItem(prev, idx, -1))}
                  className="h-7 w-7"
                >
                  <ArrowUp className="h-3.5 w-3.5" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={idx === orderedPlans.length - 1}
                  onClick={() => setOrderedPlans((prev) => moveArrayItem(prev, idx, 1))}
                  className="h-7 w-7"
                >
                  <ArrowDown className="h-3.5 w-3.5" />
                </Button>
              </div>
            ),
          },
        ]
      : []),
    {
      key: 'id',
      header: t('common.id'),
      render: (p) => <span className="font-mono text-xs font-semibold tabular-nums">#{p.id}</span>,
    },
    {
      key: 'sell',
      header: t('plans.colSell'),
      render: (p) => (
        <Switch
          checked={p.sell}
          onChange={(v) => patchFlagsMut.mutate({ id: p.id, flags: { sell: v } })}
        />
      ),
    },
    {
      key: 'renew',
      header: t('plans.colRenew'),
      render: (p) => (
        <Switch
          checked={p.renew}
          onChange={(v) => patchFlagsMut.mutate({ id: p.id, flags: { renew: v } })}
        />
      ),
    },
    {
      key: 'name',
      header: t('plans.colPlan'),
      render: (p) => (
        <div className="space-y-0.5">
          <div className="flex items-center gap-2">
            <span className="font-medium text-[var(--ink-primary)]">{p.name}</span>
            {!p.show ? (
              <Badge variant="neutral" size="sm">
                {t('common.hidden')}
              </Badge>
            ) : null}
          </div>
          <div className="text-xs tabular-nums text-[var(--ink-muted)]">
            {p.transfer_enable} GB
            {p.speed_limit ? ` · ${p.speed_limit} Mbps` : ''}
            {p.device_limit ? ` · ${t('plans.devicesCount', { count: p.device_limit })}` : ''}
          </div>
        </div>
      ),
    },
    {
      key: 'users',
      header: t('plans.colUsersCap'),
      render: (p) => (
        <div className="font-mono text-xs tabular-nums">
          <span className="font-medium">{p.active_users_count}</span>
          <span className="text-[var(--ink-muted)]">
            {' '}
            / {p.capacity_limit != null ? p.capacity_limit : '∞'}
          </span>
        </div>
      ),
    },
    {
      key: 'group',
      header: t('plans.colGroup'),
      render: (p) => (
        <Badge variant="neutral" size="sm">
          {groupMap.get(p.group_id) ?? `#${p.group_id}`}
        </Badge>
      ),
    },
    {
      key: 'prices',
      header: t('plans.colPrices'),
      render: (p) => (
        <div className="flex max-w-xs flex-wrap gap-1">
          {ALL_PERIOD_KEYS.map((period) => {
            const c = p.prices?.[period];
            if (typeof c !== 'number') return null;
            return (
              <span
                key={period}
                className="inline-flex items-center gap-1 rounded-md border border-[var(--border-default)] bg-[var(--surface-subtle)]/50 px-2 py-0.5 text-[11px] tabular-nums text-[var(--ink-secondary)]"
              >
                <span className="text-[var(--ink-muted)]">{periodLabel(period)}</span>
                <span className="font-mono font-medium text-[var(--ink-primary)]">
                  {formatCents(c, currency)}
                </span>
              </span>
            );
          })}
        </div>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (p) => (
        <div className="flex items-center justify-end gap-1">
          <Button size="icon" variant="ghost" onClick={() => openModal(p)} className="h-8 w-8">
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            onClick={() => setDeleteTarget(p)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const rows = sortMode ? orderedPlans : (plansQuery.data ?? []);

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('plans.title')}
        description={t('plans.desc')}
        actions={
          <>
            {sortMode ? (
              <>
                <Button size="sm" variant="outline" onClick={() => setSortMode(false)}>
                  {t('common.cancel')}
                </Button>
                <Button
                  size="sm"
                  loading={reorderMut.isPending}
                  onClick={() => reorderMut.mutate(orderedPlans.map((p) => p.id))}
                  leftIcon={<Save className="h-3.5 w-3.5" />}
                >
                  {t('common.saveOrder')}
                </Button>
              </>
            ) : (
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setOrderedPlans([...(plansQuery.data ?? [])]);
                  setSortMode(true);
                }}
                leftIcon={<ArrowUpDown className="h-3.5 w-3.5" />}
              >
                {t('common.reorder')}
              </Button>
            )}
            <Button
              size="sm"
              onClick={() => openModal(null)}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('plans.addPlan')}
            </Button>
          </>
        }
      />

      <DataTable
        data={rows}
        columns={columns}
        rowKey={(p) => p.id}
        loading={plansQuery.isLoading}
        searchable={!sortMode}
        searchPlaceholder={t('plans.search')}
        emptyTitle={t('plans.empty')}
      />

      {/* Plan Create / Edit Modal */}
      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title={
          editing
            ? t('plans.editTitle', { id: editing.id, name: editing.name })
            : t('plans.createTitle')
        }
        size="xl"
        footer={
          <>
            <Button variant="outline" onClick={() => setModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button loading={saveMut.isPending} onClick={handleSave}>
              {editing ? t('plans.updateBtn') : t('plans.createBtn')}
            </Button>
          </>
        }
      >
        <div className="space-y-5">
          <div className="space-y-3">
            <div className="text-xs font-semibold tracking-wide text-[var(--ink-muted)] uppercase">
              {t('plans.sectionBasics')}
            </div>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
              <Input
                label={t('plans.name')}
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t('plans.namePlaceholder')}
              />
              <Select
                label={t('plans.group')}
                required
                value={groupId}
                onChange={(e) => setGroupId(e.target.value)}
                options={(groupsQuery.data ?? []).map((g) => ({
                  value: String(g.id),
                  label: `#${g.id} ${g.name}`,
                }))}
              />
              <Input
                label={t('plans.quotaGb')}
                type="number"
                min={0}
                required
                value={transferGb}
                onChange={(e) => setTransferGb(e.target.value)}
              />
              <Input
                label={t('plans.speedLimit')}
                type="number"
                min={0}
                value={speedLimit}
                onChange={(e) => setSpeedLimit(e.target.value)}
              />
              <Input
                label={t('plans.deviceLimit')}
                type="number"
                min={0}
                value={deviceLimit}
                onChange={(e) => setDeviceLimit(e.target.value)}
              />
              <Input
                label={t('plans.capacityLimit')}
                type="number"
                min={0}
                value={capacityLimit}
                onChange={(e) => setCapacityLimit(e.target.value)}
              />
              <Select
                label={t('plans.resetMethod')}
                value={resetMethod}
                onChange={(e) => setResetMethod(e.target.value)}
                options={[
                  { value: '', label: t('plans.resetDefault') },
                  { value: '0', label: t('plans.resetMonthFirst') },
                  { value: '1', label: t('plans.resetMonthOrder') },
                  { value: '2', label: t('plans.resetNone') },
                  { value: '3', label: t('plans.resetYearFirst') },
                  { value: '4', label: t('plans.resetYearOrder') },
                ]}
                containerClassName="sm:col-span-2 lg:col-span-3"
              />
            </div>
          </div>

          <TagChipInput
            label={t('plans.tags')}
            value={tags}
            onChange={setTags}
            placeholder={t('common.tagPlaceholder')}
          />

          {/* 8-Period Price Matrix */}
          <div className="space-y-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
            <div className="flex flex-wrap items-end justify-between gap-3">
              <div>
                <div className="text-sm font-semibold text-[var(--ink-primary)]">
                  {t('plans.priceMatrix', { currency })}
                </div>
                <div className="text-xs text-[var(--ink-muted)]">{t('plans.priceMatrixHint')}</div>
              </div>
              <div className="flex items-end gap-2">
                <Input
                  placeholder={t('plans.baseMonthly')}
                  type="number"
                  step="0.01"
                  value={baseMonthly}
                  onChange={(e) => setBaseMonthly(e.target.value)}
                  className="h-8 w-32 text-xs"
                />
                <Button
                  size="sm"
                  variant="outline"
                  onClick={applyMonthlyAutoCalc}
                  leftIcon={<Calculator className="h-3.5 w-3.5" />}
                >
                  {t('plans.autoFill')}
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() =>
                    setPriceInputs({
                      monthly: '',
                      quarterly: '',
                      half_yearly: '',
                      yearly: '',
                      two_yearly: '',
                      three_yearly: '',
                      onetime: '',
                      reset_traffic: '',
                    })
                  }
                >
                  {t('common.clear')}
                </Button>
              </div>
            </div>

            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              {ALL_PERIOD_KEYS.map((period) => (
                <Input
                  key={period}
                  label={periodLabel(period)}
                  type="number"
                  step="0.01"
                  min={0}
                  value={priceInputs[period]}
                  onChange={(e) =>
                    setPriceInputs((prev) => ({ ...prev, [period]: e.target.value }))
                  }
                  placeholder={t('plans.priceDisabled')}
                />
              ))}
            </div>
          </div>

          {/* Markdown Description + Live Preview */}
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <span className="text-sm font-medium text-[var(--ink-primary)]">
                {t('plans.markdownLabel')}
              </span>
              <div className="flex items-center gap-2">
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => setContent(t('plans.templateMd'))}
                >
                  {t('plans.useTemplate')}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => setShowPreview((p) => !p)}
                  leftIcon={<Eye className="h-3.5 w-3.5" />}
                >
                  {showPreview ? t('common.hidePreview') : t('common.showPreview')}
                </Button>
              </div>
            </div>
            <div
              className={`grid gap-4 ${showPreview ? 'grid-cols-1 lg:grid-cols-2' : 'grid-cols-1'}`}
            >
              <Textarea
                rows={7}
                value={content}
                onChange={(e) => setContent(e.target.value)}
                placeholder={t('plans.markdownPlaceholder')}
                className="font-mono text-xs"
              />
              {showPreview ? (
                <div className="max-h-52 overflow-y-auto rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
                  {content.trim() ? (
                    <MarkdownView content={content} />
                  ) : (
                    <span className="text-xs text-[var(--ink-muted)]">
                      {t('common.livePreview')}
                    </span>
                  )}
                </div>
              ) : null}
            </div>
          </div>

          {/* Toggles */}
          <div className="grid grid-cols-1 gap-3 border-t border-[var(--border-default)] pt-4 sm:grid-cols-3">
            <Switch checked={showFlag} onChange={setShowFlag} label={t('plans.visibleStore')} />
            <Switch checked={sellFlag} onChange={setSellFlag} label={t('plans.openPurchase')} />
            <Switch checked={renewFlag} onChange={setRenewFlag} label={t('plans.allowRenewal')} />
          </div>

          {editing ? (
            <div className="rounded-xl border border-amber-500/25 bg-amber-500/[0.04] p-3.5">
              <Switch
                checked={forceUpdate}
                onChange={setForceUpdate}
                label={t('plans.forceUpdate')}
                description={t('plans.forceUpdateDesc')}
              />
            </div>
          ) : null}
        </div>
      </Modal>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) deleteMut.mutate(deleteTarget.id);
        }}
        title={t('plans.deleteTitle')}
        description={t('plans.deleteDesc', { name: deleteTarget?.name ?? '' })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteMut.isPending}
      />
    </div>
  );
}
