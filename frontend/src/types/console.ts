import type {
  CommissionStatus,
  CouponType,
  GiftCardCodeStatus,
  GiftCardType,
  LocaleCode,
  OrderStatus,
  OrderType,
  PeriodKey,
  PlanPrices,
  ProxyProtocolType,
  ResetTrafficMethod,
  TicketLevel,
  TicketReplyStatus,
  TicketStatus,
} from './common';
import type { CaseMessageDTO, GiftCardRewardsMap } from './portal';

// ============================================================================
// 1. Dashboard & Analytics
// ============================================================================

export interface ConsoleOverviewMetricsDTO {
  today_income: number;
  yesterday_income: number;
  day_income_growth: number;
  month_income: number;
  last_month_income: number;
  month_income_growth: number;
  pending_tickets: number;
  pending_commission: number;
  month_new_users: number;
  last_month_new_users: number;
  user_growth: number;
  total_users: number;
  active_users: number;
  today_upload: number;
  today_download: number;
  month_upload: number;
  month_download: number;
}

export interface OrderMetricPointDTO {
  date: string;
  paid_total: number;
  paid_count: number;
  commission_total: number;
  commission_count: number;
}

export interface OrderMetricsSummaryDTO {
  paid_total: number;
  paid_count: number;
  avg_paid_amount: number;
  commission_total: number;
  commission_count: number;
  commission_rate: number;
}

export interface OrderMetricsResponseDTO {
  series: OrderMetricPointDTO[];
  summary: OrderMetricsSummaryDTO;
}

export interface TrafficRankItemDTO {
  id: number;
  name: string;
  total: number;
  upload: number;
  download: number;
  previous_total: number;
  change_rate: number;
}

export interface UserTrafficStatDTO {
  record_at: number;
  u: number;
  d: number;
  server_rate: number;
  total: number;
}

export interface OpsSystemStatusDTO {
  uptime_sec: number;
  scheduler_healthy: boolean;
  last_cron_at: number | null;
  db_driver: string;
  cache_driver: string;
  ws_connections: number;
  go_version?: string;
}

export interface OpsQueueStatsDTO {
  status: 'normal' | 'degraded' | 'abnormal';
  wait_seconds: number;
  recent_jobs: number;
  jobs_per_minute: number;
  failed_jobs_7d: number;
  longest_queue: string;
  longest_queue_sec: number;
  active_workers: number;
  total_workers: number;
}

export interface OpsFailedJobDTO {
  id: string | number;
  queue: string;
  connection: string;
  job_name: string;
  exception: string;
  payload: Record<string, unknown> | string;
  failed_at: number;
}

export interface AdminAuditLogDTO {
  id: number;
  admin_id: number;
  admin_email?: string;
  method: string;
  path: string;
  status_code: number;
  ip: string;
  summary: string | null;
  created_at: number;
}

// ============================================================================
// 2. Settings, Templates, Gateways, Extensions & Appearance
// ============================================================================

export type SettingsGroupKey =
  | 'site'
  | 'safe'
  | 'subscribe'
  | 'invite'
  | 'server'
  | 'email'
  | 'telegram'
  | 'app'
  | 'frontend'
  | 'stealth'
  | 'subscribe_template';

export type SystemSettingsMap = Record<string, unknown>;

export interface MailTemplateSummaryDTO {
  name: 'verify' | 'notify' | 'remindExpire' | 'remindTraffic' | 'mailLogin' | string;
  label: string;
  customized: boolean;
  updated_at: number | null;
}

export interface MailTemplateDetailDTO extends MailTemplateSummaryDTO {
  required_vars: string[];
  optional_vars: string[];
  subject: string;
  content: string;
}

export type SubscribeTemplateClient =
  | 'singbox'
  | 'clash'
  | 'clashmeta'
  | 'stash'
  | 'surge'
  | 'surfboard';

export interface SubscribeTemplateDTO {
  client: SubscribeTemplateClient;
  content: string;
  updated_at: number | null;
}

