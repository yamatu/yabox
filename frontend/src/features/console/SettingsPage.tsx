import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  ArrowRight,
  Bell,
  Check,
  Code2,
  Compass,
  Copy,
  Globe,
  Info,
  Mail,
  RotateCcw,
  Save,
  Send,
  Server,
  Shield,
  ShieldCheck,
  Smartphone,
  Sparkles,
  UploadCloud,
  Users,
  Webhook,
} from 'lucide-react';
import { toast } from 'sonner';
import { runtime } from '@/lib/runtime';
import { useSessionStore } from '@/stores/session';
import {
  getConsolePlans,
  getMailTemplate,
  getMailTemplates,
  getMailTemplateThemes,
  getSettings,
  getSubscribeTemplates,
  resetMailTemplate,
  saveMailTemplate,
  saveSettings,
  saveSubscribeTemplate,
  sendTestMail,
  setTelegramWebhook,
  testMailTemplate,
} from '@/api/console';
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
  Modal,
  Select,
  Spinner,
  Switch,
  Tabs,
  Textarea,
  copyToClipboard,
} from '@/components/ui';
import type { SubscribeTemplateClient, SystemSettingsMap } from '@/types/console';
import { ConsolePageHeader, generateRandomAlphaNum, showErrorToast } from './shared';
import {
  getMailTemplateLabel,
  getMailThemeLabel,
  getMailVarDesc,
  useInfraT,
  type InfraTranslationKey,
} from './consoleI18nInfra';

type SettingsSection =
  | 'site'
  | 'subscribe'
  | 'invite'
  | 'email'
  | 'notify'
  | 'telegram'
  | 'app'
  | 'safe'
  | 'server'
  | 'mail-templates'
  | 'sub-templates';

interface SectionDef {
  key: SettingsSection;
  group: 'core' | 'templates';
  labelKey: InfraTranslationKey;
  descKey: InfraTranslationKey;
  icon: typeof Globe;
}

const SECTION_DEFS: SectionDef[] = [
  { key: 'site', group: 'core', labelKey: 'settings.sec.site.label', descKey: 'settings.sec.site.desc', icon: Globe },
  { key: 'subscribe', group: 'core', labelKey: 'settings.sec.subscribe.label', descKey: 'settings.sec.subscribe.desc', icon: Sparkles },
  { key: 'invite', group: 'core', labelKey: 'settings.sec.invite.label', descKey: 'settings.sec.invite.desc', icon: Users },
  { key: 'email', group: 'core', labelKey: 'settings.sec.email.label', descKey: 'settings.sec.email.desc', icon: Mail },
  { key: 'notify', group: 'core', labelKey: 'settings.sec.notify.label', descKey: 'settings.sec.notify.desc', icon: Bell },
  { key: 'telegram', group: 'core', labelKey: 'settings.sec.telegram.label', descKey: 'settings.sec.telegram.desc', icon: Webhook },
  { key: 'app', group: 'core', labelKey: 'settings.sec.app.label', descKey: 'settings.sec.app.desc', icon: Smartphone },
  { key: 'safe', group: 'core', labelKey: 'settings.sec.safe.label', descKey: 'settings.sec.safe.desc', icon: Shield },
  { key: 'server', group: 'core', labelKey: 'settings.sec.server.label', descKey: 'settings.sec.server.desc', icon: Server },
  { key: 'mail-templates', group: 'templates', labelKey: 'settings.sec.mailTemplates.label', descKey: 'settings.sec.mailTemplates.desc', icon: Mail },
  { key: 'sub-templates', group: 'templates', labelKey: 'settings.sec.subTemplates.label', descKey: 'settings.sec.subTemplates.desc', icon: Code2 },
];

const SUB_CLIENTS: Array<{ key: SubscribeTemplateClient; label: string; format: string }> = [
  { key: 'singbox', label: 'Sing-box', format: 'JSON' },
  { key: 'clash', label: 'Clash', format: 'YAML' },
  { key: 'clashmeta', label: 'Clash Meta', format: 'YAML' },
  { key: 'stash', label: 'Stash', format: 'YAML' },
  { key: 'surge', label: 'Surge', format: 'INI' },
  { key: 'surfboard', label: 'Surfboard', format: 'INI' },
];

const SECTION_KEY_MAP: Partial<Record<SettingsSection, string[]>> = {
  site: [
    'app_name',
    'app_description',
    'app_url',
    'logo',
    'subscribe_url',
    'tos_url',
    'currency',
    'currency_symbol',
    'try_out_plan_id',
    'try_out_hour',
    'force_https',
    'stop_register',
    'ticket_must_wait_reply',
  ],
  subscribe: [
    'reset_traffic_method',
    'subscribe_path',
    'new_order_event_id',
    'renew_order_event_id',
    'change_order_event_id',
    'plan_change_enable',
    'surplus_enable',
    'show_info_to_server_enable',
    'show_protocol_to_server_enable',
  ],
  invite: [
    'invite_commission',
    'invite_gen_limit',
    'commission_withdraw_limit',
    'commission_withdraw_method',
    'invite_force',
    'invite_never_expire',
    'commission_first_time_enable',
    'commission_auto_check_enable',
    'withdraw_close_enable',
    'commission_distribution_enable',
    'commission_distribution_l1',
    'commission_distribution_l2',
    'commission_distribution_l3',
  ],
  email: [
    'email_host',
    'email_port',
    'email_username',
    'email_password',
    'email_encryption',
    'email_template',
    'email_from_address',
    'email_from_name',
  ],
  notify: [
    'remind_mail_enable',
    'default_remind_expire',
    'default_remind_traffic',
    'mail_login_enable',
  ],
  telegram: [
    'telegram_bot_token',
    'telegram_webhook_url',
    'telegram_discuss_link',
    'telegram_bot_enable',
    'telegram_login_enable',
  ],
  app: [
    'windows_version',
    'windows_download_url',
    'macos_version',
    'macos_download_url',
    'android_version',
    'android_download_url',
    'frontend_custom_html',
  ],
  safe: [
    'email_verify',
    'email_gmail_limit_enable',
    'safe_mode_enable',
    'email_whitelist_enable',
    'email_whitelist_suffix',
    'captcha_enable',
    'captcha_type',
    'turnstile_site_key',
    'turnstile_secret_key',
    'recaptcha_v3_site_key',
    'recaptcha_v3_secret_key',
    'recaptcha_v3_score_threshold',
    'recaptcha_site_key',
    'recaptcha_key',
    'register_limit_by_ip_enable',
    'register_limit_count',
    'register_limit_expire',
    'password_limit_enable',
    'password_limit_count',
    'password_limit_expire',
  ],
  server: [
    'server_token',
    'device_limit_mode',
    'server_pull_interval',
    'server_push_interval',
    'server_ws_enable',
    'server_ws_url',
    'stealth_decoy_mode',
    'stealth_brand_title',
    'stealth_hide_console_as_404',
  ],
};

const TELEGRAM_WEBHOOK_PORTS = new Set(['', '80', '88', '443', '8443']);

function extractNonTelegramPort(rawUrl: string): string | null {
  const trimmed = rawUrl.trim();
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.port && !TELEGRAM_WEBHOOK_PORTS.has(parsed.port)) {
      return parsed.port;
    }
  } catch {
    // ignore malformed URL while typing
  }
  return null;
}

