import { useMemo, useState, type ReactNode } from 'react';
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  ChevronLeft,
  ChevronRight,
  Search,
} from 'lucide-react';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { Button } from './Button';
import { EmptyState } from './EmptyState';

export interface DataTableColumn<T> {
  key: string;
  header: ReactNode;
  render: (row: T, index: number) => ReactNode;
  sortable?: boolean;
  sortValue?: (row: T) => string | number | null | undefined;
  align?: 'left' | 'center' | 'right';
  className?: string;
  headerClassName?: string;
}

export interface DataTablePagination {
  page: number;
  perPage: number;
  total: number;
  onPageChange: (page: number) => void;
  onPerPageChange?: (perPage: number) => void;
}

export interface DataTableProps<T> {
  data: T[];
  columns: DataTableColumn<T>[];
  rowKey: (row: T, index: number) => string | number;
  loading?: boolean;
  emptyTitle?: string;
  emptyDescription?: string;
  emptyAction?: ReactNode;
  searchable?: boolean;
  searchPlaceholder?: string;
  searchValue?: string;
  onSearchChange?: (q: string) => void;
  filterPredicate?: (row: T, query: string) => boolean;
  toolbar?: ReactNode;
  pagination?: DataTablePagination;
  clientPageSize?: number;
  sortKey?: string;
  sortDir?: 'asc' | 'desc';
  onSortChange?: (key: string, dir: 'asc' | 'desc') => void;
  selectable?: boolean;
  selectedKeys?: Array<string | number>;
  onSelectedKeysChange?: (keys: Array<string | number>) => void;
  onRowClick?: (row: T) => void;
  className?: string;
}