export interface GatewayDriverFieldSchema {
  key: string;
  label: string;
  type:
    | 'text'
    | 'input'
    | 'secret'
    | 'password'
    | 'textarea'
    | 'select'
    | 'number'
    | 'checkbox'
    | 'switch';
  description?: string;
  required?: boolean;
  placeholder?: string;
  default?: string;
  options?: Array<{ value: string; label: string }>;
}

export interface ConsoleGatewayDTO {
  id: number;
  uuid: string;
  name: string;
  driver: string;
  icon: string | null;
  notify_domain: string | null;
  notify_url: string;
  handling_fee_fixed: number;
  handling_fee_percent: number;
  enable: boolean;
  sort: number;
  config: Record<string, unknown>;
  created_at: number;
  updated_at: number;
}

export interface ConsoleGatewaySavePayload {
  id?: number;
  name: string;
  driver: string;
  icon?: string | null;
  notify_domain?: string | null;
  handling_fee_fixed?: number;
  handling_fee_percent?: number;
  enable?: boolean;
  config: Record<string, unknown>;
}

export interface ExtensionConfigField {
  key: string;
  label: string;
  type: 'boolean' | 'string' | 'text' | 'number' | 'select';
  description?: string;
  default?: unknown;
  options?: Array<{ label: string; value: string | number }>;
}

export interface ExtensionPluginDTO {
  code: string;
  name: string;
  version: string;
  author: string;
  type: string;
  description: string;
  installed: boolean;
  enabled: boolean;
  is_protected: boolean;
  can_be_deleted?: boolean;
  need_upgrade?: boolean;
  readme?: string | null;
  config_schema?: ExtensionConfigField[];
  config?: Record<string, unknown>;
}

export interface AppearanceConfigDTO {
  brand_title: string;
  brand_tagline: string;
  logo_url: string | null;
  primary_color: string | null;
  default_theme: 'light' | 'dark' | 'system';
  background_url: string | null;
  custom_css: string | null;
  favicon_mode: 'generated' | 'custom';
  favicon_url: string;
  favicon_ico_url?: string;
  favicon_version?: string;
  favicon_etag?: string;
  favicon_content_type?: string;
  favicon_hash?: string;
}

export interface AppearanceFaviconResponseDTO {
  mode?: 'generated' | 'custom';
  favicon_mode?: 'generated' | 'custom';
  seed_set?: boolean;
  version?: string;
  favicon_version?: string;
  etag?: string;
  content_type?: string;
  icon_hash?: string;
  favicon_url: string;
  ico_url?: string;
}

// ============================================================================
// 3. Nodes (All 11 Protocols), Groups, Routes & Host Machines
// ============================================================================

export interface UtlsSettings {
  enabled: boolean;
  fingerprint: 'chrome' | 'firefox' | 'safari' | 'ios' | 'edge' | 'random' | string;
}

export interface EchSettings {
  enabled: boolean;
  config?: string;
  key?: string;
  query_server_name?: string;
}

export interface TlsSettings {
  server_name?: string;
  allow_insecure?: boolean;
  utls?: UtlsSettings;
  ech?: EchSettings;
}

export interface RealitySettings {
  server_name?: string;
  server_port?: number;
  allow_insecure?: boolean;
  private_key?: string;
  public_key?: string;
  short_id?: string;
  fingerprint?: string;
}

export interface MultiplexSettings {
  enabled: boolean;
  protocol?: 'smux' | 'yamux' | 'h2mux';
  max_connections?: number;
  padding?: boolean;
  brutal?: {
    enabled: boolean;
    up_mbps: number;
    down_mbps: number;
  };
}

export interface CertConfig {
  cert_mode: 'none' | 'self' | 'http' | 'dns' | 'content' | 'file';
  domain?: string;
  email?: string;
  http_port?: number;
  dns_provider?: string;
  dns_env?: Record<string, string> | string;
  cert_content?: string;
  key_content?: string;
}

export interface DynamicRateRule {
  start_time: string;
  end_time: string;
  multiplier: number;
}

