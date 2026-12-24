# Yabox Master API Specification

> **Status:** Authoritative Engineering Specification (Phase 1B)
> **Purpose:** Complete 1-to-1 replacement mapping of EVERY Xboard API endpoint to Yabox's brand-new, zero-fingerprint configurable API surface, with unified response envelopes, consistent monetary units, strict auth-before-validation, and zero legacy signature leaks.
> **Companion Specs:** [ARCHITECTURE.md](ARCHITECTURE.md) · [MIGRATION_SPEC.md](MIGRATION_SPEC.md) · [audit-backend.md](audit-backend.md) · [audit-fingerprints.md](audit-fingerprints.md)

---

## 1. Global API Conventions & Anti-Fingerprint Rules

### 1.1 Configurable Route Prefixes (`config.yaml`)
Every external route family sits under an operator-customizable prefix. Operators are encouraged to randomize prefixes per deployment:

| Symbol | Config Key | Default | Role |
|---|---|---|---|
| `{api}` | `routes.api_prefix` | `/gw` | All JSON API endpoints (Public, Auth, Portal, Console) |
| `{console}` | `routes.console_prefix` | `/ops` | Operator Console SPA entry AND Console API segment (`{api}{console}/*`, e.g. `/gw/ops/*`) |
| `{sub}` | `routes.sub_prefix` | `/feed` | Client subscription fetch & app config/version endpoints |
| `{node}` | `routes.node_prefix` | `/edge` | Proxy node HTTP sync & WebSocket stream (`{node}/stream`) |
| `{hook}` | `routes.hook_prefix` | `/cb` | Payment gateway notify callbacks & Telegram Bot webhook |
| `{asset}` | `routes.asset_prefix` | `/static` | Immutable hashed frontend JS/CSS bundles |

> **Zero Legacy Exposure Rule:** By default, ALL Xboard/V2Board paths (`/api/v1/*`, `/api/v2/*`, `/s/*`, `/ws`, `/theme/*`, `/assets/admin/*`, `/horizon*`) return the exact neutral `404` / decoy response (`stealth.NeutralNotFound`). Optional transition bridges are documented in [MIGRATION_SPEC.md](MIGRATION_SPEC.md) and are **disabled by default**.

### 1.2 Authentication Transport & Session Model
- **Supported Transports (Dual, Configurable):**
  1. **Custom Header (Primary for SPA):** `{auth.header_name}` (default `X-Session-Token: <token>`), also accepting standard `Authorization: Bearer <token>`.
  2. **HttpOnly Cookie (Optional/Auto-set on signin):** `{auth.cookie_name}` (default `sid`, `Path=/; HttpOnly; SameSite=Lax`, plus `Secure` when TLS/HTTPS).
- **Token Format:** Opaque 48-byte hex session token (stored as SHA-256 hash in `personal_access_tokens` with `expires_at` and session metadata) OR signed HS256 JWT—defaulting to DB-backed opaque tokens in `personal_access_tokens` so Active Sessions listing, single-session revocation, ban revocation, and drop-in Xboard Sanctum token compatibility work seamlessly with zero extra tables!
- **Zero Auth Oracles:**
  - Unauthenticated requests to `{api}/me/*` return HTTP `401` `{"ok":false,"code":"AUTH_REQUIRED","message":"Authentication required"}`.
  - Unauthenticated or non-admin requests to `{api}{console}/*` return **neutral `404`** when `stealth.hide_console_as_404: true` (default), preventing `console_prefix` brute-forcing!
  - Unauthenticated requests to `{node}/*`, `{node}/stream`, or `{sub}/:token` with an invalid token return **neutral `404`** (never `422 validation.required` or `403 "token is error"`).

### 1.3 Unified Neutral Response Envelopes
Replaces Xboard's 9 inconsistent envelopes (`status/message/data/error`, raw `{data}`, `{data, total}`, `{code:0}`, `{type, data}`, Laravel 422, etc.) with **one** clean format:

```jsonc
// Success (HTTP 200 / 201)
{
  "ok": true,
  "data": { ... },
  "meta": { "page": 1, "per_page": 20, "total": 142, "total_pages": 8 } // omitted on non-paginated responses
}

// Error (HTTP 400 / 401 / 403 / 404 / 409 / 422 / 429 / 500)
{
  "ok": false,
  "code": "INVALID_INPUT",
  "message": "Invalid email or password",
  "fields": { "email": "invalid format" } // optional, only on 422 field validation
}
```

Standard `code` values: `OK`, `INVALID_INPUT`, `AUTH_REQUIRED`, `AUTH_FAILED`, `ACCOUNT_DISABLED`, `FORBIDDEN`, `NOT_FOUND`, `CONFLICT`, `RATE_LIMITED`, `CAPTCHA_FAILED`, `OTP_INVALID`, `INSUFFICIENT_BALANCE`, `COUPON_INVALID`, `CARD_INVALID`, `ORDER_STATE_INVALID`, `UPSTREAM_ERROR`, `INTERNAL_ERROR`.

