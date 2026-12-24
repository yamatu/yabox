import type {
  CouponType,
  GiftCardType,
  OrderStatus,
  OrderType,
  PaymentCheckoutMode,
  PeriodKey,
  PlanPrices,
  ProxyProtocolType,
  ResetTrafficMethod,
  TicketLevel,
  TicketReplyStatus,
  TicketStatus,
  UserRole,
} from './common';

export interface UserProfileDTO {
  id: number;
  email: string;
  role?: UserRole;
  is_admin?: boolean;
  is_staff?: boolean;
  balance: number;
  commission_balance: number;
  discount: number | null;
  commission_rate: number | null;
  plan_id: number | null;
  transfer_enable: number;
  u: number;
  d: number;
  expired_at: number | null;
  next_reset_at: number | null;
  banned: boolean;
  remind_expire: boolean;
  remind_traffic: boolean;
  telegram_id: number | string | null;
  uuid: string;
  last_login_at: number | null;
  created_at: number;
}

export interface UserStatusDTO {
  authenticated: boolean;
  role: UserRole;
}

export interface UserSummaryDTO {
  pending_orders: number;
  open_cases: number;
  invited_users: number;
}

export interface UserPrefsDTO {
  tg_enabled: boolean;
  tg_discuss_url: string | null;
  withdraw_methods: string[];
  withdraw_closed: boolean;
  withdraw_min_cents: number;
  currency: string;
  currency_symbol: string;
  multi_tier_enabled: boolean;
  tier_rates: [number, number, number];
}

export interface ActiveSessionDTO {
  id: number | string;
  label: string;
  is_current: boolean;
  last_used_at: number | null;
  created_at: number;
  expires_at: number | null;
}

export interface RotateCredentialsResponse {
  uuid: string;
  sub_token: string;
  subscribe_url: string;
}

export interface HandoffUrlResponse {
  url: string;
  expires_in: number;
}

export interface TelegramBotInfoDTO {
  username: string;
  bind_command: string;
}

export interface PlanFeatureItem {
  feature: string;
  support: boolean;
}

export interface PlanDTO {
  id: number;
  group_id: number;
  name: string;
  content: string | null;
  transfer_enable: number;
  speed_limit: number | null;
  device_limit: number | null;
  capacity_limit: number | null;
  remaining_capacity?: number | null;
  tags: string[];
  show: boolean;
  sell: boolean;
  renew: boolean;
  reset_traffic_method: ResetTrafficMethod | null;
  prices: PlanPrices;
  created_at: number;
  updated_at: number;
}

export interface UserAccessDTO {
  plan_id: number | null;
  plan: PlanDTO | null;
  sub_token: string;
  subscribe_url: string;
  uuid: string;
  u: number;
  d: number;
  transfer_enable: number;
  expired_at: number | null;
  next_reset_at: number | null;
  reset_day: number | null;
  speed_limit: number | null;
  device_limit: number | null;
  online_count: number;
  available_protocols: string[];
}

export interface PortalEndpointDTO {
  id: number;
  type: ProxyProtocolType | string;
  version: string | number | null;
  name: string;
  rate: number;
  tags: string[];
  is_online: boolean;
  last_check_at: number | null;
}

export interface TrafficLogEntryDTO {
  record_at: number;
  u: number;
  d: number;
  server_rate: number;
}

export interface VoucherVerifyPayload {
  code: string;
  plan_id?: number;
  period?: PeriodKey;
}

export interface VoucherVerifyResponse {
  code: string;
  name: string;
  type: CouponType;
  value: number;
  discount_preview_cents?: number;
}

export interface PortalGatewayDTO {
  id: number;
  name: string;
  driver: string;
  icon: string | null;
  handling_fee_fixed: number;
  handling_fee_percent: number;
}

export interface OrderCreatePayload {
  plan_id: number;
  period: PeriodKey;
  voucher_code?: string;
}

export interface OrderCreateResponse {
  trade_no: string;
  status: OrderStatus;
  total_amount: number;
}