export interface ShadowsocksSettings {
  cipher: string;
  plugin?: string;
  plugin_opts?: string;
  client_fingerprint?: string;
}

export interface VmessSettings {
  tls: 0 | 1;
  tls_settings?: TlsSettings;
  network: 'tcp' | 'ws' | 'grpc' | 'h2' | 'httpupgrade' | 'xhttp' | string;
  network_settings?: Record<string, unknown>;
  multiplex?: MultiplexSettings;
}

export interface VlessSettings {
  tls: 0 | 1 | 2;
  tls_settings?: TlsSettings;
  reality_settings?: RealitySettings;
  network: 'tcp' | 'ws' | 'grpc' | 'h2' | 'kcp' | 'httpupgrade' | 'xhttp' | string;
  network_settings?: Record<string, unknown>;
  flow?: '' | 'xtls-rprx-direct' | 'xtls-rprx-splice' | 'xtls-rprx-vision' | string;
  encryption?: {
    enabled: boolean;
    decryption?: string;
    encryption?: string;
  };
  multiplex?: MultiplexSettings;
}

export interface TrojanSettings {
  tls: 1 | 2;
  tls_settings?: TlsSettings;
  reality_settings?: RealitySettings;
  network: 'tcp' | 'ws' | 'grpc' | 'h2' | 'httpupgrade' | 'xhttp' | string;
  network_settings?: Record<string, unknown>;
  multiplex?: MultiplexSettings;
}

export interface HysteriaSettings {
  version: 1 | 2;
  alpn?: string;
  obfs?: {
    open: boolean;
    type?: string;
    password?: string;
  };
  tls?: TlsSettings;
  bandwidth?: {
    up?: number | null;
    down?: number | null;
  };
  hop_interval?: number | null;
  port_range?: string;
}

export interface TuicSettings {
  version: 4 | 5;
  congestion_control: 'bbr' | 'cubic' | 'new_reno';
  tls?: TlsSettings;
  alpn?: string[];
  udp_relay_mode: 'native' | 'quic';
}

export interface AnyTlsSettings {
  tls?: TlsSettings;
  padding_scheme?: string[];
}

export interface HttpOrNaiveSettings {
  tls: 0 | 1;
  tls_settings?: TlsSettings;
}

export interface MieruSettings {
  transport: 'TCP' | 'UDP';
  traffic_pattern?: string;
}

export type NodeProtocolSettings =
  | ShadowsocksSettings
  | VmessSettings
  | VlessSettings
  | TrojanSettings
  | HysteriaSettings
  | TuicSettings
  | AnyTlsSettings
  | HttpOrNaiveSettings
  | MieruSettings
  | Record<string, unknown>;

export interface NodeLoadStatus {
  cpu: number;
  mem_total: number;
  mem_used: number;
  swap_total?: number;
  swap_used?: number;
  disk_total?: number;
  disk_used?: number;
  uptime?: number;
  net_in_speed?: number;
  net_out_speed?: number;
  connections?: number;
  updated_at?: number;
}

export interface ConsoleNodeDTO {
  id: number;
  code: string | null;
  type: ProxyProtocolType;
  name: string;
  host: string;
  port: number | string;
  server_port: number;
  parent_id: number | null;
  machine_id: number | null;
  group_ids: number[];
  route_ids: number[];
  tags: string[];
  rate: number;
  dynamic_rate?: boolean;
  rate_time_ranges?: DynamicRateRule[];
  show: boolean;
  enabled: boolean;
  banned?: boolean;
  sort: number;
  u: number;
  d: number;
  traffic_limit: number;
  online_users: number;
  status: 0 | 1 | 2;
  available_status?: 0 | 1 | 2;
  is_online?: boolean;
  last_check_at: number | null;
  last_push_at?: number | null;
  load_status?: NodeLoadStatus | null;
  protocol_settings: NodeProtocolSettings;
  cert_config?: CertConfig | null;
  custom_outbounds?: unknown[];
  custom_routes?: unknown[];
  created_at: number;
  updated_at: number;
}

