import { useCallback, useMemo, useState, type FormEvent, type ReactNode } from 'react';
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Search,
} from 'lucide-react';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { Button } from './Button';
import { EmptyState } from './EmptyState';

export type PageSizeOption = number | 'all';

export const DEFAULT_PAGE_SIZE_OPTIONS: PageSizeOption[] = [20, 50, 100, 200, 500, 'all'];

export function usePersistedPageSize(
  storageKey: string,
  defaultSize: PageSizeOption = 20,
  allowed: readonly PageSizeOption[] = DEFAULT_PAGE_SIZE_OPTIONS,
): [PageSizeOption, (next: PageSizeOption) => void] {
  const [size, setSizeState] = useState<PageSizeOption>(() => {
    try {
      const raw = localStorage.getItem(storageKey);
      if (!raw) return defaultSize;
      if (raw === 'all' && allowed.includes('all')) return 'all';
      const num = Number(raw);
      if (Number.isInteger(num) && num > 0 && allowed.includes(num)) {
        return num;
      }
    } catch {
      // Ignore storage access errors in restricted environments
    }
    return defaultSize;
  });

  const setSize = useCallback(
    (next: PageSizeOption) => {
      setSizeState(next);
      try {
        localStorage.setItem(storageKey, String(next));
      } catch {
        // Ignore storage write errors
      }
    },
    [storageKey],
  );

  return [size, setSize];
}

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
  totalPages?: number;
  pageSize?: PageSizeOption;
  pageSizeOptions?: PageSizeOption[];
  onPageChange: (page: number) => void;
  onPerPageChange?: (perPage: number) => void;
  onPageSizeChange?: (size: PageSizeOption) => void;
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
  pageSize?: PageSizeOption;
  pageSizeOptions?: PageSizeOption[];
  onPageSizeChange?: (size: PageSizeOption) => void;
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

type PageNavItem = number | 'ellipsis-left' | 'ellipsis-right';

