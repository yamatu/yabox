import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
  type DragEvent,
} from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Code2,
  Copy,
  Download,
  Edit3,
  ExternalLink,
  FileArchive,
  Globe,
  HardDrive,
  Laptop,
  Link2,
  Monitor,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Server,
  ShieldAlert,
  ShieldCheck,
  Smartphone,
  Sparkles,
  Terminal,
  Trash2,
  Upload,
  UploadCloud,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  activateRelease,
  deleteRelease,
  fetchReleases,
  replaceReleaseFile,
  saveClientRemoteConfig,
  updateRelease,
  uploadRelease,
} from '@/api/console';
import { ApiError } from '@/api/client';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  DataTable,
  Input,
  Modal,
  Select,
  Spinner,
  Switch,
  Tabs,
  Textarea,
  copyToClipboard,
  formatBytes,
  formatDateTime,
  type BadgeVariant,
  type DataTableColumn,
} from '@/components/ui';
import type {
  AppReleaseItem,
  AppReleasePlatform,
  AppReleaseStorageMode,
  ClientOnlineSupportEndpoint,
  ClientPanelEndpoint,
  ClientRemoteConfigSettings,
} from '@/types/console';
import { ConsolePageHeader, showErrorToast } from './shared';

const ACCEPTED_FILE_EXTENSIONS =
  '.exe,.apk,.zip,.dmg,.pkg,.msix,.msixbundle,.appx,.appxbundle,.AppImage,.deb,.rpm,.tar.gz,.ipa';

const SHA256_RE = /^[a-fA-F0-9]{64}$/;

interface PlatformMeta {
  key: AppReleasePlatform;
  label: string;
  defaultDescription: string;
  badgeVariant: BadgeVariant;
  icon: typeof Monitor;
}

const PLATFORMS: PlatformMeta[] = [
  {
    key: 'windows',
    label: 'Windows',
    defaultDescription: 'Windows 安装包',
    badgeVariant: 'info',
    icon: Monitor,
  },
  {
    key: 'android',
    label: 'Android',
    defaultDescription: 'Android 安装包',
    badgeVariant: 'success',
    icon: Smartphone,
  },
  {
    key: 'macos',
    label: 'macOS',
    defaultDescription: 'macOS 安装包',
    badgeVariant: 'neutral',
    icon: Laptop,
  },
  {
    key: 'linux',
    label: 'Linux',
    defaultDescription: 'Linux 安装包',
    badgeVariant: 'warning',
    icon: Terminal,
  },
  {
    key: 'ios',
    label: 'iOS',
    defaultDescription: 'iOS 安装包',
    badgeVariant: 'primary',
    icon: Smartphone,
  },
];

const OVERVIEW_PLATFORMS: AppReleasePlatform[] = ['windows', 'android', 'macos', 'linux'];

const PLATFORM_MAP: Record<AppReleasePlatform, PlatformMeta> = PLATFORMS.reduce(
  (acc, item) => {
    acc[item.key] = item;
    return acc;
  },
  {} as Record<AppReleasePlatform, PlatformMeta>,
);

const DEFAULT_DESCRIPTIONS = new Set(PLATFORMS.map((p) => p.defaultDescription));

interface ParsedReleaseMeta {
  platform?: AppReleasePlatform;
  version?: string;
  description?: string;
}

function parseReleaseFilename(rawName: string): ParsedReleaseMeta {
  const name = rawName.trim();
  if (!name) return {};
  const lower = name.toLowerCase();

  let platform: AppReleasePlatform | undefined;

  if (lower.endsWith('.apk')) {
    platform = 'android';
  } else if (
    lower.endsWith('.exe') ||
    lower.endsWith('.msix') ||
    lower.endsWith('.msixbundle') ||
    lower.endsWith('.appx') ||
    lower.endsWith('.appxbundle')
  ) {
    platform = 'windows';
  } else if (lower.endsWith('.dmg') || lower.endsWith('.pkg')) {
    platform = 'macos';
  } else if (
    lower.endsWith('.appimage') ||
    lower.endsWith('.deb') ||
    lower.endsWith('.rpm')
  ) {
    platform = 'linux';
  } else if (lower.endsWith('.ipa')) {
    platform = 'ios';
  } else if (/(?:android|arm64-v8a|armeabi)/.test(lower)) {
    platform = 'android';
  } else if (/(?:windows|win64|win32|(?:^|[-_.])win(?:$|[-_.]))/.test(lower)) {
    platform = 'windows';
  } else if (/(?:macos|darwin|osx|(?:^|[-_.])mac(?:$|[-_.]))/.test(lower)) {
    platform = 'macos';
  } else if (/(?:linux|ubuntu|debian|fedora|appimage)/.test(lower)) {
    platform = 'linux';
  } else if (/(?:^|[-_.])ios(?:$|[-_.])/.test(lower)) {
    platform = 'ios';
  }

  const versionMatch = name.match(
    /(?:^|[^0-9.])v?(\d+\.\d+\.\d+(?:\+\d+)?(?:-(?:alpha|beta|rc)(?:\.\d+|\d+)?)?)(?=$|[^0-9])/i,
  );
  const version = versionMatch?.[1];
  const description = platform ? PLATFORM_MAP[platform].defaultDescription : undefined;

  return { platform, version, description };
}

function extractFilenameFromUrl(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  if (!trimmed) return '';
  try {
    const parsed = new URL(trimmed);
    const segments = parsed.pathname.split('/').filter(Boolean);
    return decodeURIComponent(segments[segments.length - 1] ?? '');
  } catch {
    const clean = trimmed.split('?')[0].split('#')[0];
    const parts = clean.split('/').filter(Boolean);
    return parts[parts.length - 1] ?? '';
  }
}

function formatReleaseTimestamp(ts: number | string | null | undefined): string {
  if (ts === null || ts === undefined || ts === '') return '—';
  if (typeof ts === 'number') {
    if (!Number.isFinite(ts) || ts <= 0) return '—';
    const unixSec = ts > 1e12 ? Math.floor(ts / 1000) : ts;
    return formatDateTime(unixSec, 'zh-CN');
  }
  const num = Number(ts);
  if (Number.isFinite(num) && num > 0) {
    const unixSec = num > 1e12 ? Math.floor(num / 1000) : num;
    return formatDateTime(unixSec, 'zh-CN');
  }
  const ms = Date.parse(ts);
  if (Number.isNaN(ms)) return ts;
  return formatDateTime(Math.floor(ms / 1000), 'zh-CN');
}

function formatVersionDisplay(version: string): string {
  const trimmed = version.trim();
  if (!trimmed) return '—';
  return trimmed.startsWith('v') || trimmed.startsWith('V') ? trimmed : `v${trimmed}`;
}

function normalizeClientConfig(
  cfg?: ClientRemoteConfigSettings | null,
): ClientRemoteConfigSettings {
  const rawPanels = cfg?.panels ?? {};
  const panels: Record<string, ClientPanelEndpoint[]> = {};
  for (const [key, list] of Object.entries(rawPanels)) {
    panels[key] = Array.isArray(list)
      ? list.map((item) => ({
          url: String(item?.url ?? ''),
          description: String(item?.description ?? ''),
        }))
      : [];
  }
  if (!panels.mihomo) {
    panels.mihomo = [];
  }
  const online_support: ClientOnlineSupportEndpoint[] = Array.isArray(cfg?.online_support)
    ? cfg.online_support.map((item) => ({
        url: String(item?.url ?? ''),
        description: String(item?.description ?? ''),
        apiBaseUrl: item?.apiBaseUrl ? String(item.apiBaseUrl) : '',
        wsBaseUrl: item?.wsBaseUrl ? String(item.wsBaseUrl) : '',
      }))
    : [];

  return {
    panel_type: String(cfg?.panel_type ?? ''),
    panels,
    online_support,
    download_base_url: String(cfg?.download_base_url ?? ''),
    extra_json: String(cfg?.extra_json ?? ''),
  };
}

function httpUrlToWsUrl(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  if (!trimmed) return '';
  if (/^https:/i.test(trimmed)) {
    return trimmed.replace(/^https:/i, 'wss:');
  }
  if (/^http:/i.test(trimmed)) {
    return trimmed.replace(/^http:/i, 'ws:');
  }
  return trimmed;
}

function finalizeOnlineSupportEntry(
  item: ClientOnlineSupportEndpoint,
): ClientOnlineSupportEndpoint {
  const url = item.url.trim();
  const description = item.description.trim();
  const apiBaseUrl = (item.apiBaseUrl ?? '').trim() || url;
  const wsBaseUrl =
    (item.wsBaseUrl ?? '').trim() || httpUrlToWsUrl(apiBaseUrl) || httpUrlToWsUrl(url);
  return {
    url,
    description,
    apiBaseUrl,
    wsBaseUrl,
  };
}

function buildNginxProxySnippet(configUrl: string, manifestUrl: string): string {
  const resolvedConfig =
    configUrl.trim() || 'https://panel.example.com:7001/gw/pub/releases/config.json';
  const resolvedManifest =
    manifestUrl.trim() || 'https://panel.example.com:7001/gw/pub/releases/manifest.json';

  return `server {
    listen 7002 ssl http2;
    listen [::]:7002 ssl http2;
    server_name confs.example.com;

    ssl_certificate     /etc/nginx/ssl/fullchain.cer;
    ssl_certificate_key /etc/nginx/ssl/private.key;

    location = /config.json {
        proxy_pass ${resolvedConfig};
        proxy_ssl_server_name on;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_cache off;
        add_header Cache-Control "no-cache, no-store, must-revalidate";
    }

    location = /manifest.json {
        proxy_pass ${resolvedManifest};
        proxy_ssl_server_name on;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_cache off;
    }

    location / {
        return 404;
    }
}`;
}

interface UploadProgressState {
  loaded: number;
  total: number;
  pct: number;
  fileName: string;
}

interface ReleaseFormState {
  platform: AppReleasePlatform;
  version: string;
  description: string;
  release_notes: string;
  force_update: boolean;
  direct_download: boolean;
  active: boolean;
  storage_mode: AppReleaseStorageMode;
  external_url: string;
  sha256: string;
  file_size: string;
}

function createEmptyReleaseForm(platform: AppReleasePlatform = 'windows'): ReleaseFormState {
  return {
    platform,
    version: '',
    description: PLATFORM_MAP[platform].defaultDescription,
    release_notes: '',
    force_update: false,
    direct_download: true,
    active: true,
    storage_mode: 'local',
    external_url: '',
    sha256: '',
    file_size: '',
  };
}