export interface ConsoleNodeSavePayload {
  id?: number;
  code?: string | null;
  type: ProxyProtocolType;
  name: string;
  host: string;
  port: number | string;
  server_port: number;
  parent_id?: number | null;
  machine_id?: number | null;
  group_ids: number[];
  route_ids?: number[];
  tags?: string[];
  rate: number;
  dynamic_rate?: boolean;
  rate_time_ranges?: DynamicRateRule[];
  show?: boolean;
  enabled?: boolean;
  banned?: boolean;
  traffic_limit?: number;
  protocol_settings: NodeProtocolSettings;
  cert_config?: CertConfig | null;
  custom_outbounds?: unknown[];
  custom_routes?: unknown[];
}

export interface KeygenEchResponse {
  config: string;
  key: string;
}

export interface KeygenRealityResponse {
  private_key: string;
  public_key: string;
  short_id: string;
}

export interface AgentConfigResponse {
  format: string;
  mode: 'native' | 'bridge';
  filename: string;
  content: string;
}

export interface PermissionGroupDTO {
  id: number;
  name: string;
  users_count: number;
  nodes_count: number;
  created_at: number;
  updated_at: number;
}

export type RouteAction = 'block' | 'direct' | 'dns' | 'proxy';

export interface RouteRuleDTO {
  id: number;
  remarks: string;
  match: string[];
  action: RouteAction;
  action_value: string | null;
  created_at: number;
  updated_at: number;
}

export interface HostLoadHistoryPointDTO {
  recorded_at: number;
  cpu: number;
  mem_percent: number;
  disk_percent: number;
  net_in_speed: number;
  net_out_speed: number;
}

export interface ConsoleHostDTO {
  id: number;
  name: string;
  notes: string | null;
  is_active: boolean;
  is_online: boolean;
  high_load: boolean;
  nodes_count: number;
  last_seen_at: number | null;
  load_status: NodeLoadStatus | null;
  created_at: number;
  updated_at: number;
}

export interface ConsoleHostSavePayload {
  id?: number;
  name: string;
  notes?: string | null;
  is_active?: boolean;
}

export interface HostTokenResponse {
  token: string;
}

export interface HostInstallCommandResponse {
  command: string;
}

// ============================================================================
// 4. Plans, Orders, Vouchers & Gift Cards
// ============================================================================

export interface ConsolePlanDTO {
  id: number;
  group_id: number;
  name: string;
  content: string | null;
  transfer_enable: number;
  speed_limit: number | null;
  device_limit: number | null;
  capacity_limit: number | null;
  active_users_count: number;
  tags: string[];
  show: boolean;
  sell: boolean;
  renew: boolean;
  sort: number;
  reset_traffic_method: ResetTrafficMethod | null;
  prices: PlanPrices;
  created_at: number;
  updated_at: number;
}

export interface ConsolePlanSavePayload {
  id?: number;
  group_id: number;
  name: string;
  content?: string | null;
  transfer_enable: number;
  speed_limit?: number | null;
  device_limit?: number | null;
  capacity_limit?: number | null;
  tags?: string[];
  show?: boolean;
  sell?: boolean;
  renew?: boolean;
  reset_traffic_method?: ResetTrafficMethod | null;
  prices: PlanPrices;
  force_update?: boolean;
}

export interface ConsoleOrderDTO {
  id: number;
  trade_no: string;
  user_id: number;
  user_email?: string;
  invite_user_id: number | null;
  plan_id: number;
  plan_name?: string;
  type: OrderType;
  period: PeriodKey;
  status: OrderStatus;
  total_amount: number;
  handling_amount: number;
  balance_amount: number;
  discount_amount: number;
  surplus_amount: number;
  refund_amount: number;
  commission_status: CommissionStatus;
  commission_balance: number;
  actual_commission_balance?: number;
  callback_no?: string | null;
  paid_at: number | null;
  created_at: number;
  updated_at: number;
}

export interface ConsoleOrderDetailDTO extends ConsoleOrderDTO {
  invite_user_email?: string | null;
  coupon_code?: string | null;
  payment_name?: string | null;
}