function buildPageNavItems(current: number, total: number): PageNavItem[] {
  if (total <= 7) {
    return Array.from({ length: total }, (_, idx) => idx + 1);
  }

  const clamped = Math.min(Math.max(1, current), total);
  const items: PageNavItem[] = [1];

  let start = Math.max(2, clamped - 1);
  let end = Math.min(total - 1, clamped + 1);

  if (clamped <= 3) {
    start = 2;
    end = 4;
  } else if (clamped >= total - 2) {
    start = total - 3;
    end = total - 1;
  }

  if (start === 3) {
    items.push(2);
  } else if (start > 3) {
    items.push('ellipsis-left');
  }

  for (let p = start; p <= end; p += 1) {
    items.push(p);
  }

  if (end === total - 2) {
    items.push(total - 1);
  } else if (end < total - 2) {
    items.push('ellipsis-right');
  }

  items.push(total);
  return items;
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
  pageSize: propPageSize,
  pageSizeOptions: propPageSizeOptions,
  onPageSizeChange: propOnPageSizeChange,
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
  const [jumpInput, setJumpInput] = useState('');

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
  const computedTotalPages = perPage > 0 ? Math.max(1, Math.ceil(totalItems / perPage)) : 1;
  const totalPages =
    pagination?.totalPages && pagination.totalPages > 0
      ? pagination.totalPages
      : computedTotalPages;

  const effectiveOnPageSizeChange = pagination?.onPageSizeChange ?? propOnPageSizeChange;
  const effectiveLegacyOnPerPageChange = pagination?.onPerPageChange;
  const hasPageSizeControl = Boolean(effectiveOnPageSizeChange || effectiveLegacyOnPerPageChange);
  const rawPageSizeOptions =
    pagination?.pageSizeOptions ?? propPageSizeOptions ?? DEFAULT_PAGE_SIZE_OPTIONS;

  const selectedPageSize: PageSizeOption =
    pagination?.pageSize ?? propPageSize ?? (perPage > 0 ? perPage : 20);

  const pageSizeOptions = useMemo(() => {
    const opts: PageSizeOption[] = [...rawPageSizeOptions];
    if (selectedPageSize !== 'all' && !opts.includes(selectedPageSize)) {
      const insertAt = opts.findIndex((o) => o === 'all' || (typeof o === 'number' && o > selectedPageSize));
      if (insertAt === -1) {
        opts.push(selectedPageSize);
      } else {
        opts.splice(insertAt, 0, selectedPageSize);
      }
    }
    return opts;
  }, [rawPageSizeOptions, selectedPageSize]);

  const isShowingAll = selectedPageSize === 'all' && totalPages <= 1;
  const safeCurrentPage = Math.min(Math.max(1, currentPage), totalPages);
  const pageNavItems = useMemo(
    () => buildPageNavItems(safeCurrentPage, totalPages),
    [safeCurrentPage, totalPages],
  );

  const goToPage = (target: number) => {
    const clamped = Math.min(Math.max(1, Math.trunc(target)), totalPages);
    if (clamped === currentPage) return;
    if (pagination) {
      pagination.onPageChange(clamped);
    } else {
      setClientPage(clamped);
    }
  };

  const handlePageSizeSelect = (rawValue: string) => {
    setJumpInput('');
    if (rawValue === 'all') {
      if (effectiveOnPageSizeChange) {
        effectiveOnPageSizeChange('all');
      } else if (effectiveLegacyOnPerPageChange) {
        effectiveLegacyOnPerPageChange(5000);
      }
      return;
    }
    const parsed = Number(rawValue);
    if (!Number.isFinite(parsed) || parsed <= 0) return;
    if (effectiveOnPageSizeChange) {
      effectiveOnPageSizeChange(parsed);
    } else if (effectiveLegacyOnPerPageChange) {
      effectiveLegacyOnPerPageChange(parsed);
    }
  };

  const handleJumpSubmit = (e: FormEvent) => {
    e.preventDefault();
    const trimmed = jumpInput.trim();
    if (!trimmed) return;
    const parsed = Number.parseInt(trimmed, 10);
    if (!Number.isFinite(parsed)) {
      setJumpInput('');
      return;
    }
    goToPage(parsed);
    setJumpInput('');
  };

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

  const showPaginationBar = Boolean(
    pagination || hasPageSizeControl || (clientPageSize && totalItems > clientPageSize),
  );
  const showPageNavigation = totalPages > 1 || currentPage > 1;
  const jumpUnit = t('common.jumpPageUnit');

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
                className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] pl-9 pr-3 text-sm text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]/80 transition-all duration-150 hover:border-[var(--border-strong)] focus:border-[var(--accent-primary)] focus:outline-none focus:ring-2 focus:ring-[var(--accent-primary)]/20"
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
              <tr className="border-b border-[var(--border-default)] bg-[var(--surface-subtle)]/65">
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
                        'transition-colors duration-150 hover:bg-[var(--surface-subtle)]/55',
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

        {showPaginationBar && (
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2.5 border-t border-[var(--border-default)] px-4 py-2.5 text-xs text-[var(--ink-muted)]">
            <div className="flex flex-wrap items-center gap-3">
              <div className="tabular-nums">
                {isShowingAll
                  ? t('common.paginationSummaryAll', { total: totalItems })
                  : t('common.paginationSummary', {
                      total: totalItems,
                      page: safeCurrentPage,
                      totalPages,
                    })}
              </div>

              {hasPageSizeControl ? (
                <div className="flex items-center gap-1.5">
                  <span className="h-3.5 w-px bg-[var(--border-default)]" aria-hidden="true" />
                  <label className="inline-flex items-center gap-1.5 whitespace-nowrap">
                    <span>{t('common.pageSizeLabel')}</span>
                    <span className="relative inline-flex items-center">
                      <select
                        value={String(selectedPageSize)}
                        onChange={(e) => handlePageSizeSelect(e.target.value)}
                        aria-label={t('common.pageSizeLabel')}
                        className="h-7 appearance-none rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] pl-2.5 pr-7 text-xs font-medium text-[var(--ink-primary)] tabular-nums transition-colors hover:border-[var(--border-strong)] focus:border-[var(--accent-primary)] focus:outline-none focus:ring-2 focus:ring-[var(--accent-primary)]/20 cursor-pointer [&_option]:bg-[var(--surface-card)] [&_option]:text-[var(--ink-primary)]"
                      >
                        {pageSizeOptions.map((opt) => (
                          <option key={String(opt)} value={String(opt)}>
                            {opt === 'all'
                              ? t('common.pageSizeAll')
                              : t('common.pageSizeItem', { size: opt })}
                          </option>
                        ))}
                      </select>
                      <ChevronDown className="pointer-events-none absolute right-2 h-3.5 w-3.5 text-[var(--ink-muted)]" />
                    </span>
                  </label>
                </div>
              ) : null}
            </div>

            {showPageNavigation ? (
              <div className="flex flex-wrap items-center gap-2">
                <nav
                  aria-label="Pagination"
                  className="flex flex-wrap items-center gap-1"
                >
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={currentPage <= 1}
                    onClick={() => goToPage(currentPage - 1)}
                    leftIcon={<ChevronLeft className="h-3.5 w-3.5" />}
                    className="h-7 px-2 text-xs"
                  >
                    {t('common.prev')}
                  </Button>

                  <div className="flex items-center gap-1">
                    {pageNavItems.map((item) =>
                      typeof item === 'number' ? (
                        <button
                          key={item}
                          type="button"
                          onClick={() => goToPage(item)}
                          aria-label={t('common.pageNumberAria', { page: item })}
                          aria-current={item === safeCurrentPage ? 'page' : undefined}
                          className={cn(
                            'inline-flex h-7 min-w-[28px] items-center justify-center rounded-lg border px-2 text-xs tabular-nums transition-colors cursor-pointer select-none',
                            item === safeCurrentPage
                              ? 'border-[var(--btn-primary-bg)] bg-[var(--btn-primary-bg)] font-semibold text-[var(--btn-primary-fg)]'
                              : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)]',
                          )}
                        >
                          {item}
                        </button>
                      ) : (
                        <span
                          key={item}
                          aria-hidden="true"
                          className="inline-flex h-7 min-w-[22px] items-center justify-center text-xs text-[var(--ink-muted)] select-none"
                        >
                          …
                        </span>
                      ),
                    )}
                  </div>

                  <Button
                    variant="outline"
                    size="sm"
                    disabled={currentPage >= totalPages}
                    onClick={() => goToPage(currentPage + 1)}
                    rightIcon={<ChevronRight className="h-3.5 w-3.5" />}
                    className="h-7 px-2 text-xs"
                  >
                    {t('common.next')}
                  </Button>
                </nav>

                {totalPages > 1 ? (
                  <form
                    onSubmit={handleJumpSubmit}
                    className="flex items-center gap-1.5"
                  >
                    <span className="hidden h-3.5 w-px bg-[var(--border-default)] sm:inline-block" aria-hidden="true" />
                    <span className="whitespace-nowrap">{t('common.jumpTo')}</span>
                    <input
                      type="text"
                      inputMode="numeric"
                      pattern="[0-9]*"
                      value={jumpInput}
                      onChange={(e) => setJumpInput(e.target.value.replace(/[^\d]/g, ''))}
                      placeholder={String(safeCurrentPage)}
                      aria-label={t('common.jumpTo')}
                      className="h-7 w-12 rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)] px-2 text-center text-xs text-[var(--ink-primary)] tabular-nums placeholder:text-[var(--ink-muted)]/60 transition-colors focus:border-[var(--ink-primary)]/45 focus:outline-none focus:ring-2 focus:ring-[var(--accent-primary)]/15"
                    />
                    {jumpUnit ? <span className="whitespace-nowrap">{jumpUnit}</span> : null}
                    <Button
                      type="submit"
                      variant="outline"
                      size="sm"
                      disabled={!jumpInput.trim()}
                      className="h-7 px-2 text-xs"
                    >
                      {t('common.jumpGo')}
                    </Button>
                  </form>
                ) : null}
              </div>
            ) : null}
          </div>
        )}
      </div>
    </div>
  );
}
