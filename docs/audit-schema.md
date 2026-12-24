# Xboard Upstream Database Schema, Models & System Settings Audit

> **Audit Target:** `https://github.com/cedar2025/Xboard.git` (cloned cleanly at commit `d826a3b`)
> **Scope:** All 44 database migrations (`database/migrations/*.php`), 2 seeders, 30 Eloquent models (`app/Models/*.php`), 4 observers (`app/Observers/*.php`), `v2_settings` catalog (145+ keys), JSON column internal structures, and Redis runtime keys.
> **Purpose:** Authoritative data-layer reference for Yabox's Go rewrite and zero-downtime drop-in database compatibility with existing Xboard deployments.

---

## 1. Critical Drop-In Migration & Compatibility Rules

Anyone implementing a Go backend directly against an existing Xboard database **must** respect the following exact storage quirks:

### 1.1 Timestamp Column Formats (Mixed Unix Integer vs SQL DATETIME/TIMESTAMP!)
Xboard mixes legacy V2Board Unix-epoch `INTEGER` timestamps (`$dateFormat = 'U'`) with newer Laravel `TIMESTAMP`/`DATETIME` columns (`$table->timestamps()`).

| Storage Type | Tables |
| :--- | :--- |
| **Unix Epoch `INTEGER` (`created_at`, `updated_at`)** | `v2_user`, `v2_plan`, `v2_order`, `v2_coupon`, `v2_payment`, `v2_commission_log`, `v2_invite_code`, `v2_server_group`, `v2_server_route`, `v2_stat`, `v2_stat_user`, `v2_stat_server`, `v2_ticket`, `v2_ticket_message`, `v2_notice`, `v2_knowledge`, `v2_mail_log`, `v2_gift_card_template`, `v2_gift_card_code`, `v2_admin_audit_log` (unsigned int), `v2_log` (legacy) |
| **Unix Epoch `INTEGER` (`created_at` only, no `updated_at`)** | `v2_gift_card_usage` |
| **SQL `TIMESTAMP` / `DATETIME` (`created_at`, `updated_at`)** | `v2_server`, `v2_server_machine`, `v2_server_machine_load_history`, `v2_settings`, `v2_plugins`, `v2_traffic_reset_logs`, `v2_subscribe_templates`, `v2_mail_templates`, `personal_access_tokens` |
| **Mixed within same table** | `v2_user`: `created_at`/`updated_at`/`expired_at`/`last_login_at`/`next_reset_at`/`last_reset_at`/`t` are Unix `INT`/`BIGINT`, **EXCEPT `last_online_at` which is SQL `TIMESTAMP`!**<br>`v2_server`: `created_at`/`updated_at` are SQL `TIMESTAMP`, **but `Server` model casts them to Unix `'timestamp'` and uses `(string) $unixTs` inside `md5()` for Shadowsocks-2022 `server_key` derivation!**<br>`v2_server_machine`: `last_seen_at` is `UNSIGNED INT` Unix epoch, while `created_at`/`updated_at` are SQL `TIMESTAMP`.<br>`v2_server_machine_load_history`: `recorded_at` is `UNSIGNED INT` Unix epoch, while `created_at`/`updated_at` are SQL `TIMESTAMP`.<br>`v2_plugins`: `installed_at`, `created_at`, `updated_at` are SQL `TIMESTAMP`.<br>`v2_traffic_reset_logs`: `reset_time`, `created_at`, `updated_at` are SQL `TIMESTAMP`. |

### 1.2 Monetary & Traffic Unit Conventions (CRITICAL!)
| Domain | Table / Column | Stored Unit | Notes |
| :--- | :--- | :--- | :--- |
| **Plan prices** | `v2_plan.prices` (JSON) | **Major currency unit (float, 2 decimal places, e.g. `19.99` CNY)** | Migration `2025_01_04` converted legacy cent columns via `/ 100`. `PlanSave` rounds to 2 decimals. `PlanResource` multiplies by `100` to output legacy cent fields (`month_price`, etc.) to the V1 User API! |
| **Order amounts** | `v2_order.*_amount`, `surplus_credit`, `*commission_balance` | **Minor unit / cents (`INT`, e.g. `1999`)** | All money columns on `v2_order` are integer cents. |
| **User balances** | `v2_user.balance`, `v2_user.commission_balance` | **Minor unit / cents (`INT`)** | |
| **Commission logs** | `v2_commission_log.order_amount`, `get_amount` | **Minor unit / cents (`INT`)** | |
| **Coupon fixed value** | `v2_coupon.value` | `type=1`: **cents (`INT`)**; `type=2`: **integer percentage (1–100)** | |
| **Payment handling fee** | `v2_payment.handling_fee_fixed`, `handling_fee_percent` | `fixed`: **cents (`INT`)**; `percent`: **`DECIMAL(5,2)` (e.g. `2.50` = 2.5%)** | |
| **Plan traffic quota** | `v2_plan.transfer_enable` | **Gigabytes (`GiB`, integer, e.g. `100` = 100 GiB)** | Despite misleading comment `"Transfer limit in bytes"` in migration `2025_01_04`, `PlanController` / `OrderService` multiply by `1073741824` (`1 << 30`) when assigning to `v2_user.transfer_enable`! |
| **User traffic** | `v2_user.transfer_enable`, `u`, `d` | **Bytes (`BIGINT`)** | `transfer_enable = plan.transfer_enable * 1073741824` |
| **Server traffic** | `v2_server.transfer_enable`, `u`, `d` | **Bytes (`BIGINT`)** | `0` or `NULL` on `transfer_enable` = unlimited |
| **Traffic stats & reset logs** | `v2_stat_user.u/d`, `v2_stat_server.u/d`, `v2_stat.transfer_used_total`, `v2_traffic_reset_logs.*` | **Bytes (`BIGINT` / string)** | |
| **Speed & bandwidth limits** | `v2_plan.speed_limit`, `v2_user.speed_limit`, Hysteria `bandwidth.up/down` | **Mbps (`INT`)** | `NULL` or `0` = unlimited |
| **IP storage** | `v2_user.last_login_ip` | **`INTEGER` (IPv4 `ip2long`)** | Nullable integer. (Admin audit log `ip` and gift card `ip_address` are `VARCHAR` supporting IPv6.) |

### 1.3 String / JSON Array Type Quirks
- `v2_server.group_ids`: Stored as JSON array of **strings** (e.g. `["1", "2"]`). Queries use `WHERE JSON_CONTAINS(group_ids, '"1"')` (`ServerGroup::servers()` and `ServerService::getAvailableServers()` cast `$groupId` to `(string)`). A Go implementation should normalize/match both string and integer JSON elements for safety, and write strings to stay 100% compatible with Xboard.
- `v2_user.email`: Normalized via Unicode NFC + lowercase local-part + IDNA UTS46 ASCII punycode domain (`User::normalizeEmail`). Stored with **bytewise/binary collation** (`utf8mb4_bin` on MySQL, `COLLATE "C"` on PostgreSQL, `Latin1_General_100_BIN2` on SQLSRV, `BINARY` on SQLite) since migration `2026_11_02_000001`.
- `v2_settings.value`: `MEDIUMTEXT`, automatically JSON-decoded on read unless it matches purely numeric `/^[\d.]+$/` (`Setting::getContentValue()`). Arrays are JSON-encoded on write. Keys are always lowercased (`strtolower($key)`).
- **SS2022 Server Key Derivation (`Helper::getServerKey`)**: `base64_encode(substr(md5((string)$unix_timestamp), 0, $length))` where `$unix_timestamp` is the node's (or its parent node's, if `parent_id` is set) `created_at` Unix integer timestamp, `$length = 16` for `2022-blake3-aes-128-gcm` and `32` for `2022-blake3-aes-256-gcm` / `2022-blake3-chacha20-poly1305`. User key is `base64_encode(substr($user->uuid, 0, $length))`. Client password is `"{$serverKey}:{$userKey}"`.

### 1.4 Supported Databases & Engine Settings (`config/database.php`)
- **MySQL/MariaDB**: `charset=utf8mb4`, `collation=utf8mb4_unicode_ci`, `strict=true` (exception: `v2_user.email` uses `utf8mb4_bin`).
- **PostgreSQL**: `charset=utf8`, `search_path=public` (exception: `v2_user.email` uses `COLLATE "C"`).
- **SQLite**: `journal_mode=wal`, `synchronous=normal`, `busy_timeout=30000`, `foreign_key_constraints=true`. Note: on SQLite, `v2_stat` and `v2_stat_user` skip unique/composite indexes in `2023_03_19_000000_create_v2_tables.php`!
- **SQL Server (`sqlsrv`)**: Supported in `config/database.php` and email collation migration.

### 1.5 Dropped Legacy Tables & Orphaned Models
- **Dropped in `2025_01_05_131425_create_v2_server_table.php`** (migrated into unified `v2_server`):
  `v2_server_trojan`, `v2_server_vmess`, `v2_server_vless`, `v2_server_shadowsocks`, `v2_server_hysteria`.
  (Original row IDs were preserved in `v2_server.code` as strings, with `UNIQUE(type, code)` so legacy UniProxy configs referencing old per-type node IDs still resolve via `ServerService::getServer()`!)
- **Still present in fresh installs, superseded by `v2_admin_audit_log`**: `v2_log` (created in `2023_03_19_000000`, never dropped in `2026_03_11_000001_replace_v2_log_with_admin_audit_log.php`).
- **Orphaned PHP Models (no table created by migrations)**: `App\Models\ServerLog` (`v2_server_log`), `App\Models\ServerStat` (`v2_server_stat`).

---

## 2. Exhaustive Table-by-Table Schema Reference

All schemas below reflect the **final evolved state** after applying all 44 migrations in `database/migrations/` up to commit `d826a3b`.

---

