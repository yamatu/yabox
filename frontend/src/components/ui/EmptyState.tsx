import type { ReactNode } from 'react';
import { Inbox } from 'lucide-react';
import { cn } from '@/lib/cn';

export interface EmptyStateProps {
  icon?: ReactNode;
  title: string;
  description?: string;
  action?: ReactNode;
  className?: string;
}

export function EmptyState({
  icon,
  title,
  description,
  action,
  className,
}: EmptyStateProps) {
  return (
    <div
      className={cn(
        'flex flex-col items-center justify-center rounded-xl border border-dashed border-[var(--border-default)] bg-[var(--surface-card)]/60 px-6 py-11 text-center',
        className,
      )}
    >
      <div className="flex h-11 w-11 items-center justify-center rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)] text-[var(--ink-muted)] shadow-[var(--shadow-card)]">
        {icon ?? <Inbox className="h-5 w-5" />}
      </div>
      <h4 className="mt-3.5 text-sm font-semibold text-[var(--ink-primary)]">{title}</h4>
      {description ? (
        <p className="mt-1.5 max-w-md text-xs leading-relaxed text-[var(--ink-muted)]">
          {description}
        </p>
      ) : null}
      {action ? <div className="mt-4 flex flex-wrap items-center justify-center gap-2">{action}</div> : null}
    </div>
  );
}
