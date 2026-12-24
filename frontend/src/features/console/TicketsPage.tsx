import { useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Activity,
  CheckCircle2,
  MessageSquare,
  Receipt,
  Search,
  Send,
  User,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  closeConsoleCase,
  getConsoleCaseDetail,
  getConsoleCases,
  getConsoleUser,
  getUserTrafficStats,
  replyConsoleCase,
} from '@/api/console';
import { cn } from '@/lib/cn';
import { runtime } from '@/lib/runtime';
import {
  Badge,
  Button,
  ConfirmDialog,
  Drawer,
  Select,
  Spinner,
  Tabs,
  formatBytes,
  formatCents,
  formatDateTime,
  formatRelativeTime,
} from '@/components/ui';
import type { TicketLevel, TicketStatus } from '@/types/common';
import { ConsolePageHeader, showErrorToast, useCurrencySymbol } from './shared';
import { useOpsT, type OpsTranslationKey } from './consoleI18nOps';

const LEVEL_META: Record<
  TicketLevel,
  { key: OpsTranslationKey; variant: 'neutral' | 'warning' | 'danger' }
> = {
  0: { key: 'tickets.level0', variant: 'neutral' },
  1: { key: 'tickets.level1', variant: 'warning' },
  2: { key: 'tickets.level2', variant: 'danger' },
};