export interface OrderDTO {
  id?: number;
  trade_no: string;
  plan_id: number;
  plan_name?: string;
  type: OrderType;
  period: PeriodKey;
  status: OrderStatus;
  total_amount: number;
  handling_amount?: number;
  balance_amount?: number;
  discount_amount?: number;
  surplus_amount?: number;
  refund_amount?: number;
  paid_at?: number | null;
  created_at: number;
  updated_at?: number;
  plan?: PlanDTO | null;
}

export interface OrderDetailDTO extends OrderDTO {
  gateway?: PortalGatewayDTO | null;
  surplus_orders?: Array<{
    trade_no: string;
    total_amount: number;
  }>;
}

export interface OrderStateDTO {
  trade_no: string;
  status: OrderStatus;
  paid_at: number | null;
}

export interface OrderPayPayload {
  gateway_id: number;
  token?: string;
}

export interface OrderPayResponse {
  mode: PaymentCheckoutMode;
  payload: boolean | string;
  handling_amount: number;
}

export interface OrderCancelResponse {
  cancelled: boolean;
  refunded_balance: number;
}

export interface GiftCardTypeDTO {
  type: GiftCardType;
  key: string;
  label: string;
}

export interface GiftCardRewardsMap {
  balance?: number;
  transfer_enable?: number;
  expire_days?: number;
  device_limit?: number;
  reset_package?: boolean;
  plan_id?: number;
  plan_name?: string;
  plan_validity_days?: number;
  [key: string]: unknown;
}

export interface GiftCardPreviewDTO {
  template: {
    name: string;
    type: GiftCardType;
    description: string | null;
    theme_color: string | null;
    icon: string | null;
    background_image: string | null;
  };
  reward_preview: GiftCardRewardsMap;
  can_redeem: boolean;
  reason?: string | null;
}

export interface GiftCardRedeemResultDTO {
  template_name: string;
  rewards_given: GiftCardRewardsMap;
  invite_rewards?: GiftCardRewardsMap | null;
}

export interface GiftCardUsageDTO {
  id: number;
  code_masked: string;
  template_name: string;
  rewards_given: GiftCardRewardsMap;
  invite_rewards?: GiftCardRewardsMap | null;
  multiplier_applied: number;
  created_at: number;
}

export interface InviteCodeDTO {
  code: string;
  pv: number;
  status: number;
  created_at: number;
}

export interface ReferralStatsDTO {
  invited_count: number;
  valid_commission_cents: number;
  pending_commission_cents: number;
  commission_rate: number;
  available_commission_cents: number;
}

export interface ReferralsOverviewDTO {
  codes: InviteCodeDTO[];
  stats: ReferralStatsDTO;
}

export interface ReferralLedgerEntryDTO {
  id: number;
  trade_no: string;
  order_amount: number;
  get_amount: number;
  created_at: number;
}

export interface WalletTransferResponse {
  balance: number;
  commission_balance: number;
}

export interface WalletWithdrawPayload {
  method: string;
  account: string;
}

export interface WalletWithdrawResponse {
  case_id: number;
}

export interface CaseDTO {
  id: number;
  subject: string;
  level: TicketLevel;
  status: TicketStatus;
  reply_status: TicketReplyStatus;
  created_at: number;
  updated_at: number;
}

export interface CaseMessageDTO {
  id: number;
  is_mine: boolean;
  message: string;
  created_at: number;
}

export interface CaseDetailDTO extends CaseDTO {
  messages: CaseMessageDTO[];
}

export interface CaseCreatePayload {
  subject: string;
  level: TicketLevel;
  message: string;
}

export interface BulletinDTO {
  id: number;
  title: string;
  content: string;
  img_url: string | null;
  tags: string[];
  created_at: number;
}

export interface DocItemSummaryDTO {
  id: number;
  title: string;
  updated_at: number;
}

export interface DocCategoryGroupDTO {
  category: string;
  items: DocItemSummaryDTO[];
}

export interface DocsListResponse {
  categories: DocCategoryGroupDTO[];
}

export interface DocDetailDTO {
  id: number;
  category: string;
  title: string;
  body: string;
  updated_at: number;
}
