import { cn } from '@/lib/cn';
import { useT } from '@/i18n';

export interface SpinnerProps {
  size?: 'xs' | 'sm' | 'md' | 'lg';
  className?: string;
}

const SIZE_MAP = {
  xs: 'h-3.5 w-3.5 border-[1.5px]',
  sm: 'h-4 w-4 border-2',
  md: 'h-5 w-5 border-2',
  lg: 'h-7 w-7 border-[2.5px]',
};

export function Spinner({ size = 'md', className }: SpinnerProps) {
  const { t } = useT();
  return (
    <span
      role="status"
      aria-label={t('common.loading')}
      className={cn(
        'inline-block animate-spin rounded-full border-current border-t-transparent',
        SIZE_MAP[size],
        className,
      )}
    />
  );
}

export function PageLoader({ label }: { label?: string }) {
  return (
    <div className="flex min-h-[240px] flex-col items-center justify-center gap-3 text-[var(--ink-muted)]">
      <Spinner size="lg" className="text-[var(--ink-primary)]" />
      {label ? <p className="text-xs">{label}</p> : null}
    </div>
  );
}