export function DataTable<T>({
  data,
  columns,
  rowKey,
  loading = false,
  emptyTitle,
  emptyDescription,
  emptyAction,
  searchable = false,
  searchPlaceholder,
  searchValue,
  onSearchChange,
  filterPredicate,
  toolbar,
  pagination,
  clientPageSize,
  sortKey: controlledSortKey,
  sortDir: controlledSortDir,
  onSortChange,
  selectable = false,
  selectedKeys,
  onSelectedKeysChange,
  onRowClick,
  className,
}: DataTableProps<T>) {
  const { t } = useT();
  const [internalSearch, setInternalSearch] = useState('');
  const [internalSortKey, setInternalSortKey] = useState<string | null>(null);
  const [internalSortDir, setInternalSortDir] = useState<'asc' | 'desc'>('asc');
  const [clientPage, setClientPage] = useState(1);

  const effectiveSearch = searchValue !== undefined ? searchValue : internalSearch;
  const effectiveSortKey = controlledSortKey !== undefined ? controlledSortKey : internalSortKey;
  const effectiveSortDir = controlledSortDir !== undefined ? controlledSortDir : internalSortDir;

  const resolvedEmptyTitle = emptyTitle ?? t('common.noData');
  const resolvedSearchPlaceholder = searchPlaceholder ?? `${t('common.search')}...`;

  const handleSort = (col: DataTableColumn<T>) => {
    if (!col.sortable) return;
    const nextDir: 'asc' | 'desc' =
      effectiveSortKey === col.key && effectiveSortDir === 'asc' ? 'desc' : 'asc';
    if (onSortChange) {
      onSortChange(col.key, nextDir);
    } else {
      setInternalSortKey(col.key);
      setInternalSortDir(nextDir);
    }
  };

  const processedData = useMemo(() => {
    let rows = [...data];

    if (searchable && !onSearchChange && effectiveSearch.trim()) {
      const q = effectiveSearch.trim().toLowerCase();
      rows = rows.filter((row) => {
        if (filterPredicate) return filterPredicate(row, q);
        return JSON.stringify(row).toLowerCase().includes(q);
      });
    }

    if (!onSortChange && effectiveSortKey) {
      const col = columns.find((c) => c.key === effectiveSortKey);
      if (col) {
        rows.sort((a, b) => {
          const av = col.sortValue
            ? col.sortValue(a)
            : ((a as Record<string, unknown>)[col.key] as string | number | null | undefined);
          const bv = col.sortValue
            ? col.sortValue(b)
            : ((b as Record<string, unknown>)[col.key] as string | number | null | undefined);
          if (av === bv) return 0;
          if (av === null || av === undefined) return 1;
          if (bv === null || bv === undefined) return -1;
          const cmp =
            typeof av === 'number' && typeof bv === 'number'
              ? av - bv
              : String(av).localeCompare(String(bv));
          return effectiveSortDir === 'asc' ? cmp : -cmp;
        });
      }
    }

    return rows;
  }, [
    data,
    searchable,
    onSearchChange,
    effectiveSearch,
    filterPredicate,
    onSortChange,
    effectiveSortKey,
    effectiveSortDir,
    columns,
  ]);

  const totalItems = pagination ? pagination.total : processedData.length;
  const perPage = pagination ? pagination.perPage : clientPageSize ?? processedData.length;
  const currentPage = pagination ? pagination.page : clientPage;
  const totalPages = perPage > 0 ? Math.max(1, Math.ceil(totalItems / perPage)) : 1;

  const visibleRows = useMemo(() => {
    if (pagination || !clientPageSize) return processedData;
    const start = (Math.min(clientPage, totalPages) - 1) * clientPageSize;
    return processedData.slice(start, start + clientPageSize);
  }, [pagination, clientPageSize, processedData, clientPage, totalPages]);

  const selectedSet = useMemo(() => new Set(selectedKeys ?? []), [selectedKeys]);
  const allVisibleSelected =
    selectable &&
    visibleRows.length > 0 &&
    visibleRows.every((row, idx) => selectedSet.has(rowKey(row, idx)));

  const toggleAllVisible = () => {
    if (!onSelectedKeysChange) return;
    if (allVisibleSelected) {
      const visibleKeySet = new Set(visibleRows.map((r, i) => rowKey(r, i)));
      onSelectedKeysChange((selectedKeys ?? []).filter((k) => !visibleKeySet.has(k)));
    } else {
      const merged = new Set(selectedKeys ?? []);
      visibleRows.forEach((r, i) => merged.add(rowKey(r, i)));
      onSelectedKeysChange(Array.from(merged));
    }
  };

  const toggleOne = (key: string | number) => {
    if (!onSelectedKeysChange) return;
    if (selectedSet.has(key)) {
      onSelectedKeysChange((selectedKeys ?? []).filter((k) => k !== key));
    } else {
      onSelectedKeysChange([...(selectedKeys ?? []), key]);
    }
  };

  const alignClass = (align?: 'left' | 'center' | 'right') => {
    if (align === 'right') return 'text-right';
    if (align === 'center') return 'text-center';
    return 'text-left';
  };

  return (
    <div className={cn('space-y-3', className)}>
      {(searchable || toolbar) && (
        <div className="flex flex-wrap items-center justify-between gap-3">
          {searchable ? (
            <div className="relative min-w-[220px] flex-1 max-w-sm">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--ink-muted)]" />
              <input
                type="search"
                value={effectiveSearch}
                onChange={(e) => {
                  const next = e.target.value;
                  if (onSearchChange) {
                    onSearchChange(next);
                  } else {
                    setInternalSearch(next);
                    setClientPage(1);
                  }
                }}
                placeholder={resolvedSearchPlaceholder}
                className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] pl-9 pr-3 text-sm text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]/80 transition-colors focus:border-[var(--ink-primary)]/45 focus:outline-none focus:ring-2 focus:ring-[var(--accent-primary)]/15"
              />
            </div>
          ) : (
            <div />
          )}
          {toolbar ? <div className="flex flex-wrap items-center gap-2">{toolbar}</div> : null}
        </div>
      )}

      <div className="overflow-hidden rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] shadow-[var(--shadow-card)]">
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-sm">
            <thead>
              <tr className="border-b border-[var(--border-default)] bg-[var(--surface-subtle)]/45">
                {selectable ? (
                  <th className="w-10 px-4 py-2.5 text-left">
                    <input
                      type="checkbox"
                      checked={allVisibleSelected}
                      onChange={toggleAllVisible}
                      aria-label={t('common.selectAll')}
                      className="h-4 w-4 rounded border-[var(--border-default)] accent-[var(--accent-primary)] cursor-pointer"
                    />
                  </th>
                ) : null}
                {columns.map((col) => (
                  <th
                    key={col.key}
                    className={cn(
                      'px-4 py-2.5 text-xs font-medium text-[var(--ink-muted)] whitespace-nowrap',
                      alignClass(col.align),
                      col.headerClassName,
                    )}
                  >
                    {col.sortable ? (
                      <button
                        type="button"
                        onClick={() => handleSort(col)}
                        className="inline-flex items-center gap-1 hover:text-[var(--ink-primary)] cursor-pointer"
                      >
                        <span>{col.header}</span>
                        {effectiveSortKey === col.key ? (
                          effectiveSortDir === 'asc' ? (
                            <ArrowUp className="h-3.5 w-3.5 text-[var(--accent-primary)]" />
                          ) : (
                            <ArrowDown className="h-3.5 w-3.5 text-[var(--accent-primary)]" />
                          )
                        ) : (
                          <ArrowUpDown className="h-3 w-3 opacity-45" />
                        )}
                      </button>
                    ) : (
                      col.header
                    )}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--border-default)]/70">
              {loading ? (
                Array.from({ length: 5 }).map((_, rIdx) => (
                  <tr key={`skeleton-${rIdx}`}>
                    {selectable ? (
                      <td className="px-4 py-3.5">
                        <div className="h-4 w-4 animate-pulse rounded bg-[var(--surface-subtle)]" />
                      </td>
                    ) : null}
                    {columns.map((col) => (
                      <td key={col.key} className="px-4 py-3.5">
                        <div className="h-4 w-3/4 animate-pulse rounded bg-[var(--surface-subtle)]" />
                      </td>
                    ))}
                  </tr>
                ))
              ) : visibleRows.length === 0 ? (
                <tr>
                  <td
                    colSpan={columns.length + (selectable ? 1 : 0)}
                    className="px-4 py-8"
                  >
                    <EmptyState
                      title={resolvedEmptyTitle}
                      description={emptyDescription}
                      action={emptyAction}
                      className="border-none bg-transparent py-6"
                    />
                  </td>
                </tr>
              ) : (
                visibleRows.map((row, idx) => {
                  const key = rowKey(row, idx);
                  const isSelected = selectedSet.has(key);
                  return (
                    <tr
                      key={key}
                      onClick={onRowClick ? () => onRowClick(row) : undefined}
                      className={cn(
                        'transition-colors hover:bg-[var(--surface-subtle)]/40',
                        isSelected ? 'bg-[var(--accent-soft)]/50' : '',
                        onRowClick ? 'cursor-pointer' : '',
                      )}
                    >
                      {selectable ? (
                        <td
                          className="w-10 px-4 py-3"
                          onClick={(e) => e.stopPropagation()}
                        >
                          <input
                            type="checkbox"
                            checked={isSelected}
                            onChange={() => toggleOne(key)}
                            aria-label={t('common.selectRow')}
                            className="h-4 w-4 rounded border-[var(--border-default)] accent-[var(--accent-primary)] cursor-pointer"
                          />
                        </td>
                      ) : null}
                      {columns.map((col) => (
                        <td
                          key={col.key}
                          className={cn(
                            'px-4 py-3 text-[var(--ink-primary)] tabular-nums',
                            alignClass(col.align),
                            col.className,
                          )}
                        >
                          {col.render(row, idx)}
                        </td>
                      ))}
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>

        {(pagination || (clientPageSize && totalItems > clientPageSize)) && (
          <div className="flex flex-wrap items-center justify-between gap-3 border-t border-[var(--border-default)] px-4 py-2.5 text-xs text-[var(--ink-muted)]">
            <div className="tabular-nums">
              {t('common.paginationSummary', {
                total: totalItems,
                page: currentPage,
                totalPages,
              })}
            </div>
            <div className="flex items-center gap-1.5">
              <Button
                variant="outline"
                size="sm"
                disabled={currentPage <= 1}
                onClick={() =>
                  pagination
                    ? pagination.onPageChange(currentPage - 1)
                    : setClientPage((p) => Math.max(1, p - 1))
                }
                leftIcon={<ChevronLeft className="h-3.5 w-3.5" />}
              >
                {t('common.prev')}
              </Button>
              <Button
                variant="outline"
                size="sm"
                disabled={currentPage >= totalPages}
                onClick={() =>
                  pagination
                    ? pagination.onPageChange(currentPage + 1)
                    : setClientPage((p) => Math.min(totalPages, p + 1))
                }
                rightIcon={<ChevronRight className="h-3.5 w-3.5" />}
              >
                {t('common.next')}
              </Button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
