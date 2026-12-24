import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Check,
  Code2,
  Copy,
  Download,
  Edit3,
  Plus,
  RotateCcw,
  Save,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  batchDeleteNodes,
  batchResetNodeTraffic,
  batchUpdateNodes,
  copyNode,
  createNode,
  deleteNode,
  getConsoleNodes,
  getGroups,
  getHosts,
  getNodeAgentConfig,
  getRoutes,
  patchNode,
  reorderNodes,
  resetNodeTraffic,
  updateNode,
} from '@/api/console';
import {
  Badge,
  Button,
  ConfirmDialog,
  DataTable,
  Modal,
  Select,
  Spinner,
  Switch,
  copyToClipboard,
  formatBytes,
  formatDateTime,
  formatRelativeTime,
  getProtocolColor,
  type DataTableColumn,
} from '@/components/ui';
import { PROXY_PROTOCOLS } from '@/types/common';
import type { ConsoleNodeDTO, ConsoleNodeSavePayload } from '@/types/console';
import { NodeEditorDrawer } from './NodeEditorDrawer';
import { ConsolePageHeader, downloadTextFile, moveArrayItem, showErrorToast } from './shared';
import { useInfraT } from './consoleI18nInfra';

function formatHeartbeatHint(unixSec: number | null | undefined, locale: string): string {
  if (!unixSec) return '';
  const diffSec = Math.max(0, Math.floor(Date.now() / 1000) - unixSec);
  const isZh = locale.startsWith('zh');
  if (diffSec < 10) {
    return isZh ? '刚刚' : 'just now';
  }
  if (diffSec < 60) {
    return isZh ? `${diffSec}秒前` : `${diffSec}s ago`;
  }
  return formatRelativeTime(unixSec, locale);
}

interface PermissionGroupsCellProps {
  groupIds: number[];
  groupMap: Map<number, string>;
  popoverTitle: (count: number) => string;
  moreAria: (count: number) => string;
}

const POPOVER_WIDTH = 264;
const POPOVER_MARGIN = 12;

