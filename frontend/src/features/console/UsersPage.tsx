import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { createPortal } from 'react-dom';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { QRCodeSVG } from 'qrcode.react';
import {
  Activity,
  Ban,
  BarChart2,
  Check,
  Copy,
  Download,
  Edit3,
  ExternalLink,
  Eye,
  Filter,
  History,
  Image as ImageIcon,
  KeyRound,
  LogIn,
  Mail,
  MoreHorizontal,
  Plus,
  QrCode,
  Receipt,
  RefreshCw,
  RotateCcw,
  Search,
  Smartphone,
  Trash2,
  UserPlus,
  Users as UsersIcon,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  assignOrder,
  batchBanUsers,
  broadcastUsersMail,
  createConsoleUser,
  deleteConsoleUser,
  exportUsersCsv,
  generateConsoleUsers,
  getConsolePlans,
  getConsoleUsers,
  getTrafficResetLogs,
  getTrafficResetStats,
  getUserResetHistory,
  getUserTrafficStats,
  impersonateUser,
  resetUserTraffic,
  rotateUserSecret,
  updateConsoleUser,
} from '@/api/console';
import { cn } from '@/lib/cn';
import { runtime } from '@/lib/runtime';
import { useSessionStore } from '@/stores/session';
import {
  Badge,
  Button,
  ConfirmDialog,
  DEFAULT_PAGE_SIZE_OPTIONS,
  DataTable,
  Drawer,
  Input,
  Modal,
  Select,
  Spinner,
  Switch,
  Tabs,
  Textarea,
  copyToClipboard,
  daysUntil,
  formatBytes,
  formatCents,
  formatDateTime,
  formatRelativeTime,
  usePersistedPageSize,
  type DataTableColumn,
} from '@/components/ui';
import {
  ALL_PERIOD_KEYS,
  type FilterOperator,
  type FilterRule,
  type PeriodKey,
} from '@/types/common';
import type {
  ConsoleGeneratedUserDTO,
  ConsoleUserDTO,
  TrafficResetLogDTO,
  UserTrafficStatDTO,
} from '@/types/console';
import {
  ConsolePageHeader,
  centsToMajorInput,
  downloadTextFile,
  fromLocalDateTimeInput,
  majorInputToCents,
  showErrorToast,
  toLocalDateTimeInput,
  useCurrencySymbol,
} from './shared';
import { useOpsT, type OpsTranslationKey } from './consoleI18nOps';

const BYTES_PER_GB = 1024 ** 3;
const UNLIMITED_QUOTA_BYTES = 100 * 1024 ** 4; // >= 100 TB treated cleanly as unlimited display
const MAX_EDITABLE_GB = 8_000_000; // ~7.6 PB, strictly within JS MAX_SAFE_INTEGER when converted to bytes

const QR_PROTOCOL_PILLS = [
  { key: 'vless', label: 'VLESS' },
  { key: 'shadowsocks', label: 'SS' },
  { key: 'hysteria2', label: 'Hysteria2' },
  { key: 'trojan', label: 'Trojan' },
  { key: 'anytls', label: 'AnyTLS' },
] as const;

const FILTER_FIELD_KEYS: Array<{ value: string; key: OpsTranslationKey }> = [
  { value: 'email', key: 'users.field.email' },
  { value: 'id', key: 'users.field.id' },
  { value: 'plan_id', key: 'users.field.plan_id' },
  { value: 'group_id', key: 'users.field.group_id' },
  { value: 'transfer_enable', key: 'users.field.transfer_enable' },
  { value: 'total_used', key: 'users.field.total_used' },
  { value: 'online_count', key: 'users.field.online_count' },
  { value: 'expired_at', key: 'users.field.expired_at' },
  { value: 'uuid', key: 'users.field.uuid' },
  { value: 'token', key: 'users.field.token' },
  { value: 'banned', key: 'users.field.banned' },
  { value: 'remarks', key: 'users.field.remarks' },
  { value: 'inviter_email', key: 'users.field.inviter_email' },
  { value: 'invite_user_id', key: 'users.field.invite_user_id' },
  { value: 'is_admin', key: 'users.field.is_admin' },
  { value: 'is_staff', key: 'users.field.is_staff' },
];

const FILTER_OP_KEYS: Array<{ value: FilterOperator; key: OpsTranslationKey }> = [
  { value: 'contains', key: 'users.op.contains' },
  { value: 'eq', key: 'users.op.eq' },
  { value: 'neq', key: 'users.op.neq' },
  { value: 'gt', key: 'users.op.gt' },
  { value: 'gte', key: 'users.op.gte' },
  { value: 'lt', key: 'users.op.lt' },
  { value: 'lte', key: 'users.op.lte' },
  { value: 'null', key: 'users.op.null' },
  { value: 'notnull', key: 'users.op.notnull' },
];

type QuickStatusFilter = 'all' | 'active' | 'banned' | 'admins';

function resolveHandoffUrl(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  if (!trimmed) return trimmed;
  if (/^https?:\/\//i.test(trimmed)) {
    return trimmed;
  }
  if (typeof window !== 'undefined' && window.location?.origin) {
    try {
      return new URL(trimmed, window.location.origin).toString();
    } catch {
      return trimmed;
    }
  }
  return trimmed;
}

function appendProtocolTypesParam(baseUrl: string, protocols: string[]): string {
  const trimmed = baseUrl.trim();
  if (!trimmed || protocols.length === 0) return trimmed;
  const typesValue = protocols.join(',');
  try {
    const parsed = new URL(trimmed);
    parsed.searchParams.set('types', typesValue);
    return parsed.toString();
  } catch {
    const cleaned = trimmed.replace(/([?&])types=[^&]*/i, '').replace(/[?&]$/, '');
    const sep = cleaned.includes('?') ? '&' : '?';
    return `${cleaned}${sep}types=${encodeURIComponent(typesValue)}`;
  }
}

function toBase64UrlUtf8(input: string): string {
  const bytes = new TextEncoder().encode(input);
  let binary = '';
  for (let i = 0; i < bytes.length; i += 1) {
    binary += String.fromCharCode(bytes[i]);
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function sanitizeFilenamePart(raw: string): string {
  return raw.replace(/[^a-zA-Z0-9._-]+/g, '_').replace(/^_+|_+$/g, '') || 'subscription';
}

function extendLocalDateTime(currentInput: string, days: number): string {
  const nowSec = Math.floor(Date.now() / 1000);
  const currentSec = fromLocalDateTimeInput(currentInput);
  const baseSec = currentSec && currentSec > nowSec ? currentSec : nowSec;
  return toLocalDateTimeInput(baseSec + days * 86400);
}

interface UserSubscriptionQrPanelProps {
  user: Pick<ConsoleUserDTO, 'id' | 'email' | 'subscribe_url' | 'token' | 'plan_name' | 'banned'>;
  variant: 'modal' | 'drawer' | 'compact';
  onRotateRequest?: () => void;
  rotating?: boolean;
}

function UserSubscriptionQrPanel({
  user,
  variant,
  onRotateRequest,
  rotating = false,
}: UserSubscriptionQrPanelProps) {
  const { t } = useOpsT();
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const brandName = bootstrap?.brand?.name || 'Subscription';

  const [selectedProtos, setSelectedProtos] = useState<string[]>([]);
  const [copiedKey, setCopiedKey] = useState<'url' | 'clash' | 'shadowrocket' | null>(null);
  const svgContainerRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    setSelectedProtos([]);
    setCopiedKey(null);
  }, [user.id]);

  const baseSubUrl = useMemo(() => {
    if (user.subscribe_url && user.subscribe_url.trim()) {
      return user.subscribe_url.trim();
    }
    return '';
  }, [user.subscribe_url]);

  const effectiveUrl = useMemo(
    () => appendProtocolTypesParam(baseSubUrl, selectedProtos),
    [baseSubUrl, selectedProtos],
  );

  const toggleProto = (proto: string) => {
    setSelectedProtos((prev) =>
      prev.includes(proto) ? prev.filter((p) => p !== proto) : [...prev, proto],
    );
  };

  const handleCopy = async (kind: 'url' | 'clash' | 'shadowrocket') => {
    if (!effectiveUrl) return;
    let payload = effectiveUrl;
    let msg = t('users.subUrlCopied');
    if (kind === 'clash') {
      payload = `clash://install-config?url=${encodeURIComponent(effectiveUrl)}&name=${encodeURIComponent(brandName)}`;
      msg = t('users.qrClashCopied');
    } else if (kind === 'shadowrocket') {
      payload = `shadowrocket://add/sub://${toBase64UrlUtf8(effectiveUrl)}?remark=${encodeURIComponent(brandName)}`;
      msg = t('users.qrShadowrocketCopied');
    }
    if (await copyToClipboard(payload)) {
      setCopiedKey(kind);
      toast.success(msg);
      window.setTimeout(() => {
        setCopiedKey((prev) => (prev === kind ? null : prev));
      }, 1800);
    }
  };

  const buildStandaloneSvg = (): string | null => {
    const svgEl = svgContainerRef.current?.querySelector('svg');
    if (!svgEl) return null;
    const cloned = svgEl.cloneNode(true) as SVGSVGElement;
    const width = Number(cloned.getAttribute('width')) || 200;
    const height = Number(cloned.getAttribute('height')) || 200;
    const pad = 16;
    const totalW = width + pad * 2;
    const totalH = height + pad * 2;
    const inner = new XMLSerializer().serializeToString(cloned);
    return `<svg xmlns="http://www.w3.org/2000/svg" width="${totalW}" height="${totalH}" viewBox="0 0 ${totalW} ${totalH}"><rect width="100%" height="100%" fill="#ffffff"/><g transform="translate(${pad},${pad})">${inner}</g></svg>`;
  };

  const handleDownloadSvg = () => {
    const svgContent = buildStandaloneSvg();
    if (!svgContent) return;
    const filename = `sub-${sanitizeFilenamePart(user.email)}.svg`;
    downloadTextFile(filename, svgContent, 'image/svg+xml;charset=utf-8');
    toast.success(t('users.qrDownloaded'));
  };

  const handleDownloadPng = () => {
    const svgEl = svgContainerRef.current?.querySelector('svg');
    if (!svgEl) return;
    const serialized = new XMLSerializer().serializeToString(svgEl);
    const svgBlob = new Blob([serialized], { type: 'image/svg+xml;charset=utf-8' });
    const blobUrl = URL.createObjectURL(svgBlob);
    const img = new Image();
    img.onload = () => {
      try {
        const canvasSize = 512;
        const margin = 36;
        const canvas = document.createElement('canvas');
        canvas.width = canvasSize;
        canvas.height = canvasSize;
        const ctx = canvas.getContext('2d');
        if (!ctx) return;
        ctx.fillStyle = '#ffffff';
        ctx.fillRect(0, 0, canvasSize, canvasSize);
        ctx.drawImage(img, margin, margin, canvasSize - margin * 2, canvasSize - margin * 2);
        canvas.toBlob((pngBlob) => {
          if (!pngBlob) return;
          const dlUrl = URL.createObjectURL(pngBlob);
          const a = document.createElement('a');
          a.href = dlUrl;
          a.download = `sub-${sanitizeFilenamePart(user.email)}.png`;
          document.body.appendChild(a);
          a.click();
          a.remove();
          URL.revokeObjectURL(dlUrl);
          toast.success(t('users.qrDownloaded'));
        }, 'image/png');
      } finally {
        URL.revokeObjectURL(blobUrl);
      }
    };
    img.onerror = () => {
      URL.revokeObjectURL(blobUrl);
    };
    img.src = blobUrl;
  };

  if (!baseSubUrl) {
    return (
      <div className="rounded-xl border border-dashed border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4 text-center text-xs text-[var(--ink-muted)]">
        {t('users.qrUnavailable')}
      </div>
    );
  }

  const isModal = variant === 'modal';
  const qrSize = isModal ? 196 : variant === 'drawer' ? 148 : 132;

  return (
    <div
      className={cn(
        isModal
          ? 'flex flex-col items-center gap-4'
          : 'flex flex-col gap-4 sm:flex-row sm:items-start',
      )}
    >
      {/* Pure white bordered QR card so cameras scan effortlessly in both light & dark modes */}
      <div className={cn('flex flex-col items-center gap-2', isModal ? '' : 'shrink-0')}>
        <div
          ref={svgContainerRef}
          className="rounded-xl border border-slate-200 bg-white p-3 shadow-sm"
        >
          <QRCodeSVG
            value={effectiveUrl}
            size={qrSize}
            level="M"
            bgColor="#ffffff"
            fgColor="#0f172a"
            includeMargin={false}
          />
        </div>
        <div className="flex items-center gap-1.5">
          <Button
            size="sm"
            variant="outline"
            onClick={handleDownloadPng}
            leftIcon={<ImageIcon className="h-3 w-3" />}
            className="h-7 px-2 text-[11px]"
          >
            {t('users.qrDownloadPng')}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={handleDownloadSvg}
            leftIcon={<Download className="h-3 w-3" />}
            className="h-7 px-2 text-[11px]"
          >
            {t('users.qrDownloadSvg')}
          </Button>
        </div>
      </div>

      {/* Right / Bottom controls: protocol pills + URL + actions */}
      <div className="min-w-0 flex-1 space-y-3 w-full">
        {/* Protocol Filter Pills */}
        <div className="space-y-1.5">
          <div className="text-[11px] font-medium text-[var(--ink-muted)]">
            {t('users.qrProtoFilter')}
          </div>
          <div className="flex flex-wrap gap-1.5">
            <button
              type="button"
              onClick={() => setSelectedProtos([])}
              className={cn(
                'rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors cursor-pointer',
                selectedProtos.length === 0
                  ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                  : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]',
              )}
            >
              {t('users.qrProtoAll')}
            </button>
            {QR_PROTOCOL_PILLS.map((pill) => {
              const active = selectedProtos.includes(pill.key);
              return (
                <button
                  key={pill.key}
                  type="button"
                  onClick={() => toggleProto(pill.key)}
                  className={cn(
                    'rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors cursor-pointer',
                    active
                      ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                      : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]',
                  )}
                >
                  {pill.label}
                </button>
              );
            })}
          </div>
        </div>

        {/* Full Subscription URL */}
        <div className="rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] px-3 py-2 font-mono text-[11px] leading-relaxed break-all text-[var(--ink-secondary)] select-all">
          {effectiveUrl}
        </div>

        {/* Action Buttons */}
        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            size="sm"
            onClick={() => void handleCopy('url')}
            leftIcon={
              copiedKey === 'url' ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />
            }
          >
            {copiedKey === 'url' ? t('users.qrCopied') : t('users.qrCopyLink')}
          </Button>
          <Button
            size="sm"
            variant="outline"
            onClick={() => void handleCopy('shadowrocket')}
            leftIcon={
              copiedKey === 'shadowrocket' ? (
                <Check className="h-3.5 w-3.5" />
              ) : (
                <Smartphone className="h-3.5 w-3.5" />
              )
            }
          >
            {t('users.qrCopyShadowrocket')}
          </Button>
          <Button
            size="sm"
            variant="outline"
            onClick={() => void handleCopy('clash')}
            leftIcon={
              copiedKey === 'clash' ? (
                <Check className="h-3.5 w-3.5" />
              ) : (
                <Copy className="h-3.5 w-3.5" />
              )
            }
          >
            {t('users.qrCopyClash')}
          </Button>
          {onRotateRequest ? (
            <Button
              size="sm"
              variant="ghost"
              loading={rotating}
              onClick={onRotateRequest}
              leftIcon={<RefreshCw className="h-3.5 w-3.5" />}
              className="text-amber-600 hover:bg-amber-500/10 hover:text-amber-700 dark:text-amber-400"
            >
              {t('users.qrRotateBtn')}
            </Button>
          ) : null}
        </div>
      </div>
    </div>
  );
}