### 2.1 `v2_user` (`App\Models\User`)
Primary user account & subscription state table. Timestamps: Unix `INTEGER` (except `last_online_at`: SQL `TIMESTAMP`).

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `invite_user_id` | `INT` | YES | `NULL` | FK (logical) -> `v2_user.id` |
| `telegram_id` | `BIGINT` | YES | `NULL` | Bound Telegram user ID |
| `email` | `VARCHAR(64)` | NO | — | `UNIQUE(email)` (`email`). Binary collation (`utf8mb4_bin` / `C`). Normalized on write via `User::normalizeEmail()`. |
| `password` | `VARCHAR(64)` | NO | — | Bcrypt (`$2y$...`) or legacy hash. Hidden in model JSON. |
| `password_algo` | `CHAR(10)` | YES | `NULL` | `NULL` (bcrypt), `'md5'`, `'sha256'`, `'md5salt'`, `'sha256salt'` |
| `password_salt` | `CHAR(10)` | YES | `NULL` | Salt for `md5salt` / `sha256salt` |
| `balance` | `INT` | NO | `0` | Account balance in **cents** |
| `discount` | `INT` | YES | `NULL` | User-specific permanent discount percentage (0–100) |
| `commission_type` | `TINYINT` | NO | `0` | `0`: system (`COMMISSION_TYPE_SYSTEM`), `1`: period/cycle (`COMMISSION_TYPE_PERIOD`), `2`: onetime (`COMMISSION_TYPE_ONETIME`) |
| `commission_rate` | `INT` | YES | `NULL` | Custom commission percentage override (model casts to `float`) |
| `commission_balance` | `INT` | NO | `0` | Withdrawable commission balance in **cents** |
| `t` | `INT` | NO | `0` | Last traffic activity Unix timestamp |
| `u` | `BIGINT` | NO | `0` | Uploaded bytes in current cycle |
| `d` | `BIGINT` | NO | `0` | Downloaded bytes in current cycle |
| `transfer_enable` | `BIGINT` | NO | `0` | Total allowed traffic in **bytes** |
| `banned` | `TINYINT(1)` / `BOOL` | NO | `0` | `true` = account disabled |
| `is_admin` | `TINYINT(1)` / `BOOL` | NO | `0` | Admin privilege flag |
| `last_login_at` | `INT` | YES | `NULL` | Last login Unix timestamp |
| `is_staff` | `TINYINT(1)` / `BOOL` | NO | `0` | Staff privilege flag |
| `last_login_ip` | `INT` | YES | `NULL` | Last login IPv4 (`ip2long`) |
| `uuid` | `VARCHAR(36)` | NO | — | Proxy authentication UUID v4 |
| `group_id` | `INT` | YES | `NULL` | Server permission group ID -> `v2_server_group.id` |
| `plan_id` | `INT` | YES | `NULL` | Active subscription plan ID -> `v2_plan.id` |
| `speed_limit` | `INT` | YES | `NULL` | Speed cap in Mbps (`NULL`/`0` = unlimited) |
| `remind_expire` | `TINYINT` | YES | `1` | Cast to `bool`; expiry email reminder toggle |
| `remind_traffic` | `TINYINT` | YES | `1` | Cast to `bool`; 80% traffic email reminder toggle |
| `token` | `CHAR(32)` | NO | — | Subscription URL token (32-char lowercase hex `[a-f0-9]{32}`) |
| `expired_at` | `BIGINT` | YES | `0` | Subscription expiry Unix timestamp (`NULL` = never expires / onetime; `0` = no active subscription) |
| `next_reset_at` | `INT` | YES | `NULL` | Next automatic traffic reset Unix timestamp |
| `last_reset_at` | `INT` | YES | `NULL` | Last traffic reset Unix timestamp |
| `reset_count` | `INT` | NO | `0` | Cumulative traffic reset count |
| `device_limit` | `INT` | YES | `NULL` | Max simultaneous online IP/devices (`NULL`/`0` = unlimited) |
| `online_count` | `INT` | YES | `NULL` | Cached live online device count |
| `last_online_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` of last online presence update |
| `remarks` | `TEXT` | YES | `NULL` | Admin remarks |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

**Indexes:**
- `PRIMARY KEY (id)`
- `UNIQUE email (email)`
- `INDEX (u, d, expired_at, group_id, banned, transfer_enable)` (composite for node `/user` pull queries)
- `INDEX (t)`
- `INDEX (online_count)`
- `INDEX (created_at)`
- `INDEX idx_next_reset_at (next_reset_at)`

**Model Helpers & Semantics:**
- `isActive()`: `!$banned && ($expired_at === null || $expired_at > time()) && $plan_id !== null`
- `isAvailable()`: `isActive() && max(0, $transfer_enable - ($u + $d)) > 0`
- `shouldResetTraffic()`: `isActive() && $next_reset_at !== null && $next_reset_at <= time()`
- Uses Laravel Sanctum `HasApiTokens` (`personal_access_tokens` polymorphic relation `App\Models\User`).
- Note: PHPDoc mentions `parent_id` and `commission_auto_check`, neither column actually exists in `v2_user` migrations.

---

### 2.2 `v2_plan` (`App\Models\Plan`)
Subscription plans. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `group_id` | `INT UNSIGNED` | YES | `NULL` | Permission group ID -> `v2_server_group.id` |
| `transfer_enable` | `BIGINT UNSIGNED` | YES | `NULL` | Traffic quota in **GiB** (multiplied by `1073741824` when assigned to user!) |
| `name` | `VARCHAR(255)` | NO | — | Plan display name |
| `prices` | `JSON` | YES | `NULL` | Map of period key -> float major currency price (see §3.2) |
| `sell` | `TINYINT(1)` / `BOOL` | NO | `0` | Whether plan is purchasable (`sell`) |
| `speed_limit` | `INT UNSIGNED` | YES | `NULL` | Speed limit in Mbps (`0` or `NULL` = unlimited) |
| `device_limit` | `INT UNSIGNED` | YES | `NULL` | Max devices (`0` or `NULL` = unlimited) |
| `show` | `TINYINT(1)` / `BOOL` | NO | `0` | Visible in storefront |
| `sort` | `INT` | YES | `NULL` | Ascending sort order |
| `renew` | `TINYINT(1)` / `BOOL` | NO | `1` | Allow existing subscribers to renew |
| `content` | `TEXT` | YES | `NULL` | Description (Markdown/HTML/JSON); supports template vars `{{transfer}}`, `{{speed}}`, `{{devices}}`, `{{reset_method}}` |
| `tags` | `JSON` | YES | `NULL` | Array of tag strings |
| `reset_traffic_method` | `INT` | YES | `0` | `NULL`: follow system, `0`: 1st of month, `1`: monthly anniversary, `2`: never, `3`: Jan 1st yearly, `4`: yearly anniversary |
| `capacity_limit` | `INT UNSIGNED` | YES | `0` | Max concurrent active users (`NULL` = unlimited; note migration default is `0` while `PlanService::hasCapacity` treats `null` as unlimited and `<= 0` as sold out!) |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

---

### 2.3 `v2_order` (`App\Models\Order`)
Customer orders & payment/commission records. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `invite_user_id` | `INT` | YES | `NULL` | Inviter user ID at order time |
| `user_id` | `INT` | NO | — | Buyer user ID |
| `plan_id` | `INT` | NO | — | Plan ID |
| `coupon_id` | `INT` | YES | `NULL` | Applied coupon ID |
| `payment_id` | `INT` | YES | `NULL` | Selected payment method ID (`v2_payment.id`) |
| `type` | `INT` | NO | — | `1`: New purchase (`TYPE_NEW_PURCHASE`), `2`: Renewal (`TYPE_RENEWAL`), `3`: Upgrade (`TYPE_UPGRADE`), `4`: Reset traffic (`TYPE_RESET_TRAFFIC`) |
| `period` | `VARCHAR(255)` | NO | — | New format since `2025_01_13`: `monthly`, `quarterly`, `half_yearly`, `yearly`, `two_yearly`, `three_yearly`, `onetime`, `reset_traffic` |
| `trade_no` | `VARCHAR(36)` | NO | — | `UNIQUE(trade_no)`. Generated via `Helper::generateOrderNo()`: `date('YmdHms') . substr(microtime(), 2, 6) . mt_rand(10000, 99999)` |
| `callback_no` | `VARCHAR(255)` | YES | `NULL` | External gateway transaction ID |
| `total_amount` | `INT` | NO | — | Final payable amount in **cents** (excluding handling fee, or after discount/surplus/balance) |
| `handling_amount` | `INT` | YES | `NULL` | Payment gateway handling fee in **cents** |
| `discount_amount` | `INT` | YES | `NULL` | Coupon + user discount deducted in **cents** |
| `surplus_amount` | `INT` | YES | `NULL` | Surplus value from previous plan deducted on upgrade in **cents** |
| `surplus_credit` | `INT` | YES | `NULL` | Renamed from `refund_amount` in `2026_05_30_000000`. Excess surplus credited to user balance in **cents** |
| `balance_amount` | `INT` | YES | `NULL` | Amount paid from `v2_user.balance` in **cents** |
| `surplus_order_ids` | `TEXT` | YES | `NULL` | JSON array of previous order IDs offset by this upgrade (`cast: array`) |
| `status` | `INT` | NO | `0` | `0`: Pending (`STATUS_PENDING`), `1`: Processing (`STATUS_PROCESSING`), `2`: Cancelled (`STATUS_CANCELLED`), `3`: Completed (`STATUS_COMPLETED`), `4`: Discounted/Offset (`STATUS_DISCOUNTED`) |
| `commission_status` | `INT` | NO | `0` | `0`: Pending confirmation, `1`: Distributing, `2`: Valid/Paid, `3`: Invalid/Void |
| `commission_balance` | `INT` | NO | `0` | Calculated commission in **cents** |
| `actual_commission_balance` | `INT` | YES | `NULL` | Actual commission distributed in **cents** |
| `paid_at` | `INT` | YES | `NULL` | Payment completion Unix timestamp |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

**Indexes:**
- `PRIMARY KEY (id)`
- `UNIQUE trade_no (trade_no)`
- `INDEX (created_at)`, `INDEX (updated_at)`, `INDEX (status)`, `INDEX (total_amount)`, `INDEX (commission_status)`, `INDEX (invite_user_id)`, `INDEX (commission_balance)`

---

### 2.4 `v2_coupon` (`App\Models\Coupon`)
Discount coupons. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `code` | `VARCHAR(255)` | NO | — | Coupon redemption code |
| `name` | `VARCHAR(255)` | NO | — | Coupon display name |
| `type` | `INT` | NO | — | `1`: fixed amount discount (cents), `2`: percentage discount (1–100) |
| `value` | `INT` | NO | — | Discount value (cents if `type=1`, percent if `type=2`) |
| `show` | `TINYINT(1)` / `BOOL` | NO | `0` | Active/enabled toggle |
| `limit_use` | `INT` | YES | `NULL` | Global remaining/max uses (`NULL` = unlimited) |
| `limit_use_with_user` | `INT` | YES | `NULL` | Max uses per user (`NULL` = unlimited) |
| `limit_plan_ids` | `VARCHAR(255)` | YES | `NULL` | JSON array of allowed plan IDs (`cast: array`) |
| `limit_period` | `VARCHAR(255)` | YES | `NULL` | JSON array of allowed periods (`cast: array`; accessor normalizes legacy keys via `PlanService::getPeriodKey`) |
| `started_at` | `INT` | NO | — | Valid-from Unix timestamp |
| `ended_at` | `INT` | NO | — | Valid-until Unix timestamp |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

---

