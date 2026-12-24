import { useEffect, useRef, useState } from 'react';
import { Check, Globe, Monitor, Moon, Sun } from 'lucide-react';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import { SUPPORTED_LOCALES, type ThemeMode } from '@/types/common';

export function ThemeSwitcher() {
  const { t } = useT();
  const theme = useSessionStore((s) => s.theme);
  const setTheme = useSessionStore((s) => s.setTheme);
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDocClick = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', onDocClick);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onDocClick);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

  const options: Array<{ mode: ThemeMode; label: string; icon: typeof Sun }> = [
    { mode: 'light', label: t('common.themeLight'), icon: Sun },
    { mode: 'dark', label: t('common.themeDark'), icon: Moon },
    { mode: 'system', label: t('common.themeSystem'), icon: Monitor },
  ];

  const CurrentIcon = theme === 'dark' ? Moon : theme === 'light' ? Sun : Monitor;

  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-label={t('common.theme')}
        aria-expanded={open}
        aria-haspopup="menu"
        title={t('common.theme')}
        className="flex h-8 w-8 items-center justify-center rounded-lg text-[var(--ink-secondary)] transition-colors duration-150 hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
      >
        <CurrentIcon className="h-4 w-4" />
      </button>
      {open ? (
        <div
          role="menu"
          className="ui-scale-in absolute right-0 z-40 mt-1.5 w-36 rounded-xl border border-[var(--border-default)] bg-[var(--surface-elevated)] p-1 shadow-[var(--shadow-elevated)]"
        >
          {options.map(({ mode, label, icon: Icon }) => {
            const active = theme === mode;
            return (
              <button
                key={mode}
                type="button"
                role="menuitemradio"
                aria-checked={active}
                onClick={() => {
                  setTheme(mode);
                  setOpen(false);
                }}
                className={cn(
                  'flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-xs font-medium transition-colors duration-150 cursor-pointer',
                  active
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                    : 'text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)]',
                )}
              >
                <span className="inline-flex items-center gap-2">
                  <Icon className="h-3.5 w-3.5" />
                  <span>{label}</span>
                </span>
                {active ? <Check className="h-3.5 w-3.5" /> : null}
              </button>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}

export function LocaleSwitcher() {
  const { locale, setLocale, t } = useT();
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDocClick = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', onDocClick);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onDocClick);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

  const orderedLocales = [
    ...SUPPORTED_LOCALES.filter((l) => l.code === 'zh-CN' || l.code === 'en-US'),
    ...SUPPORTED_LOCALES.filter((l) => l.code !== 'zh-CN' && l.code !== 'en-US'),
  ];
  const current = orderedLocales.find((l) => l.code === locale) ?? orderedLocales[0];

  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-label={t('common.language')}
        aria-expanded={open}
        aria-haspopup="menu"
        title={t('common.language')}
        className="inline-flex h-8 items-center gap-1.5 rounded-lg px-2 text-xs font-medium text-[var(--ink-secondary)] transition-colors duration-150 hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
      >
        <Globe className="h-3.5 w-3.5" />
        <span>{current.short}</span>
      </button>
      {open ? (
        <div
          role="menu"
          className="ui-scale-in absolute right-0 z-40 mt-1.5 w-40 rounded-xl border border-[var(--border-default)] bg-[var(--surface-elevated)] p-1 shadow-[var(--shadow-elevated)]"
        >
          {orderedLocales.map((item) => {
            const active = locale === item.code;
            return (
              <button
                key={item.code}
                type="button"
                role="menuitemradio"
                aria-checked={active}
                onClick={() => {
                  setLocale(item.code);
                  setOpen(false);
                }}
                className={cn(
                  'flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-xs font-medium transition-colors duration-150 cursor-pointer',
                  active
                    ? 'bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                    : 'text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)]',
                )}
              >
                <span>{item.label}</span>
                {active ? (
                  <Check className="h-3.5 w-3.5" />
                ) : (
                  <span className="text-[10px] text-[var(--ink-muted)]">{item.short}</span>
                )}
              </button>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}

export function BrandMark({
  name,
  logoUrl,
  collapsed = false,
}: {
  name: string;
  logoUrl?: string | null;
  collapsed?: boolean;
}) {
  const initials = (name || 'P').slice(0, 2).toUpperCase();
  return (
    <div className="flex min-w-0 items-center gap-2.5">
      {logoUrl ? (
        <img
          src={logoUrl}
          alt={name}
          className="h-7 w-7 shrink-0 rounded-lg object-cover ring-1 ring-[var(--border-default)]"
        />
      ) : (
        <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-[var(--btn-primary-bg)] text-[11px] font-semibold tracking-tight text-[var(--btn-primary-fg)] shadow-[var(--shadow-card)]">
          {initials}
        </div>
      )}
      {!collapsed ? (
        <span className="truncate text-[14px] font-semibold tracking-tight text-[var(--ink-primary)]">
          {name}
        </span>
      ) : null}
    </div>
  );
}

export function UserAvatar({ email }: { email?: string | null }) {
  const letters = (email || 'U').slice(0, 2).toUpperCase();
  return (
    <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full border border-[var(--border-default)] bg-[var(--surface-subtle)] text-[11px] font-semibold text-[var(--ink-primary)]">
      {letters}
    </div>
  );
}