export interface UsersPageProps {
  defaultTab?: 'users' | 'resets';
}

export function UsersPage({ defaultTab = 'users' }: UsersPageProps) {
  const { t, dateLocale, periodLabel } = useOpsT();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const currency = useCurrencySymbol();
  const basePath = runtime.consolePrefix.replace(/\/+$/, '');
  const [searchParams] = useSearchParams();

  const [tab, setTab] = useState<'users' | 'resets'>(defaultTab);
  useEffect(() => {
    setTab(defaultTab);
  }, [defaultTab]);

  // Users query state + 300ms debounced quick search
  const initialEmailQuery = searchParams.get('email') ?? '';
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = usePersistedPageSize('console.pageSize.users', 20);
  const [searchInput, setSearchInput] = useState(initialEmailQuery);
  const [debouncedSearch, setDebouncedSearch] = useState(initialEmailQuery);
  const [quickStatus, setQuickStatus] = useState<QuickStatusFilter>('all');
  const [sortKey, setSortKey] = useState('id');
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('desc');
  const [filters, setFilters] = useState<FilterRule[]>([]);
  const [filterDrawerOpen, setFilterDrawerOpen] = useState(false);
  const [selectedKeys, setSelectedKeys] = useState<Array<string | number>>([]);
  const [actionMenu, setActionMenu] = useState<{
    user: ConsoleUserDTO;
    top?: number;
    bottom?: number;
    right: number;
  } | null>(null);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedSearch((prev) => {
        if (prev !== searchInput) setPage(1);
        return searchInput;
      });
    }, 300);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  // Edit User Drawer state
  const [editingUser, setEditingUser] = useState<ConsoleUserDTO | null>(null);
  const [uEmail, setUEmail] = useState('');
  const [uPassword, setUPassword] = useState('');
  const [uInviter, setUInviter] = useState('');
  const [uBalance, setUBalance] = useState('');
  const [uCommBal, setUCommBal] = useState('');
  const [uUpGb, setUUpGb] = useState('');
  const [uDownGb, setUDownGb] = useState('');
  const [uTotalGb, setUTotalGb] = useState('');
  const [uExpiredAt, setUExpiredAt] = useState('');
  const [uPlanId, setUPlanId] = useState('');
  const [uBanned, setUBanned] = useState(false);
  const [uCommType, setUCommType] = useState('0');
  const [uCommRate, setUCommRate] = useState('');
  const [uDiscount, setUDiscount] = useState('');
  const [uSpeed, setUSpeed] = useState('');
  const [uDevice, setUDevice] = useState('');
  const [uAdmin, setUAdmin] = useState(false);
  const [uStaff, setUStaff] = useState(false);
  const [uRemarks, setURemarks] = useState('');
  const [editErrors, setEditErrors] = useState<Record<string, string>>({});
  const initialTrafficRef = useRef<{ up: string; down: string; total: string }>({
    up: '',
    down: '',
    total: '',
  });

  // Row Modals
  const [qrUser, setQrUser] = useState<ConsoleUserDTO | null>(null);
  const [detailUser, setDetailUser] = useState<ConsoleUserDTO | null>(null);
  const [trafficUser, setTrafficUser] = useState<ConsoleUserDTO | null>(null);
  const [trafficPage, setTrafficPage] = useState(1);
  const [resetUser, setResetUser] = useState<ConsoleUserDTO | null>(null);
  const [resetModalTab, setResetModalTab] = useState<'action' | 'history'>('action');
  const [resetReason, setResetReason] = useState('');
  const [rotateTarget, setRotateTarget] = useState<ConsoleUserDTO | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<ConsoleUserDTO | null>(null);
  const [impersonateData, setImpersonateData] = useState<{ email: string; url: string } | null>(
    null,
  );

  // Assign Order Modal
  const [assignUser, setAssignUser] = useState<ConsoleUserDTO | null>(null);
  const [assignPlanId, setAssignPlanId] = useState('');
  const [assignPeriod, setAssignPeriod] = useState<PeriodKey>('monthly');
  const [assignAmount, setAssignAmount] = useState('');
  const [assignError, setAssignError] = useState('');

  // Single Create & Batch Generate Modal
  const [genOpen, setGenOpen] = useState(false);
  const [createTab, setCreateTab] = useState<'single' | 'batch'>('single');
  const [singleEmail, setSingleEmail] = useState('');
  const [singlePassword, setSinglePassword] = useState('');
  const [singlePlanId, setSinglePlanId] = useState('');
  const [singleExpired, setSingleExpired] = useState('');
  const [singleRemarks, setSingleRemarks] = useState('');
  const [genPrefix, setGenPrefix] = useState('');
  const [genDomain, setGenDomain] = useState('example.com');
  const [genPassword, setGenPassword] = useState('');
  const [genPlanId, setGenPlanId] = useState('');
  const [genExpired, setGenExpired] = useState('');
  const [genCount, setGenCount] = useState('5');
  const [genRemarks, setGenRemarks] = useState('');
  const [createErrors, setCreateErrors] = useState<Record<string, string>>({});
  const [generatedUsers, setGeneratedUsers] = useState<ConsoleGeneratedUserDTO[] | null>(null);

  const [broadcastOpen, setBroadcastOpen] = useState(false);
  const [broadcastSubject, setBroadcastSubject] = useState('');
  const [broadcastContent, setBroadcastContent] = useState('');
  const [broadcastErrors, setBroadcastErrors] = useState<Record<string, string>>({});
  const [batchBanOpen, setBatchBanOpen] = useState(false);
  const [resetStatsOpen, setResetStatsOpen] = useState(false);
  const [resetStatsDays, setResetStatsDays] = useState(30);

  // Traffic Reset Logs Tab state
  const [resetLogsPage, setResetLogsPage] = useState(1);
  const [resetLogsPageSize, setResetLogsPageSize] = usePersistedPageSize(
    'console.pageSize.resetLogs',
    20,
  );
  const [resetLogsQueryText, setResetLogsQueryText] = useState('');
  const [resetLogsType, setResetLogsType] = useState('');
  const [resetLogsSource, setResetLogsSource] = useState('');
  const [resetLogsStart, setResetLogsStart] = useState('');
  const [resetLogsEnd, setResetLogsEnd] = useState('');

  useEffect(() => {
    if (!actionMenu) return;
    const handlePointerDown = (e: MouseEvent) => {
      const target = e.target as HTMLElement | null;
      if (target?.closest('[data-row-action-menu], [data-row-action-trigger]')) {
        return;
      }
      setActionMenu(null);
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setActionMenu(null);
    };
    const handleDismiss = () => setActionMenu(null);
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    window.addEventListener('scroll', handleDismiss, true);
    window.addEventListener('resize', handleDismiss);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
      window.removeEventListener('scroll', handleDismiss, true);
      window.removeEventListener('resize', handleDismiss);
    };
  }, [actionMenu]);

  useEffect(() => {
    setActionMenu(null);
  }, [tab, page, pageSize]);

  const toggleRowActionMenu = (user: ConsoleUserDTO, trigger: HTMLButtonElement) => {
    setActionMenu((prev) => {
      if (prev?.user.id === user.id) return null;
      const rect = trigger.getBoundingClientRect();
      const estimatedMenuHeight = 290;
      const openUp =
        window.innerHeight - rect.bottom < estimatedMenuHeight && rect.top > estimatedMenuHeight;
      const right = Math.max(8, window.innerWidth - rect.right);
      if (openUp) {
        return {
          user,
          bottom: Math.max(8, window.innerHeight - rect.top + 4),
          right,
        };
      }
      return {
        user,
        top: rect.bottom + 4,
        right,
      };
    });
  };

  const filterFieldOptions = useMemo(
    () => FILTER_FIELD_KEYS.map((f) => ({ value: f.value, label: t(f.key) })),
    [t],
  );
  const filterOpOptions = useMemo(
    () => FILTER_OP_KEYS.map((o) => ({ value: o.value, label: t(o.key) })),
    [t],
  );
  const fieldLabelMap = useMemo(
    () => new Map(filterFieldOptions.map((f) => [f.value, f.label])),
    [filterFieldOptions],
  );
  const opLabelMap = useMemo(
    () => new Map(filterOpOptions.map((o) => [o.value, o.label])),
    [filterOpOptions],
  );

  const effectiveFilters = useMemo<FilterRule[]>(() => {
    const quickRule: FilterRule | null =
      quickStatus === 'active'
        ? { field: 'banned', op: 'eq', value: 0, logic: 'and' }
        : quickStatus === 'banned'
          ? { field: 'banned', op: 'eq', value: 1, logic: 'and' }
          : quickStatus === 'admins'
            ? { field: 'is_admin', op: 'eq', value: 1, logic: 'and' }
            : null;
    if (!quickRule) return filters;
    return [...filters, quickRule];
  }, [filters, quickStatus]);

  const resetSourceLabel = (src: string) => {
    if (src === 'manual') return t('users.sourceManual');
    if (src === 'cron') return t('users.sourceCron');
    if (src === 'auto') return t('users.sourceAuto');
    if (src === 'api') return t('users.sourceApi');
    if (src === 'user_access') return t('users.sourceUserAccess');
    if (src === 'order') return t('users.sourceOrder');
    if (src === 'gift_card') return t('users.sourceGiftCard');
    return src;
  };

  const resetTypeLabel = (rt: string) => {
    if (rt === 'monthly') return t('users.resetTypeMonthly');
    if (rt === 'first_day_month') return t('users.resetTypeFirstMonth');
    if (rt === 'yearly') return t('users.resetTypeYearly');
    if (rt === 'first_day_year') return t('users.resetTypeFirstYear');
    if (rt === 'manual') return t('users.resetTypeManual');
    if (rt === 'purchase') return t('users.resetTypePurchase');
    return rt;
  };

  const plansQuery = useQuery({ queryKey: ['console', 'plans'], queryFn: getConsolePlans });

  const usersQuery = useQuery({
    queryKey: [
      'console',
      'users',
      page,
      pageSize,
      debouncedSearch,
      sortKey,
      sortDir,
      effectiveFilters,
    ],
    queryFn: () =>
      getConsoleUsers({
        page,
        per_page: pageSize,
        q: debouncedSearch.trim() || undefined,
        sort: `${sortKey}:${sortDir}`,
        filter: effectiveFilters.length > 0 ? effectiveFilters : undefined,
      }),
    placeholderData: keepPreviousData,
    enabled: tab === 'users',
  });

  const trafficLogsQuery = useQuery({
    queryKey: ['console', 'user-traffic', trafficUser?.id, trafficPage],
    queryFn: () =>
      getUserTrafficStats({ user_id: trafficUser!.id, page: trafficPage, per_page: 15 }),
    enabled: Boolean(trafficUser),
  });

  const userResetHistoryQuery = useQuery({
    queryKey: ['console', 'user-reset-history', resetUser?.id],
    queryFn: () => getUserResetHistory(resetUser!.id),
    enabled: Boolean(resetUser),
  });

  const resetStatsQuery = useQuery({
    queryKey: ['console', 'reset-stats', resetStatsDays],
    queryFn: () => getTrafficResetStats(resetStatsDays),
    enabled: resetStatsOpen,
  });

  const resetLogsQuery = useQuery({
    queryKey: [
      'console',
      'traffic-reset-logs',
      resetLogsPage,
      resetLogsPageSize,
      resetLogsQueryText,
      resetLogsType,
      resetLogsSource,
      resetLogsStart,
      resetLogsEnd,
    ],
    queryFn: () =>
      getTrafficResetLogs({
        page: resetLogsPage,
        per_page: resetLogsPageSize,
        q: resetLogsQueryText.trim() || undefined,
        reset_type: resetLogsType || undefined,
        trigger_source: resetLogsSource || undefined,
        start_date: resetLogsStart || undefined,
        end_date: resetLogsEnd || undefined,
      }),
    placeholderData: keepPreviousData,
    enabled: tab === 'resets',
  });

  const invalidateUsers = () => {
    void queryClient.invalidateQueries({ queryKey: ['console', 'users'] });
  };

  const parseGbToBytesSafe = (raw: string): number | null => {
    const trimmed = raw.trim();
    if (trimmed === '') return null;
    const num = Number(trimmed);
    if (!Number.isFinite(num) || num < 0 || num > MAX_EDITABLE_GB) {
      return null;
    }
    return Math.round(num * BYTES_PER_GB);
  };

  const updateUserMut = useMutation({
    mutationFn: () => {
      if (!editingUser) throw new Error('No user');
      const upDirty = uUpGb.trim() !== initialTrafficRef.current.up;
      const downDirty = uDownGb.trim() !== initialTrafficRef.current.down;
      const totalDirty = uTotalGb.trim() !== initialTrafficRef.current.total;

      return updateConsoleUser(editingUser.id, {
        email: uEmail.trim(),
        password: uPassword.trim() || undefined,
        inviter_email: uInviter.trim() || null,
        balance: majorInputToCents(uBalance) ?? 0,
        commission_balance: majorInputToCents(uCommBal) ?? 0,
        u: upDirty && uUpGb.trim() !== '' ? (parseGbToBytesSafe(uUpGb) ?? undefined) : undefined,
        d: downDirty && uDownGb.trim() !== '' ? (parseGbToBytesSafe(uDownGb) ?? undefined) : undefined,
        transfer_enable:
          totalDirty && uTotalGb.trim() !== ''
            ? (parseGbToBytesSafe(uTotalGb) ?? undefined)
            : undefined,
        expired_at: uExpiredAt.trim() ? fromLocalDateTimeInput(uExpiredAt) : null,
        plan_id: uPlanId ? Number(uPlanId) : null,
        banned: uBanned,
        commission_type: Number(uCommType),
        commission_rate: uCommRate.trim() !== '' ? Number(uCommRate) : null,
        discount: uDiscount.trim() !== '' ? Number(uDiscount) : null,
        speed_limit: uSpeed.trim() !== '' ? Number(uSpeed) : null,
        device_limit: uDevice.trim() !== '' ? Number(uDevice) : null,
        is_admin: uAdmin,
        is_staff: uStaff,
        remarks: uRemarks.trim() || null,
      });
    },
    onSuccess: (updated) => {
      toast.success(t('users.updated'));
      setEditingUser(null);
      setDetailUser((prev) => (prev?.id === updated.id ? updated : prev));
      setQrUser((prev) => (prev?.id === updated.id ? updated : prev));
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('users.updateFailed')),
  });

  const handleSaveUser = () => {
    const errs: Record<string, string> = {};
    if (!uEmail.trim() || !uEmail.includes('@')) {
      errs.email = t('users.singleEmailRequired');
    }
    if (uPassword.trim() && uPassword.trim().length < 8) {
      errs.password = t('users.passwordMinLen');
    }
    if (uUpGb.trim() !== initialTrafficRef.current.up && uUpGb.trim() !== '') {
      if (parseGbToBytesSafe(uUpGb) === null) errs.u = t('users.quotaInvalid');
    }
    if (uDownGb.trim() !== initialTrafficRef.current.down && uDownGb.trim() !== '') {
      if (parseGbToBytesSafe(uDownGb) === null) errs.d = t('users.quotaInvalid');
    }
    if (uTotalGb.trim() !== initialTrafficRef.current.total && uTotalGb.trim() !== '') {
      if (parseGbToBytesSafe(uTotalGb) === null) errs.transfer_enable = t('users.quotaInvalid');
    }
    if (Object.keys(errs).length > 0) {
      setEditErrors(errs);
      return;
    }
    setEditErrors({});
    updateUserMut.mutate();
  };

  const quickBanMut = useMutation({
    mutationFn: ({ id, banned }: { id: number; banned: boolean }) =>
      updateConsoleUser(id, { banned }),
    onSuccess: (_res, vars) => {
      toast.success(vars.banned ? t('users.bannedToast') : t('users.unbannedToast'));
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const rotateSecretMut = useMutation({
    mutationFn: rotateUserSecret,
    onSuccess: (res, userId) => {
      const mergeCreds = (prev: ConsoleUserDTO | null): ConsoleUserDTO | null => {
        if (!prev || prev.id !== userId) return prev;
        return {
          ...prev,
          uuid: res.uuid || prev.uuid,
          token: res.token || prev.token,
          subscribe_url: res.subscribe_url || prev.subscribe_url,
        };
      };
      const liveViewOpen =
        editingUser?.id === userId || qrUser?.id === userId || detailUser?.id === userId;
      setEditingUser(mergeCreds);
      setQrUser(mergeCreds);
      setDetailUser(mergeCreds);
      toast.success(liveViewOpen ? t('users.qrRotatedLive') : t('users.secretRotated'));
      setRotateTarget(null);
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const impersonateMut = useMutation({
    mutationFn: async (u: ConsoleUserDTO) => {
      const res = await impersonateUser(u.id);
      return { email: u.email, url: resolveHandoffUrl(res.url) };
    },
    onSuccess: (res) => setImpersonateData(res),
    onError: (e) => showErrorToast(e, t('users.impersonateFailed')),
  });

  const resetTrafficMut = useMutation({
    mutationFn: () => resetUserTraffic(resetUser!.id, resetReason.trim() || undefined),
    onSuccess: () => {
      toast.success(t('users.trafficReset'));
      setResetReason('');
      invalidateUsers();
      void queryClient.invalidateQueries({
        queryKey: ['console', 'user-reset-history', resetUser?.id],
      });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const deleteUserMut = useMutation({
    mutationFn: deleteConsoleUser,
    onSuccess: (_res, id) => {
      toast.success(t('users.deleted'));
      setDeleteTarget(null);
      setEditingUser((prev) => (prev?.id === id ? null : prev));
      setQrUser((prev) => (prev?.id === id ? null : prev));
      setDetailUser((prev) => (prev?.id === id ? null : prev));
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const assignOrderMut = useMutation({
    mutationFn: assignOrder,
    onSuccess: () => {
      toast.success(t('users.orderAssigned'));
      setAssignUser(null);
      setAssignError('');
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const createSingleUserMut = useMutation({
    mutationFn: createConsoleUser,
    onSuccess: (created) => {
      toast.success(t('users.singleCreated'));
      setGenOpen(false);
      setCreateErrors({});
      setGeneratedUsers([
        {
          id: created.id,
          email: created.email,
          password: created.initial_password || singlePassword.trim() || '••••••••',
          uuid: created.uuid,
          token: created.token,
          subscribe_url: created.subscribe_url,
          expired_at: created.expired_at,
        },
      ]);
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const genUsersMut = useMutation({
    mutationFn: generateConsoleUsers,
    onSuccess: (res) => {
      toast.success(
        res.users.length === 1
          ? t('users.singleCreated')
          : t('users.accountsGenerated', { count: res.users.length }),
      );
      setGenOpen(false);
      setCreateErrors({});
      setGeneratedUsers(res.users);
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const broadcastMut = useMutation({
    mutationFn: broadcastUsersMail,
    onSuccess: (res) => {
      toast.success(t('users.mailQueued', { count: res.queued }));
      setBroadcastOpen(false);
      setBroadcastSubject('');
      setBroadcastContent('');
      setBroadcastErrors({});
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const batchBanMut = useMutation({
    mutationFn: () =>
      batchBanUsers({
        ids: selectedKeys.length > 0 ? selectedKeys.map(Number) : undefined,
        filter: selectedKeys.length === 0 ? effectiveFilters : undefined,
        banned: true,
      }),
    onSuccess: (res) => {
      toast.success(t('users.batchBanned', { count: res.affected }));
      setBatchBanOpen(false);
      setSelectedKeys([]);
      invalidateUsers();
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const openEditDrawer = (u: ConsoleUserDTO) => {
    const upStr = ((u.u ?? 0) / BYTES_PER_GB).toFixed(2);
    const downStr = ((u.d ?? 0) / BYTES_PER_GB).toFixed(2);
    const totalStr = ((u.transfer_enable ?? 0) / BYTES_PER_GB).toFixed(2);
    initialTrafficRef.current = { up: upStr, down: downStr, total: totalStr };
    setEditingUser(u);
    setUEmail(u.email);
    setUPassword('');
    setUInviter(u.inviter_email ?? '');
    setUBalance(centsToMajorInput(u.balance));
    setUCommBal(centsToMajorInput(u.commission_balance));
    setUUpGb(upStr);
    setUDownGb(downStr);
    setUTotalGb(totalStr);
    setUExpiredAt(toLocalDateTimeInput(u.expired_at));
    setUPlanId(u.plan_id ? String(u.plan_id) : '');
    setUBanned(u.banned);
    setUCommType(String(u.commission_type ?? 0));
    setUCommRate(u.commission_rate != null ? String(u.commission_rate) : '');
    setUDiscount(u.discount != null ? String(u.discount) : '');
    setUSpeed(u.speed_limit != null ? String(u.speed_limit) : '');
    setUDevice(u.device_limit != null ? String(u.device_limit) : '');
    setUAdmin(u.is_admin);
    setUStaff(u.is_staff);
    setURemarks(u.remarks ?? '');
    setEditErrors({});
  };

  const openCreateModal = (mode: 'single' | 'batch' = 'single') => {
    setCreateTab(mode);
    setCreateErrors({});
    setSingleEmail('');
    setSinglePassword('');
    setSinglePlanId('');
    setSingleExpired('');
    setSingleRemarks('');
    setGenRemarks('');
    setGenOpen(true);
  };

  const handleCreateSubmit = (e?: FormEvent) => {
    e?.preventDefault();
    const errs: Record<string, string> = {};
    if (createTab === 'single') {
      const trimmedEmail = singleEmail.trim();
      const atIdx = trimmedEmail.indexOf('@');
      const local = atIdx > 0 ? trimmedEmail.slice(0, atIdx).trim() : '';
      const domain = atIdx > 0 ? trimmedEmail.slice(atIdx + 1).trim() : '';
      if (!local || !domain || !domain.includes('.')) {
        errs.singleEmail = t('users.singleEmailRequired');
      }
      if (singlePassword.trim() && singlePassword.trim().length < 8) {
        errs.singlePassword = t('users.passwordMinLen');
      }
      if (Object.keys(errs).length > 0) {
        setCreateErrors(errs);
        return;
      }
      setCreateErrors({});
      createSingleUserMut.mutate({
        email: trimmedEmail,
        password: singlePassword.trim() || undefined,
        plan_id: singlePlanId ? Number(singlePlanId) : null,
        expired_at: singleExpired ? fromLocalDateTimeInput(singleExpired) : null,
        remarks: singleRemarks.trim() || null,
      });
      return;
    }

    const domain = genDomain.trim().replace(/^@/, '');
    const countNum = Number(genCount);
    if (!domain || !domain.includes('.')) {
      errs.genDomain = t('users.batchDomainRequired');
    }
    if (!Number.isInteger(countNum) || countNum < 1 || countNum > 500) {
      errs.genCount = t('users.batchCountInvalid');
    }
    if (genPassword.trim() && genPassword.trim().length < 8) {
      errs.genPassword = t('users.passwordMinLen');
    }
    if (Object.keys(errs).length > 0) {
      setCreateErrors(errs);
      return;
    }
    setCreateErrors({});
    genUsersMut.mutate({
      email_prefix: genPrefix.trim() || undefined,
      email_domain: domain,
      password: genPassword.trim() || undefined,
      plan_id: genPlanId ? Number(genPlanId) : null,
      expired_at: genExpired ? fromLocalDateTimeInput(genExpired) : null,
      remarks: genRemarks.trim() || undefined,
      generate_count: countNum,
    });
  };

  const addTrafficQuotaGb = (deltaGb: number) => {
    const current = Number(uTotalGb);
    const next = (Number.isFinite(current) && current > 0 ? current : 0) + deltaGb;
    setUTotalGb(next.toFixed(2));
    setEditErrors((prev) => {
      if (!prev.transfer_enable) return prev;
      const copy = { ...prev };
      delete copy.transfer_enable;
      return copy;
    });
  };

  const totalQuotaHint = useMemo(() => {
    const num = Number(uTotalGb);
    if (uTotalGb.trim() === '' || !Number.isFinite(num) || num < 0) return undefined;
    const bytes = num * BYTES_PER_GB;
    if (bytes >= UNLIMITED_QUOTA_BYTES) {
      return t('users.quotaUnlimitedHint', { val: formatBytes(bytes, 1) });
    }
    return t('users.quotaApprox', { val: formatBytes(bytes, 1) });
  }, [uTotalGb, t]);

  const userColumns: DataTableColumn<ConsoleUserDTO>[] = [
    {
      key: 'id',
      header: t('common.id'),
      sortable: true,
      headerClassName: 'px-3',
      className: 'px-3 whitespace-nowrap',
      render: (u) => <span className="font-mono text-xs font-semibold tabular-nums">#{u.id}</span>,
    },
    {
      key: 'email',
      header: t('users.colAccount'),
      sortable: true,
      headerClassName: 'px-3',
      className: 'px-3',
      render: (u) => (
        <div className="space-y-0.5">
          <div className="flex items-center gap-1.5">
            <span
              className="max-w-[175px] truncate font-medium text-[var(--ink-primary)]"
              title={u.email}
            >
              {u.email}
            </span>
            {u.is_admin ? (
              <Badge variant="danger" size="sm">
                {t('users.roleAdmin')}
              </Badge>
            ) : u.is_staff ? (
              <Badge variant="warning" size="sm">
                {t('users.roleStaff')}
              </Badge>
            ) : null}
          </div>
          {u.remarks ? (
            <div
              className="max-w-[175px] truncate text-[11px] text-[var(--ink-muted)]"
              title={u.remarks}
            >
              {u.remarks}
            </div>
          ) : null}
        </div>
      ),
    },
    {
      key: 'status',
      header: t('users.colStatusOnline'),
      headerClassName: 'px-3',
      className: 'px-3 whitespace-nowrap',
      render: (u) => (
        <div className="space-y-1 text-xs">
          <Badge variant={u.banned ? 'danger' : 'success'} size="sm" dot>
            {u.banned ? t('users.banned') : t('common.active')}
          </Badge>
          <div className="text-[11px] tabular-nums text-[var(--ink-muted)]">
            {t('users.onlineCount', {
              count: u.device_limit ? `${u.online_count} / ${u.device_limit}` : u.online_count,
            })}
          </div>
        </div>
      ),
    },
    {
      key: 'plan_id',
      header: t('users.colPlan'),
      headerClassName: 'px-3',
      className: 'px-3',
      render: (u) => {
        const planText = u.plan_name || (u.plan_id ? `#${u.plan_id}` : t('common.none'));
        return (
          <div className="text-xs">
            <div className="max-w-[125px] truncate font-medium" title={planText}>
              {planText}
            </div>
            {u.group_name ? (
              <div
                className="max-w-[125px] truncate text-[11px] text-[var(--ink-muted)]"
                title={u.group_name}
              >
                {u.group_name}
              </div>
            ) : null}
          </div>
        );
      },
    },
    {
      key: 'traffic',
      header: t('users.colTraffic'),
      headerClassName: 'px-3',
      className: 'px-3',
      render: (u) => {
        const used = (u.u ?? 0) + (u.d ?? 0);
        const total = u.transfer_enable ?? 0;
        const isUnlimitedQuota = total >= UNLIMITED_QUOTA_BYTES;
        const pct = isUnlimitedQuota
          ? used > 0
            ? 4
            : 0
          : total > 0
            ? Math.min(100, Math.round((used / total) * 100))
            : 0;
        return (
          <div
            className="min-w-[120px] space-y-1"
            title={
              isUnlimitedQuota
                ? `${formatBytes(used, 1)} / ${formatBytes(total, 1)}`
                : undefined
            }
          >
            <div className="flex justify-between gap-1 font-mono text-[11px] tabular-nums">
              <span>{formatBytes(used, 1)}</span>
              <span className="text-[var(--ink-muted)]">
                / {isUnlimitedQuota ? t('users.quotaUnlimited') : formatBytes(total, 1)}
              </span>
            </div>
            <div className="h-1 w-full overflow-hidden rounded-full bg-[var(--surface-subtle)]">
              <div
                className={`h-full rounded-full ${
                  isUnlimitedQuota
                    ? 'bg-emerald-500'
                    : pct >= 95
                      ? 'bg-rose-500'
                      : pct >= 75
                        ? 'bg-amber-500'
                        : 'bg-emerald-500'
                }`}
                style={{ width: `${pct}%` }}
              />
            </div>
          </div>
        );
      },
    },
    {
      key: 'expired_at',
      header: t('users.colExpires'),
      sortable: true,
      headerClassName: 'px-3',
      className: 'px-3 whitespace-nowrap',
      render: (u) => {
        if (!u.expired_at) {
          return (
            <Badge variant="neutral" size="sm">
              {t('common.permanent')}
            </Badge>
          );
        }
        const left = daysUntil(u.expired_at);
        return (
          <div className="text-xs whitespace-nowrap tabular-nums">
            <div>{formatDateTime(u.expired_at, dateLocale)}</div>
            <div className={left !== null && left < 0 ? 'text-rose-500' : 'text-[var(--ink-muted)]'}>
              {left !== null
                ? left < 0
                  ? t('users.expiredAgo', { days: Math.abs(left) })
                  : t('users.daysLeft', { days: left })
                : ''}
            </div>
          </div>
        );
      },
    },
    {
      key: 'balance',
      header: t('users.colWallet'),
      sortable: true,
      headerClassName: 'px-3',
      className: 'px-3 whitespace-nowrap',
      render: (u) => (
        <div className="font-mono text-xs tabular-nums">
          <div>{formatCents(u.balance, currency)}</div>
          <div className="text-[11px] text-[var(--ink-muted)]">
            {formatCents(u.commission_balance, currency)}
          </div>
        </div>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      headerClassName: 'px-2.5',
      className: 'px-2.5 whitespace-nowrap',
      render: (u) => (
        <div className="flex flex-nowrap items-center justify-end gap-0.5 whitespace-nowrap">
          <Button
            size="icon"
            variant="ghost"
            title={t('users.actQr')}
            aria-label={t('users.actQr')}
            onClick={() => setQrUser(u)}
            className="h-7 w-7 shrink-0 text-[var(--accent-primary)] hover:bg-[var(--accent-soft)]"
          >
            <QrCode className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('users.actEdit')}
            aria-label={t('users.actEdit')}
            onClick={() => openEditDrawer(u)}
            className="h-7 w-7 shrink-0"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('users.actDetails')}
            aria-label={t('users.actDetails')}
            onClick={() => setDetailUser(u)}
            className="h-7 w-7 shrink-0"
          >
            <Eye className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('users.actImpersonate')}
            aria-label={t('users.actImpersonate')}
            loading={impersonateMut.isPending && impersonateMut.variables?.id === u.id}
            onClick={() => impersonateMut.mutate(u)}
            className="h-7 w-7 shrink-0"
          >
            <LogIn className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={u.banned ? t('users.actUnban') : t('users.actBan')}
            aria-label={u.banned ? t('users.actUnban') : t('users.actBan')}
            onClick={() => quickBanMut.mutate({ id: u.id, banned: !u.banned })}
            className={`h-7 w-7 shrink-0 ${u.banned ? 'text-emerald-600' : 'text-amber-600'}`}
          >
            <Ban className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            data-row-action-trigger="true"
            title={t('users.actMore')}
            aria-label={t('users.actMore')}
            aria-haspopup="menu"
            aria-expanded={actionMenu?.user.id === u.id}
            onClick={(e) => toggleRowActionMenu(u, e.currentTarget)}
            className="h-7 w-7 shrink-0"
          >
            <MoreHorizontal className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const resetLogColumns: DataTableColumn<TrafficResetLogDTO>[] = [
    {
      key: 'id',
      header: t('users.colLogId'),
      render: (r) => <span className="font-mono text-xs tabular-nums">#{r.id}</span>,
    },
    {
      key: 'user',
      header: t('users.colUser'),
      render: (r) => <span className="text-xs font-medium">{r.user_email || `#${r.user_id}`}</span>,
    },
    {
      key: 'trigger_source',
      header: t('users.colSource'),
      render: (r) => (
        <Badge
          variant={
            r.trigger_source === 'manual'
              ? 'warning'
              : r.trigger_source === 'cron'
                ? 'info'
                : 'primary'
          }
          size="sm"
        >
          {resetSourceLabel(r.trigger_source)}
        </Badge>
      ),
    },
    {
      key: 'reset_type',
      header: t('users.colResetType'),
      render: (r) => (
        <Badge variant="neutral" size="sm">
          {resetTypeLabel(r.reset_type)}
        </Badge>
      ),
    },
    {
      key: 'cleared',
      header: t('users.colCleared'),
      render: (r) => (
        <div
          className="font-mono text-xs tabular-nums"
          title={t('users.clearedTooltip', {
            up: formatBytes(r.old_upload),
            down: formatBytes(r.old_download),
          })}
        >
          {formatBytes(r.old_total)}
        </div>
      ),
    },
    {
      key: 'reset_time',
      header: t('users.colResetTime'),
      render: (r) => (
        <span className="text-xs whitespace-nowrap tabular-nums">
          {formatDateTime(r.reset_time, dateLocale)}
        </span>
      ),
    },
    {
      key: 'created_at',
      header: t('users.colLogged'),
      render: (r) => (
        <span className="text-xs text-[var(--ink-muted)]">
          {formatRelativeTime(r.created_at, dateLocale)}
        </span>
      ),
    },
  ];

  const trafficLogCols: DataTableColumn<UserTrafficStatDTO>[] = [
    {
      key: 'record_at',
      header: t('users.colDate'),
      render: (r) => (
        <span className="text-xs tabular-nums">{formatDateTime(r.record_at, dateLocale)}</span>
      ),
    },
    {
      key: 'u',
      header: t('users.colUpload'),
      render: (r) => <span className="font-mono text-xs tabular-nums">{formatBytes(r.u)}</span>,
    },
    {
      key: 'd',
      header: t('users.colDownload'),
      render: (r) => <span className="font-mono text-xs tabular-nums">{formatBytes(r.d)}</span>,
    },
    {
      key: 'rate',
      header: t('users.colRate'),
      render: (r) => (
        <Badge variant="neutral" size="sm">
          {r.server_rate}x
        </Badge>
      ),
    },
    {
      key: 'total',
      header: t('users.colDeducted'),
      render: (r) => (
        <span className="font-mono text-xs font-semibold tabular-nums">{formatBytes(r.total)}</span>
      ),
    },
  ];

  const exportResetLogsClientCsv = () => {
    const items = resetLogsQuery.data?.items ?? [];
    const header =
      'id,user_id,user_email,trigger_source,reset_type,old_upload,old_download,old_total,reset_time';
    const rows = items.map(
      (r) =>
        `${r.id},${r.user_id},"${(r.user_email ?? '').replace(/"/g, '""')}",${r.trigger_source},${r.reset_type},${r.old_upload},${r.old_download},${r.old_total},${r.reset_time}`,
    );
    downloadTextFile(
      'traffic-reset-logs.csv',
      [header, ...rows].join('\n'),
      'text/csv;charset=utf-8',
    );
  };

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('users.title')}
        description={t('users.desc')}
        actions={
          tab === 'users' ? (
            <>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setFilterDrawerOpen(true)}
                leftIcon={<Filter className="h-3.5 w-3.5" />}
              >
                {t('users.filtersBtn')} {filters.length > 0 ? `(${filters.length})` : ''}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setResetStatsOpen(true)}
                leftIcon={<BarChart2 className="h-3.5 w-3.5" />}
              >
                {t('users.resetStatsBtn')}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setBroadcastErrors({});
                  setBroadcastOpen(true);
                }}
                leftIcon={<Mail className="h-3.5 w-3.5" />}
              >
                {t('users.sendMailBtn')}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() =>
                  exportUsersCsv(effectiveFilters).catch((e) =>
                    showErrorToast(e, t('users.csvExportFailed')),
                  )
                }
                leftIcon={<Download className="h-3.5 w-3.5" />}
              >
                {t('common.exportCsv')}
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setBatchBanOpen(true)}
                leftIcon={<Ban className="h-3.5 w-3.5" />}
              >
                {t('users.batchBanBtn')}
              </Button>
              <Button
                size="sm"
                onClick={() => openCreateModal('single')}
                leftIcon={<UserPlus className="h-3.5 w-3.5" />}
              >
                {t('users.addUserBtn')}
              </Button>
            </>
          ) : (
            <Button
              size="sm"
              variant="outline"
              onClick={exportResetLogsClientCsv}
              leftIcon={<Download className="h-3.5 w-3.5" />}
            >
              {t('users.exportPageCsv')}
            </Button>
          )
        }
      />

      <Tabs
        value={tab}
        onChange={setTab}
        variant="underline"
        items={[
          { key: 'users', label: t('users.tabUsers'), icon: <UsersIcon className="h-4 w-4" /> },
          { key: 'resets', label: t('users.tabResets'), icon: <History className="h-4 w-4" /> },
        ]}
      />

      {tab === 'users' ? (
        <div className="space-y-3">
          {/* Debounced Quick Search (300ms) + Inline Clear + Quick Status Chips */}
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="relative min-w-[240px] flex-1 max-w-md">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--ink-muted)]" />
              <input
                type="text"
                value={searchInput}
                onChange={(e) => setSearchInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    setDebouncedSearch(searchInput);
                    setPage(1);
                  }
                }}
                placeholder={t('users.search')}
                className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] pl-9 pr-8 text-sm text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]/80 transition-colors focus:border-[var(--ink-primary)]/45 focus:outline-none focus:ring-2 focus:ring-[var(--accent-primary)]/15"
              />
              {searchInput ? (
                <button
                  type="button"
                  onClick={() => {
                    setSearchInput('');
                    setDebouncedSearch('');
                    setPage(1);
                  }}
                  aria-label={t('common.clearSearch')}
                  className="absolute right-2 top-1/2 flex h-5 w-5 -translate-y-1/2 items-center justify-center rounded-md text-[var(--ink-muted)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              ) : null}
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              {(
                [
                  { key: 'all', label: t('users.quickAll') },
                  { key: 'active', label: t('users.quickActive') },
                  { key: 'banned', label: t('users.quickBanned') },
                  { key: 'admins', label: t('users.quickAdmins') },
                ] as const
              ).map((chip) => {
                const active = quickStatus === chip.key;
                return (
                  <button
                    key={chip.key}
                    type="button"
                    onClick={() => {
                      setQuickStatus(chip.key);
                      setPage(1);
                    }}
                    className={cn(
                      'rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors cursor-pointer',
                      active
                        ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                        : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]',
                    )}
                  >
                    {chip.label}
                  </button>
                );
              })}
            </div>
          </div>

          {filters.length > 0 ? (
            <div className="flex flex-wrap items-center gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 px-3 py-2 text-xs">
              <span className="font-medium text-[var(--ink-secondary)]">
                {t('users.activeFilters')}
              </span>
              {filters.map((f, idx) => (
                <Badge key={idx} variant="primary" size="sm" className="gap-1">
                  {idx > 0
                    ? `${(f.logic ?? 'and') === 'or' ? t('common.or') : t('common.and')} `
                    : ''}
                  {fieldLabelMap.get(f.field) ?? f.field} {opLabelMap.get(f.op) ?? f.op}{' '}
                  {f.value !== undefined && f.value !== null ? String(f.value) : ''}
                  <button
                    type="button"
                    onClick={() => {
                      setFilters((prev) => prev.filter((_, i) => i !== idx));
                      setPage(1);
                    }}
                    className="ml-0.5 cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </Badge>
              ))}
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setFilters([]);
                  setPage(1);
                }}
                className="h-6 px-2"
              >
                {t('common.clearAll')}
              </Button>
            </div>
          ) : null}

          <DataTable
            data={usersQuery.data?.items ?? []}
            columns={userColumns}
            rowKey={(u) => u.id}
            loading={usersQuery.isLoading}
            selectable
            selectedKeys={selectedKeys}
            onSelectedKeysChange={setSelectedKeys}
            emptyTitle={t('users.emptyUsers')}
            emptyDescription={t('users.emptyUsersDesc')}
            emptyAction={
              <Button
                size="sm"
                onClick={() => openCreateModal('single')}
                leftIcon={<UserPlus className="h-3.5 w-3.5" />}
              >
                {t('users.addUserBtn')}
              </Button>
            }
            sortKey={sortKey}
            sortDir={sortDir}
            onSortChange={(k, d) => {
              setSortKey(k);
              setSortDir(d);
              setPage(1);
            }}
            pagination={
              usersQuery.data
                ? {
                    page,
                    perPage: usersQuery.data.meta.per_page,
                    total: usersQuery.data.meta.total,
                    totalPages: usersQuery.data.meta.total_pages,
                    pageSize,
                    pageSizeOptions: DEFAULT_PAGE_SIZE_OPTIONS,
                    onPageChange: setPage,
                    onPageSizeChange: (next) => {
                      setPageSize(next);
                      setPage(1);
                    },
                  }
                : undefined
            }
          />
        </div>
      ) : (
        <DataTable
          data={resetLogsQuery.data?.items ?? []}
          columns={resetLogColumns}
          rowKey={(r) => r.id}
          loading={resetLogsQuery.isLoading}
          searchable
          searchValue={resetLogsQueryText}
          onSearchChange={(q) => {
            setResetLogsQueryText(q);
            setResetLogsPage(1);
          }}
          searchPlaceholder={t('users.searchResetLogs')}
          emptyTitle={t('users.emptyResetLogs')}
          pagination={
            resetLogsQuery.data
              ? {
                  page: resetLogsPage,
                  perPage: resetLogsQuery.data.meta.per_page,
                  total: resetLogsQuery.data.meta.total,
                  totalPages: resetLogsQuery.data.meta.total_pages,
                  pageSize: resetLogsPageSize,
                  pageSizeOptions: DEFAULT_PAGE_SIZE_OPTIONS,
                  onPageChange: setResetLogsPage,
                  onPageSizeChange: (next) => {
                    setResetLogsPageSize(next);
                    setResetLogsPage(1);
                  },
                }
              : undefined
          }
          toolbar={
            <>
              <Select
                value={resetLogsType}
                onChange={(e) => {
                  setResetLogsType(e.target.value);
                  setResetLogsPage(1);
                }}
                options={[
                  { value: '', label: t('users.resetTypeAll') },
                  { value: 'monthly', label: t('users.resetTypeMonthly') },
                  { value: 'first_day_month', label: t('users.resetTypeFirstMonth') },
                  { value: 'yearly', label: t('users.resetTypeYearly') },
                  { value: 'first_day_year', label: t('users.resetTypeFirstYear') },
                  { value: 'manual', label: t('users.resetTypeManual') },
                  { value: 'purchase', label: t('users.resetTypePurchase') },
                ]}
                className="h-9 text-xs"
              />
              <Select
                value={resetLogsSource}
                onChange={(e) => {
                  setResetLogsSource(e.target.value);
                  setResetLogsPage(1);
                }}
                options={[
                  { value: '', label: t('users.sourceAll') },
                  { value: 'auto', label: t('users.sourceAuto') },
                  { value: 'manual', label: t('users.sourceManual') },
                  { value: 'api', label: t('users.sourceApi') },
                  { value: 'cron', label: t('users.sourceCron') },
                  { value: 'user_access', label: t('users.sourceUserAccess') },
                  { value: 'order', label: t('users.sourceOrder') },
                  { value: 'gift_card', label: t('users.sourceGiftCard') },
                ]}
                className="h-9 text-xs"
              />
              <Input
                type="date"
                value={resetLogsStart}
                onChange={(e) => {
                  setResetLogsStart(e.target.value);
                  setResetLogsPage(1);
                }}
                className="h-9 text-xs"
              />
              <Input
                type="date"
                value={resetLogsEnd}
                onChange={(e) => {
                  setResetLogsEnd(e.target.value);
                  setResetLogsPage(1);
                }}
                className="h-9 text-xs"
              />
            </>
          }
        />
      )}

      {/* User Subscription QR Modal (Row Quick Action) */}
      <Modal
        open={Boolean(qrUser)}
        onClose={() => setQrUser(null)}
        title={qrUser ? t('users.qrModalTitle', { email: qrUser.email }) : t('users.actQr')}
        description={t('users.qrModalDesc')}
        size="md"
      >
        {qrUser ? (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 px-3.5 py-2.5 text-xs">
              <div className="flex items-center gap-2">
                <span className="font-mono font-semibold text-[var(--ink-muted)]">#{qrUser.id}</span>
                <span className="font-medium text-[var(--ink-primary)]">
                  {qrUser.plan_name || t('common.none')}
                </span>
                <Badge variant={qrUser.banned ? 'danger' : 'success'} size="sm" dot>
                  {qrUser.banned ? t('users.banned') : t('common.active')}
                </Badge>
              </div>
              <span className="font-mono tabular-nums text-[var(--ink-muted)]">
                {formatBytes((qrUser.u ?? 0) + (qrUser.d ?? 0), 1)} /{' '}
                {(qrUser.transfer_enable ?? 0) >= UNLIMITED_QUOTA_BYTES
                  ? t('users.quotaUnlimited')
                  : formatBytes(qrUser.transfer_enable, 1)}
              </span>
            </div>

            <UserSubscriptionQrPanel
              user={qrUser}
              variant="modal"
              onRotateRequest={() => setRotateTarget(qrUser)}
              rotating={rotateSecretMut.isPending && rotateTarget?.id === qrUser.id}
            />
          </div>
        ) : null}
      </Modal>

      {/* 16-Field Multi-Condition Filter Builder Drawer */}
      <Drawer
        open={filterDrawerOpen}
        onClose={() => setFilterDrawerOpen(false)}
        title={t('users.filterDrawerTitle')}
        description={t('users.filterDrawerDesc')}
        size="lg"
        footer={
          <>
            <Button variant="outline" onClick={() => setFilters([])}>
              {t('common.resetAll')}
            </Button>
            <Button
              onClick={() => {
                setPage(1);
                setFilterDrawerOpen(false);
              }}
            >
              {t('users.applyFilters')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          {filters.map((rule, idx) => (
            <div
              key={idx}
              className="grid grid-cols-12 items-end gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-3"
            >
              {idx > 0 ? (
                <Select
                  label={t('users.logic')}
                  value={rule.logic ?? 'and'}
                  onChange={(e) =>
                    setFilters((prev) =>
                      prev.map((r, i) =>
                        i === idx ? { ...r, logic: e.target.value as 'and' | 'or' } : r,
                      ),
                    )
                  }
                  options={[
                    { value: 'and', label: t('common.and') },
                    { value: 'or', label: t('common.or') },
                  ]}
                  containerClassName="col-span-3"
                />
              ) : null}
              <Select
                label={t('users.fieldLabel')}
                value={rule.field}
                onChange={(e) =>
                  setFilters((prev) =>
                    prev.map((r, i) => (i === idx ? { ...r, field: e.target.value } : r)),
                  )
                }
                options={filterFieldOptions}
                containerClassName={idx > 0 ? 'col-span-4' : 'col-span-5'}
              />
              <Select
                label={t('users.operatorLabel')}
                value={rule.op}
                onChange={(e) =>
                  setFilters((prev) =>
                    prev.map((r, i) =>
                      i === idx ? { ...r, op: e.target.value as FilterOperator } : r,
                    ),
                  )
                }
                options={filterOpOptions}
                containerClassName="col-span-4"
              />
              {rule.op !== 'null' && rule.op !== 'notnull' ? (
                <Input
                  label={t('users.valueLabel')}
                  value={String(rule.value ?? '')}
                  onChange={(e) =>
                    setFilters((prev) =>
                      prev.map((r, i) => (i === idx ? { ...r, value: e.target.value } : r)),
                    )
                  }
                  containerClassName="col-span-10"
                />
              ) : (
                <div className="col-span-10" />
              )}
              <div className="col-span-2 flex justify-end pb-1">
                <Button
                  size="icon"
                  variant="ghost"
                  onClick={() => setFilters((prev) => prev.filter((_, i) => i !== idx))}
                >
                  <Trash2 className="h-4 w-4 text-rose-500" />
                </Button>
              </div>
            </div>
          ))}
          <Button
            variant="outline"
            onClick={() =>
              setFilters((prev) => [
                ...prev,
                { field: 'email', op: 'contains', value: '', logic: 'and' },
              ])
            }
            leftIcon={<Plus className="h-3.5 w-3.5" />}
          >
            {t('users.addCondition')}
          </Button>
        </div>
      </Drawer>

      {/* Edit User Drawer */}
      <Drawer
        open={Boolean(editingUser)}
        onClose={() => setEditingUser(null)}
        title={
          editingUser
            ? t('users.editDrawerTitle', { id: editingUser.id, email: editingUser.email })
            : t('users.actEdit')
        }
        size="xl"
        footer={
          <>
            <Button variant="outline" onClick={() => setEditingUser(null)}>
              {t('common.cancel')}
            </Button>
            <Button loading={updateUserMut.isPending} onClick={handleSaveUser}>
              {t('users.saveChanges')}
            </Button>
          </>
        }
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            handleSaveUser();
          }}
          className="space-y-6"
        >
          {/* Dedicated User Subscription & QR Code Section */}
          {editingUser ? (
            <div className="space-y-3 rounded-2xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
              <div className="flex items-start justify-between gap-2">
                <div>
                  <div className="flex items-center gap-1.5 text-sm font-semibold text-[var(--ink-primary)]">
                    <QrCode className="h-4 w-4 text-[var(--accent-primary)]" />
                    {t('users.qrSectionTitle')}
                  </div>
                  <p className="mt-0.5 text-xs text-[var(--ink-muted)]">
                    {t('users.qrSectionDesc')}
                  </p>
                </div>
              </div>
              <UserSubscriptionQrPanel
                user={editingUser}
                variant="drawer"
                onRotateRequest={() => setRotateTarget(editingUser)}
                rotating={rotateSecretMut.isPending && rotateTarget?.id === editingUser.id}
              />
            </div>
          ) : null}

          <div className="space-y-3">
            <div className="text-xs font-semibold tracking-wide text-[var(--ink-muted)] uppercase">
              {t('users.sectionAccount')}
            </div>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Input
                label={t('users.email')}
                value={uEmail}
                error={editErrors.email}
                onChange={(e) => {
                  setUEmail(e.target.value);
                  setEditErrors((prev) => ({ ...prev, email: '' }));
                }}
              />
              <Input
                label={t('users.newPassword')}
                type="password"
                value={uPassword}
                error={editErrors.password}
                onChange={(e) => {
                  setUPassword(e.target.value);
                  setEditErrors((prev) => ({ ...prev, password: '' }));
                }}
              />
              <Input
                label={t('users.inviterEmail')}
                value={uInviter}
                onChange={(e) => setUInviter(e.target.value)}
                placeholder={t('users.inviterPlaceholder')}
              />
              <Select
                label={t('users.subscriptionPlan')}
                value={uPlanId}
                onChange={(e) => setUPlanId(e.target.value)}
                options={[
                  { value: '', label: t('common.none') },
                  ...(plansQuery.data ?? []).map((p) => ({ value: String(p.id), label: p.name })),
                ]}
              />
            </div>
          </div>

          <div className="space-y-3 border-t border-[var(--border-default)] pt-5">
            <div className="text-xs font-semibold tracking-wide text-[var(--ink-muted)] uppercase">
              {t('users.sectionQuota')}
            </div>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Input
                label={t('users.walletBalance', { currency })}
                type="number"
                step="0.01"
                value={uBalance}
                onChange={(e) => setUBalance(e.target.value)}
              />
              <Input
                label={t('users.commBalance', { currency })}
                type="number"
                step="0.01"
                value={uCommBal}
                onChange={(e) => setUCommBal(e.target.value)}
              />
              <Input
                label={t('users.uploadedGb')}
                type="number"
                step="0.01"
                min={0}
                value={uUpGb}
                error={editErrors.u}
                onChange={(e) => {
                  setUUpGb(e.target.value);
                  setEditErrors((prev) => ({ ...prev, u: '' }));
                }}
              />
              <Input
                label={t('users.downloadedGb')}
                type="number"
                step="0.01"
                min={0}
                value={uDownGb}
                error={editErrors.d}
                onChange={(e) => {
                  setUDownGb(e.target.value);
                  setEditErrors((prev) => ({ ...prev, d: '' }));
                }}
              />
              <div className="space-y-1.5">
                <Input
                  label={t('users.totalQuotaGb')}
                  type="number"
                  step="0.01"
                  min={0}
                  value={uTotalGb}
                  hint={totalQuotaHint}
                  error={editErrors.transfer_enable}
                  onChange={(e) => {
                    setUTotalGb(e.target.value);
                    setEditErrors((prev) => ({ ...prev, transfer_enable: '' }));
                  }}
                />
                <div className="flex flex-wrap gap-1">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => addTrafficQuotaGb(50)}
                    className="h-6 px-2 text-[11px]"
                  >
                    +50 GB
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => addTrafficQuotaGb(100)}
                    className="h-6 px-2 text-[11px]"
                  >
                    +100 GB
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => addTrafficQuotaGb(500)}
                    className="h-6 px-2 text-[11px]"
                  >
                    +500 GB
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => setUTotalGb('1024.00')}
                    className="h-6 px-2 text-[11px]"
                  >
                    1 TB
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => {
                      setUUpGb('0.00');
                      setUDownGb('0.00');
                    }}
                    className="h-6 px-2 text-[11px] text-amber-600 dark:text-amber-400"
                  >
                    {t('users.trafficResetUsed')}
                  </Button>
                </div>
              </div>
              <div className="space-y-1.5">
                <Input
                  label={t('users.expiryDate')}
                  type="datetime-local"
                  value={uExpiredAt}
                  hint={t('users.expiryPresetHint')}
                  onChange={(e) => setUExpiredAt(e.target.value)}
                />
                <div className="flex flex-wrap gap-1">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => setUExpiredAt((prev) => extendLocalDateTime(prev, 30))}
                    className="h-6 px-2 text-[11px]"
                  >
                    {t('users.preset30d')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => setUExpiredAt((prev) => extendLocalDateTime(prev, 90))}
                    className="h-6 px-2 text-[11px]"
                  >
                    {t('users.preset90d')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => setUExpiredAt((prev) => extendLocalDateTime(prev, 365))}
                    className="h-6 px-2 text-[11px]"
                  >
                    {t('users.preset1y')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => setUExpiredAt('')}
                    className="h-6 px-2 text-[11px]"
                  >
                    {t('common.permanent')}
                  </Button>
                </div>
              </div>
            </div>
          </div>

          <div className="space-y-3 border-t border-[var(--border-default)] pt-5">
            <div className="text-xs font-semibold tracking-wide text-[var(--ink-muted)] uppercase">
              {t('users.sectionPermissions')}
            </div>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Select
                label={t('users.commMode')}
                value={uCommType}
                onChange={(e) => setUCommType(e.target.value)}
                options={[
                  { value: '0', label: t('users.commDefault') },
                  { value: '1', label: t('users.commRecurring') },
                  { value: '2', label: t('users.commFirstOnly') },
                ]}
              />
              <Input
                label={t('users.customCommRate')}
                type="number"
                value={uCommRate}
                onChange={(e) => setUCommRate(e.target.value)}
              />
              <Input
                label={t('users.vipDiscount')}
                type="number"
                value={uDiscount}
                onChange={(e) => setUDiscount(e.target.value)}
              />
              <Input
                label={t('users.speedLimit')}
                type="number"
                value={uSpeed}
                onChange={(e) => setUSpeed(e.target.value)}
              />
              <Input
                label={t('users.deviceLimit')}
                type="number"
                value={uDevice}
                onChange={(e) => setUDevice(e.target.value)}
              />
            </div>
          </div>

          <Textarea
            label={t('users.remarks')}
            rows={3}
            value={uRemarks}
            onChange={(e) => setURemarks(e.target.value)}
          />

          <div className="grid grid-cols-1 gap-3 border-t border-[var(--border-default)] pt-4 sm:grid-cols-3">
            <Switch checked={uBanned} onChange={setUBanned} label={t('users.accountBanned')} />
            <Switch checked={uAdmin} onChange={setUAdmin} label={t('users.administrator')} />
            <Switch checked={uStaff} onChange={setUStaff} label={t('users.supportStaff')} />
          </div>
          <button type="submit" className="hidden" aria-hidden="true" />
        </form>
      </Drawer>

      {/* View User Details Modal (with compact Subscription QR card) */}
      <Modal
        open={Boolean(detailUser)}
        onClose={() => setDetailUser(null)}
        title={
          detailUser
            ? t('users.profileTitle', { id: detailUser.id })
            : t('users.profileFallback')
        }
        size="lg"
      >
        {detailUser ? (
          <div className="space-y-4 text-xs">
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.email')}</div>
                <div className="mt-0.5 truncate font-semibold" title={detailUser.email}>
                  {detailUser.email}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.planGroup')}</div>
                <div className="mt-0.5 font-semibold">
                  {detailUser.plan_name || t('common.none')} ({detailUser.group_name || '—'})
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.balanceComm')}</div>
                <div className="mt-0.5 font-mono font-semibold tabular-nums">
                  {formatCents(detailUser.balance, currency)} /{' '}
                  {formatCents(detailUser.commission_balance, currency)}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.upDown')}</div>
                <div className="mt-0.5 font-mono tabular-nums">
                  {formatBytes(detailUser.u)} / {formatBytes(detailUser.d)}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.quotaNextReset')}</div>
                <div
                  className="mt-0.5 tabular-nums"
                  title={formatBytes(detailUser.transfer_enable)}
                >
                  {(detailUser.transfer_enable ?? 0) >= UNLIMITED_QUOTA_BYTES
                    ? t('users.quotaUnlimited')
                    : formatBytes(detailUser.transfer_enable)}{' '}
                  · {formatDateTime(detailUser.next_reset_at, dateLocale)}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--border-default)] p-3">
                <div className="text-[var(--ink-muted)]">{t('users.regLastLogin')}</div>
                <div className="mt-0.5 tabular-nums">
                  {formatDateTime(detailUser.created_at, dateLocale)} /{' '}
                  {formatRelativeTime(detailUser.last_login_at, dateLocale)}
                </div>
              </div>
            </div>

            {/* UUID Quick Copy */}
            <div className="flex items-center justify-between gap-2 rounded-xl border border-[var(--border-default)] px-3.5 py-2.5">
              <span className="font-semibold">UUID</span>
              <button
                type="button"
                onClick={async () => {
                  if (await copyToClipboard(detailUser.uuid)) toast.success(t('users.uuidCopied'));
                }}
                className="inline-flex items-center gap-1 font-mono text-[var(--accent-primary)] hover:underline cursor-pointer"
              >
                {detailUser.uuid} <Copy className="h-3 w-3" />
              </button>
            </div>

            {/* Compact Subscription QR Card */}
            <div className="space-y-3 rounded-2xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
              <div className="flex items-center gap-1.5 text-sm font-semibold text-[var(--ink-primary)]">
                <QrCode className="h-4 w-4 text-[var(--accent-primary)]" />
                {t('users.qrSectionTitle')}
              </div>
              <UserSubscriptionQrPanel
                user={detailUser}
                variant="compact"
                onRotateRequest={() => setRotateTarget(detailUser)}
                rotating={rotateSecretMut.isPending && rotateTarget?.id === detailUser.id}
              />
            </div>
          </div>
        ) : null}
      </Modal>

      {/* Traffic Logs Modal */}
      <Modal
        open={Boolean(trafficUser)}
        onClose={() => setTrafficUser(null)}
        title={
          trafficUser
            ? t('users.trafficLogsTitle', { email: trafficUser.email })
            : t('users.trafficLogsFallback')
        }
        size="lg"
      >
        <DataTable
          data={trafficLogsQuery.data?.items ?? []}
          columns={trafficLogCols}
          rowKey={(r, i) => `${r.record_at}-${i}`}
          loading={trafficLogsQuery.isLoading}
          emptyTitle={t('users.trafficLogsEmpty')}
          pagination={
            trafficLogsQuery.data
              ? {
                  page: trafficPage,
                  perPage: trafficLogsQuery.data.meta.per_page,
                  total: trafficLogsQuery.data.meta.total,
                  onPageChange: setTrafficPage,
                }
              : undefined
          }
        />
      </Modal>

      {/* Traffic Reset 2-Tab Modal */}
      <Modal
        open={Boolean(resetUser)}
        onClose={() => setResetUser(null)}
        title={
          resetUser
            ? t('users.resetModalTitle', { email: resetUser.email })
            : t('users.resetModalFallback')
        }
        size="md"
      >
        <div className="space-y-4">
          <Tabs
            value={resetModalTab}
            onChange={setResetModalTab}
            items={[
              { key: 'action', label: t('users.manualResetTab') },
              { key: 'history', label: t('users.resetHistoryTab') },
            ]}
          />
          {resetModalTab === 'action' ? (
            <div className="space-y-4">
              <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 p-3 text-xs tabular-nums">
                {t('users.currentUsed')}{' '}
                <strong>{formatBytes((resetUser?.u ?? 0) + (resetUser?.d ?? 0))}</strong> /{' '}
                {(resetUser?.transfer_enable ?? 0) >= UNLIMITED_QUOTA_BYTES
                  ? t('users.quotaUnlimited')
                  : formatBytes(resetUser?.transfer_enable)}
              </div>
              <Textarea
                label={t('users.auditReason')}
                rows={3}
                value={resetReason}
                onChange={(e) => setResetReason(e.target.value)}
                placeholder={t('users.auditReasonPlaceholder')}
              />
              <div className="flex justify-end">
                <Button
                  loading={resetTrafficMut.isPending}
                  onClick={() => resetTrafficMut.mutate()}
                  leftIcon={<RotateCcw className="h-3.5 w-3.5" />}
                >
                  {t('users.resetNowBtn')}
                </Button>
              </div>
            </div>
          ) : userResetHistoryQuery.isLoading ? (
            <Spinner />
          ) : (
            <div className="max-h-72 space-y-2 overflow-y-auto">
              {(userResetHistoryQuery.data ?? []).length === 0 ? (
                <div className="py-6 text-center text-xs text-[var(--ink-muted)]">
                  {t('users.noResetHistory')}
                </div>
              ) : (
                (userResetHistoryQuery.data ?? []).map((h) => (
                  <div
                    key={h.id}
                    className="flex items-center justify-between rounded-xl border border-[var(--border-default)] p-2.5 text-xs"
                  >
                    <div>
                      <Badge variant="neutral" size="sm">
                        {resetSourceLabel(h.trigger_source)} · {resetTypeLabel(h.reset_type)}
                      </Badge>
                      <div className="mt-1 tabular-nums text-[var(--ink-muted)]">
                        {formatDateTime(h.reset_time, dateLocale)}
                      </div>
                    </div>
                    <div className="font-mono font-semibold tabular-nums">
                      {formatBytes(h.old_total)}
                    </div>
                  </div>
                ))
              )}
            </div>
          )}
        </div>
      </Modal>

      {/* Impersonate Handoff Modal */}
      <Modal
        open={Boolean(impersonateData)}
        onClose={() => setImpersonateData(null)}
        title={t('users.quickLoginTitle', { email: impersonateData?.email ?? '' })}
        description={t('users.quickLoginDesc')}
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setImpersonateData(null)}>
              {t('common.close')}
            </Button>
            <Button
              variant="outline"
              onClick={async () => {
                if (impersonateData && (await copyToClipboard(impersonateData.url))) {
                  toast.success(t('users.handoffCopied'));
                }
              }}
              leftIcon={<Copy className="h-3.5 w-3.5" />}
            >
              {t('users.copyUrl')}
            </Button>
            <Button
              onClick={() =>
                impersonateData && window.open(impersonateData.url, '_blank', 'noopener')
              }
              leftIcon={<ExternalLink className="h-3.5 w-3.5" />}
            >
              {t('users.openSession')}
            </Button>
          </>
        }
      >
        <div className="break-all rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)] p-3 font-mono text-xs">
          {impersonateData?.url}
        </div>
      </Modal>

      {/* Assign Order Modal */}
      <Modal
        open={Boolean(assignUser)}
        onClose={() => {
          setAssignUser(null);
          setAssignError('');
        }}
        title={t('users.assignTitle', { email: assignUser?.email ?? '' })}
        size="sm"
        footer={
          <>
            <Button variant="outline" onClick={() => setAssignUser(null)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={assignOrderMut.isPending}
              onClick={() => {
                const cents = majorInputToCents(assignAmount);
                if (!assignUser || !assignPlanId || cents === null) {
                  setAssignError(t('users.assignRequired'));
                  return;
                }
                setAssignError('');
                assignOrderMut.mutate({
                  email: assignUser.email,
                  plan_id: Number(assignPlanId),
                  period: assignPeriod,
                  total_amount: cents,
                });
              }}
            >
              {t('users.assignBtn')}
            </Button>
          </>
        }
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            const cents = majorInputToCents(assignAmount);
            if (!assignUser || !assignPlanId || cents === null) {
              setAssignError(t('users.assignRequired'));
              return;
            }
            setAssignError('');
            assignOrderMut.mutate({
              email: assignUser.email,
              plan_id: Number(assignPlanId),
              period: assignPeriod,
              total_amount: cents,
            });
          }}
          className="space-y-4"
        >
          <Select
            label={t('orders.plan')}
            value={assignPlanId}
            onChange={(e) => {
              const nextPlanId = e.target.value;
              setAssignPlanId(nextPlanId);
              const plan = (plansQuery.data ?? []).find((p) => String(p.id) === nextPlanId);
              const priceCents = plan?.prices?.[assignPeriod];
              if (typeof priceCents === 'number') {
                setAssignAmount(centsToMajorInput(priceCents));
              }
              setAssignError('');
            }}
            options={(plansQuery.data ?? []).map((p) => ({ value: String(p.id), label: p.name }))}
          />
          <Select
            label={t('orders.period')}
            value={assignPeriod}
            onChange={(e) => {
              const nextPeriod = e.target.value as PeriodKey;
              setAssignPeriod(nextPeriod);
              const plan = (plansQuery.data ?? []).find((p) => String(p.id) === assignPlanId);
              const priceCents = plan?.prices?.[nextPeriod];
              if (typeof priceCents === 'number') {
                setAssignAmount(centsToMajorInput(priceCents));
              }
            }}
            options={ALL_PERIOD_KEYS.map((p) => ({ value: p, label: periodLabel(p) }))}
          />
          <Input
            label={t('users.amountLabel', { currency })}
            type="number"
            step="0.01"
            min={0}
            value={assignAmount}
            error={assignError}
            onChange={(e) => {
              setAssignAmount(e.target.value);
              setAssignError('');
            }}
          />
          <button type="submit" className="hidden" aria-hidden="true" />
        </form>
      </Modal>

      {/* Single Create / Batch Generate Users Modal */}
      <Modal
        open={genOpen}
        onClose={() => setGenOpen(false)}
        title={t('users.createSingleTitle')}
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setGenOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={createSingleUserMut.isPending || genUsersMut.isPending}
              onClick={() => handleCreateSubmit()}
            >
              {createTab === 'single' ? t('users.singleCreateBtn') : t('gc.genBtn')}
            </Button>
          </>
        }
      >
        <form onSubmit={handleCreateSubmit} className="space-y-4">
          <Tabs
            value={createTab}
            onChange={(next) => {
              setCreateTab(next);
              setCreateErrors({});
            }}
            items={[
              { key: 'single', label: t('users.tabSingleCreate') },
              { key: 'batch', label: t('users.tabBatchGen') },
            ]}
          />

          {createTab === 'single' ? (
            <div className="space-y-4">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Input
                  label={t('users.email')}
                  type="email"
                  required
                  value={singleEmail}
                  error={createErrors.singleEmail}
                  onChange={(e) => {
                    setSingleEmail(e.target.value);
                    setCreateErrors((prev) => ({ ...prev, singleEmail: '' }));
                  }}
                  placeholder="customer@example.com"
                />
                <Input
                  label={t('users.passwordAuto')}
                  type="password"
                  value={singlePassword}
                  error={createErrors.singlePassword}
                  onChange={(e) => {
                    setSinglePassword(e.target.value);
                    setCreateErrors((prev) => ({ ...prev, singlePassword: '' }));
                  }}
                />
                <Select
                  label={t('users.assignPlanOpt')}
                  value={singlePlanId}
                  onChange={(e) => setSinglePlanId(e.target.value)}
                  options={[
                    { value: '', label: t('common.none') },
                    ...(plansQuery.data ?? []).map((p) => ({ value: String(p.id), label: p.name })),
                  ]}
                />
                <div className="space-y-1.5">
                  <Input
                    label={t('users.expiryOpt')}
                    type="datetime-local"
                    value={singleExpired}
                    onChange={(e) => setSingleExpired(e.target.value)}
                  />
                  <div className="flex flex-wrap gap-1">
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      onClick={() => setSingleExpired((prev) => extendLocalDateTime(prev, 30))}
                      className="h-6 px-2 text-[11px]"
                    >
                      {t('users.preset30d')}
                    </Button>
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      onClick={() => setSingleExpired((prev) => extendLocalDateTime(prev, 90))}
                      className="h-6 px-2 text-[11px]"
                    >
                      {t('users.preset90d')}
                    </Button>
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      onClick={() => setSingleExpired((prev) => extendLocalDateTime(prev, 365))}
                      className="h-6 px-2 text-[11px]"
                    >
                      {t('users.preset1y')}
                    </Button>
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      onClick={() => setSingleExpired('')}
                      className="h-6 px-2 text-[11px]"
                    >
                      {t('common.permanent')}
                    </Button>
                  </div>
                </div>
              </div>
              <Input
                label={t('users.remarksOpt')}
                value={singleRemarks}
                onChange={(e) => setSingleRemarks(e.target.value)}
                placeholder={t('users.remarksPlaceholder')}
              />
            </div>
          ) : (
            <div className="space-y-4">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Input
                  label={t('users.emailPrefix')}
                  value={genPrefix}
                  onChange={(e) => setGenPrefix(e.target.value)}
                  placeholder="member"
                />
                <Input
                  label={t('users.emailDomain')}
                  required
                  value={genDomain}
                  error={createErrors.genDomain}
                  onChange={(e) => {
                    setGenDomain(e.target.value);
                    setCreateErrors((prev) => ({ ...prev, genDomain: '' }));
                  }}
                  placeholder="example.com"
                />
                <Input
                  label={t('users.passwordAuto')}
                  value={genPassword}
                  error={createErrors.genPassword}
                  onChange={(e) => {
                    setGenPassword(e.target.value);
                    setCreateErrors((prev) => ({ ...prev, genPassword: '' }));
                  }}
                />
                <Input
                  label={t('users.count')}
                  type="number"
                  min={1}
                  max={500}
                  value={genCount}
                  error={createErrors.genCount}
                  onChange={(e) => {
                    setGenCount(e.target.value);
                    setCreateErrors((prev) => ({ ...prev, genCount: '' }));
                  }}
                />
                <Select
                  label={t('users.assignPlanOpt')}
                  value={genPlanId}
                  onChange={(e) => setGenPlanId(e.target.value)}
                  options={[
                    { value: '', label: t('common.none') },
                    ...(plansQuery.data ?? []).map((p) => ({ value: String(p.id), label: p.name })),
                  ]}
                />
                <Input
                  label={t('users.expiryOpt')}
                  type="datetime-local"
                  value={genExpired}
                  onChange={(e) => setGenExpired(e.target.value)}
                />
              </div>
              <Input
                label={t('users.remarksOpt')}
                value={genRemarks}
                onChange={(e) => setGenRemarks(e.target.value)}
                placeholder={t('users.remarksPlaceholder')}
              />
            </div>
          )}
          <button type="submit" className="hidden" aria-hidden="true" />
        </form>
      </Modal>

      {/* Generated Users Output (with live QR when single user has subscribe_url) */}
      <Modal
        open={Boolean(generatedUsers)}
        onClose={() => setGeneratedUsers(null)}
        title={t('users.generatedAccountsTitle', { count: generatedUsers?.length ?? 0 })}
        size={generatedUsers?.length === 1 && generatedUsers[0]?.subscribe_url ? 'lg' : 'md'}
        footer={
          <>
            <Button variant="outline" onClick={() => setGeneratedUsers(null)}>
              {t('common.close')}
            </Button>
            <Button
              variant="outline"
              onClick={async () => {
                if (!generatedUsers) return;
                const text = generatedUsers.map((u) => `${u.email} | ${u.password}`).join('\n');
                if (await copyToClipboard(text)) toast.success(t('common.copied'));
              }}
              leftIcon={<Copy className="h-3.5 w-3.5" />}
            >
              {t('common.copyAll')}
            </Button>
            <Button
              onClick={() => {
                if (!generatedUsers) return;
                const csv = [
                  'email,password,subscribe_url',
                  ...generatedUsers.map(
                    (u) => `${u.email},${u.password},${u.subscribe_url ?? ''}`,
                  ),
                ].join('\n');
                downloadTextFile('generated-users.csv', csv, 'text/csv;charset=utf-8');
              }}
              leftIcon={<Download className="h-3.5 w-3.5" />}
            >
              {t('users.downloadCsv')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <pre className="max-h-72 overflow-auto rounded-xl bg-slate-950 p-3.5 font-mono text-xs text-slate-100">
            {(generatedUsers ?? []).map((u) => `${u.email} | ${u.password}`).join('\n')}
          </pre>
          {generatedUsers?.length === 1 && generatedUsers[0]?.subscribe_url ? (
            <div className="rounded-2xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
              <UserSubscriptionQrPanel
                user={{
                  id: generatedUsers[0].id ?? 0,
                  email: generatedUsers[0].email,
                  subscribe_url: generatedUsers[0].subscribe_url,
                  token: generatedUsers[0].token ?? '',
                  banned: false,
                }}
                variant="compact"
              />
            </div>
          ) : null}
        </div>
      </Modal>

      {/* Broadcast Mail Modal */}
      <Modal
        open={broadcastOpen}
        onClose={() => setBroadcastOpen(false)}
        title={t('users.broadcastTitle')}
        description={
          effectiveFilters.length > 0
            ? t('users.broadcastFilteredDesc', { count: effectiveFilters.length })
            : t('users.broadcastAllDesc')
        }
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setBroadcastOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={broadcastMut.isPending}
              onClick={() => {
                const errs: Record<string, string> = {};
                if (!broadcastSubject.trim()) errs.subject = t('users.mailRequired');
                if (!broadcastContent.trim()) errs.content = t('users.mailRequired');
                if (Object.keys(errs).length > 0) {
                  setBroadcastErrors(errs);
                  return;
                }
                setBroadcastErrors({});
                broadcastMut.mutate({
                  subject: broadcastSubject.trim(),
                  content: broadcastContent.trim(),
                  filter: effectiveFilters.length > 0 ? effectiveFilters : undefined,
                });
              }}
            >
              {t('users.queueEmail')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Input
            label={t('users.mailSubject')}
            required
            value={broadcastSubject}
            error={broadcastErrors.subject}
            onChange={(e) => {
              setBroadcastSubject(e.target.value);
              setBroadcastErrors((prev) => ({ ...prev, subject: '' }));
            }}
          />
          <Textarea
            label={t('users.mailContent')}
            required
            rows={6}
            value={broadcastContent}
            error={broadcastErrors.content}
            onChange={(e) => {
              setBroadcastContent(e.target.value);
              setBroadcastErrors((prev) => ({ ...prev, content: '' }));
            }}
          />
        </div>
      </Modal>

      {/* Traffic Reset Stats Modal */}
      <Modal
        open={resetStatsOpen}
        onClose={() => setResetStatsOpen(false)}
        title={t('users.resetStatsTitle')}
        size="md"
      >
        <div className="space-y-4">
          <Select
            label={t('users.window')}
            value={String(resetStatsDays)}
            onChange={(e) => setResetStatsDays(Number(e.target.value))}
            options={[
              { value: '7', label: t('dash.range7d') },
              { value: '30', label: t('dash.range30d') },
              { value: '90', label: t('dash.range90d') },
              { value: '365', label: t('dash.range365d') },
            ]}
          />
          {resetStatsQuery.isLoading ? (
            <div className="flex justify-center py-6">
              <Spinner />
            </div>
          ) : (
            <div className="grid grid-cols-2 gap-3">
              {[
                { label: t('users.statTotalResets'), val: resetStatsQuery.data?.total_resets ?? 0 },
                { label: t('users.statAutoResets'), val: resetStatsQuery.data?.auto_resets ?? 0 },
                {
                  label: t('users.statManualResets'),
                  val: resetStatsQuery.data?.manual_resets ?? 0,
                },
                { label: t('users.statCronResets'), val: resetStatsQuery.data?.cron_resets ?? 0 },
              ].map((item) => (
                <div
                  key={item.label}
                  className="rounded-xl border border-[var(--border-default)] p-3.5"
                >
                  <div className="text-xs text-[var(--ink-muted)]">{item.label}</div>
                  <div className="mt-1.5 text-xl font-semibold tabular-nums text-[var(--ink-primary)]">
                    {item.val}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </Modal>

      <ConfirmDialog
        open={Boolean(rotateTarget)}
        onClose={() => setRotateTarget(null)}
        onConfirm={() => {
          if (rotateTarget) rotateSecretMut.mutate(rotateTarget.id);
        }}
        title={t('users.rotateTitle')}
        description={t('users.rotateDesc', { email: rotateTarget?.email ?? '' })}
        confirmLabel={t('users.rotateConfirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={rotateSecretMut.isPending}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) deleteUserMut.mutate(deleteTarget.id);
        }}
        title={t('users.deleteTitle')}
        description={t('users.deleteDesc', { email: deleteTarget?.email ?? '' })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteUserMut.isPending}
      />

      <ConfirmDialog
        open={batchBanOpen}
        onClose={() => setBatchBanOpen(false)}
        onConfirm={() => batchBanMut.mutate()}
        title={t('users.batchBanTitle')}
        description={
          selectedKeys.length > 0
            ? t('users.batchBanSelectedDesc', { count: selectedKeys.length })
            : t('users.batchBanFilterDesc')
        }
        confirmLabel={t('users.batchBanConfirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={batchBanMut.isPending}
      />

      {actionMenu && typeof document !== 'undefined'
        ? createPortal(
            <div
              data-row-action-menu="true"
              role="menu"
              style={{
                position: 'fixed',
                right: actionMenu.right,
                ...(actionMenu.top !== undefined ? { top: actionMenu.top } : {}),
                ...(actionMenu.bottom !== undefined ? { bottom: actionMenu.bottom } : {}),
              }}
              className="z-50 min-w-[188px] rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-1 text-xs shadow-[var(--shadow-elevated)]"
            >
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  const firstPlan = plansQuery.data?.[0];
                  setAssignUser(target);
                  setAssignPlanId(firstPlan ? String(firstPlan.id) : '');
                  const defaultPrice = firstPlan?.prices?.[assignPeriod];
                  setAssignAmount(
                    typeof defaultPrice === 'number' ? centsToMajorInput(defaultPrice) : '',
                  );
                  setAssignError('');
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <Plus className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actAssignOrder')}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  navigate(`${basePath}/orders?user_id=${target.id}`);
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <Receipt className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actOrders')}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setFilters([
                    { field: 'invite_user_id', op: 'eq', value: target.id, logic: 'and' },
                  ]);
                  setPage(1);
                  toast.info(t('users.filteredInvitees', { email: target.email }));
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <UsersIcon className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actInvitees')}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setTrafficUser(target);
                  setTrafficPage(1);
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <Activity className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actTrafficLogs')}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setResetUser(target);
                  setResetModalTab('action');
                  setResetReason('');
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <RotateCcw className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actReset')}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setRotateTarget(target);
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
              >
                <KeyRound className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
                <span>{t('users.actRotate')}</span>
              </button>
              <div className="my-1 border-t border-[var(--border-default)]" />
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const target = actionMenu.user;
                  setActionMenu(null);
                  setDeleteTarget(target);
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-rose-600 transition-colors hover:bg-rose-500/10 cursor-pointer"
              >
                <Trash2 className="h-3.5 w-3.5" />
                <span>{t('users.actDelete')}</span>
              </button>
            </div>,
            document.body,
          )
        : null}
    </div>
  );
}
