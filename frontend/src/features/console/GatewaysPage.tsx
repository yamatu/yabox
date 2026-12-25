import { Fragment, useEffect, useState } from 'react';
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
import type {
  ConsoleGatewayDTO,
  ConsoleGatewaySavePayload,
  GatewayDriverFieldSchema,
} from '@/types/console';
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
  getSchemaFieldOptionLabel,
  normalizeGatewayDriver,
  useInfraT,
} from './consoleI18nInfra';

const STATIC_WEBHOOK_DRIVERS = new Set(['BTCPay', 'Coinbase']);
const DEFAULT_DRIVERS = [
  'AlipayF2F',
  'EPay',
  'MGate',
  'BTCPay',
  'Coinbase',
  'CoinPayments',
];
const EPAY_V1_CREDENTIAL_KEYS = new Set(['key']);
const EPAY_V2_CREDENTIAL_KEYS = new Set(['merchant_private_key', 'platform_public_key']);
const EPAY_ALL_CREDENTIAL_KEYS = new Set(['key', 'merchant_private_key', 'platform_public_key']);

function resolveSelectValue(field: GatewayDriverFieldSchema, raw: unknown): string {
  const opts = field.options ?? [];
  const str = raw !== undefined && raw !== null ? String(raw).trim() : '';
  if (str) {
    const exact = opts.find((o) => o.value === str);
    if (exact) return exact.value;
    const lower = str.toLowerCase();
    const ci = opts.find((o) => o.value.toLowerCase() === lower);
    if (ci) return ci.value;
    return str;
  }
  if (field.default !== undefined && field.default !== '') {
    return field.default;
  }
  return opts[0]?.value ?? '';
}

function resolveEpayApiVersion(
  config: Record<string, unknown>,
  schema: GatewayDriverFieldSchema[],
): 'auto' | 'v1' | 'v2' {
  const field = schema.find((f) => f.key === 'api_version');
  const raw = String(config.api_version ?? field?.default ?? 'auto')
    .trim()
    .toLowerCase();
  if (raw === 'v1' || raw === 'v2') return raw;
  return 'auto';
}

function isSchemaFieldVisible(
  field: GatewayDriverFieldSchema,
  isEPay: boolean,
  epayApiVersion: 'auto' | 'v1' | 'v2',
): boolean {
  if (!isEPay) return true;
  if (epayApiVersion === 'v1' && EPAY_V2_CREDENTIAL_KEYS.has(field.key)) {
    return false;
  }
  if (epayApiVersion === 'v2' && EPAY_V1_CREDENTIAL_KEYS.has(field.key)) {
    return false;
  }
  return true;
}

