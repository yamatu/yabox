import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Area,
  AreaChart,
  Bar,
  BarChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import {
  BarChart3,
  Copy,
  Download,
  Edit3,
  Eye,
  Gift,
  History,
  Plus,
  Search,
  Ticket,
  Trash2,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  createGiftCardTemplate,
  deleteGiftCardCode,
  deleteGiftCardTemplate,
  exportGiftCardCodes,
  generateGiftCardCodes,
  getConsolePlans,
  getGiftCardCodes,
  getGiftCardStats,
  getGiftCardTemplates,
  getGiftCardUsages,
  patchGiftCardCode,
  updateGiftCardTemplate,
} from '@/api/console';
import { cn } from '@/lib/cn';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  DEFAULT_PAGE_SIZE_OPTIONS,
  DataTable,
  Input,
  Modal,
  Select,
  Switch,
  Tabs,
  Textarea,
  copyToClipboard,
  formatBytes,
  formatCents,
  formatDateTime,
  usePersistedPageSize,
  type DataTableColumn,
} from '@/components/ui';
import type { GiftCardCodeStatus, GiftCardType } from '@/types/common';
import type {
  ConsoleGiftCardCodeDTO,
  ConsoleGiftCardTemplateDTO,
  ConsoleGiftCardUsageDTO,
  GiftCardRandomRewardItem,
} from '@/types/console';
import {
  ConsolePageHeader,
  centsToMajorInput,
  fromLocalDateTimeInput,
  majorInputToCents,
  showErrorToast,
  toLocalDateTimeInput,
  useCurrencySymbol,
} from './shared';
import { useOpsT, type OpsTranslationKey } from './consoleI18nOps';

const CARD_TYPE_KEYS: Record<GiftCardType, OpsTranslationKey> = {
  1: 'gc.type1',
  2: 'gc.type2',
  3: 'gc.type3',
  4: 'gc.type4',
};

const CODE_STATUS_META: Record<
  GiftCardCodeStatus,
  { key: OpsTranslationKey; variant: 'success' | 'neutral' | 'danger' | 'warning' }
> = {
  0: { key: 'gc.codeStatus0', variant: 'success' },
  1: { key: 'gc.codeStatus1', variant: 'neutral' },
  2: { key: 'gc.codeStatus2', variant: 'danger' },
  3: { key: 'gc.codeStatus3', variant: 'warning' },
};

