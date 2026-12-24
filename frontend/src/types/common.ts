export interface PaginationMeta {
  page: number;
  per_page: number;
  total: number;
  total_pages: number;
}

export interface ApiEnvelope<T> {
  ok: boolean;
  data?: T;
  meta?: PaginationMeta;
  code?: string;
  message?: string;
  fields?: Record<string, string>;
}

export interface PaginatedResult<T> {
  items: T[];
  meta: PaginationMeta;
}

export type FilterOperator =
  | 'eq'
  | 'neq'
  | 'gt'
  | 'gte'
  | 'lt'
  | 'lte'
  | 'contains'
  | 'in'
  | 'null'
  | 'notnull';

export interface FilterRule {
  field: string;
  op: FilterOperator;
  value?: string | number | boolean | Array<string | number> | null;
  logic?: 'and' | 'or';
}

export interface ListQueryParams {
  page?: number;
  per_page?: number;
  q?: string;
  sort?: string;
  filter?: FilterRule[];
}

export type UserRole = 'user' | 'staff' | 'admin';

export type ThemeMode = 'light' | 'dark' | 'system';

export type LocaleCode =
  | 'en-US'
  | 'zh-CN'
  | 'zh-TW'
  | 'ja-JP'
  | 'ko-KR'
  | 'ru-RU'
  | 'vi-VN'
  | 'fa-IR';

export const SUPPORTED_LOCALES: ReadonlyArray<{ code: LocaleCode; label: string; short: string }> = [
  { code: 'en-US', label: 'English', short: 'EN' },
  { code: 'zh-CN', label: '简体中文', short: '简' },
  { code: 'zh-TW', label: '繁體中文', short: '繁' },
  { code: 'ja-JP', label: '日本語', short: 'JA' },
  { code: 'ko-KR', label: '한국어', short: 'KO' },
  { code: 'ru-RU', label: 'Русский', short: 'RU' },
  { code: 'vi-VN', label: 'Tiếng Việt', short: 'VI' },
  { code: 'fa-IR', label: 'فارسی', short: 'FA' },
] as const;

export type PeriodKey =
  | 'monthly'
  | 'quarterly'
  | 'half_yearly'
  | 'yearly'
  | 'two_yearly'
  | 'three_yearly'
  | 'onetime'
  | 'reset_traffic';

export const ALL_PERIOD_KEYS: readonly PeriodKey[] = [
  'monthly',
  'quarterly',
  'half_yearly',
  'yearly',
  'two_yearly',
  'three_yearly',
  'onetime',
  'reset_traffic',
] as const;

export const RECURRING_PERIOD_KEYS: readonly PeriodKey[] = [
  'monthly',
  'quarterly',
  'half_yearly',
  'yearly',
  'two_yearly',
  'three_yearly',
] as const;

export type PlanPrices = Partial<Record<PeriodKey, number | null>>;

/** 0=Pending, 1=Processing, 2=Cancelled, 3=Completed, 4=Discounted */
export type OrderStatus = 0 | 1 | 2 | 3 | 4;

/** 1=New Purchase, 2=Renewal, 3=Upgrade/Change, 4=Reset Traffic */
export type OrderType = 1 | 2 | 3 | 4;

/** 0=Pending, 1=Processing, 2=Valid, 3=Invalid */
export type CommissionStatus = 0 | 1 | 2 | 3;

/** 0=Open/Processing, 1=Closed */
export type TicketStatus = 0 | 1;

/** 0=Low, 1=Medium, 2=High */
export type TicketLevel = 0 | 1 | 2;

/** 0=Waiting Reply, 1=Replied */
export type TicketReplyStatus = 0 | 1;

/** 1=Fixed Amount (cents), 2=Percentage (1-100) */
export type CouponType = 1 | 2;

/** 1=General, 2=Plan, 3=Mystery, 4=Task */
export type GiftCardType = 1 | 2 | 3 | 4;

/** 0=Unused, 1=Used, 2=Disabled, 3=Expired */
export type GiftCardCodeStatus = 0 | 1 | 2 | 3;

/** 0=1st of Month, 1=Monthly Purchase Day, 2=No Reset, 3=Jan 1st, 4=Yearly Purchase Day */
export type ResetTrafficMethod = 0 | 1 | 2 | 3 | 4;

export type ProxyProtocolType =
  | 'shadowsocks'
  | 'vmess'
  | 'vless'
  | 'trojan'
  | 'hysteria'
  | 'tuic'
  | 'anytls'
  | 'socks'
  | 'naive'
  | 'http'
  | 'mieru';

export const PROXY_PROTOCOLS: readonly ProxyProtocolType[] = [
  'shadowsocks',
  'vmess',
  'vless',
  'trojan',
  'hysteria',
  'tuic',
  'anytls',
  'socks',
  'naive',
  'http',
  'mieru',
] as const;

export type PaymentCheckoutMode = 'settled' | 'qr' | 'redirect';

export interface PublicBrandConfig {
  name: string;
  tagline: string;
  logo_url: string | null;
  tos_url: string | null;
  currency: string;
  currency_symbol: string;
}

export interface PublicCaptchaConfig {
  enabled: boolean;
  provider: 'recaptcha' | 'recaptcha-v3' | 'turnstile' | '' | null;
  site_key: string | null;
  v3_threshold?: number;
}

export interface PublicAuthConfig {
  registration_open: boolean;
  email_otp_required: boolean;
  invite_required: boolean;
  email_domains: string[] | null;
  captcha: PublicCaptchaConfig;
  magic_link_enabled: boolean;
  tg_login_enabled: boolean;
  tg_bot_username: string | null;
}

export interface PublicThemeConfig {
  mode: ThemeMode;
  primary_color: string | null;
  background_url: string | null;
}

export interface BootstrapConfig {
  brand: PublicBrandConfig;
  auth: PublicAuthConfig;
  theme: PublicThemeConfig;
  locales: string[];
}

export interface AuthSessionResponse {
  access_token: string;
  expires_at: number;
  role: UserRole;
  sub_token: string;
}

export interface SignInPayload {
  email: string;
  password: string;
  remember?: boolean;
  captcha_token?: string;
}

export interface SignUpPayload {
  email: string;
  password: string;
  invite_code?: string;
  otp_code?: string;
  captcha_token?: string;
}

export interface SendOtpPayload {
  email: string;
  purpose?: 'signup' | 'recover';
  captcha_token?: string;
}

export interface SendOtpResponse {
  cooldown_sec: number;
}

export interface RecoverPasswordPayload {
  email: string;
  otp_code: string;
  new_password: string;
}

export interface MagicLinkPayload {
  email: string;
  redirect?: string;
}

export interface TelegramAuthPayload {
  id: number | string;
  first_name: string;
  last_name?: string;
  username?: string;
  photo_url?: string;
  auth_date: number;
  hash: string;
}