function formatSavedClock(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

function strVal(map: SystemSettingsMap, key: string, fallback = ''): string {
  const v = map[key];
  if (v === null || v === undefined) return fallback;
  if (Array.isArray(v)) return v.join('\n');
  return String(v);
}

function numVal(map: SystemSettingsMap, key: string, fallback = 0): string {
  const v = map[key];
  if (v === null || v === undefined || v === '') return String(fallback);
  return String(v);
}

function boolVal(map: SystemSettingsMap, key: string, fallback = false): boolean {
  const v = map[key];
  if (v === null || v === undefined) return fallback;
  if (typeof v === 'boolean') return v;
  if (typeof v === 'number') return v !== 0;
  return v === '1' || v === 'true';
}

export function SettingsPage() {
  const { t } = useInfraT();
  const params = useParams<{ section?: string }>();
  const queryClient = useQueryClient();

  const initialSection = (SECTION_DEFS.find((s) => s.key === params.section)?.key ?? 'site') as SettingsSection;
  const [section, setSection] = useState<SettingsSection>(initialSection);

  // System Settings state with dirty-tracking + debounced auto-save
  const [draft, setDraft] = useState<SystemSettingsMap>({});
  const [dirtyKeys, setDirtyKeys] = useState<Set<string>>(new Set());
  const [autoSave, setAutoSave] = useState(true);
  const [lastSavedAt, setLastSavedAt] = useState<Date | null>(null);
  const [justSaved, setJustSaved] = useState(false);
  const [tokenCopied, setTokenCopied] = useState(false);
  const debounceRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const savedFeedbackRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const pendingPatchRef = useRef<SystemSettingsMap>({});

  // Test Mail dialog
  const [testMailOpen, setTestMailOpen] = useState(false);
  const [testMailTo, setTestMailTo] = useState('');

  // Mail Templates state
  const [activeMailTpl, setActiveMailTpl] = useState<string>('verify');
  const [mailSubject, setMailSubject] = useState('');
  const [mailContent, setMailContent] = useState('');
  const [mailDirty, setMailDirty] = useState(false);
  const [mailTestOpen, setMailTestOpen] = useState(false);
  const [mailTestTo, setMailTestTo] = useState('');
  const [mailResetConfirm, setMailResetConfirm] = useState(false);

  // Subscribe Templates state
  const [activeSubClient, setActiveSubClient] = useState<SubscribeTemplateClient>('singbox');
  const [subDrafts, setSubDrafts] = useState<Partial<Record<SubscribeTemplateClient, string>>>({});
  const [subDirty, setSubDirty] = useState<Partial<Record<SubscribeTemplateClient, boolean>>>({});

  const settingsQuery = useQuery({
    queryKey: ['console', 'settings'],
    queryFn: () => getSettings(),
  });

  const plansQuery = useQuery({
    queryKey: ['console', 'plans'],
    queryFn: getConsolePlans,
  });

  const mailThemesQuery = useQuery({
    queryKey: ['console', 'mail-themes'],
    queryFn: getMailTemplateThemes,
    enabled: section === 'email',
  });

  const mailTemplatesQuery = useQuery({
    queryKey: ['console', 'mail-templates'],
    queryFn: getMailTemplates,
    enabled: section === 'mail-templates',
  });

  const mailTemplateDetailQuery = useQuery({
    queryKey: ['console', 'mail-template', activeMailTpl],
    queryFn: () => getMailTemplate(activeMailTpl),
    enabled: section === 'mail-templates' && Boolean(activeMailTpl),
  });

  const subTemplatesQuery = useQuery({
    queryKey: ['console', 'sub-templates'],
    queryFn: getSubscribeTemplates,
    enabled: section === 'sub-templates',
  });

  useEffect(() => {
    if (settingsQuery.data) {
      setDraft(settingsQuery.data);
      setDirtyKeys(new Set());
    }
  }, [settingsQuery.data]);

  useEffect(() => {
    if (mailTemplateDetailQuery.data) {
      setMailSubject(mailTemplateDetailQuery.data.subject ?? '');
      setMailContent(mailTemplateDetailQuery.data.content ?? '');
      setMailDirty(false);
    }
  }, [mailTemplateDetailQuery.data]);

  useEffect(() => {
    if (subTemplatesQuery.data) {
      const next: Partial<Record<SubscribeTemplateClient, string>> = {};
      for (const item of subTemplatesQuery.data) {
        next[item.client] = item.content ?? '';
      }
      setSubDrafts(next);
      setSubDirty({});
    }
  }, [subTemplatesQuery.data]);

  useEffect(() => {
    return () => {
      if (debounceRef.current) clearTimeout(debounceRef.current);
      if (savedFeedbackRef.current) clearTimeout(savedFeedbackRef.current);
    };
  }, []);

  const saveSettingsMut = useMutation({
    mutationFn: saveSettings,
    onSuccess: (_res, vars) => {
      toast.success(t('settings.savedToast'));
      setLastSavedAt(new Date());
      setJustSaved(true);
      if (savedFeedbackRef.current) clearTimeout(savedFeedbackRef.current);
      savedFeedbackRef.current = setTimeout(() => setJustSaved(false), 4500);
      setDirtyKeys((prev) => {
        const next = new Set(prev);
        for (const k of Object.keys(vars)) next.delete(k);
        return next;
      });
      void queryClient.invalidateQueries({ queryKey: ['console', 'settings'] });
      void useSessionStore.getState().loadBootstrap();
    },
    onError: (e) => showErrorToast(e, t('settings.saveError')),
  });

  const testMailMut = useMutation({
    mutationFn: (to?: string) => sendTestMail(to),
    onSuccess: (res) => {
      if (res.sent) {
        toast.success(t('settings.email.testSuccess'));
        setTestMailOpen(false);
      } else {
        toast.error(res.error || t('settings.email.testFail'));
      }
    },
    onError: (e) => showErrorToast(e, t('settings.email.testFail')),
  });

  const tgWebhookMut = useMutation({
    mutationFn: setTelegramWebhook,
    onSuccess: (res) => {
      toast.success(
        res.webhook_url
          ? t('settings.tg.webhookSuccessUrl', { url: res.webhook_url })
          : t('settings.tg.webhookSuccess'),
      );
    },
    onError: (e) => showErrorToast(e, t('settings.tg.webhookFail')),
  });

  const saveMailTplMut = useMutation({
    mutationFn: () => saveMailTemplate(activeMailTpl, { subject: mailSubject, content: mailContent }),
    onSuccess: () => {
      toast.success(t('settings.mailTpl.savedToast'));
      setMailDirty(false);
      void queryClient.invalidateQueries({ queryKey: ['console', 'mail-templates'] });
      void queryClient.invalidateQueries({ queryKey: ['console', 'mail-template', activeMailTpl] });
    },
    onError: (e) => showErrorToast(e, t('settings.mailTpl.saveFail')),
  });

  const resetMailTplMut = useMutation({
    mutationFn: () => resetMailTemplate(activeMailTpl),
    onSuccess: (detail) => {
      setMailSubject(detail.subject);
      setMailContent(detail.content);
      setMailDirty(false);
      setMailResetConfirm(false);
      toast.success(t('settings.mailTpl.resetToast'));
      void queryClient.invalidateQueries({ queryKey: ['console', 'mail-templates'] });
    },
    onError: (e) => showErrorToast(e, t('settings.mailTpl.resetFail')),
  });

  const testMailTplMut = useMutation({
    mutationFn: (to?: string) => testMailTemplate(activeMailTpl, to),
    onSuccess: (res) => {
      if (res.sent) {
        toast.success(t('settings.mailTpl.testToast'));
        setMailTestOpen(false);
      } else {
        toast.error(res.error || t('settings.mailTpl.testFail'));
      }
    },
    onError: (e) => showErrorToast(e, t('settings.mailTpl.testFail')),
  });

  const saveSubTplMut = useMutation({
    mutationFn: ({ client, content }: { client: SubscribeTemplateClient; content: string }) =>
      saveSubscribeTemplate(client, content),
    onSuccess: (_res, vars) => {
      const label = SUB_CLIENTS.find((c) => c.key === vars.client)?.label ?? vars.client;
      toast.success(t('settings.subTpl.savedToast', { client: label }));
      setSubDirty((prev) => ({ ...prev, [vars.client]: false }));
      void queryClient.invalidateQueries({ queryKey: ['console', 'sub-templates'] });
    },
    onError: (e) => showErrorToast(e, t('settings.subTpl.saveFail')),
  });

  const updateField = (key: string, value: unknown) => {
    setDraft((prev) => ({ ...prev, [key]: value }));
    setDirtyKeys((prev) => {
      const next = new Set(prev);
      next.add(key);
      return next;
    });
    pendingPatchRef.current = { ...pendingPatchRef.current, [key]: value };

    if (autoSave) {
      if (debounceRef.current) clearTimeout(debounceRef.current);
      debounceRef.current = setTimeout(() => {
        const patch = { ...pendingPatchRef.current };
        pendingPatchRef.current = {};
        if (Object.keys(patch).length > 0) {
          saveSettingsMut.mutate(patch);
        }
      }, 950);
    }
  };

  const flushDirtySettings = () => {
    if (debounceRef.current) clearTimeout(debounceRef.current);
    const payload: SystemSettingsMap = {};
    for (const k of dirtyKeys) {
      payload[k] = draft[k];
    }
    pendingPatchRef.current = {};
    if (Object.keys(payload).length === 0) {
      toast.info(t('settings.noUnsaved'));
      return;
    }
    saveSettingsMut.mutate(payload);
  };

  const discardDirtySettings = () => {
    if (debounceRef.current) clearTimeout(debounceRef.current);
    pendingPatchRef.current = {};
    if (settingsQuery.data) {
      setDraft(settingsQuery.data);
    }
    setDirtyKeys(new Set());
    toast.info(t('settings.discardedToast'));
  };

  const fillCurrentOrigin = () => {
    if (typeof window === 'undefined' || !window.location?.origin) return;
    const origin = window.location.origin.replace(/\/+$/, '');
    updateField('app_url', origin);
    toast.success(t('settings.site.appUrlFilled', { url: origin }));
  };

  const coreSections = useMemo(() => SECTION_DEFS.filter((s) => s.group === 'core'), []);
  const templateSections = useMemo(() => SECTION_DEFS.filter((s) => s.group === 'templates'), []);
  const currentSectionMeta = SECTION_DEFS.find((s) => s.key === section) ?? SECTION_DEFS[0];
  const isSettingsForm = section !== 'mail-templates' && section !== 'sub-templates';

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.key.toLowerCase() !== 's') return;
      if (isSettingsForm) {
        if (dirtyKeys.size > 0 && !saveSettingsMut.isPending) {
          e.preventDefault();
          flushDirtySettings();
        }
      } else if (section === 'mail-templates' && mailDirty && !saveMailTplMut.isPending) {
        e.preventDefault();
        saveMailTplMut.mutate();
      } else if (section === 'sub-templates' && subDirty[activeSubClient] && !saveSubTplMut.isPending) {
        e.preventDefault();
        saveSubTplMut.mutate({
          client: activeSubClient,
          content: subDrafts[activeSubClient] ?? '',
        });
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  });

  const nonTgPort = useMemo(
    () => extractNonTelegramPort(strVal(draft, 'app_url')),
    [draft],
  );
  const CurrentSectionIcon = currentSectionMeta.icon;

  const activeMailLabel = getMailTemplateLabel(t, activeMailTpl);
  const activeSubClientLabel =
    SUB_CLIENTS.find((c) => c.key === activeSubClient)?.label ?? activeSubClient;

  const tierSum =
    Number(numVal(draft, 'commission_distribution_l1', 60)) +
    Number(numVal(draft, 'commission_distribution_l2', 30)) +
    Number(numVal(draft, 'commission_distribution_l3', 10));

  return (
    <div className="space-y-5">
      <ConsolePageHeader
        title={t('settings.title')}
        description={t('settings.description')}
        className="mb-1"
      />

      {/* Smooth Sticky Top Save Bar */}
      {isSettingsForm ? (
        <div
          className={`sticky top-16 z-20 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-2.5 backdrop-blur-md transition-all duration-200 ${
            dirtyKeys.size > 0
              ? 'border-amber-500/45 bg-[var(--surface-card)]/95 shadow-[var(--shadow-elevated)]'
              : 'border-[var(--border-default)] bg-[var(--surface-card)]/90 shadow-[var(--shadow-card)]'
          }`}
        >
          <div className="flex min-w-0 items-center gap-2.5">
            <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-[var(--accent-soft)] text-[var(--accent-primary)]">
              <CurrentSectionIcon className="h-3.5 w-3.5" />
            </span>
            <div className="min-w-0">
              <div className="truncate text-sm font-semibold text-[var(--ink-primary)]">
                {t(currentSectionMeta.labelKey)}
              </div>
              <div className="hidden text-[11px] text-[var(--ink-muted)] sm:block">
                {t('settings.shortcutHint')}
              </div>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2.5">
            <div className="flex items-center gap-2.5 rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/55 px-3 py-1.5">
              <Switch
                checked={autoSave}
                onChange={setAutoSave}
                label={t('settings.autoSave')}
                className="gap-2"
              />
              <span className="h-3.5 w-px bg-[var(--border-default)]" />
              {saveSettingsMut.isPending ? (
                <span className="inline-flex items-center gap-1.5 text-xs font-medium text-[var(--ink-secondary)]">
                  <Spinner size="xs" />
                  {t('settings.saving')}
                </span>
              ) : dirtyKeys.size > 0 ? (
                <Badge variant="warning" size="sm" dot className="tabular-nums">
                  {t('settings.unsavedCount', { count: dirtyKeys.size })}
                </Badge>
              ) : justSaved && lastSavedAt ? (
                <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/12 px-2 py-0.5 text-xs font-medium text-emerald-700 tabular-nums dark:text-emerald-400">
                  <Check className="h-3.5 w-3.5" />
                  {t('settings.justSavedAt', { time: formatSavedClock(lastSavedAt) })}
                </span>
              ) : (
                <span className="inline-flex items-center gap-1 text-xs font-medium text-emerald-600 dark:text-emerald-400">
                  <Check className="h-3.5 w-3.5" />
                  {lastSavedAt
                    ? t('settings.justSavedAt', { time: formatSavedClock(lastSavedAt) })
                    : t('settings.allSaved')}
                </span>
              )}
            </div>

            {dirtyKeys.size > 0 ? (
              <>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={saveSettingsMut.isPending}
                  onClick={discardDirtySettings}
                  leftIcon={<RotateCcw className="h-3.5 w-3.5" />}
                >
                  {t('common.discard')}
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  loading={saveSettingsMut.isPending}
                  onClick={flushDirtySettings}
                  leftIcon={<Save className="h-3.5 w-3.5" />}
                >
                  {t('common.saveNow')}
                </Button>
              </>
            ) : (
              <Button
                size="sm"
                variant="outline"
                disabled
                leftIcon={<Check className="h-3.5 w-3.5 text-emerald-500" />}
              >
                {t('settings.justSaved')}
              </Button>
            )}
          </div>
        </div>
      ) : null}

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-12">
        {/* Minimalist Vertical Section Nav */}
        <div className="lg:col-span-3">
          <div className="lg:hidden">
            <Select
              label={t('settings.sectionSelect')}
              value={section}
              onChange={(e) => setSection(e.target.value as SettingsSection)}
              options={SECTION_DEFS.map((s) => ({ value: s.key, label: t(s.labelKey) }))}
            />
          </div>
          <nav className="hidden rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-2 shadow-[var(--shadow-card)] lg:sticky lg:top-32 lg:block">
            <div className="px-2.5 pt-1 pb-1.5 text-[11px] font-medium text-[var(--ink-muted)]">
              {t('settings.groupCore')}
            </div>
            <div className="space-y-0.5">
              {coreSections.map((item) => {
                const Icon = item.icon;
                const active = section === item.key;
                const sectionKeys = SECTION_KEY_MAP[item.key] ?? [];
                const hasDirty = sectionKeys.some((k) => dirtyKeys.has(k));
                return (
                  <button
                    key={item.key}
                    type="button"
                    onClick={() => setSection(item.key)}
                    className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-sm transition-colors cursor-pointer ${
                      active
                        ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent-primary)]'
                        : 'text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)]'
                    }`}
                  >
                    <span className="flex min-w-0 items-center gap-2.5">
                      <Icon className="h-4 w-4 shrink-0" />
                      <span className="truncate">{t(item.labelKey)}</span>
                    </span>
                    {hasDirty ? (
                      <span
                        className="h-2 w-2 shrink-0 rounded-full bg-amber-500"
                        title={t('common.modified')}
                      />
                    ) : null}
                  </button>
                );
              })}
            </div>

            <div className="my-2 border-t border-[var(--border-default)]" />
            <div className="px-2.5 pt-1 pb-1.5 text-[11px] font-medium text-[var(--ink-muted)]">
              {t('settings.groupTemplates')}
            </div>
            <div className="space-y-0.5">
              {templateSections.map((item) => {
                const Icon = item.icon;
                const active = section === item.key;
                return (
                  <button
                    key={item.key}
                    type="button"
                    onClick={() => setSection(item.key)}
                    className={`flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-sm transition-colors cursor-pointer ${
                      active
                        ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent-primary)]'
                        : 'text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)]'
                    }`}
                  >
                    <Icon className="h-4 w-4 shrink-0" />
                    <span className="truncate">{t(item.labelKey)}</span>
                  </button>
                );
              })}
            </div>
          </nav>
        </div>

        {/* Main Content Pane */}
        <div className="lg:col-span-9">
          {settingsQuery.isLoading && isSettingsForm ? (
            <Card>
              <CardContent className="flex min-h-[280px] items-center justify-center">
                <Spinner size="lg" className="text-[var(--accent-primary)]" />
              </CardContent>
            </Card>
          ) : (
            <>
              {/* 1. Site & Brand */}
              {section === 'site' ? (
                <Card>
                  <CardHeader>
                    <div>
                      <CardTitle>{t(currentSectionMeta.labelKey)}</CardTitle>
                      <CardDescription>{t(currentSectionMeta.descKey)}</CardDescription>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-6">
                    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                      <Input
                        label={t('settings.site.appName')}
                        value={strVal(draft, 'app_name')}
                        onChange={(e) => updateField('app_name', e.target.value)}
                        placeholder={t('settings.site.appNamePlaceholder')}
                      />
                      <Input
                        label={t('settings.site.appDesc')}
                        value={strVal(draft, 'app_description')}
                        onChange={(e) => updateField('app_description', e.target.value)}
                        placeholder={t('settings.site.appDescPlaceholder')}
                      />
                      <div className="space-y-1.5 md:col-span-2">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <label
                            htmlFor="settings-app-url"
                            className="text-[13px] font-medium text-[var(--ink-primary)]"
                          >
                            {t('settings.site.appUrl')}
                          </label>
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={fillCurrentOrigin}
                            leftIcon={<Compass className="h-3.5 w-3.5" />}
                            className="h-7 px-2.5 text-xs"
                          >
                            {t('settings.site.appUrlFillCurrent')}
                          </Button>
                        </div>
                        <Input
                          id="settings-app-url"
                          value={strVal(draft, 'app_url')}
                          onChange={(e) => updateField('app_url', e.target.value)}
                          placeholder={t('settings.site.appUrlPlaceholder')}
                          hint={t('settings.site.appUrlHint')}
                          className="font-mono text-xs"
                        />
                        <div className="flex items-start gap-2 rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/55 px-3 py-2 text-xs leading-relaxed text-[var(--ink-secondary)]">
                          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--accent-primary)]" />
                          <span>{t('settings.site.appUrlTgPortNote')}</span>
                        </div>
                      </div>
                      <Input
                        label={t('settings.site.logo')}
                        value={strVal(draft, 'logo')}
                        onChange={(e) => updateField('logo', e.target.value)}
                        placeholder={t('settings.site.logoPlaceholder')}
                      />
                      <Input
                        label={t('settings.site.subscribeUrl')}
                        value={strVal(draft, 'subscribe_url')}
                        onChange={(e) => updateField('subscribe_url', e.target.value)}
                        placeholder={t('settings.site.subscribeUrlPlaceholder')}
                        hint={t('settings.site.subscribeUrlHint')}
                      />
                      <Input
                        label={t('settings.site.tosUrl')}
                        value={strVal(draft, 'tos_url')}
                        onChange={(e) => updateField('tos_url', e.target.value)}
                        placeholder={t('settings.site.tosUrlPlaceholder')}
                      />
                      <Input
                        label={t('settings.site.currency')}
                        value={strVal(draft, 'currency', 'CNY')}
                        onChange={(e) => updateField('currency', e.target.value)}
                      />
                      <Input
                        label={t('settings.site.currencySymbol')}
                        value={strVal(draft, 'currency_symbol', '¥')}
                        onChange={(e) => updateField('currency_symbol', e.target.value)}
                      />
                    </div>

                    <div className="space-y-3 border-t border-[var(--border-default)] pt-5">
                      <div className="text-xs font-medium text-[var(--ink-muted)]">
                        {t('settings.site.trialGroup')}
                      </div>
                      <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                        <Select
                          label={t('settings.site.trialPlan')}
                          value={numVal(draft, 'try_out_plan_id', 0)}
                          onChange={(e) => updateField('try_out_plan_id', Number(e.target.value))}
                          options={[
                            { value: '0', label: t('settings.site.trialDisabled') },
                            ...(plansQuery.data ?? []).map((p) => ({
                              value: String(p.id),
                              label: `${p.name} (#${p.id})`,
                            })),
                          ]}
                        />
                        {Number(draft.try_out_plan_id ?? 0) > 0 ? (
                          <Input
                            label={t('settings.site.trialHour')}
                            type="number"
                            min={1}
                            value={numVal(draft, 'try_out_hour', 1)}
                            onChange={(e) => updateField('try_out_hour', Number(e.target.value))}
                          />
                        ) : null}
                      </div>
                    </div>

                    <div className="space-y-4 border-t border-[var(--border-default)] pt-5">
                      <div className="text-xs font-medium text-[var(--ink-muted)]">
                        {t('settings.site.policyGroup')}
                      </div>
                      <Switch
                        checked={boolVal(draft, 'force_https')}
                        onChange={(v) => updateField('force_https', v ? 1 : 0)}
                        label={t('settings.site.forceHttps')}
                        description={t('settings.site.forceHttpsDesc')}
                      />
                      <Switch
                        checked={boolVal(draft, 'stop_register')}
                        onChange={(v) => updateField('stop_register', v ? 1 : 0)}
                        label={t('settings.site.stopRegister')}
                        description={t('settings.site.stopRegisterDesc')}
                      />
                      <Switch
                        checked={boolVal(draft, 'ticket_must_wait_reply')}
                        onChange={(v) => updateField('ticket_must_wait_reply', v)}
                        label={t('settings.site.ticketWaitReply')}
                        description={t('settings.site.ticketWaitReplyDesc')}
                      />
                    </div>
                  </CardContent>
                </Card>
              ) : null}

              {/* 2. Subscription */}
              {section === 'subscribe' ? (
                <Card>
                  <CardHeader>
                    <div>
                      <CardTitle>{t(currentSectionMeta.labelKey)}</CardTitle>
                      <CardDescription>{t(currentSectionMeta.descKey)}</CardDescription>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-6">
                    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                      <Select
                        label={t('settings.sub.resetMethod')}
                        value={numVal(draft, 'reset_traffic_method', 0)}
                        onChange={(e) => updateField('reset_traffic_method', Number(e.target.value))}
                        options={[
                          { value: '0', label: t('settings.sub.resetMonthlyFirst') },
                          { value: '1', label: t('settings.sub.resetMonthlyOrder') },
                          { value: '2', label: t('settings.sub.resetNever') },
                          { value: '3', label: t('settings.sub.resetYearlyFirst') },
                          { value: '4', label: t('settings.sub.resetYearlyOrder') },
                        ]}
                      />
                      <Input
                        label={t('settings.sub.pathSlug')}
                        value={strVal(draft, 'subscribe_path', 'feed')}
                        onChange={(e) => updateField('subscribe_path', e.target.value)}
                        hint={t('settings.sub.pathPreview', {
                          slug: strVal(draft, 'subscribe_path', 'feed'),
                        })}
                      />
                      <Select
                        label={t('settings.sub.newOrderEvent')}
                        value={numVal(draft, 'new_order_event_id', 0)}
                        onChange={(e) => updateField('new_order_event_id', Number(e.target.value))}
                        options={[
                          { value: '0', label: t('settings.sub.eventNone') },
                          { value: '1', label: t('settings.sub.eventReset') },
                        ]}
                      />
                      <Select
                        label={t('settings.sub.renewOrderEvent')}
                        value={numVal(draft, 'renew_order_event_id', 0)}
                        onChange={(e) => updateField('renew_order_event_id', Number(e.target.value))}
                        options={[
                          { value: '0', label: t('settings.sub.eventNone') },
                          { value: '1', label: t('settings.sub.eventReset') },
                        ]}
                      />
                      <Select
                        label={t('settings.sub.changeOrderEvent')}
                        value={numVal(draft, 'change_order_event_id', 0)}
                        onChange={(e) => updateField('change_order_event_id', Number(e.target.value))}
                        options={[
                          { value: '0', label: t('settings.sub.eventNone') },
                          { value: '1', label: t('settings.sub.eventReset') },
                        ]}
                      />
                    </div>
                    <div className="space-y-4 border-t border-[var(--border-default)] pt-5">
                      <div className="text-xs font-medium text-[var(--ink-muted)]">
                        {t('settings.sub.policyGroup')}
                      </div>
                      <Switch
                        checked={boolVal(draft, 'plan_change_enable', true)}
                        onChange={(v) => updateField('plan_change_enable', v)}
                        label={t('settings.sub.planChange')}
                        description={t('settings.sub.planChangeDesc')}
                      />
                      <Switch
                        checked={boolVal(draft, 'surplus_enable', true)}
                        onChange={(v) => updateField('surplus_enable', v)}
                        label={t('settings.sub.surplus')}
                        description={t('settings.sub.surplusDesc')}
                      />
                      <Switch
                        checked={boolVal(draft, 'show_info_to_server_enable')}
                        onChange={(v) => updateField('show_info_to_server_enable', v)}
                        label={t('settings.sub.showInfoNode')}
                        description={t('settings.sub.showInfoNodeDesc')}
                      />
                      <Switch
                        checked={boolVal(draft, 'show_protocol_to_server_enable')}
                        onChange={(v) => updateField('show_protocol_to_server_enable', v)}
                        label={t('settings.sub.showProtoPrefix')}
                        description={t('settings.sub.showProtoPrefixDesc')}
                      />
                    </div>
                  </CardContent>
                </Card>
              ) : null}

              {/* 3. Invite & 3-tier Commission */}
              {section === 'invite' ? (
                <Card>
                  <CardHeader>
                    <div>
                      <CardTitle>{t(currentSectionMeta.labelKey)}</CardTitle>
                      <CardDescription>{t(currentSectionMeta.descKey)}</CardDescription>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-6">
                    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                      <Input
                        label={t('settings.invite.commissionRate')}
                        type="number"
                        min={0}
                        max={100}
                        value={numVal(draft, 'invite_commission', 10)}
                        onChange={(e) => updateField('invite_commission', Number(e.target.value))}
                      />
                      <Input
                        label={t('settings.invite.genLimit')}
                        type="number"
                        min={1}
                        value={numVal(draft, 'invite_gen_limit', 5)}
                        onChange={(e) => updateField('invite_gen_limit', Number(e.target.value))}
                      />
                      <Input
                        label={t('settings.invite.withdrawLimit')}
                        type="number"
                        min={0}
                        value={numVal(draft, 'commission_withdraw_limit', 100)}
                        onChange={(e) => updateField('commission_withdraw_limit', Number(e.target.value))}
                        hint={t('settings.invite.withdrawLimitHint')}
                      />
                      <Input
                        label={t('settings.invite.withdrawMethods')}
                        value={strVal(draft, 'commission_withdraw_method', 'Bank,USDT,PayPal')}
                        onChange={(e) => updateField('commission_withdraw_method', e.target.value)}
                        placeholder={t('settings.invite.withdrawMethodsPlaceholder')}
                        hint={t('settings.invite.withdrawMethodsHint')}
                      />
                    </div>

                    <div className="space-y-4 border-t border-[var(--border-default)] pt-5">
                      <Switch
                        checked={boolVal(draft, 'invite_force')}
                        onChange={(v) => updateField('invite_force', v)}
                        label={t('settings.invite.forceCode')}
                      />
                      <Switch
                        checked={boolVal(draft, 'invite_never_expire')}
                        onChange={(v) => updateField('invite_never_expire', v)}
                        label={t('settings.invite.neverExpire')}
                      />
                      <Switch
                        checked={boolVal(draft, 'commission_first_time_enable', true)}
                        onChange={(v) => updateField('commission_first_time_enable', v)}
                        label={t('settings.invite.firstTimeOnly')}
                        description={t('settings.invite.firstTimeOnlyDesc')}
                      />
                      <Switch
                        checked={boolVal(draft, 'commission_auto_check_enable', true)}
                        onChange={(v) => updateField('commission_auto_check_enable', v)}
                        label={t('settings.invite.autoCheck')}
                      />
                      <Switch
                        checked={boolVal(draft, 'withdraw_close_enable')}
                        onChange={(v) => updateField('withdraw_close_enable', v)}
                        label={t('settings.invite.withdrawClose')}
                        description={t('settings.invite.withdrawCloseDesc')}
                      />
                      <Switch
                        checked={boolVal(draft, 'commission_distribution_enable')}
                        onChange={(v) => updateField('commission_distribution_enable', v)}
                        label={t('settings.invite.distEnable')}
                        description={t('settings.invite.distEnableDesc')}
                      />
                    </div>

                    {boolVal(draft, 'commission_distribution_enable') ? (
                      <div className="space-y-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
                        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
                          <Input
                            label={t('settings.invite.tier1')}
                            type="number"
                            min={0}
                            max={100}
                            value={numVal(draft, 'commission_distribution_l1', 60)}
                            onChange={(e) =>
                              updateField('commission_distribution_l1', Number(e.target.value))
                            }
                          />
                          <Input
                            label={t('settings.invite.tier2')}
                            type="number"
                            min={0}
                            max={100}
                            value={numVal(draft, 'commission_distribution_l2', 30)}
                            onChange={(e) =>
                              updateField('commission_distribution_l2', Number(e.target.value))
                            }
                          />
                          <Input
                            label={t('settings.invite.tier3')}
                            type="number"
                            min={0}
                            max={100}
                            value={numVal(draft, 'commission_distribution_l3', 10)}
                            onChange={(e) =>
                              updateField('commission_distribution_l3', Number(e.target.value))
                            }
                          />
                        </div>
                        <div className="flex items-center justify-between text-xs tabular-nums">
                          <span
                            className={
                              tierSum > 100
                                ? 'font-medium text-rose-600 dark:text-rose-400'
                                : 'text-[var(--ink-muted)]'
                            }
                          >
                            {tierSum > 100
                              ? t('settings.invite.tierSumExceed')
                              : t('settings.invite.tierSum', { sum: tierSum })}
                          </span>
                        </div>
                      </div>
                    ) : null}
                  </CardContent>
                </Card>
              ) : null}

              {/* 4. Mail & SMTP */}
              {section === 'email' ? (
                <Card>
                  <CardHeader>
                    <div>
                      <CardTitle>{t(currentSectionMeta.labelKey)}</CardTitle>
                      <CardDescription>{t(currentSectionMeta.descKey)}</CardDescription>
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => setTestMailOpen(true)}
                      leftIcon={<Send className="h-3.5 w-3.5" />}
                    >
                      {t('settings.email.sendTest')}
                    </Button>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                      <Input
                        label={t('settings.email.host')}
                        value={strVal(draft, 'email_host')}
                        onChange={(e) => updateField('email_host', e.target.value)}
                        placeholder={t('settings.email.hostPlaceholder')}
                      />
                      <Input
                        label={t('settings.email.port')}
                        type="number"
                        value={numVal(draft, 'email_port', 587)}
                        onChange={(e) => updateField('email_port', Number(e.target.value))}
                        hint={t('settings.email.portHint')}
                      />
                      <Input
                        label={t('settings.email.username')}
                        value={strVal(draft, 'email_username')}
                        onChange={(e) => updateField('email_username', e.target.value)}
                      />
                      <Input
                        label={t('settings.email.password')}
                        type="password"
                        value={strVal(draft, 'email_password')}
                        onChange={(e) => updateField('email_password', e.target.value)}
                        placeholder={t('settings.email.passwordPlaceholder')}
                      />
                      <Select
                        label={t('settings.email.encryption')}
                        value={strVal(draft, 'email_encryption', 'tls')}
                        onChange={(e) => updateField('email_encryption', e.target.value)}
                        options={[
                          { value: '', label: t('settings.email.encNone') },
                          { value: 'tls', label: t('settings.email.encTls') },
                          { value: 'ssl', label: t('settings.email.encSsl') },
                        ]}
                      />
                      <Select
                        label={t('settings.email.theme')}
                        value={strVal(draft, 'email_template', 'default')}
                        onChange={(e) => updateField('email_template', e.target.value)}
                        options={(mailThemesQuery.data ?? ['default', 'classic']).map((th) => ({
                          value: th,
                          label: getMailThemeLabel(t, th),
                        }))}
                      />
                      <Input
                        label={t('settings.email.fromAddr')}
                        value={strVal(draft, 'email_from_address')}
                        onChange={(e) => updateField('email_from_address', e.target.value)}
                        placeholder={t('settings.email.fromAddrPlaceholder')}
                      />
                      <Input
                        label={t('settings.email.fromName')}
                        value={strVal(draft, 'email_from_name')}
                        onChange={(e) => updateField('email_from_name', e.target.value)}
                        placeholder={t('settings.email.fromNamePlaceholder')}
                      />
                    </div>
                  </CardContent>
                </Card>
              ) : null}

              {/* 5. Reminders & Alerts */}
              {section === 'notify' ? (
                <Card>
                  <CardHeader>
                    <div>
                      <CardTitle>{t(currentSectionMeta.labelKey)}</CardTitle>
                      <CardDescription>{t(currentSectionMeta.descKey)}</CardDescription>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    <Switch
                      checked={boolVal(draft, 'remind_mail_enable')}
                      onChange={(v) => updateField('remind_mail_enable', v)}
                      label={t('settings.notify.remindEnable')}
                      description={t('settings.notify.remindEnableDesc')}
                    />
                    <Switch
                      checked={boolVal(draft, 'default_remind_expire', true)}
                      onChange={(v) => updateField('default_remind_expire', v)}
                      label={t('settings.notify.defaultExpire')}
                    />
                    <Switch
                      checked={boolVal(draft, 'default_remind_traffic', true)}
                      onChange={(v) => updateField('default_remind_traffic', v)}
                      label={t('settings.notify.defaultTraffic')}
                    />
                    <Switch
                      checked={boolVal(draft, 'mail_login_enable')}
                      onChange={(v) => updateField('mail_login_enable', v)}
                      label={t('settings.notify.mailLogin')}
                      description={t('settings.notify.mailLoginDesc')}
                    />
                  </CardContent>
                </Card>
              ) : null}

              {/* 6. Telegram Bot */}
              {section === 'telegram' ? (
                <Card>
                  <CardHeader>
                    <div>
                      <CardTitle>{t(currentSectionMeta.labelKey)}</CardTitle>
                      <CardDescription>{t(currentSectionMeta.descKey)}</CardDescription>
                    </div>
                    <Button
                      size="sm"
                      loading={tgWebhookMut.isPending}
                      disabled={!strVal(draft, 'telegram_bot_token')}
                      onClick={() => tgWebhookMut.mutate()}
                      leftIcon={<Webhook className="h-3.5 w-3.5" />}
                    >
                      {t('settings.tg.registerWebhook')}
                    </Button>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    {nonTgPort && !strVal(draft, 'telegram_webhook_url').trim() ? (
                      <div className="flex items-start gap-2.5 rounded-xl border border-amber-500/35 bg-amber-500/10 p-3.5 text-xs leading-relaxed text-amber-900 dark:text-amber-200">
                        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
                        <div className="space-y-0.5">
                          <div className="font-semibold">
                            {t('settings.tg.portWarnTitle', { port: nonTgPort })}
                          </div>
                          <p>{t('settings.tg.portWarnDesc')}</p>
                        </div>
                      </div>
                    ) : null}
                    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                      <Input
                        label={t('settings.tg.botToken')}
                        type="password"
                        value={strVal(draft, 'telegram_bot_token')}
                        onChange={(e) => updateField('telegram_bot_token', e.target.value)}
                        placeholder={t('settings.tg.botTokenPlaceholder')}
                      />
                      <Input
                        label={t('settings.tg.webhookUrl')}
                        value={strVal(draft, 'telegram_webhook_url')}
                        onChange={(e) => updateField('telegram_webhook_url', e.target.value)}
                        placeholder={t('settings.tg.webhookUrlPlaceholder')}
                        hint={t('settings.tg.webhookUrlHint')}
                      />
                    </div>
                    <Input
                      label={t('settings.tg.discussLink')}
                      value={strVal(draft, 'telegram_discuss_link')}
                      onChange={(e) => updateField('telegram_discuss_link', e.target.value)}
                      placeholder={t('settings.tg.discussLinkPlaceholder')}
                    />
                    <div className="space-y-3 border-t border-[var(--border-default)] pt-4">
                      <Switch
                        checked={boolVal(draft, 'telegram_bot_enable')}
                        onChange={(v) => updateField('telegram_bot_enable', v)}
                        label={t('settings.tg.botEnable')}
                      />
                      <Switch
                        checked={boolVal(draft, 'telegram_login_enable')}
                        onChange={(v) => updateField('telegram_login_enable', v)}
                        label={t('settings.tg.loginEnable')}
                      />
                    </div>
                  </CardContent>
                </Card>
              ) : null}

              {/* 7. Apps & Clients */}
              {section === 'app' ? (
                <Card>
                  <CardHeader>
                    <div>
                      <CardTitle>{t(currentSectionMeta.labelKey)}</CardTitle>
                      <CardDescription>{t(currentSectionMeta.descKey)}</CardDescription>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-5">
                    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--accent-primary)]/25 bg-[var(--accent-soft)]/45 p-4">
                      <div className="flex min-w-0 items-start gap-3">
                        <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-[var(--surface-card)] text-[var(--accent-primary)] shadow-xs">
                          <UploadCloud className="h-4.5 w-4.5" />
                        </span>
                        <div className="min-w-0">
                          <div className="text-sm font-semibold text-[var(--ink-primary)]">
                            {t('settings.app.releasesBannerTitle')}
                          </div>
                          <p className="mt-0.5 text-xs leading-relaxed text-[var(--ink-secondary)]">
                            {t('settings.app.releasesBannerDesc')}
                          </p>
                        </div>
                      </div>
                      <Link
                        to={`${runtime.consolePrefix.replace(/\/+$/, '')}/releases`}
                        className="inline-flex h-8 shrink-0 items-center gap-1.5 rounded-lg border border-transparent bg-[var(--btn-primary-bg)] px-3 text-xs font-medium text-[var(--btn-primary-fg)] shadow-[var(--shadow-card)] transition-all duration-150 hover:bg-[var(--btn-primary-hover)]"
                      >
                        <span>{t('settings.app.releasesBannerCta')}</span>
                        <ArrowRight className="h-3.5 w-3.5" />
                      </Link>
                    </div>

                    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                      <Input
                        label={t('settings.app.winVer')}
                        value={strVal(draft, 'windows_version')}
                        onChange={(e) => updateField('windows_version', e.target.value)}
                        placeholder="1.0.0"
                      />
                      <Input
                        label={t('settings.app.winUrl')}
                        value={strVal(draft, 'windows_download_url')}
                        onChange={(e) => updateField('windows_download_url', e.target.value)}
                        placeholder="https://..."
                      />
                      <Input
                        label={t('settings.app.macVer')}
                        value={strVal(draft, 'macos_version')}
                        onChange={(e) => updateField('macos_version', e.target.value)}
                        placeholder="1.0.0"
                      />
                      <Input
                        label={t('settings.app.macUrl')}
                        value={strVal(draft, 'macos_download_url')}
                        onChange={(e) => updateField('macos_download_url', e.target.value)}
                        placeholder="https://..."
                      />
                      <Input
                        label={t('settings.app.androidVer')}
                        value={strVal(draft, 'android_version')}
                        onChange={(e) => updateField('android_version', e.target.value)}
                        placeholder="1.0.0"
                      />
                      <Input
                        label={t('settings.app.androidUrl')}
                        value={strVal(draft, 'android_download_url')}
                        onChange={(e) => updateField('android_download_url', e.target.value)}
                        placeholder="https://..."
                      />
                    </div>
                    <div className="border-t border-[var(--border-default)] pt-4">
                      <Textarea
                        label={t('settings.app.customHtml')}
                        hint={t('settings.app.customHtmlHint')}
                        rows={4}
                        value={strVal(draft, 'frontend_custom_html')}
                        onChange={(e) => updateField('frontend_custom_html', e.target.value)}
                        className="font-mono text-xs"
                      />
                    </div>
                  </CardContent>
                </Card>
              ) : null}

              {/* 8. Security & Captcha */}
              {section === 'safe' ? (
                <Card>
                  <CardHeader>
                    <div>
                      <CardTitle>{t(currentSectionMeta.labelKey)}</CardTitle>
                      <CardDescription>{t(currentSectionMeta.descKey)}</CardDescription>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-6">
                    <div className="space-y-3.5">
                      <Switch
                        checked={boolVal(draft, 'email_verify')}
                        onChange={(v) => updateField('email_verify', v)}
                        label={t('settings.safe.emailVerify')}
                      />
                      <Switch
                        checked={boolVal(draft, 'email_gmail_limit_enable')}
                        onChange={(v) => updateField('email_gmail_limit_enable', v)}
                        label={t('settings.safe.gmailLimit')}
                      />
                      <Switch
                        checked={boolVal(draft, 'safe_mode_enable')}
                        onChange={(v) => updateField('safe_mode_enable', v)}
                        label={t('settings.safe.safeMode')}
                        description={t('settings.safe.safeModeDesc')}
                      />
                      <Switch
                        checked={boolVal(draft, 'email_whitelist_enable')}
                        onChange={(v) => updateField('email_whitelist_enable', v)}
                        label={t('settings.safe.whitelistEnable')}
                      />
                    </div>

                    {boolVal(draft, 'email_whitelist_enable') ? (
                      <Textarea
                        label={t('settings.safe.whitelistDomains')}
                        rows={4}
                        value={strVal(draft, 'email_whitelist_suffix')}
                        onChange={(e) =>
                          updateField(
                            'email_whitelist_suffix',
                            e.target.value
                              .split('\n')
                              .map((s) => s.trim())
                              .filter(Boolean),
                          )
                        }
                        placeholder={'gmail.com\noutlook.com\nicloud.com'}
                        className="font-mono text-xs"
                      />
                    ) : null}

                    {/* Captcha */}
                    <div className="space-y-4 border-t border-[var(--border-default)] pt-5">
                      <Switch
                        checked={boolVal(draft, 'captcha_enable')}
                        onChange={(v) => {
                          updateField('captcha_enable', v);
                          if (v && !draft['captcha_type']) {
                            updateField('captcha_type', 'turnstile');
                          }
                        }}
                        label={t('settings.safe.captchaEnable')}
                      />
                      {boolVal(draft, 'captcha_enable') ? (
                        <div className="grid grid-cols-1 gap-4 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4 md:grid-cols-2">
                          <Select
                            label={t('settings.safe.captchaProvider')}
                            value={strVal(draft, 'captcha_type', 'turnstile')}
                            onChange={(e) => updateField('captcha_type', e.target.value)}
                            options={[
                              { value: 'turnstile', label: 'Cloudflare Turnstile' },
                              { value: 'recaptcha', label: 'reCAPTCHA v2' },
                              { value: 'recaptcha-v3', label: 'reCAPTCHA v3' },
                            ]}
                          />
                          {strVal(draft, 'captcha_type', 'turnstile') === 'turnstile' ? (
                            <>
                              <Input
                                label={t('settings.safe.turnstileSiteKey')}
                                hint="请在 Cloudflare Turnstile 后台将当前访问域名（不含端口，如 v5.yamatu.xyz）加入白名单"
                                value={strVal(draft, 'turnstile_site_key')}
                                onChange={(e) => {
                                  updateField('turnstile_site_key', e.target.value);
                                  if (strVal(draft, 'captcha_type', 'turnstile') === 'turnstile') {
                                    updateField('captcha_type', 'turnstile');
                                  }
                                }}
                              />
                              <Input
                                label={t('settings.safe.turnstileSecretKey')}
                                type="password"
                                value={strVal(draft, 'turnstile_secret_key')}
                                onChange={(e) => {
                                  updateField('turnstile_secret_key', e.target.value);
                                  if (strVal(draft, 'captcha_type', 'turnstile') === 'turnstile') {
                                    updateField('captcha_type', 'turnstile');
                                  }
                                }}
                              />
                            </>
                          ) : strVal(draft, 'captcha_type') === 'recaptcha-v3' ? (
                            <>
                              <Input
                                label={t('settings.safe.recaptchaV3SiteKey')}
                                value={strVal(draft, 'recaptcha_v3_site_key')}
                                onChange={(e) => updateField('recaptcha_v3_site_key', e.target.value)}
                              />
                              <Input
                                label={t('settings.safe.recaptchaV3SecretKey')}
                                type="password"
                                value={strVal(draft, 'recaptcha_v3_secret_key')}
                                onChange={(e) =>
                                  updateField('recaptcha_v3_secret_key', e.target.value)
                                }
                              />
                              <Input
                                label={t('settings.safe.recaptchaV3Threshold')}
                                type="number"
                                step="0.1"
                                min={0}
                                max={1}
                                value={numVal(draft, 'recaptcha_v3_score_threshold', 0.5)}
                                onChange={(e) =>
                                  updateField('recaptcha_v3_score_threshold', Number(e.target.value))
                                }
                              />
                            </>
                          ) : (
                            <>
                              <Input
                                label={t('settings.safe.recaptchaV2SiteKey')}
                                value={strVal(draft, 'recaptcha_site_key')}
                                onChange={(e) => updateField('recaptcha_site_key', e.target.value)}
                              />
                              <Input
                                label={t('settings.safe.recaptchaV2SecretKey')}
                                type="password"
                                value={strVal(draft, 'recaptcha_key')}
                                onChange={(e) => updateField('recaptcha_key', e.target.value)}
                              />
                            </>
                          )}
                        </div>
                      ) : null}
                    </div>

                    {/* Rate Limits */}
                    <div className="space-y-4 border-t border-[var(--border-default)] pt-5">
                      <Switch
                        checked={boolVal(draft, 'register_limit_by_ip_enable')}
                        onChange={(v) => updateField('register_limit_by_ip_enable', v)}
                        label={t('settings.safe.regLimitEnable')}
                      />
                      {boolVal(draft, 'register_limit_by_ip_enable') ? (
                        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                          <Input
                            label={t('settings.safe.regLimitCount')}
                            type="number"
                            min={1}
                            value={numVal(draft, 'register_limit_count', 3)}
                            onChange={(e) => updateField('register_limit_count', Number(e.target.value))}
                          />
                          <Input
                            label={t('settings.safe.regLimitWindow')}
                            type="number"
                            min={1}
                            value={numVal(draft, 'register_limit_expire', 60)}
                            onChange={(e) =>
                              updateField('register_limit_expire', Number(e.target.value))
                            }
                          />
                        </div>
                      ) : null}

                      <Switch
                        checked={boolVal(draft, 'password_limit_enable', true)}
                        onChange={(v) => updateField('password_limit_enable', v)}
                        label={t('settings.safe.pwdLimitEnable')}
                      />
                      {boolVal(draft, 'password_limit_enable', true) ? (
                        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                          <Input
                            label={t('settings.safe.pwdLimitCount')}
                            type="number"
                            min={1}
                            value={numVal(draft, 'password_limit_count', 5)}
                            onChange={(e) => updateField('password_limit_count', Number(e.target.value))}
                          />
                          <Input
                            label={t('settings.safe.pwdLimitWindow')}
                            type="number"
                            min={1}
                            value={numVal(draft, 'password_limit_expire', 60)}
                            onChange={(e) =>
                              updateField('password_limit_expire', Number(e.target.value))
                            }
                          />
                        </div>
                      ) : null}
                    </div>
                  </CardContent>
                </Card>
              ) : null}

              {/* 9. Server/Node & Stealth */}
              {section === 'server' ? (
                <Card>
                  <CardHeader>
                    <div>
                      <CardTitle>{t(currentSectionMeta.labelKey)}</CardTitle>
                      <CardDescription>{t(currentSectionMeta.descKey)}</CardDescription>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-6">
                    <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                      <Input
                        label={t('settings.server.token')}
                        value={strVal(draft, 'server_token')}
                        onChange={(e) => updateField('server_token', e.target.value)}
                        hint={t('settings.server.tokenHint')}
                        className="pr-28 font-mono text-xs"
                        rightAddon={
                          <div className="flex items-center gap-1">
                            <button
                              type="button"
                              onClick={async () => {
                                const val = strVal(draft, 'server_token');
                                if (!val) return;
                                if (await copyToClipboard(val)) {
                                  setTokenCopied(true);
                                  toast.success(t('settings.server.tokenCopied'));
                                  setTimeout(() => setTokenCopied(false), 1800);
                                }
                              }}
                              className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-xs font-medium text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
                              title={t('common.copy')}
                            >
                              {tokenCopied ? (
                                <Check className="h-3.5 w-3.5 text-emerald-500" />
                              ) : (
                                <Copy className="h-3.5 w-3.5" />
                              )}
                            </button>
                            <button
                              type="button"
                              onClick={() => updateField('server_token', generateRandomAlphaNum(28))}
                              className="rounded px-1.5 py-0.5 text-xs font-medium text-[var(--accent-primary)] hover:bg-[var(--accent-soft)] cursor-pointer"
                              title={t('settings.server.tokenGenTitle')}
                            >
                              {t('common.generate')}
                            </button>
                          </div>
                        }
                      />
                      <Select
                        label={t('settings.server.deviceMode')}
                        value={numVal(draft, 'device_limit_mode', 0)}
                        onChange={(e) => updateField('device_limit_mode', Number(e.target.value))}
                        options={[
                          { value: '0', label: t('settings.server.deviceStrict') },
                          { value: '1', label: t('settings.server.deviceRelaxed') },
                        ]}
                      />
                      <Input
                        label={t('settings.server.pullInterval')}
                        type="number"
                        min={10}
                        value={numVal(draft, 'server_pull_interval', 60)}
                        onChange={(e) => updateField('server_pull_interval', Number(e.target.value))}
                        hint={t('settings.server.pullIntervalHint')}
                      />
                      <Input
                        label={t('settings.server.pushInterval')}
                        type="number"
                        min={10}
                        value={numVal(draft, 'server_push_interval', 60)}
                        onChange={(e) => updateField('server_push_interval', Number(e.target.value))}
                        hint={t('settings.server.pushIntervalHint')}
                      />
                    </div>

                    <div className="space-y-4 border-t border-[var(--border-default)] pt-5">
                      <Switch
                        checked={boolVal(draft, 'server_ws_enable', true)}
                        onChange={(v) => updateField('server_ws_enable', v)}
                        label={t('settings.server.wsEnable')}
                        description={t('settings.server.wsEnableDesc')}
                      />
                      <Input
                        label={t('settings.server.wsUrl')}
                        value={strVal(draft, 'server_ws_url')}
                        onChange={(e) => updateField('server_ws_url', e.target.value)}
                        placeholder={t('settings.server.wsUrlPlaceholder')}
                      />
                    </div>

                    <div className="space-y-4 border-t border-[var(--border-default)] pt-5">
                      <div>
                        <div className="text-sm font-semibold text-[var(--ink-primary)]">
                          {t('settings.server.stealthTitle')}
                        </div>
                        <p className="mt-0.5 text-xs text-[var(--ink-muted)]">
                          {t('settings.server.stealthDesc')}
                        </p>
                      </div>
                      <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                        <Select
                          label={t('settings.server.decoyMode')}
                          value={strVal(draft, 'stealth_decoy_mode', 'none')}
                          onChange={(e) => updateField('stealth_decoy_mode', e.target.value)}
                          hint={t('settings.server.decoyModeHint')}
                          options={[
                            { value: 'none', label: t('settings.server.decoyNone') },
                            { value: 'nginx404', label: t('settings.server.decoy404') },
                            { value: 'static', label: t('settings.server.decoyStatic') },
                          ]}
                        />
                        <Input
                          label={t('settings.server.brandFallback')}
                          value={strVal(draft, 'stealth_brand_title', 'Portal')}
                          onChange={(e) => updateField('stealth_brand_title', e.target.value)}
                        />
                      </div>
                      <Switch
                        checked={boolVal(draft, 'stealth_hide_console_as_404', true)}
                        onChange={(v) => updateField('stealth_hide_console_as_404', v)}
                        label={t('settings.server.hideConsole404')}
                        description={t('settings.server.hideConsole404Desc')}
                      />
                    </div>
                  </CardContent>
                </Card>
              ) : null}

              {/* 10. Mail Templates */}
              {section === 'mail-templates' ? (
                <Card>
                  <CardHeader className="flex-col gap-3 sm:flex-row sm:items-center">
                    <div>
                      <CardTitle>{t('settings.mailTpl.title')}</CardTitle>
                      <CardDescription>{t('settings.mailTpl.desc')}</CardDescription>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => setMailResetConfirm(true)}
                        leftIcon={<RotateCcw className="h-3.5 w-3.5" />}
                      >
                        {t('settings.mailTpl.resetDefault')}
                      </Button>
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => setMailTestOpen(true)}
                        leftIcon={<Send className="h-3.5 w-3.5" />}
                      >
                        {t('settings.mailTpl.testSend')}
                      </Button>
                      <Button
                        size="sm"
                        loading={saveMailTplMut.isPending}
                        disabled={!mailDirty}
                        onClick={() => saveMailTplMut.mutate()}
                        leftIcon={<Save className="h-3.5 w-3.5" />}
                      >
                        {t('settings.mailTpl.save')}
                      </Button>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    <Tabs
                      value={activeMailTpl}
                      onChange={setActiveMailTpl}
                      items={(
                        mailTemplatesQuery.data ?? [
                          { name: 'verify', label: '', customized: false, updated_at: null },
                          { name: 'notify', label: '', customized: false, updated_at: null },
                          { name: 'remindExpire', label: '', customized: false, updated_at: null },
                          { name: 'remindTraffic', label: '', customized: false, updated_at: null },
                          { name: 'mailLogin', label: '', customized: false, updated_at: null },
                        ]
                      ).map((tpl) => ({
                        key: tpl.name,
                        label: getMailTemplateLabel(t, tpl.name, tpl.label),
                        badge: tpl.customized ? t('common.custom') : undefined,
                      }))}
                    />

                    {mailTemplateDetailQuery.isLoading ? (
                      <div className="flex h-64 items-center justify-center">
                        <Spinner size="lg" className="text-[var(--accent-primary)]" />
                      </div>
                    ) : (
                      <>
                        <Input
                          label={t('settings.mailTpl.subject')}
                          value={mailSubject}
                          onChange={(e) => {
                            setMailSubject(e.target.value);
                            setMailDirty(true);
                          }}
                        />

                        {/* Variable placeholder chips with localized descriptions */}
                        <div className="space-y-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-3">
                          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-[var(--ink-muted)]">
                            <span className="font-medium">{t('settings.mailTpl.insertVar')}</span>
                            <span>{t('settings.mailTpl.requiredHint')}</span>
                          </div>
                          <div className="flex flex-wrap items-center gap-1.5">
                            {(mailTemplateDetailQuery.data?.required_vars ?? []).map((v) => {
                              const desc = getMailVarDesc(t, v);
                              return (
                                <button
                                  key={`req-${v}`}
                                  type="button"
                                  onClick={() => {
                                    setMailContent((prev) => `${prev}{{${v}}}`);
                                    setMailDirty(true);
                                  }}
                                  className="inline-flex items-center gap-1.5 rounded-md border border-[var(--accent-primary)]/30 bg-[var(--accent-soft)] px-2 py-1 text-[11px] font-medium text-[var(--accent-primary)] transition-opacity hover:opacity-85 cursor-pointer"
                                >
                                  <code className="font-mono">{`{{${v}}}`}</code>
                                  {desc ? <span className="opacity-80">· {desc}</span> : null}
                                  <span>*</span>
                                </button>
                              );
                            })}
                            {(mailTemplateDetailQuery.data?.optional_vars ?? []).map((v) => {
                              const desc = getMailVarDesc(t, v);
                              return (
                                <button
                                  key={`opt-${v}`}
                                  type="button"
                                  onClick={() => {
                                    setMailContent((prev) => `${prev}{{${v}}}`);
                                    setMailDirty(true);
                                  }}
                                  className="inline-flex items-center gap-1.5 rounded-md border border-[var(--border-default)] bg-[var(--surface-card)] px-2 py-1 text-[11px] text-[var(--ink-secondary)] transition-colors hover:border-[var(--accent-primary)]/40 hover:text-[var(--ink-primary)] cursor-pointer"
                                >
                                  <code className="font-mono">{`{{${v}}}`}</code>
                                  {desc ? <span className="text-[var(--ink-muted)]">· {desc}</span> : null}
                                </button>
                              );
                            })}
                          </div>
                        </div>

                        {/* Split-Pane HTML Editor + Sandboxed Live Preview */}
                        <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
                          <div className="space-y-1.5">
                            <div className="flex items-center justify-between text-xs font-medium text-[var(--ink-secondary)]">
                              <span>{t('settings.mailTpl.htmlSource')}</span>
                              {mailDirty ? (
                                <Badge variant="warning" size="sm">
                                  {t('common.modified')}
                                </Badge>
                              ) : null}
                            </div>
                            <textarea
                              rows={18}
                              value={mailContent}
                              onChange={(e) => {
                                setMailContent(e.target.value);
                                setMailDirty(true);
                              }}
                              className="w-full rounded-xl border border-[var(--border-default)] bg-slate-950 p-3 font-mono text-xs leading-relaxed text-slate-100 focus:border-[var(--accent-primary)] focus:outline-none"
                            />
                          </div>
                          <div className="space-y-1.5">
                            <div className="flex items-center justify-between gap-2 text-xs font-medium text-[var(--ink-secondary)]">
                              <span>{t('settings.mailTpl.livePreview')}</span>
                              <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:text-emerald-400">
                                <ShieldCheck className="h-3 w-3" />
                                {t('settings.mailTpl.sandboxBadge')}
                              </span>
                            </div>
                            <iframe
                              title={t('settings.mailTpl.livePreview')}
                              sandbox=""
                              referrerPolicy="no-referrer"
                              srcDoc={mailContent}
                              className="h-[388px] w-full rounded-xl border border-[var(--border-default)] bg-white"
                            />
                          </div>
                        </div>
                      </>
                    )}
                  </CardContent>
                </Card>
              ) : null}

              {/* 11. Subscribe Templates */}
              {section === 'sub-templates' ? (
                <Card>
                  <CardHeader className="flex-col gap-3 sm:flex-row sm:items-center">
                    <div>
                      <CardTitle>{t('settings.subTpl.title')}</CardTitle>
                      <CardDescription>{t('settings.subTpl.desc')}</CardDescription>
                    </div>
                    <div className="flex items-center gap-2">
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => {
                          setSubDrafts((prev) => ({ ...prev, [activeSubClient]: '' }));
                          setSubDirty((prev) => ({ ...prev, [activeSubClient]: true }));
                          saveSubTplMut.mutate({ client: activeSubClient, content: '' });
                        }}
                        leftIcon={<RotateCcw className="h-3.5 w-3.5" />}
                      >
                        {t('settings.subTpl.resetDefault')}
                      </Button>
                      <Button
                        size="sm"
                        loading={saveSubTplMut.isPending}
                        onClick={() =>
                          saveSubTplMut.mutate({
                            client: activeSubClient,
                            content: subDrafts[activeSubClient] ?? '',
                          })
                        }
                        leftIcon={<Save className="h-3.5 w-3.5" />}
                      >
                        {t('settings.subTpl.save')}
                      </Button>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    <Tabs
                      value={activeSubClient}
                      onChange={setActiveSubClient}
                      items={SUB_CLIENTS.map((c) => ({
                        key: c.key,
                        label: c.label,
                        badge: subDirty[c.key] ? '*' : c.format,
                      }))}
                    />
                    {subTemplatesQuery.isLoading ? (
                      <div className="flex h-64 items-center justify-center">
                        <Spinner size="lg" className="text-[var(--accent-primary)]" />
                      </div>
                    ) : (
                      <textarea
                        rows={22}
                        value={subDrafts[activeSubClient] ?? ''}
                        onChange={(e) => {
                          const val = e.target.value;
                          setSubDrafts((prev) => ({ ...prev, [activeSubClient]: val }));
                          setSubDirty((prev) => ({ ...prev, [activeSubClient]: true }));
                        }}
                        placeholder={t('settings.subTpl.placeholder', {
                          client: activeSubClientLabel,
                        })}
                        className="w-full rounded-xl border border-[var(--border-default)] bg-slate-950 p-4 font-mono text-xs leading-relaxed text-slate-100 focus:border-[var(--accent-primary)] focus:outline-none"
                      />
                    )}
                  </CardContent>
                </Card>
              ) : null}
            </>
          )}
        </div>
      </div>

      {/* Test SMTP Email Modal */}
      <Modal
        open={testMailOpen}
        onClose={() => setTestMailOpen(false)}
        title={t('settings.email.testModalTitle')}
        description={t('settings.email.testModalDesc')}
        size="sm"
        footer={
          <>
            <Button variant="outline" onClick={() => setTestMailOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={testMailMut.isPending}
              onClick={() => testMailMut.mutate(testMailTo.trim() || undefined)}
              leftIcon={<Send className="h-3.5 w-3.5" />}
            >
              {t('settings.email.sendBtn')}
            </Button>
          </>
        }
      >
        <Input
          label={t('settings.email.recipientLabel')}
          type="email"
          value={testMailTo}
          onChange={(e) => setTestMailTo(e.target.value)}
          placeholder={t('settings.email.recipientPlaceholder')}
        />
      </Modal>

      {/* Test Mail Template Modal */}
      <Modal
        open={mailTestOpen}
        onClose={() => setMailTestOpen(false)}
        title={t('settings.mailTpl.testModalTitle', { name: activeMailLabel })}
        size="sm"
        footer={
          <>
            <Button variant="outline" onClick={() => setMailTestOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={testMailTplMut.isPending}
              onClick={() => testMailTplMut.mutate(mailTestTo.trim() || undefined)}
              leftIcon={<Send className="h-3.5 w-3.5" />}
            >
              {t('settings.mailTpl.testSend')}
            </Button>
          </>
        }
      >
        <Input
          label={t('settings.email.recipientLabel')}
          type="email"
          value={mailTestTo}
          onChange={(e) => setMailTestTo(e.target.value)}
          placeholder={t('settings.email.recipientPlaceholder')}
        />
      </Modal>

      <ConfirmDialog
        open={mailResetConfirm}
        onClose={() => setMailResetConfirm(false)}
        onConfirm={() => resetMailTplMut.mutate()}
        title={t('settings.mailTpl.resetConfirmTitle')}
        description={t('settings.mailTpl.resetConfirmDesc', { name: activeMailLabel })}
        confirmLabel={t('common.reset')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={resetMailTplMut.isPending}
      />
    </div>
  );
}
