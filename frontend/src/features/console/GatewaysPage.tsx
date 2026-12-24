import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Check,
  Copy,
  Edit3,
  Info,
  Plus,
  Save,
  Trash2,
  Webhook,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  createGateway,
  deleteGateway,
  getConsoleGateways,
  getGatewayDrivers,
  getGatewayDriverSchema,
  reorderGateways,
  toggleGateway,
  updateGateway,
} from '@/api/console';
import {
  Badge,
  Button,
  ConfirmDialog,
  DataTable,
  Input,
  Modal,
  Select,
  Spinner,
  Switch,
  Textarea,
  copyToClipboard,
  formatCents,
  type DataTableColumn,
} from '@/components/ui';
import type { ConsoleGatewayDTO, ConsoleGatewaySavePayload } from '@/types/console';
import {
  ConsolePageHeader,
  centsToMajorInput,
  majorInputToCents,
  moveArrayItem,
  showErrorToast,
  useCurrencySymbol,
} from './shared';
import {
  getGatewayDriverLabel,
  getSchemaFieldCopy,
  useInfraT,
} from './consoleI18nInfra';

const STATIC_WEBHOOK_DRIVERS = new Set(['BTCPay', 'Coinbase']);

export function GatewaysPage() {
  const { t } = useInfraT();
  const queryClient = useQueryClient();
  const currency = useCurrencySymbol();

  const [sortMode, setSortMode] = useState(false);
  const [ordered, setOrdered] = useState<ConsoleGatewayDTO[]>([]);
  const [deleteTarget, setDeleteTarget] = useState<ConsoleGatewayDTO | null>(null);

  // Create / Edit Modal
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<ConsoleGatewayDTO | null>(null);
  const [name, setName] = useState('');
  const [driver, setDriver] = useState('');
  const [icon, setIcon] = useState('');
  const [notifyDomain, setNotifyDomain] = useState('');
  const [feePercent, setFeePercent] = useState('0');
  const [feeFixed, setFeeFixed] = useState('0');
  const [enable, setEnable] = useState(true);
  const [driverConfig, setDriverConfig] = useState<Record<string, unknown>>({});
  const [nameError, setNameError] = useState('');
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [copiedWebhookId, setCopiedWebhookId] = useState<number | 'modal' | null>(null);

  const markWebhookCopied = (target: number | 'modal') => {
    setCopiedWebhookId(target);
    window.setTimeout(() => {
      setCopiedWebhookId((cur) => (cur === target ? null : cur));
    }, 1800);
  };

  const gatewaysQuery = useQuery({
    queryKey: ['console', 'gateways'],
    queryFn: getConsoleGateways,
  });

  const driversQuery = useQuery({
    queryKey: ['console', 'gateway-drivers'],
    queryFn: getGatewayDrivers,
  });

  const schemaQuery = useQuery({
    queryKey: ['console', 'gateway-driver-schema', driver],
    queryFn: () => getGatewayDriverSchema(driver),
    enabled: modalOpen && Boolean(driver),
  });

  useEffect(() => {
    if (modalOpen && !driver && driversQuery.data?.length) {
      setDriver(driversQuery.data[0]);
    }
  }, [modalOpen, driver, driversQuery.data]);

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ['console', 'gateways'] });
  };

  const saveMut = useMutation({
    mutationFn: (payload: ConsoleGatewaySavePayload) =>
      payload.id ? updateGateway(payload.id, payload) : createGateway(payload),
    onSuccess: () => {
      toast.success(editing ? t('gateways.toast.updated') : t('gateways.toast.created'));
      setModalOpen(false);
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('gateways.toast.saveFail')),
  });

  const toggleMut = useMutation({
    mutationFn: toggleGateway,
    onSuccess: invalidate,
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const deleteMut = useMutation({
    mutationFn: deleteGateway,
    onSuccess: () => {
      toast.success(t('gateways.toast.deleted'));
      setDeleteTarget(null);
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const reorderMut = useMutation({
    mutationFn: reorderGateways,
    onSuccess: () => {
      toast.success(t('gateways.toast.orderSaved'));
      setSortMode(false);
      invalidate();
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const openModal = (gw: ConsoleGatewayDTO | null) => {
    setEditing(gw);
    setNameError('');
    setFieldErrors({});
    if (gw) {
      setName(gw.name);
      setDriver(gw.driver);
      setIcon(gw.icon ?? '');
      setNotifyDomain(gw.notify_domain ?? '');
      setFeePercent(String(gw.handling_fee_percent ?? 0));
      setFeeFixed(centsToMajorInput(gw.handling_fee_fixed));
      setEnable(gw.enable);
      setDriverConfig({ ...(gw.config ?? {}) });
    } else {
      setName('');
      setDriver(driversQuery.data?.[0] ?? 'AlipayF2F');
      setIcon('');
      setNotifyDomain('');
      setFeePercent('0');
      setFeeFixed('0.00');
      setEnable(true);
      setDriverConfig({});
    }
    setModalOpen(true);
  };

  const handleSave = () => {
    let hasErr = false;
    if (!name.trim()) {
      setNameError(t('gateways.err.nameRequired'));
      hasErr = true;
    } else {
      setNameError('');
    }
    if (!driver) {
      toast.error(t('gateways.err.driverRequired'));
      return;
    }

    const nextFieldErrors: Record<string, string> = {};
    for (const field of schemaQuery.data ?? []) {
      if (field.required && field.type !== 'switch') {
        const raw = driverConfig[field.key];
        if (raw === undefined || raw === null || String(raw).trim() === '') {
          const copy = getSchemaFieldCopy(t, field.key, field.label, field.description);
          nextFieldErrors[field.key] = t('gateways.err.fieldRequired', { field: copy.label });
          hasErr = true;
        }
      }
    }
    setFieldErrors(nextFieldErrors);

    if (hasErr) {
      toast.error(t('gateways.err.required'));
      return;
    }
    saveMut.mutate({
      id: editing?.id,
      name: name.trim(),
      driver,
      icon: icon.trim() || null,
      notify_domain: notifyDomain.trim() || null,
      handling_fee_percent: Number(feePercent) || 0,
      handling_fee_fixed: majorInputToCents(feeFixed) ?? 0,
      enable,
      config: driverConfig,
    });
  };

  const columns: DataTableColumn<ConsoleGatewayDTO>[] = [
    ...(sortMode
      ? [
          {
            key: 'order',
            header: t('common.order'),
            render: (_r: ConsoleGatewayDTO, idx: number) => (
              <div className="flex items-center gap-1">
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={idx === 0}
                  onClick={() => setOrdered((prev) => moveArrayItem(prev, idx, -1))}
                  className="h-7 w-7"
                >
                  <ArrowUp className="h-3.5 w-3.5" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={idx === ordered.length - 1}
                  onClick={() => setOrdered((prev) => moveArrayItem(prev, idx, 1))}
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
      header: t('gateways.col.id'),
      render: (g) => <span className="font-mono text-xs tabular-nums">#{g.id}</span>,
    },
    {
      key: 'enable',
      header: t('gateways.col.enabled'),
      render: (g) => <Switch checked={g.enable} onChange={() => toggleMut.mutate(g.id)} />,
    },
    {
      key: 'name',
      header: t('gateways.col.name'),
      render: (g) => (
        <div className="flex items-center gap-2">
          {g.icon ? (
            <img src={g.icon} alt="" className="h-5 w-5 rounded object-contain" />
          ) : null}
          <span className="font-medium text-[var(--ink-primary)]">{g.name}</span>
        </div>
      ),
    },
    {
      key: 'driver',
      header: t('gateways.col.driver'),
      render: (g) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge variant="primary" size="sm">
            {getGatewayDriverLabel(t, g.driver)}
          </Badge>
          {STATIC_WEBHOOK_DRIVERS.has(g.driver) ? (
            <Badge variant="warning" size="sm">
              {t('gateways.staticWebhook')}
            </Badge>
          ) : null}
        </div>
      ),
    },
    {
      key: 'fees',
      header: t('gateways.col.fee'),
      render: (g) => (
        <span className="font-mono text-xs tabular-nums text-[var(--ink-secondary)]">
          {g.handling_fee_percent > 0 ? `${g.handling_fee_percent}%` : '0%'}
          {g.handling_fee_fixed > 0 ? ` + ${formatCents(g.handling_fee_fixed, currency)}` : ''}
        </span>
      ),
    },
    {
      key: 'notify_url',
      header: t('gateways.col.webhook'),
      render: (g) => {
        const isCopied = copiedWebhookId === g.id;
        return (
          <button
            type="button"
            onClick={async () => {
              if (await copyToClipboard(g.notify_url)) {
                markWebhookCopied(g.id);
                toast.success(t('gateways.toast.webhookCopied'));
              }
            }}
            title={g.notify_url}
            className="inline-flex max-w-[270px] items-center gap-1.5 rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/70 px-2.5 py-1 font-mono text-[11px] text-[var(--ink-secondary)] transition-colors hover:border-[var(--accent-primary)]/40 hover:text-[var(--accent-primary)] cursor-pointer"
          >
            <span className="truncate">{g.notify_url}</span>
            {isCopied ? (
              <Check className="h-3 w-3 shrink-0 text-emerald-500" />
            ) : (
              <Copy className="h-3 w-3 shrink-0" />
            )}
          </button>
        );
      },
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (g) => (
        <div className="flex items-center justify-end gap-0.5">
          <Button
            size="icon"
            variant="ghost"
            title={t('common.edit')}
            onClick={() => openModal(g)}
            className="h-8 w-8"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('common.delete')}
            onClick={() => setDeleteTarget(g)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const activeDriverLabel = getGatewayDriverLabel(t, driver);

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('gateways.title')}
        description={t('gateways.description')}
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
                  onClick={() => reorderMut.mutate(ordered.map((g) => g.id))}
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
                  setOrdered([...(gatewaysQuery.data ?? [])]);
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
              {t('gateways.addGateway')}
            </Button>
          </>
        }
      />

      {/* Step-by-step Callback URL Guide */}
      <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4 shadow-[var(--shadow-card)]">
        <div className="flex items-center gap-2 text-xs font-semibold text-[var(--ink-primary)]">
          <Webhook className="h-4 w-4 text-[var(--accent-primary)]" />
          <span>{t('gateways.guide.title')}</span>
        </div>
        <div className="mt-2.5 grid grid-cols-1 gap-2 text-xs text-[var(--ink-secondary)] md:grid-cols-2">
          <div className="flex items-start gap-2 rounded-lg bg-[var(--surface-subtle)]/55 px-3 py-2">
            <span className="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-[var(--accent-primary)] text-[10px] font-bold text-white">
              1
            </span>
            <span>{t('gateways.guide.step1')}</span>
          </div>
          <div className="flex items-start gap-2 rounded-lg bg-[var(--surface-subtle)]/55 px-3 py-2">
            <span className="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-[var(--accent-primary)] text-[10px] font-bold text-white">
              2
            </span>
            <span>{t('gateways.guide.step2')}</span>
          </div>
        </div>
        <div className="mt-2.5 flex items-start gap-2 text-xs leading-relaxed text-[var(--ink-muted)]">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--accent-primary)]" />
          <span>{t('gateways.guide.portNote')}</span>
        </div>
      </div>

      <DataTable
        data={sortMode ? ordered : (gatewaysQuery.data ?? [])}
        columns={columns}
        rowKey={(g) => g.id}
        loading={gatewaysQuery.isLoading}
        searchable={!sortMode}
        searchPlaceholder={t('gateways.searchPlaceholder')}
        emptyTitle={t('gateways.emptyTitle')}
        emptyDescription={t('gateways.emptyDesc')}
        emptyAction={
          <Button
            size="sm"
            onClick={() => openModal(null)}
            leftIcon={<Plus className="h-3.5 w-3.5" />}
          >
            {t('gateways.addGateway')}
          </Button>
        }
      />

      {/* Gateway Create/Edit Modal with Localized Dynamic Driver Schema */}
      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title={
          editing
            ? t('gateways.modal.editTitle', { name: editing.name })
            : t('gateways.modal.createTitle')
        }
        size="lg"
        footer={
          <>
            <Button variant="outline" onClick={() => setModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button loading={saveMut.isPending} onClick={handleSave}>
              {t('gateways.modal.save')}
            </Button>
          </>
        }
      >
        <div className="space-y-5">
          {editing?.notify_url ? (
            <div className="space-y-2 rounded-xl border border-[var(--accent-primary)]/25 bg-[var(--accent-soft)]/45 p-3.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--accent-primary)]">
                  <Webhook className="h-3.5 w-3.5" />
                  {t('gateways.modal.webhookBoxTitle')}
                </span>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={async () => {
                    if (await copyToClipboard(editing.notify_url)) {
                      markWebhookCopied('modal');
                      toast.success(t('gateways.toast.webhookCopied'));
                    }
                  }}
                  leftIcon={
                    copiedWebhookId === 'modal' ? (
                      <Check className="h-3.5 w-3.5 text-emerald-500" />
                    ) : (
                      <Copy className="h-3.5 w-3.5" />
                    )
                  }
                  className="h-7 px-2.5 text-xs"
                >
                  {copiedWebhookId === 'modal' ? t('common.copied') : t('common.copy')}
                </Button>
              </div>
              <code className="block break-all rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] px-3 py-2 font-mono text-xs text-[var(--ink-primary)]">
                {editing.notify_url}
              </code>
              <p className="text-[11px] leading-relaxed text-[var(--ink-secondary)]">
                {t('gateways.modal.webhookBoxHint')}
              </p>
            </div>
          ) : null}

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <Input
              label={t('gateways.modal.displayName')}
              required
              value={name}
              error={nameError}
              onChange={(e) => {
                setName(e.target.value);
                if (nameError) setNameError('');
              }}
              placeholder={t('gateways.modal.displayNamePlaceholder')}
            />
            <Select
              label={t('gateways.modal.driver')}
              required
              value={driver}
              onChange={(e) => {
                setDriver(e.target.value);
                setFieldErrors({});
                if (!editing || e.target.value !== editing.driver) {
                  setDriverConfig({});
                }
              }}
              options={(
                driversQuery.data ?? [
                  'AlipayF2F',
                  'EPay',
                  'MGate',
                  'BTCPay',
                  'Coinbase',
                  'CoinPayments',
                ]
              ).map((d) => ({ value: d, label: getGatewayDriverLabel(t, d) }))}
            />
            <Input
              label={t('gateways.modal.iconUrl')}
              value={icon}
              onChange={(e) => setIcon(e.target.value)}
              placeholder="https://..."
            />
            <Input
              label={t('gateways.modal.notifyDomain')}
              value={notifyDomain}
              hint={t('gateways.modal.notifyDomainHint')}
              onChange={(e) => setNotifyDomain(e.target.value)}
              placeholder={t('gateways.modal.notifyDomainPlaceholder')}
            />
            <Input
              label={t('gateways.modal.feePercent')}
              type="number"
              step="0.1"
              min={0}
              max={100}
              value={feePercent}
              onChange={(e) => setFeePercent(e.target.value)}
            />
            <Input
              label={t('gateways.modal.feeFixed', { currency })}
              type="number"
              step="0.01"
              min={0}
              value={feeFixed}
              onChange={(e) => setFeeFixed(e.target.value)}
            />
          </div>

          {Number(feePercent) > 0 || Number(feeFixed) > 0 ? (
            <div className="rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/50 px-3 py-2 text-xs text-[var(--ink-secondary)] tabular-nums">
              {t('gateways.modal.feePreview', {
                currency,
                fee: (100 * ((Number(feePercent) || 0) / 100) + (Number(feeFixed) || 0)).toFixed(2),
              })}
            </div>
          ) : null}

          {/* Dynamic Driver Schema Form */}
          <div className="space-y-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="text-sm font-semibold text-[var(--ink-primary)]">
                {t('gateways.modal.driverConfigTitle', { driver: activeDriverLabel })}
              </div>
              {(schemaQuery.data ?? []).filter((f) => f.required).length > 0 ? (
                <Badge variant="neutral" size="sm" className="tabular-nums">
                  {t('gateways.modal.requiredFieldsBadge', {
                    count: (schemaQuery.data ?? []).filter((f) => f.required).length,
                  })}
                </Badge>
              ) : null}
            </div>
            {schemaQuery.isLoading ? (
              <div className="flex h-20 items-center justify-center">
                <Spinner />
              </div>
            ) : (schemaQuery.data ?? []).length === 0 ? (
              <div className="text-xs text-[var(--ink-muted)]">
                {t('gateways.modal.noDriverFields', { driver: activeDriverLabel })}
              </div>
            ) : (
              <div className="grid grid-cols-1 gap-3.5">
                {(schemaQuery.data ?? []).map((field) => {
                  const val = driverConfig[field.key];
                  const copy = getSchemaFieldCopy(t, field.key, field.label, field.description);
                  const fieldType = field.type as string;
                  const fieldErr = fieldErrors[field.key];
                  const clearFieldErr = () => {
                    if (fieldErr) {
                      setFieldErrors((prev) => {
                        const next = { ...prev };
                        delete next[field.key];
                        return next;
                      });
                    }
                  };
                  if (fieldType === 'switch') {
                    return (
                      <Switch
                        key={field.key}
                        checked={Boolean(val)}
                        onChange={(checked) =>
                          setDriverConfig((prev) => ({ ...prev, [field.key]: checked }))
                        }
                        label={copy.label}
                        description={copy.description}
                      />
                    );
                  }
                  if (fieldType === 'textarea') {
                    return (
                      <Textarea
                        key={field.key}
                        label={copy.label}
                        required={field.required}
                        error={fieldErr}
                        hint={copy.description}
                        placeholder={field.placeholder}
                        rows={4}
                        value={String(val ?? '')}
                        onChange={(e) => {
                          setDriverConfig((prev) => ({ ...prev, [field.key]: e.target.value }));
                          clearFieldErr();
                        }}
                        className="font-mono text-xs"
                      />
                    );
                  }
                  if (fieldType === 'select') {
                    return (
                      <Select
                        key={field.key}
                        label={copy.label}
                        required={field.required}
                        error={fieldErr}
                        hint={copy.description}
                        value={String(val ?? '')}
                        onChange={(e) => {
                          setDriverConfig((prev) => ({ ...prev, [field.key]: e.target.value }));
                          clearFieldErr();
                        }}
                        options={field.options ?? []}
                      />
                    );
                  }
                  return (
                    <Input
                      key={field.key}
                      label={copy.label}
                      required={field.required}
                      error={fieldErr}
                      hint={copy.description}
                      placeholder={field.placeholder}
                      type={
                        fieldType === 'password' || fieldType === 'secret'
                          ? 'password'
                          : fieldType === 'number'
                            ? 'number'
                            : 'text'
                      }
                      value={String(val ?? '')}
                      onChange={(e) => {
                        setDriverConfig((prev) => ({
                          ...prev,
                          [field.key]:
                            fieldType === 'number' ? Number(e.target.value) : e.target.value,
                        }));
                        clearFieldErr();
                      }}
                    />
                  );
                })}
              </div>
            )}
          </div>

          <Switch
            checked={enable}
            onChange={setEnable}
            label={t('gateways.modal.enableCheckout')}
          />
        </div>
      </Modal>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) deleteMut.mutate(deleteTarget.id);
        }}
        title={t('gateways.deleteConfirm.title')}
        description={t('gateways.deleteConfirm.desc', { name: deleteTarget?.name ?? '' })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteMut.isPending}
      />
    </div>
  );
}