### 2.5 `v2_payment` (`App\Models\Payment`)
Configured payment gateway instances. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `uuid` | `CHAR(32)` | NO | — | Public callback identifier used in `/api/v1/guest/payment/notify/{method}/{uuid}` |
| `payment` | `VARCHAR(16)` | NO | — | Payment plugin class/code (e.g. `AlipayF2f`, `Epay`, `Mgate`, `Btcpay`, `Coinbase`, `CoinPayments`) |
| `name` | `VARCHAR(255)` | NO | — | User-facing payment method title |
| `icon` | `TEXT` | YES | `NULL` | Icon URL or SVG/base64 (widened from `VARCHAR(255)` to `TEXT` in `2024_03_19`) |
| `config` | `TEXT` | NO | — | JSON object of gateway credentials/options (`cast: array`, `$hidden` in JSON serialization) |
| `notify_domain` | `VARCHAR(128)` | YES | `NULL` | Optional custom callback domain override |
| `handling_fee_fixed` | `INT` | YES | `NULL` | Fixed fee in **cents** |
| `handling_fee_percent` | `DECIMAL(5,2)` | YES | `NULL` | Percentage fee (e.g. `2.50` = 2.5%) |
| `enable` | `TINYINT(1)` / `BOOL` | NO | `0` | Enabled toggle |
| `sort` | `INT` | YES | `NULL` | Display sort order |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

---

### 2.6 `v2_commission_log` (`App\Models\CommissionLog`)
Affiliate commission distribution ledger. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `invite_user_id` | `INT` | NO | — | Recipient inviter user ID |
| `user_id` | `INT` | NO | — | Ordering invitee user ID |
| `trade_no` | `CHAR(36)` | NO | — | Order `trade_no` |
| `order_amount` | `INT` | NO | — | Order amount in **cents** |
| `get_amount` | `INT` | NO | — | Commission earned in **cents** |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

**Indexes:** `PRIMARY KEY (id)`, `INDEX (created_at)`, `INDEX (get_amount)`.

---

### 2.7 `v2_invite_code` (`App\Models\InviteCode`)
User referral invite codes. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `user_id` | `INT` | NO | — | Owner user ID |
| `code` | `CHAR(32)` | NO | — | Random 8-char invite code (column length 32) |
| `status` | `TINYINT(1)` / `BOOL` | NO | `0` | `0`: Unused (`STATUS_UNUSED`), `1`: Used (`STATUS_USED`) |
| `pv` | `INT` | NO | `0` | Page views / click count |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

---

