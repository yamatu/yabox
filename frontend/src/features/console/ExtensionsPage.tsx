import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  BookOpen,
  Check,
  Copy,
  Eye,
  Palette,
  Plug,
  RefreshCw,
  Save,
  Settings2,
  ShieldCheck,
  Upload,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  extensionAction,
  getAppearance,
  getExtensionConfig,
  getExtensions,
  getExtensionTypes,
  saveAppearance,
  saveExtensionConfig,
  uploadAppearanceFavicon,
} from '@/api/console';
import { runtime } from '@/lib/runtime';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  Input,
  MarkdownView,
  Modal,
  Select,
  Spinner,
  Switch,
  Tabs,
  Textarea,
  copyToClipboard,
} from '@/components/ui';
import type { AppearanceConfigDTO, ExtensionPluginDTO } from '@/types/console';
import { ConsolePageHeader, generateRandomHex, showErrorToast } from './shared';
import {
  getExtensionAuthorLabel,
  getExtensionMetaCopy,
  getExtensionTypeLabel,
  getSchemaFieldCopy,
  useInfraT,
} from './consoleI18nInfra';

const ACCENT_SWATCHES = ['#4f46e5', '#0ea5e9', '#10b981', '#8b5cf6', '#f59e0b', '#e11d48', '#1e293b'];

function extractFaviconVersion(url: string | undefined): string {
  if (!url) return '';
  const queryIdx = url.indexOf('?');
  if (queryIdx < 0) return '';
  return new URLSearchParams(url.slice(queryIdx + 1)).get('v') ?? '';
}

function resolveFaviconSrc(rawUrl: string | undefined, version: string): string {
  const base = (rawUrl || '/favicon.svg').trim() || '/favicon.svg';
  const [path, query = ''] = base.split('?');
  const params = new URLSearchParams(query);
  if (version) {
    params.set('v', version);
  }
  const qs = params.toString();
  return qs ? `${path}?${qs}` : path;
}

function applyDocumentFavicon(href: string, contentType?: string): void {
  if (typeof document === 'undefined' || !href) return;
  const head = document.head;
  if (!head) return;

  const existing = head.querySelectorAll('link[rel="icon"], link[rel="shortcut icon"]');
  existing.forEach((node) => node.remove());

  const link = document.createElement('link');
  link.rel = 'icon';
  const mime = contentType?.split(';')[0]?.trim();
  if (mime) {
    link.type = mime;
  }
  link.href = href;
  head.appendChild(link);
}

export interface ExtensionsPageProps {
  defaultTab?: 'extensions' | 'appearance';
}