export interface ConsoleOrderAssignPayload {
  email: string;
  plan_id: number;
  period: PeriodKey;
  total_amount: number;
}

export interface ConsoleVoucherDTO {
  id: number;
  code: string;
  name: string;
  type: CouponType;
  value: number;
  show: boolean;
  limit_use: number | null;
  limit_use_with_user: number | null;
  used_count?: number;
  limit_plan_ids: number[] | null;
  limit_period: PeriodKey[] | null;
  started_at: number;
  ended_at: number;
  created_at: number;
  updated_at: number;
}

export interface ConsoleVoucherSavePayload {
  id?: number;
  name: string;
  type: CouponType;
  value: number;
  code?: string;
  limit_use?: number | null;
  limit_use_with_user?: number | null;
  limit_plan_ids?: number[] | null;
  limit_period?: PeriodKey[] | null;
  started_at: number;
  ended_at: number;
  generate_count?: number;
}

export interface GiftCardTemplateConditions {
  new_user_max_days?: number | null;
  new_user_only?: boolean;
  paid_user_only?: boolean;
  require_invite?: boolean;
  allowed_plans?: number[];
  disallowed_plans?: number[];
}

export interface GiftCardTemplateLimits {
  max_use_per_user?: number | null;
  cooldown_hours?: number | null;
  invite_reward_rate?: number | null;
}

export interface GiftCardRandomRewardItem {
  weight: number;
  rewards: GiftCardRewardsMap;
}

export interface ConsoleGiftCardTemplateDTO {
  id: number;
  name: string;
  type: GiftCardType;
  description: string | null;
  status: boolean;
  sort: number;
  theme_color: string | null;
  icon: string | null;
  background_image: string | null;
  conditions: GiftCardTemplateConditions;
  limits: GiftCardTemplateLimits;
  rewards: GiftCardRewardsMap & { random_rewards?: GiftCardRandomRewardItem[] };
  special_config?: {
    start_time?: number | null;
    end_time?: number | null;
    festival_bonus?: number | null;
  };
  codes_count?: number;
  usages_count?: number;
  created_at: number;
  updated_at: number;
}

export interface ConsoleGiftCardCodeDTO {
  id: number;
  code: string;
  template_id: number;
  template_name?: string;
  status: GiftCardCodeStatus;
  expires_at: number | null;
  max_usage: number;
  used_count: number;
  bound_user?: { id: number; email: string } | null;
  created_at: number;
}

export interface ConsoleGiftCardCodeGeneratePayload {
  template_id: number;
  count: number;
  prefix?: string;
  expires_hours?: number | null;
  max_usage?: number;
}

export interface ConsoleGiftCardUsageDTO {
  id: number;
  code: string;
  template_id: number;
  template_name: string;
  user_id: number;
  user_email: string;
  rewards_given: GiftCardRewardsMap;
  invite_rewards?: GiftCardRewardsMap | null;
  multiplier_applied: number;
  ip: string | null;
  created_at: number;
}

export interface ConsoleGiftCardStatsDTO {
  total_templates: number;
  active_templates: number;
  total_codes: number;
  used_codes: number;
  total_usages: number;
  daily_trend: Array<{ date: string; count: number }>;
  type_distribution: Array<{ type: GiftCardType; label: string; count: number }>;
}

// ============================================================================
// 5. Users, Traffic Resets, Cases, Bulletins, Docs & Migration
// ============================================================================

export interface ConsoleUserDTO {
  id: number;
  email: string;
  uuid: string;
  token: string;
  subscribe_url?: string;
  plan_id: number | null;
  plan_name?: string | null;
  group_id: number | null;
  group_name?: string | null;
  invite_user_id: number | null;
  inviter_email?: string | null;
  balance: number;
  commission_balance: number;
  commission_type: number;
  commission_rate: number | null;
  discount: number | null;
  u: number;
  d: number;
  transfer_enable: number;
  speed_limit: number | null;
  device_limit: number | null;
  online_count: number;
  last_online_at: number | null;
  expired_at: number | null;
  next_reset_at: number | null;
  banned: boolean;
  is_admin: boolean;
  is_staff: boolean;
  remind_expire: boolean;
  remind_traffic: boolean;
  telegram_id: number | string | null;
  remarks: string | null;
  last_login_at: number | null;
  created_at: number;
  updated_at: number;
}