function isSchemaFieldRequired(
  field: GatewayDriverFieldSchema,
  isEPay: boolean,
  epayApiVersion: 'auto' | 'v1' | 'v2',
): boolean {
  if (field.required) return true;
  if (!isEPay) return false;
  if (epayApiVersion === 'v1' && EPAY_V1_CREDENTIAL_KEYS.has(field.key)) {
    return true;
  }
  if (epayApiVersion === 'v2' && EPAY_V2_CREDENTIAL_KEYS.has(field.key)) {
    return true;
  }
  return false;
}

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

  const normalizedDriver = normalizeGatewayDriver(driver, driversQuery.data);
  const isEPay = normalizedDriver === 'EPay';

  const schemaQuery = useQuery({
    queryKey: ['console', 'gateway-driver-schema', normalizedDriver],
    queryFn: () => getGatewayDriverSchema(normalizedDriver),
    enabled: modalOpen && Boolean(normalizedDriver),
  });

  useEffect(() => {
    if (!modalOpen || !driversQuery.data?.length) return;
    if (!driver) {
      setDriver(driversQuery.data[0]);
      return;
    }
    const canonical = normalizeGatewayDriver(driver, driversQuery.data);
    if (canonical !== driver) {
      setDriver(canonical);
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

  const schemaFields = schemaQuery.data ?? [];
  const epayApiVersion = resolveEpayApiVersion(driverConfig, schemaFields);
  const hasEpayV2Fields = schemaFields.some((f) => EPAY_V2_CREDENTIAL_KEYS.has(f.key));
  const visibleSchemaFields = schemaFields.filter((f) =>
    isSchemaFieldVisible(f, isEPay, epayApiVersion),
  );
  const requiredVisibleCount = visibleSchemaFields.filter((f) =>
    isSchemaFieldRequired(f, isEPay, epayApiVersion),
  ).length;
  const firstEpayCredentialKey =
    isEPay && epayApiVersion === 'auto' && hasEpayV2Fields
      ? visibleSchemaFields.find((f) => EPAY_ALL_CREDENTIAL_KEYS.has(f.key))?.key
      : undefined;

  const openModal = (gw: ConsoleGatewayDTO | null) => {
    setEditing(gw);
    setNameError('');
    setFieldErrors({});
    if (gw) {
      setName(gw.name);
      setDriver(normalizeGatewayDriver(gw.driver, driversQuery.data));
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
    if (!normalizedDriver) {
      toast.error(t('gateways.err.driverRequired'));
      return;
    }

    const nextFieldErrors: Record<string, string> = {};
    for (const field of visibleSchemaFields) {
      const fieldType = field.type as string;
      if (
        isSchemaFieldRequired(field, isEPay, epayApiVersion) &&
        fieldType !== 'switch' &&
        fieldType !== 'checkbox'
      ) {
        const raw =
          fieldType === 'select'
            ? resolveSelectValue(field, driverConfig[field.key])
            : driverConfig[field.key];
        if (raw === undefined || raw === null || String(raw).trim() === '') {
          const copy = getSchemaFieldCopy(
            t,
            field.key,
            field.label,
            field.description,
            field.placeholder,
          );
          nextFieldErrors[field.key] = t('gateways.err.fieldRequired', { field: copy.label });
          hasErr = true;
        }
      }
    }

    if (isEPay && hasEpayV2Fields && epayApiVersion === 'auto') {
      const hasV1Key = Boolean(String(driverConfig.key ?? '').trim());
      const hasV2Priv = Boolean(String(driverConfig.merchant_private_key ?? '').trim());
      const hasV2Pub = Boolean(String(driverConfig.platform_public_key ?? '').trim());
      if (hasV2Priv && !hasV2Pub) {
        nextFieldErrors.platform_public_key = t('gateways.err.epayV2PairRequired');
        hasErr = true;
      } else if (!hasV2Priv && hasV2Pub) {
        nextFieldErrors.merchant_private_key = t('gateways.err.epayV2PairRequired');
        hasErr = true;
      } else if (!hasV1Key && !hasV2Priv && !hasV2Pub) {
        nextFieldErrors.key = t('gateways.err.epayCredentialRequired');
        hasErr = true;
      }
    }
    setFieldErrors(nextFieldErrors);

    if (hasErr) {
      toast.error(t('gateways.err.required'));
      return;
    }

    const configToSave: Record<string, unknown> = { ...driverConfig };
    for (const field of visibleSchemaFields) {
      const fieldType = field.type as string;
      if (fieldType === 'select') {
        configToSave[field.key] = resolveSelectValue(field, configToSave[field.key]);
      } else if (typeof configToSave[field.key] === 'string') {
        configToSave[field.key] = (configToSave[field.key] as string).trim();
      }
    }

    saveMut.mutate({
      id: editing?.id,
      name: name.trim(),
      driver: normalizedDriver,
      icon: icon.trim() || null,
      notify_domain: notifyDomain.trim() || null,
      handling_fee_percent: Number(feePercent) || 0,
      handling_fee_fixed: majorInputToCents(feeFixed) ?? 0,
      enable,
      config: configToSave,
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
      render: (g) => {
        const canonical = normalizeGatewayDriver(g.driver, driversQuery.data);
        return (
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge variant="primary" size="sm">
              {getGatewayDriverLabel(t, canonical)}
            </Badge>
            {STATIC_WEBHOOK_DRIVERS.has(canonical) ? (
              <Badge variant="warning" size="sm">
                {t('gateways.staticWebhook')}
              </Badge>
            ) : null}
          </div>
        );
      },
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

  const activeDriverLabel = getGatewayDriverLabel(t, normalizedDriver);
  const baseDrivers = driversQuery.data?.length ? driversQuery.data : DEFAULT_DRIVERS;
  const availableDrivers =
    normalizedDriver && !baseDrivers.includes(normalizedDriver)
      ? [...baseDrivers, normalizedDriver]
      : baseDrivers;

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
                {isEPay
                  ? t('gateways.modal.webhookBoxHintEpay')
                  : t('gateways.modal.webhookBoxHint')}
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
              value={normalizedDriver}
              onChange={(e) => {
                const nextDriver = normalizeGatewayDriver(e.target.value, driversQuery.data);
                const editingDriver = editing
                  ? normalizeGatewayDriver(editing.driver, driversQuery.data)
                  : '';
                setDriver(nextDriver);
                setFieldErrors({});
                if (editing && nextDriver === editingDriver) {
                  setDriverConfig({ ...(editing.config ?? {}) });
                } else {
                  setDriverConfig({});
                }
              }}
              options={availableDrivers.map((d) => ({
                value: d,
                label: getGatewayDriverLabel(t, d),
              }))}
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
              {requiredVisibleCount > 0 ? (
                <Badge variant="neutral" size="sm" className="tabular-nums">
                  {t('gateways.modal.requiredFieldsBadge', {
                    count: requiredVisibleCount,
                  })}
                </Badge>
              ) : null}
            </div>
            {isEPay ? (
              <div className="rounded-lg border border-[var(--accent-primary)]/20 bg-[var(--accent-soft)]/35 px-3 py-2.5 text-xs leading-relaxed text-[var(--ink-secondary)]">
                <div className="flex items-start gap-2">
                  <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--accent-primary)]" />
                  <div className="space-y-1">
                    <p>{t('gateways.epay.tipNotify')}</p>
                    <p>{t('gateways.epay.tipVersion')}</p>
                  </div>
                </div>
              </div>
            ) : null}
            {schemaQuery.isLoading ? (
              <div className="flex h-20 items-center justify-center">
                <Spinner />
              </div>
            ) : visibleSchemaFields.length === 0 ? (
              <div className="text-xs text-[var(--ink-muted)]">
                {t('gateways.modal.noDriverFields', { driver: activeDriverLabel })}
              </div>
            ) : (
              <div className="grid grid-cols-1 gap-3.5">
                {visibleSchemaFields.map((field) => {
                  const val = driverConfig[field.key];
                  const copy = getSchemaFieldCopy(
                    t,
                    field.key,
                    field.label,
                    field.description,
                    field.placeholder,
                  );
                  const fieldType = field.type as string;
                  const effectiveRequired = isSchemaFieldRequired(field, isEPay, epayApiVersion);
                  const fieldErr = fieldErrors[field.key];
                  const clearEpayCredentialErrors = () => {
                    setFieldErrors((prev) => {
                      if (
                        !prev.key &&
                        !prev.merchant_private_key &&
                        !prev.platform_public_key
                      ) {
                        return prev;
                      }
                      const next = { ...prev };
                      delete next.key;
                      delete next.merchant_private_key;
                      delete next.platform_public_key;
                      return next;
                    });
                  };
                  const clearFieldErr = () => {
                    if (isEPay && EPAY_ALL_CREDENTIAL_KEYS.has(field.key)) {
                      clearEpayCredentialErrors();
                      return;
                    }
                    if (fieldErr) {
                      setFieldErrors((prev) => {
                        const next = { ...prev };
                        delete next[field.key];
                        return next;
                      });
                    }
                  };

                  let control: JSX.Element;
                  if (fieldType === 'switch' || fieldType === 'checkbox') {
                    control = (
                      <Switch
                        checked={Boolean(val)}
                        onChange={(checked) =>
                          setDriverConfig((prev) => ({ ...prev, [field.key]: checked }))
                        }
                        label={copy.label}
                        description={copy.description}
                      />
                    );
                  } else if (fieldType === 'textarea') {
                    control = (
                      <Textarea
                        label={copy.label}
                        required={effectiveRequired}
                        error={fieldErr}
                        hint={copy.description}
                        placeholder={copy.placeholder}
                        rows={4}
                        spellCheck={false}
                        autoComplete="off"
                        value={String(val ?? '')}
                        onChange={(e) => {
                          setDriverConfig((prev) => ({ ...prev, [field.key]: e.target.value }));
                          clearFieldErr();
                        }}
                        className="font-mono text-xs leading-relaxed break-all"
                      />
                    );
                  } else if (fieldType === 'select') {
                    control = (
                      <Select
                        label={copy.label}
                        required={effectiveRequired}
                        error={fieldErr}
                        hint={copy.description}
                        value={resolveSelectValue(field, val)}
                        onChange={(e) => {
                          setDriverConfig((prev) => ({ ...prev, [field.key]: e.target.value }));
                          clearFieldErr();
                          if (isEPay && field.key === 'api_version') {
                            clearEpayCredentialErrors();
                          }
                        }}
                        options={(field.options ?? []).map((opt) => ({
                          value: opt.value,
                          label: getSchemaFieldOptionLabel(t, field.key, opt.value, opt.label),
                        }))}
                      />
                    );
                  } else {
                    control = (
                      <Input
                        label={copy.label}
                        required={effectiveRequired}
                        error={fieldErr}
                        hint={copy.description}
                        placeholder={copy.placeholder}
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
                              fieldType === 'number'
                                ? e.target.value === ''
                                  ? ''
                                  : Number(e.target.value)
                                : e.target.value,
                          }));
                          clearFieldErr();
                        }}
                      />
                    );
                  }

                  return (
                    <Fragment key={field.key}>
                      {field.key === firstEpayCredentialKey ? (
                        <div className="rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)]/80 px-3 py-2 text-xs leading-relaxed text-[var(--ink-secondary)]">
                          {t('gateways.epay.autoCredentialsHint')}
                        </div>
                      ) : null}
                      {control}
                    </Fragment>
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