### 1.4 Consistent Units & Filter/Sort Contract
- **All Monetary Fields (Everywhere in Yabox APIs):** Integer minor units (**cents**, e.g. `1999` = `19.99` CNY). Covers `plan.prices.*`, `order.*_amount`, `user.balance`, `user.commission_balance`, `coupon.value` (when `type=1`), `gateway.handling_fee_fixed`, `gift_card.rewards.balance`, `config.invite.withdraw_limit_cents`. *(DB adapter transparently converts `v2_plan.prices` float yuan <-> cents.)*
- **Traffic Fields:** `plan.transfer_gb` (integer GiB); `user.{u,d,transfer_enable}`, `node.{u,d,transfer_enable}`, `stat.*` (int64 **bytes**).
- **Timestamps:** Unix epoch seconds (`int64`) across all JSON payloads.
- **Canonical Period Keys Everywhere:** `monthly`, `quarterly`, `half_yearly`, `yearly`, `two_yearly`, `three_yearly`, `onetime`, `reset_traffic` (eliminating Xboard's legacy `*_price` conversion mismatch).
- **Standard Pagination & Allowlisted Filtering (Console Lists):**
  - Query params: `page` (default `1`), `per_page` (default `20`, max `100`), `q` (quick search), `sort` (`field:asc` or `field:desc`, validated against per-endpoint allowlist), `filter` (JSON array `[{"field":"...","op":"eq|neq|gt|gte|lt|lte|contains|in|null|notnull","value":...,"logic":"and|or"}]`, strictly allowlisted per table).

---

## 2. Public & Authentication Endpoints

### 2.1 Public / Open (`{api}/pub/*`) — Unauthenticated

| Legacy Xboard Endpoint | Yabox Endpoint | Request | Response `data` Schema & Notes |
|---|---|---|---|
| `GET /api/v1/guest/comm/config` | `GET {api}/pub/bootstrap` | — | Neutral branding & auth rules (zero Xboard field names!): `{brand: {name, tagline, logo_url, tos_url, currency, currency_symbol}, auth: {registration_open, email_otp_required, invite_required, email_domains: string[]\|null, captcha: {enabled, provider, site_key, v3_threshold}, magic_link_enabled, tg_login_enabled, tg_bot_username}, theme: {mode, primary_color, background_url}, locales: string[]}` |
| `GET /api/v1/guest/plan/fetch` | `GET {api}/pub/catalog` | — | Publicly visible sellable plans with capacity (`PlanDTO[]` with `prices` in cents) |
| `POST /api/v1/passport/comm/pv` | `POST {api}/pub/visit` | `{ref_code?: string}` | `{recorded: true}` (increments `v2_invite_code.pv` silently) |

### 2.2 Authentication & Sessions (`{api}/session/*`) — Replaces `/api/v{1,2}/passport/*`

| Legacy Xboard Endpoint | Yabox Endpoint | Request Body / Query | Response `data` Schema & Behavior |
|---|---|---|---|
| `POST /api/v{1,2}/passport/auth/login` | `POST {api}/session/signin` | `{email, password, remember?: bool, captcha_token?: string}` | `{access_token, expires_at, role: "user"\|"staff"\|"admin", sub_token}` + sets `HttpOnly` cookie (`sid`). Constant-time legacy hash check + auto-rehash to bcrypt; respects `password_limit_*` (429). |
| `POST /api/v{1,2}/passport/auth/register` | `POST {api}/session/signup` | `{email, password, invite_code?, otp_code?, captcha_token?}` | Same as `signin`. Enforces `stop_register`, NFC+IDNA email norm, Gmail dot/+ block, whitelist, IP rate limit (429), Captcha, OTP, invite code, optional trial plan assignment. |
| *(new)* | `POST {api}/session/signout` | Auth header/cookie | `{signed_out: true}`. Revokes current token in `personal_access_tokens` & expires cookie. |
| `POST /api/v{1,2}/passport/comm/sendEmailVerify` | `POST {api}/session/otp` | `{email, purpose?: "signup"\|"recover", captcha_token?}` | `{cooldown_sec: 60}`. 6-digit OTP cached 300s; 60s cooldown (429); validates Captcha & whitelist (bypassed for existing users on `recover`). |
| `POST /api/v{1,2}/passport/auth/forget` | `POST {api}/session/recover` | `{email, otp_code, new_password}` | `{recovered: true}`. 3 wrong tries/5m lockout (429); updates bcrypt hash, clears `password_algo`, **and revokes all active sessions**. |
| `POST /api/v{1,2}/passport/auth/loginWithMailLink` | `POST {api}/session/magic-link` | `{email, redirect?: string}` | `{sent: true}` (anti-enumeration; 404 if disabled; 60s cooldown 429). Emails 300s single-use token link. |
| `GET /api/v{1,2}/passport/auth/token2Login` | `GET {api}/session/exchange` | `?code=<temp_token>` OR `?token=<sub_token>&redirect=...` | Redeems single-use `TEMP_TOKEN` (checks `!banned`) -> returns `{access_token, expires_at, role, sub_token}` + sets cookie. |
| `POST /api/v{1,2}/passport/auth/getQuickLoginUrl` | `POST {api}/session/handoff` | Auth header/cookie, `{redirect?: string}` | `{url: string, expires_in: 60}`. Verifies active non-expired token & `!banned`. |
| `POST /api/v1/passport/auth/telegramLogin` | `POST {api}/session/oauth/tg` | `{id, first_name, last_name?, username?, photo_url?, auth_date, hash}` | Verifies Telegram HMAC-SHA256 using `SHA256(telegram_bot_token)` + `auth_date` freshness (<=300s), resolves bound user, returns session. |

---

## 3. User Portal Endpoints (`{api}/me/*`) — Requires Authenticated Non-Banned User

Complete 1-to-1 replacement of ALL 39 `/api/v1/user/*` endpoints (plus `/api/v2/user/*` aliases & broken `knowledge/getCategory` fixed):

### 3.1 Account, Profile, Sessions & Preferences

| Legacy Xboard Endpoint | Yabox Endpoint | Method & Params | Response `data` Schema |
|---|---|---|---|
| `GET /api/v{1,2}/user/info` | `GET {api}/me/profile` | — | `{id, email, balance, commission_balance, discount, commission_rate, plan_id, transfer_enable, u, d, expired_at, next_reset_at, banned, remind_expire, remind_traffic, telegram_id, uuid, last_login_at, created_at}` (no `cdn.v2ex.com` leak!) |
| `POST /api/v1/user/update` | `PATCH {api}/me/profile` | `{remind_expire?: bool, remind_traffic?: bool}` | `{updated: true}` |
| `POST /api/v1/user/changePassword` | `POST {api}/me/password` | `{old_password, new_password}` | `{changed: true}` (revokes all other sessions) |
| `GET /api/v1/user/checkLogin` | `GET {api}/me/status` | — | `{authenticated: true, role: "user"\|"staff"\|"admin"}` |
| `GET /api/v1/user/getStat` | `GET {api}/me/summary` | — | `{pending_orders: int, open_cases: int, invited_users: int}` |
| `GET /api/v{1,2}/user/resetSecurity` | `POST {api}/me/credentials/rotate` | — | `{uuid, sub_token, subscribe_url}` (rotates proxy UUID & subscription token, triggers node delta sync) |
| `GET /api/v1/user/getActiveSession` | `GET {api}/me/sessions` | — | `[{id, label, is_current, last_used_at, created_at, expires_at}]` |
| `POST /api/v1/user/removeActiveSession` | `DELETE {api}/me/sessions/:id` | Path `:id` | `{revoked: true}` |
| `POST /api/v1/user/getQuickLoginUrl` | `POST {api}/me/handoff` | `{redirect?: string}` | `{url, expires_in: 60}` |
| `GET /api/v1/user/comm/config` | `GET {api}/me/prefs` | — | `{tg_enabled, tg_discuss_url, withdraw_methods: string[], withdraw_closed: bool, withdraw_min_cents: int, currency, currency_symbol, multi_tier_enabled: bool, tier_rates: [l1,l2,l3]}` |
| `POST /api/v1/user/comm/getStripePublicKey` | `GET {api}/me/gateways/:id/public-key` | Path `:id` | `{public_key}` (if gateway exposes client-side key) |
| `GET /api/v1/user/telegram/getBotInfo` | `GET {api}/me/tg/bot` | — | `{username, bind_command: "/bind <sub_url>"}` |

### 3.2 Access, Nodes & Traffic Logs

| Legacy Xboard Endpoint | Yabox Endpoint | Method & Params | Response `data` Schema |
|---|---|---|---|
| `GET /api/v1/user/getSubscribe` | `GET {api}/me/access` | — | `{plan_id, plan: PlanDTO\|null, sub_token, subscribe_url, uuid, u, d, transfer_enable, expired_at, next_reset_at, reset_day, speed_limit, device_limit, online_count, available_protocols: string[]}` |
| `GET /api/v1/user/server/fetch` | `GET {api}/me/endpoints` | `If-None-Match` ETag | `304` OR `[{id, type, version, name, rate, tags, is_online, last_check_at}]` + `ETag` |
| `GET /api/v1/user/stat/getTrafficLog` | `GET {api}/me/usage` | `?days=30` | `[{record_at, u, d, server_rate}]` |

### 3.3 Plans, Vouchers, Orders, Checkout & Gift Cards

| Legacy Xboard Endpoint | Yabox Endpoint | Method & Params | Response `data` Schema |
|---|---|---|---|
| `GET /api/v1/user/plan/fetch` | `GET {api}/me/plans` | — | `PlanDTO[]` (all visible sellable plans + user's current plan if renewable; `prices` in cents) |
| `GET /api/v1/user/plan/fetch?id=` | `GET {api}/me/plans/:id` | Path `:id` | `PlanDTO` |
| `POST /api/v1/user/coupon/check` | `POST {api}/me/vouchers/verify` | `{code, plan_id?, period?}` | `{code, name, type: 1\|2, value, discount_preview_cents?}` |
| `GET /api/v1/user/order/fetch` | `GET {api}/me/orders` | `?status=0\|1\|2\|3&page=&per_page=` | `OrderDTO[]` + `meta` pagination |
| `POST /api/v1/user/order/save` | `POST {api}/me/orders` | `{plan_id, period, voucher_code?}` | `{trade_no, status, total_amount}` |
| `GET /api/v1/user/order/detail` | `GET {api}/me/orders/:tradeNo` | Path `:tradeNo` | `OrderDetailDTO` (`trade_no`, `type`, `period`, `status`, all amounts in cents, `plan`, `gateway`, `surplus_orders`) |
| `GET /api/v1/user/order/check` | `GET {api}/me/orders/:tradeNo/state` | Path `:tradeNo` | `{trade_no, status, paid_at}` |
| `POST /api/v1/user/order/checkout` | `POST {api}/me/orders/:tradeNo/pay` | `{gateway_id, token?}` | `{mode: "settled"\|"qr"\|"redirect", payload: true\|url, handling_amount}` |
| `POST /api/v1/user/order/cancel` | `POST {api}/me/orders/:tradeNo/cancel` | Path `:tradeNo` | `{cancelled: true, refunded_balance: int}` |
| `GET /api/v1/user/order/getPaymentMethod` | `GET {api}/me/gateways` | — | `[{id, name, driver, icon, handling_fee_fixed, handling_fee_percent}]` |
| `GET /api/v1/user/gift-card/types` | `GET {api}/me/cards/types` | — | `[{type: 1\|2\|3, key, label}]` |
| `POST /api/v1/user/gift-card/check` | `POST {api}/me/cards/preview` | `{code}` | `{template: {name, type, description, theme_color, icon, background_image}, reward_preview, can_redeem, reason?}` |
| `POST /api/v1/user/gift-card/redeem` | `POST {api}/me/cards/redeem` | `{code}` | `{template_name, rewards_given, invite_rewards}` |
| `GET /api/v1/user/gift-card/history` | `GET {api}/me/cards/history` | `?page=&per_page=` | Paginated `[{id, code_masked, template_name, rewards_given, multiplier_applied, created_at}]` |
| `GET /api/v1/user/gift-card/detail` | `GET {api}/me/cards/history/:id` | Path `:id` | Detailed usage record (masks inviter email) |

### 3.4 Referrals, Wallet, Tickets, Bulletins & Docs

| Legacy Xboard Endpoint | Yabox Endpoint | Method & Params | Response `data` Schema |
|---|---|---|---|
| `GET /api/v1/user/invite/fetch` | `GET {api}/me/referrals` | — | `{codes: [{code, pv, status, created_at}], stats: {invited_count, valid_commission_cents, pending_commission_cents, commission_rate, available_commission_cents}}` |
| `GET /api/v1/user/invite/save` | `POST {api}/me/referrals/codes` | — | `{code, created_at}` |
| `GET /api/v1/user/invite/details` | `GET {api}/me/referrals/ledger` | `?page=&per_page=` | Paginated `[{id, trade_no, order_amount, get_amount, created_at}]` |
| `POST /api/v1/user/transfer` | `POST {api}/me/wallet/transfer` | `{amount_cents: int >= 1}` | `{balance, commission_balance}` |
| `POST /api/v1/user/ticket/withdraw` | `POST {api}/me/wallet/withdraw` | `{method, account}` | `{case_id}` (creates high-priority withdrawal ticket) |
| `GET /api/v1/user/ticket/fetch` | `GET {api}/me/cases` | `?status=` | `CaseDTO[]` |
| `POST /api/v1/user/ticket/save` | `POST {api}/me/cases` | `{subject, level: 0\|1\|2, message}` | `CaseDTO` |
| `GET /api/v1/user/ticket/fetch?id=` | `GET {api}/me/cases/:id` | Path `:id` | `CaseDetailDTO` with `messages: [{id, is_mine, message, created_at}]` |
| `POST /api/v1/user/ticket/reply` | `POST {api}/me/cases/:id/messages` | `{message}` | `{sent: true}` |
| `POST /api/v1/user/ticket/close` | `POST {api}/me/cases/:id/close` | Path `:id` | `{closed: true}` |
| `GET /api/v1/user/notice/fetch` | `GET {api}/me/bulletins` | `?page=&per_page=` | Paginated `[{id, title, content, img_url, tags, created_at}]` |
| `GET /api/v1/user/knowledge/fetch` | `GET {api}/me/docs` | `?lang=&q=` | `{categories: [{category, items: [{id, title, updated_at}]}]}` |
| `GET /api/v1/user/knowledge/getCategory` *(fixed!)* | `GET {api}/me/docs/categories` | `?lang=` | `string[]` |
| `GET /api/v1/user/knowledge/fetch?id=` | `GET {api}/me/docs/:id` | Path `:id`, `?lang=` | `{id, category, title, body, updated_at}` (processed `<!--access start/end-->` & `{{vars}}`) |

---

## 4. Operator Console Endpoints (`{api}{console}/*`) — Requires Admin (404-Masked)

All mutating requests (`POST`/`PUT`/`PATCH`/`DELETE`) are automatically recorded in `v2_admin_audit_log` (redacting secret keys).

### 4.1 System Settings, Templates, Gateways, Extensions & Appearance

| Legacy Xboard Admin Endpoint (`/api/v2/{secure_path}`) | Yabox Endpoint (`{api}{console}`) | Behavior & Notes |
|---|---|---|
| `GET /config/fetch` | `GET /settings` | Optional `?group=site\|safe\|subscribe\|invite\|server\|email\|telegram\|app\|frontend\|stealth\|subscribe_template` |
| `POST /config/save` | `PUT /settings` | Saves validated `v2_settings` keys + virtual `subscribe_template_*` keys + flushes cache |
| `POST /config/testSendMail` | `POST /settings/test-mail` | Sends test email to caller or `{to}`; returns `{sent, log_id, error?}` (**never leaks SMTP password!**) |
| `POST /config/setTelegramWebhook` | `POST /settings/tg-webhook` | Registers `{app_url}{hook}/tg/{secret}` with Telegram `setWebhook` + `secret_token` |
| `GET /config/getEmailTemplate` | `GET /mail-templates/themes` | Lists available mail layouts (`default`, `classic`) |
| `GET /mail/template/list` | `GET /mail-templates` | Lists 5 mail templates (`verify`, `notify`, `remindExpire`, `remindTraffic`, `mailLogin`) |
| `GET /mail/template/get?name=` | `GET /mail-templates/:name` | Returns `{name, label, required_vars, optional_vars, customized, subject, content}` |
| `POST /mail/template/save` | `PUT /mail-templates/:name` | Validates required `{{vars}}`, upserts `v2_mail_templates` |
| `POST /mail/template/reset` | `POST /mail-templates/:name/reset` | Reverts template to built-in default |
| `POST /mail/template/test` | `POST /mail-templates/:name/test` | Sends rendered test email to `{to?}` |
| *(via config/save)* | `GET /sub-templates` & `PUT /sub-templates/:client` | Direct CRUD for `v2_subscribe_templates` (`singbox`, `clash`, `clashmeta`, `stash`, `surge`, `surfboard`) |
| `GET /payment/fetch` | `GET /gateways` | Lists configured payment gateways with computed Yabox `notify_url` (`{domain}{hook}/pay/{driver}/{uuid}`) |
| `GET /payment/getPaymentMethods` | `GET /gateways/drivers` | Lists all 6 built-in drivers (`AlipayF2F`, `EPay`, `MGate`, `BTCPay`, `Coinbase`, `CoinPayments`) |
| `POST /payment/getPaymentForm` | `GET /gateways/drivers/:driver/schema` | Returns dynamic form field metadata for driver |
| `POST /payment/save` | `POST /gateways` & `PUT /gateways/:id` | Creates/updates `v2_payment` |
| `POST /payment/show` | `PATCH /gateways/:id/toggle` | Toggles `enable` |
| `POST /payment/drop` | `DELETE /gateways/:id` | Deletes gateway |
| `POST /payment/sort` | `PUT /gateways/reorder` | `{ids: int64[]}` |
| `GET /plugin/{types,getPlugins,config}` + `POST /plugin/*` | `GET /extensions/types`, `GET /extensions`, `GET /extensions/:code/config`, `PUT /extensions/:code/config`, `POST /extensions/:code/{install,uninstall,enable,disable}` | Manages built-in & registered `v2_plugins` (invalidates config cache immediately on update!) |
| `GET /theme/getThemes` + `POST /theme/*` | `GET /appearance`, `PUT /appearance/branding`, `POST /appearance/favicon` | Manages UI branding, color palette, custom background, custom CSS, and custom/seeded favicon |

### 4.2 Nodes, Permission Groups, Route Rules & Host Machines

| Legacy Xboard Admin Endpoint | Yabox Endpoint (`{api}{console}`) | Behavior & Notes |
|---|---|---|
| `GET /server/manage/getNodes` | `GET /nodes` | Lists all nodes across 11 protocols with Redis online/load/metrics + filters (`type`, `machine_id`, `group_id`, `q`) |
| `POST /server/manage/save` | `POST /nodes` & `PUT /nodes/:id` | Full 11-protocol create/update (`protocol_settings`, `cert_config`, `custom_outbounds`, `custom_routes`, `rate_time_ranges`) + triggers WS sync |
| `POST /server/manage/update` | `PATCH /nodes/:id` | Partial toggle (`show`, `enabled`, `machine_id`) |
| `POST /server/manage/copy` | `POST /nodes/:id/copy` | Clones node |
| `POST /server/manage/drop` | `DELETE /nodes/:id` | Deletes node + notifies machine |
| `POST /server/manage/sort` | `PUT /nodes/reorder` | `{ids: int64[]}` |
| `POST /server/manage/batchUpdate` | `POST /nodes/batch-update` | `{ids, show?, enabled?}` |
| `POST /server/manage/batchDelete` | `POST /nodes/batch-delete` | `{ids}` (properly triggers WS machine sync!) |
| `POST /server/manage/resetTraffic` | `POST /nodes/:id/reset-traffic` | Resets node `u=0, d=0` |
| `POST /server/manage/batchResetTraffic` | `POST /nodes/batch-reset-traffic` | `{ids}` |
| `GET /server/manage/generateEchKey` | `POST /nodes/keygen/ech` | Generates X25519 HPKE ECH config & private key PEM |
| *(client-side in Xboard)* | `POST /nodes/keygen/reality` | Server-side X25519 Reality keypair + random hex `short_id` generator |
| *(new Yabox feature!)* | `GET /nodes/:id/agent-config` | `?format=v2bx\|xrayr\|xboard-node&mode=native\|bridge` — returns ready-to-deploy node daemon config |
| `GET /server/group/fetch` + `save`/`drop` | `GET /groups`, `POST /groups`, `PUT /groups/:id`, `DELETE /groups/:id` | Includes `users_count`, `nodes_count`; prevents deleting in-use group |
| `GET /server/route/fetch` + `save`/`drop` | `GET /routes`, `POST /routes`, `PUT /routes/:id`, `DELETE /routes/:id` | `action: block\|direct\|dns\|proxy`; notifies ALL referencing nodes (including `show=0`!) |
| `GET /server/machine/{fetch,getToken,installCommand,nodes,history}` + `save`/`drop`/`resetToken` | `GET /hosts`, `POST /hosts`, `PUT /hosts/:id`, `DELETE /hosts/:id`, `GET /hosts/:id/token`, `POST /hosts/:id/token/rotate`, `GET /hosts/:id/install`, `GET /hosts/:id/nodes`, `POST /hosts/:id/nodes/bind`, `POST /hosts/:id/nodes/unbind`, `GET /hosts/:id/metrics` | Complete VPS machine fleet CRUD, 24h load history (`?range=1h\|6h\|24h`), install script, node binding |

### 4.3 Plans, Orders, Vouchers, Gift Cards & Analytics

| Legacy Xboard Admin Endpoint | Yabox Endpoint (`{api}{console}`) | Behavior & Notes |
|---|---|---|
| `GET /plan/fetch` + `save`/`update`/`drop`/`sort` | `GET /plans`, `POST /plans`, `PUT /plans/:id`, `PATCH /plans/:id/flags`, `DELETE /plans/:id`, `PUT /plans/reorder` | `prices` in **cents**; supports `force_update` bulk user sync; blocks drop if orders/users exist |
| `ANY /order/fetch` + `detail`/`assign`/`paid`/`cancel`/`update` | `GET /orders`, `GET /orders/:id`, `POST /orders/assign`, `POST /orders/:tradeNo/mark-paid`, `POST /orders/:tradeNo/cancel`, `PATCH /orders/:tradeNo/commission` | Allowlisted filtering/sorting (fixes `null`/`notnull` bug); full detail & commission approval |
| `ANY /coupon/fetch` + `generate`/`update`/`show`/`drop` | `GET /vouchers`, `POST /vouchers`, `PUT /vouchers/:id`, `PATCH /vouchers/:id/toggle`, `DELETE /vouchers/:id`, `POST /vouchers/batch` | Batch supports JSON return OR CSV download (`?format=csv`) |
| `ANY /gift-card/*` + `POST /gift-card/*` | `GET /cards/types`, `GET /cards/templates`, `POST /cards/templates`, `PUT /cards/templates/:id`, `DELETE /cards/templates/:id`, `GET /cards/codes`, `POST /cards/codes/generate`, `PATCH /cards/codes/:id`, `DELETE /cards/codes/:id`, `GET /cards/codes/export`, `GET /cards/usages`, `GET /cards/stats` | Fixes template counts, removes raw user PII leak on codes, supports CSV/TXT export |
| `GET /stat/{getOverride,getStats}` | `GET /metrics/overview` | Unified 8 KPI cards + yesterday/last-month growth % |
| `GET /stat/getOrder` | `GET /metrics/orders` | `?start_date=&end_date=` -> daily `paid_total`, `paid_count`, `commission_total`, `commission_count` + summary strip |
| `GET /stat/getTrafficRank` + `getServerLastRank` + `getServerYesterdayRank` + `getRanking` | `GET /metrics/traffic-rank` | `?type=node\|user&start_time=&end_time=&limit=20` (fixes date-filtered sums + period-over-period growth!) |
| `ANY /stat/getStatUser` | `GET /metrics/user-traffic` | `?user_id=&page=&per_page=` |

### 4.4 Users, Cases, Content, Ops & Migration Wizard

| Legacy Xboard Admin Endpoint | Yabox Endpoint (`{api}{console}`) | Behavior & Notes |
|---|---|---|
| `ANY /user/fetch` + `getUserInfoById`/`update`/`generate`/`dumpCSV`/`sendMail`/`ban`/`resetSecret`/`setInviteUser`/`destroy` | `GET /users`, `GET /users/:id`, `PUT /users/:id`, `POST /users/generate`, `POST /users/export`, `POST /users/broadcast`, `POST /users/batch-ban`, `POST /users/:id/rotate`, `PUT /users/:id/inviter`, `DELETE /users/:id` | All 16 allowlisted filter fields (`email`, `id`, `plan_id`, `transfer_enable`, `total_used`, `online_count`, `expired_at`, `uuid`, `token`, `banned`, `remarks`, `inviter_email`, `invite_user_id`, `is_admin`, `is_staff`, `group_id`); consistent **cents**; preserves `invite_user_id` unless explicitly changed! |
| `GET /traffic-reset/{logs,stats,user/{id}/history}` + `POST /traffic-reset/reset-user` | `GET /ops/traffic-resets`, `GET /ops/traffic-resets/stats`, `GET /users/:id/reset-history`, `POST /users/:id/reset-traffic` | Persists manual reset `reason` in `metadata` |
| `ANY /ticket/fetch` + `reply`/`close` | `GET /cases`, `GET /cases/:id`, `POST /cases/:id/messages`, `POST /cases/:id/close` | Split-pane admin chat support |
| `GET /notice/fetch` + `save`/`show`/`drop`/`sort` (+ broken `update`) | `GET /bulletins`, `POST /bulletins`, `PUT /bulletins/:id`, `PATCH /bulletins/:id/toggle`, `DELETE /bulletins/:id`, `PUT /bulletins/reorder` | Full CRUD + drag sort |
| `GET /knowledge/{fetch,getCategory}` + `save`/`show`/`drop`/`sort` | `GET /docs`, `GET /docs/categories`, `GET /docs/:id`, `POST /docs`, `PUT /docs/:id`, `PATCH /docs/:id/toggle`, `DELETE /docs/:id`, `PUT /docs/reorder` | Multi-lang CRUD + sort |
| `GET /system/{getSystemStatus,getQueueStats,getQueueWorkload,getQueueMasters,getHorizonFailedJobs,getAuditLog}` | `GET /ops/status`, `GET /ops/queues`, `GET /ops/failed-jobs`, `GET /ops/audit-logs` | Reports Go cron heartbeat, goroutine worker pool throughput/wait/active workers, failed jobs ring buffer, and `v2_admin_audit_log` |
| *(new Yabox Migration Wizard!)* | `POST /migration/inspect`, `POST /migration/import`, `GET /migration/export`, `GET /migration/fleet-configs`, `GET /migration/bridge-status`, `PUT /migration/bridge-config` | Live Xboard DB inspection, snapshot import/export, fleet V2bX/XrayR/xboard-node config zip/preview, and live cutover progress tracking |

---

## 5. Subscription Feed Endpoints (`{sub}/*`)

| Legacy Xboard Endpoint | Yabox Endpoint | Query Params | Response & Stealth Behavior |
|---|---|---|---|
| `GET /{subscribe_path}/{token}` & `GET /api/v1/client/subscribe` | `GET {sub}/:token` | `?flag=&types=&filter=` | Authenticates 32-hex `token` against `v2_user.token`. **Invalid token -> neutral `404`!** Expired/banned user -> `403` empty body. Valid user -> renders matched client format (11 clients × 11 protocols) with client-required headers (`Subscription-Userinfo`, `Profile-Update-Interval`, `Content-Disposition` using operator brand, never `"XBoard"`). |
| `GET /api/v{1,2}/client/app/getConfig` | `GET {sub}/:token/app-config` | `?format=clash\|json` | `format=json` returns V2 structured app config JSON; `format=clash` returns Clash YAML. Invalid token -> neutral `404`. |
| `GET /api/v{1,2}/client/app/getVersion` | `GET {sub}/:token/app-version` | — | Returns `{windows, macos, android}` version + download URLs. Invalid token -> neutral `404`. |

---

## 6. Node Sync Endpoints (`{node}/*` — HTTP + Native WebSocket)

Auth is evaluated **before** any schema validation; invalid credentials return **neutral `404`**.
- **Single-node auth:** Header `X-Edge-Token` (or query `token`) matching `v2_settings.server_token` (constant-time) + `node_id` (header `X-Node-Id` or query `node_id`).
- **Machine-mode auth:** Header `X-Edge-Token` (or query `token`) + `machine_id` (header `X-Machine-Id` or query `machine_id`) matching active `v2_server_machine` (+ optional `node_id` verified owned & enabled).

| Legacy Xboard Node Endpoint | Yabox Endpoint | Method | Payload / Response Compatibility |
|---|---|---|---|
| `GET\|POST /api/v2/server/handshake` | `GET\|POST {node}/handshake` | `GET`/`POST` | Returns `{"websocket": {"enabled": bool, "ws_url": "wss://<host>{node}/stream"}}` |
| `GET /api/v{1,2}/server/{UniProxy/,}config` | `GET {node}/profile` | `GET` | **100% UniProxy/V2bX-compatible node config JSON** for all 11 protocol types + `ETag`/`304` + `routes`, `custom_outbounds`, `custom_routes`, `cert_config`, `base_config` |
| `GET /api/v{1,2}/server/{UniProxy/,}user` | `GET {node}/roster` | `GET` | `{"users": [{id, uuid, speed_limit, device_limit}]}` + `ETag`/`304` |
| `POST /api/v{1,2}/server/{UniProxy/,}push` | `POST {node}/telemetry` | `POST` | Accepts `{ "<uid>": [uploadBytes, downloadBytes] }` -> enqueues traffic/stat workers -> `{"ok": true}` |
| `POST /api/v{1,2}/server/{UniProxy/,}alive` | `POST {node}/presence` | `POST` | Accepts `{ "<uid>": ["ip1", "ip2"] }` -> updates `DeviceStateService` -> `{"ok": true}` |
| `GET /api/v{1,2}/server/{UniProxy/,}alivelist` | `GET {node}/presence` | `GET` | Returns `{"alive": { "<uid>": count }}` |
| `POST /api/v{1,2}/server/{UniProxy/,}status` | `POST {node}/health` | `POST` | Accepts `{cpu, mem, swap, disk, kernel_status}` -> updates Redis load cache -> `{"ok": true}` |
| `POST /api/v2/server/report` | `POST {node}/report` | `POST` | Combined single-call `{traffic?, alive?, online?, status?, metrics?}` -> `{"ok": true}` |
| `POST /api/v2/server/machine/nodes` | `POST {node}/host/nodes` | `POST` | Returns machine's enabled nodes list (`id`, `type`, `name`, `server_port`, full `config`) |
| `POST /api/v2/server/machine/status` | `POST {node}/host/health` | `POST` | Updates `v2_server_machine.load_status`, appends `v2_server_machine_load_history` + 24h pruning |
| `WS /ws` *(Workerman)* | `GET {node}/stream` *(WS Upgrade)* | `GET` (WS) | Auth checked BEFORE upgrade (non-WS or unauth -> neutral `404`, zero `workerman` banner!). Uses exact JSON event protocol (`auth.success`, `ping`/`pong`, `sync.config`, `sync.users`, `sync.user.delta`, `sync.devices`, `sync.nodes`, `node.status`, `report.devices`, `request.devices`). |

---

## 7. Webhook Endpoints (`{hook}/*`)

| Legacy Xboard Webhook | Yabox Endpoint | Verification & Response |
|---|---|---|
| `GET\|POST /api/v1/guest/payment/notify/{method}/{uuid}` | `GET\|POST {hook}/pay/:driver/:uuid` | Looks up enabled `v2_payment` by `(uuid, driver)` (missing -> neutral `404`). Runs driver signature & **settlement status** verification, calls `OrderService.Paid()`, returns gateway-expected ACK string (`"success"` / `"IPN OK"`). |
| `POST /api/v1/guest/telegram/webhook?access_token=` | `POST {hook}/tg/:secret` | Verifies `:secret` OR `X-Telegram-Bot-Api-Secret-Token` header against `HMAC-SHA256(jwt_secret, telegram_bot_token)` (fallback: `md5(telegram_bot_token)` for drop-in compat). Invalid -> neutral `404` (never `"access_token is error"`). Handles `chat_join_request`, `/start`, `/bind`, `/unbind`, `/traffic`, `/getlatesturl`, and **admin/staff-verified** ticket replies. |
