import { useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Area,
  AreaChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  Check,
  Copy,
  Edit3,
  Eye,
  EyeOff,
  HardDrive,
  Info,
  KeyRound,
  Link2,
  Plus,
  RefreshCw,
  Server,
  Terminal,
  Trash2,
  Unlink,
  Wifi,
  WifiOff,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  bindHostNodes,
  createHost,
  deleteHost,
  getConsoleNodes,
  getHostInstallCommand,
  getHostMetrics,
  getHostNodes,
  getHosts,
  getHostToken,
  patchNode,
  rotateHostToken,
  unbindHostNodes,
  updateHost,
} from '@/api/console';
import { runtime } from '@/lib/runtime';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  DataTable,
  Drawer,
  Input,
  Modal,
  Select,
  Spinner,
  StatCard,
  Switch,
  Textarea,
  copyToClipboard,
  formatBytes,
  formatRelativeTime,
  getProtocolColor,
  type DataTableColumn,
} from '@/components/ui';
import type { ConsoleHostDTO, ConsoleHostSavePayload } from '@/types/console';
import { ConsolePageHeader, formatSpeed, showErrorToast } from './shared';
import { useInfraT } from './consoleI18nInfra';

function LoadBar({ label, percent }: { label: string; percent: number }) {
  const clamped = Math.min(100, Math.max(0, Math.round(percent)));
  const color =
    clamped >= 85 ? 'bg-rose-500' : clamped >= 65 ? 'bg-amber-500' : 'bg-emerald-500';
  return (
    <div className="space-y-1">
      <div className="flex justify-between text-[11px] tabular-nums">
        <span className="text-[var(--ink-muted)]">{label}</span>
        <span className="font-mono font-medium text-[var(--ink-primary)]">{clamped}%</span>
      </div>
      <div className="h-1.5 w-24 overflow-hidden rounded-full bg-[var(--surface-subtle)]">
        <div className={`h-full rounded-full ${color}`} style={{ width: `${clamped}%` }} />
      </div>
    </div>
  );
}