export interface ConsoleUserUpdatePayload {
  email?: string;
  password?: string;
  inviter_email?: string | null;
  balance?: number;
  commission_balance?: number;
  u?: number;
  d?: number;
  transfer_enable?: number;
  expired_at?: number | null;
  plan_id?: number | null;
  banned?: boolean;
  commission_type?: number;
  commission_rate?: number | null;
  discount?: number | null;
  speed_limit?: number | null;
  device_limit?: number | null;
  is_admin?: boolean;
  is_staff?: boolean;
  remarks?: string | null;
}

export interface ConsoleUserCreatePayload {
  email: string;
  password?: string;
  plan_id?: number | null;
  group_id?: number | null;
  transfer_enable?: number;
  expired_at?: number | null;
  balance?: number;
  speed_limit?: number | null;
  device_limit?: number | null;
  remarks?: string | null;
}

export interface ConsoleUserCreateResponseDTO extends ConsoleUserDTO {
  initial_password?: string;
}

export interface ConsoleUserGeneratePayload {
  email?: string;
  email_prefix?: string;
  email_domain?: string;
  password?: string;
  expired_at?: number | null;
  plan_id?: number | null;
  transfer_enable?: number;
  balance?: number;
  generate_count: number;
  remarks?: string;
}

export interface ConsoleGeneratedUserDTO {
  id?: number;
  email: string;
  password: string;
  uuid?: string;
  token?: string;
  subscribe_url?: string;
  expired_at?: number | null;
}

export interface ConsoleUserBroadcastPayload {
  subject: string;
  content: string;
  filter?: unknown[];
}

export interface TrafficResetLogDTO {
  id: number;
  user_id: number;
  user_email?: string;
  reset_type: 'monthly' | 'first_day_month' | 'yearly' | 'first_day_year' | 'manual' | string;
  trigger_source: 'auto' | 'manual' | 'cron' | string;
  old_upload: number;
  old_download: number;
  old_total: number;
  reset_time: number;
  metadata?: Record<string, unknown> | null;
  created_at: number;
}

export interface TrafficResetStatsDTO {
  total_resets: number;
  auto_resets: number;
  manual_resets: number;
  cron_resets: number;
  by_type: Record<string, number>;
}

export interface ConsoleCaseDTO {
  id: number;
  user_id: number;
  user_email: string;
  subject: string;
  level: TicketLevel;
  status: TicketStatus;
  reply_status: TicketReplyStatus;
  created_at: number;
  updated_at: number;
}

export interface ConsoleCaseDetailDTO extends ConsoleCaseDTO {
  messages: CaseMessageDTO[];
}

export interface ConsoleBulletinDTO {
  id: number;
  title: string;
  content: string;
  img_url: string | null;
  tags: string[];
  show: boolean;
  sort: number;
  created_at: number;
  updated_at: number;
}

export interface ConsoleBulletinSavePayload {
  id?: number;
  title: string;
  content: string;
  img_url?: string | null;
  tags?: string[];
  show?: boolean;
}

export interface ConsoleDocDTO {
  id: number;
  title: string;
  category: string;
  language: LocaleCode | string;
  body: string;
  show: boolean;
  sort: number;
  created_at: number;
  updated_at: number;
}

export interface ConsoleDocSavePayload {
  id?: number;
  title: string;
  category: string;
  language: LocaleCode | string;
  body: string;
  show?: boolean;
}

export interface MigrationInspectRequest {
  driver: 'mysql' | 'postgres' | 'sqlite';
  dsn: string;
  table_prefix?: string;
}

export interface MigrationInspectReportDTO {
  driver: string;
  schema_generation: string;
  table_counts: Record<string, number>;
  email_collisions: Array<{ normalized: string; emails: string[] }>;
  password_algos: Record<string, number>;
  missing_tables: string[];
  missing_columns: string[];
  warnings: string[];
  ready: boolean;
}