export function ReleasesPage() {
  const queryClient = useQueryClient();

  const [activeTab, setActiveTab] = useState<'releases' | 'config'>('releases');
  const [platformFilter, setPlatformFilter] = useState<AppReleasePlatform | 'all'>('all');
  const [searchQuery, setSearchQuery] = useState('');
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  // Create / Edit Modal state
  const [modalOpen, setModalOpen] = useState(false);
  const [editingRelease, setEditingRelease] = useState<AppReleaseItem | null>(null);
  const [form, setForm] = useState<ReleaseFormState>(() => createEmptyReleaseForm('windows'));
  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  const [dragActive, setDragActive] = useState(false);
  const [autoFillHint, setAutoFillHint] = useState<string | null>(null);
  const [formErrors, setFormErrors] = useState<Record<string, string>>({});
  const [uploadProgress, setUploadProgress] = useState<UploadProgressState | null>(null);
  const [isSubmittingModal, setIsSubmittingModal] = useState(false);
  const modalFileInputRef = useRef<HTMLInputElement | null>(null);
  const uploadAbortRef = useRef<AbortController | null>(null);

  // Replace File state
  const replaceFileInputRef = useRef<HTMLInputElement | null>(null);
  const [replaceTarget, setReplaceTarget] = useState<AppReleaseItem | null>(null);
  const [replaceProgress, setReplaceProgress] = useState<UploadProgressState | null>(null);
  const replaceAbortRef = useRef<AbortController | null>(null);

  // Delete & Activate state
  const [deleteTarget, setDeleteTarget] = useState<AppReleaseItem | null>(null);
  const [activatingId, setActivatingId] = useState<number | null>(null);

  // Remote config editor state
  const [configDraft, setConfigDraft] = useState<ClientRemoteConfigSettings>(() =>
    normalizeClientConfig(),
  );
  const [configDirty, setConfigDirty] = useState(false);
  const [nginxOpen, setNginxOpen] = useState(false);

  const releasesQuery = useQuery({
    queryKey: ['console', 'releases'],
    queryFn: fetchReleases,
  });

  const data = releasesQuery.data;
  const items = data?.items ?? [];
  const maxUploadBytes = data?.max_upload_bytes ?? 0;

  useEffect(() => {
    if (data?.client_config && !configDirty) {
      setConfigDraft(normalizeClientConfig(data.client_config));
    }
  }, [data?.client_config, configDirty]);

  useEffect(() => {
    return () => {
      uploadAbortRef.current?.abort();
      replaceAbortRef.current?.abort();
    };
  }, []);

  const markCopied = (key: string, toastMessage = '已复制到剪贴板') => {
    setCopiedKey(key);
    toast.success(toastMessage);
    window.setTimeout(() => {
      setCopiedKey((prev) => (prev === key ? null : prev));
    }, 1800);
  };

  const handleCopyText = async (text: string, key: string, toastMessage?: string) => {
    if (!text) return;
    if (await copyToClipboard(text)) {
      markCopied(key, toastMessage);
    }
  };

  const invalidateReleases = () => {
    void queryClient.invalidateQueries({ queryKey: ['console', 'releases'] });
  };

  // Active release lookup per platform
  const activeByPlatform = useMemo(() => {
    const map: Partial<Record<AppReleasePlatform, AppReleaseItem>> = {};
    for (const item of items) {
      if (item.active && !map[item.platform]) {
        map[item.platform] = item;
      }
    }
    return map;
  }, [items]);

  // Platform counts for filter pills
  const platformCounts = useMemo(() => {
    const counts: Record<string, number> = { all: items.length };
    for (const p of PLATFORMS) counts[p.key] = 0;
    for (const item of items) {
      counts[item.platform] = (counts[item.platform] ?? 0) + 1;
    }
    return counts;
  }, [items]);

  // Filtered list for DataTable
  const filteredReleases = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return items.filter((item) => {
      if (platformFilter !== 'all' && item.platform !== platformFilter) {
        return false;
      }
      if (!q) return true;
      return (
        item.version.toLowerCase().includes(q) ||
        item.description.toLowerCase().includes(q) ||
        item.release_notes.toLowerCase().includes(q) ||
        item.file_name.toLowerCase().includes(q) ||
        item.external_url.toLowerCase().includes(q) ||
        item.sha256.toLowerCase().includes(q) ||
        item.platform.toLowerCase().includes(q)
      );
    });
  }, [items, platformFilter, searchQuery]);

  // Mutations
  const activateMut = useMutation({
    mutationFn: (id: number) => activateRelease(id),
    onMutate: (id) => setActivatingId(id),
    onSuccess: (res) => {
      const pLabel = PLATFORM_MAP[res.platform]?.label ?? res.platform;
      toast.success(`已将 ${pLabel} ${formatVersionDisplay(res.version)} 设为当前生效版本`);
      invalidateReleases();
    },
    onError: (err) => showErrorToast(err, '切换生效版本失败'),
    onSettled: () => setActivatingId(null),
  });

  const deleteMut = useMutation({
    mutationFn: (id: number) => deleteRelease(id),
    onSuccess: () => {
      toast.success('版本记录与关联安装包已删除');
      setDeleteTarget(null);
      invalidateReleases();
    },
    onError: (err) => showErrorToast(err, '删除版本失败'),
  });

  const saveConfigMut = useMutation({
    mutationFn: (payload: ClientRemoteConfigSettings) => saveClientRemoteConfig(payload),
    onSuccess: (res) => {
      toast.success('远程 config.json 配置已保存并实时生效');
      setConfigDraft(normalizeClientConfig(res.client_config));
      setConfigDirty(false);
      queryClient.setQueryData(['console', 'releases'], (prev: typeof data) =>
        prev
          ? {
              ...prev,
              client_config: res.client_config,
              generated_config: res.generated_config,
            }
          : prev,
      );
      invalidateReleases();
    },
    onError: (err) => showErrorToast(err, '保存远程配置失败'),
  });

  // Open Create / Edit modal
  const openCreateModal = (presetPlatform: AppReleasePlatform = 'windows') => {
    setEditingRelease(null);
    setForm(createEmptyReleaseForm(presetPlatform));
    setSelectedFile(null);
    setAutoFillHint(null);
    setFormErrors({});
    setUploadProgress(null);
    setModalOpen(true);
  };

  const openEditModal = (item: AppReleaseItem) => {
    setEditingRelease(item);
    setForm({
      platform: item.platform,
      version: item.version,
      description: item.description,
      release_notes: item.release_notes,
      force_update: item.force_update,
      direct_download: item.direct_download,
      active: item.active,
      storage_mode: item.storage_mode,
      external_url: item.external_url,
      sha256: item.sha256,
      file_size: item.file_size > 0 ? String(item.file_size) : '',
    });
    setSelectedFile(null);
    setAutoFillHint(null);
    setFormErrors({});
    setUploadProgress(null);
    setModalOpen(true);
  };

  const closeReleaseModal = () => {
    if (isSubmittingModal) return;
    setModalOpen(false);
  };

  // Smart file selection + auto-fill
  const applyPickedFile = (file: File) => {
    if (maxUploadBytes > 0 && file.size > maxUploadBytes) {
      toast.error(
        `文件体积 ${formatBytes(file.size)} 超过服务器单包上限（${formatBytes(maxUploadBytes)}）`,
      );
      return;
    }
    setSelectedFile(file);
    setFormErrors((prev) => {
      if (!prev.file) return prev;
      const next = { ...prev };
      delete next.file;
      return next;
    });

    const parsed = parseReleaseFilename(file.name);
    const hints: string[] = [];
    if (parsed.platform) {
      hints.push(PLATFORM_MAP[parsed.platform].label);
    }
    if (parsed.version) {
      hints.push(`v${parsed.version}`);
    }

    setForm((prev) => {
      const next = { ...prev };
      if (parsed.platform) {
        next.platform = parsed.platform;
      }
      if (parsed.version) {
        next.version = parsed.version;
      }
      if (
        parsed.description &&
        (!prev.description.trim() || DEFAULT_DESCRIPTIONS.has(prev.description.trim()))
      ) {
        next.description = parsed.description;
      }
      return next;
    });

    if (hints.length > 0) {
      setAutoFillHint(`已从文件名自动识别：${hints.join(' · ')}（可随时修改）`);
    } else {
      setAutoFillHint(null);
    }
  };

  const handleFileInputChange = (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (file) {
      applyPickedFile(file);
    }
    e.target.value = '';
  };

  const handleDropZoneDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    setDragActive(false);
    if (isSubmittingModal) return;
    const file = e.dataTransfer.files?.[0];
    if (file) {
      applyPickedFile(file);
    }
  };

  const handleAutoFillFromExternalUrl = () => {
    const fileName = extractFilenameFromUrl(form.external_url);
    if (!fileName) {
      toast.info('未能从链接末尾解析出文件名');
      return;
    }
    const parsed = parseReleaseFilename(fileName);
    if (!parsed.platform && !parsed.version) {
      toast.info('链接文件名中未包含可识别的平台或版本号');
      return;
    }
    setForm((prev) => ({
      ...prev,
      platform: parsed.platform ?? prev.platform,
      version: parsed.version ?? prev.version,
      description:
        parsed.description &&
        (!prev.description.trim() || DEFAULT_DESCRIPTIONS.has(prev.description.trim()))
          ? parsed.description
          : prev.description,
    }));
    const parts: string[] = [];
    if (parsed.platform) parts.push(PLATFORM_MAP[parsed.platform].label);
    if (parsed.version) parts.push(`v${parsed.version}`);
    toast.success(`已从链接识别：${parts.join(' · ')}`);
  };

  // Validate and submit Create / Edit Modal
  const handleSubmitRelease = async () => {
    const errors: Record<string, string> = {};
    if (!form.version.trim()) {
      errors.version = '请填写版本号，例如 4.0.20 或 4.0.20+2026122503';
    }
    if (!form.description.trim()) {
      errors.description = '请填写版本说明（远程配置校验要求非空）';
    }
    if (!editingRelease && form.storage_mode === 'local' && !selectedFile) {
      errors.file = '请选择或拖入要上传的安装包文件';
    }
    if (form.storage_mode === 'external') {
      const url = form.external_url.trim();
      if (!url) {
        errors.external_url = '请填写外部下载直链 URL';
      } else if (!/^https?:\/\//i.test(url)) {
        errors.external_url = '外部下载链接需以 http:// 或 https:// 开头';
      }
      if (form.sha256.trim() && !SHA256_RE.test(form.sha256.trim())) {
        errors.sha256 = 'SHA-256 必须为 64 位十六进制字符（留空可忽略）';
      }
      if (form.file_size.trim()) {
        const parsedSize = Number(form.file_size.trim());
        if (!Number.isFinite(parsedSize) || parsedSize < 0) {
          errors.file_size = '文件大小必须为非负整数（字节）';
        }
      }
    }

    setFormErrors(errors);
    if (Object.keys(errors).length > 0) {
      toast.error('请先完善必填项并修正表单错误');
      return;
    }

    setIsSubmittingModal(true);

    try {
      if (editingRelease) {
        const parsedSize = form.file_size.trim() ? Number(form.file_size.trim()) : undefined;
        await updateRelease(editingRelease.id, {
          platform: form.platform,
          version: form.version.trim(),
          description: form.description.trim(),
          release_notes: form.release_notes.trim(),
          force_update: form.force_update,
          direct_download: form.direct_download,
          active: form.active,
          storage_mode: form.storage_mode,
          external_url: form.storage_mode === 'external' ? form.external_url.trim() : undefined,
          sha256:
            form.storage_mode === 'external' ? form.sha256.trim().toLowerCase() : undefined,
          file_size: form.storage_mode === 'external' ? parsedSize : undefined,
        });
        toast.success('版本配置已更新');
        setModalOpen(false);
        invalidateReleases();
      } else {
        const controller = new AbortController();
        uploadAbortRef.current = controller;

        if (form.storage_mode === 'local' && selectedFile) {
          setUploadProgress({
            loaded: 0,
            total: selectedFile.size,
            pct: 0,
            fileName: selectedFile.name,
          });
        }

        const parsedSize = form.file_size.trim() ? Number(form.file_size.trim()) : undefined;
        await uploadRelease(
          {
            platform: form.platform,
            version: form.version.trim(),
            description: form.description.trim(),
            release_notes: form.release_notes.trim(),
            force_update: form.force_update,
            direct_download: form.direct_download,
            active: form.active,
            storage_mode: form.storage_mode,
            external_url: form.storage_mode === 'external' ? form.external_url.trim() : undefined,
            sha256:
              form.storage_mode === 'external' ? form.sha256.trim().toLowerCase() : undefined,
            file_size: form.storage_mode === 'external' ? parsedSize : undefined,
            file: form.storage_mode === 'local' ? selectedFile : null,
          },
          (loaded, total, pct) => {
            if (selectedFile) {
              setUploadProgress({
                loaded,
                total: total || selectedFile.size,
                pct,
                fileName: selectedFile.name,
              });
            }
          },
          controller.signal,
        );

        toast.success(
          form.active
            ? '新版本安装包已上传并设为当前生效版本'
            : '新版本安装包已上传并保存至历史归档',
        );
        setModalOpen(false);
        invalidateReleases();
      }
    } catch (err) {
      if (err instanceof ApiError && err.code === 'ABORTED') {
        toast.info('已取消安装包上传');
      } else {
        showErrorToast(err, editingRelease ? '更新版本配置失败' : '上传安装包失败');
      }
    } finally {
      uploadAbortRef.current = null;
      setUploadProgress(null);
      setIsSubmittingModal(false);
    }
  };

  // Replace binary file flow
  const triggerReplaceFile = (item: AppReleaseItem) => {
    setReplaceTarget(item);
    window.setTimeout(() => {
      replaceFileInputRef.current?.click();
    }, 0);
  };

  const handleReplaceFileSelected = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file || !replaceTarget) return;

    if (maxUploadBytes > 0 && file.size > maxUploadBytes) {
      toast.error(
        `文件体积 ${formatBytes(file.size)} 超过服务器单包上限（${formatBytes(maxUploadBytes)}）`,
      );
      setReplaceTarget(null);
      return;
    }

    const target = replaceTarget;
    const controller = new AbortController();
    replaceAbortRef.current = controller;
    setReplaceProgress({
      loaded: 0,
      total: file.size,
      pct: 0,
      fileName: file.name,
    });

    try {
      await replaceReleaseFile(
        target.id,
        file,
        (loaded, total, pct) => {
          setReplaceProgress({
            loaded,
            total: total || file.size,
            pct,
            fileName: file.name,
          });
        },
        controller.signal,
      );
      toast.success(
        `已替换 ${PLATFORM_MAP[target.platform]?.label ?? target.platform} ${formatVersionDisplay(target.version)} 的安装包`,
      );
      invalidateReleases();
    } catch (err) {
      if (err instanceof ApiError && err.code === 'ABORTED') {
        toast.info('已取消替换安装包');
      } else {
        showErrorToast(err, '替换安装包失败');
      }
    } finally {
      replaceAbortRef.current = null;
      setReplaceProgress(null);
      setReplaceTarget(null);
    }
  };

  // Remote config helpers
  const mihomoPanels: ClientPanelEndpoint[] = configDraft.panels.mihomo ?? [];

  const updateConfigDraft = (
    updater: (prev: ClientRemoteConfigSettings) => ClientRemoteConfigSettings,
  ) => {
    setConfigDraft((prev) => updater(prev));
    setConfigDirty(true);
  };

  const updateMihomoPanel = (index: number, field: keyof ClientPanelEndpoint, value: string) => {
    updateConfigDraft((prev) => {
      const nextList = [...(prev.panels.mihomo ?? [])];
      nextList[index] = { ...nextList[index], [field]: value };
      return {
        ...prev,
        panels: { ...prev.panels, mihomo: nextList },
      };
    });
  };

  const addMihomoPanel = () => {
    updateConfigDraft((prev) => ({
      ...prev,
      panels: {
        ...prev.panels,
        mihomo: [...(prev.panels.mihomo ?? []), { url: '', description: '主面板' }],
      },
    }));
  };

  const removeMihomoPanel = (index: number) => {
    updateConfigDraft((prev) => ({
      ...prev,
      panels: {
        ...prev.panels,
        mihomo: (prev.panels.mihomo ?? []).filter((_, i) => i !== index),
      },
    }));
  };

  const updateSupportItem = (
    index: number,
    field: keyof ClientOnlineSupportEndpoint,
    value: string,
  ) => {
    updateConfigDraft((prev) => {
      const nextList = [...prev.online_support];
      nextList[index] = { ...nextList[index], [field]: value };
      return { ...prev, online_support: nextList };
    });
  };

  const addSupportItem = () => {
    updateConfigDraft((prev) => ({
      ...prev,
      online_support: [
        ...prev.online_support,
        { url: '', description: '在线客服', apiBaseUrl: '', wsBaseUrl: '' },
      ],
    }));
  };

  const removeSupportItem = (index: number) => {
    updateConfigDraft((prev) => ({
      ...prev,
      online_support: prev.online_support.filter((_, i) => i !== index),
    }));
  };

  // Extra JSON validation
  const extraJsonCheck = useMemo(() => {
    const raw = configDraft.extra_json.trim();
    if (!raw) return { valid: true as const, parsed: null as Record<string, unknown> | null, error: '' };
    try {
      const parsed = JSON.parse(raw) as unknown;
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        return {
          valid: false as const,
          parsed: null,
          error: '扩展 JSON 必须是顶层对象（例如 {"dns": {...}}）',
        };
      }
      return { valid: true as const, parsed: parsed as Record<string, unknown>, error: '' };
    } catch {
      return { valid: false as const, parsed: null, error: 'JSON 语法错误，请检查引号与逗号' };
    }
  }, [configDraft.extra_json]);

  // Live preview merging server generated_config with live edits
  const livePreviewConfig = useMemo(() => {
    const serverGenerated = data?.generated_config ?? {};
    if (!configDirty) {
      return serverGenerated;
    }
    const base: Record<string, unknown> = {
      ...(extraJsonCheck.parsed ?? {}),
    };
    if (configDraft.panel_type.trim()) {
      base.panelType = configDraft.panel_type.trim();
    }
    const cleanedPanels: Record<string, ClientPanelEndpoint[]> = {};
    for (const [k, arr] of Object.entries(configDraft.panels)) {
      const filtered = arr
        .map((p) => ({ url: p.url.trim(), description: p.description.trim() }))
        .filter((p) => p.url || p.description);
      if (filtered.length > 0) {
        cleanedPanels[k] = filtered;
      }
    }
    if (Object.keys(cleanedPanels).length > 0) {
      base.panels = cleanedPanels;
    }
    const cleanedSupport = configDraft.online_support
      .map(finalizeOnlineSupportEntry)
      .filter((s) => s.url || s.description);
    if (cleanedSupport.length > 0) {
      base.onlineSupport = cleanedSupport;
    }
    if (Array.isArray(serverGenerated.update)) {
      base.update = serverGenerated.update;
    }
    return base;
  }, [data?.generated_config, configDirty, configDraft, extraJsonCheck.parsed]);

  const livePreviewJsonText = useMemo(
    () => JSON.stringify(livePreviewConfig, null, 2),
    [livePreviewConfig],
  );

  // Config validator feedback for preview card
  const previewValidationWarnings = useMemo(() => {
    const warnings: string[] = [];
    const pt = typeof livePreviewConfig.panelType === 'string' ? livePreviewConfig.panelType.trim() : '';
    if (!pt) {
      warnings.push('缺少顶层 panelType 字段，客户端可能会拒绝解析此配置');
    }
    if (Array.isArray(livePreviewConfig.onlineSupport)) {
      const invalidSupportCount = livePreviewConfig.onlineSupport.filter((item) => {
        if (!item || typeof item !== 'object') return true;
        const rec = item as Record<string, unknown>;
        return (
          !String(rec.url ?? '').trim() ||
          !String(rec.description ?? '').trim() ||
          !String(rec.apiBaseUrl ?? '').trim() ||
          !String(rec.wsBaseUrl ?? '').trim()
        );
      }).length;
      if (invalidSupportCount > 0) {
        warnings.push(
          `有 ${invalidSupportCount} 条 onlineSupport 记录缺少 url、description、apiBaseUrl 或 wsBaseUrl`,
        );
      }
    }
    if (Array.isArray(livePreviewConfig.update)) {
      const invalidCount = livePreviewConfig.update.filter((item) => {
        if (!item || typeof item !== 'object') return true;
        const rec = item as Record<string, unknown>;
        return !String(rec.url ?? '').trim() || !String(rec.description ?? '').trim();
      }).length;
      if (invalidCount > 0) {
        warnings.push(`有 ${invalidCount} 条 update 记录缺少 url 或 description`);
      }
    }
    if (!extraJsonCheck.valid) {
      warnings.push(extraJsonCheck.error);
    }
    return warnings;
  }, [livePreviewConfig, extraJsonCheck]);

  const handleSaveClientConfig = () => {
    if (!extraJsonCheck.valid) {
      toast.error(extraJsonCheck.error);
      return;
    }
    const cleanedPanels: Record<string, ClientPanelEndpoint[]> = {};
    for (const [k, list] of Object.entries(configDraft.panels)) {
      cleanedPanels[k] = list
        .map((p) => ({ url: p.url.trim(), description: p.description.trim() }))
        .filter((p) => p.url || p.description);
    }
    const cleanedSupport = configDraft.online_support
      .map(finalizeOnlineSupportEntry)
      .filter((s) => s.url || s.description);

    saveConfigMut.mutate({
      panel_type: configDraft.panel_type.trim(),
      panels: cleanedPanels,
      online_support: cleanedSupport,
      download_base_url: configDraft.download_base_url.trim().replace(/\/+$/, ''),
      extra_json: configDraft.extra_json.trim(),
    });
  };

  const handleResetClientConfig = () => {
    setConfigDraft(normalizeClientConfig(data?.client_config));
    setConfigDirty(false);
    toast.info('已还原为服务端已保存的配置');
  };

  const nginxSnippet = useMemo(
    () =>
      buildNginxProxySnippet(
        data?.endpoints?.config_json_url ?? '',
        data?.endpoints?.manifest_json_url ?? '',
      ),
    [data?.endpoints?.config_json_url, data?.endpoints?.manifest_json_url],
  );

  // Table columns
  const columns: DataTableColumn<AppReleaseItem>[] = [
    {
      key: 'platform_version',
      header: '平台与版本',
      render: (r) => {
        const meta = PLATFORM_MAP[r.platform];
        const Icon = meta?.icon ?? Monitor;
        return (
          <div className="space-y-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <Badge variant={meta?.badgeVariant ?? 'neutral'} size="sm">
                <Icon className="h-3 w-3" />
                {meta?.label ?? r.platform}
              </Badge>
              <span className="font-mono text-sm font-semibold text-[var(--ink-primary)]">
                {r.version}
              </span>
            </div>
            <div className="text-[11px] text-[var(--ink-muted)]">
              更新于 {formatReleaseTimestamp(r.updated_at)}
            </div>
          </div>
        );
      },
    },
    {
      key: 'notes',
      header: '版本说明与更新日志',
      className: 'max-w-[260px]',
      render: (r) => (
        <div className="space-y-0.5">
          <div className="truncate text-sm font-medium text-[var(--ink-primary)]" title={r.description}>
            {r.description || '—'}
          </div>
          {r.release_notes ? (
            <p
              className="line-clamp-2 whitespace-pre-line text-xs leading-relaxed text-[var(--ink-muted)]"
              title={r.release_notes}
            >
              {r.release_notes}
            </p>
          ) : (
            <span className="text-xs text-[var(--ink-muted)]/70">无更新说明</span>
          )}
        </div>
      ),
    },
    {
      key: 'file',
      header: '安装包与校验',
      className: 'max-w-[290px]',
      render: (r) => {
        const displayName =
          r.file_name || extractFilenameFromUrl(r.external_url) || '未指定文件名';
        const shaKey = `sha-${r.id}`;
        const shaCopied = copiedKey === shaKey;
        return (
          <div className="space-y-1.5">
            <div className="flex flex-wrap items-center gap-1.5">
              <span
                className="max-w-[180px] truncate font-mono text-xs text-[var(--ink-primary)]"
                title={displayName}
              >
                {displayName}
              </span>
              {r.storage_mode === 'local' ? (
                <Badge variant="info" size="sm">
                  本地托管
                </Badge>
              ) : (
                <Badge variant="neutral" size="sm">
                  外部链接
                </Badge>
              )}
              {r.storage_mode === 'local' && !r.file_exists ? (
                <Badge variant="danger" size="sm">
                  文件缺失
                </Badge>
              ) : null}
            </div>
            <div className="flex flex-wrap items-center gap-2 text-[11px] text-[var(--ink-muted)]">
              <span className="font-mono tabular-nums">
                {r.file_size > 0 ? formatBytes(r.file_size) : '大小未知'}
              </span>
              {r.sha256 ? (
                <button
                  type="button"
                  onClick={() => handleCopyText(r.sha256, shaKey, '已复制完整 SHA-256 校验值')}
                  title={`点击复制完整 SHA-256：${r.sha256}`}
                  className="inline-flex items-center gap-1 rounded border border-[var(--border-default)] bg-[var(--surface-subtle)]/75 px-1.5 py-0.5 font-mono text-[10.5px] text-[var(--ink-secondary)] transition-colors hover:border-[var(--accent-primary)]/40 hover:text-[var(--accent-primary)] cursor-pointer"
                >
                  <span>SHA256: {r.sha256.slice(0, 12)}</span>
                  {shaCopied ? (
                    <Check className="h-2.5 w-2.5 text-emerald-500" />
                  ) : (
                    <Copy className="h-2.5 w-2.5" />
                  )}
                </button>
              ) : null}
            </div>
          </div>
        );
      },
    },
    {
      key: 'status',
      header: '状态',
      render: (r) => (
        <div className="flex flex-wrap items-center gap-1.5">
          {r.active ? (
            <Badge variant="success" size="sm" dot>
              当前生效
            </Badge>
          ) : (
            <Badge variant="neutral" size="sm">
              历史归档
            </Badge>
          )}
          {r.force_update ? (
            <Badge variant="warning" size="sm">
              强制更新
            </Badge>
          ) : null}
          {!r.direct_download ? (
            <Badge variant="info" size="sm">
              接口检测
            </Badge>
          ) : null}
        </div>
      ),
    },
    {
      key: 'download_count',
      header: '下载量',
      align: 'right',
      render: (r) => (
        <span className="font-mono text-xs font-medium text-[var(--ink-secondary)] tabular-nums">
          {(r.download_count ?? 0).toLocaleString()}
        </span>
      ),
    },
    {
      key: 'actions',
      header: '操作',
      align: 'right',
      className: 'whitespace-nowrap',
      render: (r) => {
        const directUrl = r.download_url || r.external_url;
        const urlKey = `url-${r.id}`;
        const urlCopied = copiedKey === urlKey;
        return (
          <div className="inline-flex flex-nowrap items-center justify-end gap-1 whitespace-nowrap">
            {!r.active ? (
              <Button
                size="sm"
                variant="outline"
                loading={activatingId === r.id}
                onClick={() => activateMut.mutate(r.id)}
                leftIcon={<CheckCircle2 className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />}
                className="h-7 px-2 text-xs"
              >
                设为当前版本
              </Button>
            ) : null}
            <Button
              size="sm"
              variant="ghost"
              onClick={() => triggerReplaceFile(r)}
              leftIcon={<Upload className="h-3.5 w-3.5" />}
              className="h-7 px-2 text-xs"
              title="上传新文件替换当前版本的安装包"
            >
              替换安装包
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onClick={() => openEditModal(r)}
              leftIcon={<Edit3 className="h-3.5 w-3.5" />}
              className="h-7 px-2 text-xs"
            >
              编辑配置
            </Button>
            <Button
              size="sm"
              variant="ghost"
              disabled={!directUrl}
              onClick={() => handleCopyText(directUrl, urlKey, '已复制版本下载直链')}
              leftIcon={
                urlCopied ? (
                  <Check className="h-3.5 w-3.5 text-emerald-500" />
                ) : (
                  <Copy className="h-3.5 w-3.5" />
                )
              }
              className="h-7 px-2 text-xs"
              title={directUrl || '暂无可用下载链接'}
            >
              {urlCopied ? '已复制' : '复制直链'}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onClick={() => setDeleteTarget(r)}
              className="h-7 px-2 text-xs text-rose-600 hover:bg-rose-500/10 hover:text-rose-700 dark:text-rose-400 dark:hover:text-rose-300"
              leftIcon={<Trash2 className="h-3.5 w-3.5" />}
            >
              删除
            </Button>
          </div>
        );
      },
    },
  ];

  const endpointCards = [
    {
      key: 'ep-config',
      label: '远程配置 config.json',
      hint: '客户端启动时拉取的核心配置（含面板与更新列表）',
      url: data?.endpoints?.config_json_url ?? '',
      canOpen: true,
    },
    {
      key: 'ep-manifest',
      label: '版本清单 manifest.json',
      hint: '各平台当前生效版本的元信息、体积与 SHA-256 清单',
      url: data?.endpoints?.manifest_json_url ?? '',
      canOpen: true,
    },
    {
      key: 'ep-check',
      label: '检查更新 API (Mode B)',
      hint: '客户端按需查询 /api/v1/check-update 的接口基准地址',
      url: data?.endpoints?.check_update_base_url ?? '',
      canOpen: false,
    },
  ];

  return (
    <div className="space-y-6">
      {/* Hidden input for row-level Replace Installer File */}
      <input
        ref={replaceFileInputRef}
        type="file"
        accept={ACCEPTED_FILE_EXTENSIONS}
        className="hidden"
        onChange={handleReplaceFileSelected}
      />

      <ConsolePageHeader
        title="客户端更新与安装包管理"
        description="上传新版本安装包后将自动计算 SHA-256 校验值，实时同步远程 config.json、版本清单及客户端下载直链。"
        className="mb-1"
        actions={
          <>
            <Button
              size="sm"
              variant="outline"
              onClick={() => void releasesQuery.refetch()}
              leftIcon={
                <RefreshCw
                  className={`h-3.5 w-3.5 ${releasesQuery.isFetching ? 'animate-spin' : ''}`}
                />
              }
            >
              刷新
            </Button>
            <Button
              size="sm"
              onClick={() => openCreateModal('windows')}
              leftIcon={<UploadCloud className="h-4 w-4" />}
            >
              + 上传新版本安装包
            </Button>
          </>
        }
      />

      {/* 1. Active Platform Overview Cards (Windows / Android / macOS / Linux) */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        {OVERVIEW_PLATFORMS.map((platformKey) => {
          const meta = PLATFORM_MAP[platformKey];
          const Icon = meta.icon;
          const activeItem = activeByPlatform[platformKey];
          const stableUrl =
            activeItem?.stable_download_url || activeItem?.download_url || activeItem?.external_url || '';
          const copyUrlKey = `overview-url-${platformKey}`;
          const copyShaKey = `overview-sha-${platformKey}`;

          return (
            <Card key={platformKey} className="flex flex-col justify-between">
              <div className="p-4">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2.5">
                    <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-[var(--surface-subtle)] text-[var(--ink-primary)]">
                      <Icon className="h-4 w-4" />
                    </span>
                    <div>
                      <div className="text-sm font-semibold text-[var(--ink-primary)]">
                        {meta.label}
                      </div>
                      <div className="text-[11px] text-[var(--ink-muted)]">
                        {activeItem
                          ? activeItem.storage_mode === 'local'
                            ? '本地直链托管'
                            : '外部链接分发'
                          : '暂无生效版本'}
                      </div>
                    </div>
                  </div>
                  {activeItem ? (
                    <Badge variant="success" size="sm" dot>
                      生效中
                    </Badge>
                  ) : (
                    <Badge variant="neutral" size="sm">
                      未发布
                    </Badge>
                  )}
                </div>

                {activeItem ? (
                  <div className="mt-4 space-y-2.5">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-mono text-lg font-bold tracking-tight text-[var(--ink-primary)]">
                        {formatVersionDisplay(activeItem.version)}
                      </span>
                      {activeItem.force_update ? (
                        <Badge variant="warning" size="sm">
                          强制更新
                        </Badge>
                      ) : null}
                    </div>

                    <div className="grid grid-cols-2 gap-2 rounded-lg bg-[var(--surface-subtle)]/65 px-2.5 py-2 text-xs">
                      <div>
                        <div className="text-[10.5px] text-[var(--ink-muted)]">文件大小</div>
                        <div className="mt-0.5 font-mono font-medium text-[var(--ink-primary)] tabular-nums">
                          {activeItem.file_size > 0 ? formatBytes(activeItem.file_size) : '—'}
                        </div>
                      </div>
                      <div>
                        <div className="text-[10.5px] text-[var(--ink-muted)]">累计下载</div>
                        <div className="mt-0.5 font-mono font-medium text-[var(--ink-primary)] tabular-nums">
                          {(activeItem.download_count ?? 0).toLocaleString()} 次
                        </div>
                      </div>
                    </div>

                    {activeItem.sha256 ? (
                      <button
                        type="button"
                        onClick={() =>
                          handleCopyText(
                            activeItem.sha256,
                            copyShaKey,
                            `已复制 ${meta.label} 完整 SHA-256`,
                          )
                        }
                        title={`点击复制完整 SHA-256：${activeItem.sha256}`}
                        className="flex w-full items-center justify-between gap-2 rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] px-2.5 py-1.5 font-mono text-[11px] text-[var(--ink-secondary)] transition-colors hover:border-[var(--accent-primary)]/40 hover:text-[var(--accent-primary)] cursor-pointer"
                      >
                        <span className="truncate">SHA-256: {activeItem.sha256.slice(0, 14)}…</span>
                        {copiedKey === copyShaKey ? (
                          <Check className="h-3 w-3 shrink-0 text-emerald-500" />
                        ) : (
                          <Copy className="h-3 w-3 shrink-0" />
                        )}
                      </button>
                    ) : null}

                    {activeItem.storage_mode === 'local' && !activeItem.file_exists ? (
                      <div className="flex items-center gap-1.5 rounded-lg border border-rose-500/30 bg-rose-500/10 px-2.5 py-1.5 text-[11px] font-medium text-rose-700 dark:text-rose-300">
                        <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
                        <span>本地安装包文件缺失，请重新上传</span>
                      </div>
                    ) : null}
                  </div>
                ) : (
                  <div className="mt-4 flex flex-col items-start justify-between rounded-lg border border-dashed border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-3">
                    <p className="text-xs leading-relaxed text-[var(--ink-muted)]">
                      尚未上传或启用 {meta.label} 平台安装包。
                    </p>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => openCreateModal(platformKey)}
                      leftIcon={<Plus className="h-3.5 w-3.5" />}
                      className="mt-3 h-7 text-xs"
                    >
                      上传 {meta.label} 安装包
                    </Button>
                  </div>
                )}
              </div>

              {activeItem ? (
                <div className="flex items-center justify-between gap-1.5 border-t border-[var(--border-default)] bg-[var(--surface-subtle)]/30 px-3 py-2">
                  <div className="flex items-center gap-1">
                    {stableUrl ? (
                      <a
                        href={stableUrl}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs font-medium text-[var(--ink-secondary)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)]"
                      >
                        <Download className="h-3.5 w-3.5" />
                        下载
                      </a>
                    ) : null}
                    {stableUrl ? (
                      <button
                        type="button"
                        onClick={() =>
                          handleCopyText(
                            stableUrl,
                            copyUrlKey,
                            `已复制 ${meta.label} 稳定下载直链`,
                          )
                        }
                        className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs font-medium text-[var(--ink-secondary)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
                      >
                        {copiedKey === copyUrlKey ? (
                          <Check className="h-3.5 w-3.5 text-emerald-500" />
                        ) : (
                          <Copy className="h-3.5 w-3.5" />
                        )}
                        复制直链
                      </button>
                    ) : null}
                  </div>
                  <button
                    type="button"
                    onClick={() => openCreateModal(platformKey)}
                    className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs font-medium text-[var(--accent-primary)] transition-colors hover:bg-[var(--accent-soft)] cursor-pointer"
                  >
                    <UploadCloud className="h-3.5 w-3.5" />
                    发新版
                  </button>
                </div>
              ) : null}
            </Card>
          );
        })}
      </div>

      {/* 2. Public Update Endpoints Quick-Copy Bar */}
      <Card>
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--border-default)] px-5 py-3.5">
          <div className="flex items-center gap-2">
            <Globe className="h-4 w-4 text-[var(--accent-primary)]" />
            <span className="text-sm font-semibold text-[var(--ink-primary)]">
              公开更新与远程配置端点
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-2 text-[11px] text-[var(--ink-muted)]">
            {maxUploadBytes > 0 ? (
              <span className="inline-flex items-center gap-1 rounded-md border border-[var(--border-default)] bg-[var(--surface-subtle)]/60 px-2 py-0.5 font-mono">
                <UploadCloud className="h-3 w-3" />
                单包上限 {formatBytes(maxUploadBytes)}
              </span>
            ) : null}
            {data?.storage_dir ? (
              <span
                className="inline-flex max-w-[260px] items-center gap-1 truncate rounded-md border border-[var(--border-default)] bg-[var(--surface-subtle)]/60 px-2 py-0.5 font-mono"
                title={data.storage_dir}
              >
                <HardDrive className="h-3 w-3 shrink-0" />
                <span className="truncate">{data.storage_dir}</span>
              </span>
            ) : null}
          </div>
        </div>
        <div className="grid grid-cols-1 gap-3 p-4 lg:grid-cols-3">
          {endpointCards.map((ep) => {
            const isCopied = copiedKey === ep.key;
            return (
              <div
                key={ep.key}
                className="flex flex-col justify-between gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 p-3"
              >
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <div className="text-xs font-semibold text-[var(--ink-primary)]">
                      {ep.label}
                    </div>
                    <div className="mt-0.5 text-[11px] text-[var(--ink-muted)]">{ep.hint}</div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    {ep.canOpen && ep.url ? (
                      <a
                        href={ep.url}
                        target="_blank"
                        rel="noreferrer"
                        title="在新标签页查看"
                        className="flex h-7 w-7 items-center justify-center rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] transition-colors hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]"
                      >
                        <ExternalLink className="h-3.5 w-3.5" />
                      </a>
                    ) : null}
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={!ep.url}
                      onClick={() => handleCopyText(ep.url, ep.key, `已复制 ${ep.label}`)}
                      leftIcon={
                        isCopied ? (
                          <Check className="h-3.5 w-3.5 text-emerald-500" />
                        ) : (
                          <Copy className="h-3.5 w-3.5" />
                        )
                      }
                      className="h-7 px-2.5 text-xs"
                    >
                      {isCopied ? '已复制' : '复制'}
                    </Button>
                  </div>
                </div>
                <code
                  className="block truncate rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] px-2.5 py-1.5 font-mono text-[11.5px] text-[var(--ink-secondary)]"
                  title={ep.url}
                >
                  {ep.url || (releasesQuery.isLoading ? '加载中...' : '未生成')}
                </code>
              </div>
            );
          })}
        </div>
      </Card>

      {/* 3. Main View Switcher: Releases List vs Remote config.json Editor */}
      <Tabs
        variant="underline"
        value={activeTab}
        onChange={setActiveTab}
        items={[
          {
            key: 'releases',
            label: '安装包版本列表',
            icon: <FileArchive className="h-4 w-4" />,
            badge: items.length,
          },
          {
            key: 'config',
            label: '远程 config.json 配置与预览',
            icon: <Code2 className="h-4 w-4" />,
            badge: configDirty ? '未保存' : undefined,
          },
        ]}
      />

      {/* Tab 1: Releases Table */}
      {activeTab === 'releases' ? (
        <div className="space-y-4">
          {/* Platform Filter Pills */}
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-1.5">
              {[
                { key: 'all' as const, label: '全部' },
                ...PLATFORMS.map((p) => ({ key: p.key, label: p.label })),
              ].map((pill) => {
                const active = platformFilter === pill.key;
                const count = platformCounts[pill.key] ?? 0;
                return (
                  <button
                    key={pill.key}
                    type="button"
                    onClick={() => setPlatformFilter(pill.key)}
                    className={`inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium transition-colors cursor-pointer ${
                      active
                        ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                        : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]'
                    }`}
                  >
                    <span>{pill.label}</span>
                    <span
                      className={`rounded-full px-1.5 py-0.2 text-[10.5px] tabular-nums ${
                        active
                          ? 'bg-[var(--accent-primary)]/15 text-[var(--accent-primary)]'
                          : 'bg-[var(--surface-subtle)] text-[var(--ink-muted)]'
                      }`}
                    >
                      {count}
                    </span>
                  </button>
                );
              })}
            </div>
          </div>

          <DataTable
            data={filteredReleases}
            columns={columns}
            rowKey={(r) => r.id}
            loading={releasesQuery.isLoading}
            searchable
            searchValue={searchQuery}
            onSearchChange={setSearchQuery}
            searchPlaceholder="按版本号、文件名、更新说明或 SHA-256 搜索..."
            emptyTitle="暂无客户端安装包记录"
            emptyDescription={
              platformFilter !== 'all' || searchQuery.trim()
                ? '当前筛选条件下没有匹配的版本，可切换平台筛选或上传新版本。'
                : '上传首个安装包后，系统将自动生成校验值并更新客户端远程配置。'
            }
            emptyAction={
              <Button
                size="sm"
                onClick={() =>
                  openCreateModal(platformFilter === 'all' ? 'windows' : platformFilter)
                }
                leftIcon={<UploadCloud className="h-3.5 w-3.5" />}
              >
                + 上传新版本安装包
              </Button>
            }
          />
        </div>
      ) : null}

      {/* Tab 2: Remote config.json Visual Config & Live Preview */}
      {activeTab === 'config' ? (
        <div className="grid grid-cols-1 gap-6 xl:grid-cols-12">
          {/* Left: Visual Editor */}
          <div className="space-y-5 xl:col-span-7">
            <Card>
              <CardHeader>
                <div>
                  <CardTitle>远程 config.json 可视化配置</CardTitle>
                  <CardDescription>
                    统一维护客户端远程配置中的面板类型、主面板节点列表、在线客服与下载源站；下方各平台更新列表（update）由当前生效安装包自动生成。
                  </CardDescription>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  {configDirty ? (
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={saveConfigMut.isPending}
                      onClick={handleResetClientConfig}
                      leftIcon={<RotateCcw className="h-3.5 w-3.5" />}
                    >
                      还原
                    </Button>
                  ) : null}
                  <Button
                    size="sm"
                    loading={saveConfigMut.isPending}
                    disabled={!extraJsonCheck.valid}
                    onClick={handleSaveClientConfig}
                    leftIcon={<Save className="h-3.5 w-3.5" />}
                  >
                    保存配置
                  </Button>
                </div>
              </CardHeader>

              <CardContent className="space-y-6">
                {/* Core Settings */}
                <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                  <Input
                    label="面板类型 (panelType)"
                    value={configDraft.panel_type}
                    onChange={(e) =>
                      updateConfigDraft((prev) => ({ ...prev, panel_type: e.target.value }))
                    }
                    placeholder="读取后端当前配置的面板协议标识"
                    hint="客户端配置校验必需的顶层 panelType 字段"
                    className="font-mono text-xs"
                  />
                  <Input
                    label="自定义下载源站域名 (download_base_url)"
                    value={configDraft.download_base_url}
                    onChange={(e) =>
                      updateConfigDraft((prev) => ({
                        ...prev,
                        download_base_url: e.target.value,
                      }))
                    }
                    placeholder="留空默认使用站点主地址，如 https://dl.example.com:7001"
                    hint="留空自动使用系统设置中的站点主地址；填写时请勿带末尾斜杠"
                    className="font-mono text-xs"
                  />
                </div>

                {/* Main Panel Nodes (panels.mihomo) */}
                <div className="space-y-3 border-t border-[var(--border-default)] pt-5">
                  <div className="flex items-center justify-between gap-2">
                    <div>
                      <div className="flex items-center gap-1.5 text-sm font-semibold text-[var(--ink-primary)]">
                        <Server className="h-4 w-4 text-[var(--accent-primary)]" />
                        <span>主面板节点列表 (panels.mihomo)</span>
                      </div>
                      <p className="mt-0.5 text-xs text-[var(--ink-muted)]">
                        客户端登录与订阅接口所使用的主面板及备用面板地址列表。
                      </p>
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={addMihomoPanel}
                      leftIcon={<Plus className="h-3.5 w-3.5" />}
                    >
                      添加节点
                    </Button>
                  </div>

                  {mihomoPanels.length === 0 ? (
                    <div className="rounded-xl border border-dashed border-[var(--border-default)] bg-[var(--surface-subtle)]/35 px-4 py-5 text-center text-xs text-[var(--ink-muted)]">
                      暂未配置主面板节点，点击右上角「添加节点」增加面板地址。
                    </div>
                  ) : (
                    <div className="space-y-2.5">
                      {mihomoPanels.map((panel, idx) => (
                        <div
                          key={`panel-${idx}`}
                          className="grid grid-cols-1 items-end gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-3 sm:grid-cols-12"
                        >
                          <div className="sm:col-span-7">
                            <Input
                              label={idx === 0 ? '面板地址 (URL)' : undefined}
                              value={panel.url}
                              onChange={(e) => updateMihomoPanel(idx, 'url', e.target.value)}
                              placeholder="https://panel.example.com:7001"
                              className="font-mono text-xs"
                            />
                          </div>
                          <div className="sm:col-span-4">
                            <Input
                              label={idx === 0 ? '描述 (description)' : undefined}
                              value={panel.description}
                              onChange={(e) =>
                                updateMihomoPanel(idx, 'description', e.target.value)
                              }
                              placeholder="主面板"
                            />
                          </div>
                          <div className="flex justify-end sm:col-span-1">
                            <Button
                              size="icon"
                              variant="ghost"
                              title="移除该节点"
                              onClick={() => removeMihomoPanel(idx)}
                              className="h-10 w-10 text-rose-600 hover:bg-rose-500/10 dark:text-rose-400"
                            >
                              <Trash2 className="h-4 w-4" />
                            </Button>
                          </div>
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                {/* Online Support (onlineSupport) */}
                <div className="space-y-3 border-t border-[var(--border-default)] pt-5">
                  <div className="flex items-center justify-between gap-2">
                    <div>
                      <div className="flex items-center gap-1.5 text-sm font-semibold text-[var(--ink-primary)]">
                        <Link2 className="h-4 w-4 text-[var(--accent-primary)]" />
                        <span>在线客服配置 (onlineSupport)</span>
                      </div>
                      <p className="mt-0.5 text-xs text-[var(--ink-muted)]">
                        配置客户端内嵌工单或在线客服系统的入口地址与通信端点。
                      </p>
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={addSupportItem}
                      leftIcon={<Plus className="h-3.5 w-3.5" />}
                    >
                      添加客服
                    </Button>
                  </div>

                  {configDraft.online_support.length === 0 ? (
                    <div className="rounded-xl border border-dashed border-[var(--border-default)] bg-[var(--surface-subtle)]/35 px-4 py-5 text-center text-xs text-[var(--ink-muted)]">
                      暂未配置在线客服入口，需要时可点击「添加客服」。
                    </div>
                  ) : (
                    <div className="space-y-3">
                      {configDraft.online_support.map((item, idx) => (
                        <div
                          key={`support-${idx}`}
                          className="space-y-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-3.5"
                        >
                          <div className="flex items-center justify-between">
                            <span className="text-xs font-semibold text-[var(--ink-secondary)]">
                              客服入口 #{idx + 1}
                            </span>
                            <Button
                              size="sm"
                              variant="ghost"
                              onClick={() => removeSupportItem(idx)}
                              leftIcon={<Trash2 className="h-3.5 w-3.5" />}
                              className="h-7 px-2 text-xs text-rose-600 hover:bg-rose-500/10 dark:text-rose-400"
                            >
                              移除
                            </Button>
                          </div>
                          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                            <Input
                              label="客服地址 (url)"
                              value={item.url}
                              onChange={(e) => updateSupportItem(idx, 'url', e.target.value)}
                              placeholder="https://panel.example.com:7001"
                              className="font-mono text-xs"
                            />
                            <Input
                              label="显示名称 (description)"
                              value={item.description}
                              onChange={(e) =>
                                updateSupportItem(idx, 'description', e.target.value)
                              }
                              placeholder="在线客服"
                            />
                            <Input
                              label="API 基准地址 (apiBaseUrl)"
                              value={item.apiBaseUrl ?? ''}
                              onChange={(e) =>
                                updateSupportItem(idx, 'apiBaseUrl', e.target.value)
                              }
                              placeholder="留空自动使用客服地址"
                              hint="留空将在预览与保存时自动继承客服地址"
                              className="font-mono text-xs"
                            />
                            <Input
                              label="WebSocket 地址 (wsBaseUrl)"
                              value={item.wsBaseUrl ?? ''}
                              onChange={(e) =>
                                updateSupportItem(idx, 'wsBaseUrl', e.target.value)
                              }
                              placeholder="留空自动转换 wss:// 或 ws://"
                              hint="留空将自动从 API 地址派生 ws(s):// 地址"
                              className="font-mono text-xs"
                            />
                          </div>
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                {/* Optional Extra JSON */}
                <div className="space-y-2 border-t border-[var(--border-default)] pt-5">
                  <Textarea
                    label="扩展 JSON 字段 (extra_json，可选)"
                    rows={5}
                    value={configDraft.extra_json}
                    error={extraJsonCheck.valid ? undefined : extraJsonCheck.error}
                    hint='可填写额外顶层配置对象（例如 {"dns": {...}}），保存后将自动合并至最终输出的 config.json。'
                    onChange={(e) =>
                      updateConfigDraft((prev) => ({ ...prev, extra_json: e.target.value }))
                    }
                    placeholder={'{\n  "dns": {}\n}'}
                    className="font-mono text-xs"
                  />
                </div>
              </CardContent>
            </Card>
          </div>

          {/* Right: Live JSON Preview + Collapsible Nginx Snippet */}
          <div className="space-y-5 xl:col-span-5">
            <Card className="xl:sticky xl:top-20">
              <CardHeader>
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <CardTitle>实时 config.json 预览</CardTitle>
                    {configDirty ? (
                      <Badge variant="warning" size="sm">
                        未保存预览
                      </Badge>
                    ) : (
                      <Badge variant="success" size="sm">
                        已同步
                      </Badge>
                    )}
                  </div>
                  <CardDescription>
                    已自动合成当前生效平台的 update[] 列表，保存后客户端即可实时拉取。
                  </CardDescription>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    handleCopyText(livePreviewJsonText, 'preview-json', '已复制 config.json 内容')
                  }
                  leftIcon={
                    copiedKey === 'preview-json' ? (
                      <Check className="h-3.5 w-3.5 text-emerald-500" />
                    ) : (
                      <Copy className="h-3.5 w-3.5" />
                    )
                  }
                >
                  {copiedKey === 'preview-json' ? '已复制' : '复制 JSON'}
                </Button>
              </CardHeader>

              <CardContent className="space-y-3.5">
                {/* Schema Validation Pill */}
                {previewValidationWarnings.length === 0 ? (
                  <div className="flex items-center gap-2 rounded-lg border border-emerald-500/25 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-700 dark:text-emerald-300">
                    <ShieldCheck className="h-4 w-4 shrink-0" />
                    <span>格式校验通过：已包含有效 panelType 与合法的 update[] 字段。</span>
                  </div>
                ) : (
                  <div className="space-y-1 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-200">
                    <div className="flex items-center gap-1.5 font-semibold">
                      <ShieldAlert className="h-4 w-4 shrink-0" />
                      <span>配置校验提醒</span>
                    </div>
                    <ul className="list-disc space-y-0.5 pl-5">
                      {previewValidationWarnings.map((w) => (
                        <li key={w}>{w}</li>
                      ))}
                    </ul>
                  </div>
                )}

                <pre className="max-h-[440px] overflow-auto rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/75 p-3.5 font-mono text-[11.5px] leading-relaxed text-[var(--ink-primary)]">
                  <code>{livePreviewJsonText}</code>
                </pre>

                {/* Collapsible Nginx Proxy Snippet */}
                <div className="overflow-hidden rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35">
                  <button
                    type="button"
                    onClick={() => setNginxOpen((prev) => !prev)}
                    className="flex w-full items-center justify-between gap-2 px-3.5 py-2.5 text-left text-xs font-semibold text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)]/70 cursor-pointer"
                  >
                    <span className="inline-flex items-center gap-2">
                      <Terminal className="h-3.5 w-3.5 text-[var(--accent-primary)]" />
                      <span>Nginx 端口反代参考（将 :7002/config.json 转发至此接口）</span>
                    </span>
                    {nginxOpen ? (
                      <ChevronDown className="h-4 w-4 shrink-0 text-[var(--ink-muted)]" />
                    ) : (
                      <ChevronRight className="h-4 w-4 shrink-0 text-[var(--ink-muted)]" />
                    )}
                  </button>
                  {nginxOpen ? (
                    <div className="space-y-2 border-t border-[var(--border-default)] p-3">
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-[11px] text-[var(--ink-muted)]">
                          替换原有静态文件 alias 后，后台每次发布新版均会实时生效。
                        </span>
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() =>
                            handleCopyText(nginxSnippet, 'nginx-snippet', '已复制 Nginx 反代配置')
                          }
                          leftIcon={
                            copiedKey === 'nginx-snippet' ? (
                              <Check className="h-3 w-3 text-emerald-500" />
                            ) : (
                              <Copy className="h-3 w-3" />
                            )
                          }
                          className="h-7 px-2 text-xs"
                        >
                          {copiedKey === 'nginx-snippet' ? '已复制' : '复制片段'}
                        </Button>
                      </div>
                      <pre className="max-h-64 overflow-auto rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] p-3 font-mono text-[11px] leading-relaxed text-[var(--ink-secondary)]">
                        <code>{nginxSnippet}</code>
                      </pre>
                    </div>
                  ) : null}
                </div>
              </CardContent>
            </Card>
          </div>
        </div>
      ) : null}

      {/* Upload / Create / Edit Release Modal */}
      <Modal
        open={modalOpen}
        onClose={closeReleaseModal}
        closeOnBackdrop={!isSubmittingModal}
        hideCloseButton={isSubmittingModal}
        size="lg"
        title={
          editingRelease
            ? `编辑版本配置 · ${PLATFORM_MAP[editingRelease.platform]?.label ?? editingRelease.platform} ${formatVersionDisplay(editingRelease.version)}`
            : '上传新版本安装包'
        }
        description={
          editingRelease
            ? '修改版本元数据、更新日志与发布策略。如需替换已上传的二进制文件，请使用列表中的「替换安装包」。'
            : '拖入安装包文件后将自动解析平台与版本号；支持 30–200MB 大体积安装包流式上传。'
        }
        footer={
          isSubmittingModal && uploadProgress ? (
            <Button
              variant="danger"
              onClick={() => uploadAbortRef.current?.abort()}
              leftIcon={<X className="h-3.5 w-3.5" />}
            >
              取消上传
            </Button>
          ) : (
            <>
              <Button variant="outline" onClick={closeReleaseModal} disabled={isSubmittingModal}>
                取消
              </Button>
              <Button
                loading={isSubmittingModal}
                onClick={() => void handleSubmitRelease()}
                leftIcon={
                  editingRelease ? (
                    <Save className="h-3.5 w-3.5" />
                  ) : (
                    <UploadCloud className="h-3.5 w-3.5" />
                  )
                }
              >
                {editingRelease
                  ? '保存修改'
                  : form.storage_mode === 'local'
                    ? '开始上传并发布'
                    : '创建外链版本'}
              </Button>
            </>
          )
        }
      >
        <div className="space-y-5">
          {/* Storage Mode Toggle */}
          <div className="space-y-1.5">
            <label className="block text-[13px] font-medium text-[var(--ink-primary)]">
              安装包托管方式
            </label>
            <div className="grid grid-cols-2 gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)] p-1">
              {(
                [
                  {
                    value: 'local' as AppReleaseStorageMode,
                    label: '本地上传安装包',
                    desc: '自动托管直链并计算 SHA-256',
                    icon: UploadCloud,
                  },
                  {
                    value: 'external' as AppReleaseStorageMode,
                    label: '外部直链 URL',
                    desc: '指向对象存储或独立文件服务',
                    icon: Link2,
                  },
                ] as const
              ).map((opt) => {
                const Icon = opt.icon;
                const active = form.storage_mode === opt.value;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    disabled={isSubmittingModal}
                    onClick={() => {
                      setForm((prev) => ({ ...prev, storage_mode: opt.value }));
                      setFormErrors((prev) => {
                        const next = { ...prev };
                        delete next.file;
                        delete next.external_url;
                        return next;
                      });
                    }}
                    className={`flex items-center gap-2.5 rounded-lg px-3 py-2 text-left transition-all cursor-pointer disabled:cursor-not-allowed disabled:opacity-60 ${
                      active
                        ? 'border border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-primary)] shadow-xs'
                        : 'border border-transparent text-[var(--ink-secondary)] hover:text-[var(--ink-primary)]'
                    }`}
                  >
                    <Icon
                      className={`h-4 w-4 shrink-0 ${
                        active ? 'text-[var(--accent-primary)]' : 'text-[var(--ink-muted)]'
                      }`}
                    />
                    <div className="min-w-0">
                      <div className="truncate text-xs font-semibold">{opt.label}</div>
                      <div className="truncate text-[10.5px] text-[var(--ink-muted)]">
                        {opt.desc}
                      </div>
                    </div>
                  </button>
                );
              })}
            </div>
          </div>

          {/* Drag-and-Drop File Zone (Create + Local) */}
          {!editingRelease && form.storage_mode === 'local' ? (
            <div className="space-y-2">
              <input
                ref={modalFileInputRef}
                type="file"
                accept={ACCEPTED_FILE_EXTENSIONS}
                className="hidden"
                onChange={handleFileInputChange}
              />
              <div
                onDragEnter={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  if (!isSubmittingModal) setDragActive(true);
                }}
                onDragOver={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  if (!isSubmittingModal) setDragActive(true);
                }}
                onDragLeave={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  setDragActive(false);
                }}
                onDrop={handleDropZoneDrop}
                onClick={() => {
                  if (!isSubmittingModal) modalFileInputRef.current?.click();
                }}
                className={`flex flex-col items-center justify-center rounded-xl border-2 border-dashed px-5 py-6 text-center transition-all ${
                  isSubmittingModal ? 'cursor-not-allowed opacity-70' : 'cursor-pointer'
                } ${
                  dragActive
                    ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)]/50'
                    : formErrors.file
                      ? 'border-[var(--status-err)] bg-rose-500/5'
                      : 'border-[var(--border-default)] bg-[var(--surface-subtle)]/35 hover:border-[var(--accent-primary)]/50 hover:bg-[var(--surface-subtle)]/65'
                }`}
              >
                {selectedFile ? (
                  <div className="flex w-full items-center justify-between gap-3 text-left">
                    <div className="flex min-w-0 items-center gap-3">
                      <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-[var(--accent-soft)] text-[var(--accent-primary)]">
                        <FileArchive className="h-5 w-5" />
                      </span>
                      <div className="min-w-0">
                        <div className="truncate font-mono text-sm font-semibold text-[var(--ink-primary)]">
                          {selectedFile.name}
                        </div>
                        <div className="mt-0.5 text-xs text-[var(--ink-muted)] tabular-nums">
                          {formatBytes(selectedFile.size)} · 点击可重新选择文件
                        </div>
                      </div>
                    </div>
                    {!isSubmittingModal ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={(e) => {
                          e.stopPropagation();
                          setSelectedFile(null);
                          setAutoFillHint(null);
                        }}
                        className="shrink-0 text-xs text-[var(--ink-muted)] hover:text-rose-600"
                      >
                        移除
                      </Button>
                    ) : null}
                  </div>
                ) : (
                  <>
                    <span className="flex h-11 w-11 items-center justify-center rounded-xl bg-[var(--accent-soft)] text-[var(--accent-primary)]">
                      <UploadCloud className="h-5 w-5" />
                    </span>
                    <div className="mt-3 text-sm font-medium text-[var(--ink-primary)]">
                      拖拽安装包到此处，或点击选择本地文件
                    </div>
                    <p className="mt-1 text-xs text-[var(--ink-muted)]">
                      支持 .exe / .apk / .dmg / .pkg / .msix / .AppImage / .deb / .rpm / .zip / .tar.gz / .ipa
                      {maxUploadBytes > 0 ? ` · 单包上限 ${formatBytes(maxUploadBytes)}` : ''}
                    </p>
                  </>
                )}
              </div>
              {formErrors.file ? (
                <p className="text-xs text-[var(--status-err)]">{formErrors.file}</p>
              ) : null}
              {autoFillHint ? (
                <div className="flex items-center gap-1.5 rounded-lg border border-[var(--accent-primary)]/20 bg-[var(--accent-soft)]/45 px-3 py-1.5 text-xs text-[var(--accent-primary)]">
                  <Sparkles className="h-3.5 w-3.5 shrink-0" />
                  <span>{autoFillHint}</span>
                </div>
              ) : null}
            </div>
          ) : null}

          {/* Editing local release info notice */}
          {editingRelease && form.storage_mode === 'local' ? (
            <div className="flex items-center justify-between gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/45 px-3.5 py-2.5 text-xs">
              <div className="min-w-0">
                <div className="font-medium text-[var(--ink-primary)]">
                  当前托管文件：
                  <span className="ml-1 font-mono">{editingRelease.file_name || '暂无'}</span>
                </div>
                <div className="mt-0.5 text-[var(--ink-muted)]">
                  {editingRelease.file_size > 0 ? formatBytes(editingRelease.file_size) : '大小未知'}
                  {editingRelease.sha256 ? ` · SHA256 ${editingRelease.sha256.slice(0, 16)}…` : ''}
                </div>
              </div>
              <Badge variant={editingRelease.file_exists ? 'success' : 'danger'} size="sm">
                {editingRelease.file_exists ? '文件正常' : '文件缺失'}
              </Badge>
            </div>
          ) : null}

          {/* External URL inputs */}
          {form.storage_mode === 'external' ? (
            <div className="space-y-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <label className="text-[13px] font-medium text-[var(--ink-primary)]">
                    外部下载直链 URL <span className="text-[var(--status-err)]">*</span>
                  </label>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={!form.external_url.trim() || isSubmittingModal}
                    onClick={handleAutoFillFromExternalUrl}
                    leftIcon={<Sparkles className="h-3 w-3" />}
                    className="h-6 px-2 text-xs text-[var(--accent-primary)]"
                  >
                    从链接识别版本
                  </Button>
                </div>
                <Input
                  value={form.external_url}
                  disabled={isSubmittingModal}
                  error={formErrors.external_url}
                  onChange={(e) => {
                    setForm((prev) => ({ ...prev, external_url: e.target.value }));
                    if (formErrors.external_url) {
                      setFormErrors((prev) => {
                        const next = { ...prev };
                        delete next.external_url;
                        return next;
                      });
                    }
                  }}
                  placeholder="https://dl.example.com/releases/app-4.0.20-windows-amd64-setup.exe"
                  className="font-mono text-xs"
                />
              </div>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Input
                  label="SHA-256 校验值（可选）"
                  value={form.sha256}
                  disabled={isSubmittingModal}
                  error={formErrors.sha256}
                  onChange={(e) => setForm((prev) => ({ ...prev, sha256: e.target.value }))}
                  placeholder="64 位十六进制 SHA-256"
                  className="font-mono text-xs"
                />
                <Input
                  label="文件大小（字节，可选）"
                  type="number"
                  min={0}
                  value={form.file_size}
                  disabled={isSubmittingModal}
                  error={formErrors.file_size}
                  onChange={(e) => setForm((prev) => ({ ...prev, file_size: e.target.value }))}
                  placeholder="例如 30985437"
                  className="font-mono text-xs"
                />
              </div>
            </div>
          ) : null}

          {/* Core Metadata Fields */}
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <Select
              label="目标平台"
              required
              disabled={isSubmittingModal}
              value={form.platform}
              onChange={(e) => {
                const nextPlatform = e.target.value as AppReleasePlatform;
                setForm((prev) => ({
                  ...prev,
                  platform: nextPlatform,
                  description:
                    !prev.description.trim() || DEFAULT_DESCRIPTIONS.has(prev.description.trim())
                      ? PLATFORM_MAP[nextPlatform].defaultDescription
                      : prev.description,
                }));
              }}
              options={PLATFORMS.map((p) => ({ value: p.key, label: p.label }))}
            />
            <Input
              label="版本号"
              required
              disabled={isSubmittingModal}
              value={form.version}
              error={formErrors.version}
              onChange={(e) => {
                setForm((prev) => ({ ...prev, version: e.target.value }));
                if (formErrors.version) {
                  setFormErrors((prev) => {
                    const next = { ...prev };
                    delete next.version;
                    return next;
                  });
                }
              }}
              placeholder="例如 4.0.20 或 4.0.20+2026122503"
              className="font-mono text-xs"
            />
          </div>

          <Input
            label="版本描述 (description)"
            required
            disabled={isSubmittingModal}
            value={form.description}
            error={formErrors.description}
            onChange={(e) => {
              setForm((prev) => ({ ...prev, description: e.target.value }));
              if (formErrors.description) {
                setFormErrors((prev) => {
                  const next = { ...prev };
                  delete next.description;
                  return next;
                });
              }
            }}
            placeholder="例如 Windows 安装包"
            hint="客户端远程配置校验器要求每条更新记录必须包含非空 description 字段"
          />

          <Textarea
            label="更新日志 (releaseNotes)"
            rows={4}
            disabled={isSubmittingModal}
            value={form.release_notes}
            onChange={(e) => setForm((prev) => ({ ...prev, release_notes: e.target.value }))}
            placeholder="描述本次版本的新增功能、性能优化及问题修复，将展示在客户端更新弹窗中..."
          />

          {/* Policy Toggles */}
          <div className="space-y-3.5 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
            <Switch
              checked={form.active}
              disabled={isSubmittingModal}
              onChange={(v) => setForm((prev) => ({ ...prev, active: v }))}
              label="立即发布为当前生效版本"
              description="开启后将自动替换同平台旧版本，并立即写入远程 config.json"
            />
            <Switch
              checked={form.force_update}
              disabled={isSubmittingModal}
              onChange={(v) => setForm((prev) => ({ ...prev, force_update: v }))}
              label="启用强制更新 (forceUpdate)"
              description="旧版本客户端检测到此版本时将提示必须升级后才可继续使用"
            />
            <Switch
              checked={form.direct_download}
              disabled={isSubmittingModal}
              onChange={(v) => setForm((prev) => ({ ...prev, direct_download: v }))}
              label="直链下载模式 (directDownload)"
              description="开启后客户端直接通过 config.json 中的直链下载安装包（推荐）"
            />
          </div>

          {/* Real-time Upload Progress Bar */}
          {uploadProgress ? (
            <div className="space-y-2 rounded-xl border border-[var(--accent-primary)]/30 bg-[var(--accent-soft)]/40 p-4">
              <div className="flex items-center justify-between gap-2 text-xs">
                <span className="flex min-w-0 items-center gap-2 font-medium text-[var(--ink-primary)]">
                  <Spinner size="xs" className="text-[var(--accent-primary)]" />
                  <span className="truncate">
                    {uploadProgress.pct >= 100
                      ? '文件传输完成，服务器正在计算 SHA-256 并落盘...'
                      : `正在上传 ${uploadProgress.fileName}`}
                  </span>
                </span>
                <span className="shrink-0 font-mono font-semibold text-[var(--accent-primary)] tabular-nums">
                  {uploadProgress.pct}%
                </span>
              </div>
              <div className="h-2 w-full overflow-hidden rounded-full bg-[var(--border-default)]">
                <div
                  className="h-full rounded-full bg-[var(--accent-primary)] transition-all duration-150"
                  style={{ width: `${Math.min(100, Math.max(2, uploadProgress.pct))}%` }}
                />
              </div>
              <div className="flex items-center justify-between text-[11px] text-[var(--ink-muted)] tabular-nums">
                <span>
                  已上传 {formatBytes(uploadProgress.loaded)} / {formatBytes(uploadProgress.total)}
                </span>
                <span>请勿关闭当前窗口</span>
              </div>
            </div>
          ) : null}
        </div>
      </Modal>

      {/* Replace File Progress Modal */}
      <Modal
        open={Boolean(replaceProgress)}
        onClose={() => undefined}
        closeOnBackdrop={false}
        hideCloseButton
        size="sm"
        title="正在替换安装包文件"
        description={
          replaceTarget
            ? `${PLATFORM_MAP[replaceTarget.platform]?.label ?? replaceTarget.platform} ${formatVersionDisplay(replaceTarget.version)}`
            : undefined
        }
        footer={
          <Button
            variant="danger"
            size="sm"
            onClick={() => replaceAbortRef.current?.abort()}
            leftIcon={<X className="h-3.5 w-3.5" />}
          >
            取消上传
          </Button>
        }
      >
        {replaceProgress ? (
          <div className="space-y-3">
            <div className="flex items-center justify-between gap-2 text-xs">
              <span className="flex min-w-0 items-center gap-2 font-medium text-[var(--ink-primary)]">
                <Spinner size="xs" className="text-[var(--accent-primary)]" />
                <span className="truncate">{replaceProgress.fileName}</span>
              </span>
              <span className="shrink-0 font-mono font-semibold text-[var(--accent-primary)] tabular-nums">
                {replaceProgress.pct}%
              </span>
            </div>
            <div className="h-2 w-full overflow-hidden rounded-full bg-[var(--border-default)]">
              <div
                className="h-full rounded-full bg-[var(--accent-primary)] transition-all duration-150"
                style={{ width: `${Math.min(100, Math.max(2, replaceProgress.pct))}%` }}
              />
            </div>
            <div className="flex items-center justify-between text-[11px] text-[var(--ink-muted)] tabular-nums">
              <span>
                {formatBytes(replaceProgress.loaded)} / {formatBytes(replaceProgress.total)}
              </span>
              <span>
                {replaceProgress.pct >= 100 ? '服务器校验 SHA-256 中...' : '流式上传中'}
              </span>
            </div>
          </div>
        ) : null}
      </Modal>

      {/* Delete Confirm Dialog */}
      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) deleteMut.mutate(deleteTarget.id);
        }}
        variant="danger"
        loading={deleteMut.isPending}
        title="确认删除该版本安装包？"
        description={
          deleteTarget ? (
            <div className="space-y-1.5">
              <p>
                即将删除{' '}
                <strong className="text-[var(--ink-primary)]">
                  {PLATFORM_MAP[deleteTarget.platform]?.label ?? deleteTarget.platform}{' '}
                  {formatVersionDisplay(deleteTarget.version)}
                </strong>
                {deleteTarget.storage_mode === 'local'
                  ? ' 及其在服务器磁盘中存储的安装包文件，此操作不可撤销。'
                  : ' 的版本记录，此操作不可撤销。'}
              </p>
              {deleteTarget.active ? (
                <p className="text-xs font-medium text-amber-700 dark:text-amber-300">
                  注意：该版本当前正在生效中，删除后远程 config.json 中将移除该平台的更新条目。
                </p>
              ) : null}
            </div>
          ) : undefined
        }
        confirmLabel="确认删除"
        cancelLabel="取消"
      />
    </div>
  );
}

export default ReleasesPage;