export function GiftCardsPage() {
  const { t, dateLocale } = useOpsT();
  const queryClient = useQueryClient();
  const currency = useCurrencySymbol();

  const [tab, setTab] = useState<'templates' | 'codes' | 'usages' | 'stats'>('templates');

  // Template Modal state
  const [tplModalOpen, setTplModalOpen] = useState(false);
  const [editingTpl, setEditingTpl] = useState<ConsoleGiftCardTemplateDTO | null>(null);
  const [tplName, setTplName] = useState('');
  const [tplType, setTplType] = useState<GiftCardType>(1);
  const [tplSort, setTplSort] = useState('0');
  const [tplStatus, setTplStatus] = useState(true);
  const [tplDesc, setTplDesc] = useState('');
  const [tplColor, setTplColor] = useState('#4f46e5');
  const [tplIcon, setTplIcon] = useState('');
  const [tplBg, setTplBg] = useState('');
  // Conditions
  const [newUserOnly, setNewUserOnly] = useState(false);
  const [newUserMaxDays, setNewUserMaxDays] = useState('');
  const [paidUserOnly, setPaidUserOnly] = useState(false);
  const [requireInvite, setRequireInvite] = useState(false);
  // Limits
  const [maxPerUser, setMaxPerUser] = useState('1');
  const [cooldownHours, setCooldownHours] = useState('');
  const [inviteRewardRate, setInviteRewardRate] = useState('');
  // Rewards
  const [rewardBalance, setRewardBalance] = useState('');
  const [rewardTraffic, setRewardTraffic] = useState('');
  const [rewardExpireDays, setRewardExpireDays] = useState('');
  const [rewardDeviceLimit, setRewardDeviceLimit] = useState('');
  const [rewardResetPkg, setRewardResetPkg] = useState(false);
  const [rewardPlanId, setRewardPlanId] = useState('');
  const [rewardPlanDays, setRewardPlanDays] = useState('');
  const [randomPoolText, setRandomPoolText] = useState('[]');
  // Special / festival bonus
  const [specialStart, setSpecialStart] = useState('');
  const [specialEnd, setSpecialEnd] = useState('');
  const [festivalBonus, setFestivalBonus] = useState('');
  const [deleteTplTarget, setDeleteTplTarget] = useState<ConsoleGiftCardTemplateDTO | null>(null);
  const [tplErrors, setTplErrors] = useState<Record<string, string>>({});

  // Codes state
  const [codesPage, setCodesPage] = useState(1);
  const [codesPageSize, setCodesPageSize] = usePersistedPageSize('console.pageSize.gcCodes', 20);
  const [codesTplFilter, setCodesTplFilter] = useState('');
  const [codesStatusFilter, setCodesStatusFilter] = useState('');
  const [codesSearchInput, setCodesSearchInput] = useState('');
  const [codesSearch, setCodesSearch] = useState('');
  const [genOpen, setGenOpen] = useState(false);
  const [genTplId, setGenTplId] = useState('');
  const [genCount, setGenCount] = useState('10');
  const [genPrefix, setGenPrefix] = useState('GC-');
  const [genExpiresHours, setGenExpiresHours] = useState('');
  const [genMaxUsage, setGenMaxUsage] = useState('1');
  const [genErrors, setGenErrors] = useState<Record<string, string>>({});
  const [generatedCodes, setGeneratedCodes] = useState<string[] | null>(null);
  const [deleteCodeTarget, setDeleteCodeTarget] = useState<ConsoleGiftCardCodeDTO | null>(null);

  // Usages state
  const [usagesPage, setUsagesPage] = useState(1);
  const [usagesPageSize, setUsagesPageSize] = usePersistedPageSize('console.pageSize.gcUsages', 20);
  const [usagesSearchInput, setUsagesSearchInput] = useState('');
  const [usagesSearch, setUsagesSearch] = useState('');
  const [usageDetail, setUsageDetail] = useState<ConsoleGiftCardUsageDTO | null>(null);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setCodesSearch((prev) => {
        if (prev !== codesSearchInput) setCodesPage(1);
        return codesSearchInput;
      });
    }, 300);
    return () => window.clearTimeout(timer);
  }, [codesSearchInput]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setUsagesSearch((prev) => {
        if (prev !== usagesSearchInput) setUsagesPage(1);
        return usagesSearchInput;
      });
    }, 300);
    return () => window.clearTimeout(timer);
  }, [usagesSearchInput]);

  // Stats state
  const [statsStart, setStatsStart] = useState('');
  const [statsEnd, setStatsEnd] = useState('');

  const plansQuery = useQuery({ queryKey: ['console', 'plans'], queryFn: getConsolePlans });
  const templatesQuery = useQuery({
    queryKey: ['console', 'gc-templates'],
    queryFn: getGiftCardTemplates,
  });
  const codesQuery = useQuery({
    queryKey: [
      'console',
      'gc-codes',
      codesPage,
      codesPageSize,
      codesTplFilter,
      codesStatusFilter,
      codesSearch,
    ],
    queryFn: () =>
      getGiftCardCodes({
        page: codesPage,
        per_page: codesPageSize,
        template_id: codesTplFilter,
        status: codesStatusFilter,
        q: codesSearch.trim() || undefined,
      }),
    placeholderData: keepPreviousData,
    enabled: tab === 'codes',
  });
  const usagesQuery = useQuery({
    queryKey: ['console', 'gc-usages', usagesPage, usagesPageSize, usagesSearch],
    queryFn: () =>
      getGiftCardUsages({
        page: usagesPage,
        per_page: usagesPageSize,
        q: usagesSearch.trim() || undefined,
      }),
    placeholderData: keepPreviousData,
    enabled: tab === 'usages',
  });
  const statsQuery = useQuery({
    queryKey: ['console', 'gc-stats', statsStart, statsEnd],
    queryFn: () =>
      getGiftCardStats({
        start_date: statsStart || undefined,
        end_date: statsEnd || undefined,
      }),
    enabled: tab === 'stats',
  });

  const saveTplMut = useMutation({
    mutationFn: (payload: Omit<ConsoleGiftCardTemplateDTO, 'id' | 'created_at' | 'updated_at'>) =>
      editingTpl
        ? updateGiftCardTemplate(editingTpl.id, payload)
        : createGiftCardTemplate(payload),
    onSuccess: () => {
      toast.success(editingTpl ? t('gc.tplUpdated') : t('gc.tplCreated'));
      setTplModalOpen(false);
      void queryClient.invalidateQueries({ queryKey: ['console', 'gc-templates'] });
    },
    onError: (e) => showErrorToast(e, t('gc.tplSaveFailed')),
  });

  const deleteTplMut = useMutation({
    mutationFn: deleteGiftCardTemplate,
    onSuccess: () => {
      toast.success(t('gc.tplDeleted'));
      setDeleteTplTarget(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'gc-templates'] });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const genCodesMut = useMutation({
    mutationFn: generateGiftCardCodes,
    onSuccess: (res) => {
      toast.success(t('gc.codesGenerated', { count: res.count }));
      setGenOpen(false);
      setGeneratedCodes(res.codes);
      void queryClient.invalidateQueries({ queryKey: ['console', 'gc-codes'] });
    },
    onError: (e) => showErrorToast(e, t('gc.codesGenFailed')),
  });

  const toggleCodeMut = useMutation({
    mutationFn: ({ id, status }: { id: number; status: 0 | 2 }) => patchGiftCardCode(id, { status }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['console', 'gc-codes'] });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const deleteCodeMut = useMutation({
    mutationFn: deleteGiftCardCode,
    onSuccess: () => {
      toast.success(t('gc.codeDeleted'));
      setDeleteCodeTarget(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'gc-codes'] });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const openTemplateModal = (tpl: ConsoleGiftCardTemplateDTO | null) => {
    setEditingTpl(tpl);
    setTplErrors({});
    if (tpl) {
      setTplName(tpl.name);
      setTplType(tpl.type);
      setTplSort(String(tpl.sort ?? 0));
      setTplStatus(tpl.status);
      setTplDesc(tpl.description ?? '');
      setTplColor(tpl.theme_color ?? '#4f46e5');
      setTplIcon(tpl.icon ?? '');
      setTplBg(tpl.background_image ?? '');
      setNewUserOnly(Boolean(tpl.conditions?.new_user_only));
      setNewUserMaxDays(
        tpl.conditions?.new_user_max_days != null ? String(tpl.conditions.new_user_max_days) : '',
      );
      setPaidUserOnly(Boolean(tpl.conditions?.paid_user_only));
      setRequireInvite(Boolean(tpl.conditions?.require_invite));
      setMaxPerUser(
        tpl.limits?.max_use_per_user != null ? String(tpl.limits.max_use_per_user) : '',
      );
      setCooldownHours(tpl.limits?.cooldown_hours != null ? String(tpl.limits.cooldown_hours) : '');
      setInviteRewardRate(
        tpl.limits?.invite_reward_rate != null ? String(tpl.limits.invite_reward_rate) : '',
      );
      setRewardBalance(centsToMajorInput(tpl.rewards?.balance));
      setRewardTraffic(
        tpl.rewards?.transfer_enable != null
          ? String(Number((tpl.rewards.transfer_enable / 1073741824).toFixed(2)))
          : '',
      );
      setRewardExpireDays(tpl.rewards?.expire_days != null ? String(tpl.rewards.expire_days) : '');
      setRewardDeviceLimit(
        tpl.rewards?.device_limit != null ? String(tpl.rewards.device_limit) : '',
      );
      setRewardResetPkg(Boolean(tpl.rewards?.reset_package));
      setRewardPlanId(tpl.rewards?.plan_id != null ? String(tpl.rewards.plan_id) : '');
      setRewardPlanDays(
        tpl.rewards?.plan_validity_days != null ? String(tpl.rewards.plan_validity_days) : '',
      );
      setRandomPoolText(JSON.stringify(tpl.rewards?.random_rewards ?? [], null, 2));
      setSpecialStart(toLocalDateTimeInput(tpl.special_config?.start_time));
      setSpecialEnd(toLocalDateTimeInput(tpl.special_config?.end_time));
      setFestivalBonus(
        tpl.special_config?.festival_bonus != null ? String(tpl.special_config.festival_bonus) : '',
      );
    } else {
      setTplName('');
      setTplType(1);
      setTplSort('0');
      setTplStatus(true);
      setTplDesc('');
      setTplColor('#4f46e5');
      setTplIcon('');
      setTplBg('');
      setNewUserOnly(false);
      setNewUserMaxDays('');
      setPaidUserOnly(false);
      setRequireInvite(false);
      setMaxPerUser('1');
      setCooldownHours('');
      setInviteRewardRate('');
      setRewardBalance('');
      setRewardTraffic('');
      setRewardExpireDays('');
      setRewardDeviceLimit('');
      setRewardResetPkg(false);
      setRewardPlanId('');
      setRewardPlanDays('');
      setRandomPoolText(
        JSON.stringify(
          [
            { weight: 70, rewards: { transfer_enable: 21474836480 } },
            { weight: 30, rewards: { balance: 1000, expire_days: 7 } },
          ],
          null,
          2,
        ),
      );
      setSpecialStart('');
      setSpecialEnd('');
      setFestivalBonus('');
    }
    setTplModalOpen(true);
  };

  const handleSaveTemplate = (e?: FormEvent) => {
    e?.preventDefault();
    const errs: Record<string, string> = {};
    if (!tplName.trim()) {
      errs.tplName = t('gc.tplNameRequired');
    }
    let randomRewards: GiftCardRandomRewardItem[] | undefined;
    if (tplType === 3) {
      try {
        randomRewards = JSON.parse(randomPoolText) as GiftCardRandomRewardItem[];
        if (!Array.isArray(randomRewards)) throw new Error('invalid');
      } catch {
        errs.randomPool = t('gc.mysteryJsonInvalid');
      }
    }
    if (Object.keys(errs).length > 0) {
      setTplErrors(errs);
      return;
    }
    setTplErrors({});

    const balCents = majorInputToCents(rewardBalance);
    saveTplMut.mutate({
      name: tplName.trim(),
      type: tplType,
      description: tplDesc.trim() || null,
      status: tplStatus,
      sort: Number(tplSort) || 0,
      theme_color: tplColor || null,
      icon: tplIcon.trim() || null,
      background_image: tplBg.trim() || null,
      conditions: {
        new_user_only: newUserOnly,
        new_user_max_days: newUserMaxDays.trim() ? Number(newUserMaxDays) : null,
        paid_user_only: paidUserOnly,
        require_invite: requireInvite,
      },
      limits: {
        max_use_per_user: maxPerUser.trim() ? Number(maxPerUser) : null,
        cooldown_hours: cooldownHours.trim() ? Number(cooldownHours) : null,
        invite_reward_rate: inviteRewardRate.trim() ? Number(inviteRewardRate) : null,
      },
      rewards: {
        balance: balCents ?? undefined,
        transfer_enable: rewardTraffic.trim()
          ? Math.round(Number(rewardTraffic) * 1073741824)
          : undefined,
        expire_days: rewardExpireDays.trim() ? Number(rewardExpireDays) : undefined,
        device_limit: rewardDeviceLimit.trim() ? Number(rewardDeviceLimit) : undefined,
        reset_package: rewardResetPkg || undefined,
        plan_id: rewardPlanId ? Number(rewardPlanId) : undefined,
        plan_validity_days: rewardPlanDays.trim() ? Number(rewardPlanDays) : undefined,
        random_rewards: randomRewards,
      },
      special_config: {
        start_time: fromLocalDateTimeInput(specialStart),
        end_time: fromLocalDateTimeInput(specialEnd),
        festival_bonus: festivalBonus.trim() ? Number(festivalBonus) : null,
      },
    });
  };

  const tplColumns: DataTableColumn<ConsoleGiftCardTemplateDTO>[] = [
    {
      key: 'id',
      header: t('common.id'),
      render: (r) => <span className="font-mono text-xs tabular-nums">#{r.id}</span>,
    },
    {
      key: 'name',
      header: t('gc.colTemplate'),
      render: (r) => (
        <div className="flex items-center gap-2.5">
          <span
            className="h-2.5 w-2.5 shrink-0 rounded-full"
            style={{ backgroundColor: r.theme_color || '#4f46e5' }}
          />
          <div>
            <div className="font-medium text-[var(--ink-primary)]">{r.name}</div>
            {r.description ? (
              <div className="max-w-xs truncate text-xs text-[var(--ink-muted)]">
                {r.description}
              </div>
            ) : null}
          </div>
        </div>
      ),
    },
    {
      key: 'type',
      header: t('common.type'),
      render: (r) => (
        <Badge variant="neutral" size="sm">
          {CARD_TYPE_KEYS[r.type] ? t(CARD_TYPE_KEYS[r.type]) : String(r.type)}
        </Badge>
      ),
    },
    {
      key: 'status',
      header: t('common.status'),
      render: (r) => (
        <Badge variant={r.status ? 'success' : 'neutral'} size="sm" dot>
          {r.status ? t('common.active') : t('common.disabled')}
        </Badge>
      ),
    },
    {
      key: 'rewards',
      header: t('gc.colRewards'),
      render: (r) => {
        const parts: string[] = [];
        if (r.rewards?.balance) parts.push(formatCents(r.rewards.balance, currency));
        if (r.rewards?.transfer_enable) parts.push(formatBytes(r.rewards.transfer_enable));
        if (r.rewards?.expire_days) parts.push(t('gc.daysBonus', { days: r.rewards.expire_days }));
        if (r.rewards?.plan_id) parts.push(t('gc.planGrant', { id: r.rewards.plan_id }));
        if (r.type === 3) {
          parts.push(t('gc.mysteryTiers', { count: r.rewards?.random_rewards?.length ?? 0 }));
        }
        return <span className="text-xs tabular-nums">{parts.join(' · ') || t('common.custom')}</span>;
      },
    },
    {
      key: 'counts',
      header: t('gc.colCodesUsed'),
      render: (r) => (
        <span className="font-mono text-xs tabular-nums">
          {r.codes_count ?? 0} / {r.usages_count ?? 0}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (r) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            size="icon"
            variant="ghost"
            title={t('common.edit')}
            aria-label={t('common.edit')}
            onClick={() => openTemplateModal(r)}
            className="h-8 w-8"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('common.delete')}
            aria-label={t('common.delete')}
            onClick={() => setDeleteTplTarget(r)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const codeColumns: DataTableColumn<ConsoleGiftCardCodeDTO>[] = [
    {
      key: 'id',
      header: t('common.id'),
      render: (c) => <span className="font-mono text-xs tabular-nums">#{c.id}</span>,
    },
    {
      key: 'code',
      header: t('gc.colCode'),
      render: (c) => (
        <button
          type="button"
          onClick={async () => {
            const ok = await copyToClipboard(c.code);
            if (ok) toast.success(t('vouchers.codeCopied'));
          }}
          className="inline-flex items-center gap-1.5 font-mono text-xs font-medium hover:text-[var(--accent-primary)] cursor-pointer"
        >
          {c.code}
          <Copy className="h-3 w-3 opacity-60" />
        </button>
      ),
    },
    {
      key: 'template',
      header: t('gc.colTemplate'),
      render: (c) => <span className="text-xs">{c.template_name || `#${c.template_id}`}</span>,
    },
    {
      key: 'status',
      header: t('common.status'),
      render: (c) => {
        const m = CODE_STATUS_META[c.status];
        return (
          <Badge variant={m?.variant ?? 'neutral'} size="sm" dot>
            {m ? t(m.key) : String(c.status)}
          </Badge>
        );
      },
    },
    {
      key: 'usage',
      header: t('gc.colUsedMax'),
      render: (c) => (
        <span className="font-mono text-xs tabular-nums">
          {c.used_count} / {c.max_usage}
        </span>
      ),
    },
    {
      key: 'expires_at',
      header: t('gc.colExpires'),
      render: (c) => (
        <span className="text-xs tabular-nums text-[var(--ink-muted)]">
          {c.expires_at ? formatDateTime(c.expires_at, dateLocale) : t('common.never')}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (c) => (
        <div className="flex items-center justify-end gap-1">
          {c.status === 0 || c.status === 2 ? (
            <Button
              size="sm"
              variant="ghost"
              onClick={() => toggleCodeMut.mutate({ id: c.id, status: c.status === 0 ? 2 : 0 })}
            >
              {c.status === 0 ? t('common.disable') : t('common.enable')}
            </Button>
          ) : null}
          <Button
            size="icon"
            variant="ghost"
            title={t('common.delete')}
            aria-label={t('common.delete')}
            onClick={() => setDeleteCodeTarget(c)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const usageColumns: DataTableColumn<ConsoleGiftCardUsageDTO>[] = [
    {
      key: 'id',
      header: t('common.id'),
      render: (u) => <span className="font-mono text-xs tabular-nums">#{u.id}</span>,
    },
    {
      key: 'code',
      header: t('gc.colCode'),
      render: (u) => <span className="font-mono text-xs">{u.code}</span>,
    },
    {
      key: 'template_name',
      header: t('gc.colTemplate'),
      render: (u) => <span className="text-xs font-medium">{u.template_name}</span>,
    },
    {
      key: 'user_email',
      header: t('gc.colUser'),
      render: (u) => <span className="text-xs">{u.user_email}</span>,
    },
    {
      key: 'multiplier',
      header: t('gc.colMultiplier'),
      render: (u) => (
        <Badge variant="info" size="sm">
          {u.multiplier_applied}x
        </Badge>
      ),
    },
    {
      key: 'ip',
      header: t('common.ip'),
      render: (u) => <span className="font-mono text-xs text-[var(--ink-muted)]">{u.ip || '—'}</span>,
    },
    {
      key: 'created_at',
      header: t('gc.colRedeemedAt'),
      render: (u) => (
        <span className="text-xs whitespace-nowrap tabular-nums">
          {formatDateTime(u.created_at, dateLocale)}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('common.details'),
      align: 'right',
      render: (u) => (
        <Button
          size="icon"
          variant="ghost"
          title={t('common.viewDetails')}
          aria-label={t('common.viewDetails')}
          onClick={() => setUsageDetail(u)}
          className="h-8 w-8"
        >
          <Eye className="h-3.5 w-3.5" />
        </Button>
      ),
    },
  ];

  const st = statsQuery.data;
  const hasTrendData = useMemo(
    () => (st?.daily_trend ?? []).some((pt) => pt.count > 0),
    [st?.daily_trend],
  );
  const hasDistData = useMemo(
    () => (st?.type_distribution ?? []).some((pt) => pt.count > 0),
    [st?.type_distribution],
  );

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('gc.title')}
        description={t('gc.desc')}
        actions={
          tab === 'templates' ? (
            <Button
              size="sm"
              onClick={() => openTemplateModal(null)}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('gc.addTemplate')}
            </Button>
          ) : tab === 'codes' ? (
            <>
              <Button
                size="sm"
                variant="outline"
                onClick={() =>
                  exportGiftCardCodes({
                    template_id: codesTplFilter,
                    status: codesStatusFilter,
                    format: 'csv',
                  }).catch((e) => showErrorToast(e, t('common.exportFailed')))
                }
                leftIcon={<Download className="h-3.5 w-3.5" />}
              >
                {t('common.exportCsv')}
              </Button>
              <Button
                size="sm"
                onClick={() => {
                  setGenTplId(templatesQuery.data?.[0] ? String(templatesQuery.data[0].id) : '');
                  setGenOpen(true);
                }}
                leftIcon={<Plus className="h-3.5 w-3.5" />}
              >
                {t('gc.genCodes')}
              </Button>
            </>
          ) : null
        }
      />

      <Tabs
        value={tab}
        onChange={setTab}
        variant="underline"
        items={[
          { key: 'templates', label: t('gc.tabTemplates'), icon: <Gift className="h-4 w-4" /> },
          { key: 'codes', label: t('gc.tabCodes'), icon: <Ticket className="h-4 w-4" /> },
          { key: 'usages', label: t('gc.tabUsages'), icon: <History className="h-4 w-4" /> },
          { key: 'stats', label: t('gc.tabStats'), icon: <BarChart3 className="h-4 w-4" /> },
        ]}
      />

      {/* Tab 1: Templates */}
      {tab === 'templates' ? (
        <DataTable
          data={templatesQuery.data ?? []}
          columns={tplColumns}
          rowKey={(r) => r.id}
          loading={templatesQuery.isLoading}
          searchable
          searchPlaceholder={t('gc.searchTemplates')}
          emptyTitle={t('gc.emptyTemplates')}
          emptyDescription={t('gc.emptyTemplatesDesc')}
          emptyAction={
            <Button
              size="sm"
              onClick={() => openTemplateModal(null)}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('gc.addTemplate')}
            </Button>
          }
        />
      ) : null}

      {/* Tab 2: Codes */}
      {tab === 'codes' ? (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="relative min-w-[220px] flex-1 max-w-sm">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--ink-muted)]" />
              <input
                type="text"
                value={codesSearchInput}
                onChange={(e) => setCodesSearchInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    setCodesSearch(codesSearchInput);
                    setCodesPage(1);
                  }
                }}
                placeholder={t('gc.searchCodes')}
                className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] pl-9 pr-8 text-sm text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]/80 transition-colors focus:border-[var(--ink-primary)]/45 focus:outline-none focus:ring-2 focus:ring-[var(--accent-primary)]/15"
              />
              {codesSearchInput ? (
                <button
                  type="button"
                  onClick={() => {
                    setCodesSearchInput('');
                    setCodesSearch('');
                    setCodesPage(1);
                  }}
                  aria-label={t('common.clearSearch')}
                  className="absolute right-2 top-1/2 flex h-5 w-5 -translate-y-1/2 items-center justify-center rounded-md text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              ) : null}
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              {(
                [
                  { key: '', label: t('gc.allStatus') },
                  { key: '0', label: t('gc.codeStatus0') },
                  { key: '1', label: t('gc.codeStatus1') },
                  { key: '2', label: t('gc.codeStatus2') },
                  { key: '3', label: t('gc.codeStatus3') },
                ] as const
              ).map((chip) => {
                const active = codesStatusFilter === chip.key;
                return (
                  <button
                    key={chip.key || 'all'}
                    type="button"
                    onClick={() => {
                      setCodesStatusFilter(chip.key);
                      setCodesPage(1);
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
              <Select
                value={codesTplFilter}
                onChange={(e) => {
                  setCodesTplFilter(e.target.value);
                  setCodesPage(1);
                }}
                options={[
                  { value: '', label: t('gc.allTemplates') },
                  ...(templatesQuery.data ?? []).map((tpl) => ({
                    value: String(tpl.id),
                    label: tpl.name,
                  })),
                ]}
                className="h-8 text-xs"
              />
            </div>
          </div>

          <DataTable
            data={codesQuery.data?.items ?? []}
            columns={codeColumns}
            rowKey={(c) => c.id}
            loading={codesQuery.isLoading}
            emptyTitle={t('gc.emptyCodes')}
            emptyDescription={t('gc.emptyCodesDesc')}
            emptyAction={
              <Button
                size="sm"
                onClick={() => {
                  setGenTplId(templatesQuery.data?.[0] ? String(templatesQuery.data[0].id) : '');
                  setGenErrors({});
                  setGenOpen(true);
                }}
                leftIcon={<Plus className="h-3.5 w-3.5" />}
              >
                {t('gc.genCodes')}
              </Button>
            }
            pagination={
              codesQuery.data
                ? {
                    page: codesPage,
                    perPage: codesQuery.data.meta.per_page,
                    total: codesQuery.data.meta.total,
                    totalPages: codesQuery.data.meta.total_pages,
                    pageSize: codesPageSize,
                    pageSizeOptions: DEFAULT_PAGE_SIZE_OPTIONS,
                    onPageChange: setCodesPage,
                    onPageSizeChange: (next) => {
                      setCodesPageSize(next);
                      setCodesPage(1);
                    },
                  }
                : undefined
            }
          />
        </div>
      ) : null}

      {/* Tab 3: Usages */}
      {tab === 'usages' ? (
        <div className="space-y-3">
          <div className="relative max-w-sm">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--ink-muted)]" />
            <input
              type="text"
              value={usagesSearchInput}
              onChange={(e) => setUsagesSearchInput(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  setUsagesSearch(usagesSearchInput);
                  setUsagesPage(1);
                }
              }}
              placeholder={t('gc.searchUsages')}
              className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] pl-9 pr-8 text-sm text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]/80 transition-colors focus:border-[var(--ink-primary)]/45 focus:outline-none focus:ring-2 focus:ring-[var(--accent-primary)]/15"
            />
            {usagesSearchInput ? (
              <button
                type="button"
                onClick={() => {
                  setUsagesSearchInput('');
                  setUsagesSearch('');
                  setUsagesPage(1);
                }}
                aria-label={t('common.clearSearch')}
                className="absolute right-2 top-1/2 flex h-5 w-5 -translate-y-1/2 items-center justify-center rounded-md text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            ) : null}
          </div>

          <DataTable
            data={usagesQuery.data?.items ?? []}
            columns={usageColumns}
            rowKey={(u) => u.id}
            loading={usagesQuery.isLoading}
            emptyTitle={t('gc.emptyUsages')}
            pagination={
              usagesQuery.data
                ? {
                    page: usagesPage,
                    perPage: usagesQuery.data.meta.per_page,
                    total: usagesQuery.data.meta.total,
                    totalPages: usagesQuery.data.meta.total_pages,
                    pageSize: usagesPageSize,
                    pageSizeOptions: DEFAULT_PAGE_SIZE_OPTIONS,
                    onPageChange: setUsagesPage,
                    onPageSizeChange: (next) => {
                      setUsagesPageSize(next);
                      setUsagesPage(1);
                    },
                  }
                : undefined
            }
          />
        </div>
      ) : null}

      {/* Tab 4: Statistics */}
      {tab === 'stats' ? (
        <div className="space-y-5">
          <div className="flex flex-wrap items-center gap-2">
            <Input
              type="date"
              value={statsStart}
              onChange={(e) => setStatsStart(e.target.value)}
              className="h-9 text-xs"
            />
            <span className="text-xs text-[var(--ink-muted)]">{t('common.to')}</span>
            <Input
              type="date"
              value={statsEnd}
              onChange={(e) => setStatsEnd(e.target.value)}
              className="h-9 text-xs"
            />
          </div>

          <div className="grid grid-cols-2 gap-3.5 sm:grid-cols-3 lg:grid-cols-5">
            {[
              { label: t('gc.statTotalTpls'), val: st?.total_templates ?? 0 },
              { label: t('gc.statActiveTpls'), val: st?.active_templates ?? 0 },
              { label: t('gc.statTotalCodes'), val: st?.total_codes ?? 0 },
              { label: t('gc.statUsedCodes'), val: st?.used_codes ?? 0 },
              { label: t('gc.statTotalUsages'), val: st?.total_usages ?? 0 },
            ].map((item) => (
              <div
                key={item.label}
                className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4"
              >
                <div className="text-xs text-[var(--ink-muted)]">{item.label}</div>
                <div className="mt-2 text-xl font-semibold tabular-nums text-[var(--ink-primary)]">
                  {item.val}
                </div>
              </div>
            ))}
          </div>

          <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
            <Card>
              <CardHeader>
                <CardTitle>{t('gc.dailyTrend')}</CardTitle>
              </CardHeader>
              <CardContent>
                {!hasTrendData ? (
                  <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-[var(--border-default)] bg-[var(--surface-subtle)]/25 py-10 text-center text-xs text-[var(--ink-muted)]">
                    {t('gc.statsEmpty')}
                  </div>
                ) : (
                  <div className="h-64 w-full">
                    <ResponsiveContainer width="100%" height="100%">
                      <AreaChart data={st?.daily_trend ?? []}>
                        <CartesianGrid
                          vertical={false}
                          strokeDasharray="3 3"
                          stroke="var(--border-default)"
                        />
                        <XAxis dataKey="date" tick={{ fontSize: 11 }} stroke="var(--ink-muted)" />
                        <YAxis
                          tick={{ fontSize: 11 }}
                          stroke="var(--ink-muted)"
                          allowDecimals={false}
                        />
                        <Tooltip
                          contentStyle={{
                            backgroundColor: 'var(--surface-card)',
                            borderColor: 'var(--border-default)',
                            borderRadius: '10px',
                            fontSize: '12px',
                          }}
                        />
                        <Area
                          type="monotone"
                          dataKey="count"
                          name={t('gc.redemptionsSeries')}
                          stroke="#4f46e5"
                          fill="#4f46e5"
                          fillOpacity={0.16}
                        />
                      </AreaChart>
                    </ResponsiveContainer>
                  </div>
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>{t('gc.byCardType')}</CardTitle>
              </CardHeader>
              <CardContent>
                {!hasDistData ? (
                  <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-[var(--border-default)] bg-[var(--surface-subtle)]/25 py-10 text-center text-xs text-[var(--ink-muted)]">
                    {t('gc.statsEmpty')}
                  </div>
                ) : (
                  <div className="h-64 w-full">
                    <ResponsiveContainer width="100%" height="100%">
                      <BarChart data={st?.type_distribution ?? []}>
                        <CartesianGrid
                          vertical={false}
                          strokeDasharray="3 3"
                          stroke="var(--border-default)"
                        />
                        <XAxis dataKey="label" tick={{ fontSize: 11 }} stroke="var(--ink-muted)" />
                        <YAxis
                          tick={{ fontSize: 11 }}
                          stroke="var(--ink-muted)"
                          allowDecimals={false}
                        />
                        <Tooltip
                          contentStyle={{
                            backgroundColor: 'var(--surface-card)',
                            borderColor: 'var(--border-default)',
                            borderRadius: '10px',
                            fontSize: '12px',
                          }}
                        />
                        <Bar
                          dataKey="count"
                          name={t('gc.countSeries')}
                          fill="#10b981"
                          radius={[5, 5, 0, 0]}
                        />
                      </BarChart>
                    </ResponsiveContainer>
                  </div>
                )}
              </CardContent>
            </Card>
          </div>
        </div>
      ) : null}

      {/* Template Create/Edit Modal */}
      <Modal
        open={tplModalOpen}
        onClose={() => setTplModalOpen(false)}
        title={
          editingTpl ? t('gc.editTplTitle', { id: editingTpl.id }) : t('gc.createTplTitle')
        }
        size="xl"
        footer={
          <>
            <Button variant="outline" onClick={() => setTplModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button loading={saveTplMut.isPending} onClick={() => handleSaveTemplate()}>
              {t('gc.saveTplBtn')}
            </Button>
          </>
        }
      >
        <form onSubmit={handleSaveTemplate} className="space-y-5">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
            <Input
              label={t('gc.tplName')}
              required
              value={tplName}
              error={tplErrors.tplName}
              onChange={(e) => {
                setTplName(e.target.value);
                setTplErrors((prev) => ({ ...prev, tplName: '' }));
              }}
            />
            <Select
              label={t('gc.cardType')}
              value={String(tplType)}
              onChange={(e) => setTplType(Number(e.target.value) as GiftCardType)}
              options={[
                { value: '1', label: t('gc.type1Full') },
                { value: '2', label: t('gc.type2') },
                { value: '3', label: t('gc.type3') },
                { value: '4', label: t('gc.type4') },
              ]}
            />
            <Input
              label={t('gc.sortPriority')}
              type="number"
              value={tplSort}
              onChange={(e) => setTplSort(e.target.value)}
            />
          </div>

          <Textarea
            label={t('gc.description')}
            rows={2}
            value={tplDesc}
            onChange={(e) => setTplDesc(e.target.value)}
          />

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
            <Input
              label={t('gc.themeColor')}
              type="color"
              value={tplColor}
              onChange={(e) => setTplColor(e.target.value)}
            />
            <Input
              label={t('gc.iconUrl')}
              value={tplIcon}
              onChange={(e) => setTplIcon(e.target.value)}
            />
            <Input
              label={t('gc.bgUrl')}
              value={tplBg}
              onChange={(e) => setTplBg(e.target.value)}
            />
          </div>

          {/* Rewards */}
          <div className="space-y-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
            <div className="text-sm font-semibold text-[var(--ink-primary)]">
              {t('gc.rewardsPayload')}
            </div>
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
              <Input
                label={t('gc.rewardBalance', { currency })}
                type="number"
                step="0.01"
                value={rewardBalance}
                onChange={(e) => setRewardBalance(e.target.value)}
              />
              <Input
                label={t('gc.rewardTraffic')}
                type="number"
                value={rewardTraffic}
                onChange={(e) => setRewardTraffic(e.target.value)}
              />
              <Input
                label={t('gc.rewardExtendDays')}
                type="number"
                value={rewardExpireDays}
                onChange={(e) => setRewardExpireDays(e.target.value)}
              />
              <Input
                label={t('gc.rewardDeviceLimit')}
                type="number"
                value={rewardDeviceLimit}
                onChange={(e) => setRewardDeviceLimit(e.target.value)}
              />
              <Select
                label={t('gc.rewardGrantPlan')}
                value={rewardPlanId}
                onChange={(e) => setRewardPlanId(e.target.value)}
                options={[
                  { value: '', label: t('common.none') },
                  ...(plansQuery.data ?? []).map((p) => ({ value: String(p.id), label: p.name })),
                ]}
              />
              <Input
                label={t('gc.rewardPlanDays')}
                type="number"
                value={rewardPlanDays}
                onChange={(e) => setRewardPlanDays(e.target.value)}
              />
            </div>
            <Switch
              checked={rewardResetPkg}
              onChange={setRewardResetPkg}
              label={t('gc.rewardResetUsed')}
            />
            {tplType === 3 ? (
              <Textarea
                label={t('gc.mysteryPoolLabel')}
                rows={5}
                value={randomPoolText}
                error={tplErrors.randomPool}
                onChange={(e) => {
                  setRandomPoolText(e.target.value);
                  setTplErrors((prev) => ({ ...prev, randomPool: '' }));
                }}
                className="font-mono text-xs"
              />
            ) : null}
          </div>

          {/* Conditions & Limits */}
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div className="space-y-3 rounded-xl border border-[var(--border-default)] p-3.5">
              <div className="text-xs font-semibold uppercase text-[var(--ink-muted)]">
                {t('gc.eligibility')}
              </div>
              <Switch checked={newUserOnly} onChange={setNewUserOnly} label={t('gc.newUserOnly')} />
              <Input
                label={t('gc.newUserMaxDays')}
                type="number"
                value={newUserMaxDays}
                onChange={(e) => setNewUserMaxDays(e.target.value)}
              />
              <Switch
                checked={paidUserOnly}
                onChange={setPaidUserOnly}
                label={t('gc.paidUserOnly')}
              />
              <Switch
                checked={requireInvite}
                onChange={setRequireInvite}
                label={t('gc.requireInvite')}
              />
            </div>

            <div className="space-y-3 rounded-xl border border-[var(--border-default)] p-3.5">
              <div className="text-xs font-semibold uppercase text-[var(--ink-muted)]">
                {t('gc.limitsFestival')}
              </div>
              <Input
                label={t('gc.maxPerUser')}
                type="number"
                value={maxPerUser}
                onChange={(e) => setMaxPerUser(e.target.value)}
              />
              <Input
                label={t('gc.cooldownHours')}
                type="number"
                value={cooldownHours}
                onChange={(e) => setCooldownHours(e.target.value)}
              />
              <Input
                label={t('gc.inviteRewardRate')}
                type="number"
                value={inviteRewardRate}
                onChange={(e) => setInviteRewardRate(e.target.value)}
              />
              <Input
                label={t('gc.festivalBonus')}
                type="number"
                step="0.1"
                value={festivalBonus}
                onChange={(e) => setFestivalBonus(e.target.value)}
              />
              <div className="grid grid-cols-2 gap-2">
                <Input
                  label={t('gc.bonusStart')}
                  type="datetime-local"
                  value={specialStart}
                  onChange={(e) => setSpecialStart(e.target.value)}
                />
                <Input
                  label={t('gc.bonusEnd')}
                  type="datetime-local"
                  value={specialEnd}
                  onChange={(e) => setSpecialEnd(e.target.value)}
                />
              </div>
            </div>
          </div>

          <Switch checked={tplStatus} onChange={setTplStatus} label={t('gc.tplEnabled')} />
          <button type="submit" className="hidden" aria-hidden="true" />
        </form>
      </Modal>

      {/* Generate Codes Modal */}
      <Modal
        open={genOpen}
        onClose={() => setGenOpen(false)}
        title={t('gc.genModalTitle')}
        size="sm"
        footer={
          <>
            <Button variant="outline" onClick={() => setGenOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={genCodesMut.isPending}
              onClick={() => {
                const errs: Record<string, string> = {};
                if (!genTplId) errs.tpl = t('gc.selectTplRequired');
                const qty = Number(genCount);
                if (!Number.isInteger(qty) || qty < 1 || qty > 1000) errs.qty = t('gc.qtyInvalid');
                if (Object.keys(errs).length > 0) {
                  setGenErrors(errs);
                  return;
                }
                setGenErrors({});
                genCodesMut.mutate({
                  template_id: Number(genTplId),
                  count: qty,
                  prefix: genPrefix.trim() || undefined,
                  expires_hours: genExpiresHours.trim() ? Number(genExpiresHours) : null,
                  max_usage: Math.max(1, Number(genMaxUsage) || 1),
                });
              }}
            >
              {t('gc.genBtn')}
            </Button>
          </>
        }
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            const errs: Record<string, string> = {};
            if (!genTplId) errs.tpl = t('gc.selectTplRequired');
            const qty = Number(genCount);
            if (!Number.isInteger(qty) || qty < 1 || qty > 1000) errs.qty = t('gc.qtyInvalid');
            if (Object.keys(errs).length > 0) {
              setGenErrors(errs);
              return;
            }
            setGenErrors({});
            genCodesMut.mutate({
              template_id: Number(genTplId),
              count: qty,
              prefix: genPrefix.trim() || undefined,
              expires_hours: genExpiresHours.trim() ? Number(genExpiresHours) : null,
              max_usage: Math.max(1, Number(genMaxUsage) || 1),
            });
          }}
          className="space-y-4"
        >
          <Select
            label={t('gc.colTemplate')}
            required
            value={genTplId}
            error={genErrors.tpl}
            onChange={(e) => {
              setGenTplId(e.target.value);
              setGenErrors((prev) => ({ ...prev, tpl: '' }));
            }}
            options={(templatesQuery.data ?? []).map((tpl) => ({
              value: String(tpl.id),
              label: tpl.name,
            }))}
          />
          <Input
            label={t('gc.qty')}
            type="number"
            min={1}
            max={1000}
            value={genCount}
            error={genErrors.qty}
            onChange={(e) => {
              setGenCount(e.target.value);
              setGenErrors((prev) => ({ ...prev, qty: '' }));
            }}
          />
          <Input
            label={t('gc.codePrefix')}
            value={genPrefix}
            onChange={(e) => setGenPrefix(e.target.value)}
          />
          <Input
            label={t('gc.expiresHours')}
            type="number"
            min={1}
            value={genExpiresHours}
            onChange={(e) => setGenExpiresHours(e.target.value)}
          />
          <Input
            label={t('gc.maxUsesPerCode')}
            type="number"
            min={1}
            value={genMaxUsage}
            onChange={(e) => setGenMaxUsage(e.target.value)}
          />
          <button type="submit" className="hidden" aria-hidden="true" />
        </form>
      </Modal>

      {/* Generated Codes Modal */}
      <Modal
        open={Boolean(generatedCodes)}
        onClose={() => setGeneratedCodes(null)}
        title={t('gc.generatedModalTitle', { count: generatedCodes?.length ?? 0 })}
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setGeneratedCodes(null)}>
              {t('common.close')}
            </Button>
            <Button
              onClick={async () => {
                if (!generatedCodes) return;
                const ok = await copyToClipboard(generatedCodes.join('\n'));
                if (ok) toast.success(t('vouchers.allCopied'));
              }}
              leftIcon={<Copy className="h-3.5 w-3.5" />}
            >
              {t('common.copyAll')}
            </Button>
          </>
        }
      >
        <pre className="max-h-72 overflow-auto rounded-xl bg-slate-950 p-3.5 font-mono text-xs text-slate-100">
          {(generatedCodes ?? []).join('\n')}
        </pre>
      </Modal>

      {/* Usage Detail Modal */}
      <Modal
        open={Boolean(usageDetail)}
        onClose={() => setUsageDetail(null)}
        title={
          usageDetail
            ? t('gc.usageDetailTitle', { id: usageDetail.id })
            : t('gc.usageDetailFallback')
        }
        size="md"
      >
        {usageDetail ? (
          <div className="space-y-3 text-xs">
            <div className="grid grid-cols-2 gap-2 rounded-xl bg-[var(--surface-subtle)] p-3">
              <div>
                <span className="text-[var(--ink-muted)]">{t('gc.colCode')}</span>{' '}
                <strong className="font-mono">{usageDetail.code}</strong>
              </div>
              <div>
                <span className="text-[var(--ink-muted)]">{t('gc.colUser')}</span>{' '}
                <strong>{usageDetail.user_email}</strong>
              </div>
              <div>
                <span className="text-[var(--ink-muted)]">{t('gc.colMultiplier')}</span>{' '}
                <strong>{usageDetail.multiplier_applied}x</strong>
              </div>
              <div>
                <span className="text-[var(--ink-muted)]">{t('common.ip')}</span>{' '}
                <strong className="font-mono">{usageDetail.ip || '—'}</strong>
              </div>
            </div>
            <div>
              <div className="mb-1 font-semibold">{t('gc.rewardsGranted')}</div>
              <pre className="rounded-xl bg-slate-950 p-3 font-mono text-xs text-slate-100">
                {JSON.stringify(usageDetail.rewards_given, null, 2)}
              </pre>
            </div>
            {usageDetail.invite_rewards ? (
              <div>
                <div className="mb-1 font-semibold">{t('gc.inviterRewards')}</div>
                <pre className="rounded-xl bg-slate-950 p-3 font-mono text-xs text-slate-100">
                  {JSON.stringify(usageDetail.invite_rewards, null, 2)}
                </pre>
              </div>
            ) : null}
          </div>
        ) : null}
      </Modal>

      <ConfirmDialog
        open={Boolean(deleteTplTarget)}
        onClose={() => setDeleteTplTarget(null)}
        onConfirm={() => {
          if (deleteTplTarget) deleteTplMut.mutate(deleteTplTarget.id);
        }}
        title={t('gc.deleteTplTitle')}
        description={t('gc.deleteTplDesc', { name: deleteTplTarget?.name ?? '' })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteTplMut.isPending}
      />

      <ConfirmDialog
        open={Boolean(deleteCodeTarget)}
        onClose={() => setDeleteCodeTarget(null)}
        onConfirm={() => {
          if (deleteCodeTarget) deleteCodeMut.mutate(deleteCodeTarget.id);
        }}
        title={t('gc.deleteCodeTitle')}
        description={t('gc.deleteCodeDesc', { code: deleteCodeTarget?.code ?? '' })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteCodeMut.isPending}
      />
    </div>
  );
}