export function TicketsPage() {
  const { t, dateLocale } = useOpsT();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const currency = useCurrencySymbol();
  const basePath = runtime.consolePrefix.replace(/\/+$/, '');

  const [statusTab, setStatusTab] = useState<'0' | '1'>('0');
  const [levelFilter, setLevelFilter] = useState<TicketLevel | ''>('');
  const [onlyAwaiting, setOnlyAwaiting] = useState(false);
  const [searchInput, setSearchInput] = useState('');
  const [search, setSearch] = useState('');
  const [selectedId, setSelectedId] = useState<number | null>(null);
  const [replyText, setReplyText] = useState('');
  const [closeConfirmOpen, setCloseConfirmOpen] = useState(false);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setSearch(searchInput);
    }, 300);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  // Side inspector drawer for user / traffic context
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [inspectorTab, setInspectorTab] = useState<'user' | 'traffic'>('user');
  const chatEndRef = useRef<HTMLDivElement | null>(null);

  const casesQuery = useQuery({
    queryKey: ['console', 'cases', statusTab, levelFilter, search],
    queryFn: () =>
      getConsoleCases({
        status: Number(statusTab) as TicketStatus,
        level: levelFilter,
        q: search.trim() || undefined,
        per_page: 50,
      }),
    refetchInterval: 5_000,
  });

  const rawCases = casesQuery.data?.items ?? [];
  const awaitingCount = useMemo(
    () => rawCases.filter((c) => c.status === 0 && c.reply_status === 0).length,
    [rawCases],
  );
  const cases = useMemo(() => {
    if (statusTab === '0' && onlyAwaiting) {
      return rawCases.filter((c) => c.reply_status === 0);
    }
    return rawCases;
  }, [rawCases, statusTab, onlyAwaiting]);

  useEffect(() => {
    if (!selectedId && cases.length > 0) {
      setSelectedId(cases[0].id);
    }
  }, [cases, selectedId]);

  const detailQuery = useQuery({
    queryKey: ['console', 'case-detail', selectedId],
    queryFn: () => getConsoleCaseDetail(selectedId!),
    enabled: Boolean(selectedId),
    refetchInterval: 5_000,
  });

  const activeCase = detailQuery.data;

  const userContextQuery = useQuery({
    queryKey: ['console', 'ticket-user', activeCase?.user_id],
    queryFn: () => getConsoleUser(activeCase!.user_id),
    enabled: inspectorOpen && Boolean(activeCase?.user_id),
  });

  const userTrafficQuery = useQuery({
    queryKey: ['console', 'ticket-user-traffic', activeCase?.user_id],
    queryFn: () => getUserTrafficStats({ user_id: activeCase!.user_id, page: 1, per_page: 15 }),
    enabled: inspectorOpen && inspectorTab === 'traffic' && Boolean(activeCase?.user_id),
  });

  useEffect(() => {
    chatEndRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [activeCase?.messages?.length]);

  const replyMut = useMutation({
    mutationFn: () => replyConsoleCase(selectedId!, replyText.trim()),
    onSuccess: () => {
      setReplyText('');
      void queryClient.invalidateQueries({ queryKey: ['console', 'case-detail', selectedId] });
      void queryClient.invalidateQueries({ queryKey: ['console', 'cases'] });
    },
    onError: (e) => showErrorToast(e, t('tickets.replyFailed')),
  });

  const closeMut = useMutation({
    mutationFn: () => closeConsoleCase(selectedId!),
    onSuccess: () => {
      toast.success(t('tickets.closedToast'));
      setCloseConfirmOpen(false);
      void queryClient.invalidateQueries({ queryKey: ['console', 'case-detail', selectedId] });
      void queryClient.invalidateQueries({ queryKey: ['console', 'cases'] });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const handleSend = () => {
    if (!selectedId || !replyText.trim() || replyMut.isPending) return;
    replyMut.mutate();
  };

  return (
    <div className="space-y-5">
      <ConsolePageHeader
        title={t('tickets.title')}
        description={t('tickets.desc')}
        actions={
          <Badge variant="success" size="sm" dot>
            {t('tickets.autoSync')}
          </Badge>
        }
      />

      <div className="grid min-h-[640px] grid-cols-1 overflow-hidden rounded-2xl border border-[var(--border-default)] bg-[var(--surface-card)] lg:grid-cols-12">
        {/* Left Queue Sidebar */}
        <div className="flex flex-col border-b border-[var(--border-default)] lg:col-span-4 lg:border-r lg:border-b-0">
          <div className="space-y-2.5 border-b border-[var(--border-default)] p-3.5">
            <div className="flex items-center justify-between gap-2">
              <Tabs
                value={statusTab}
                onChange={(v) => {
                  setStatusTab(v);
                  setSelectedId(null);
                  if (v === '1') setOnlyAwaiting(false);
                }}
                items={[
                  { key: '0', label: t('tickets.open') },
                  { key: '1', label: t('tickets.closed') },
                ]}
              />
              <Select
                value={levelFilter === '' ? '' : String(levelFilter)}
                onChange={(e) =>
                  setLevelFilter(
                    e.target.value === '' ? '' : (Number(e.target.value) as TicketLevel),
                  )
                }
                options={[
                  { value: '', label: t('tickets.allPriority') },
                  { value: '2', label: t('tickets.level2') },
                  { value: '1', label: t('tickets.level1') },
                  { value: '0', label: t('tickets.level0') },
                ]}
                className="h-8 text-xs"
              />
            </div>

            {statusTab === '0' ? (
              <div className="flex flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => setOnlyAwaiting((prev) => !prev)}
                  className={cn(
                    'inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors cursor-pointer',
                    onlyAwaiting
                      ? 'border-amber-500/50 bg-amber-500/10 text-amber-700 dark:text-amber-300'
                      : 'border-[var(--border-default)] bg-[var(--surface-subtle)]/40 text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]',
                  )}
                >
                  <span>{t('tickets.onlyAwaiting')}</span>
                  {awaitingCount > 0 ? (
                    <span className="rounded-full bg-amber-500/20 px-1.5 font-mono text-[10px] font-semibold tabular-nums">
                      {awaitingCount}
                    </span>
                  ) : null}
                </button>
              </div>
            ) : null}

            <div className="relative">
              <Search className="pointer-events-none absolute top-1/2 left-3 h-3.5 w-3.5 -translate-y-1/2 text-[var(--ink-muted)]" />
              <input
                type="text"
                value={searchInput}
                onChange={(e) => setSearchInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') setSearch(searchInput);
                }}
                placeholder={t('tickets.search')}
                className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/50 pl-8 pr-8 text-xs text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] focus:border-[var(--accent-primary)] focus:outline-none"
              />
              {searchInput ? (
                <button
                  type="button"
                  onClick={() => {
                    setSearchInput('');
                    setSearch('');
                  }}
                  aria-label={t('common.clearSearch')}
                  className="absolute right-2 top-1/2 flex h-5 w-5 -translate-y-1/2 items-center justify-center rounded-md text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
                >
                  <X className="h-3 w-3" />
                </button>
              ) : null}
            </div>
          </div>

          <div className="max-h-[540px] flex-1 divide-y divide-[var(--border-default)] overflow-y-auto">
            {casesQuery.isLoading ? (
              <div className="flex h-40 items-center justify-center">
                <Spinner />
              </div>
            ) : cases.length === 0 ? (
              <div className="py-16 text-center text-xs text-[var(--ink-muted)]">
                {t('tickets.emptyQueue')}
              </div>
            ) : (
              cases.map((c) => {
                const active = c.id === selectedId;
                const lvl = LEVEL_META[c.level] ?? LEVEL_META[0];
                return (
                  <button
                    key={c.id}
                    type="button"
                    onClick={() => setSelectedId(c.id)}
                    className={cn(
                      'relative block w-full px-4 py-3 text-left transition-colors cursor-pointer',
                      active
                        ? 'bg-[var(--accent-soft)]/50 before:absolute before:inset-y-0 before:left-0 before:w-0.5 before:bg-[var(--accent-primary)]'
                        : 'hover:bg-[var(--surface-subtle)]/45',
                    )}
                  >
                    <div className="flex items-start justify-between gap-2">
                      <span className="line-clamp-1 text-sm font-medium text-[var(--ink-primary)]">
                        <span className="font-mono text-xs text-[var(--ink-muted)]">#{c.id}</span>{' '}
                        {c.subject}
                      </span>
                      <Badge variant={lvl.variant} size="sm">
                        {t(lvl.key)}
                      </Badge>
                    </div>
                    <div className="mt-1 flex items-center justify-between gap-2 text-[11px] text-[var(--ink-muted)]">
                      <span className="truncate">{c.user_email}</span>
                      <span className="shrink-0">
                        {formatRelativeTime(c.updated_at, dateLocale)}
                      </span>
                    </div>
                    <div className="mt-1.5 flex items-center gap-1.5">
                      <Badge
                        variant={
                          c.status === 1
                            ? 'neutral'
                            : c.reply_status === 0
                              ? 'warning'
                              : 'success'
                        }
                        size="sm"
                        dot
                      >
                        {c.status === 1
                          ? t('tickets.closed')
                          : c.reply_status === 0
                            ? t('tickets.awaitingStaff')
                            : t('tickets.replied')}
                      </Badge>
                    </div>
                  </button>
                );
              })
            )}
          </div>
        </div>

        {/* Right Live Chat Pane */}
        <div className="flex flex-col lg:col-span-8">
          {!selectedId ? (
            <div className="flex flex-1 flex-col items-center justify-center gap-2 p-10 text-center text-[var(--ink-muted)]">
              <MessageSquare className="h-7 w-7 opacity-35" />
              <p className="text-xs">{t('tickets.selectPrompt')}</p>
            </div>
          ) : detailQuery.isLoading && !activeCase ? (
            <div className="flex flex-1 items-center justify-center">
              <Spinner size="lg" className="text-[var(--accent-primary)]" />
            </div>
          ) : activeCase ? (
            <>
              {/* Header + Quick Context Buttons */}
              <div className="flex flex-wrap items-start justify-between gap-3 border-b border-[var(--border-default)] px-5 py-4">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="truncate text-base font-semibold text-[var(--ink-primary)]">
                      #{activeCase.id} {activeCase.subject}
                    </h2>
                    <Badge variant={activeCase.status === 0 ? 'warning' : 'neutral'} size="sm" dot>
                      {activeCase.status === 0 ? t('tickets.open') : t('tickets.closed')}
                    </Badge>
                    <Badge variant={LEVEL_META[activeCase.level]?.variant ?? 'neutral'} size="sm">
                      {LEVEL_META[activeCase.level] ? t(LEVEL_META[activeCase.level].key) : ''}
                    </Badge>
                  </div>
                  <div className="mt-1 text-xs tabular-nums text-[var(--ink-muted)]">
                    {activeCase.user_email} ·{' '}
                    {t('tickets.createdAt', {
                      time: formatDateTime(activeCase.created_at, dateLocale),
                    })}
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-1.5">
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      setInspectorTab('user');
                      setInspectorOpen(true);
                    }}
                    leftIcon={<User className="h-3.5 w-3.5" />}
                  >
                    {t('tickets.userInfo')}
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      setInspectorTab('traffic');
                      setInspectorOpen(true);
                    }}
                    leftIcon={<Activity className="h-3.5 w-3.5" />}
                  >
                    {t('tickets.traffic')}
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => navigate(`${basePath}/orders?user_id=${activeCase.user_id}`)}
                    leftIcon={<Receipt className="h-3.5 w-3.5" />}
                  >
                    {t('tickets.orders')}
                  </Button>
                  {activeCase.status === 0 ? (
                    <Button
                      size="sm"
                      variant="danger"
                      onClick={() => setCloseConfirmOpen(true)}
                      leftIcon={<CheckCircle2 className="h-3.5 w-3.5" />}
                    >
                      {t('tickets.closeBtn')}
                    </Button>
                  ) : null}
                </div>
              </div>

              {/* Message Transcript */}
              <div className="max-h-[430px] flex-1 space-y-3.5 overflow-y-auto bg-[var(--surface-canvas)]/45 p-5">
                {activeCase.messages.map((m) => {
                  const isStaff = m.is_mine;
                  return (
                    <div
                      key={m.id}
                      className={cn('flex flex-col', isStaff ? 'items-end' : 'items-start')}
                    >
                      <div
                        className={cn(
                          'max-w-[78%] rounded-2xl px-4 py-2.5 text-sm leading-relaxed whitespace-pre-wrap',
                          isStaff
                            ? 'rounded-br-md bg-[var(--accent-primary)] text-white'
                            : 'rounded-bl-md border border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-primary)]',
                        )}
                      >
                        {m.message}
                      </div>
                      <span className="mt-1 px-1 text-[11px] tabular-nums text-[var(--ink-muted)]">
                        {isStaff ? t('tickets.operator') : activeCase.user_email} ·{' '}
                        {formatDateTime(m.created_at, dateLocale)}
                      </span>
                    </div>
                  );
                })}
                <div ref={chatEndRef} />
              </div>

              {/* Composer */}
              <div className="space-y-2.5 border-t border-[var(--border-default)] bg-[var(--surface-card)] p-4">
                {activeCase.status === 0 ? (
                  <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                    <span className="text-[var(--ink-muted)]">{t('tickets.quickReplies')}</span>
                    {(
                      ['tickets.canned1', 'tickets.canned2', 'tickets.canned3'] as const
                    ).map((key) => {
                      const snippet = t(key);
                      return (
                        <button
                          key={key}
                          type="button"
                          onClick={() => setReplyText(snippet)}
                          className="max-w-[230px] truncate rounded-md border border-[var(--border-default)] bg-[var(--surface-subtle)]/50 px-2 py-0.5 text-[var(--ink-secondary)] transition-colors hover:border-[var(--accent-primary)]/40 hover:text-[var(--accent-primary)] cursor-pointer"
                          title={snippet}
                        >
                          {snippet}
                        </button>
                      );
                    })}
                  </div>
                ) : null}
                <div className="flex items-end gap-2">
                  <textarea
                    rows={2}
                    value={replyText}
                    onChange={(e) => setReplyText(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !e.shiftKey) {
                        e.preventDefault();
                        handleSend();
                      }
                    }}
                    placeholder={t('tickets.replyPlaceholder')}
                    className="flex-1 resize-none rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 px-3.5 py-2.5 text-sm text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] focus:border-[var(--accent-primary)] focus:outline-none"
                  />
                  <Button
                    loading={replyMut.isPending}
                    disabled={!replyText.trim()}
                    onClick={handleSend}
                    leftIcon={<Send className="h-4 w-4" />}
                    className="h-11"
                  >
                    {t('tickets.send')}
                  </Button>
                </div>
              </div>
            </>
          ) : null}
        </div>
      </div>

      {/* Quick User & Traffic Side-Inspector Drawer */}
      <Drawer
        open={inspectorOpen}
        onClose={() => setInspectorOpen(false)}
        title={
          activeCase
            ? t('tickets.drawerTitle', { email: activeCase.user_email })
            : t('tickets.drawerFallback')
        }
        size="md"
      >
        <div className="space-y-4">
          <Tabs
            value={inspectorTab}
            onChange={setInspectorTab}
            items={[
              { key: 'user', label: t('tickets.tabAccount') },
              { key: 'traffic', label: t('tickets.tabTraffic') },
            ]}
          />
          {inspectorTab === 'user' ? (
            userContextQuery.isLoading ? (
              <Spinner />
            ) : userContextQuery.data ? (
              <div className="space-y-3 text-xs">
                <div className="grid grid-cols-2 gap-3">
                  <div className="rounded-xl border border-[var(--border-default)] p-3">
                    <div className="text-[var(--ink-muted)]">{t('tickets.plan')}</div>
                    <div className="mt-0.5 font-semibold">
                      {userContextQuery.data.plan_name || t('common.none')}
                    </div>
                  </div>
                  <div className="rounded-xl border border-[var(--border-default)] p-3">
                    <div className="text-[var(--ink-muted)]">{t('common.status')}</div>
                    <div className="mt-0.5">
                      <Badge
                        variant={userContextQuery.data.banned ? 'danger' : 'success'}
                        size="sm"
                        dot
                      >
                        {userContextQuery.data.banned ? t('users.banned') : t('common.active')}
                      </Badge>
                    </div>
                  </div>
                  <div className="rounded-xl border border-[var(--border-default)] p-3">
                    <div className="text-[var(--ink-muted)]">{t('tickets.walletBalance')}</div>
                    <div className="mt-0.5 font-mono font-semibold tabular-nums">
                      {formatCents(userContextQuery.data.balance, currency)}
                    </div>
                  </div>
                  <div className="rounded-xl border border-[var(--border-default)] p-3">
                    <div className="text-[var(--ink-muted)]">{t('tickets.onlineDevices')}</div>
                    <div className="mt-0.5 font-semibold tabular-nums">
                      {userContextQuery.data.online_count}
                      {userContextQuery.data.device_limit
                        ? ` / ${userContextQuery.data.device_limit}`
                        : ''}
                    </div>
                  </div>
                  <div className="col-span-2 rounded-xl border border-[var(--border-default)] p-3">
                    <div className="text-[var(--ink-muted)]">{t('tickets.trafficUsage')}</div>
                    <div className="mt-1 font-mono font-semibold tabular-nums">
                      {formatBytes((userContextQuery.data.u ?? 0) + (userContextQuery.data.d ?? 0))}{' '}
                      / {formatBytes(userContextQuery.data.transfer_enable)}
                    </div>
                  </div>
                  <div className="col-span-2 rounded-xl border border-[var(--border-default)] p-3">
                    <div className="text-[var(--ink-muted)]">{t('tickets.expiresAt')}</div>
                    <div className="mt-0.5 font-semibold tabular-nums">
                      {userContextQuery.data.expired_at
                        ? formatDateTime(userContextQuery.data.expired_at, dateLocale)
                        : t('common.permanent')}
                    </div>
                  </div>
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() =>
                    navigate(
                      `${basePath}/users?email=${encodeURIComponent(userContextQuery.data!.email)}`,
                    )
                  }
                  className="w-full"
                >
                  {t('tickets.openInUsers')}
                </Button>
              </div>
            ) : null
          ) : userTrafficQuery.isLoading ? (
            <Spinner />
          ) : (
            <div className="space-y-2">
              {(userTrafficQuery.data?.items ?? []).length === 0 ? (
                <div className="py-6 text-center text-xs text-[var(--ink-muted)]">
                  {t('tickets.noTraffic')}
                </div>
              ) : (
                (userTrafficQuery.data?.items ?? []).map((row, i) => (
                  <div
                    key={i}
                    className="flex items-center justify-between rounded-xl border border-[var(--border-default)] p-2.5 text-xs"
                  >
                    <div>
                      <div className="font-medium tabular-nums">
                        {formatDateTime(row.record_at, dateLocale)}
                      </div>
                      <div className="text-[11px] tabular-nums text-[var(--ink-muted)]">
                        ↑ {formatBytes(row.u)} · ↓ {formatBytes(row.d)} ({row.server_rate}x)
                      </div>
                    </div>
                    <span className="font-mono font-semibold tabular-nums">
                      {formatBytes(row.total)}
                    </span>
                  </div>
                ))
              )}
            </div>
          )}
        </div>
      </Drawer>

      <ConfirmDialog
        open={closeConfirmOpen}
        onClose={() => setCloseConfirmOpen(false)}
        onConfirm={() => closeMut.mutate()}
        title={t('tickets.closeDialogTitle')}
        description={t('tickets.closeDialogDesc', { id: activeCase?.id ?? '' })}
        confirmLabel={t('tickets.closeDialogConfirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={closeMut.isPending}
      />
    </div>
  );
}
