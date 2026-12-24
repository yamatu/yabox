import type { ReactNode } from 'react';
import { cn } from '@/lib/cn';

export interface TabItem<T extends string = string> {
  key: T;
  label: ReactNode;
  icon?: ReactNode;
  badge?: ReactNode;
  disabled?: boolean;
}

export interface TabsProps<T extends string = string> {
  items: TabItem<T>[];
  value: T;
  onChange: (value: T) => void;
  variant?: 'pills' | 'underline';
  className?: string;
}

export function Tabs<T extends string = string>({
  items,
  value,
  onChange,
  variant = 'pills',
  className,
}: TabsProps<T>) {
  if (variant === 'underline') {
    return (
      <div
        role="tablist"
        className={cn(
          'flex items-center gap-1 overflow-x-auto border-b border-[var(--border-default)]',
          className,
        )}
      >
        {items.map((item) => {
          const active = item.key === value;
          return (
            <button
              key={item.key}
              type="button"
              role="tab"
              aria-selected={active}
              disabled={item.disabled}
              onClick={() => onChange(item.key)}
              className={cn(
                'relative inline-flex items-center gap-2 whitespace-nowrap px-3.5 py-2.5 text-sm font-medium transition-colors cursor-pointer disabled:cursor-not-allowed disabled:opacity-50',
                active
                  ? 'text-[var(--ink-primary)]'
                  : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]',
              )}
            >
              {item.icon}
              <span>{item.label}</span>
              {item.badge !== undefined ? (
                <span className="rounded-full bg-[var(--surface-subtle)] px-1.5 py-0.5 text-[11px] font-medium text-[var(--ink-secondary)] tabular-nums">
                  {item.badge}
                </span>
              ) : null}
              {active ? (
                <span className="absolute right-0 bottom-0 left-0 h-[1.5px] rounded-full bg-[var(--ink-primary)]" />
              ) : null}
            </button>
          );
        })}
      </div>
    );
  }

  return (
    <div
      role="tablist"
      className={cn(
        'inline-flex flex-wrap items-center gap-0.5 rounded-lg border border-[var(--border-default)]/60 bg-[var(--surface-subtle)] p-0.5',
        className,
      )}
    >
      {items.map((item) => {
        const active = item.key === value;
        return (
          <button
            key={item.key}
            type="button"
            role="tab"
            aria-selected={active}
            disabled={item.disabled}
            onClick={() => onChange(item.key)}
            className={cn(
              'inline-flex items-center gap-1.5 whitespace-nowrap rounded-[6px] px-3 py-1.5 text-xs font-medium transition-all cursor-pointer disabled:cursor-not-allowed disabled:opacity-50',
              active
                ? 'bg-[var(--surface-card)] text-[var(--ink-primary)] shadow-[0_1px_2px_rgba(0,0,0,0.06)]'
                : 'text-[var(--ink-secondary)] hover:text-[var(--ink-primary)]',
            )}
          >
            {item.icon}
            <span>{item.label}</span>
            {item.badge !== undefined ? (
              <span className="rounded-full bg-[var(--surface-subtle)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--ink-secondary)] tabular-nums">
                {item.badge}
              </span>
            ) : null}
          </button>
        );
      })}
    </div>
  );
}
