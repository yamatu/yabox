import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  BookOpen,
  CheckCircle2,
  Headphones,
  MessageSquare,
  Plus,
  Search,
  Send,
  User,
  XCircle,
} from 'lucide-react';
import { toast } from 'sonner';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import {
  closeCase,
  createCase,
  getCaseDetail,
  getCases,
  replyCase,
} from '@/api/portal';
import { ApiError } from '@/api/client';
import {
  Badge,
  Button,
  Card,
  ConfirmDialog,
  EmptyState,
  Input,
  Modal,
  PageLoader,
  Select,
  Tabs,
  Textarea,
  formatDateTime,
  formatRelativeTime,
  type BadgeVariant,
} from '@/components/ui';
import type { TicketLevel, TicketStatus } from '@/types/common';

function levelBadgeVariant(level: TicketLevel): BadgeVariant {
  if (level === 2) return 'danger';
  if (level === 1) return 'warning';
  return 'neutral';
}

export function TicketsPage() {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const { ticketId: routeTicketId } = useParams<{ ticketId?: string }>();
  const queryClient = useQueryClient();

  const [statusFilter, setStatusFilter] = useState<'all' | '0' | '1'>('all');
  const [search, setSearch] = useState('');
  const [selectedId, setSelectedId] = useState<number | null>(
    routeTicketId ? Number(routeTicketId) : null,
  );
  const [newModalOpen, setNewModalOpen] = useState(false);
  const [subject, setSubject] = useState('');
  const [level, setLevel] = useState<TicketLevel>(1);
  const [initialMessage, setInitialMessage] = useState('');
  const [creating, setCreating] = useState(false);

  const [replyText, setReplyText] = useState('');
  const [sendingReply, setSendingReply] = useState(false);
  const [closeConfirmOpen, setCloseConfirmOpen] = useState(false);
  const [closing, setClosing] = useState(false);

  const messagesContainerRef = useRef<HTMLDivElement>(null);
  const bottomRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (routeTicketId && Number.isFinite(Number(routeTicketId))) {
      setSelectedId(Number(routeTicketId));
    }
  }, [routeTicketId]);

  const casesQuery = useQuery({
    queryKey: ['portal', 'cases', statusFilter],
    queryFn: () =>
      getCases(statusFilter === 'all' ? '' : (Number(statusFilter) as TicketStatus)),
  });

  const cases = casesQuery.data ?? [];

  const filteredCases = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return cases;
    return cases.filter(
      (c) =>
        c.subject.toLowerCase().includes(q) ||
        `#${c.id}`.includes(q) ||
        String(c.id).includes(q),
    );
  }, [cases, search]);

  // Auto-select first ticket if none selected
  useEffect(() => {
    if (selectedId === null && filteredCases.length > 0) {
      setSelectedId(filteredCases[0].id);
    }
  }, [filteredCases, selectedId]);

  const activeSummary = cases.find((c) => c.id === selectedId) ?? null;

  // Poll every 2s while selected ticket is open
  const detailQuery = useQuery({
    queryKey: ['portal', 'case', selectedId],
    queryFn: () => getCaseDetail(selectedId!),
    enabled: selectedId !== null,
    refetchInterval: (q) => {
      const data = q.state.data;
      if (data && data.status === 1) return false;
      return 2000;
    },
  });

  const detail = detailQuery.data;
  const lastMessageId = detail?.messages?.[detail.messages.length - 1]?.id ?? 0;

  useEffect(() => {
    if (!detail) return;
    if (bottomRef.current) {
      bottomRef.current.scrollIntoView({ behavior: 'smooth', block: 'end' });
    } else if (messagesContainerRef.current) {
      messagesContainerRef.current.scrollTop = messagesContainerRef.current.scrollHeight;
    }
  }, [selectedId, lastMessageId]);

  const handleCreateTicket = async (e: FormEvent) => {
    e.preventDefault();
    if (!subject.trim() || !initialMessage.trim()) return;
    setCreating(true);
    try {
      const created = await createCase({
        subject: subject.trim(),
        level,
        message: initialMessage.trim(),
      });
      toast.success(t('tickets.createdSuccess'));
      setNewModalOpen(false);
      setSubject('');
      setInitialMessage('');
      setLevel(1);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['portal', 'cases'] }),
        queryClient.invalidateQueries({ queryKey: ['portal', 'summary'] }),
      ]);
      setSelectedId(created.id);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setCreating(false);
    }
  };

  const handleSendReply = async (e?: FormEvent) => {
    if (e) e.preventDefault();
    if (!selectedId || !replyText.trim() || detail?.status === 1) return;
    setSendingReply(true);
    try {
      await replyCase(selectedId, replyText.trim());
      setReplyText('');
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['portal', 'case', selectedId] }),
        queryClient.invalidateQueries({ queryKey: ['portal', 'cases'] }),
      ]);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setSendingReply(false);
    }
  };

  const handleCloseTicket = async () => {
    if (!selectedId) return;
    setClosing(true);
    try {
      await closeCase(selectedId);
      toast.success(t('tickets.closedSuccess'));
      setCloseConfirmOpen(false);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['portal', 'case', selectedId] }),
        queryClient.invalidateQueries({ queryKey: ['portal', 'cases'] }),
        queryClient.invalidateQueries({ queryKey: ['portal', 'summary'] }),
      ]);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setClosing(false);
    }
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ink-primary)]">
            {t('tickets.title')}
          </h1>
          <p className="mt-1 text-sm text-[var(--ink-muted)]">{t('tickets.subtitle')}</p>
        </div>

        <div className="flex flex-wrap items-center gap-2.5">
          <Tabs
            value={statusFilter}
            onChange={setStatusFilter}
            items={[
              { key: 'all', label: t('common.all') },
              { key: '0', label: t('ticketStatus.open') },
              { key: '1', label: t('ticketStatus.closed') },
            ]}
          />
          <Button
            variant="primary"
            onClick={() => setNewModalOpen(true)}
            leftIcon={<Plus className="h-4 w-4" />}
          >
            {t('tickets.newTicket')}
          </Button>
        </div>
      </div>

      {/* Split-Pane Helpdesk */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
        {/* Left Ticket List */}
        <Card className="flex max-h-[660px] flex-col overflow-hidden lg:col-span-4">
          <div className="border-b border-[var(--border-default)] p-3">
            <Input
              type="search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder={t('tickets.searchPlaceholder')}
              leftAddon={<Search className="h-3.5 w-3.5" />}
              className="h-8 text-xs"
            />
          </div>

          <div className="flex-1 divide-y divide-[var(--border-default)]/70 overflow-y-auto">
            {casesQuery.isLoading ? (
              <PageLoader />
            ) : filteredCases.length === 0 ? (
              <div className="p-4">
                <EmptyState
                  icon={<MessageSquare className="h-5 w-5" />}
                  title={search.trim() ? t('common.noSearchResults') : t('tickets.noTickets')}
                  description={
                    search.trim() ? t('common.noSearchResultsDesc') : t('tickets.noTicketsDesc')
                  }
                  action={
                    search.trim() ? (
                      <Button variant="outline" size="sm" onClick={() => setSearch('')}>
                        {t('common.clearSearch')}
                      </Button>
                    ) : (
                      <>
                        <Button
                          size="sm"
                          variant="primary"
                          onClick={() => setNewModalOpen(true)}
                          leftIcon={<Plus className="h-3.5 w-3.5" />}
                        >
                          {t('tickets.newTicket')}
                        </Button>
                        <Link to="/knowledge">
                          <Button
                            size="sm"
                            variant="outline"
                            leftIcon={<BookOpen className="h-3.5 w-3.5" />}
                          >
                            {t('tickets.openDocs')}
                          </Button>
                        </Link>
                      </>
                    )
                  }
                  className="border-none"
                />
              </div>
            ) : (
              filteredCases.map((item) => {
                const active = item.id === selectedId;
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => {
                      setSelectedId(item.id);
                      if (routeTicketId) navigate(`/tickets/${item.id}`, { replace: true });
                    }}
                    className={cn(
                      'relative w-full px-4 py-3.5 text-left transition-colors duration-150 cursor-pointer',
                      active
                        ? 'bg-[var(--accent-soft)]/70'
                        : 'hover:bg-[var(--surface-subtle)]/55',
                    )}
                  >
                    {active ? (
                      <span
                        aria-hidden="true"
                        className="absolute top-2 bottom-2 left-0 w-[3px] rounded-r-full bg-[var(--accent-primary)]"
                      />
                    ) : null}
                    <div className="flex items-start justify-between gap-2">
                      <span className="line-clamp-1 text-sm font-medium text-[var(--ink-primary)]">
                        {item.subject}
                      </span>
                      <Badge variant={levelBadgeVariant(item.level)} size="sm">
                        {t(`ticketLevel.${item.level}`)}
                      </Badge>
                    </div>
                    <div className="mt-2 flex items-center justify-between gap-2">
                      <Badge
                        variant={
                          item.status === 1
                            ? 'neutral'
                            : item.reply_status === 1
                              ? 'success'
                              : 'warning'
                        }
                        size="sm"
                        dot
                      >
                        {item.status === 1
                          ? t('ticketStatus.closed')
                          : item.reply_status === 1
                            ? t('ticketStatus.replied')
                            : t('ticketStatus.waiting')}
                      </Badge>
                      <span className="text-[11px] text-[var(--ink-muted)] tabular-nums">
                        #{item.id} · {formatRelativeTime(item.updated_at, locale)}
                      </span>
                    </div>
                  </button>
                );
              })
            )}
          </div>
        </Card>

        {/* Right Chat Pane */}
        <Card className="flex h-[660px] flex-col overflow-hidden lg:col-span-8">
          {selectedId === null ? (
            <div className="flex flex-1 items-center justify-center p-6">
              <EmptyState
                icon={<MessageSquare className="h-5 w-5" />}
                title={t('tickets.selectTicket')}
                description={cases.length === 0 ? t('tickets.noTicketsDesc') : undefined}
                action={
                  cases.length === 0 ? (
                    <Button
                      variant="primary"
                      size="sm"
                      onClick={() => setNewModalOpen(true)}
                      leftIcon={<Plus className="h-3.5 w-3.5" />}
                    >
                      {t('tickets.newTicket')}
                    </Button>
                  ) : undefined
                }
                className="border-none"
              />
            </div>
          ) : detailQuery.isLoading && !detail ? (
            <PageLoader label={t('common.loading')} />
          ) : detail ? (
            <>
              {/* Chat Header */}
              <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--border-default)] px-5 py-3.5">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="truncate text-[15px] font-semibold text-[var(--ink-primary)]">
                      {detail.subject}
                    </h3>
                    <Badge variant={levelBadgeVariant(detail.level)} size="sm">
                      {t(`ticketLevel.${detail.level}`)}
                    </Badge>
                    <Badge variant={detail.status === 1 ? 'neutral' : 'success'} size="sm" dot>
                      {detail.status === 1 ? t('ticketStatus.closed') : t('ticketStatus.open')}
                    </Badge>
                  </div>
                  <p className="mt-0.5 flex flex-wrap items-center gap-2 text-xs text-[var(--ink-muted)] tabular-nums">
                    <span>
                      #{detail.id} · {formatDateTime(detail.created_at, locale)}
                    </span>
                    {detail.status === 0 ? (
                      <span className="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400">
                        <span className="h-1.5 w-1.5 rounded-full bg-emerald-500 animate-pulse" />
                        {t('tickets.liveSyncHint')}
                      </span>
                    ) : null}
                  </p>
                </div>

                {detail.status === 0 ? (
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => setCloseConfirmOpen(true)}
                    leftIcon={<XCircle className="h-3.5 w-3.5" />}
                  >
                    {t('tickets.closeTicket')}
                  </Button>
                ) : null}
              </div>

              {/* Messages */}
              <div
                ref={messagesContainerRef}
                className="flex-1 space-y-4 overflow-y-auto bg-[var(--surface-canvas)]/75 p-5"
              >
                {(detail.messages ?? []).map((msg) => (
                  <div
                    key={msg.id}
                    className={cn(
                      'flex items-start gap-2.5',
                      msg.is_mine ? 'flex-row-reverse' : 'flex-row',
                    )}
                  >
                    <div
                      className={cn(
                        'mt-5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full border text-xs',
                        msg.is_mine
                          ? 'border-[var(--accent-primary)]/30 bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                          : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)]',
                      )}
                    >
                      {msg.is_mine ? (
                        <User className="h-3.5 w-3.5" />
                      ) : (
                        <Headphones className="h-3.5 w-3.5" />
                      )}
                    </div>
                    <div
                      className={cn(
                        'flex max-w-[80%] flex-col',
                        msg.is_mine ? 'items-end' : 'items-start',
                      )}
                    >
                      <div className="mb-1 text-[11px] text-[var(--ink-muted)] tabular-nums">
                        {msg.is_mine ? t('tickets.you') : t('tickets.support')} ·{' '}
                        {formatDateTime(msg.created_at, locale)}
                      </div>
                      <div
                        className={cn(
                          'rounded-2xl px-4 py-2.5 text-sm leading-relaxed whitespace-pre-wrap break-words shadow-[var(--shadow-card)]',
                          msg.is_mine
                            ? 'rounded-tr-sm bg-[var(--accent-primary)] text-white'
                            : 'rounded-tl-sm border border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-primary)]',
                        )}
                      >
                        {msg.message}
                      </div>
                    </div>
                  </div>
                ))}
                <div ref={bottomRef} />
              </div>

              {/* Composer */}
              {detail.status === 1 ? (
                <div className="flex items-center justify-center gap-2 border-t border-[var(--border-default)] bg-[var(--surface-subtle)]/45 px-5 py-3.5 text-xs text-[var(--ink-muted)]">
                  <CheckCircle2 className="h-4 w-4" />
                  <span>{t('tickets.ticketClosedNotice')}</span>
                </div>
              ) : (
                <form
                  onSubmit={handleSendReply}
                  className="flex items-end gap-2.5 border-t border-[var(--border-default)] bg-[var(--surface-card)] p-4"
                >
                  <Textarea
                    rows={2}
                    value={replyText}
                    onChange={(e) => setReplyText(e.target.value)}
                    onKeyDown={(e) => {
                      if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
                        e.preventDefault();
                        void handleSendReply();
                      }
                    }}
                    placeholder={t('tickets.replyPlaceholder')}
                    containerClassName="flex-1"
                  />
                  <Button
                    type="submit"
                    variant="primary"
                    loading={sendingReply}
                    disabled={!replyText.trim()}
                    leftIcon={<Send className="h-4 w-4" />}
                  >
                    {t('tickets.sendReply')}
                  </Button>
                </form>
              )}
            </>
          ) : (
            <div className="flex flex-1 items-center justify-center p-6">
              <EmptyState
                title={activeSummary ? activeSummary.subject : t('tickets.selectTicket')}
                className="border-none"
              />
            </div>
          )}
        </Card>
      </div>

      {/* Create Ticket Modal */}
      <Modal
        open={newModalOpen}
        onClose={() => setNewModalOpen(false)}
        title={t('tickets.newTicket')}
        size="md"
      >
        <form onSubmit={handleCreateTicket} className="space-y-4">
          <Input
            label={t('tickets.subject')}
            placeholder={t('tickets.subjectPlaceholder')}
            value={subject}
            onChange={(e) => setSubject(e.target.value)}
            required
          />
          <Select
            label={t('tickets.priority')}
            value={String(level)}
            onChange={(e) => setLevel(Number(e.target.value) as TicketLevel)}
            options={[
              { label: t('ticketLevel.0'), value: '0' },
              { label: t('ticketLevel.1'), value: '1' },
              { label: t('ticketLevel.2'), value: '2' },
            ]}
          />
          <Textarea
            label={t('tickets.message')}
            placeholder={t('tickets.messagePlaceholder')}
            rows={5}
            value={initialMessage}
            onChange={(e) => setInitialMessage(e.target.value)}
            required
          />
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setNewModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" variant="primary" loading={creating}>
              {t('tickets.createBtn')}
            </Button>
          </div>
        </form>
      </Modal>

      {/* Close Ticket Confirmation */}
      <ConfirmDialog
        open={closeConfirmOpen}
        onClose={() => setCloseConfirmOpen(false)}
        onConfirm={handleCloseTicket}
        title={t('tickets.closeTicket')}
        description={t('tickets.closeConfirm')}
        confirmLabel={t('common.confirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={closing}
      />
    </div>
  );
}