export function HostsPage() {
  const { t, locale } = useInfraT();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const basePath = runtime.consolePrefix.replace(/\/+$/, '');

  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'online' | 'offline' | 'disabled'>('all');

  // Create/Edit Modal
  const [formOpen, setFormOpen] = useState(false);
  const [editingHost, setEditingHost] = useState<ConsoleHostDTO | null>(null);
  const [formName, setFormName] = useState('');
  const [formNameError, setFormNameError] = useState('');
  const [formNotes, setFormNotes] = useState('');
  const [formActive, setFormActive] = useState(true);
  const [deleteTarget, setDeleteTarget] = useState<ConsoleHostDTO | null>(null);
  const [installCopied, setInstallCopied] = useState(false);
  const [tokenCopied, setTokenCopied] = useState(false);

  // Detail Drawer
  const [detailHost, setDetailHost] = useState<ConsoleHostDTO | null>(null);
  const [metricRange, setMetricRange] = useState<'1h' | '6h' | '24h'>('24h');
  const [visibleSeries, setVisibleSeries] = useState({
    cpu: true,
    mem: true,
    disk: false,
    netIn: true,
    netOut: true,
  });

  // 3-minute auto-hide token
  const [revealedToken, setRevealedToken] = useState<string | null>(null);
  const [tokenCountdown, setTokenCountdown] = useState(0);
  const [rotateConfirm, setRotateConfirm] = useState(false);

  // Bind existing nodes modal
  const [bindModalOpen, setBindModalOpen] = useState(false);
  const [bindSelection, setBindSelection] = useState<number[]>([]);

  const hostsQuery = useQuery({
    queryKey: ['console', 'hosts'],
    queryFn: () => getHosts(),
    refetchInterval: 30_000,
  });

  const allNodesQuery = useQuery({
    queryKey: ['console', 'nodes'],
    queryFn: () => getConsoleNodes(),
    enabled: bindModalOpen,
  });

  const hostMetricsQuery = useQuery({
    queryKey: ['console', 'host-metrics', detailHost?.id, metricRange],
    queryFn: () => getHostMetrics(detailHost!.id, metricRange),
    enabled: Boolean(detailHost),
  });

  const hostInstallQuery = useQuery({
    queryKey: ['console', 'host-install', detailHost?.id],
    queryFn: () => getHostInstallCommand(detailHost!.id),
    enabled: Boolean(detailHost),
  });

  const hostNodesQuery = useQuery({
    queryKey: ['console', 'host-nodes', detailHost?.id],
    queryFn: () => getHostNodes(detailHost!.id),
    enabled: Boolean(detailHost),
    refetchInterval: 15_000,
  });

  useEffect(() => {
    setRevealedToken(null);
    setTokenCountdown(0);
  }, [detailHost?.id]);

  useEffect(() => {
    if (tokenCountdown <= 0) {
      if (revealedToken) setRevealedToken(null);
      return;
    }
    const timer = setInterval(() => {
      setTokenCountdown((prev) => {
        if (prev <= 1) {
          setRevealedToken(null);
          return 0;
        }
        return prev - 1;
      });
    }, 1000);
    return () => clearInterval(timer);
  }, [tokenCountdown, revealedToken]);

  const saveHostMut = useMutation({
    mutationFn: (payload: ConsoleHostSavePayload) =>
      payload.id ? updateHost(payload.id, payload) : createHost(payload),
    onSuccess: () => {
      toast.success(editingHost ? t('hosts.toast.updated') : t('hosts.toast.created'));
      setFormOpen(false);
      setEditingHost(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'hosts'] });
    },
    onError: (e) => showErrorToast(e, t('hosts.toast.saveFail')),
  });

  const deleteHostMut = useMutation({
    mutationFn: deleteHost,
    onSuccess: () => {
      toast.success(t('hosts.toast.deleted'));
      setDeleteTarget(null);
      if (detailHost?.id === deleteTarget?.id) setDetailHost(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'hosts'] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const revealTokenMut = useMutation({
    mutationFn: (id: number) => getHostToken(id),
    onSuccess: (res) => {
      setRevealedToken(res.token);
      setTokenCountdown(180);
    },
    onError: (e) => showErrorToast(e, t('hosts.toast.tokenFail')),
  });

  const rotateTokenMut = useMutation({
    mutationFn: (id: number) => rotateHostToken(id),
    onSuccess: (res) => {
      setRevealedToken(res.token);
      setTokenCountdown(180);
      setRotateConfirm(false);
      toast.success(t('hosts.toast.tokenRotated'));
      void queryClient.invalidateQueries({ queryKey: ['console', 'host-install', detailHost?.id] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const bindNodesMut = useMutation({
    mutationFn: ({ hostId, ids }: { hostId: number; ids: number[] }) => bindHostNodes(hostId, ids),
    onSuccess: (res) => {
      toast.success(t('hosts.toast.bound', { count: res.bound }));
      setBindModalOpen(false);
      setBindSelection([]);
      void queryClient.invalidateQueries({ queryKey: ['console', 'host-nodes', detailHost?.id] });
      void queryClient.invalidateQueries({ queryKey: ['console', 'hosts'] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const unbindNodeMut = useMutation({
    mutationFn: ({ hostId, nodeId }: { hostId: number; nodeId: number }) =>
      unbindHostNodes(hostId, [nodeId]),
    onSuccess: () => {
      toast.success(t('hosts.toast.unbound'));
      void queryClient.invalidateQueries({ queryKey: ['console', 'host-nodes', detailHost?.id] });
      void queryClient.invalidateQueries({ queryKey: ['console', 'hosts'] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const toggleBoundNodeMut = useMutation({
    mutationFn: ({ id, enabled }: { id: number; enabled: boolean }) => patchNode(id, { enabled }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['console', 'host-nodes', detailHost?.id] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const hosts = hostsQuery.data ?? [];
  const kpis = useMemo(() => {
    const total = hosts.length;
    const online = hosts.filter((h) => h.is_online && h.is_active).length;
    const offline = hosts.filter((h) => !h.is_online || !h.is_active).length;
    const highLoad = hosts.filter((h) => h.high_load).length;
    const totalNodes = hosts.reduce((acc, h) => acc + (h.nodes_count ?? 0), 0);
    return { total, online, offline, highLoad, totalNodes };
  }, [hosts]);

  const filteredHosts = useMemo(() => {
    return hosts.filter((h) => {
      if (statusFilter === 'online' && (!h.is_online || !h.is_active)) return false;
      if (statusFilter === 'offline' && (h.is_online || !h.is_active)) return false;
      if (statusFilter === 'disabled' && h.is_active) return false;
      if (search.trim()) {
        const q = search.trim().toLowerCase();
        return (
          h.name.toLowerCase().includes(q) ||
          (h.notes ?? '').toLowerCase().includes(q) ||
          String(h.id).includes(q)
        );
      }
      return true;
    });
  }, [hosts, statusFilter, search]);

  const chartData = useMemo(
    () =>
      (hostMetricsQuery.data ?? []).map((pt) => {
        const d = new Date(pt.recorded_at * 1000);
        const hh = String(d.getHours()).padStart(2, '0');
        const mm = String(d.getMinutes()).padStart(2, '0');
        return {
          time: `${hh}:${mm}`,
          cpu: Number(pt.cpu.toFixed(1)),
          mem: Number(pt.mem_percent.toFixed(1)),
          disk: Number(pt.disk_percent.toFixed(1)),
          netInMbps: Number(((pt.net_in_speed * 8) / 1_000_000).toFixed(2)),
          netOutMbps: Number(((pt.net_out_speed * 8) / 1_000_000).toFixed(2)),
        };
      }),
    [hostMetricsQuery.data],
  );

  const openCreateModal = () => {
    setEditingHost(null);
    setFormName('');
    setFormNameError('');
    setFormNotes('');
    setFormActive(true);
    setFormOpen(true);
  };

  const openEditModal = (h: ConsoleHostDTO) => {
    setEditingHost(h);
    setFormName(h.name);
    setFormNameError('');
    setFormNotes(h.notes ?? '');
    setFormActive(h.is_active);
    setFormOpen(true);
  };

  const columns: DataTableColumn<ConsoleHostDTO>[] = [
    {
      key: 'name',
      header: t('hosts.col.host'),
      render: (h) => (
        <div className="space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <span
              className={`h-2 w-2 rounded-full ${
                !h.is_active ? 'bg-slate-400' : h.is_online ? 'bg-emerald-500' : 'bg-rose-500'
              }`}
            />
            <span className="font-semibold text-[var(--ink-primary)]">{h.name}</span>
            <Badge variant="neutral" size="sm" className="font-mono tabular-nums">
              SID:{h.id}
            </Badge>
            {h.high_load ? (
              <Badge variant="danger" size="sm">
                {t('hosts.highLoadBadge')}
              </Badge>
            ) : null}
          </div>
          {h.notes ? <div className="text-xs text-[var(--ink-muted)]">{h.notes}</div> : null}
        </div>
      ),
    },
    {
      key: 'status',
      header: t('hosts.col.status'),
      render: (h) =>
        !h.is_active ? (
          <Badge variant="neutral">{t('hosts.filter.disabled')}</Badge>
        ) : h.is_online ? (
          <Badge variant="success" dot>
            {t('hosts.filter.online')}
          </Badge>
        ) : (
          <Badge variant="danger" dot>
            {t('hosts.filter.offline')}
          </Badge>
        ),
    },
    {
      key: 'load',
      header: t('hosts.col.load'),
      render: (h) => {
        const l = h.load_status;
        if (!l) return <span className="text-xs text-[var(--ink-muted)]">{t('hosts.noTelemetry')}</span>;
        const memPct = l.mem_total > 0 ? (l.mem_used / l.mem_total) * 100 : 0;
        const diskPct =
          l.disk_total && l.disk_total > 0 ? ((l.disk_used ?? 0) / l.disk_total) * 100 : 0;
        return (
          <div className="flex flex-wrap items-center gap-3">
            <LoadBar label="CPU" percent={l.cpu} />
            <LoadBar label={t('hosts.load.mem')} percent={memPct} />
            <div className="text-[11px] tabular-nums text-[var(--ink-muted)]">
              <div>{t('hosts.diskBrief', { pct: Math.round(diskPct) })}</div>
              <div className="font-mono">
                {formatBytes(l.disk_used)} / {formatBytes(l.disk_total)}
              </div>
            </div>
          </div>
        );
      },
    },
    {
      key: 'nodes_count',
      header: t('hosts.col.nodes'),
      render: (h) => (
        <Button
          size="sm"
          variant="outline"
          onClick={() => setDetailHost(h)}
          leftIcon={<Server className="h-3.5 w-3.5" />}
          className="tabular-nums"
        >
          {t('hosts.boundCount', { count: h.nodes_count })}
        </Button>
      ),
    },
    {
      key: 'last_seen',
      header: t('hosts.col.lastSeen'),
      render: (h) => (
        <span className="text-xs tabular-nums text-[var(--ink-secondary)]">
          {formatRelativeTime(h.last_seen_at, locale)}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (h) => (
        <div className="flex items-center justify-end gap-0.5">
          <Button size="sm" variant="ghost" onClick={() => setDetailHost(h)}>
            {t('hosts.inspect')}
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('common.edit')}
            onClick={() => openEditModal(h)}
            className="h-8 w-8"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('common.delete')}
            onClick={() => setDeleteTarget(h)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const countdownLabel = `${Math.floor(tokenCountdown / 60)}:${String(tokenCountdown % 60).padStart(2, '0')}`;
  const unboundNodes = (allNodesQuery.data ?? []).filter(
    (n) => !detailHost || n.machine_id !== detailHost.id,
  );

  const rangeOptions: Array<{ key: '1h' | '6h' | '24h'; label: string }> = [
    { key: '1h', label: t('hosts.chart.range1h') },
    { key: '6h', label: t('hosts.chart.range6h') },
    { key: '24h', label: t('hosts.chart.range24h') },
  ];

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('hosts.title')}
        description={t('hosts.description')}
        actions={
          <Button size="sm" onClick={openCreateModal} leftIcon={<Plus className="h-3.5 w-3.5" />}>
            {t('hosts.addHost')}
          </Button>
        }
      />

      {/* 4 Fleet KPIs */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard
          title={t('hosts.kpi.total')}
          value={<span className="tabular-nums">{kpis.total}</span>}
          subtitle={t('hosts.kpi.totalSub', { count: kpis.totalNodes })}
          icon={<HardDrive className="h-4 w-4" />}
        />
        <StatCard
          title={t('hosts.kpi.online')}
          value={<span className="tabular-nums">{kpis.online}</span>}
          subtitle={t('hosts.kpi.onlineSub')}
          icon={<Wifi className="h-4 w-4" />}
        />
        <StatCard
          title={t('hosts.kpi.offline')}
          value={<span className="tabular-nums">{kpis.offline}</span>}
          subtitle={t('hosts.kpi.offlineSub')}
          icon={<WifiOff className="h-4 w-4" />}
        />
        <StatCard
          title={t('hosts.kpi.highLoad')}
          value={<span className="tabular-nums">{kpis.highLoad}</span>}
          highlight={kpis.highLoad > 0}
          subtitle={t('hosts.kpi.highLoadSub')}
          icon={<AlertTriangle className="h-4 w-4" />}
        />
      </div>

      {/* Empty-fleet onboarding guide comparing Standalone V2bX vs Bound Host Machines */}
      {!hostsQuery.isLoading && hosts.length === 0 ? (
        <Card className="border-[var(--border-default)] bg-[var(--surface-card)]">
          <CardHeader className="pb-3">
            <div className="space-y-1">
              <CardTitle className="flex items-center gap-2 text-base">
                <Info className="h-4 w-4 text-[var(--accent-primary)]" />
                {t('hosts.guide.title')}
              </CardTitle>
              <p className="text-xs text-[var(--ink-muted)]">{t('hosts.guide.subtitle')}</p>
            </div>
          </CardHeader>
          <CardContent className="grid grid-cols-1 gap-4 md:grid-cols-2">
            <div className="flex flex-col justify-between rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
              <div className="space-y-2">
                <div className="flex items-center gap-2">
                  <Server className="h-4 w-4 text-[var(--ink-secondary)]" />
                  <Badge variant="neutral" size="sm">
                    {t('hosts.guide.standaloneBadge')}
                  </Badge>
                </div>
                <div className="text-sm font-semibold text-[var(--ink-primary)]">
                  {t('hosts.guide.standaloneTitle')}
                </div>
                <p className="text-xs leading-relaxed text-[var(--ink-secondary)]">
                  {t('hosts.guide.standaloneDesc')}
                </p>
              </div>
              <div className="mt-4">
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => navigate(`${basePath}/nodes`)}
                  rightIcon={<ArrowRight className="h-3.5 w-3.5" />}
                >
                  {t('hosts.guide.standaloneAction')}
                </Button>
              </div>
            </div>

            <div className="flex flex-col justify-between rounded-xl border border-[var(--accent-primary)]/30 bg-[var(--accent-soft)]/35 p-4">
              <div className="space-y-2">
                <div className="flex items-center gap-2">
                  <HardDrive className="h-4 w-4 text-[var(--accent-primary)]" />
                  <Badge variant="primary" size="sm">
                    {t('hosts.guide.managedBadge')}
                  </Badge>
                </div>
                <div className="text-sm font-semibold text-[var(--ink-primary)]">
                  {t('hosts.guide.managedTitle')}
                </div>
                <p className="text-xs leading-relaxed text-[var(--ink-secondary)]">
                  {t('hosts.guide.managedDesc')}
                </p>
              </div>
              <div className="mt-4">
                <Button
                  size="sm"
                  onClick={openCreateModal}
                  leftIcon={<Plus className="h-3.5 w-3.5" />}
                >
                  {t('hosts.guide.managedAction')}
                </Button>
              </div>
            </div>
          </CardContent>
        </Card>
      ) : null}

      <DataTable
        data={filteredHosts}
        columns={columns}
        rowKey={(h) => h.id}
        loading={hostsQuery.isLoading}
        searchable
        searchValue={search}
        onSearchChange={setSearch}
        searchPlaceholder={t('hosts.searchPlaceholder')}
        emptyTitle={t('hosts.emptyTitle')}
        emptyDescription={t('hosts.emptyDesc')}
        emptyAction={
          <Button size="sm" onClick={openCreateModal} leftIcon={<Plus className="h-3.5 w-3.5" />}>
            {t('hosts.addHost')}
          </Button>
        }
        toolbar={
          <Select
            value={statusFilter}
            onChange={(e) =>
              setStatusFilter(e.target.value as 'all' | 'online' | 'offline' | 'disabled')
            }
            options={[
              { value: 'all', label: t('hosts.filter.all') },
              { value: 'online', label: t('hosts.filter.online') },
              { value: 'offline', label: t('hosts.filter.offline') },
              { value: 'disabled', label: t('hosts.filter.disabled') },
            ]}
            className="h-9 text-xs"
          />
        }
      />

      {/* Create / Edit Host Modal */}
      <Modal
        open={formOpen}
        onClose={() => setFormOpen(false)}
        title={
          editingHost
            ? t('hosts.modal.editTitle', { name: editingHost.name })
            : t('hosts.modal.createTitle')
        }
        size="sm"
        footer={
          <>
            <Button variant="outline" onClick={() => setFormOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={saveHostMut.isPending}
              onClick={() => {
                if (!formName.trim()) {
                  setFormNameError(t('hosts.err.nameRequired'));
                  return;
                }
                setFormNameError('');
                saveHostMut.mutate({
                  id: editingHost?.id,
                  name: formName.trim(),
                  notes: formNotes.trim() || null,
                  is_active: formActive,
                });
              }}
            >
              {t('common.save')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Input
            label={t('hosts.modal.name')}
            required
            value={formName}
            error={formNameError}
            onChange={(e) => {
              setFormName(e.target.value);
              if (formNameError) setFormNameError('');
            }}
            placeholder={t('hosts.modal.namePlaceholder')}
          />
          <Textarea
            label={t('hosts.modal.notes')}
            rows={3}
            value={formNotes}
            onChange={(e) => setFormNotes(e.target.value)}
            placeholder={t('hosts.modal.notesPlaceholder')}
          />
          <Switch checked={formActive} onChange={setFormActive} label={t('hosts.modal.active')} />
        </div>
      </Modal>

      {/* Host Detail Drawer */}
      <Drawer
        open={Boolean(detailHost)}
        onClose={() => setDetailHost(null)}
        size="xl"
        title={
          detailHost ? `${detailHost.name} (SID:${detailHost.id})` : t('hosts.drawer.title')
        }
        description={detailHost?.notes || t('hosts.drawer.descFallback')}
        headerExtra={
          detailHost ? (
            <div className="flex items-center gap-1.5">
              {!detailHost.is_active ? (
                <Badge variant="neutral" size="sm">
                  {t('hosts.filter.disabled')}
                </Badge>
              ) : detailHost.is_online ? (
                <Badge variant="success" size="sm" dot>
                  {t('hosts.filter.online')}
                </Badge>
              ) : (
                <Badge variant="danger" size="sm" dot>
                  {t('hosts.filter.offline')}
                </Badge>
              )}
              {detailHost.high_load ? (
                <Badge variant="danger" size="sm">
                  {t('hosts.highLoadBadge')}
                </Badge>
              ) : null}
              <Button
                size="icon"
                variant="ghost"
                title={t('common.edit')}
                onClick={() => openEditModal(detailHost)}
                className="h-7 w-7"
              >
                <Edit3 className="h-3.5 w-3.5" />
              </Button>
            </div>
          ) : null
        }
      >
        {detailHost ? (
          <div className="space-y-5">
            {/* Compact Live KPI Strip */}
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-3.5">
                <div className="text-[11px] font-medium text-[var(--ink-muted)]">
                  {t('hosts.metric.cpu')}
                </div>
                <div className="mt-1.5 text-lg font-semibold tabular-nums text-[var(--ink-primary)]">
                  {detailHost.load_status ? `${Math.round(detailHost.load_status.cpu)}%` : '—'}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-3.5">
                <div className="text-[11px] font-medium text-[var(--ink-muted)]">
                  {t('hosts.metric.mem')}
                </div>
                <div className="mt-1.5 text-sm font-semibold tabular-nums text-[var(--ink-primary)]">
                  {detailHost.load_status
                    ? `${formatBytes(detailHost.load_status.mem_used, 1)} / ${formatBytes(detailHost.load_status.mem_total, 1)}`
                    : '—'}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-3.5">
                <div className="text-[11px] font-medium text-[var(--ink-muted)]">
                  {t('hosts.metric.disk')}
                </div>
                <div className="mt-1.5 text-sm font-semibold tabular-nums text-[var(--ink-primary)]">
                  {detailHost.load_status?.disk_total
                    ? `${formatBytes(detailHost.load_status.disk_used, 1)} / ${formatBytes(detailHost.load_status.disk_total, 1)}`
                    : '—'}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-3.5">
                <div className="text-[11px] font-medium text-[var(--ink-muted)]">
                  {t('hosts.metric.net')}
                </div>
                <div className="mt-1 font-mono text-xs font-semibold tabular-nums text-[var(--ink-primary)]">
                  <div>↓ {formatSpeed(detailHost.load_status?.net_in_speed)}</div>
                  <div>↑ {formatSpeed(detailHost.load_status?.net_out_speed)}</div>
                </div>
              </div>
            </div>

            {/* Dual-Axis Telemetry Chart with Graceful Empty State */}
            <Card>
              <CardHeader className="pb-2">
                <CardTitle className="flex items-center gap-2 text-sm">
                  <Activity className="h-4 w-4 text-[var(--accent-primary)]" />
                  {t('hosts.chart.title')}
                </CardTitle>
                <div className="flex items-center gap-1">
                  {rangeOptions.map((r) => (
                    <Button
                      key={r.key}
                      size="sm"
                      variant={metricRange === r.key ? 'primary' : 'outline'}
                      onClick={() => setMetricRange(r.key)}
                      className="h-7 px-2.5 text-xs"
                    >
                      {r.label}
                    </Button>
                  ))}
                </div>
              </CardHeader>
              <CardContent className="space-y-3">
                {hostMetricsQuery.isLoading ? (
                  <div className="flex h-36 items-center justify-center">
                    <Spinner />
                  </div>
                ) : chartData.length === 0 ? (
                  <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-[var(--border-default)] bg-[var(--surface-subtle)]/30 px-4 py-8 text-center">
                    <Activity className="h-5 w-5 text-[var(--ink-muted)]" />
                    <div className="mt-2 text-xs font-medium text-[var(--ink-primary)]">
                      {t('hosts.chart.emptyTitle')}
                    </div>
                    <p className="mt-1 max-w-xs text-[11px] text-[var(--ink-muted)]">
                      {t('hosts.chart.emptyDesc')}
                    </p>
                  </div>
                ) : (
                  <>
                    <div className="flex flex-wrap gap-1.5">
                      {(
                        [
                          ['cpu', t('hosts.chart.seriesCpu'), '#4f46e5'],
                          ['mem', t('hosts.chart.seriesMem'), '#10b981'],
                          ['disk', t('hosts.chart.seriesDisk'), '#f59e0b'],
                          ['netIn', t('hosts.chart.seriesNetIn'), '#06b6d4'],
                          ['netOut', t('hosts.chart.seriesNetOut'), '#ec4899'],
                        ] as const
                      ).map(([key, label, color]) => (
                        <button
                          key={key}
                          type="button"
                          onClick={() =>
                            setVisibleSeries((prev) => ({ ...prev, [key]: !prev[key] }))
                          }
                          className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-opacity cursor-pointer ${
                            visibleSeries[key]
                              ? 'border-[var(--border-default)] opacity-100'
                              : 'border-transparent opacity-40'
                          }`}
                        >
                          <span
                            className="h-2 w-2 rounded-full"
                            style={{ backgroundColor: color }}
                          />
                          {label}
                        </button>
                      ))}
                    </div>

                    <div className="h-56 w-full">
                      <ResponsiveContainer width="100%" height="100%">
                        <AreaChart data={chartData}>
                          <CartesianGrid strokeDasharray="3 3" stroke="var(--border-default)" />
                          <XAxis dataKey="time" tick={{ fontSize: 11 }} stroke="var(--ink-muted)" />
                          <YAxis
                            yAxisId="pct"
                            domain={[0, 100]}
                            tick={{ fontSize: 11 }}
                            stroke="var(--ink-muted)"
                            unit="%"
                          />
                          <YAxis
                            yAxisId="net"
                            orientation="right"
                            tick={{ fontSize: 11 }}
                            stroke="var(--ink-muted)"
                            unit="M"
                          />
                          <Tooltip
                            contentStyle={{
                              backgroundColor: 'var(--surface-card)',
                              borderColor: 'var(--border-default)',
                              borderRadius: '10px',
                              fontSize: '12px',
                            }}
                          />
                          {visibleSeries.cpu ? (
                            <Area
                              yAxisId="pct"
                              type="monotone"
                              dataKey="cpu"
                              name={t('hosts.chart.seriesCpu')}
                              stroke="#4f46e5"
                              fill="#4f46e5"
                              fillOpacity={0.12}
                              strokeWidth={2}
                            />
                          ) : null}
                          {visibleSeries.mem ? (
                            <Area
                              yAxisId="pct"
                              type="monotone"
                              dataKey="mem"
                              name={t('hosts.chart.seriesMem')}
                              stroke="#10b981"
                              fill="#10b981"
                              fillOpacity={0.1}
                              strokeWidth={2}
                            />
                          ) : null}
                          {visibleSeries.disk ? (
                            <Area
                              yAxisId="pct"
                              type="monotone"
                              dataKey="disk"
                              name={t('hosts.chart.seriesDisk')}
                              stroke="#f59e0b"
                              fill="#f59e0b"
                              fillOpacity={0.08}
                              strokeWidth={2}
                            />
                          ) : null}
                          {visibleSeries.netIn ? (
                            <Area
                              yAxisId="net"
                              type="monotone"
                              dataKey="netInMbps"
                              name={t('hosts.chart.seriesNetIn')}
                              stroke="#06b6d4"
                              fill="#06b6d4"
                              fillOpacity={0.08}
                              strokeWidth={1.75}
                            />
                          ) : null}
                          {visibleSeries.netOut ? (
                            <Area
                              yAxisId="net"
                              type="monotone"
                              dataKey="netOutMbps"
                              name={t('hosts.chart.seriesNetOut')}
                              stroke="#ec4899"
                              fill="#ec4899"
                              fillOpacity={0.08}
                              strokeWidth={1.75}
                            />
                          ) : null}
                        </AreaChart>
                      </ResponsiveContainer>
                    </div>
                  </>
                )}
              </CardContent>
            </Card>

            {/* Machine Token Card (3-minute Auto-Hide) */}
            <Card>
              <CardHeader className="pb-2">
                <CardTitle className="flex items-center gap-2 text-sm">
                  <KeyRound className="h-4 w-4 text-[var(--accent-primary)]" />
                  {t('hosts.token.title')}
                </CardTitle>
                <div className="flex items-center gap-2">
                  {revealedToken ? (
                    <Badge
                      variant={tokenCountdown <= 30 ? 'danger' : 'warning'}
                      className={`tabular-nums ${tokenCountdown <= 30 ? 'animate-pulse' : ''}`}
                    >
                      {t('hosts.token.autoHide', { time: countdownLabel })}
                    </Badge>
                  ) : null}
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => setRotateConfirm(true)}
                    leftIcon={<RefreshCw className="h-3.5 w-3.5" />}
                  >
                    {t('hosts.token.rotate')}
                  </Button>
                </div>
              </CardHeader>
              <CardContent>
                {revealedToken ? (
                  <div className="flex items-center gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)] p-3">
                    <code className="flex-1 break-all font-mono text-xs">{revealedToken}</code>
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={async () => {
                        const ok = await copyToClipboard(revealedToken);
                        if (ok) {
                          setTokenCopied(true);
                          toast.success(t('hosts.toast.tokenCopied'));
                          window.setTimeout(() => setTokenCopied(false), 1800);
                        }
                      }}
                      leftIcon={
                        tokenCopied ? (
                          <Check className="h-3.5 w-3.5 text-emerald-500" />
                        ) : (
                          <Copy className="h-3.5 w-3.5" />
                        )
                      }
                    >
                      {tokenCopied ? t('hosts.install.copiedBtn') : t('common.copy')}
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => {
                        setRevealedToken(null);
                        setTokenCountdown(0);
                      }}
                      leftIcon={<EyeOff className="h-3.5 w-3.5" />}
                    >
                      {t('common.hide')}
                    </Button>
                  </div>
                ) : (
                  <div className="flex items-center justify-between rounded-xl border border-dashed border-[var(--border-default)] p-3">
                    <span className="font-mono text-xs text-[var(--ink-muted)]">
                      ••••••••••••••••••••••••••••••••
                    </span>
                    <Button
                      size="sm"
                      variant="outline"
                      loading={revealTokenMut.isPending}
                      onClick={() => revealTokenMut.mutate(detailHost.id)}
                      leftIcon={<Eye className="h-3.5 w-3.5" />}
                    >
                      {t('hosts.token.reveal')}
                    </Button>
                  </div>
                )}
              </CardContent>
            </Card>

            {/* Agent Install Command Card */}
            <Card>
              <CardHeader className="pb-2">
                <div>
                  <CardTitle className="flex items-center gap-2 text-sm">
                    <Terminal className="h-4 w-4 text-[var(--accent-primary)]" />
                    {t('hosts.install.title')}
                  </CardTitle>
                  <p className="mt-1 text-xs text-[var(--ink-muted)]">
                    {t('hosts.install.steps')}
                  </p>
                </div>
                <Button
                  size="sm"
                  variant={installCopied ? 'primary' : 'outline'}
                  disabled={!hostInstallQuery.data?.command}
                  onClick={async () => {
                    if (!hostInstallQuery.data?.command) return;
                    const ok = await copyToClipboard(hostInstallQuery.data.command);
                    if (ok) {
                      setInstallCopied(true);
                      toast.success(t('hosts.toast.installCopied'));
                      window.setTimeout(() => setInstallCopied(false), 1800);
                    }
                  }}
                  leftIcon={
                    installCopied ? (
                      <Check className="h-3.5 w-3.5" />
                    ) : (
                      <Copy className="h-3.5 w-3.5" />
                    )
                  }
                >
                  {installCopied ? t('hosts.install.copiedBtn') : t('common.copy')}
                </Button>
              </CardHeader>
              <CardContent>
                <pre className="overflow-x-auto rounded-xl border border-[var(--border-default)] bg-slate-950 p-3.5 font-mono text-xs leading-relaxed text-slate-100">
                  {hostInstallQuery.data?.command || t('hosts.install.loading')}
                </pre>
              </CardContent>
            </Card>

            {/* Bound Nodes Card */}
            <Card>
              <CardHeader className="pb-2">
                <CardTitle className="text-sm">{t('hosts.boundNodes.title')}</CardTitle>
                <div className="flex items-center gap-2">
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      setBindSelection([]);
                      setBindModalOpen(true);
                    }}
                    leftIcon={<Link2 className="h-3.5 w-3.5" />}
                  >
                    {t('hosts.boundNodes.bindExisting')}
                  </Button>
                  <Button
                    size="sm"
                    onClick={() => navigate(`${basePath}/nodes?machine_id=${detailHost.id}`)}
                  >
                    {t('hosts.boundNodes.openNodes')}
                  </Button>
                </div>
              </CardHeader>
              <CardContent>
                {hostNodesQuery.isLoading ? (
                  <Spinner />
                ) : (hostNodesQuery.data ?? []).length === 0 ? (
                  <div className="py-5 text-center text-xs text-[var(--ink-muted)]">
                    {t('hosts.boundNodes.empty')}
                  </div>
                ) : (
                  <div className="divide-y divide-[var(--border-default)]">
                    {(hostNodesQuery.data ?? []).map((n) => {
                      const effectiveStatus = n.available_status ?? n.status;
                      const nodeDot =
                        effectiveStatus === 2
                          ? 'bg-amber-500'
                          : n.is_online === true || effectiveStatus === 1
                            ? 'bg-emerald-500'
                            : 'bg-slate-400';
                      return (
                      <div
                        key={n.id}
                        className="flex flex-wrap items-center justify-between gap-2 py-2.5 text-xs"
                      >
                        <div className="flex flex-wrap items-center gap-2">
                          <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${nodeDot}`} />
                          <span
                            className="rounded-md px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase text-white"
                            style={{ backgroundColor: getProtocolColor(n.type) }}
                          >
                            {n.type}
                          </span>
                          <span className="font-medium tabular-nums">
                            #{n.id} {n.name}
                          </span>
                          <span className="font-mono tabular-nums text-[var(--ink-muted)]">
                            {n.host}:{n.port}
                          </span>
                        </div>
                        <div className="flex items-center gap-3">
                          <Switch
                            checked={n.enabled}
                            onChange={(v) => toggleBoundNodeMut.mutate({ id: n.id, enabled: v })}
                          />
                          <Button
                            size="sm"
                            variant="ghost"
                            onClick={() =>
                              unbindNodeMut.mutate({ hostId: detailHost.id, nodeId: n.id })
                            }
                            leftIcon={<Unlink className="h-3.5 w-3.5" />}
                          >
                            {t('hosts.boundNodes.unbind')}
                          </Button>
                        </div>
                      </div>
                      );
                    })}
                  </div>
                )}
              </CardContent>
            </Card>
          </div>
        ) : null}
      </Drawer>

      {/* Bind Existing Nodes Modal */}
      <Modal
        open={bindModalOpen}
        onClose={() => setBindModalOpen(false)}
        title={t('hosts.bindModal.title')}
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setBindModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              disabled={bindSelection.length === 0}
              loading={bindNodesMut.isPending}
              onClick={() =>
                detailHost && bindNodesMut.mutate({ hostId: detailHost.id, ids: bindSelection })
              }
            >
              {t('hosts.bindModal.confirm', { count: bindSelection.length })}
            </Button>
          </>
        }
      >
        <div className="max-h-80 space-y-2 overflow-y-auto">
          {unboundNodes.length === 0 ? (
            <div className="py-6 text-center text-xs text-[var(--ink-muted)]">
              {t('hosts.bindModal.empty')}
            </div>
          ) : (
            unboundNodes.map((n) => {
              const checked = bindSelection.includes(n.id);
              return (
                <label
                  key={n.id}
                  className="flex cursor-pointer items-center justify-between rounded-xl border border-[var(--border-default)] px-3 py-2.5 text-sm transition-colors hover:bg-[var(--surface-subtle)]/50"
                >
                  <div className="flex items-center gap-2.5">
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() =>
                        setBindSelection((prev) =>
                          checked ? prev.filter((id) => id !== n.id) : [...prev, n.id],
                        )
                      }
                      className="h-4 w-4 accent-[var(--accent-primary)]"
                    />
                    <span
                      className="rounded-md px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase text-white"
                      style={{ backgroundColor: getProtocolColor(n.type) }}
                    >
                      {n.type}
                    </span>
                    <span className="font-medium tabular-nums">
                      #{n.id} {n.name}
                    </span>
                  </div>
                  <span className="font-mono text-xs tabular-nums text-[var(--ink-muted)]">
                    {n.host}:{n.port}
                  </span>
                </label>
              );
            })
          )}
        </div>
      </Modal>

      <ConfirmDialog
        open={rotateConfirm}
        onClose={() => setRotateConfirm(false)}
        onConfirm={() => {
          if (detailHost) rotateTokenMut.mutate(detailHost.id);
        }}
        title={t('hosts.rotateConfirm.title')}
        description={t('hosts.rotateConfirm.desc')}
        confirmLabel={t('hosts.rotateConfirm.confirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={rotateTokenMut.isPending}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) deleteHostMut.mutate(deleteTarget.id);
        }}
        title={t('hosts.deleteConfirm.title')}
        description={t('hosts.deleteConfirm.desc', { name: deleteTarget?.name ?? '' })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteHostMut.isPending}
      />
    </div>
  );
}