function PermissionGroupsCell({
  groupIds,
  groupMap,
  popoverTitle,
  moreAria,
}: PermissionGroupsCellProps) {
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const popoverRef = useRef<HTMLDivElement | null>(null);
  const closeTimerRef = useRef<number | null>(null);

  const [hovered, setHovered] = useState(false);
  const [pinned, setPinned] = useState(false);
  const [coords, setCoords] = useState<{ top: number; left: number; placeAbove: boolean } | null>(
    null,
  );

  const isOpen = hovered || pinned;

  const clearCloseTimer = useCallback(() => {
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  }, []);

  const updatePosition = useCallback(() => {
    const el = triggerRef.current;
    if (!el || typeof window === 'undefined') return;
    const rect = el.getBoundingClientRect();
    const spaceBelow = window.innerHeight - rect.bottom;
    const placeAbove = spaceBelow < 220 && rect.top > 200;
    const rawLeft = rect.right - POPOVER_WIDTH;
    const left = Math.min(
      Math.max(POPOVER_MARGIN, rawLeft),
      Math.max(POPOVER_MARGIN, window.innerWidth - POPOVER_WIDTH - POPOVER_MARGIN),
    );
    const top = placeAbove ? rect.top - 8 : rect.bottom + 6;
    setCoords({ top, left, placeAbove });
  }, []);

  const openOnHover = () => {
    clearCloseTimer();
    updatePosition();
    setHovered(true);
  };

  const scheduleHoverClose = () => {
    clearCloseTimer();
    closeTimerRef.current = window.setTimeout(() => {
      setHovered(false);
    }, 120);
  };

  const togglePinned = () => {
    clearCloseTimer();
    updatePosition();
    setPinned((prev) => {
      const next = !prev;
      if (!next) setHovered(false);
      return next;
    });
  };

  useEffect(() => {
    return () => clearCloseTimer();
  }, [clearCloseTimer]);

  useEffect(() => {
    if (!isOpen) return;
    updatePosition();

    const onPointerDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (
        target &&
        (triggerRef.current?.contains(target) || popoverRef.current?.contains(target))
      ) {
        return;
      }
      setPinned(false);
      setHovered(false);
    };

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setPinned(false);
        setHovered(false);
      }
    };

    const onScrollOrResize = (e: Event) => {
      if (e.type === 'scroll' && popoverRef.current?.contains(e.target as Node | null)) {
        return;
      }
      setPinned(false);
      setHovered(false);
    };

    document.addEventListener('mousedown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('resize', onScrollOrResize);
    window.addEventListener('scroll', onScrollOrResize, true);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('resize', onScrollOrResize);
      window.removeEventListener('scroll', onScrollOrResize, true);
    };
  }, [isOpen, updatePosition]);

  if (groupIds.length === 0) {
    return <span className="text-xs text-[var(--ink-muted)]">—</span>;
  }

  const resolvedGroups = groupIds.map((gid) => ({
    id: gid,
    name: groupMap.get(gid) ?? `#${gid}`,
  }));
  const visibleGroups = resolvedGroups.slice(0, 2);
  const overflowCount = resolvedGroups.length - visibleGroups.length;

  return (
    <div className="flex max-w-[160px] flex-wrap items-center gap-1">
      {visibleGroups.map((g, index) => (
        <Badge
          key={g.id}
          variant="primary"
          size="sm"
          title={g.name}
          className={index === 1 && overflowCount > 0 ? 'max-w-[114px]' : 'max-w-[136px]'}
        >
          <span className="truncate">{g.name}</span>
        </Badge>
      ))}
      {overflowCount > 0 ? (
        <button
          ref={triggerRef}
          type="button"
          onMouseEnter={openOnHover}
          onMouseLeave={scheduleHoverClose}
          onClick={togglePinned}
          aria-expanded={isOpen}
          aria-label={moreAria(resolvedGroups.length)}
          className={`inline-flex h-5 shrink-0 items-center rounded-full border px-1.5 text-[11px] font-medium tabular-nums transition-colors cursor-pointer ${
            isOpen
              ? 'border-[var(--accent-primary)]/45 bg-[var(--accent-soft)] text-[var(--accent-primary)]'
              : 'border-[var(--border-default)] bg-[var(--surface-subtle)] text-[var(--ink-secondary)] hover:border-[var(--accent-primary)]/40 hover:bg-[var(--accent-soft)] hover:text-[var(--accent-primary)]'
          }`}
        >
          +{overflowCount}
        </button>
      ) : null}

      {isOpen && coords && typeof document !== 'undefined'
        ? createPortal(
            <div
              ref={popoverRef}
              role="dialog"
              onMouseEnter={clearCloseTimer}
              onMouseLeave={scheduleHoverClose}
              style={{
                top: coords.top,
                left: coords.left,
                width: POPOVER_WIDTH,
                transform: coords.placeAbove ? 'translateY(-100%)' : undefined,
              }}
              className="fixed z-50 max-w-[calc(100vw-24px)] rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-3 shadow-[var(--shadow-elevated)]"
            >
              <div className="mb-2 border-b border-[var(--border-default)]/70 pb-1.5 text-[11px] font-medium text-[var(--ink-muted)]">
                {popoverTitle(resolvedGroups.length)}
              </div>
              <div className="flex max-h-56 flex-wrap gap-1.5 overflow-y-auto pr-0.5">
                {resolvedGroups.map((g) => (
                  <span
                    key={g.id}
                    className="inline-flex max-w-full items-center rounded-md bg-[var(--accent-soft)] px-2 py-0.5 text-[11px] font-medium leading-4 text-[var(--accent-primary)] break-all"
                  >
                    {g.name}
                  </span>
                ))}
              </div>
            </div>,
            document.body,
          )
        : null}
    </div>
  );
}

