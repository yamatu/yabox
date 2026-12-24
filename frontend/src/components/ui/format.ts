import type { PeriodKey, ProxyProtocolType } from '@/types/common';

function resolveDefaultLocale(locale?: string): string {
  if (locale) return locale;
  if (typeof document !== 'undefined' && document.documentElement.lang) {
    return document.documentElement.lang;
  }
  return 'zh-CN';
}

export function formatCents(
  cents: number | null | undefined,
  symbol = '$',
  decimals = 2,
): string {
  const safe = typeof cents === 'number' && Number.isFinite(cents) ? cents : 0;
  const amount = safe / 100;
  return `${symbol}${amount.toFixed(decimals)}`;
}

export function formatBytes(bytes: number | null | undefined, decimals = 2): string {
  const safe = typeof bytes === 'number' && Number.isFinite(bytes) && bytes > 0 ? bytes : 0;
  if (safe === 0) return '0 B';
  const k = 1024;
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const i = Math.min(Math.floor(Math.log(safe) / Math.log(k)), units.length - 1);
  const val = safe / Math.pow(k, i);
  return `${val.toFixed(i === 0 ? 0 : decimals)} ${units[i]}`;
}

export function formatDateTime(unixSec: number | null | undefined, locale?: string): string {
  if (!unixSec) return '—';
  const date = new Date(unixSec * 1000);
  if (Number.isNaN(date.getTime())) return '—';
  return new Intl.DateTimeFormat(resolveDefaultLocale(locale), {
    year: 'numeric',
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  }).format(date);
}

export function formatDate(unixSec: number | null | undefined, locale?: string): string {
  if (!unixSec) return '—';
  const date = new Date(unixSec * 1000);
  if (Number.isNaN(date.getTime())) return '—';
  return new Intl.DateTimeFormat(resolveDefaultLocale(locale), {
    year: 'numeric',
    month: 'short',
    day: '2-digit',
  }).format(date);
}

export function formatRelativeTime(unixSec: number | null | undefined, locale?: string): string {
  if (!unixSec) return '—';
  const loc = resolveDefaultLocale(locale);
  const diffSec = Math.floor(Date.now() / 1000) - unixSec;
  if (Math.abs(diffSec) < 60) {
    return loc.startsWith('zh') ? '刚刚' : 'just now';
  }
  const rtf = new Intl.RelativeTimeFormat(loc, { numeric: 'auto' });
  const abs = Math.abs(diffSec);
  if (abs < 3600) return rtf.format(-Math.round(diffSec / 60), 'minute');
  if (abs < 86400) return rtf.format(-Math.round(diffSec / 3600), 'hour');
  if (abs < 2592000) return rtf.format(-Math.round(diffSec / 86400), 'day');
  return formatDate(unixSec, loc);
}

export function daysUntil(unixSec: number | null | undefined): number | null {
  if (!unixSec) return null;
  return Math.ceil((unixSec - Math.floor(Date.now() / 1000)) / 86400);
}

export async function copyToClipboard(text: string): Promise<boolean> {
  if (!text) return false;
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fallback below
  }
  try {
    const textarea = document.createElement('textarea');
    textarea.value = text;
    textarea.style.position = 'fixed';
    textarea.style.opacity = '0';
    document.body.appendChild(textarea);
    textarea.focus();
    textarea.select();
    const ok = document.execCommand('copy');
    textarea.remove();
    return ok;
  } catch {
    return false;
  }
}

export const PROTOCOL_COLORS: Record<ProxyProtocolType, string> = {
  shadowsocks: '#15803d',
  vmess: '#be185d',
  trojan: '#b45309',
  hysteria: '#2563eb',
  vless: '#334155',
  tuic: '#047857',
  socks: '#1d4ed8',
  naive: '#6d28d9',
  http: '#c2410c',
  mieru: '#166534',
  anytls: '#4f46e5',
};

export function getProtocolColor(type: string): string {
  const key = type.toLowerCase() as ProxyProtocolType;
  return PROTOCOL_COLORS[key] ?? '#3f3f46';
}

export function getLowestPriceCents(
  prices: Partial<Record<PeriodKey, number | null>> | undefined,
): { period: PeriodKey; cents: number } | null {
  if (!prices) return null;
  const order: PeriodKey[] = [
    'monthly',
    'quarterly',
    'half_yearly',
    'yearly',
    'two_yearly',
    'three_yearly',
    'onetime',
  ];
  let best: { period: PeriodKey; cents: number } | null = null;
  for (const period of order) {
    const val = prices[period];
    if (typeof val === 'number' && val >= 0) {
      if (!best || val < best.cents) {
        best = { period, cents: val };
      }
    }
  }
  return best;
}