### 2.8 `v2_server` (`App\Models\Server`)
Unified proxy node table supporting 11 protocols. Timestamps: **SQL `TIMESTAMP`** (cast to Unix int by model!).

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `type` | `VARCHAR(255)` | NO | — | One of `VALID_TYPES`: `hysteria`, `vless`, `trojan`, `vmess`, `tuic`, `shadowsocks`, `anytls`, `socks`, `naive`, `http`, `mieru`. Aliases: `v2ray -> vmess`, `hysteria2 -> hysteria`. |
| `code` | `VARCHAR(255)` | YES | `NULL` | Legacy per-type ID or custom node lookup key. `UNIQUE(type, code)`. |
| `parent_id` | `INT UNSIGNED` | YES | `NULL` | Relay/child node references parent `v2_server.id` (inherits live status, online count, SS2022 `created_at` key). |
| `machine_id` | `BIGINT UNSIGNED` | YES | `NULL` | FK -> `v2_server_machine.id` (`ON DELETE SET NULL`) |
| `group_ids` | `JSON` | YES | `NULL` | JSON array of string permission group IDs, e.g. `["1", "2"]` |
| `route_ids` | `JSON` | YES | `NULL` | JSON array of `v2_server_route.id` |
| `name` | `VARCHAR(255)` | NO | — | Node display name |
| `rate` | `DECIMAL(8,2)` | NO | — | Base traffic multiplier (e.g. `1.00`, `0.50`, `2.00`) |
| `transfer_enable` | `BIGINT` | YES | `NULL` | Per-node traffic cap in **bytes** (`0` or `NULL` = unlimited) |
| `u` | `BIGINT` | NO | `0` | Accumulated node upload bytes |
| `d` | `BIGINT` | NO | `0` | Accumulated node download bytes |
| `rate_time_enable` | `TINYINT(1)` / `BOOL` | NO | `0` | Enable time-of-day dynamic rate multipliers |
| `rate_time_ranges` | `JSON` | YES | `NULL` | Array of `{"start":"HH:MM","end":"HH:MM","rate":float}` |
| `tags` | `JSON` | YES | `NULL` | Array of tag strings |
| `host` | `VARCHAR(255)` | NO | — | Client-facing hostname or IP |
| `port` | `VARCHAR(255)` | NO | — | Client-facing port or port-hopping range (e.g. `"443"` or `"20000-30000"`) |
| `server_port` | `INT` | NO | — | Backend daemon listening port |
| `protocol_settings` | `JSON` | YES | `NULL` | Protocol-specific config object (see §3.1 for ALL 11 schemas!) |
| `custom_outbounds` | `JSON` | YES | `NULL` | Custom node core outbounds passed through in `/config` |
| `custom_routes` | `JSON` | YES | `NULL` | Custom node core routing rules passed through in `/config` |
| `cert_config` | `JSON` | YES | `NULL` | Node TLS certificate provisioning config (`cert_mode`/`mode`, etc.) |
| `show` | `TINYINT(1)` / `BOOL` | NO | `0` | Visible to users in subscriptions & node list |
| `enabled` | `TINYINT(1)` / `BOOL` | YES | `1` | Enabled for machine node assignment (`2026_04_18` made nullable, default `true`) |
| `sort` | `INT UNSIGNED` | YES | `NULL` | `INDEX (sort)`. Ascending sort order. |
| `created_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` (Unix seconds used for SS2022 `server_key`!) |
| `updated_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |

**Indexes & FKs:**
- `PRIMARY KEY (id)`
- `UNIQUE (type, code)`
- `INDEX (sort)`
- `FOREIGN KEY (machine_id) REFERENCES v2_server_machine(id) ON DELETE SET NULL`

**Computed / Cached Attributes (NOT DB columns, populated from Redis):**
`last_check_at`, `last_push_at`, `online`, `online_conn`, `is_online` (`1` if `time() - 300 <= last_check_at` else `0`), `available_status` (`0`=offline, `1`=online no push, `2`=online), `cache_key` (`"{type}-{id}-{updated_at}-{is_online}"`), `server_key`, `metrics`, `load_status`.

---

### 2.9 `v2_server_group` (`App\Models\ServerGroup`)
Permission groups linking plans/users to servers. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `name` | `VARCHAR(255)` | NO | — | Group display name |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

---

### 2.10 `v2_server_route` (`App\Models\ServerRoute`)
Node-side traffic routing/audit rules. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `remarks` | `VARCHAR(255)` | NO | — | Rule description |
| `match` | `TEXT` | NO | — | JSON array of match patterns (`cast: array`) |
| `action` | `VARCHAR(11)` | NO | — | Enum: `block`, `direct`, `dns`, `proxy` |
| `action_value` | `VARCHAR(255)` | YES | `NULL` | Optional target value (e.g., DNS server or proxy outbound) |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

---

### 2.11 `v2_server_machine` (`App\Models\ServerMachine`)
Physical/VPS host machines managing multiple proxy nodes via V2 Machine API. Timestamps: **SQL `TIMESTAMP`** (except `last_seen_at`: `INT UNSIGNED`).

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `name` | `VARCHAR(255)` | NO | — | Machine display name |
| `token` | `VARCHAR(64)` | NO | — | `UNIQUE(token)`. 32-char random auth token (`$hidden` in JSON). |
| `notes` | `TEXT` | YES | `NULL` | Admin notes |
| `is_active` | `TINYINT(1)` / `BOOL` | NO | `1` | Machine enabled toggle |
| `last_seen_at` | `INT UNSIGNED` | YES | `NULL` | Last heartbeat Unix timestamp |
| `load_status` | `JSON` | YES | `NULL` | Latest CPU/mem/swap/disk/net snapshot (see §3.7) |
| `created_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |
| `updated_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |

---

### 2.12 `v2_server_machine_load_history` (`App\Models\ServerMachineLoadHistory`)
Time-series load metrics (24h retention pruned probabilistically on ~5% of reports). Timestamps: **SQL `TIMESTAMP`** (`recorded_at`: `INT UNSIGNED`).

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `machine_id` | `BIGINT UNSIGNED` | NO | — | FK -> `v2_server_machine.id` (`ON DELETE CASCADE`) |
| `cpu` | `FLOAT` | NO | `0` | CPU usage % (0–100) |
| `mem_total` | `BIGINT UNSIGNED` | NO | `0` | Total memory bytes |
| `mem_used` | `BIGINT UNSIGNED` | NO | `0` | Used memory bytes |
| `disk_total` | `BIGINT UNSIGNED` | NO | `0` | Total disk bytes |
| `disk_used` | `BIGINT UNSIGNED` | NO | `0` | Used disk bytes |
| `net_in_speed` | `DOUBLE` | YES | `NULL` | Inbound network speed (bytes/sec) |
| `net_out_speed` | `DOUBLE` | YES | `NULL` | Outbound network speed (bytes/sec) |
| `recorded_at` | `INT UNSIGNED` | NO | — | Sample Unix timestamp |
| `created_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |
| `updated_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |

**Indexes:** `PRIMARY KEY (id)`, `INDEX (machine_id, recorded_at)`, `FK(machine_id)`.

---

### 2.13 `v2_stat` (`App\Models\Stat`)
Daily aggregated platform KPI statistics. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `record_at` | `INT` | NO | — | Day-start Unix timestamp. `UNIQUE(record_at)` on non-SQLite DBs. |
| `record_type` | `CHAR(1)` | NO | — | `'d'` (day) or `'m'` (month) |
| `order_count` | `INT` | NO | — | Total orders created |
| `order_total` | `INT` | NO | — | Total order value (cents) |
| `commission_count` | `INT` | NO | — | Commission payouts count |
| `commission_total` | `INT` | NO | — | Commission total (cents) |
| `paid_count` | `INT` | NO | — | Paid orders count |
| `paid_total` | `INT` | NO | — | Paid orders total (cents) |
| `register_count` | `INT` | NO | — | New registrations |
| `invite_count` | `INT` | NO | — | Invited registrations |
| `transfer_used_total` | `VARCHAR(32)` | NO | — | Total bytes transferred (stored as string to avoid overflow) |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

---

### 2.14 `v2_stat_user` (`App\Models\StatUser`)
Per-user daily traffic records grouped by server multiplier rate. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `user_id` | `INT` | NO | — | User ID |
| `server_rate` | `DECIMAL(10,2)` | NO | — | Traffic multiplier applied |
| `u` | `BIGINT` | NO | — | Uploaded bytes (rate-adjusted) |
| `d` | `BIGINT` | NO | — | Downloaded bytes (rate-adjusted) |
| `record_type` | `CHAR(2)` | NO | — | `'d'` (day) |
| `record_at` | `INT` | NO | — | Day-start Unix timestamp |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

**Indexes:**
- Non-SQLite: `INDEX (user_id, server_rate, record_at)`, `UNIQUE server_rate_user_id_record_at (server_rate, user_id, record_at)`
- All drivers: `INDEX (u)`, `INDEX (d)`, `INDEX idx_stat_user_record_user (record_at, user_id)`

---

### 2.15 `v2_stat_server` (`App\Models\StatServer`)
Per-node daily traffic records. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `server_id` | `INT` | NO | — | Server ID (`v2_server.id`) |
| `server_type` | `CHAR(11)` | NO | — | Protocol type string (e.g. `vless`, `shadowsocks`) |
| `u` | `BIGINT` | NO | — | Uploaded bytes |
| `d` | `BIGINT` | NO | — | Downloaded bytes |
| `record_type` | `CHAR(1)` | NO | — | `'d'` (day) or `'m'` (month) |
| `record_at` | `INT` | NO | — | Day-start Unix timestamp |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

**Indexes:** `UNIQUE server_id_server_type_record_at (server_id, server_type, record_at)`, `INDEX (server_id)`, `INDEX (record_at)`, `INDEX (u)`, `INDEX (d)`.

---

### 2.16 `v2_ticket` (`App\Models\Ticket`)
Support tickets (also used for commission withdrawal requests). Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `user_id` | `INT` | NO | — | Ticket creator user ID |
| `subject` | `VARCHAR(255)` | NO | — | Ticket title |
| `level` | `INT` | NO | — | Priority: `0`=Low, `1`=Medium, `2`=High |
| `status` | `INT` | NO | `0` | `0`: Open (`STATUS_OPENING`), `1`: Closed (`STATUS_CLOSED`) |
| `reply_status` | `INT` | NO | `0` | **Fixed in `2026_04_21_000001`:** `0`: Waiting for admin reply (`REPLY_STATUS_WAITING`), `1`: Admin replied (`REPLY_STATUS_REPLIED`). (Note: older Xboard < 2026-04 had inverted 0/1 semantics!) |
| `last_reply_user_id` | `INT` | YES | `NULL` | Added in `2026_04_21_000001`; user ID of last responder |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

**Indexes:** `PRIMARY KEY (id)`, `INDEX (status)`, `INDEX (created_at)`.

---

### 2.17 `v2_ticket_message` (`App\Models\TicketMessage`)
Ticket conversation messages. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `user_id` | `INT` | NO | — | Sender user ID |
| `ticket_id` | `INT` | NO | — | Ticket ID -> `v2_ticket.id` |
| `message` | `TEXT` | NO | — | Message body |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

**Model Appends:** `is_from_user` (`ticket.user_id === user_id`), `is_from_admin` (`ticket.user_id !== user_id`).

---

### 2.18 `v2_notice` (`App\Models\Notice`)
Site announcements. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `sort` | `INT` | YES | `NULL` | `INDEX (sort)`. Added in `2025_01_12`. |
| `title` | `VARCHAR(255)` | NO | — | Announcement title |
| `content` | `TEXT` | NO | — | Announcement body (Markdown) |
| `show` | `TINYINT(1)` / `BOOL` | NO | `0` | Visible toggle |
| `img_url` | `VARCHAR(255)` | YES | `NULL` | Optional banner image URL |
| `tags` | `VARCHAR(255)` | YES | `NULL` | JSON array of tag strings (`cast: array`) |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

---

### 2.19 `v2_knowledge` (`App\Models\Knowledge`)
Multi-language help center / knowledge base articles. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `language` | `CHAR(5)` | NO | — | Locale code, e.g. `zh-CN`, `en-US`, `zh-TW`, `ru-RU` |
| `category` | `VARCHAR(255)` | NO | — | Category display name |
| `title` | `VARCHAR(255)` | NO | — | Article title |
| `body` | `TEXT` | NO | — | Markdown content (supports access-control tags like `<!--access start-->...<!--access end-->` and dynamic placeholders `{{siteName}}`, `{{subscribeUrl}}`, `{{urlEncodeSubscribeUrl}}`, `{{safeBase64SubscribeUrl}}`, `{{subscribeToken}}`) |
| `sort` | `INT` | YES | `NULL` | Sort order |
| `show` | `TINYINT(1)` / `BOOL` | NO | `0` | Published toggle |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

---

### 2.20 `v2_mail_log` (`App\Models\MailLog`)
Outbound email audit trail. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `INT` (auto-inc) | NO | — | `PRIMARY KEY` |
| `email` | `VARCHAR(64)` | NO | — | Recipient address |
| `subject` | `VARCHAR(255)` | NO | — | Email subject |
| `template_name` | `VARCHAR(255)` | NO | — | Template identifier (`verify`, `notify`, `remindExpire`, `remindTraffic`, `mailLogin`, etc.) |
| `error` | `TEXT` | YES | `NULL` | Error stack/message if delivery failed |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

---

### 2.21 `v2_mail_templates` (`App\Models\MailTemplate`)
Customizable HTML email templates stored in DB (added `2026_04_20`). Timestamps: **SQL `TIMESTAMP`**.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `name` | `VARCHAR(64)` | NO | — | `UNIQUE(name)`. Valid keys: `verify`, `notify`, `remindExpire`, `remindTraffic`, `mailLogin`. |
| `subject` | `VARCHAR(255)` | NO | — | Subject template |
| `content` | `LONGTEXT` | NO | — | HTML content with `{{var}}` placeholders (required: `verify`->`{{code}}`, `notify`->`{{content}}`, `mailLogin`->`{{link}}`; optional: `{{name}}`, `{{url}}`) |
| `created_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |
| `updated_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |

---

### 2.22 `v2_subscribe_templates` (`App\Models\SubscribeTemplate`)
Per-client subscription config rule templates (migrated out of `v2_settings` in `2025_07_27`). Timestamps: **SQL `TIMESTAMP`**.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `name` | `VARCHAR(255)` | NO | — | `UNIQUE(name)`. Seeded keys: `singbox`, `clash`, `clashmeta`, `stash`, `surge`, `surfboard`. |
| `content` | `MEDIUMTEXT` | YES | `NULL` | YAML/JSON/INI rule template content |
| `created_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |
| `updated_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |

---

### 2.23 `v2_traffic_reset_logs` (`App\Models\TrafficResetLog`)
Audit log for all automatic & manual user traffic resets. Timestamps: **SQL `TIMESTAMP`**.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `user_id` | `BIGINT` | NO | — | User ID |
| `reset_type` | `VARCHAR(50)` | NO | — | `monthly`, `first_day_month`, `yearly`, `first_day_year`, `manual`, `purchase` |
| `reset_time` | `TIMESTAMP` | NO | — | Execution timestamp |
| `old_upload` | `BIGINT` | NO | `0` | Pre-reset `u` (bytes) |
| `old_download` | `BIGINT` | NO | `0` | Pre-reset `d` (bytes) |
| `old_total` | `BIGINT` | NO | `0` | Pre-reset `u + d` (bytes) |
| `new_upload` | `BIGINT` | NO | `0` | Post-reset `u` (bytes) |
| `new_download` | `BIGINT` | NO | `0` | Post-reset `d` (bytes) |
| `new_total` | `BIGINT` | NO | `0` | Post-reset `u + d` (bytes) |
| `trigger_source` | `VARCHAR(50)` | NO | — | `auto`, `manual`, `api`, `cron`, `user_access`, `order`, `gift_card` |
| `metadata` | `JSON` | YES | `NULL` | Extra context JSON |
| `created_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |
| `updated_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |

**Indexes:** `INDEX idx_user_id (user_id)`, `INDEX idx_reset_time (reset_time)`, `INDEX idx_user_reset_time (user_id, reset_time)`.

---

### 2.24 `v2_gift_card_template` (`App\Models\GiftCardTemplate`)
Gift card definitions & reward rules. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `name` | `VARCHAR(255)` | NO | — | Card display name |
| `description` | `TEXT` | YES | `NULL` | Card description |
| `type` | `TINYINT` | NO | — | Active model constants: `1`=General (`TYPE_GENERAL`), `2`=Plan (`TYPE_PLAN`), `3`=Mystery Box (`TYPE_MYSTERY`). (Migration comment listed 1–10 historically, controller validates against `getTypeMap()` = `[1, 2, 3]`.) |
| `status` | `TINYINT` | NO | `1` | `0`=Disabled, `1`=Enabled (`cast: bool`) |
| `conditions` | `JSON` | YES | `NULL` | Eligibility rules (see §3.8) |
| `rewards` | `JSON` | NO | — | Reward payload config (see §3.8) |
| `limits` | `JSON` | YES | `NULL` | Per-user usage limits & cooldowns (see §3.8) |
| `special_config` | `JSON` | YES | `NULL` | Festival bonus time window & multiplier (see §3.8) |
| `icon` | `VARCHAR(255)` | YES | `NULL` | Card icon |
| `background_image` | `VARCHAR(255)` | YES | `NULL` | Background image URL |
| `theme_color` | `VARCHAR(7)` | NO | `'#1890ff'` | Hex color `#RRGGBB` |
| `sort` | `INT` | NO | `0` | Sort order |
| `admin_id` | `INT` | NO | — | Creating admin user ID |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

**Indexes:** `INDEX idx_gift_template_type_status (type, status)`, `INDEX idx_gift_template_created_at (created_at)`.

---

### 2.25 `v2_gift_card_code` (`App\Models\GiftCardCode`)
Generated redemption codes linked to templates. Timestamps: Unix `INTEGER`.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `template_id` | `INT` | NO | — | FK (logical) -> `v2_gift_card_template.id` |
| `code` | `VARCHAR(32)` | NO | — | `UNIQUE(code)`. Format: `^[A-Z0-9]{8,32}$` (default: `prefix` + 12 uppercase hex chars) |
| `batch_id` | `VARCHAR(32)` | YES | `NULL` | Generation batch ID (`batch_...`) |
| `status` | `TINYINT` | NO | `0` | `0`=Unused, `1`=Used, `2`=Expired, `3`=Disabled |
| `user_id` | `INT` | YES | `NULL` | Last redeeming user ID |
| `used_at` | `INT` | YES | `NULL` | Last redemption Unix timestamp |
| `expires_at` | `INT` | YES | `NULL` | Code expiry Unix timestamp (`NULL` = never) |
| `actual_rewards` | `JSON` | YES | `NULL` | Rolled actual rewards (for Mystery Box) |
| `usage_count` | `INT` | NO | `0` | Times redeemed so far |
| `max_usage` | `INT` | NO | `1` | Max redemptions allowed |
| `metadata` | `JSON` | YES | `NULL` | Extra metadata |
| `created_at` | `INT` | NO | — | Unix timestamp |
| `updated_at` | `INT` | NO | — | Unix timestamp |

**Indexes:** `UNIQUE (code)`, `INDEX (template_id)`, `INDEX (status)`, `INDEX (user_id)`, `INDEX (batch_id)`, `INDEX (expires_at)`, `INDEX idx_gift_code_lookup (code, status, expires_at)`.

---

