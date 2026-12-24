import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { HelpCircle, RefreshCw, RotateCcw, Server } from 'lucide-react';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { getPortalEndpoints } from '@/api/portal';
import {
  Badge,
  Button,
  DataTable,
  Switch,
  formatRelativeTime,
  getProtocolColor,
  type DataTableColumn,
} from '@/components/ui';
import type { PortalEndpointDTO } from '@/types/portal';

export function NodesPage() {
  const { t, locale } = useT();
  const [search, setSearch] = useState('');
  const [protocolFilter, setProtocolFilter] = useState('all');
  const [onlineOnly, setOnlineOnly] = useState(false);

  const endpointsQuery = useQuery({
    queryKey: ['portal', 'endpoints'],
    queryFn: getPortalEndpoints,
    refetchInterval: 30_000,
  });

  const endpoints = endpointsQuery.data ?? [];

  const protocols = useMemo(() => {
    const set = new Set<string>();
    endpoints.forEach((e) => set.add(e.type.toLowerCase()));
    return Array.from(set).sort();
  }, [endpoints]);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return endpoints.filter((node) => {
      if (onlineOnly && !node.is_online) return false;
      if (protocolFilter !== 'all' && node.type.toLowerCase() !== protocolFilter) return false;
      if (!q) return true;
      return (
        node.name.toLowerCase().includes(q) ||
        node.type.toLowerCase().includes(q) ||
        (node.tags ?? []).some((tag) => tag.toLowerCase().includes(q))
      );
    });
  }, [endpoints, search, protocolFilter, onlineOnly]);

  const onlineCount = useMemo(() => endpoints.filter((e) => e.is_online).length, [endpoints]);
  const hasActiveFilter = Boolean(search.trim() || protocolFilter !== 'all' || onlineOnly);

  const resetFilters = () => {
    setSearch('');
    setProtocolFilter('all');
    setOnlineOnly(false);
  };

  const columns: DataTableColumn<PortalEndpointDTO>[] = [
    {
      key: 'name',
      header: t('nodes.name'),
      sortable: true,
      render: (row) => (
        <div className="flex items-center gap-2.5">
          <span
            className={cn(
              'h-2 w-2 shrink-0 rounded-full',
              row.is_online ? 'bg-emerald-500 shadow-[0_0_6px_rgba(16,185,129,0.5)]' : 'bg-rose-500/80',
            )}
          />
          <span className="font-medium text-[var(--ink-primary)]">{row.name}</span>
        </div>
      ),
    },
    {
      key: 'type',
      header: t('nodes.protocol'),
      sortable: true,
      render: (row) => (
        <span
          className="inline-flex items-center rounded-md px-2 py-0.5 text-[11px] font-medium text-white uppercase tracking-wide shadow-xs"
          style={{ backgroundColor: getProtocolColor(row.type) }}
        >
          {row.type}
          {row.version ? ` v${row.version}` : ''}
        </span>
      ),
    },
    {
      key: 'is_online',
      header: (
        <span className="inline-flex items-center gap-1" title={t('nodes.onlineHint')}>
          {t('common.status')}
          <HelpCircle className="h-3 w-3 opacity-60" />
        </span>
      ),
      sortable: true,
      sortValue: (r) => (r.is_online ? 1 : 0),
      render: (row) => (
        <Badge variant={row.is_online ? 'success' : 'danger'} dot>
          {row.is_online ? t('common.online') : t('common.offline')}
        </Badge>
      ),
    },
    {
      key: 'rate',
      header: (
        <span className="inline-flex items-center gap-1" title={t('nodes.multiplierHint')}>
          {t('nodes.multiplier')}
          <HelpCircle className="h-3 w-3 opacity-60" />
        </span>
      ),
      sortable: true,
      render: (row) => (
        <Badge variant={row.rate > 1 ? 'warning' : row.rate < 1 ? 'success' : 'neutral'}>
          {Number(row.rate).toFixed(row.rate % 1 === 0 ? 1 : 2)}x
        </Badge>
      ),
    },
    {
      key: 'tags',
      header: t('nodes.tags'),
      render: (row) => (
        <div className="flex flex-wrap gap-1.5">
          {(row.tags ?? []).length > 0 ? (
            row.tags.map((tag) => (
              <Badge key={tag} variant="neutral" size="sm">
                {tag}
              </Badge>
            ))
          ) : (
            <span className="text-xs text-[var(--ink-muted)]">—</span>
          )}
        </div>
      ),
    },
    {
      key: 'last_check_at',
      header: t('nodes.lastCheck'),
      align: 'right',
      render: (row) => (
        <span className="text-xs text-[var(--ink-muted)] tabular-nums">
          {formatRelativeTime(row.last_check_at, locale)}
        </span>
      ),
    },
  ];

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ink-primary)]">
            {t('nodes.title')}
          </h1>
          <p className="mt-1 text-sm text-[var(--ink-muted)]">{t('nodes.subtitle')}</p>
        </div>

        <div className="flex items-center gap-2">
          <Badge variant="success" dot>
            {onlineCount} / {endpoints.length} {t('common.online')}
          </Badge>
          <Button
            variant="outline"
            size="sm"
            loading={endpointsQuery.isFetching}
            onClick={() => void endpointsQuery.refetch()}
            leftIcon={<RefreshCw className="h-3.5 w-3.5" />}
          >
            {t('common.refresh')}
          </Button>
        </div>
      </div>

      {/* Responsive Protocol Filter Pills */}
      {protocols.length > 1 ? (
        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            onClick={() => setProtocolFilter('all')}
            className={cn(
              'rounded-lg border px-2.5 py-1 text-xs font-medium transition-all duration-150 cursor-pointer',
              protocolFilter === 'all'
                ? 'border-[var(--btn-primary-bg)] bg-[var(--btn-primary-bg)] text-[var(--btn-primary-fg)]'
                : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]',
            )}
          >
            {t('nodes.allProtocols')} ({endpoints.length})
          </button>
          {protocols.map((proto) => {
            const active = protocolFilter === proto;
            return (
              <button
                key={proto}
                type="button"
                onClick={() => setProtocolFilter(proto)}
                className={cn(
                  'rounded-lg border px-2.5 py-1 text-xs font-medium uppercase transition-all duration-150 cursor-pointer',
                  active
                    ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                    : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]',
                )}
              >
                {proto}
              </button>
            );
          })}
        </div>
      ) : null}

      <DataTable
        data={filtered}
        columns={columns}
        rowKey={(row) => row.id}
        loading={endpointsQuery.isLoading}
        searchable
        searchValue={search}
        onSearchChange={setSearch}
        searchPlaceholder={t('nodes.searchPlaceholder')}
        toolbar={
          <div className="flex flex-wrap items-center gap-2.5">
            <div className="flex h-9 items-center gap-2.5 rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] px-3">
              <span className="text-xs font-medium text-[var(--ink-secondary)]">
                {t('nodes.onlineOnly')}
              </span>
              <Switch checked={onlineOnly} onChange={setOnlineOnly} />
            </div>
            {hasActiveFilter ? (
              <Button
                variant="ghost"
                size="sm"
                onClick={resetFilters}
                leftIcon={<RotateCcw className="h-3.5 w-3.5" />}
              >
                {t('common.clearFilters')}
              </Button>
            ) : null}
          </div>
        }
        emptyTitle={endpoints.length > 0 && hasActiveFilter ? t('nodes.noMatchTitle') : t('nodes.noNodes')}
        emptyDescription={
          endpoints.length > 0 && hasActiveFilter ? t('nodes.noMatchDesc') : t('nodes.noNodesDesc')
        }
        emptyAction={
          endpoints.length > 0 && hasActiveFilter ? (
            <Button
              variant="outline"
              size="sm"
              onClick={resetFilters}
              leftIcon={<RotateCcw className="h-3.5 w-3.5" />}
            >
              {t('common.clearFilters')}
            </Button>
          ) : (
            <Link to="/plans">
              <Button variant="primary" leftIcon={<Server className="h-4 w-4" />}>
                {t('dashboard.buyPlanCta')}
              </Button>
            </Link>
          )
        }
      />
    </div>
  );
}