export interface MigrationImportRequest {
  driver?: 'mysql' | 'postgres' | 'sqlite';
  dsn?: string;
  table_prefix?: string;
  dry_run?: boolean;
}

export interface MigrationImportResultDTO {
  dry_run: boolean;
  tables_imported: Record<string, number>;
  warnings: string[];
  duration_ms: number;
}

export interface MigrationBridgeNodeChannelDTO {
  node_id: number;
  node_name: string;
  channel: 'native_http' | 'native_ws' | 'legacy_v1' | 'legacy_v2' | 'legacy_ws' | 'idle' | string;
  last_seen_at: number | null;
}

export interface MigrationBridgeStatusDTO {
  node_bridge_enabled: boolean;
  sub_bridge_enabled: boolean;
  native_nodes_count: number;
  legacy_nodes_count: number;
  native_sub_hits_24h: number;
  legacy_sub_hits_24h: number;
  nodes: MigrationBridgeNodeChannelDTO[];
}

export interface MigrationBridgeConfigPayload {
  node_bridge_enabled?: boolean;
  sub_bridge_enabled?: boolean;
  allowed_hosts?: string[];
  allowed_cidrs?: string[];
  sunset_at?: string | null;
}

export interface MigrationFleetConfigEntryDTO {
  node_id: number;
  node_name: string;
  protocol: ProxyProtocolType;
  format: string;
  filename: string;
  content: string;
}

// ============================================================================
// 6. Client App Releases & Dynamic Remote Config
// ============================================================================

export type AppReleasePlatform = 'windows' | 'android' | 'macos' | 'linux' | 'ios';

export type AppReleaseStorageMode = 'local' | 'external';

export interface AppReleaseItem {
  id: number;
  platform: AppReleasePlatform;
  version: string;
  description: string;
  release_notes: string;
  force_update: boolean;
  direct_download: boolean;
  active: boolean;
  storage_mode: AppReleaseStorageMode;
  file_name: string;
  external_url: string;
  file_size: number;
  sha256: string;
  content_type: string;
  download_count: number;
  file_exists: boolean;
  download_url: string;
  stable_download_url: string;
  created_at: number | string;
  updated_at: number | string;
}

export interface ClientPanelEndpoint {
  url: string;
  description: string;
}

export interface ClientOnlineSupportEndpoint {
  url: string;
  description: string;
  apiBaseUrl?: string;
  wsBaseUrl?: string;
}

export interface ClientRemoteConfigSettings {
  panel_type: string;
  panels: Record<string, ClientPanelEndpoint[]>;
  online_support: ClientOnlineSupportEndpoint[];
  download_base_url: string;
  extra_json: string;
}

export interface AppReleaseEndpoints {
  config_json_url: string;
  manifest_json_url: string;
  check_update_base_url: string;
  latest_base_url: string;
}

export interface AppReleaseListResponse {
  items: AppReleaseItem[];
  client_config: ClientRemoteConfigSettings;
  generated_config: Record<string, unknown>;
  endpoints: AppReleaseEndpoints;
  storage_dir: string;
  max_upload_bytes: number;
}

export interface AppReleaseCreateInput {
  platform: AppReleasePlatform;
  version: string;
  description: string;
  release_notes?: string;
  force_update?: boolean;
  direct_download?: boolean;
  active?: boolean;
  storage_mode: AppReleaseStorageMode;
  external_url?: string;
  sha256?: string;
  file_size?: number;
  file?: File | null;
}

export interface AppReleaseUpdateInput {
  platform?: AppReleasePlatform;
  version?: string;
  description?: string;
  release_notes?: string;
  force_update?: boolean;
  direct_download?: boolean;
  active?: boolean;
  storage_mode?: AppReleaseStorageMode;
  external_url?: string;
  sha256?: string;
  file_size?: number;
}

export type UploadProgressCallback = (loaded: number, total: number, pct: number) => void;