### 2.26 `v2_gift_card_usage` (`App\Models\GiftCardUsage`)
Immutable redemption history log. Timestamps: Unix `INTEGER` (`created_at` ONLY, `$timestamps = false`).

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `code_id` | `INT` | NO | — | `v2_gift_card_code.id` |
| `template_id` | `INT` | NO | — | `v2_gift_card_template.id` |
| `user_id` | `INT` | NO | — | Redeeming user ID |
| `invite_user_id` | `INT` | YES | `NULL` | Inviter user ID (if any) |
| `rewards_given` | `JSON` | NO | — | Actual rewards granted |
| `invite_rewards` | `JSON` | YES | `NULL` | Bonus rewards granted to inviter |
| `user_level_at_use` | `INT` | YES | `NULL` | `user.plan.sort` at redemption time |
| `plan_id_at_use` | `INT` | YES | `NULL` | `user.plan_id` at redemption time |
| `multiplier_applied` | `DECIMAL(3,2)` | NO | `1.00` | Festival bonus multiplier applied |
| `ip_address` | `VARCHAR(45)` | YES | `NULL` | IPv4/IPv6 (currently commented out in `createRecord`) |
| `user_agent` | `TEXT` | YES | `NULL` | HTTP User-Agent |
| `notes` | `TEXT` | YES | `NULL` | Optional notes |
| `created_at` | `INT` | NO | — | Unix timestamp |

**Indexes:** `code_id`, `template_id`, `user_id`, `invite_user_id`, `created_at`, `(user_id, created_at)`, `(template_id, created_at)`.

---

### 2.27 `v2_plugins` (`App\Models\Plugin`)
Installed feature & payment plugins. Timestamps: **SQL `TIMESTAMP`**.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `name` | `VARCHAR(255)` | NO | — | Plugin display name |
| `code` | `VARCHAR(255)` | NO | — | `UNIQUE(code)`. Built-in protected codes: `epay`, `alipay_f2f`, `btcpay`, `coinbase`, `coin_payments`, `mgate`, `telegram`. |
| `type` | `VARCHAR(20)` | NO | `'feature'` | `'feature'` or `'payment'` |
| `version` | `VARCHAR(50)` | NO | — | Semver string |
| `is_enabled` | `TINYINT(1)` / `BOOL` | NO | `0` | Active toggle |
| `config` | `JSON` | YES | `NULL` | Plugin configuration JSON (stored as raw JSON string on model; decoded by `PluginConfigService`) |
| `installed_at` | `TIMESTAMP` | YES | `NULL` | Installation timestamp |
| `created_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |
| `updated_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |

**Indexes:** `UNIQUE (code)`, `INDEX (type, is_enabled)`.

---

### 2.28 `v2_settings` (`App\Models\Setting`)
Global key-value system configuration store. Timestamps: **SQL `TIMESTAMP`**.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `group` | `VARCHAR(255)` | YES | `NULL` | Optional group tag (rarely populated; `createOrUpdate` only writes `name` & `value`) |
| `type` | `VARCHAR(255)` | YES | `NULL` | Optional type hint (rarely populated) |
| `name` | `VARCHAR(255)` | NO | — | `UNIQUE(name)` + `INDEX idx_setting_name (name)`. Always lowercased. |
| `value` | `MEDIUMTEXT` | YES | `NULL` | Scalar string or JSON-encoded array/object/boolean (upgraded from `VARCHAR` -> `TEXT` -> `MEDIUMTEXT` up to 16 MB) |
| `created_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |
| `updated_at` | `TIMESTAMP` | YES | `NULL` | SQL `TIMESTAMP` |

---

### 2.29 `v2_admin_audit_log` (`App\Models\AdminAuditLog`)
Admin mutation audit log (added `2026_03_11`). Timestamps: **`INT UNSIGNED` Unix epoch**.

| Column | SQL Type | Nullable | Default | Constraints / Notes |
| :--- | :--- | :---: | :--- | :--- |
| `id` | `BIGINT UNSIGNED` (auto-inc) | NO | — | `PRIMARY KEY` |
| `admin_id` | `BIGINT UNSIGNED` | NO | — | `INDEX (admin_id)` |
| `action` | `VARCHAR(64)` | NO | — | `INDEX (action)`, e.g. `user.update` |
| `method` | `VARCHAR(10)` | NO | — | HTTP method (`POST`, `PUT`, `DELETE`, etc.) |
| `uri` | `VARCHAR(512)` | NO | — | Request URI |
| `request_data` | `TEXT` | YES | `NULL` | Sanitized request body JSON |
| `ip` | `VARCHAR(128)` | YES | `NULL` | Client IP |
| `created_at` | `INT UNSIGNED` | NO | — | Unix timestamp |
| `updated_at` | `INT UNSIGNED` | NO | — | Unix timestamp |

---

### 2.30 Legacy & Framework Tables

#### `v2_log` (Legacy, still created in `2023_03_19`, superseded by `v2_admin_audit_log`)
- `id INT PK`, `title TEXT`, `level VARCHAR(11) NULL`, `host VARCHAR(255) NULL`, `uri VARCHAR(255)`, `method VARCHAR(11)`, `data TEXT NULL`, `ip VARCHAR(128) NULL`, `context TEXT NULL`, `created_at INT`, `updated_at INT`.

#### `personal_access_tokens` (Laravel Sanctum API tokens)
- `id BIGINT UNSIGNED PK`, `tokenable_type VARCHAR(255)`, `tokenable_id BIGINT UNSIGNED` (`INDEX (tokenable_type, tokenable_id)`), `name VARCHAR(255)`, `token VARCHAR(64) UNIQUE` (SHA-256 hex hash of the raw bearer token!), `abilities TEXT NULL`, `last_used_at TIMESTAMP NULL`, `expires_at TIMESTAMP NULL`, `created_at TIMESTAMP NULL`, `updated_at TIMESTAMP NULL`.
- **Important for Go seamless session migration:** Sanctum bearer tokens have format `{id}|{plainTextToken}`; DB stores `hash('sha256', $plainTextToken)` in `token`, with `tokenable_type = 'App\\Models\\User'`.

#### `failed_jobs` (Laravel Queue failures)
- `id BIGINT UNSIGNED PK`, `connection TEXT`, `queue TEXT`, `payload LONGTEXT`, `exception LONGTEXT`, `failed_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP`.

#### `migrations` (Laravel migration tracker)
- `id INT UNSIGNED PK`, `migration VARCHAR(255)`, `batch INT`.

---

## 3. Complete JSON Column Internal Structures

### 3.1 `v2_server.protocol_settings` (ALL 11 Protocol Types)
`App\Models\Server` enforces strict schema casting on both read (`getProtocolSettingsAttribute`) and write (`setProtocolSettingsAttribute`) via `Server::PROTOCOL_CONFIGURATIONS`. Unknown keys outside these definitions are stripped on save/read.

#### Shared Sub-Objects
```jsonc
// TLS_SETTINGS_CONFIGURATION (used as `tls_settings` in trojan, vmess, vless, socks, naive, http)
// TLS_CONFIGURATION (used as `tls` in hysteria, tuic, anytls)
{
  "server_name": "example.com",       // string|null (SNI)
  "allow_insecure": false,            // bool (default: false)
  "ech": {                            // object|null
    "enabled": false,                 // bool (default: false)
    "config": "-----BEGIN ECH CONFIGS-----\n...", // string|null (PEM or raw base64 ECHConfigList)
    "query_server_name": null,        // string|null
    "key": "-----BEGIN ECH KEYS-----\n...",       // string|null (server-side PEM key)
    "key_path": null,                 // string|null
    "config_path": null               // string|null
  }
}

// REALITY_CONFIGURATION (used in trojan, vless when tls == 2)
"reality_settings": {
  "server_name": "www.apple.com",     // string|null (SNI / dest host)
  "server_port": "443",               // string|null (dest port)
  "public_key": "...",                // string|null (x25519 base64url public key)
  "private_key": "...",               // string|null (x25519 base64url private key, server-only)
  "short_id": "0123456789abcdef",     // string|null (hex short ID)
  "allow_insecure": false             // bool (default: false)
}

// UTLS_CONFIGURATION (used in trojan, vmess, vless)
"utls": {
  "enabled": false,                   // bool (default: false)
  "fingerprint": "chrome"             // string (default: "chrome"; "random" picks from chrome/firefox/safari/ios/edge/qq)
}

