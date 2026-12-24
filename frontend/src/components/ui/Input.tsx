import { forwardRef, useId, type InputHTMLAttributes, type ReactNode } from 'react';
import { cn } from '@/lib/cn';

export interface InputProps extends InputHTMLAttributes<HTMLInputElement> {
  label?: string;
  hint?: string;
  error?: string;
  leftAddon?: ReactNode;
  rightAddon?: ReactNode;
  containerClassName?: string;
}

export const Input = forwardRef<HTMLInputElement, InputProps>(function Input(
  {
    label,
    hint,
    error,
    leftAddon,
    rightAddon,
    className,
    containerClassName,
    id,
    ...props
  },
  ref,
) {
  const autoId = useId();
  const inputId = id ?? autoId;

  return (
    <div className={cn('space-y-1.5', containerClassName)}>
      {label ? (
        <label
          htmlFor={inputId}
          className="block text-[13px] font-medium text-[var(--ink-primary)]"
        >
          {label}
          {props.required ? <span className="ml-0.5 text-[var(--status-err)]">*</span> : null}
        </label>
      ) : null}
      <div className="relative flex items-center">
        {leftAddon ? (
          <div className="pointer-events-none absolute left-3 flex items-center text-[var(--ink-muted)]">
            {leftAddon}
          </div>
        ) : null}
        <input
          ref={ref}
          id={inputId}
          className={cn(
            'h-10 w-full rounded-lg border bg-[var(--surface-card)] px-3 text-sm text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]/80 transition-all duration-150 hover:border-[var(--border-strong)] focus:border-[var(--accent-primary)] focus:outline-none focus:ring-2 focus:ring-[var(--accent-primary)]/20 disabled:cursor-not-allowed disabled:bg-[var(--surface-subtle)]/60 disabled:opacity-60',
            error ? 'border-[var(--status-err)] focus:border-[var(--status-err)] focus:ring-[var(--status-err)]/20' : 'border-[var(--border-default)]',
            leftAddon ? 'pl-9' : '',
            rightAddon ? 'pr-10' : '',
            className,
          )}
          {...props}
        />
        {rightAddon ? (
          <div className="absolute right-2.5 flex items-center text-[var(--ink-muted)]">
            {rightAddon}
          </div>
        ) : null}
      </div>
      {error ? (
        <p className="text-xs text-[var(--status-err)]">{error}</p>
      ) : hint ? (
        <p className="text-xs text-[var(--ink-muted)]">{hint}</p>
      ) : null}
    </div>
  );
});
