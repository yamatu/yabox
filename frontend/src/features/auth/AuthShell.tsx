import { useEffect, type ReactNode } from 'react';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import { BrandMark, LocaleSwitcher, ThemeSwitcher } from '@/components/layout/TopControls';
import { sanitizeSafeUrl } from './redirect';

export interface AuthShellProps {
  title?: string;
  subtitle?: string;
  children: ReactNode;
  footer?: ReactNode;
}

export function AuthShell({ title, subtitle, children, footer }: AuthShellProps) {
  const { t } = useT();
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const loadBootstrap = useSessionStore((s) => s.loadBootstrap);

  useEffect(() => {
    if (!bootstrap) {
      void loadBootstrap();
    }
  }, [bootstrap, loadBootstrap]);

  const brandName = bootstrap?.brand?.name || t('common.portal');
  const bgUrl = sanitizeSafeUrl(bootstrap?.theme?.background_url);

  return (
    <div
      className="relative flex min-h-screen flex-col items-center justify-center bg-[var(--surface-canvas)] px-4 py-12"
      style={
        bgUrl
          ? {
              backgroundImage: `linear-gradient(to bottom, rgba(9, 9, 11, 0.56), rgba(9, 9, 11, 0.78)), url("${bgUrl}")`,
              backgroundSize: 'cover',
              backgroundPosition: 'center',
            }
          : undefined
      }
    >
      <div className="fixed top-4 right-4 z-20 flex items-center gap-1 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)]/90 p-1 backdrop-blur-md shadow-[var(--shadow-card)]">
        <LocaleSwitcher />
        <ThemeSwitcher />
      </div>

      <div className="w-full max-w-[412px]">
        <div className="mb-7 flex flex-col items-center text-center">
          <div className={cn(bgUrl ? 'rounded-xl bg-[var(--surface-card)]/90 px-3.5 py-2 backdrop-blur-md shadow-[var(--shadow-card)]' : '')}>
            <BrandMark name={brandName} logoUrl={bootstrap?.brand?.logo_url} />
          </div>
          {bootstrap?.brand?.tagline ? (
            <p
              className={cn(
                'mt-2.5 text-xs',
                bgUrl ? 'text-zinc-200' : 'text-[var(--ink-muted)]',
              )}
            >
              {bootstrap.brand.tagline}
            </p>
          ) : null}
        </div>

        <div className="rounded-2xl border border-[var(--border-default)] bg-[var(--surface-elevated)] p-6 shadow-[var(--shadow-elevated)] sm:p-7">
          {title || subtitle ? (
            <div className="mb-6">
              {title ? (
                <h1 className="text-lg font-semibold tracking-tight text-[var(--ink-primary)]">
                  {title}
                </h1>
              ) : null}
              {subtitle ? (
                <p className="mt-1 text-xs leading-relaxed text-[var(--ink-muted)]">{subtitle}</p>
              ) : null}
            </div>
          ) : null}
          {children}
        </div>

        {footer ? (
          <div
            className={cn(
              'mt-5 text-center text-xs',
              bgUrl ? 'text-zinc-200 [&_a]:text-white' : 'text-[var(--ink-secondary)]',
            )}
          >
            {footer}
          </div>
        ) : null}
      </div>
    </div>
  );
}
