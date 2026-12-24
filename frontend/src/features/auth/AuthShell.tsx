import { useEffect, type ReactNode } from 'react';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import { BrandMark, LocaleSwitcher, ThemeSwitcher } from '@/components/layout/TopControls';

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
  const bgUrl = bootstrap?.theme?.background_url;

  return (
    <div
      className="relative flex min-h-screen flex-col items-center justify-center bg-[var(--surface-canvas)] px-4 py-12"
      style={
        bgUrl
          ? {
              backgroundImage: `linear-gradient(to bottom, rgba(9, 9, 11, 0.52), rgba(9, 9, 11, 0.72)), url(${bgUrl})`,
              backgroundSize: 'cover',
              backgroundPosition: 'center',
            }
          : undefined
      }
    >
      <div className="fixed top-4 right-4 z-20 flex items-center gap-1 rounded-lg border border-[var(--border-default)] bg-[var(--surface-card)]/90 p-1 backdrop-blur-md shadow-[var(--shadow-card)]">
        <LocaleSwitcher />
        <ThemeSwitcher />
      </div>

      <div className="w-full max-w-[400px]">
        <div className="mb-7 flex flex-col items-center text-center">
          <BrandMark name={brandName} logoUrl={bootstrap?.brand?.logo_url} />
          {bootstrap?.brand?.tagline ? (
            <p className="mt-2 text-xs text-[var(--ink-muted)]">{bootstrap.brand.tagline}</p>
          ) : null}
        </div>

        <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-6 shadow-[var(--shadow-elevated)] sm:p-7">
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
          <div className="mt-5 text-center text-xs text-[var(--ink-secondary)]">{footer}</div>
        ) : null}
      </div>
    </div>
  );
}