export function NodesPage() {
  const { t, locale } = useInfraT();
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const machineFilterParam = searchParams.get('machine_id') ?? '';

  const [search, setSearch] = useState('');
  const [typeFilter, setTypeFilter] = useState('');
  const [groupFilter, setGroupFilter] = useState('');
  const [hostFilter, setHostFilter] = useState(machineFilterParam);
  const [selectedKeys, setSelectedKeys] = useState<Array<string | number>>([]);

  // Sort mode
  const [sortMode, setSortMode] = useState(false);
  const [orderedNodes, setOrderedNodes] = useState<ConsoleNodeDTO[]>([]);

  // Drawer & modals
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editingNode, setEditingNode] = useState<ConsoleNodeDTO | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<ConsoleNodeDTO | null>(null);
  const [resetTarget, setResetTarget] = useState<ConsoleNodeDTO | null>(null);
  const [batchDeleteOpen, setBatchDeleteOpen] = useState(false);

  // Node Config Generator Modal
  const [configNode, setConfigNode] = useState<ConsoleNodeDTO | null>(null);
  const [configFormat, setConfigFormat] = useState<'v2bx' | 'xrayr' | 'edge-agent'>('v2bx');
  const [configMode, setConfigMode] = useState<'native' | 'bridge'>('native');
  const [copiedCellKey, setCopiedCellKey] = useState<string | null>(null);
  const [configCopied, setConfigCopied] = useState(false);

  const markCellCopied = useCallback((key: string) => {
    setCopiedCellKey(key);
    window.setTimeout(() => {
      setCopiedCellKey((cur) => (cur === key ? null : cur));
    }, 1500);
  }, []);

  const nodesQuery = useQuery({
    queryKey: ['console', 'nodes'],
    queryFn: () => getConsoleNodes(),
    refetchInterval: 15_000,
  });
  const groupsQuery = useQuery({ queryKey: ['console', 'groups'], queryFn: getGroups });
  const routesQuery = useQuery({ queryKey: ['console', 'routes'], queryFn: getRoutes });
  const hostsQuery = useQuery({ queryKey: ['console', 'hosts'], queryFn: () => getHosts() });

  const agentConfigQuery = useQuery({
    queryKey: ['console', 'node-agent-config', configNode?.id, configFormat, configMode],
    queryFn: () =>
      getNodeAgentConfig(configNode!.id, { format: configFormat, mode: configMode }),
    enabled: Boolean(configNode),
  });

  const groupMap = useMemo(() => {
    const m = new Map<number, string>();
    for (const g of groupsQuery.data ?? []) m.set(g.id, g.name);
    return m;
  }, [groupsQuery.data]);

  const hostMap = useMemo(() => {
    const m = new Map<number, string>();
    for (const h of hostsQuery.data ?? []) m.set(h.id, h.name);
    return m;
  }, [hostsQuery.data]);

  const filteredNodes = useMemo(() => {
    const base = sortMode ? orderedNodes : (nodesQuery.data ?? []);
    if (sortMode) return base;
    return base.filter((n) => {
      if (typeFilter && n.type !== typeFilter) return false;
      if (groupFilter && !n.group_ids.includes(Number(groupFilter))) return false;
      if (hostFilter === 'standalone' && n.machine_id !== null) return false;
      if (hostFilter && hostFilter !== 'standalone' && String(n.machine_id ?? '') !== hostFilter)
        return false;
      if (search.trim()) {
        const q = search.trim().toLowerCase();
        const hit =
          n.name.toLowerCase().includes(q) ||
          n.host.toLowerCase().includes(q) ||
          String(n.id).includes(q) ||
          (n.code ?? '').toLowerCase().includes(q) ||
          n.tags.some((tag) => tag.toLowerCase().includes(q));
        if (!hit) return false;
      }
      return true;
    });
  }, [nodesQuery.data, orderedNodes, sortMode, typeFilter, groupFilter, hostFilter, search]);

  const invalidateNodes = () => {
    void queryClient.invalidateQueries({ queryKey: ['console', 'nodes'] });
  };

  const saveNodeMut = useMutation({
    mutationFn: (payload: ConsoleNodeSavePayload) =>
      payload.id ? updateNode(payload.id, payload) : createNode(payload),
    onSuccess: () => {
      toast.success(editingNode ? t('nodes.toast.updated') : t('nodes.toast.created'));
      setDrawerOpen(false);
      setEditingNode(null);
      invalidateNodes();
    },
    onError: (e) => showErrorToast(e, t('nodes.toast.saveFail')),
  });

  const patchMut = useMutation({
    mutationFn: ({ id, data }: { id: number; data: { show?: boolean; enabled?: boolean } }) =>
      patchNode(id, data),
    onSuccess: invalidateNodes,
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const copyMut = useMutation({
    mutationFn: copyNode,
    onSuccess: () => {
      toast.success(t('nodes.toast.cloned'));
      invalidateNodes();
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const deleteMut = useMutation({
    mutationFn: deleteNode,
    onSuccess: () => {
      toast.success(t('nodes.toast.deleted'));
      setDeleteTarget(null);
      invalidateNodes();
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const resetTrafficMut = useMutation({
    mutationFn: resetNodeTraffic,
    onSuccess: () => {
      toast.success(t('nodes.toast.trafficReset'));
      setResetTarget(null);
      invalidateNodes();
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const reorderMut = useMutation({
    mutationFn: reorderNodes,
    onSuccess: () => {
      toast.success(t('nodes.toast.orderSaved'));
      setSortMode(false);
      invalidateNodes();
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const batchUpdateMut = useMutation({
    mutationFn: batchUpdateNodes,
    onSuccess: (res) => {
      toast.success(t('nodes.toast.batchUpdated', { count: res.updated }));
      setSelectedKeys([]);
      invalidateNodes();
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const batchResetMut = useMutation({
    mutationFn: batchResetNodeTraffic,
    onSuccess: (res) => {
      toast.success(t('nodes.toast.batchReset', { count: res.reset }));
      setSelectedKeys([]);
      invalidateNodes();
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const batchDeleteMut = useMutation({
    mutationFn: batchDeleteNodes,
    onSuccess: (res) => {
      toast.success(t('nodes.toast.batchDeleted', { count: res.deleted }));
      setSelectedKeys([]);
      setBatchDeleteOpen(false);
      invalidateNodes();
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const selectedIds = selectedKeys.map((k) => Number(k));

  const enterSortMode = () => {
    setOrderedNodes([...(nodesQuery.data ?? [])]);
    setSortMode(true);
  };

  const columns: DataTableColumn<ConsoleNodeDTO>[] = [
    ...(sortMode
      ? [
          {
            key: 'reorder',
            header: t('common.order'),
            render: (_row: ConsoleNodeDTO, idx: number) => (
              <div className="flex items-center gap-1">
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={idx === 0}
                  onClick={() => setOrderedNodes((prev) => moveArrayItem(prev, idx, -1))}
                  className="h-7 w-7"
                >
                  <ArrowUp className="h-3.5 w-3.5" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={idx === orderedNodes.length - 1}
                  onClick={() => setOrderedNodes((prev) => moveArrayItem(prev, idx, 1))}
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
      header: t('nodes.col.id'),
      headerClassName: 'px-2',
      className: 'px-2',
      render: (r) => {
        const idCopyKey = `id-${r.id}`;
        const isCopied = copiedCellKey === idCopyKey;
        return (
          <div className="font-mono text-xs tabular-nums whitespace-nowrap">
            <button
              type="button"
              title={t('nodes.copyIdTitle', { id: r.id })}
              onClick={async () => {
                const ok = await copyToClipboard(String(r.id));
                if (ok) {
                  markCellCopied(idCopyKey);
                  toast.success(t('nodes.toast.idCopied', { id: r.id }));
                }
              }}
              className="group/id inline-flex items-center gap-1 rounded px-1 -mx-1 py-0.5 font-semibold text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--accent-primary)] cursor-pointer"
            >
              <span>#{r.id}</span>
              {isCopied ? (
                <Check className="h-3 w-3 text-emerald-500" />
              ) : (
                <Copy className="h-2.5 w-2.5 opacity-0 transition-opacity group-hover/id:opacity-75 focus-visible:opacity-100" />
              )}
            </button>
            {r.code ? <div className="text-[10px] text-[var(--ink-muted)]">{r.code}</div> : null}
          </div>
        );
      },
    },
    {
      key: 'show',
      header: t('nodes.col.show'),
      headerClassName: 'px-2',
      className: 'px-2',
      render: (r) => (
        <Switch
          checked={r.show}
          onChange={(v) => patchMut.mutate({ id: r.id, data: { show: v } })}
        />
      ),
    },
    {
      key: 'name',
      header: t('nodes.col.node'),
      headerClassName: 'px-2.5',
      className: 'px-2.5',
      render: (r) => {
        const effectiveStatus = r.available_status ?? r.status;
        const isAbnormal = effectiveStatus === 2;
        const isOnline = !isAbnormal && (r.is_online === true || effectiveStatus === 1);
        const statusDot = isOnline
          ? 'bg-emerald-500'
          : isAbnormal
            ? 'bg-amber-500'
            : 'bg-slate-400';
        const statusText = isOnline
          ? t('nodes.status.online')
          : isAbnormal
            ? t('nodes.status.abnormal')
            : t('nodes.status.offline');
        const statusTextClass = isOnline
          ? 'text-emerald-600 dark:text-emerald-400'
          : isAbnormal
            ? 'text-amber-600 dark:text-amber-400'
            : 'text-[var(--ink-muted)]';
        const heartbeatHint =
          (isOnline || isAbnormal) && r.last_check_at
            ? formatHeartbeatHint(r.last_check_at, locale)
            : '';
        const visibleTags = r.tags.slice(0, 2);
        const extraTagsCount = Math.max(0, r.tags.length - visibleTags.length);

        return (
          <div className="min-w-[208px] max-w-[260px] 2xl:max-w-[300px]">
            <div className="flex min-w-0 items-center gap-2">
              <span
                className="inline-flex shrink-0 items-center rounded px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase tracking-wide text-white"
                style={{ backgroundColor: getProtocolColor(r.type) }}
              >
                {r.type}
              </span>
              <span
                className="min-w-0 flex-1 truncate font-medium text-[var(--ink-primary)]"
                title={r.name}
              >
                {r.name}
              </span>
            </div>
            <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
              <span
                className={`inline-flex shrink-0 items-center gap-1 whitespace-nowrap text-[11px] font-medium ${statusTextClass}`}
                title={r.last_check_at ? formatDateTime(r.last_check_at, locale) : undefined}
              >
                <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${statusDot}`} />
                <span>{statusText}</span>
                {heartbeatHint ? (
                  <span className="font-normal opacity-75 tabular-nums">· {heartbeatHint}</span>
                ) : null}
              </span>
              {!r.enabled ? (
                <Badge variant="neutral" size="sm">
                  {t('common.disabled')}
                </Badge>
              ) : null}
              {r.parent_id ? (
                <Badge variant="neutral" size="sm">
                  {t('nodes.childOf', { id: r.parent_id })}
                </Badge>
              ) : null}
              {visibleTags.map((tag) => (
                <Badge key={tag} variant="neutral" size="sm" title={tag} className="max-w-[80px]">
                  <span className="truncate">{tag}</span>
                </Badge>
              ))}
              {extraTagsCount > 0 ? (
                <Badge
                  variant="neutral"
                  size="sm"
                  title={r.tags.join(', ')}
                  className="cursor-default"
                >
                  +{extraTagsCount}
                </Badge>
              ) : null}
            </div>
          </div>
        );
      },
    },
    {
      key: 'address',
      header: t('nodes.col.addrDeploy'),
      headerClassName: 'px-2.5',
      className: 'px-2.5',
      render: (r) => {
        const hostLabel = r.machine_id
          ? hostMap.get(r.machine_id) ?? t('nodes.hostLabel', { id: r.machine_id })
          : t('nodes.standalone');
        const addr = `${r.host}:${r.port}`;
        const addrCopyKey = `addr-${r.id}`;
        const isAddrCopied = copiedCellKey === addrCopyKey;
        return (
          <div className="max-w-[165px] 2xl:max-w-[205px] space-y-1 tabular-nums">
            <button
              type="button"
              title={t('nodes.copyAddrTitle', { addr })}
              onClick={async () => {
                const ok = await copyToClipboard(addr);
                if (ok) {
                  markCellCopied(addrCopyKey);
                  toast.success(t('nodes.toast.addrCopied', { addr }));
                }
              }}
              className="group/addr inline-flex max-w-full items-center gap-1 rounded px-1 -mx-1 py-0.5 font-mono text-xs text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--accent-primary)] cursor-pointer"
            >
              <span className="truncate">{addr}</span>
              {isAddrCopied ? (
                <Check className="h-3 w-3 shrink-0 text-emerald-500" />
              ) : (
                <Copy className="h-3 w-3 shrink-0 opacity-0 transition-opacity group-hover/addr:opacity-75 focus-visible:opacity-100" />
              )}
            </button>
            <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--ink-muted)]">
              <Badge
                variant={r.machine_id ? 'info' : 'neutral'}
                size="sm"
                title={hostLabel}
                className="max-w-[116px]"
              >
                <span className="truncate">{hostLabel}</span>
              </Badge>
              {String(r.server_port) !== String(r.port) ? (
                <span className="whitespace-nowrap">
                  {t('nodes.listenPort', { port: r.server_port })}
                </span>
              ) : null}
              {r.load_status &&
              typeof r.load_status.cpu === 'number' &&
              Number.isFinite(r.load_status.cpu) ? (
                <span className="whitespace-nowrap">
                  {t('nodes.loadBrief', {
                    cpu: Math.round(r.load_status.cpu),
                    conns: r.load_status.connections ?? 0,
                  })}
                </span>
              ) : null}
            </div>
          </div>
        );
      },
    },
    {
      key: 'online',
      header: t('nodes.col.onlineRate'),
      headerClassName: 'px-2',
      className: 'px-2 whitespace-nowrap',
      render: (r) => (
        <div className="text-xs tabular-nums">
          <div className="font-medium text-[var(--ink-primary)]">
            {t('nodes.onlineUsers', { count: r.online_users })}
          </div>
          <div className="text-[var(--ink-muted)]">{t('nodes.rateLabel', { rate: r.rate })}</div>
        </div>
      ),
    },
    {
      key: 'traffic',
      header: t('nodes.col.traffic'),
      headerClassName: 'px-2',
      className: 'px-2 whitespace-nowrap',
      render: (r) => {
        const used = (r.u ?? 0) + (r.d ?? 0);
        const capBytes = (r.traffic_limit ?? 0) * 1024 * 1024 * 1024;
        return (
          <div className="whitespace-nowrap text-xs tabular-nums">
            <div className="font-mono font-medium text-[var(--ink-primary)]">
              {formatBytes(used)}
            </div>
            <div className="text-[11px] text-[var(--ink-muted)]">
              {capBytes > 0 ? `/ ${r.traffic_limit} GB` : t('common.unlimited')}
            </div>
          </div>
        );
      },
    },
    {
      key: 'groups',
      header: t('nodes.col.groups'),
      headerClassName: 'px-2.5',
      className: 'px-2.5',
      render: (r) => (
        <PermissionGroupsCell
          groupIds={r.group_ids}
          groupMap={groupMap}
          popoverTitle={(count) => t('nodes.groupsPopoverTitle', { count })}
          moreAria={(count) => t('nodes.moreGroupsAria', { count })}
        />
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      headerClassName: 'px-2',
      className: 'px-2 whitespace-nowrap',
      render: (r) => (
        <div className="flex items-center justify-end gap-0.5">
          <Button
            size="icon"
            variant="ghost"
            title={t('nodes.action.genConfig')}
            onClick={() => setConfigNode(r)}
            className="h-7 w-7"
          >
            <Code2 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('nodes.action.edit')}
            onClick={() => {
              setEditingNode(r);
              setDrawerOpen(true);
            }}
            className="h-7 w-7"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('nodes.action.clone')}
            onClick={() => copyMut.mutate(r.id)}
            className="h-7 w-7"
          >
            <Copy className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('nodes.action.resetTraffic')}
            onClick={() => setResetTarget(r)}
            className="h-7 w-7"
          >
            <RotateCcw className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('nodes.action.delete')}
            onClick={() => setDeleteTarget(r)}
            className="h-7 w-7 text-rose-600 hover:text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="space-y-5">
      <ConsolePageHeader
        title={t('nodes.title')}
        description={t('nodes.description')}
        actions={
          <>
            {sortMode ? (
              <>
                <Button variant="outline" size="sm" onClick={() => setSortMode(false)}>
                  {t('common.cancelOrder')}
                </Button>
                <Button
                  size="sm"
                  loading={reorderMut.isPending}
                  onClick={() => reorderMut.mutate(orderedNodes.map((n) => n.id))}
                  leftIcon={<Save className="h-3.5 w-3.5" />}
                >
                  {t('common.saveOrder')}
                </Button>
              </>
            ) : (
              <Button
                variant="outline"
                size="sm"
                onClick={enterSortMode}
                leftIcon={<ArrowUpDown className="h-3.5 w-3.5" />}
              >
                {t('common.reorder')}
              </Button>
            )}
            <Button
              size="sm"
              onClick={() => {
                setEditingNode(null);
                setDrawerOpen(true);
              }}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('nodes.addNode')}
            </Button>
          </>
        }
      />

      {hostFilter && hostFilter !== 'standalone' ? (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--accent-primary)]/25 bg-[var(--accent-soft)] px-4 py-2.5 text-sm">
          <span>
            {t('nodes.filteredByHost')}{' '}
            <strong>{hostMap.get(Number(hostFilter)) ?? `#${hostFilter}`}</strong>
          </span>
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              onClick={() => {
                setEditingNode(null);
                setDrawerOpen(true);
              }}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('nodes.addNodeToHost')}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onClick={() => {
                setHostFilter('');
                searchParams.delete('machine_id');
                setSearchParams(searchParams, { replace: true });
              }}
              leftIcon={<X className="h-3.5 w-3.5" />}
            >
              {t('nodes.clearFilter')}
            </Button>
          </div>
        </div>
      ) : null}

      {/* Batch Action Bar */}
      {selectedIds.length > 0 && !sortMode ? (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] px-4 py-2.5">
          <span className="text-xs font-medium tabular-nums text-[var(--ink-primary)]">
            {t('nodes.selectedCount', { count: selectedIds.length })}
          </span>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="sm"
              variant="outline"
              onClick={() => batchUpdateMut.mutate({ ids: selectedIds, show: true })}
            >
              {t('common.show')}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => batchUpdateMut.mutate({ ids: selectedIds, show: false })}
            >
              {t('common.hide')}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => batchUpdateMut.mutate({ ids: selectedIds, enabled: true })}
            >
              {t('common.enable')}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => batchUpdateMut.mutate({ ids: selectedIds, enabled: false })}
            >
              {t('common.disable')}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => batchResetMut.mutate(selectedIds)}
            >
              {t('nodes.batchResetTraffic')}
            </Button>
            <Button size="sm" variant="danger" onClick={() => setBatchDeleteOpen(true)}>
              {t('nodes.batchDelete')}
            </Button>
          </div>
        </div>
      ) : null}

      <DataTable
        data={filteredNodes}
        columns={columns}
        rowKey={(r) => r.id}
        loading={nodesQuery.isLoading}
        selectable={!sortMode}
        selectedKeys={selectedKeys}
        onSelectedKeysChange={setSelectedKeys}
        searchable={!sortMode}
        searchValue={search}
        onSearchChange={setSearch}
        searchPlaceholder={t('nodes.searchPlaceholder')}
        emptyTitle={t('nodes.emptyTitle')}
        emptyDescription={t('nodes.emptyDesc')}
        emptyAction={
          !search && !typeFilter && !groupFilter && !hostFilter ? (
            <Button
              size="sm"
              onClick={() => {
                setEditingNode(null);
                setDrawerOpen(true);
              }}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('nodes.addNode')}
            </Button>
          ) : undefined
        }
        toolbar={
          !sortMode ? (
            <>
              <Select
                value={typeFilter}
                onChange={(e) => setTypeFilter(e.target.value)}
                options={[
                  { value: '', label: t('nodes.allProtocols') },
                  ...PROXY_PROTOCOLS.map((p) => ({ value: p, label: p.toUpperCase() })),
                ]}
                className="h-9 text-xs"
              />
              <Select
                value={groupFilter}
                onChange={(e) => setGroupFilter(e.target.value)}
                options={[
                  { value: '', label: t('nodes.allGroups') },
                  ...(groupsQuery.data ?? []).map((g) => ({
                    value: String(g.id),
                    label: g.name,
                  })),
                ]}
                className="h-9 text-xs"
              />
              <Select
                value={hostFilter}
                onChange={(e) => setHostFilter(e.target.value)}
                options={[
                  { value: '', label: t('nodes.allHosts') },
                  { value: 'standalone', label: t('nodes.standaloneOnly') },
                  ...(hostsQuery.data ?? []).map((h) => ({
                    value: String(h.id),
                    label: h.name,
                  })),
                ]}
                className="h-9 text-xs"
              />
            </>
          ) : null
        }
      />

      <NodeEditorDrawer
        open={drawerOpen}
        onClose={() => {
          setDrawerOpen(false);
          setEditingNode(null);
        }}
        node={editingNode}
        defaultMachineId={hostFilter && hostFilter !== 'standalone' ? Number(hostFilter) : null}
        groups={groupsQuery.data ?? []}
        routes={routesQuery.data ?? []}
        hosts={hostsQuery.data ?? []}
        allNodes={nodesQuery.data ?? []}
        saving={saveNodeMut.isPending}
        onSave={(payload) => saveNodeMut.mutate(payload)}
      />

      {/* Quick Node Config Generator Modal */}
      {(() => {
        const configExt = configFormat === 'v2bx' ? '.json' : '.yaml';
        const configFilename =
          agentConfigQuery.data?.filename ||
          (configFormat === 'v2bx' ? 'config.json' : 'config.yaml');
        const configMime =
          configFormat === 'v2bx'
            ? 'application/json;charset=utf-8'
            : 'application/x-yaml;charset=utf-8';
        return (
          <Modal
            open={Boolean(configNode)}
            onClose={() => {
              setConfigNode(null);
              setConfigCopied(false);
            }}
            title={
              configNode
                ? t('nodes.configModal.title', { name: configNode.name })
                : t('nodes.configModal.titleEmpty')
            }
            description={t('nodes.configModal.desc')}
            size="lg"
            footer={
              <>
                <Button variant="outline" onClick={() => setConfigNode(null)}>
                  {t('common.close')}
                </Button>
                <Button
                  variant="outline"
                  disabled={!agentConfigQuery.data}
                  onClick={async () => {
                    if (!agentConfigQuery.data) return;
                    const ok = await copyToClipboard(agentConfigQuery.data.content);
                    if (ok) {
                      setConfigCopied(true);
                      toast.success(t('nodes.toast.configCopied'));
                      window.setTimeout(() => setConfigCopied(false), 1800);
                    }
                  }}
                  leftIcon={
                    configCopied ? (
                      <Check className="h-3.5 w-3.5 text-emerald-500" />
                    ) : (
                      <Copy className="h-3.5 w-3.5" />
                    )
                  }
                >
                  {configCopied ? t('nodes.configModal.copiedBtn') : t('nodes.configModal.copy')}
                </Button>
                <Button
                  disabled={!agentConfigQuery.data}
                  onClick={() => {
                    if (!agentConfigQuery.data) return;
                    downloadTextFile(configFilename, agentConfigQuery.data.content, configMime);
                  }}
                  leftIcon={<Download className="h-3.5 w-3.5" />}
                >
                  {t('nodes.configModal.downloadExt', { ext: configExt })}
                </Button>
              </>
            }
          >
            <div className="space-y-4">
              {/* 3-Step Quick-Guide Callout */}
              <div className="rounded-xl border border-[var(--accent-primary)]/25 bg-[var(--accent-soft)]/50 p-3.5">
                <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--accent-primary)]">
                  <Sparkles className="h-3.5 w-3.5" />
                  <span>{t('nodes.configModal.guideTitle')}</span>
                </div>
                <ol className="mt-2 grid grid-cols-1 gap-2 text-xs leading-relaxed text-[var(--ink-secondary)] sm:grid-cols-3">
                  <li className="flex items-start gap-2 rounded-lg bg-[var(--surface-card)]/85 px-2.5 py-2 border border-[var(--border-default)]/70">
                    <span className="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-[var(--accent-primary)] text-[10px] font-bold text-white">
                      1
                    </span>
                    <span>{t('nodes.configModal.step1')}</span>
                  </li>
                  <li className="flex items-start gap-2 rounded-lg bg-[var(--surface-card)]/85 px-2.5 py-2 border border-[var(--border-default)]/70">
                    <span className="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-[var(--accent-primary)] text-[10px] font-bold text-white">
                      2
                    </span>
                    <span>
                      {configFormat === 'v2bx'
                        ? t('nodes.configModal.step2V2bx')
                        : t('nodes.configModal.step2Other', { file: configFilename })}
                    </span>
                  </li>
                  <li className="flex items-start gap-2 rounded-lg bg-[var(--surface-card)]/85 px-2.5 py-2 border border-[var(--border-default)]/70">
                    <span className="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-[var(--accent-primary)] text-[10px] font-bold text-white">
                      3
                    </span>
                    <span>
                      {configFormat === 'v2bx'
                        ? t('nodes.configModal.step3V2bx')
                        : t('nodes.configModal.step3Other')}
                    </span>
                  </li>
                </ol>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Select
                  label={t('nodes.configModal.format')}
                  value={configFormat}
                  onChange={(e) =>
                    setConfigFormat(e.target.value as 'v2bx' | 'xrayr' | 'edge-agent')
                  }
                  options={[
                    { value: 'v2bx', label: 'V2bX (JSON)' },
                    { value: 'xrayr', label: 'XrayR (YAML)' },
                    { value: 'edge-agent', label: 'Edge Agent (YAML)' },
                  ]}
                />
                <Select
                  label={t('nodes.configModal.mode')}
                  value={configMode}
                  onChange={(e) => setConfigMode(e.target.value as 'native' | 'bridge')}
                  options={[
                    { value: 'native', label: t('nodes.configModal.modeNative') },
                    { value: 'bridge', label: t('nodes.configModal.modeBridge') },
                  ]}
                />
              </div>

              {configNode ? (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/50 px-3 py-2 text-xs">
                  <div className="flex flex-wrap items-center gap-2 font-mono">
                    <span
                      className="rounded px-1.5 py-0.5 text-[10px] font-semibold uppercase text-white"
                      style={{ backgroundColor: getProtocolColor(configNode.type) }}
                    >
                      {configNode.type}
                    </span>
                    <button
                      type="button"
                      onClick={async () => {
                        if (await copyToClipboard(String(configNode.id))) {
                          toast.success(t('nodes.toast.idCopied', { id: configNode.id }));
                        }
                      }}
                      className="inline-flex items-center gap-1 font-semibold text-[var(--ink-primary)] hover:text-[var(--accent-primary)] cursor-pointer"
                      title={t('nodes.copyIdTitle', { id: configNode.id })}
                    >
                      NodeID: #{configNode.id}
                      <Copy className="h-3 w-3 opacity-65" />
                    </button>
                    <span className="text-[var(--ink-muted)]">·</span>
                    <span className="text-[var(--ink-secondary)]">
                      {configNode.host}:{configNode.port}
                    </span>
                  </div>
                  <Badge variant="neutral" size="sm" className="font-mono">
                    {configFilename}
                  </Badge>
                </div>
              ) : null}

              {agentConfigQuery.isLoading ? (
                <div className="flex h-48 items-center justify-center">
                  <Spinner size="lg" className="text-[var(--accent-primary)]" />
                </div>
              ) : (
                <pre className="max-h-96 overflow-auto rounded-xl border border-[var(--border-default)] bg-slate-950 p-4 font-mono text-xs leading-relaxed text-slate-100">
                  {agentConfigQuery.data?.content || t('nodes.configModal.empty')}
                </pre>
              )}
            </div>
          </Modal>
        );
      })()}

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) deleteMut.mutate(deleteTarget.id);
        }}
        title={t('nodes.deleteConfirm.title')}
        description={t('nodes.deleteConfirm.desc', {
          name: deleteTarget?.name ?? '',
          id: deleteTarget?.id ?? '',
        })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteMut.isPending}
      />

      <ConfirmDialog
        open={Boolean(resetTarget)}
        onClose={() => setResetTarget(null)}
        onConfirm={() => {
          if (resetTarget) resetTrafficMut.mutate(resetTarget.id);
        }}
        title={t('nodes.resetConfirm.title')}
        description={t('nodes.resetConfirm.desc', { name: resetTarget?.name ?? '' })}
        confirmLabel={t('common.reset')}
        cancelLabel={t('common.cancel')}
        loading={resetTrafficMut.isPending}
      />

      <ConfirmDialog
        open={batchDeleteOpen}
        onClose={() => setBatchDeleteOpen(false)}
        onConfirm={() => batchDeleteMut.mutate(selectedIds)}
        title={t('nodes.batchDeleteConfirm.title')}
        description={t('nodes.batchDeleteConfirm.desc', { count: selectedIds.length })}
        confirmLabel={t('common.deleteAll')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={batchDeleteMut.isPending}
      />
    </div>
  );
}