export function ExtensionsPage({ defaultTab = 'extensions' }: ExtensionsPageProps) {
  const { t } = useInfraT();
  const queryClient = useQueryClient();
  const [tab, setTab] = useState<'extensions' | 'appearance'>(defaultTab);
  useEffect(() => {
    setTab(defaultTab);
  }, [defaultTab]);

  // Extensions state
  const [typeFilter, setTypeFilter] = useState('all');
  const [statusFilter, setStatusFilter] = useState('all');
  const [search, setSearch] = useState('');
  const [configTarget, setConfigTarget] = useState<ExtensionPluginDTO | null>(null);
  const [configValues, setConfigValues] = useState<Record<string, unknown>>({});
  const [docsTarget, setDocsTarget] = useState<ExtensionPluginDTO | null>(null);
  const [uninstallTarget, setUninstallTarget] = useState<ExtensionPluginDTO | null>(null);

  // Appearance state
  const [brandTitle, setBrandTitle] = useState('');
  const [brandTagline, setBrandTagline] = useState('');
  const [logoUrl, setLogoUrl] = useState('');
  const [primaryColor, setPrimaryColor] = useState('#4f46e5');
  const [defaultTheme, setDefaultTheme] = useState<AppearanceConfigDTO['default_theme']>('system');
  const [bgUrl, setBgUrl] = useState('');
  const [customCss, setCustomCss] = useState('');
  const [faviconMode, setFaviconMode] = useState<'generated' | 'custom'>('generated');
  const [faviconVersion, setFaviconVersion] = useState('');
  const [faviconUrl, setFaviconUrl] = useState('/favicon.svg');
  const [previewMode, setPreviewMode] = useState<'light' | 'dark'>('light');
  const [copiedRuntimeKey, setCopiedRuntimeKey] = useState<string | null>(null);

  const hasExternalCssRef = /@import\s+|url\(\s*['"]?https?:\/\//i.test(customCss);

  const copyRuntimeToken = async (key: string, val: string) => {
    if (await copyToClipboard(val)) {
      setCopiedRuntimeKey(key);
      toast.success(t('appearance.stealthCopied', { val }));
      window.setTimeout(() => {
        setCopiedRuntimeKey((cur) => (cur === key ? null : cur));
      }, 1600);
    }
  };

  const extTypesQuery = useQuery({
    queryKey: ['console', 'ext-types'],
    queryFn: getExtensionTypes,
    enabled: tab === 'extensions',
  });

  const extensionsQuery = useQuery({
    queryKey: ['console', 'extensions', typeFilter, statusFilter, search],
    queryFn: () =>
      getExtensions({
        type: typeFilter === 'all' ? undefined : typeFilter,
        status: statusFilter === 'all' ? undefined : statusFilter,
        q: search.trim() || undefined,
      }),
    enabled: tab === 'extensions',
  });

  const extConfigQuery = useQuery({
    queryKey: ['console', 'ext-config', configTarget?.code],
    queryFn: () => getExtensionConfig(configTarget!.code),
    enabled: Boolean(configTarget),
  });

  useEffect(() => {
    if (extConfigQuery.data) {
      setConfigValues({ ...(extConfigQuery.data.config ?? {}) });
    }
  }, [extConfigQuery.data]);

  const appearanceQuery = useQuery({
    queryKey: ['console', 'appearance'],
    queryFn: getAppearance,
    enabled: tab === 'appearance',
  });

  useEffect(() => {
    const a = appearanceQuery.data;
    if (!a) return;
    setBrandTitle(a.brand_title ?? 'Portal');
    setBrandTagline(a.brand_tagline ?? '');
    setLogoUrl(a.logo_url ?? '');
    setPrimaryColor(a.primary_color || '#4f46e5');
    setDefaultTheme(a.default_theme ?? 'system');
    setBgUrl(a.background_url ?? '');
    setCustomCss(a.custom_css ?? '');
    setFaviconMode(a.favicon_mode ?? 'generated');
    const nextVersion = a.favicon_version || extractFaviconVersion(a.favicon_url);
    const nextUrl = resolveFaviconSrc(a.favicon_url, nextVersion);
    setFaviconVersion(nextVersion);
    setFaviconUrl(nextUrl);
    applyDocumentFavicon(nextUrl, a.favicon_content_type);
  }, [appearanceQuery.data]);

  const extActionMut = useMutation({
    mutationFn: ({
      code,
      action,
    }: {
      code: string;
      action: 'install' | 'uninstall' | 'enable' | 'disable';
    }) => extensionAction(code, action),
    onSuccess: (_res, vars) => {
      const actionLabel = t(`ext.action.${vars.action}` as const);
      toast.success(t('ext.toast.actionSuccess', { code: vars.code, action: actionLabel }));
      setUninstallTarget(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'extensions'] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const saveExtConfigMut = useMutation({
    mutationFn: () => saveExtensionConfig(configTarget!.code, configValues),
    onSuccess: () => {
      toast.success(t('ext.toast.configSaved'));
      setConfigTarget(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'extensions'] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const saveAppearanceMut = useMutation({
    mutationFn: () =>
      saveAppearance({
        brand_title: brandTitle.trim() || 'Portal',
        brand_tagline: brandTagline.trim(),
        logo_url: logoUrl.trim() || null,
        primary_color: primaryColor || null,
        default_theme: defaultTheme,
        background_url: bgUrl.trim() || null,
        custom_css: customCss.trim() || null,
        favicon_mode: faviconMode,
      }),
    onSuccess: (updated) => {
      toast.success(t('appearance.toast.saved'));
      if (updated.primary_color && typeof document !== 'undefined') {
        document.documentElement.style.setProperty('--accent-primary', updated.primary_color);
      }
      void queryClient.invalidateQueries({ queryKey: ['console', 'appearance'] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const regenFaviconMut = useMutation({
    mutationFn: () =>
      uploadAppearanceFavicon({
        action: 'regenerate',
        mode: 'generated',
        seed: generateRandomHex(16),
        regenerate: true,
      }),
    onSuccess: (res) => {
      const nextMode = res.mode ?? res.favicon_mode ?? 'generated';
      const nextVersion =
        res.version ||
        res.favicon_version ||
        extractFaviconVersion(res.favicon_url) ||
        String(Date.now());
      const nextUrl = resolveFaviconSrc(res.favicon_url, nextVersion);
      setFaviconMode(nextMode);
      setFaviconVersion(nextVersion);
      setFaviconUrl(nextUrl);
      applyDocumentFavicon(nextUrl, res.content_type);
      toast.success(t('appearance.toast.faviconRegen'));
      void queryClient.invalidateQueries({ queryKey: ['console', 'appearance'] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const uploadFaviconMut = useMutation({
    mutationFn: (file: File) => {
      const fd = new FormData();
      fd.append('favicon', file);
      return uploadAppearanceFavicon(fd);
    },
    onSuccess: (res) => {
      const nextMode = res.mode ?? res.favicon_mode ?? 'custom';
      const nextVersion =
        res.version ||
        res.favicon_version ||
        extractFaviconVersion(res.favicon_url) ||
        String(Date.now());
      const nextUrl = resolveFaviconSrc(res.favicon_url, nextVersion);
      setFaviconMode(nextMode);
      setFaviconVersion(nextVersion);
      setFaviconUrl(nextUrl);
      applyDocumentFavicon(nextUrl, res.content_type);
      toast.success(t('appearance.toast.faviconUploaded'));
      void queryClient.invalidateQueries({ queryKey: ['console', 'appearance'] });
    },
    onError: (e) => showErrorToast(e, t('appearance.toast.faviconFail')),
  });

  const configTargetMeta = configTarget
    ? getExtensionMetaCopy(
        t,
        configTarget.code,
        configTarget.name,
        configTarget.description,
        configTarget.readme,
      )
    : null;

  const docsTargetMeta = docsTarget
    ? getExtensionMetaCopy(
        t,
        docsTarget.code,
        docsTarget.name,
        docsTarget.description,
        docsTarget.readme,
      )
    : null;

  const uninstallTargetMeta = uninstallTarget
    ? getExtensionMetaCopy(
        t,
        uninstallTarget.code,
        uninstallTarget.name,
        uninstallTarget.description,
        uninstallTarget.readme,
      )
    : null;

  return (
    <div className="space-y-6">
      <ConsolePageHeader title={t('ext.title')} description={t('ext.description')} />

      <Tabs
        value={tab}
        onChange={setTab}
        variant="underline"
        items={[
          { key: 'extensions', label: t('ext.tab.extensions'), icon: <Plug className="h-4 w-4" /> },
          {
            key: 'appearance',
            label: t('ext.tab.appearance'),
            icon: <Palette className="h-4 w-4" />,
          },
        ]}
      />

      {/* TAB 1: Extensions */}
      {tab === 'extensions' ? (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <Tabs
              value={typeFilter}
              onChange={setTypeFilter}
              items={[
                { key: 'all', label: t('ext.type.all') },
                ...(
                  extTypesQuery.data ?? [
                    { key: 'feature', label: 'feature' },
                    { key: 'payment', label: 'payment' },
                  ]
                ).map((item) => ({
                  key: item.key,
                  label: getExtensionTypeLabel(t, item.key, item.label),
                })),
              ]}
            />
            <div className="flex flex-wrap items-center gap-2">
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder={t('ext.searchPlaceholder')}
                className="h-9 w-52 text-xs"
              />
              <Select
                value={statusFilter}
                onChange={(e) => setStatusFilter(e.target.value)}
                options={[
                  { value: 'all', label: t('ext.status.all') },
                  { value: 'installed', label: t('ext.status.installed') },
                  { value: 'available', label: t('ext.status.available') },
                ]}
                className="h-9 text-xs"
              />
            </div>
          </div>

          {extensionsQuery.isLoading ? (
            <div className="flex h-48 items-center justify-center">
              <Spinner size="lg" className="text-[var(--accent-primary)]" />
            </div>
          ) : (extensionsQuery.data ?? []).length === 0 ? (
            <Card>
              <CardContent className="flex flex-col items-center justify-center gap-3 py-12 text-center">
                <p className="text-sm text-[var(--ink-muted)]">{t('ext.empty')}</p>
                {(typeFilter !== 'all' || statusFilter !== 'all' || search.trim()) ? (
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      setTypeFilter('all');
                      setStatusFilter('all');
                      setSearch('');
                    }}
                  >
                    {t('ext.clearFilters')}
                  </Button>
                ) : null}
              </CardContent>
            </Card>
          ) : (
            <div className="space-y-3">
              <div className="flex items-center justify-between text-xs text-[var(--ink-muted)] tabular-nums">
                <span>
                  {t('ext.summaryInstalled', {
                    installed: (extensionsQuery.data ?? []).filter((e) => e.installed).length,
                    total: (extensionsQuery.data ?? []).length,
                    enabled: (extensionsQuery.data ?? []).filter((e) => e.enabled).length,
                  })}
                </span>
              </div>
              <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
                {(extensionsQuery.data ?? []).map((ext) => {
                  const meta = getExtensionMetaCopy(
                    t,
                    ext.code,
                    ext.name,
                    ext.description,
                    ext.readme,
                  );
                  return (
                    <Card
                      key={ext.code}
                      className="flex flex-col justify-between transition-colors hover:border-[var(--border-strong)]"
                    >
                    <CardHeader>
                      <div className="min-w-0 space-y-1.5">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <CardTitle className="text-sm">{meta.name}</CardTitle>
                          <Badge variant="neutral" size="sm" className="font-mono tabular-nums">
                            v{ext.version}
                          </Badge>
                          <Badge variant="info" size="sm">
                            {getExtensionTypeLabel(t, ext.type)}
                          </Badge>
                          {ext.is_protected ? (
                            <Badge variant="primary" size="sm">
                              {t('ext.builtin')}
                            </Badge>
                          ) : null}
                        </div>
                        {ext.author ? (
                          <CardDescription>
                            {t('ext.authorPrefix')}
                            {getExtensionAuthorLabel(t, ext.author)}
                          </CardDescription>
                        ) : null}
                      </div>
                      <Badge
                        variant={!ext.installed ? 'neutral' : ext.enabled ? 'success' : 'warning'}
                        size="sm"
                        dot
                      >
                        {!ext.installed
                          ? t('ext.state.notInstalled')
                          : ext.enabled
                            ? t('ext.state.enabled')
                            : t('ext.state.disabled')}
                      </Badge>
                    </CardHeader>
                    <CardContent className="flex flex-1 flex-col justify-between space-y-4">
                      <p className="text-xs leading-relaxed text-[var(--ink-secondary)]">
                        {meta.description}
                      </p>
                      <div className="flex flex-wrap items-center gap-1.5 border-t border-[var(--border-default)] pt-3">
                        {!ext.installed ? (
                          <Button
                            size="sm"
                            onClick={() =>
                              extActionMut.mutate({ code: ext.code, action: 'install' })
                            }
                          >
                            {t('ext.btn.install')}
                          </Button>
                        ) : (
                          <>
                            <Button
                              size="sm"
                              variant={ext.enabled ? 'outline' : 'primary'}
                              onClick={() =>
                                extActionMut.mutate({
                                  code: ext.code,
                                  action: ext.enabled ? 'disable' : 'enable',
                                })
                              }
                            >
                              {ext.enabled ? t('common.disable') : t('common.enable')}
                            </Button>
                            <Button
                              size="sm"
                              variant="outline"
                              onClick={() => setConfigTarget(ext)}
                              leftIcon={<Settings2 className="h-3.5 w-3.5" />}
                            >
                              {t('ext.btn.configure')}
                            </Button>
                            {!ext.is_protected ? (
                              <Button
                                size="sm"
                                variant="ghost"
                                onClick={() => setUninstallTarget(ext)}
                                className="text-rose-600"
                              >
                                {t('ext.btn.uninstall')}
                              </Button>
                            ) : null}
                          </>
                        )}
                        {meta.docs ? (
                          <Button
                            size="sm"
                            variant="ghost"
                            onClick={() => setDocsTarget(ext)}
                            leftIcon={<BookOpen className="h-3.5 w-3.5" />}
                          >
                            {t('ext.btn.docs')}
                          </Button>
                        ) : null}
                      </div>
                    </CardContent>
                    </Card>
                  );
                })}
              </div>
            </div>
          )}
        </div>
      ) : null}

      {/* TAB 2: Appearance & Stealth Branding */}
      {tab === 'appearance' ? (
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-12">
          <Card className="lg:col-span-8">
            <CardHeader>
              <div>
                <CardTitle>{t('appearance.brandTitleCard')}</CardTitle>
                <CardDescription>{t('appearance.brandTitleCardDesc')}</CardDescription>
              </div>
              <Button
                size="sm"
                loading={saveAppearanceMut.isPending}
                onClick={() => saveAppearanceMut.mutate()}
                leftIcon={<Save className="h-3.5 w-3.5" />}
              >
                {t('appearance.saveBranding')}
              </Button>
            </CardHeader>
            <CardContent className="space-y-5">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Input
                  label={t('appearance.brandTitle')}
                  value={brandTitle}
                  onChange={(e) => setBrandTitle(e.target.value)}
                  placeholder={t('appearance.brandTitlePlaceholder')}
                />
                <Input
                  label={t('appearance.brandTagline')}
                  value={brandTagline}
                  onChange={(e) => setBrandTagline(e.target.value)}
                  placeholder={t('appearance.brandTaglinePlaceholder')}
                />
                <Input
                  label={t('appearance.logoUrl')}
                  value={logoUrl}
                  onChange={(e) => setLogoUrl(e.target.value)}
                  placeholder="https://..."
                />
                <Select
                  label={t('appearance.defaultTheme')}
                  value={defaultTheme}
                  onChange={(e) =>
                    setDefaultTheme(e.target.value as AppearanceConfigDTO['default_theme'])
                  }
                  options={[
                    { value: 'system', label: t('appearance.themeSystem') },
                    { value: 'light', label: t('appearance.themeLight') },
                    { value: 'dark', label: t('appearance.themeDark') },
                  ]}
                />
              </div>

              {/* Primary Accent Color */}
              <div className="space-y-2">
                <div className="text-sm font-medium text-[var(--ink-primary)]">
                  {t('appearance.primaryColor')}
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <input
                    type="color"
                    value={primaryColor}
                    onChange={(e) => setPrimaryColor(e.target.value)}
                    className="h-9 w-12 cursor-pointer rounded-lg border border-[var(--border-default)] bg-transparent p-1"
                  />
                  <Input
                    value={primaryColor}
                    onChange={(e) => setPrimaryColor(e.target.value)}
                    className="h-9 w-28 font-mono text-xs"
                  />
                  <div className="flex items-center gap-1.5">
                    {ACCENT_SWATCHES.map((hex) => (
                      <button
                        key={hex}
                        type="button"
                        onClick={() => setPrimaryColor(hex)}
                        className={`h-7 w-7 rounded-full border-2 transition-transform cursor-pointer ${
                          primaryColor.toLowerCase() === hex
                            ? 'scale-110 border-[var(--ink-primary)]'
                            : 'border-transparent'
                        }`}
                        style={{ backgroundColor: hex }}
                        aria-label={t('appearance.selectColorAria', { hex })}
                      />
                    ))}
                  </div>
                </div>
              </div>

              <Input
                label={t('appearance.bgUrl')}
                value={bgUrl}
                onChange={(e) => setBgUrl(e.target.value)}
                placeholder="https://..."
              />

              <div className="space-y-2">
                <Textarea
                  label={t('appearance.customCss')}
                  hint={t('appearance.customCssHint')}
                  rows={5}
                  value={customCss}
                  onChange={(e) => setCustomCss(e.target.value)}
                  placeholder=":root { --accent-primary: #4f46e5; }"
                  className="font-mono text-xs"
                />
                {hasExternalCssRef ? (
                  <div className="flex items-start gap-2 rounded-lg border border-amber-500/35 bg-amber-500/10 px-3 py-2 text-xs leading-relaxed text-amber-900 dark:text-amber-200">
                    <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-amber-600 dark:text-amber-400" />
                    <span>{t('appearance.customCssExternalWarn')}</span>
                  </div>
                ) : null}
              </div>

              {/* Safe Live Brand & Accent Preview */}
              <div className="space-y-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--ink-primary)]">
                      <Eye className="h-3.5 w-3.5 text-[var(--accent-primary)]" />
                      <span>{t('appearance.preview.title')}</span>
                    </div>
                    <p className="mt-0.5 text-[11px] text-[var(--ink-muted)]">
                      {t('appearance.preview.desc')}
                    </p>
                  </div>
                  <div className="inline-flex rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] p-0.5 text-xs">
                    <button
                      type="button"
                      onClick={() => setPreviewMode('light')}
                      className={`rounded-md px-2.5 py-1 font-medium transition-colors cursor-pointer ${
                        previewMode === 'light'
                          ? 'bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                          : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
                      }`}
                    >
                      {t('appearance.preview.light')}
                    </button>
                    <button
                      type="button"
                      onClick={() => setPreviewMode('dark')}
                      className={`rounded-md px-2.5 py-1 font-medium transition-colors cursor-pointer ${
                        previewMode === 'dark'
                          ? 'bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                          : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
                      }`}
                    >
                      {t('appearance.preview.dark')}
                    </button>
                  </div>
                </div>

                <div
                  className={`rounded-xl border p-4 transition-colors ${
                    previewMode === 'dark'
                      ? 'border-zinc-800 bg-zinc-950 text-zinc-100'
                      : 'border-zinc-200 bg-white text-zinc-900'
                  }`}
                >
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex min-w-0 items-center gap-3">
                      <img
                        key={`preview-${faviconVersion || faviconUrl}-${logoUrl}`}
                        src={logoUrl.trim() || faviconUrl}
                        alt={brandTitle || 'Portal'}
                        className={`h-9 w-9 shrink-0 rounded-lg border object-contain p-1 ${
                          previewMode === 'dark'
                            ? 'border-zinc-800 bg-zinc-900'
                            : 'border-zinc-200 bg-zinc-50'
                        }`}
                      />
                      <div className="min-w-0">
                        <div className="truncate text-sm font-semibold">
                          {brandTitle.trim() || t('appearance.brandTitlePlaceholder')}
                        </div>
                        <div
                          className={`truncate text-xs ${
                            previewMode === 'dark' ? 'text-zinc-400' : 'text-zinc-500'
                          }`}
                        >
                          {brandTagline.trim() || t('appearance.brandTaglinePlaceholder')}
                        </div>
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      <span
                        className="inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-[11px] font-medium"
                        style={{
                          backgroundColor: `${primaryColor || '#4f46e5'}1f`,
                          color: primaryColor || '#4f46e5',
                        }}
                      >
                        <ShieldCheck className="h-3 w-3" />
                        {t('appearance.preview.statusSample')}
                      </span>
                      <span
                        className="inline-flex items-center rounded-lg px-3 py-1.5 text-xs font-medium text-white shadow-xs"
                        style={{ backgroundColor: primaryColor || '#4f46e5' }}
                      >
                        {t('appearance.preview.ctaSample')}
                      </span>
                    </div>
                  </div>
                </div>
              </div>
            </CardContent>
          </Card>

          <div className="space-y-6 lg:col-span-4">
            {/* Unique Favicon Card */}
            <Card>
              <CardHeader>
                <div>
                  <CardTitle className="text-sm">{t('appearance.faviconTitle')}</CardTitle>
                  <CardDescription>{t('appearance.faviconDesc')}</CardDescription>
                </div>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="flex items-center gap-4 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
                  <img
                    key={faviconVersion || faviconUrl}
                    src={faviconUrl}
                    alt={t('appearance.faviconAlt')}
                    className="h-12 w-12 shrink-0 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] object-contain p-1.5"
                  />
                  <div className="min-w-0 text-xs">
                    <div className="flex items-center gap-1.5 font-semibold">
                      <span>{t('appearance.faviconMode')}</span>
                      <Badge variant="primary" size="sm">
                        {faviconMode === 'generated'
                          ? t('appearance.faviconModeGenerated')
                          : t('appearance.faviconModeCustom')}
                      </Badge>
                    </div>
                    <div className="mt-1 text-[var(--ink-muted)]">
                      {faviconMode === 'custom'
                        ? t('appearance.faviconHintCustom')
                        : t('appearance.faviconHint')}
                    </div>
                  </div>
                </div>

                <div className="flex flex-col gap-2">
                  <Button
                    size="sm"
                    variant="outline"
                    loading={regenFaviconMut.isPending}
                    disabled={uploadFaviconMut.isPending}
                    onClick={() => regenFaviconMut.mutate()}
                    leftIcon={<RefreshCw className="h-3.5 w-3.5" />}
                  >
                    {t('appearance.faviconRegen')}
                  </Button>
                  <label
                    className={`inline-flex h-8 items-center justify-center gap-1.5 rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] px-3 text-xs font-medium text-[var(--ink-primary)] transition-colors ${
                      uploadFaviconMut.isPending
                        ? 'cursor-not-allowed opacity-60'
                        : 'cursor-pointer hover:bg-[var(--surface-subtle)]'
                    }`}
                  >
                    {uploadFaviconMut.isPending ? (
                      <Spinner size="sm" />
                    ) : (
                      <Upload className="h-3.5 w-3.5" />
                    )}
                    <span>
                      {uploadFaviconMut.isPending
                        ? t('appearance.faviconUploading')
                        : t('appearance.faviconUpload')}
                    </span>
                    <input
                      type="file"
                      disabled={uploadFaviconMut.isPending}
                      accept=".svg,.png,.ico,image/svg+xml,image/png,image/x-icon"
                      className="hidden"
                      onChange={(e) => {
                        const file = e.currentTarget.files?.[0];
                        e.currentTarget.value = '';
                        if (file) uploadFaviconMut.mutate(file);
                      }}
                    />
                  </label>
                </div>
              </CardContent>
            </Card>

            {/* Stealth Route Prefix Posture Card */}
            <Card>
              <CardHeader className="pb-3">
                <CardTitle className="flex items-center gap-2 text-sm">
                  <ShieldCheck className="h-4 w-4 text-emerald-500" />
                  {t('appearance.stealthTitle')}
                </CardTitle>
                <Badge variant="success" size="sm" dot>
                  {t('appearance.stealthBadge')}
                </Badge>
              </CardHeader>
              <CardContent className="space-y-3 text-xs">
                <div className="space-y-2">
                  {(
                    [
                      ['api', t('appearance.stealthApiPrefix'), runtime.apiPrefix],
                      ['console', t('appearance.stealthConsolePrefix'), runtime.consolePrefix],
                      ['auth', t('appearance.stealthAuthHeader'), runtime.authHeader],
                    ] as const
                  ).map(([key, label, value]) => (
                    <div
                      key={key}
                      className="flex items-center justify-between gap-2 rounded-lg border border-[var(--border-default)]/70 bg-[var(--surface-subtle)]/60 px-3 py-2"
                    >
                      <span className="text-[var(--ink-muted)]">{label}</span>
                      <button
                        type="button"
                        onClick={() => copyRuntimeToken(key, value)}
                        className="inline-flex items-center gap-1.5 font-mono font-semibold text-[var(--ink-primary)] transition-colors hover:text-[var(--accent-primary)] cursor-pointer"
                        title={t('common.copy')}
                      >
                        <span>{value}</span>
                        {copiedRuntimeKey === key ? (
                          <Check className="h-3 w-3 text-emerald-500" />
                        ) : (
                          <Copy className="h-3 w-3 opacity-60" />
                        )}
                      </button>
                    </div>
                  ))}
                </div>

                <ul className="space-y-1.5 border-t border-[var(--border-default)] pt-3 text-[11px] text-[var(--ink-secondary)]">
                  {(
                    [
                      'appearance.stealthCheck1',
                      'appearance.stealthCheck2',
                      'appearance.stealthCheck3',
                    ] as const
                  ).map((ck) => (
                    <li key={ck} className="flex items-center gap-1.5">
                      <Check className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
                      <span>{t(ck)}</span>
                    </li>
                  ))}
                </ul>

                <p className="text-[11px] leading-relaxed text-[var(--ink-muted)]">
                  {t('appearance.stealthNote')}
                </p>
              </CardContent>
            </Card>
          </div>
        </div>
      ) : null}

      {/* Extension Dynamic Config Modal */}
      <Modal
        open={Boolean(configTarget)}
        onClose={() => setConfigTarget(null)}
        title={
          configTargetMeta
            ? t('ext.configModal.title', { name: configTargetMeta.name })
            : t('ext.configModal.titleEmpty')
        }
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setConfigTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button loading={saveExtConfigMut.isPending} onClick={() => saveExtConfigMut.mutate()}>
              {t('ext.configModal.save')}
            </Button>
          </>
        }
      >
        {extConfigQuery.isLoading ? (
          <div className="flex h-32 items-center justify-center">
            <Spinner />
          </div>
        ) : (extConfigQuery.data?.schema ?? []).length === 0 ? (
          <div className="py-6 text-center text-xs text-[var(--ink-muted)]">
            {t('ext.configModal.empty')}
          </div>
        ) : (
          <div className="space-y-4">
            {(extConfigQuery.data?.schema ?? []).map((field) => {
              const val = configValues[field.key] ?? field.default;
              const copy = getSchemaFieldCopy(t, field.key, field.label, field.description);
              const fieldType = field.type as string;
              if (fieldType === 'boolean' || fieldType === 'switch') {
                return (
                  <Switch
                    key={field.key}
                    checked={Boolean(val)}
                    onChange={(v) => setConfigValues((prev) => ({ ...prev, [field.key]: v }))}
                    label={copy.label}
                    description={copy.description}
                  />
                );
              }
              if (fieldType === 'text' || fieldType === 'textarea') {
                return (
                  <Textarea
                    key={field.key}
                    label={copy.label}
                    hint={copy.description}
                    rows={4}
                    value={String(val ?? '')}
                    onChange={(e) =>
                      setConfigValues((prev) => ({ ...prev, [field.key]: e.target.value }))
                    }
                  />
                );
              }
              if (fieldType === 'select') {
                return (
                  <Select
                    key={field.key}
                    label={copy.label}
                    hint={copy.description}
                    value={String(val ?? '')}
                    onChange={(e) =>
                      setConfigValues((prev) => ({ ...prev, [field.key]: e.target.value }))
                    }
                    options={field.options ?? []}
                  />
                );
              }
              return (
                <Input
                  key={field.key}
                  label={copy.label}
                  hint={copy.description}
                  type={
                    fieldType === 'secret' || fieldType === 'password'
                      ? 'password'
                      : fieldType === 'number'
                        ? 'number'
                        : 'text'
                  }
                  value={String(val ?? '')}
                  onChange={(e) =>
                    setConfigValues((prev) => ({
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
      </Modal>

      {/* Extension Docs Modal */}
      <Modal
        open={Boolean(docsTarget)}
        onClose={() => setDocsTarget(null)}
        title={
          docsTargetMeta
            ? t('ext.docsModal.title', { name: docsTargetMeta.name })
            : t('ext.docsModal.titleEmpty')
        }
        size="lg"
      >
        <MarkdownView content={docsTargetMeta?.docs ?? t('ext.docsModal.empty')} />
      </Modal>

      <ConfirmDialog
        open={Boolean(uninstallTarget)}
        onClose={() => setUninstallTarget(null)}
        onConfirm={() => {
          if (uninstallTarget) {
            extActionMut.mutate({ code: uninstallTarget.code, action: 'uninstall' });
          }
        }}
        title={t('ext.uninstallConfirm.title')}
        description={t('ext.uninstallConfirm.desc', {
          name: uninstallTargetMeta?.name ?? '',
        })}
        confirmLabel={t('ext.btn.uninstall')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={extActionMut.isPending}
      />
    </div>
  );
}
