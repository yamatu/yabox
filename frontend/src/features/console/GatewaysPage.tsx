import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Copy,
  Edit3,
  Plus,
  Save,
  Trash2,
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
    if (!name.trim() || !driver) {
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
      render: (g) => (
        <button
          type="button"
          onClick={async () => {
            if (await copyToClipboard(g.notify_url)) toast.success(t('gateways.toast.webhookCopied'));
          }}
          title={g.notify_url}
          className="inline-flex max-w-[260px] items-center gap-1.5 rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/70 px-2.5 py-1 font-mono text-[11px] text-[var(--ink-secondary)] transition-colors hover:text-[var(--accent-primary)] cursor-pointer"
        >
          <span className="truncate">{g.notify_url}</span>
          <Copy className="h-3 w-3 shrink-0" />
        </button>
      ),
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

      <DataTable
        data={sortMode ? ordered : (gatewaysQuery.data ?? [])}
        columns={columns}
        rowKey={(g) => g.id}
        loading={gatewaysQuery.isLoading}
        searchable={!sortMode}
        searchPlaceholder={t('gateways.searchPlaceholder')}
        emptyTitle={t('gateways.emptyTitle')}
        emptyDescription={t('gateways.emptyDesc')}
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
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <Input
              label={t('gateways.modal.displayName')}
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={t('gateways.modal.displayNamePlaceholder')}
            />
            <Select
              label={t('gateways.modal.driver')}
              required
              value={driver}
              onChange={(e) => {
                setDriver(e.target.value);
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

          {/* Dynamic Driver Schema Form */}
          <div className="space-y-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
            <div className="text-sm font-semibold text-[var(--ink-primary)]">
              {t('gateways.modal.driverConfigTitle', { driver: activeDriverLabel })}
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
              <div className="grid grid-cols-1 gap-3">
                {(schemaQuery.data ?? []).map((field) => {
                  const val = driverConfig[field.key];
                  const copy = getSchemaFieldCopy(t, field.key, field.label, field.description);
                  const fieldType = field.type as string;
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
                        hint={copy.description}
                        placeholder={field.placeholder}
                        rows={4}
                        value={String(val ?? '')}
                        onChange={(e) =>
                          setDriverConfig((prev) => ({ ...prev, [field.key]: e.target.value }))
                        }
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
                        hint={copy.description}
                        value={String(val ?? '')}
                        onChange={(e) =>
                          setDriverConfig((prev) => ({ ...prev, [field.key]: e.target.value }))
                        }
                        options={field.options ?? []}
                      />
                    );
                  }
                  return (
                    <Input
                      key={field.key}
                      label={copy.label}
                      required={field.required}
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
                      onChange={(e) =>
                        setDriverConfig((prev) => ({
                          ...prev,
                          [field.key]:
                            fieldType === 'number' ? Number(e.target.value) : e.target.value,
                        }))
                      }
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
