import type { ReactNode } from 'react';
import { ArrowDownRight, ArrowUpRight } from 'lucide-react';
import { cn } from '@/lib/cn';

export interface StatCardProps {
  title: string;
  value: ReactNode;
  subtitle?: ReactNode;
  icon?: ReactNode;
  trend?: number | null;
  highlight?: boolean;
  onClick?: () => void;
  className?: string;
}

export function StatCard({
  title,
  value,
  subtitle,
  icon,
  trend,
  highlight = false,
  onClick,
  className,
}: StatCardProps) {
  const Component = onClick ? 'button' : 'div';
  const hasTrend = typeof trend === 'number' && Number.isFinite(trend);
  const isPositive = (trend ?? 0) >= 0;

  return (
    <Component
      type={onClick ? 'button' : undefined}
      onClick={onClick}
      className={cn(
        'w-full rounded-xl border bg-[var(--surface-card)] p-5 text-left shadow-[var(--shadow-card)] transition-all duration-150',
        highlight
          ? 'border-amber-500/45 bg-amber-500/[0.04] dark:bg-amber-500/[0.06]'
          : 'border-[var(--border-default)]',
        onClick
          ? 'cursor-pointer hover:-translate-y-[1px] hover:border-[var(--border-strong)] hover:shadow-[var(--shadow-card-hover)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--accent-primary)]'
          : '',
        className,
      )}
    >
      <div className="flex items-center justify-between gap-3">
        <span className="text-xs font-medium text-[var(--ink-muted)]">{title}</span>
        {icon ? (
          <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-subtle)] text-[var(--ink-secondary)]">
            {icon}
          </div>
        ) : null}
      </div>
      <div className="mt-3 flex items-baseline gap-2.5">
        <div className="text-2xl font-semibold tracking-tight text-[var(--ink-primary)] tabular-nums">
          {value}
        </div>
        {hasTrend ? (
          <span
            className={cn(
              'inline-flex items-center gap-0.5 rounded-full px-1.5 py-0.5 text-[11px] font-medium tabular-nums',
              isPositive
                ? 'bg-emerald-500/10 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300'
                : 'bg-rose-500/10 text-rose-700 dark:bg-rose-500/15 dark:text-rose-300',
            )}
          >
            {isPositive ? (
              <ArrowUpRight className="h-3 w-3" />
            ) : (
              <ArrowDownRight className="h-3 w-3" />
            )}
            {Math.abs(trend as number).toFixed(1)}%
          </span>
        ) : null}
      </div>
      {subtitle ? (
        <div className="mt-1.5 text-xs text-[var(--ink-muted)] tabular-nums">{subtitle}</div>
      ) : null}
    </Component>
  );
}
