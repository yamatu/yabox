import { useCallback } from 'react';
import { useSessionStore } from '@/stores/session';
import type { LocaleCode } from '@/types/common';
import { en, type TranslationKey } from './en';
import { zh } from './zh';

export type { TranslationKey };

const DICTIONARIES: Partial<Record<LocaleCode, Record<TranslationKey, string>>> = {
  'en-US': en,
  'zh-CN': zh,
  'zh-TW': zh,
};

export function translate(
  locale: LocaleCode,
  key: TranslationKey | string,
  vars?: Record<string, string | number>,
): string {
  const dict = DICTIONARIES[locale] ?? en;
  const raw = (dict as Record<string, string>)[key] ?? (en as Record<string, string>)[key] ?? key;
  if (!vars) return raw;
  return raw.replace(/\{(\w+)\}/g, (_, k: string) =>
    vars[k] !== undefined ? String(vars[k]) : `{${k}}`,
  );
}

export function useT() {
  const locale = useSessionStore((s) => s.locale);
  const setLocale = useSessionStore((s) => s.setLocale);

  const t = useCallback(
    (key: TranslationKey | string, vars?: Record<string, string | number>) =>
      translate(locale, key, vars),
    [locale],
  );

  return { t, locale, setLocale };
}