// MULTIPLEX_CONFIGURATION (used in trojan, vmess, vless, mieru)
"multiplex": {
  "enabled": false,                   // bool (default: false)
  "protocol": "yamux",                // string (default: "yamux"; e.g. smux, yamux, h2mux)
  "max_connections": null,            // int|null
  "padding": false,                   // bool (default: false)
  "brutal": {
    "enabled": false,                 // bool (default: false)
    "up_mbps": null,                  // int|null
    "down_mbps": null                 // int|null
  }
}
```

#### Per-Protocol `protocol_settings` Schemas

1. **`trojan`**
   ```jsonc
   {
     "tls": 1,                        // int (default: 1; 1=TLS, 2=Reality)
     "network": "tcp",                // string|null (tcp, ws, grpc, etc.)
     "network_settings": {},          // array|null (transport-specific settings, e.g. path, headers.Host, serviceName)
     "server_name": null,             // string|null (legacy root SNI, normalized into tls_settings in 2026_04_22)
     "allow_insecure": false,         // bool (legacy root flag, normalized into tls_settings)
     "tls_settings": { /* TLS_SETTINGS_CONFIGURATION */ },
     "reality_settings": { /* REALITY_CONFIGURATION */ },
     "multiplex": { /* MULTIPLEX_CONFIGURATION */ },
     "utls": { /* UTLS_CONFIGURATION */ }
   }
   ```

2. **`vmess`**
   ```jsonc
   {
     "tls": 0,                        // int (default: 0; 0=none, 1=TLS)
     "network": "tcp",                // string|null (tcp, ws, grpc, h2, httpupgrade, splithttp, xhttp, kcp, quic)
     "rules": null,                   // array|null
     "network_settings": {},          // array|null
     "tls_settings": { /* TLS_SETTINGS_CONFIGURATION */ },
     "multiplex": { /* MULTIPLEX_CONFIGURATION */ },
     "utls": { /* UTLS_CONFIGURATION */ }
   }
   ```

3. **`vless`**
   ```jsonc
   {
     "tls": 0,                        // int (default: 0; 0=none, 1=TLS, 2=Reality)
     "tls_settings": { /* TLS_SETTINGS_CONFIGURATION */ },
     "flow": null,                    // string|null (e.g. "xtls-rprx-vision")
     "encryption": {                  // object|null (VLESS native encryption / PQ)
       "enabled": false,              // bool
       "encryption": null,            // string|null (client encryption parameter)
       "decryption": null             // string|null (server decryption parameter)
     },
     "network": "tcp",                // string|null (tcp, ws, grpc, h2, httpupgrade, xhttp, splithttp, kcp, quic)
     "network_settings": {},          // array|null
     "reality_settings": { /* REALITY_CONFIGURATION */ },
     "multiplex": { /* MULTIPLEX_CONFIGURATION */ },
     "utls": { /* UTLS_CONFIGURATION */ }
   }
   ```

4. **`shadowsocks`**
   ```jsonc
   {
     "cipher": "aes-256-gcm",         // string|null (e.g. aes-128-gcm, aes-256-gcm, chacha20-ietf-poly1305, 2022-blake3-aes-128-gcm, 2022-blake3-aes-256-gcm, 2022-blake3-chacha20-poly1305)
     "obfs": null,                    // string|null (e.g. "http" for simple-obfs)
     "obfs_settings": {               // array|null
       "path": "/",
       "host": "example.com"
     },
     "plugin": null,                  // string|null (SIP003 plugin name, e.g. obfs-local, v2ray-plugin)
     "plugin_opts": null              // string|null (SIP003 plugin option string)
   }
   ```

5. **`hysteria`** (supports Hysteria v1 & Hysteria2)
   ```jsonc
   {
     "version": 2,                    // int (default: 2; 1=Hysteria v1, 2=Hysteria2)
     "bandwidth": {
       "up": 100,                     // int|null (Mbps)
       "down": 100                    // int|null (Mbps)
     },
     "obfs": {
       "open": false,                 // bool (default: false)
       "type": "salamander",          // string (default: "salamander")
       "password": null               // string|null
     },
     "tls": { /* TLS_CONFIGURATION */ },
     "hop_interval": null             // int|null (seconds for port hopping)
   }
   ```

6. **`tuic`**
   ```jsonc
   {
     "version": 5,                    // int (default: 5)
     "congestion_control": "cubic",   // string (default: "cubic"; cubic, new_reno, bbr)
     "alpn": ["h3"],                  // array (default: ["h3"])
     "udp_relay_mode": "native",      // string (default: "native"; native, quic)
     "tls": { /* TLS_CONFIGURATION */ }
   }
   ```

7. **`anytls`**
   ```jsonc
   {
     "padding_scheme": [              // array of strings (default 9-line scheme)
       "stop=8",
       "0=30-30",
       "1=100-400",
       "2=400-500,c,500-1000,c,500-1000,c,500-1000,c,500-1000",
       "3=9-9,500-1000",
       "4=500-1000",
       "5=500-1000",
       "6=500-1000",
       "7=500-1000"
     ],
     "tls": { /* TLS_CONFIGURATION */ }
   }
   ```

8. **`socks`**, 9. **`naive`**, 10. **`http`**
   ```jsonc
   {
     "tls": 0,                        // int (default: 0; 0=off, 1=TLS)
     "tls_settings": { /* TLS_SETTINGS_CONFIGURATION */ }
   }
   ```

11. **`mieru`**
    ```jsonc
    {
      "transport": "TCP",             // string (default: "TCP"; "TCP" or "UDP")
      "traffic_pattern": "",          // string (default: "")
      "multiplex": { /* MULTIPLEX_CONFIGURATION */ }
    }
    ```

#### Other `v2_server` JSON Columns
- **`rate_time_ranges`**: `[{"start": "20:00", "end": "23:59", "rate": 2.0}, ...]` (`H:i` string comparison in app timezone `Asia/Shanghai`).
- **`cert_config`**: Free-form JSON object passed to node core (e.g., `{"cert_mode": "dns"|"http"|"file"|"self"|"none", "cert_domain": "...", "provider": "cloudflare", "email": "...", "dns_env": {...}, "cert_file": "...", "key_file": "..."}`). Note: `ServerService::buildNodeConfig()` normalizes `"mode"` -> `"cert_mode"` and omits `cert_config` completely if `cert_mode === "none"`.
- **`custom_outbounds`**: Array of core-native outbound JSON objects (Xray/Sing-box) forwarded verbatim in `/config`.
- **`custom_routes`**: Array of core-native route rule JSON objects forwarded verbatim in `/config`.

---

### 3.2 `v2_plan.prices` & Period Key Mapping
```jsonc
// Stored in v2_plan.prices (values are positive float in MAJOR currency unit, rounded to 2 decimals)
{
  "monthly": 19.99,         // 30 days,  value: 1,  legacy key: month_price
  "quarterly": 55.00,       // 90 days,  value: 3,  legacy key: quarter_price
  "half_yearly": 100.00,    // 180 days, value: 6,  legacy key: half_year_price
  "yearly": 180.00,         // 365 days, value: 12, legacy key: year_price
  "two_yearly": 320.00,     // 730 days, value: 24, legacy key: two_year_price
  "three_yearly": 450.00,   // 1095 days,value: 36, legacy key: three_year_price
  "onetime": 299.00,        // days: -1 (permanent/null expired_at), legacy key: onetime_price
  "reset_traffic": 10.00    // days: -1 (resets u/d to 0), legacy key: reset_price
}
```

### 3.3 `v2_order.surplus_order_ids`
Array of integer order IDs (e.g. `[101, 102]`) whose remaining value was folded into an upgrade order.

### 3.4 `v2_coupon.limit_plan_ids` & `limit_period`
- `limit_plan_ids`: Array of plan IDs (strings or ints, e.g. `["1", "2"]`).
- `limit_period`: Array of period strings (e.g. `["monthly", "yearly"]`; legacy `month_price` auto-normalized on read).

### 3.5 `v2_payment.config` & `v2_plugins.config`
- `v2_payment.config`: Key-value JSON map matching the chosen payment plugin's `form()` schema (e.g. `app_id`, `private_key`, `alipay_public_key` for AlipayF2f; `url`, `pid`, `key` for Epay; etc.).
- `v2_plugins.config`: Key-value JSON map defined by the plugin's `config.json` schema.

### 3.6 `v2_server_route.match`
Array of strings (domain rules / regex / CIDR / geosite / geoip, e.g. `["domain:example.com", "geosite:cn"]`).

### 3.7 `v2_server_machine.load_status`
```jsonc
{
  "cpu": 12.5,
  "mem": { "total": 4294967296, "used": 1073741824 },
  "swap": { "total": 1073741824, "used": 0 },
  "disk": { "total": 42949672960, "used": 10737418240 },
  "net": { "in_speed": 102400.5, "out_speed": 204800.0 }, // optional, present if reported
  "updated_at": 1745000000
}
```

### 3.8 Gift Card JSON Columns (`v2_gift_card_template` / `code` / `usage`)
- **`conditions`** (all optional):
  ```jsonc
  {
    "new_user_only": true,          // bool
    "new_user_max_days": 7,         // int (default 7)
    "paid_user_only": false,        // bool (requires >=1 Order::STATUS_COMPLETED)
    "allowed_plans": [1, 2],        // int[] (checked if user already has plan_id)
    "require_invite": false         // bool (requires user.invite_user_id != null)
  }
  ```
- **`rewards`**:
  ```jsonc
  {
    "balance": 1000,                // int cents added to user.balance
    "transfer_enable": 10737418240, // int BYTES added to user.transfer_enable (requires user.plan_id for TYPE_GENERAL)
    "device_limit": 2,              // int added to user.device_limit
    "expire_days": 30,              // int days extended (ignored if plan_id is set)
    "reset_package": true,          // bool triggers TrafficResetService::performReset(..., SOURCE_GIFT_CARD)
    "plan_id": 1,                   // int plan assigned (for TYPE_PLAN; requires !user.isActive())
    "plan_validity_days": 30,       // int days for assigned plan (0 = permanent)
    "invite_reward_rate": 0.2,      // float (0..1) share of balance & transfer_enable awarded to inviter
    "random_rewards": [             // array (used when type == TYPE_MYSTERY = 3)
      { "weight": 70, "balance": 500 },
      { "weight": 30, "balance": 2000, "expire_days": 7 }
    ]
  }
  ```
- **`limits`** (all optional):
  ```jsonc
  {
    "max_use_per_user": 1,          // int max redemptions of this template per user
    "cooldown_hours": 24            // int hours between redemptions by same user
  }
  ```
- **`special_config`** (all optional):
  ```jsonc
  {
    "start_time": 1735689600,       // int Unix timestamp
    "end_time": 1736294400,         // int Unix timestamp
    "festival_bonus": 1.5           // float multiplier (>1.0 scales all numeric reward fields via intval(val * bonus))
  }
  ```

---

## 4. Model Observers & Write-Time Side Effects

Registered in `App\Providers\EventServiceProvider::boot()`. Any Go service modifying these tables **must** preserve these invariants:

1. **`UserObserver` (`$afterCommit = true`)**:
   - **On `created`**: Recalculates `next_reset_at` via `TrafficResetService::calculateNextResetTime($user)` (without re-firing events) and dispatches `NodeUserSyncJob($user->id, 'created')`.
   - **On `updated`**:
     - If `plan_id` or `expired_at` changed -> recalculates & saves `next_reset_at`.
     - If any of `['group_id', 'uuid', 'speed_limit', 'device_limit', 'banned', 'expired_at', 'transfer_enable', 'u', 'd', 'plan_id']` changed -> dispatches `NodeUserSyncJob($user->id, 'updated', $oldGroupId)`.
   - **On `deleted`**: If `$user->group_id` was set -> dispatches `NodeUserSyncJob($user->id, 'deleted', $user->group_id)`.
2. **`PlanObserver`**:
   - **On `updated`**: If `reset_traffic_method` changed -> iterates all active non-banned users on that plan (`expired_at > now OR expired_at IS NULL`) in chunks of 500 and recalculates `v2_user.next_reset_at`.
3. **`ServerObserver` (`$afterCommit = true`)**:
   - **On `created`**: If `machine_id` set -> `NodeSyncService::notifyMachineNodesChanged($machineId)`.
   - **On `updated`**:
     - If `group_ids` changed -> `NodeSyncService::notifyFullSync($server->id)`.
     - Else if any of `['server_port', 'protocol_settings', 'type', 'route_ids', 'custom_outbounds', 'custom_routes', 'cert_config']` changed -> `NodeSyncService::notifyConfigUpdated($server->id)`.
     - If `machine_id` or `enabled` changed -> notifies both new and old `machine_id` via `notifyMachineNodesChanged`.
   - **On `deleted`**: Notifies old `machine_id` via `notifyMachineNodesChanged`.
4. **`ServerRouteObserver`**:
   - **On `updated` / `deleted`**: Finds all `Server` rows with `show = 1` whose `route_ids` contain `$route->id` and calls `NodeSyncService::notifyConfigUpdated($server->id)`.

---

## 5. Redis Key Inventory (`App\Utils\CacheKey` & Services)

Redis connection split (`config/database.php`):
- `default` (`REDIS_DB=0`): Queues (Horizon/Redis), PubSub/Node WebSocket sync, DeviceStateService.
- `cache` (`REDIS_CACHE_DB=1`): Application cache (`Cache::store('redis')`, prefix `CACHE_PREFIX` default `laravel_cache`).

| Key / Pattern | Store / TTL | Purpose |
| :--- | :--- | :--- |
| `admin_settings` | Redis cache (forever; flushed on save) | Full lowercased `v2_settings` map |
| `subscribe_template:{name}` | Redis cache (3600s) | Cached `v2_subscribe_templates.content` |
| `EMAIL_VERIFY_CODE_{email}` | Cache (300s) | 6-digit email verification code |
| `LAST_SEND_EMAIL_VERIFY_TIMESTAMP_{email}` | Cache (60s) | Email OTP send cooldown |
| `TEMP_TOKEN_{code}` | Cache | Temporary one-time auth/mail-login token |
| `LAST_SEND_LOGIN_WITH_MAIL_LINK_TIMESTAMP_{email}` | Cache (60s) | Mail login link cooldown |
| `LAST_SEND_EMAIL_REMIND_TRAFFIC_{userId}` | Cache | Prevents duplicate traffic reminder emails |
| `SCHEDULE_LAST_CHECK_AT` | Cache | Cron scheduler heartbeat timestamp |
| `REGISTER_IP_RATE_LIMIT_{ip}` | Cache (`register_limit_expire` min) | IP registration counter |
| `PASSWORD_ERROR_LIMIT_{email}` | Cache (`password_limit_expire` min) | Failed login attempt counter |
| `FORGET_REQUEST_LIMIT_{email}` | Cache | Forgot-password attempt counter |
| `USER_SESSIONS_{userId}` | Cache | Active user session metadata |
| `SERVER_{TYPE}_ONLINE_USER_{nodeId}` | Cache (3600s) | Active user count from last `/push` |
| `MULTI_SERVER_{TYPE}_ONLINE_USER_{nodeId}` | Cache | Multi-server online user count |
| `SERVER_{TYPE}_LAST_CHECK_AT_{nodeId}` | Cache (3600s) | Last `/user` or `/config` heartbeat timestamp |
| `SERVER_{TYPE}_LAST_PUSH_AT_{nodeId}` | Cache (3600s) | Last `/push` traffic timestamp |
| `SERVER_{TYPE}_LOAD_STATUS_{nodeId}` | Cache (`max(300, push_interval*3)`) | Node CPU/mem/swap/disk JSON |
| `SERVER_{TYPE}_LAST_LOAD_AT_{nodeId}` | Cache (`max(300, push_interval*3)`) | Last node load report timestamp |
| `SERVER_{TYPE}_METRICS_{nodeId}` | Cache (`max(300, push_interval*3)`) | Detailed runtime metrics (`uptime`, `goroutines`, `active_connections`, `inbound_speed`, `outbound_speed`, etc.) |
| `USER_ONLINE_CONN_{type}_{nodeId}_{userId}` | Cache (`max(300, push_interval*3)`) | Per-user connection count on a node |
| `user_devices:{userId}` | Redis Hash (`300s`) | `DeviceStateService`: fields `"{nodeId}:{normalizedIp}"` -> Unix timestamp; global cross-node IP deduplication |
| `device:push_pending_nodes` | Redis Set (drained every 10s by WS worker) | Node IDs awaiting `sync.devices` push |
| `traffic:pending_check` | Redis Set (drained every 1m by `check:traffic-exceeded`) | User IDs recently updated by `TrafficFetchJob` to check `u + d >= transfer_enable` |
| `ws_server:heartbeat` | Cache (`30s`, refreshed every 10s by WS worker) | Checked by `/api/v2/server/handshake` before advertising WebSocket URL |
| `node_ws_alive:{nodeId}` | Cache (`86400s`, refreshed on WS connect & `pong`) | Gates `NodeSyncService` Redis pub/sub pushes |
| `{redis_prefix}node:push` | Redis Pub/Sub Channel | HTTP/Queue -> Workerman WS push bridge (`{node_id|machine_id, event, data}`) |
| `mail_template:{name}` | Cache (`3600s`, `'none'` sentinel) | Cached DB override from `v2_mail_templates` |
| `plugin_config_{code}` | Cache (`3600s`) | `HasPluginConfig` cached plugin config (note: NOT invalidated by `PluginConfigService::updateConfig`) |
| `ticket_sendEmailNotify_{userId}` | Cache (`1800s`) | Throttles admin ticket-reply notification emails to 1 per 30 min per user |
| `user_traffic_{id}`, `user_reset_status_{id}`, `user_subscription_{token}` | Cache (flushed by `TrafficResetService::performReset`) | Traffic/subscription invalidation keys |
| `CURRENT_VERSION_DATE`, `CURRENT_VERSION`, `UPDATE_INFO`, `LAST_UPDATE_CHECK`, `UPDATE_LOCK` | Cache (`forever` / `24h` / `30d` / `30m lock`) | `UpdateService` version cache & update mutex |
| `scheduler-lock` | Cache lock (30s) | Octane scheduler distributed lock |

---

## 6. Complete `v2_settings` System Configuration Catalog (All Keys)

Settings are resolved via `admin_setting($key, $default)` which checks `v2_settings` (cached in Redis `admin_settings`), falling back to legacy `config('v2board.' . $key)` and then `$default`.

### 6.1 Site (`site`)
| Key | Type | Default | Validation (`ConfigSave`) | Description |
| :--- | :--- | :--- | :--- | :--- |
| `app_name` | string | `'XBoard'` | `''` | Site brand name |
| `app_description` | string | `'XBoard is best!'` | `''` | Site meta/subtitle description |
| `app_url` | string\|null | `null` | `nullable\|url` | Canonical panel URL (used for links, webhooks, safe_mode host check) |
| `subscribe_url` | string\|null | `null` | `nullable` | Comma-separated subscription base URLs; supports `[min-max]` random int & `[uuid]` patterns |
| `logo` | string\|null | `null` | `nullable\|url` | Site logo URL |
| `tos_url` | string\|null | `null` | `nullable\|url` | Terms of Service URL |
| `force_https` | int/bool | `0` | `''` | Force HTTPS scheme in generated URLs |
| `stop_register` | int/bool | `0` | `''` | Disable new user registrations |
| `try_out_enable` | bool | `false` | `''` | Legacy/optional toggle (present in `ConfigSave`) |
| `try_out_plan_id` | int | `0` | `integer` | Auto-assigned trial plan ID on register (`0` = disabled) |
| `try_out_hour` | int/num | `1` | `numeric` | Trial duration in hours |
| `currency` | string | `'CNY'` | `''` | ISO currency code |
| `currency_symbol` | string | `'¥'` | `''` | Currency display symbol |
| `ticket_must_wait_reply` | bool | `false` | `''` | Prevent user from sending consecutive ticket messages until admin replies |

### 6.2 Subscription & Order (`subscribe`)
| Key | Type | Default | Validation | Description |
| :--- | :--- | :--- | :--- | :--- |
| `plan_change_enable` | bool | `true` | `''` | Allow users to switch/upgrade plans |
| `reset_traffic_method` | int | `0` | `in:0,1,2,3,4` | Global default reset method (`0`: 1st of month, `1`: monthly anniversary, `2`: never, `3`: Jan 1st, `4`: yearly anniversary) |
| `surplus_enable` | bool | `true` | `''` | Enable prorated surplus value deduction on plan upgrade |
| `new_order_event_id` | int | `0` | `''` | Event hook ID on new order (`0`=none, `1`=reset traffic) |
| `renew_order_event_id` | int | `0` | `''` | Event hook ID on renewal (`0`=none, `1`=reset traffic) |
| `change_order_event_id` | int | `0` | `''` | Event hook ID on plan change (`0`=none, `1`=reset traffic) |
| `show_info_to_server_enable` | bool | `false` | `''` | Inject fake info nodes (remaining traffic / expiry date) in subscription output |
| `show_protocol_to_server_enable` | bool | `false` | `''` | Append protocol tag to node names in subscriptions |
| `default_remind_expire` | bool | `true` | `boolean` | Default `remind_expire` for newly registered users |
| `default_remind_traffic` | bool | `true` | `boolean` | Default `remind_traffic` for newly registered users |
| `subscribe_path` | string | `'s'` | `''` | Custom URL prefix for `/{subscribe_path}/{token}` |

### 6.3 Invite & Commission (`invite`)
| Key | Type | Default | Validation | Description |
| :--- | :--- | :--- | :--- | :--- |
| `invite_force` | bool | `false` | `''` | Require invite code during registration |
| `invite_commission` | int | `10` | `integer\|nullable` | Default referral commission % |
| `invite_gen_limit` | int | `5` | `integer\|nullable` | Max unused invite codes a user can hold |
| `invite_never_expire` | bool | `false` | `''` | Reuse invite codes infinitely (never mark `status=1`) |
| `commission_first_time_enable` | bool | `true` | `''` | Only award commission on invitee's first paid order (unless overridden by `user.commission_type`) |
| `commission_auto_check_enable` | bool | `true` | `''` | Automatically confirm commissions via `CheckCommission` cron |
| `commission_withdraw_limit` | num | `100` | `nullable\|numeric` | Minimum withdrawal threshold (in **major currency units**, e.g. `100` = 100.00 CNY) |
| `commission_withdraw_method` | array | `['支付宝','USDT','Paypal']` | `nullable\|array` | Allowed withdrawal method labels |
| `withdraw_close_enable` | bool | `false` | `''` | Disable commission cash withdrawal (transfer to balance only) |
| `commission_distribution_enable` | bool | `false` | `''` | Enable 3-tier multi-level commission splitting |
| `commission_distribution_l1` | num\|null | `null` | `nullable\|numeric` | Level-1 inviter split % |
| `commission_distribution_l2` | num\|null | `null` | `nullable\|numeric` | Level-2 inviter split % |
| `commission_distribution_l3` | num\|null | `null` | `nullable\|numeric` | Level-3 inviter split % |

### 6.4 Node Server (`server`)
| Key | Type | Default | Validation | Description |
| :--- | :--- | :--- | :--- | :--- |
| `server_token` | string\|null | `null` | `nullable\|min:16` | Shared secret authenticating UniProxy/V1/V2 nodes & WebSocket worker |
| `server_pull_interval` | int | `60` | `integer` | Node user/config pull interval (seconds) |
| `server_push_interval` | int | `60` | `integer` | Node traffic push interval (seconds) |
| `device_limit_mode` | int | `0` | `integer` | `0`: strict per-IP count across nodes; `1`: relaxed/aggregate mode (see `DeviceStateService`) |
| `server_ws_enable` | bool | `true` | `boolean` | Enable Workerman Node WebSocket push sync |
| `server_ws_url` | string | `''` | `nullable\|url` | Advertised WebSocket URL for nodes |

### 6.5 Security & Anti-Abuse (`safe`)
| Key | Type | Default | Validation | Description |
| :--- | :--- | :--- | :--- | :--- |
| `email_verify` | bool | `false` | `bool` | Require email OTP for registration & password reset |
| `safe_mode_enable` | bool | `false` | `boolean` | Reject web access if HTTP `Host` does not match `app_url` host |
| `secure_path` | string | `crc32b(APP_KEY)` | `min:8\|regex:/^[\w-]*$/` | Admin panel SPA & `/api/v2/{secure_path}` route prefix |
| `frontend_admin_path` | string\|null | `null` | *(legacy fallback)* | Legacy V2Board fallback key read when `secure_path` is unset |
| `email_whitelist_enable` | bool | `false` | `boolean` | Restrict registration to whitelisted email domains |
| `email_whitelist_suffix` | array | `Dict::EMAIL_WHITELIST_SUFFIX_DEFAULT` (9 domains: gmail, qq, 163, yahoo, sina, 126, outlook, yeah.net, foxmail) | `nullable\|array` | Allowed email domain suffixes |
| `email_gmail_limit_enable` | bool | `false` | `boolean` | Block Gmail `+` alias / dot-trick abuse |
| `captcha_enable` | bool | `false` | `boolean` | Enable human verification on auth endpoints |
| `recaptcha_enable` | bool | `false` | `boolean` | Backward-compatibility alias for `captcha_enable` |
| `captcha_type` | string | `'recaptcha'` | `in:recaptcha,turnstile,recaptcha-v3` | Captcha provider |
| `recaptcha_key` | string | `''` | `''` | reCAPTCHA v2 secret key |
| `recaptcha_site_key` | string | `''` | `''` | reCAPTCHA v2 site key |
| `recaptcha_v3_secret_key` | string | `''` | `''` | reCAPTCHA v3 secret key |
| `recaptcha_v3_site_key` | string | `''` | `''` | reCAPTCHA v3 site key |
| `recaptcha_v3_score_threshold` | float | `0.5` | `numeric\|min:0\|max:1` | Minimum passing reCAPTCHA v3 score |
| `turnstile_secret_key` | string | `''` | `''` | Cloudflare Turnstile secret key |
| `turnstile_site_key` | string | `''` | `''` | Cloudflare Turnstile site key |
| `register_limit_by_ip_enable` | bool | `false` | `boolean` | Enable per-IP registration rate limiting |
| `register_limit_count` | int | `3` | `integer` | Max registrations per IP within window |
| `register_limit_expire` | int | `60` | `integer` | IP registration rate limit window (minutes) |
| `password_limit_enable` | bool | `true` | `boolean` | Lock account after repeated failed logins |
| `password_limit_count` | int | `5` | `integer` | Max failed password attempts |
| `password_limit_expire` | int | `60` | `integer` | Failed password lockout duration (minutes) |
| `login_with_mail_link_enable` | bool | `false` | *(hidden/legacy)* | Enables passwordless magic-link email login (`MailLinkService`) |

### 6.6 Email (`email`)
| Key | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `email_host` | string\|null | `null` | SMTP server host |
| `email_port` | string/int\|null | `null` | SMTP server port |
| `email_username` | string\|null | `null` | SMTP auth username |
| `email_password` | string\|null | `null` | SMTP auth password |
| `email_encryption` | string\|null | `null` | `tls` / `ssl` / `null` |
| `email_from_address` | string\|null | `null` | Sender `From:` email |
| `remind_mail_enable` | bool | `false` | Enable automated expiry & traffic reminder emails (`SendRemindMail` cron) |

### 6.7 Telegram (`telegram`)
| Key | Type | Default | Validation | Description |
| :--- | :--- | :--- | :--- | :--- |
| `telegram_bot_enable` | bool | `false` | `''` | Enable Telegram bot integration |
| `telegram_bot_token` | string\|null | `null` | `''` | Telegram Bot API token (`md5(token)` is used as webhook `access_token`) |
| `telegram_webhook_url` | string\|null | `null` | `nullable\|url` | Custom webhook base/full URL override (defaults to `app_url`) |
| `telegram_discuss_link` | string\|null | `null` | `nullable\|url` | Public Telegram group/channel link shown to users |
| `telegram_discuss_id` | string\|null | `null` | `''` | *(in `ConfigSave`)* Telegram group chat ID |
| `telegram_channel_id` | string\|null | `null` | `''` | *(in `ConfigSave`)* Telegram channel ID |

### 6.8 Frontend & Theme (`frontend` & `ThemeService`)
| Key | Type | Default | Validation | Description |
| :--- | :--- | :--- | :--- | :--- |
| `frontend_theme` | string | `'Xboard'` | `''` | Active user frontend theme directory name |
| `frontend_theme_sidebar` | string | `'light'` | `nullable\|in:dark,light` | Admin theme sidebar style |
| `frontend_theme_header` | string | `'dark'` | `nullable\|in:dark,light` | Admin theme header style |
| `frontend_theme_color` | string | `'default'` | `nullable\|in:default,darkblue,black,green` | Admin theme primary color preset |
| `frontend_background_url` | string\|null | `null` | `nullable\|url` | Custom login/admin background image URL |
| `current_theme` | string\|null | `null` | *(managed by `ThemeService`)* | Currently active theme identifier |
| `theme_{themeName}` | object | `{}` | *(managed by `ThemeService`)* | Per-theme custom configuration JSON |

### 6.9 Desktop/Mobile Client App Updates (`app`) & Legacy Keys
| Key | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `windows_version` / `windows_download_url` | string | `''` | Windows client version & download URL |
| `macos_version` / `macos_download_url` | string | `''` | macOS client version & download URL |
| `android_version` / `android_download_url` | string | `''` | Android client version & download URL |
| `stripe_pk_live` | string\|null | `null` | Legacy key still returned in `V1\User\CommController::config()` as `stripe_pk` |
| `subscribe_template_{singbox\|clash\|clashmeta\|stash\|surge\|surfboard}` | string | — | **Virtual keys** in `ConfigController::save/fetch` — transparently read/written to `v2_subscribe_templates` table instead of `v2_settings`! |

### 6.10 V2 Client App Extended Config Keys (`V2\Client\AppController::getConfig()`)
These 52 `app_*` keys are read directly via `admin_setting()` with built-in defaults (not exposed in standard `ConfigController::fetch`, configurable via DB or custom admin extensions):
- **Info**: `app_version` (`'1.0.0'`)
- **Features**: `app_enable_register` (`true`), `app_enable_invite_system` (`true`), `app_enable_ticket_system` (`true`), `app_enable_commission_system` (`true`), `app_enable_traffic_log` (`true`), `app_enable_knowledge_base` (`true`), `app_enable_announcements` (`true`), `app_enable_auto_renewal` (`false`), `app_enable_coupon_system` (`true`), `app_enable_speed_test` (`true`), `app_enable_server_ping` (`true`)
- **UI Theme & Screens**: `app_primary_color` (`'#00C851'`), `app_secondary_color` (`'#007E33'`), `app_accent_color` (`'#FF6B35'`), `app_background_color` (`'#F5F5F5'`), `app_text_color` (`'#333333'`), `app_show_speed_test` (`true`), `app_show_traffic_chart` (`true`), `app_show_server_ping` (`true`), `app_default_server_sort` (`'ping'`), `app_show_connection_status` (`true`), `app_show_country_flags` (`true`), `app_show_ping_values` (`true`), `app_show_traffic_usage` (`true`), `app_group_by_country` (`false`), `app_show_server_status` (`true`)
- **Business & Server Rules**: `app_min_password_length` (`8`), `app_max_login_attempts` (`5`), `app_session_timeout_minutes` (`30`), `app_auto_disconnect_after_minutes` (`60`), `app_max_concurrent_connections` (`3`), `app_traffic_warning_threshold` (`0.8`), `app_subscription_reminder_days` (`[7,3,1]`), `app_connection_timeout_seconds` (`10`), `app_health_check_interval_seconds` (`30`), `app_default_kernel` (`'clash'`), `app_auto_select_fastest` (`true`), `app_fallback_servers` (`['server1','server2']`), `app_enable_auto_switch` (`true`), `app_switch_threshold_ms` (`1000`), `app_privacy_policy_url` (`'https://example.com/privacy'`)
- **Payment & Notification & Cache**: `app_withdraw_methods` (`['alipay','wechat','bank']`), `app_min_withdraw_amount` (`100`), `app_withdraw_fee_rate` (`0.01`), `app_enable_push_notifications` (`true`), `app_enable_email_notifications` (`true`), `app_enable_sms_notifications` (`false`), `app_notification_traffic_warning` (`true`), `app_notification_subscription_expiry` (`true`), `app_notification_server_maintenance` (`true`), `app_notification_promotional_offers` (`false`), `app_config_cache_duration` (`3600`), `app_server_list_cache_duration` (`1800`), `app_user_info_cache_duration` (`900`).

---

## 7. Migration Evolution Checklist (For Migrating Older Xboard / V2Board DBs)

When Yabox attaches to or imports from an existing Xboard/V2Board database, `yabox migrate` must inspect the schema version and handle these exact historical transitions:
1. **Legacy V2Board 1.7.x -> Unified `v2_server` (`2025_01_05`)**: Old separate `v2_server_{trojan,vmess,vless,shadowsocks,hysteria}` tables migrated into `v2_server` with `code = (string) old_id` and remapped `parent_id`.
2. **Plan price migration (`2025_01_04`)**: Old cent columns (`month_price`, `quarter_price`, `half_year_price`, `year_price`, `two_year_price`, `three_year_price`, `onetime_price`, `reset_price`) merged into `v2_plan.prices` JSON in **major units (`/ 100`)** + added `sell` boolean.
3. **Order period normalization (`2025_01_13`)**: `v2_order.period` values converted from `*_price` to `monthly`/`quarterly`/`half_yearly`/`yearly`/`two_yearly`/`three_yearly`/`onetime`/`reset_traffic`.
4. **Order column rename (`2026_05_30`)**: `v2_order.refund_amount` renamed to `surplus_credit`.
5. **Ticket `reply_status` inversion (`2026_04_21`)**: Added `last_reply_user_id` and swapped `0 <-> 1` so `0 = waiting`, `1 = replied`.
6. **VLESS Reality uTLS backfill (`2026_04_19`)**: Ensures `protocol_settings.utls = {"enabled": true, "fingerprint": "chrome"}` on `vless` nodes with `tls == 2`.
7. **Trojan TLS normalization (`2026_04_22`)**: Copies root `server_name`/`allow_insecure` into `protocol_settings.tls_settings`.
8. **Email identity normalization (`2026_11_02`)**: Converts `v2_user.email` to binary collation (`utf8mb4_bin` / `COLLATE "C"`) and normalizes all stored emails via NFC + lowercase local + IDNA ASCII domain (fails fast if collisions exist).
9. **Subscribe template migration (`2025_07_27`)**: Moves `v2_settings` rows `subscribe_template_*` into `v2_subscribe_templates` table.
10. **Machine support (`2026_04_11` & `2026_04_18`)**: Adds `v2_server_machine`, `v2_server_machine_load_history` (with `net_in_speed`, `net_out_speed`), `v2_server.machine_id`, and nullable `v2_server.enabled`.
