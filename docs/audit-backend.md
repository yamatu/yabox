# Xboard Upstream Backend Exhaustive Audit Specification

> **Audit Target:** `https://github.com/cedar2025/Xboard.git` (cloned cleanly at commit `d826a3b`)
> **Companion Document:** [audit-schema.md](audit-schema.md) (all 44 migrations, 30 Eloquent models, JSON column schemas, observers, Redis keys & 145+ `v2_settings` keys)
> **Scope:** Line-by-line audit of the entire PHP 8.2 / Laravel 12 backend: HTTP routing & middleware, authentication & security, all 33 Form Requests, all 10 API Resources, every Web / Guest / Passport / Client / User / Admin / Server controller, all 11 client subscription serializers × 11 proxy protocols, V1/V2 node & machine protocols + Workerman WebSocket real-time sync, core business services, background jobs & cron schedules, payment gateways & plugin hook architecture, and upstream bug/security catalog.

---

## Table of Contents

1. [Routing Architecture, HTTP Kernel, Middleware, Envelopes & Filter Engines](#1-routing-architecture-http-kernel-middleware-envelopes--filter-engines)
2. [Authentication, Password Hashing, Email Identity, Sessions, Captcha & Telegram Auth](#2-authentication-password-hashing-email-identity-sessions-captcha--telegram-auth)
3. [Complete API Route, Controller, Form Request & Resource Reference](#3-complete-api-route-controller-form-request--resource-reference)
4. [Subscription Engine & All 11 Client Protocol Serializers](#4-subscription-engine--all-11-client-protocol-serializers)
5. [Node Backend Protocol (V1/V2 HTTP, Machine API, Device Limit & WebSocket Sync)](#5-node-backend-protocol-v1v2-http-machine-api-device-limit--websocket-sync)
6. [Core Business Logic Services (Orders, Coupons, Gift Cards, Traffic Reset, Tickets, Stats, Mail/Theme/Update)](#6-core-business-logic-services)
7. [Background Jobs, Horizon Queues, Cron Schedules & All 21 Console Commands](#7-background-jobs-horizon-queues-cron-schedules--all-21-console-commands)
8. [Plugin System, Complete Hook Registry & All 7 Core Plugins](#8-plugin-system-complete-hook-registry--all-7-core-plugins)
9. [Master Catalog of Upstream Bugs, Security Vulnerabilities & Go Rewrite Notes](#9-master-catalog-of-upstream-bugs-security-vulnerabilities--go-rewrite-notes)

---

## 1. Routing Architecture, HTTP Kernel, Middleware, Envelopes & Filter Engines

### 1.1 Route Registration (`app/Providers/RouteServiceProvider.php`)

Root controller namespace: `App\Http\Controllers`.

1. **Web Routes (`routes/web.php`)**: middleware `web`, no prefix.
2. **API V1 (`app/Http/Routes/V1/*.php`)**: prefix `/api/v1`, middleware `api`. Auto-discovers via `glob()` and calls `->map($router)` on:
   - `ClientRoute`, `GuestRoute`, `PassportRoute`, `ServerRoute`, `UserRoute`.
3. **API V2 (`app/Http/Routes/V2/*.php`)**: prefix `/api/v2`, middleware `api`. Auto-discovers:
   - `AdminRoute`, `ClientRoute`, `PassportRoute`, `ServerRoute`, `UserRoute`.
4. **Dynamic Prefixes** (evaluated at Laravel boot / Octane worker start):
   - `{secure_path}` = `admin_setting('secure_path', admin_setting('frontend_admin_path', hash('crc32b', config('app.key'))))` -> used for Admin SPA `GET /{secure_path}` and Admin API `/api/v2/{secure_path}/*`.
   - `{subscribe_path}` = `admin_setting('subscribe_path', 's')` -> used for `GET /{subscribe_path}/{token}` (`client.subscribe`).
5. **Dynamic Plugin Routes**: Loaded per enabled plugin in `PluginManager::loadRoutes()` from `routes/web.php` (`web`) and `routes/api.php` (`api`) under namespace `Plugin\{StudlyCode}\Controllers`. None of the 7 built-in `plugins-core/*` plugins register custom routes.
6. **Inactive Route Files**: `routes/console.php` is empty; `routes/channels.php` defines `App.User.{id}` but `BroadcastServiceProvider` is commented out in `config/app.php`.

### 1.2 HTTP Kernel & Middleware Stack (`app/Http/Kernel.php`)

#### Global Middleware (runs on EVERY HTTP request in order)
1. `HandleCors`: `config/cors.php` allows `paths: ['api/*']`, `allowed_origins: ['*']`, `allowed_methods: ['*']`, `allowed_headers: ['*']`, `supports_credentials: false`.
2. `TrustProxies`: Trusts Cloudflare IPv4 CIDRs + RFC1918/loopback/link-local (`10/8`, `172.16/12`, `192.168/16`, `169.254/16`, `127/8`) with `X_FORWARDED_*` headers.
3. `CheckForMaintenanceMode`
4. `ValidatePostSize`
5. `TrimStrings` (`$except = ['password', 'password_confirmation', 'encrypted_data', 'signature']`)
6. `ConvertEmptyStringsToNull`
7. `InitializePlugins`: invokes `PluginManager::initializeEnabledPlugins()` once per request (Octane-scoped).

#### Middleware Groups
- **`web`**: ONLY `[ApplyRuntimeSettings]` (cookie encryption, session, CSRF, `SubstituteBindings` are ALL commented out).
- **`api`**:
  1. `ApplyRuntimeSettings`: applies `URL::forceRootUrl(admin_setting('app_url'))` and `URL::forceScheme('https')` if `force_https` is truthy (Octane-safe per request).
  2. `ForceJson`: forces `Accept: application/json` header.
  3. `Language`: reads `content-language` header -> `App::setLocale(...)` (default `zh-CN`, timezone `Asia/Shanghai`).
  4. `SubstituteBindings` (`bindings`).
  *(Laravel `ThrottleRequests` and Sanctum stateful middleware are commented out.)*

#### Route Middleware Aliases
| Alias | Class | Behavior & Failure Response |
|---|---|---|
| `user` | `Middleware\User` | Requires `Auth::guard('sanctum')->check()`. Failure: `ApiException('未登录或登陆已过期', 403)` -> HTTP **403** `ApiResponse::fail`. |
| `admin` | `Middleware\Admin` | Requires Sanctum user with `$user->is_admin`. Failure: **raw** HTTP **403** `{"message": "Unauthorized"}` (NOT `ApiResponse`). |
| `staff` | `Middleware\Staff` | *(Unused/legacy)* Reads `auth_data` param or `Authorization` header -> `AuthService::decryptAuthData()` -> checks `is_staff`, else 403 `ApiException`. |
| `client` | `Middleware\Client` | Reads route param `token` or query `token`. Must match `/\A[a-f0-9]{32}\z/i` and exist in `v2_user.token`, else 403 `ApiException('token is null' \| 'token is error', 403)`. Calls `Auth::setUser($user)`. |
| `server` | `Middleware\Server` | `@deprecated` V1 node auth (`server[:type]`). Validates `token === admin_setting('server_token')` (422), `node_id` (required), optional `node_type` (`'v2node'` coerced to `null`, normalized via `Server::normalizeType`). Looks up `ServerService::getServer($node_id, $type)` (400 `Server does not exist`). Sets `node_info` request attribute. |
| `server.v2` | `Middleware\ServerV2` | Dual V2 auth (ignores `node_type`): **(A) Machine mode** (`machine_id` filled): validates `machine_id`, `token`, `node_id` (nullable on `handshake`, required otherwise); authenticates `ServerMachine` (401 invalid, 403 disabled); if `node_id > 0` verifies `Server` belongs to `machine_id` AND `enabled = true` (400 `Node not found on this machine`); updates `last_seen_at` quietly. **(B) Single-node mode**: validates `token === admin_setting('server_token')` (422) and `node_id` (nullable on `handshake`), resolves `ServerService::getServer($nodeId)` (400). |
| `log` | `Middleware\RequestLog` | Post-response admin audit logger for `POST` requests by `is_admin`. Strips top-level `['password', 'token', 'secret', 'key', 'api_key']`, derives `action` (e.g. `gift_card.create_template`), inserts into `v2_admin_audit_log`. |
| *(unregistered)* | `Middleware\EnsureTransactionState` | Exists for Octane transaction rollback safety, never registered in `Kernel.php`. |

### 1.3 Response Envelopes, `ResponseEnum` & Exception Handling

#### Standard `ApiResponse` Trait (`app/Helpers/ApiResponse.php`)
- **Success (`$this->success($data, $codeResponse = [200001, '操作成功'])`)**:
  - HTTP status = `(int) substr((string)$code, 0, 3)` (`200`).
  - Body: `{"status": "success", "message": "操作成功", "data": <$data>, "error": null}`.
- **Fail (`$this->fail([$code, $msg], $data = null, $error = null)`)**:
  - HTTP status = `(int) substr((string)$code, 0, 3)` (maps both 3-digit codes `400`/`401`/`403`/`404`/`422`/`429`/`500` and 6-digit `ResponseEnum` codes `400201`->`400`, `400202`->`400`, `500101`->`500`).
  - Body: `{"status": "fail", "message": "<$msg>", "data": <$data>, "error": <$error>}`.
- **Paginate (`$this->paginate(LengthAwarePaginator $page)`)**:
  - HTTP `200`, **NO `status`/`message` wrapper**: `{"total": N, "current_page": 1, "per_page": 10, "last_page": 10, "data": [...]}`.

#### Non-Standard Envelopes Returned by Specific Endpoints
1. **Raw `{"data": ...}`**: `Passport\AuthController::token2Login` (`verify`), `User\ServerController::fetch`, `Admin\ConfigController::testSendMail`, `Admin\StatController::{getOverride,getStats,getStatRecord}`, `Admin\PluginController::{types,index,getConfig}`, `Admin\Server\RouteController::{fetch,drop}`, `Admin\TrafficResetController::{stats,userHistory}`, `V2\Client\AppController::getConfig`, `V2\Server\ServerController::report`, `V2\Server\MachineController::status`.
2. **Legacy Paginated `{"data": [...], "total": N}`**: `User\InviteController::details`, `User\NoticeController::fetch`, `Admin\TicketController::fetch` (list), `Admin\StatController::getStatUser`, `Admin\SystemController::getAuditLog`.
3. **Custom Paginated `{"data": [...], "pagination": {current_page, last_page, per_page, total}}`**: `User\GiftCardController::history`, `Admin\TrafficResetController::logs`.
4. **Horizon Paginated `{"data": [...], "total": N, "current": N, "page_size": N}`**: `Admin\SystemController::getHorizonFailedJobs`.
5. **Legacy `{"code": 0, "message": "...", "data": ...}`**: `Admin\StatController::getOrder`, `Admin\UserController::generate` (batch JSON), `V1\Server\UniProxyController::status`.
6. **Checkout `{"type": int, "data": mixed}`**: `User\OrderController::checkout` (`type`: `-1` free, `0` QR URL, `1` redirect URL).
7. **Message-only `{"message": "..."}`**: `Admin\PluginController` mutations, `Admin\TrafficResetController::resetUser`, `Middleware\Admin` (403), `Passport\AuthController::{token2Login,getQuickLoginUrl}` errors.
8. **Validation errors (HTTP 422)**: Default Laravel JSON `{"message": "<first>", "errors": {"field": [...]}}`, except `Admin\PlanSave` which adds `"data": false`.
9. **Exception Handler (`app/Exceptions/Handler.php`)**:
   - `ApiException($msg, $code=400, $errors=null)` -> `$this->fail([$code, $msg], null, $errors)`.
   - `InterceptResponseException` -> returns plugin's custom `$e->getResponse()` directly.
   - `ViewException` -> HTTP 500 `ApiResponse::fail` (`主题渲染失败...`).

### 1.4 Filter & Sort Engines
- **`QueryOperators` (`V2\Admin\UserController`)**:
  - `filter[i] = {id: "<field|relation.field>", value: <mixed>, logic?: "and"|"or"}`; `sort[i] = {id: "<field>", desc: bool}`.
  - `value` as array -> `whereIn`; scalar without `:` -> `LIKE %val%`; `"op:val"` -> `eq` (`=`), `gt` (`>`), `gte` (`>=`), `lt` (`<`), `lte` (`<=`), `like`, `notlike`, `null` (`whereNull`), `notnull` (`whereNotNull`). Special aliases: `group_ids` -> `group_id`, `total_used` -> `(u + d)`, `email` normalized.
- **`OrderController::buildFilterQuery`**: Copy of `QueryOperators` (no `logic` or dot-relations; **bug**: passes Closure to `where()` for `null`/`notnull`).
- **`CouponController` & `TicketController`**: `filter[i] = {id, value}` (array -> `whereIn`, scalar -> `LIKE`), `sort[i] = {id, desc}`.
- **`Scope\FilterScope`**: Legacy unused trait (`in|is|not|like|lt|gt`).
- **Security Warning**: None of the active Admin filter/sort builders validate `filter[*].id` or `sort[*].id` against a column allowlist!

---

## 2. Authentication, Password Hashing, Email Identity, Sessions, Captcha & Telegram Auth

### 2.1 Password Hashing & Legacy Verification
- **Default (`config/hashing.php`)**: Bcrypt (`$2y$10$...`, `BCRYPT_ROUNDS=10`). `UserService::createUser` uses `Hash::make($password ?? $normalizedEmail)`. Password resets/updates use `password_hash(..., PASSWORD_DEFAULT)` and clear `password_algo = NULL`.
- **Multi-Algorithm Verification (`Helper::multiPasswordVerify($algo, $salt, $password, $hash)`)**:
  - `'md5'` -> `md5($password) === $hash`
  - `'sha256'` -> `hash('sha256', $password) === $hash`
  - `'md5salt'` -> `md5($password . $salt) === $hash`
  - `'sha256salt'` -> `hash('sha256', $password . $salt) === $hash`
  - `null` / default -> `password_verify($password, $hash)` (bcrypt `$2y$`, argon2i/id)
- **No Auto-Rehash**: `LoginService::login()` does NOT upgrade legacy hashes on login, and uses `===` instead of `hash_equals` for legacy algorithms.

### 2.2 Canonical Email Identity Normalization (`User::normalizeEmail`)
1. `trim($email)` -> Unicode NFC (`Normalizer::FORM_C`).
2. Split on last `@`: local part lowercased (`mb_strtolower(..., 'UTF-8')`) + NFC; domain converted via UTS46 IDNA ASCII (`idn_to_ascii(..., IDNA_USE_STD3_RULES | IDNA_CHECK_BIDI | IDNA_CHECK_CONTEXTJ | IDNA_NONTRANSITIONAL_TO_ASCII, INTL_IDNA_VARIANT_UTS46)`) + `strtolower()`.
3. Does **not** strip dots, `+` tags, or diacritics.
4. Enforced via `NormalizesEmail` FormRequest trait (before `max:64`), `User::email()` mutator, `User::scopeByEmail()`, `Helper::emailSuffixVerify()`, cache keys, and bytewise DB collation (`utf8mb4_bin` / `COLLATE "C"`).
5. `email_gmail_limit_enable`: rejects `.` or `+` in email local-part across **all** domains (not only `gmail.com`).

### 2.3 Sanctum Tokens & Session Management (No JWT)
- **Guard**: `sanctum` (`personal_access_tokens` table, `tokenable_type = 'App\\Models\\User'`).
- **Issuance (`AuthService::generateAuthData`)**:
  - Creates Sanctum token with random 20-char `name`, abilities `['*']`, `expires_at = now()->addYear()`.
  - Strips `{id}|` prefix from Sanctum's `plainTextToken` and returns:
    ```json
    {
      "token": "<32-hex user.token subscription secret>",
      "auth_data": "Bearer <40-char raw Sanctum token>",
      "is_admin": false
    }
    ```
  - DB stores `hash('sha256', $rawToken)` in `personal_access_tokens.token`.
- **Verification**:
  - `Middleware\User` & `Middleware\Admin`: `Auth::guard('sanctum')` verifies SHA-256 hash AND `expires_at`.
  - `AuthService::findUserByBearerToken()` (used by `POST /passport/auth/getQuickLoginUrl` and legacy `Middleware\Staff`): calls `PersonalAccessToken::findToken()` directly, **bypassing `expires_at` and `banned` checks**.
- **Revocation**:
  - `GET /api/v1/user/getActiveSession` lists `$user->tokens()`; `POST /api/v1/user/removeActiveSession` deletes by `session_id`.
  - `changePassword` revokes all tokens except `$user->currentAccessToken()->id`.
  - Admin ban (`user/update` with `banned=1` or `user/ban`) deletes all user tokens.
  - **Gap**: `POST /passport/auth/forget` does **NOT** revoke existing Sanctum tokens!

### 2.4 Cache-Based Rate Limiting & Email Verification
| Mechanism | Cache Key | Limit & Window | HTTP Status |
|---|---|---|---|
| Failed login lockout | `PASSWORD_ERROR_LIMIT_{normEmail}` | `password_limit_count` (5) / `password_limit_expire` (60m, sliding) | `429` |
| Forgot-password wrong OTP | `FORGET_REQUEST_LIMIT_{normEmail}` | `3` / `300s` (5m, sliding) | `429` |
| Email OTP send cooldown | `LAST_SEND_EMAIL_VERIFY_TIMESTAMP_{normEmail}` | `1` / `60s` | `400` |
| Mail-link login cooldown | `LAST_SEND_LOGIN_WITH_MAIL_LINK_TIMESTAMP_{normEmail}` | `1` / `60s` | `429` |
| Per-IP registration cap | `REGISTER_IP_RATE_LIMIT_{ip}` | `register_limit_count` (3) / `register_limit_expire` (60m) | `429` |

- **Email OTP**: 6-digit random (`100000..999999`), cached under `EMAIL_VERIFY_CODE_{normEmail}` for **300s**, verified via `hash_equals`, forgotten on use. Existing users bypass `email_whitelist_enable` when requesting OTP (for password reset).
- **Mail-Link & Quick Login**: Generates 32-char `Helper::guid()`, stores `TEMP_TOKEN_{code} => user_id` (TTL **300s** for mail link, **60s** for quick login). Single-use redemption via `GET /api/v{1,2}/passport/auth/token2Login?verify={code}` (checks `!$user->banned`, immediately forgets key).

### 2.5 Captcha Providers (`App\Services\CaptchaService`)
Gated by `captcha_enable` (default `0`), enforced ONLY on `passport/auth/register` and `passport/comm/sendEmailVerify`:
1. **`recaptcha`** (v2): param `recaptcha_data`, secret `recaptcha_key` (Google `ReCaptcha::verify`).
2. **`recaptcha-v3`**: param `recaptcha_v3_token`, secret `recaptcha_v3_secret_key`, checks `isSuccess()` && `score >= recaptcha_v3_score_threshold` (default `0.5`).
3. **`turnstile`**: param `turnstile_token`, secret `turnstile_secret_key`, POST to `https://challenges.cloudflare.com/turnstile/v0/siteverify` with `remoteip`.

---

## 3. Complete API Route, Controller, Form Request & Resource Reference

### 3.1 API Resources (`app/Http/Resources/*.php`)
| Resource | Exact JSON Fields & Special Behavior |
|---|---|
| `PlanResource` | `id`, `group_id`, `name`, `tags`, `content` (substitutes `{{transfer}}`, `{{speed}}`, `{{devices}}`, `{{reset_method}}`), `month_price`, `quarter_price`, `half_year_price`, `year_price`, `two_year_price`, `three_year_price`, `onetime_price`, `reset_price` (**multiplied ×100 from yuan to cents!**), `capacity_limit` (`null` \| `'Sold out'` if `<=0` \| `int`), `transfer_enable`, `speed_limit`, `device_limit`, `show`, `sell`, `renew`, `reset_traffic_method`, `sort`, `created_at`, `updated_at` |
| `OrderResource` | All `v2_order` fields + `period` converted to **legacy key** (`month_price`, etc.) + `plan` (`PlanResource` when loaded) + `payment` (`{id, name, payment, icon}` or `null`) + dynamic `try_out_plan_id` / `surplus_orders` |
| `CouponResource` | All `v2_coupon` fields + `limit_plan_ids` (`string[]\|null`) + `limit_period` (legacy keys `string[]\|null`) |
| `NodeResource` | `id`, `type`, `version`, `name`, `rate`, `tags`, `is_online`, `cache_key`, `last_check_at` |
| `TicketResource` | `id`, `level`, `reply_status`, `status`, `subject`, `message` (`MessageResource[]\|null`), `created_at`, `updated_at`, + `user_id` (hidden if `ENABLE_EXPOSED_USER_COUNT_FIX === '3f06f182'`) |
| `MessageResource` | `id`, `ticket_id`, `is_me` (`is_from_user`), `message`, `created_at`, `updated_at` |
| `KnowledgeResource` | `id`, `category`, `title`, `body` (when loaded), `updated_at` (filtered by `user.knowledge.resource`) |
| `InviteCodeResource` | `user_id`, `code`, `pv`, `status`, `created_at`, `updated_at` *(bug: always includes `user_id`)* |
| `ComissionLogResource` | `id`, `order_amount`, `trade_no`, `get_amount`, `created_at` |
| `TrafficLogResource` | `d`, `u`, `record_at`, `server_rate`, + `user_id` (hidden if `ENABLE_EXPOSED_USER_COUNT_FIX === '3f06f182'`) |

### 3.2 Web, Guest, Passport & Client Routes

| Method & Full Path | Middleware | Controller@Action | Validation / Request | Response Schema & Errors |
|---|---|---|---|---|
| `GET /` | `web` | `routes/web.php` | Checks `safe_mode_enable` host match (403) | User SPA HTML (`theme::{theme}.dashboard`) |
| `GET /{secure_path}` | `web` | `routes/web.php` | Dynamic admin path | Admin SPA HTML (`admin.blade.php` injecting `window.settings`) |
| `GET /{subscribe_path}/{token}` | `web, client` | `V1\Client\ClientController@subscribe` | `types`, `filter` (<=20 chars), `flag` | Protocol config payload + headers; 403 empty `text/plain` if unavailable |
| `GET /api/v1/guest/plan/fetch` | `api` | `V1\Guest\PlanController@fetch` | — | `success(PlanResource[])` (`show=1, sell=1, hasCapacity`) |
| `POST /api/v1/guest/telegram/webhook` | `api` | `V1\Guest\TelegramController@webhook` | `access_token === md5(telegram_bot_token)` (401) | Empty 200; dispatches chat join gating & `telegram.message.*` hooks |
| `GET\|POST /api/v1/guest/payment/notify/{method}/{uuid}` | `api` | `V1\Guest\PaymentController@notify` | Gateway webhook payload | Raw string (`'success'` or `$verify['custom_result']`); 422 verify error; 400 handle error |
| `GET /api/v1/guest/comm/config` | `api` | `V1\Guest\CommController@config` | Filtered by `guest_comm_config` | `success({tos_url, is_email_verify, is_invite_force, email_whitelist_suffix, is_captcha, captcha_type, recaptcha_site_key, recaptcha_v3_site_key, recaptcha_v3_score_threshold, turnstile_site_key, app_description, app_url, logo, is_recaptcha})` |
| `POST /api/v{1,2}/passport/auth/register` | `api` | `V1\Passport\AuthController@register` | `AuthRegister` (`email` [norm]: `req\|email:strict\|max:64`, `password`: `req\|min:8`) + `invite_code`, `email_code`, captcha | `success({token, auth_data, is_admin})`; 429 IP limit; 400/422 validation/captcha/OTP/invite/duplicate |
| `POST /api/v{1,2}/passport/auth/login` | `api` | `V1\Passport\AuthController@login` | `AuthLogin` (`email` [norm], `password: min:8`) | `success({token, auth_data, is_admin})`; 429 lockout; 400 bad creds/banned |
| `GET /api/v{1,2}/passport/auth/token2Login` | `api` | `V1\Passport\AuthController@token2Login` | Query `token` (+ `redirect`) OR `verify` | `token`: 302 to `/#/login?verify=...`; `verify`: raw `{"data": {token, auth_data, is_admin}}` (400 raw `{"message"}`) |
| `POST /api/v{1,2}/passport/auth/forget` | `api` | `V1\Passport\AuthController@forget` | `AuthForget` (`email` [norm], `password: min:8`, `email_code: digits:6`) | `success(true)`; 429 (>=3 wrong in 5m); 400 bad OTP / unknown email |
| `POST /api/v{1,2}/passport/auth/getQuickLoginUrl` | `api` | `V1\Passport\AuthController@getQuickLoginUrl` | `auth_data` body or `Authorization` header, optional `redirect` | `success("<url>")` (60s token); 401 raw `{"message": [...]}` |
| `POST /api/v{1,2}/passport/auth/loginWithMailLink` | `api` | `V1\Passport\AuthController@loginWithMailLink` | `email` [norm]: `req\|email:strict\|max:64`, `redirect` | `success(true)` (anti-enumeration); 404 if disabled; 429 cooldown |
| `POST /api/v{1,2}/passport/comm/sendEmailVerify` | `api` | `V1\Passport\CommController@sendEmailVerify` | `CommSendEmailVerify` (`email` [norm]) + captcha | `success(true)`; 400 captcha/whitelist/60s cooldown |
| `POST /api/v{1,2}/passport/comm/pv` | `api` | `V1\Passport\CommController@pv` | Optional `invite_code` | `success(true)` (increments `v2_invite_code.pv`) |
| `GET /api/v1/client/subscribe` | `api, client` | `V1\Client\ClientController@subscribe` | Query `token`, `types`, `filter`, `flag` | Same as `/{subscribe_path}/{token}` |
| `GET /api/v1/client/app/getConfig` | `api, client` | `V1\Client\AppController@getConfig` | Query `token` | Raw Clash YAML (`app.clash.yaml` + AEAD SS/VMess/Trojan) |
| `GET /api/v{1,2}/client/app/getVersion` | `api, client` | `V{1,2}\Client\AppController@getVersion` | Query `token`, `User-Agent` | `success({windows/macos/android_version & download_url})` (or `{version, download_url}` for `tidalab/tunnelab/4.0.0`) |
| `GET /api/v2/client/app/getConfig` | `api, client` | `V2\Client\AppController@getConfig` | Query `token` | Raw `{"data": {app_info, features, ui_config, business_rules, server_config, security_config, payment_config, notification_config, cache_config, last_updated, config_hash}}` |

### 3.3 User Portal Routes (`/api/v1/user/*`, middleware `api, user`)
*(V2 exposes two aliases: `GET /api/v2/user/resetSecurity` and `GET /api/v2/user/info`.)*

| Method & Path (under `/api/v1/user`) | Controller@Action | Validation / Request | Response Schema & Quirks |
|---|---|---|---|
| `GET /resetSecurity` *(+ V2)* | `UserController@resetSecurity` | — | `success("<new_subscribe_url>")` (regenerates `uuid` + `token`) |
| `GET /info` *(+ V2)* | `UserController@info` | — | `success({email, transfer_enable, last_login_at, created_at, banned, remind_expire, remind_traffic, expired_at, balance, commission_balance, plan_id, discount, commission_rate, telegram_id, uuid, avatar_url})` (`avatar_url = cdn.v2ex.com/gravatar/...`) |
| `POST /changePassword` | `UserController@changePassword` | `UserChangePassword` (`old_password`, `new_password: min:8`) | `success(true)`; revokes all other Sanctum tokens |
| `POST /update` | `UserController@update` | `UserUpdate` (`remind_expire: in:0,1`, `remind_traffic: in:0,1`) | `success(true)` |
| `GET /getSubscribe` | `UserController@getSubscribe` | Filtered by `user.subscribe.response` | `success({plan_id, token, expired_at, u, d, transfer_enable, email, uuid, device_limit, speed_limit, next_reset_at, plan [raw model!], subscribe_url, reset_day})` |
| `GET /getStat` | `UserController@getStat` | — | `success([pendingOrderCount, openTicketCount, invitedUserCount])` |
| `GET /checkLogin` | `UserController@checkLogin` | — | `success({is_login: bool, is_admin?: true})` |
| `POST /transfer` | `UserController@transfer` | `UserTransfer` (`transfer_amount: req\|int\|min:1`, cents) | `success(true)` (moves `commission_balance -> balance` under row lock) |
| `POST /getQuickLoginUrl` | `UserController@getQuickLoginUrl` | Optional `redirect` | `success("<url>")` (60s `TEMP_TOKEN`) |
| `GET /getActiveSession` | `UserController@getActiveSession` | — | `success(PersonalAccessToken[])` |
| `POST /removeActiveSession` | `UserController@removeActiveSession` | `session_id` | `success(true)` |
| `POST /order/save` | `OrderController@save` | `OrderSave` (`plan_id`, `period` legacy keys) + optional `coupon_code` | `success("<trade_no>")` |
| `POST /order/checkout` | `OrderController@checkout` | `trade_no`, `method` (payment id), optional `token` | Raw `{"type": -1\|0\|1, "data": true\|url}` (rejects `total_amount < 0` with 400) |
| `GET /order/check` | `OrderController@check` | Query `trade_no` | `success(int status)` (`0..4`) |
| `GET /order/detail` | `OrderController@detail` | Query `trade_no: req\|string` | `success(OrderResource)` (+ `try_out_plan_id`, `surplus_orders`) |
| `GET /order/fetch` | `OrderController@fetch` | Query `status: nullable\|int\|in:0,1,2,3` | `success(OrderResource[])` |
| `GET /order/getPaymentMethod` | `OrderController@getPaymentMethod` | — | `success([{id, name, payment, icon, handling_fee_fixed, handling_fee_percent}])` |
| `POST /order/cancel` | `OrderController@cancel` | `trade_no` (422 if empty) | `success(true)` (refunds `balance_amount`) |
| `GET /plan/fetch` | `PlanController@fetch` | Optional `id` | `success(PlanResource \| PlanResource[])` |
| `POST /coupon/check` | `CouponController@check` | `code`, optional `plan_id`, `period` | `success(CouponResource)` |
| `GET /server/fetch` | `ServerController@fetch` | `If-None-Match` ETag | `304` OR raw `{"data": NodeResource[]}` + `ETag` |
| `GET /stat/getTrafficLog` | `StatController@getTrafficLog` | — (current month only) | `success(TrafficLogResource[])` |
| `GET /notice/fetch` | `NoticeController@fetch` | Query `current` (fixed `pageSize=5`) | Raw `{"data": Notice[], "total": int}` |
| `GET /comm/config` | `CommController@config` | — | `success({is_telegram, telegram_discuss_link, stripe_pk, withdraw_methods, withdraw_close, currency, currency_symbol, commission_distribution_enable, commission_distribution_l1..l3})` |
| `POST /comm/getStripePublicKey` | `CommController@getStripePublicKey` | `id` (`payment='StripeCredit'`) | `success(stripe_pk_live)` |
| `GET /telegram/getBotInfo` | `TelegramController@getBotInfo` | — | `success({username})` |
| `GET /invite/save` | `InviteController@save` | — | `success(true)` (checks `invite_gen_limit`) |
| `GET /invite/fetch` | `InviteController@fetch` | — | `success({codes: InviteCodeResource[], stat: [invited, validSum, uncheckSum, rate, balance]})` |
| `GET /invite/details` | `InviteController@details` | `current`, `page_size` (min 10) | Raw `{"data": ComissionLogResource[], "total": int}` |
| `GET /knowledge/fetch` | `KnowledgeController@fetch` | `id`, `language`, `keyword` | `success(KnowledgeResource \| Record<category, KnowledgeResource[]>)` (replaces `<!--access start-->...<!--access end-->` & `{{...}}` vars) |
| `GET /knowledge/getCategory` | `KnowledgeController@getCategory` | **BROKEN ROUTE (500)** | Method does not exist on controller! |
| `GET /ticket/fetch` | `TicketController@fetch` | Optional `id` | `success(TicketResource[] \| TicketResource)` *(bug: 500 on missing `id`)* |
| `POST /ticket/save` | `TicketController@save` | `TicketSave` (`subject`, `level: in:0,1,2`, `message`) | `success(true)` (max 1 open ticket per user) |
| `POST /ticket/reply` | `TicketController@reply` | `id`, `message` | `success(true)` (enforces `ticket_must_wait_reply`) |
| `POST /ticket/close` | `TicketController@close` | `id` | `success(true)` |
| `POST /ticket/withdraw` | `TicketController@withdraw` | `TicketWithdraw` (`withdraw_method`, `withdraw_account`) | `success(true)` (creates level-2 ticket; checks `withdraw_close_enable`, whitelist, `commission_withdraw_limit`) |
| `POST /gift-card/check` | `GiftCardController@check` | `code` *(empty FormRequest rules!)* | `success({code_info, reward_preview, can_redeem, reason})` |
| `POST /gift-card/redeem` | `GiftCardController@redeem` | `GiftCardRedeemRequest` (`code: req\|str\|8..32`) | `success({message, rewards, invite_rewards, template_name})` |
| `GET /gift-card/history` | `GiftCardController@history` | `page`, `per_page` (`1..100`) | Raw `{"data": [...], "pagination": {...}}` (masks code after 8 chars) |
| `GET /gift-card/detail` | `GiftCardController@detail` | `id: req\|int\|exists` | `success({...})` (masks `invite_user.email`) |
| `GET /gift-card/types` | `GiftCardController@types` | — | `success({types: {"1":"通用礼品卡","2":"套餐礼品卡","3":"盲盒礼品卡"}})` |

### 3.4 Admin Console Routes (`/api/v2/{secure_path}/*`, middleware `api, admin, log`)

| Group | Method & Subpath | Controller@Action | Validation / Key Behavior | Response Envelope |
|---|---|---|---|---|
| **Config** | `GET /config/fetch` | `ConfigController@fetch` | Optional `key` (`invite\|site\|subscribe\|frontend\|server\|email\|telegram\|app\|safe\|subscribe_template`) | `success(mappings)` |
| | `POST /config/save` | `ConfigController@save` | `ConfigSave` (106 keys); `subscribe_template_*` writes `v2_subscribe_templates`; `frontend_theme` calls `ThemeService::switch` | `success(true)` |
| | `GET /config/getEmailTemplate` | `ConfigController@getEmailTemplate` | Scans `resources/views/mail/*` | `success(string[])` |
| | `GET /config/getThemeTemplate` | `ConfigController@getThemeTemplate` | Scans `public/theme/*` | `success(string[])` |
| | `POST /config/setTelegramWebhook` | `ConfigController@setTelegramWebhook` | Optional `telegram_bot_token` | `success({success, webhook_url, webhook_base_url})` |
| | `POST /config/testSendMail` | `ConfigController@testSendMail` | Sends `notify` to admin email | Raw `{"data": $mailLog}` |
| **Mail Tpl** | `GET /mail/template/list` | `MailTemplateController@list` | — | `success([{name, label, customized, subject, updated_at}])` |
| | `GET /mail/template/get` | `MailTemplateController@get` | `name` in 5 templates | `success({name, label, required_vars, optional_vars, customized, subject, content})` |
| | `POST /mail/template/save` | `MailTemplateController@save` | `name`, `subject`, `content` (checks required `{{vars}}`, clears cache) | `success(true)` |
| | `POST /mail/template/reset` | `MailTemplateController@reset` | `name` (deletes DB row + cache) | `success(true)` |
| | `POST /mail/template/test` | `MailTemplateController@test` | `name`, optional `email` | `success(true)` |
| **Plan** | `GET /plan/fetch` | `PlanController@fetch` | With `group`, `users_count`, `active_users_count` | `success(Plan[])` (yuan `prices`) |
| | `POST /plan/save` | `PlanController@save` | `PlanSave` (custom 422); optional `id` & `force_update` (bulk updates users' group/transfer/speed/device) | `success(true)` |
| | `POST /plan/drop` | `PlanController@drop` | `id` (blocks if orders/users exist) | `success(bool)` |
| | `POST /plan/update` | `PlanController@update` | `id`, `show`, `renew`, `sell` | `success(true)` |
| | `POST /plan/sort` | `PlanController@sort` | `ids: req\|array` | `success(true)` |
| **Order** | `ANY /order/fetch` | `OrderController@fetch` | `current`, `pageSize`, `is_commission`, `filter`, `sort`; converts `period` to legacy | `paginate(Order[])` |
| | `POST /order/detail` | `OrderController@detail` | `id` (eager loads user, plan, commission_log, invite_user, surplus_orders) | `success(Order)` |
| | `POST /order/update` | `OrderController@update` | `OrderUpdate`, `trade_no` (only updates `commission_status`) | `success(true)` |
| | `POST /order/assign` | `OrderController@assign` | `OrderAssign` (`plan_id`, norm `email`, `total_amount` cents, legacy `period`) | `success(trade_no)` |
| | `POST /order/paid` | `OrderController@paid` | `trade_no` (pending only -> `manual_operation` + sync `open()`) | `success(true)` |
| | `POST /order/cancel` | `OrderController@cancel` | `trade_no` (pending only) | `success(true)` |
| **User** | `ANY /user/fetch` | `UserController@fetch` | `QueryOperators` (`filter`, `sort`, dot-relations); **divides `balance`/`commission_balance` by 100!** | `paginate(User[])` |
| | `GET /user/getUserInfoById` | `UserController@getUserInfoById` | `id` (raw cents — NOT divided by 100!) | `success(User)` |
| | `POST /user/update` | `UserController@update` | `Admin\UserUpdate` (**multiplies `balance`/`commission_balance` ×100; clears `invite_user_id` if `invite_user_email` omitted!**) | `success(true)` |
| | `POST /user/generate` | `UserController@generate` | `Admin\UserGenerate`, optional `download_csv` | `success(true)` / CSV stream / raw `{code:0, message, data}` |
| | `POST /user/dumpCSV` | `UserController@dumpCSV` | Bulk scope (`scope`, `user_ids`, `filter`, `sort`) | Streamed UTF-8 BOM CSV |
| | `POST /user/sendMail` | `UserController@sendMail` | `UserSendMail` + bulk scope -> `send_email_mass` queue | `success(true)` |
| | `POST /user/ban` | `UserController@ban` | Bulk scope -> `banned=1` + revoke all Sanctum tokens | `success(true)` |
| | `POST /user/resetSecret` | `UserController@resetSecret` | `id` -> new `token` + `uuid` | `success(bool)` |
| | `POST /user/setInviteUser` | `UserController@setInviteUser` | `id`, `invite_user_id` (cycle detection) | `success(true)` |
| | `POST /user/destroy` | `UserController@destroy` | `id` -> deletes orders, codes, stat, tickets, user | `success(true)` |
| **Coupon** | `ANY /coupon/fetch` | `CouponController@fetch` | `current`, `pageSize`, `filter`, `sort` | `paginate(Coupon[])` |
| | `POST /coupon/generate` | `CouponController@generate` | `CouponGenerate`; if `generate_count` -> **echoes raw CSV!** | `success(true)` or echoed CSV |
| | `POST /coupon/update` | `CouponController@update` | `id`, `show` *(bug: missing `return` -> empty 200)* | Empty 200 / 500 |
| | `POST /coupon/show` / `drop` | `CouponController@{show,drop}` | `id` | `success(true)` |
| **GiftCard** | `ANY /gift-card/templates` | `GiftCardController@templates` | `type`, `status`, `page`, `per_page` *(bug: discards mapped counts)* | `paginate(Template[])` |
| | `POST /gift-card/{create,update,delete}-template` | `GiftCardController@*Template` | Name/type/rewards/conditions/limits/special_config/theme_color | `success(Template \| true)` |
| | `POST /gift-card/generate-codes` | `GiftCardController@generateCodes` | `template_id`, `count` (`1..10000`), `prefix`, `expires_hours`, `max_usage`, `download_csv` | `success({batch_id, count, message})` or CSV stream |
| | `ANY /gift-card/codes` | `GiftCardController@codes` | `template_id`, `batch_id`, `status`, `page`, `per_page` *(bug: leaks full `user`)* | `paginate(Code[])` |
| | `POST /gift-card/{toggle,update,delete}-code` | `GiftCardController@*Code` | `id`, `action` (`disable\|enable`) / `expires_at` / `max_usage` / `status` | `success(...)` |
| | `GET /gift-card/export-codes` | `GiftCardController@exportCodes` | `batch_id` | Raw `text/plain` attachment |
| | `ANY /gift-card/usages` | `GiftCardController@usages` | `template_id`, `user_id`, `page`, `per_page` | `paginate(Usage[])` |
| | `ANY /gift-card/statistics` | `GiftCardController@statistics` | `start_date`, `end_date` | `success({total_stats, daily_usages, type_stats})` |
| | `GET /gift-card/types` | `GiftCardController@types` | — | `success({"1":...,"2":...,"3":...})` |
| **Knowledge** | `GET /knowledge/{fetch,getCategory}` | `KnowledgeController@*` | Optional `id` *(bug: 500 if missing)* | `success(...)` |
| | `POST /knowledge/{save,show,drop,sort}` | `KnowledgeController@*` | `KnowledgeSave` / `id` / `ids` | `success(true)` |
| **Notice** | `GET /notice/fetch`, `POST /notice/{save,show,drop,sort}` | `NoticeController@*` | `NoticeSave` / `id` / `ids` (`POST /notice/update` is **BROKEN 500**!) | `success(Notice[] \| true)` |
| **Ticket** | `ANY /ticket/fetch` | `TicketController@fetch` | Single (`id`) or list (`status`, `reply_status[]`, `email`, `filter`, `sort`) | Single: `success(...)`; List: raw `{"data", "total"}` |
| | `POST /ticket/{reply,close}` | `TicketController@{reply,close}` | `id`, `message` | `success(true)` |
| **Payment** | `GET /payment/{fetch,getPaymentMethods}` | `PaymentController@*` | Exposes `config` + `notify_url` | `success(...)` |
| | `POST /payment/{getPaymentForm,save,show,drop,sort}` | `PaymentController@*` | Requires `app_url` on `save`; creates 8-char `uuid` | `success(...)` |
| **Plugin** | `GET /plugin/{types,getPlugins,config}` | `PluginController@*` | Optional `type` / `code` | Raw `{"data": ...}` |
| | `POST /plugin/{upload,delete,install,uninstall,enable,disable,config,upgrade}` | `PluginController@*` | ZIP <=10MB or `code` | Raw `{"message": "..."}` (403 on core delete) |
| **Theme** | `GET /theme/getThemes`, `POST /theme/{upload,delete,saveThemeConfig,getThemeConfig}` | `ThemeController@*` | ZIP <=10MB; protects `Xboard`/`v2board` | `success(...)` |
| **Stat** | `GET /stat/{getOverride,getStats}` | `StatController@*` | Live KPI overview (snake_case vs camelCase + growth %) | Raw `{"data": {...}}` |
| | `GET /stat/{getServerLastRank,getServerYesterdayRank}` | `StatController@*` | Top server traffic *(bug: `withSum` unfiltered by date)* | `success([...])` |
| | `GET /stat/getOrder` | `StatController@getOrder` | `start_date`, `end_date`, `type` | Raw `{"code":0, "message":"success", "data":{list, summary}}` |
| | `ANY /stat/getStatUser` | `StatController@getStatUser` | `user_id`, `pageSize`, `page` | Raw `{"data", "total"}` |
| | `GET /stat/getTrafficRank` | `StatController@getTrafficRank` | `type: node\|user`, `start_time`, `end_time` | Raw `{"timestamp", "data": [...]}` |
| | `GET /stat/getStatRecord` | `StatController@getStatRecord` | `type` *(bug: startAt/endAt never set)* | Raw `{"data": ...}` |
| | `GET /stat/getRanking` | `StatController@getRanking` | **BROKEN ROUTE (500)** | Method does not exist! |
| **System** | `GET /system/{getSystemStatus,getQueueStats,getQueueWorkload,getQueueMasters,getHorizonFailedJobs}` | `SystemController@*` / Horizon | Schedule heartbeat (120s), Horizon stats/masters/failed jobs | `success(...)` (Horizon raw / `{data,total,current,page_size}`) |
| | `ANY /system/getAuditLog` | `SystemController@getAuditLog` | `current`, `page_size`, `action`, `admin_id`, `keyword` | Raw `{"data": AdminAuditLog[], "total": int}` |
| **TrafficReset** | `GET /traffic-reset/{logs,stats,user/{userId}/history}` | `TrafficResetController@*` | Filters (`user_id`, `user_email`, `reset_type`, `trigger_source`, dates) | Raw `{"data", "pagination"?}` |
| | `POST /traffic-reset/reset-user` | `TrafficResetController@resetUser` | `user_id`, `reason` *(metadata dropped by service)* | Raw `{"message", "data"}` |
| **Server** | `GET /server/group/fetch`, `POST /server/group/{save,drop}` | `Server\GroupController@*` | Checks usage in servers/plans/users on drop | `success(...)` |
| | `GET /server/route/fetch`, `POST /server/route/{save,drop}` | `Server\RouteController@*` | `action: block\|direct\|dns\|proxy` | `fetch`/`drop`: raw `{"data"}`; `save`: `success(true)` |
| | `GET /server/manage/{getNodes,generateEchKey}`, `POST /server/manage/{save,update,drop,copy,sort,batchDelete,batchUpdate,resetTraffic,batchResetTraffic}` | `Server\ManageController@*` | `ServerSave` (11 protocols); X25519 ECH keygen | `success(...)` |
| | `GET /server/machine/{fetch,getToken,installCommand,nodes,history}`, `POST /server/machine/{save,drop,resetToken}` | `Server\MachineController@*` | Full VPS machine CRUD + 24h load history | `success(...)` |
| *(Commented)* | `GET /update/check`, `POST /update/execute` | `UpdateController@*` | Commented out in `V2/AdminRoute.php` | `success(...)` |

---

## 4. Subscription Engine & All 11 Client Protocol Serializers

### 4.1 Subscription Execution Pipeline (`V1\Client\ClientController`)
1. **Token Auth (`Middleware\Client`)**: Route param `{token}` or query `?token=` validated against `/\A[a-f0-9]{32}\z/i` and `User::where('token', $token)`.
2. **Subscribe URL Generation (`Helper::getSubscribeUrl`)**: Picks random comma-separated base from `admin_setting('subscribe_url')` (fallback `url()`), expands `[min-max]` (random int) and `[uuid]` (v4 UUID), appends `/{subscribe_path}/{token}`, filters via `subscribe.url`.
3. **Hook**: `client.subscribe.before`.
4. **Availability Check (`UserService::isAvailable`)**: `!$banned && $transfer_enable && ($expired_at > time() || $expired_at === NULL)`. Note: does **NOT** reject traffic-exhausted users (`u + d >= transfer_enable`); if unavailable, fires `client.subscribe.unavailable` and returns HTTP `403` empty `text/plain`.
5. **Server Fetch (`ServerService::getAvailableServers`)**:
   - `WHERE JSON_CONTAINS(group_ids, '"<user.group_id>"') AND show = 1 AND (transfer_enable IS NULL OR transfer_enable = 0 OR u + d < transfer_enable) ORDER BY sort ASC`.
   - Port hopping: if `port` contains `-`, preserves range in `$server->ports` and sets `$server->port = Helper::randomPort($port)`.
   - Sets `$server->password = $server->generateServerPassword($user)` (for SS2022: `"{base64(substr(md5(parent_or_self.created_at), 0, serverKeySize))}:{base64(substr(user.uuid, 0, userKeySize))}"` where sizes are `16/16` for `2022-blake3-aes-128-gcm` and `32/32` for `2022-blake3-aes-256-gcm` & `2022-blake3-chacha20-poly1305`; otherwise `$user->uuid`).
   - Sets `$server->rate = $server->getCurrentRate()` (first matching `rate_time_ranges` `[start, end]` inclusive in app timezone if `rate_time_enable`, else base `rate`).
   - Filtered by `client.subscribe.servers`.
6. **Client & Version Detection (`ClientController::getClientInfo`)**:
   - `$flag = strtolower($request->input('flag') ?? $request->header('User-Agent', ''))`.
   - Parses name & semver via `/([a-zA-Z0-9\-_]+)[\/\s]+(v?[0-9]+(?:\.[0-9]+){0,2})/`, falling back to longest-registered-flag substring match + `/\/v?(\d+(?:\.\d+){0,2})/`.
   - **Priority Resolution (`ProtocolManager::matchProtocolClassName`)**: iterates `array_reverse(glob(app/Protocols/*.php))` with `stripos`:
     1. `Surge` (`['surge']`)
     2. `Surfboard` (`['surfboard']`)
     3. `Stash` (`['stash']`)
     4. `SingBox` (`['sing-box', 'hiddify', 'sfm']`)
     5. `Shadowsocks` (`['shadowsocks']`)
     6. `Shadowrocket` (`['shadowrocket']`)
     7. `QuantumultX` (`['quantumult%20x', 'quantumult-x']`)
     8. `Loon` (`['loon']`)
     9. `General` (`['general', 'v2rayn', 'v2rayng', 'passwall', 'ssrplus', 'sagernet']`)
     10. `ClashMeta` (`['meta', 'verge', 'flclash', 'nekobox', 'clashmetaforandroid']`)
     11. `Clash` (`['clash']`)
     12. Default fallback: `General`.
7. **Query Filtering (`types` & `filter`)**:
   - `types`: split on `/[|,｜]+/`, intersected with `Server::VALID_TYPES` (or `'all'`/blank -> all). *(Bug: unknown `?types=xxx` produces empty array, which is falsy so filtering is skipped!)*
   - `filter`: silently ignored if `mb_strlen > 20`; splits on `/[|,｜]+/`, matches case-insensitive substring on `name` OR loose match in `tags`.
8. **Fake Info Nodes (`setSubscribeInfoToServers`)**:
   - Requires at least 1 surviving real server (`$servers[0]`); clones `$servers[0]` and unshifts:
     - Always (if any filtered out): `"过滤掉{N}条线路"`.
     - If `show_info_to_server_enable=1`: `"套餐到期：{Y-m-d|长期有效}"`, `"距离下次重置剩余：{resetDay} 天"` (if `resetDay > 0`), `"剩余流量：{Helper::trafficConvert(...)}"`.
   - Resulting top order: Remaining Traffic -> Next Reset Days -> Expiry Date -> Filtered Count -> Real Nodes.
9. **Protocol Prefix (`show_protocol_to_server_enable`)**: Prepends `[Hy]` / `[Hy2]` / `[vless]` / `[ss]` / `[vmess]` / `[trojan]` / `[tuic]` / `[socks]` / `[anytls]` (also applied to fake nodes since they clone `$servers[0]`). `http`, `mieru`, `naive` have no prefix entry.
10. **Protocol Compatibility Filter (`AbstractProtocol`)**: Filters by `$allowedProtocols`, then `$protocolRequirements` (`*` then `$clientName`), then `HookManager::filter('protocol.servers.filtered', ...)`.
    - *(Upstream bugs: `base_version` is skipped in `checkRequirements()`, and boolean fields like `ech.enabled` are skipped because non-string/non-int values `continue`!)*

### 4.2 Subscribe Templates (`v2_subscribe_templates`) & Response Headers

- Stored in `v2_subscribe_templates` (cached in Redis `subscribe_template:{name}` for 3600s), seeded from `resources/rules/default.*`:
  - `singbox`, `clash`, `clashmeta`, `stash`, `surge`, `surfboard`.
- **Clash / ClashMeta / Stash template substitution**: merges proxies into `proxies`; for each `proxy-groups[*].proxies`, if any entry is a valid PCRE regex (`preg_match($src, '') !== false`), filters matching proxy names, otherwise appends all proxy names; removes empty groups; prepends `"DOMAIN,{Host},DIRECT"` to `rules`; replaces `$app_name` with `admin_setting('app_name', 'XBoard')`.
- **SingBox template substitution**: processes `include`, `exclude`, `fallback` on `urltest`/`selector` outbounds (supporting delimited PCRE or bare regex wrapped as `~...~ui`), then runs `adaptConfigForVersion()` across Sing-box `<1.10.0` (`tun.address` -> `inet4_address`/`inet6_address`), `<1.11.0` (`action: hijack-dns|reject` -> legacy `dns-out`/`block` outbounds + `endpoint_independent_nat` + `sniff_override_destination`), `<1.12.0` (`dns.servers` `type`+`server` -> legacy `address`), and `>=1.13.0` (removes `block`/`dns` outbounds -> `action: reject|hijack-dns`).
- **Surge / Surfboard template substitution**: replaces `$subs_link`, `$subs_domain`, `$proxies`, `$proxy_group`, `$subscribe_info`.

#### Client Response Headers Matrix (None emit ETag)
| Format | `Content-Type` | `Subscription-Userinfo` | `Profile-Update-Interval` | `Content-Disposition` / Other Headers |
|---|---|---|---|---|
| `Clash` | `text/yaml` | `upload=u; download=d; total=T; expire=E` | `24` | `attachment;filename*=UTF-8''{appName}`, `profile-web-page-url: {app_url}` |
| `ClashMeta` / `Stash` | `text/yaml` | `upload=u; download=d; total=T; expire=E` | `24` | `attachment;filename*=UTF-8''{appName}` |
| `SingBox` | `application/json` | `upload=u; download=d; total=T; expire=E` | `24` | `profile-title: base64:{base64(appName)}` |
| `General` | `text/plain` (Base64 CRLF) | `upload=u; download=d; total=T; expire=E` | — | — |
| `Loon` | `text/plain` (Plain CRLF) | `Subscription-Userinfo: ...` | — | — |
| `QuantumultX` | `text/plain` (Base64 CRLF) | `upload=u; download=d; total=T; expire=E` | — | — |
| `Shadowrocket` | `text/plain` (Base64 CRLF) | *(inline `STATUS=🚀↑:...` line)* | — | — |
| `Shadowsocks` (SIP008) | `application/json` | *(JSON `bytes_used`, `bytes_remaining`)* | — | — |
| `Surfboard` | default `text/html` (INI) | *(inline `[Panel]`)* | — | `attachment;filename*=UTF-8''{appName}.conf` |
| `Surge` | `application/octet-stream` (INI) | *(inline `[Panel]`)* | — | `attachment;filename*=UTF-8''{appName}.conf` |

### 4.3 Protocol Serialization Matrix (11 Clients × 11 Server Types)

*(Note: `naive` is in `Server::VALID_TYPES` and `/config`, but NO client protocol class currently serializes `naive`!)*

| Client | SS | VMess | VLESS | Trojan | Hy1 | Hy2 | TUIC | AnyTLS | Socks | HTTP | Mieru |
|---|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|
| **Clash** | AEAD-4 | tcp/http/ws/grpc | — | tcp/ws/grpc | — | — | — | — | Yes | Yes | — |
| **ClashMeta** | All + plugins (`obfs`, `v2ray-plugin`, `shadow-tls`, `restls`) | tcp/http/ws/grpc/h2/httpupgrade + ECH/uTLS/smux | tcp/http/ws/grpc/h2/httpupgrade/xhttp + TLS/Reality/ECH/uTLS/smux/encryption | tcp/ws/grpc/httpupgrade + TLS/Reality/ECH/uTLS/smux | Yes (`auth_str`, `obfs`) | Yes (`password`, `ports`, `hop-interval`, `obfs`) | v4/v5 | Yes + ECH | Yes | Yes | Yes (`port-range`) |
| **SingBox** | All + plugin | tcp/http/ws/grpc/h2/httpupgrade/quic + TLS/uTLS/ECH/mux | tcp/http/ws/grpc/quic/httpupgrade (`h2` skipped by guard; no `encryption`) + TLS/Reality/uTLS/ECH/mux | All transports + TLS/Reality/uTLS/ECH/mux | Yes | Yes (`server_ports` `:` & `hop_interval` on >=1.11) + ECH | v4/v5 + ECH | Yes (`alpn:['h3']`) + ECH | v5 (`udp_over_tcp`; no TLS) | Yes + TLS/ECH | — |
| **Stash** | All + obfs/v2ray | tcp/http/ws/grpc/h2 | tcp/http/ws/grpc/h2 + TLS/Reality (`flow` only on Reality!) | tcp/http/ws/grpc (Reality blocked by `*` rule) | Yes | Yes (`auth`, `ports`) | v4/v5 | Yes | Yes | Yes | — |
| **General** | `ss://` (SIP003 plugin) | `vmess://` JSON (tcp/ws/grpc/h2/httpupgrade/xhttp + fp) | `vless://` (ws/grpc/h2/kcp/httpupgrade/xhttp + TLS/Reality/encryption/flow/fp) | `trojan://` (ws/grpc/h2/httpupgrade/xhttp + TLS/Reality/fp) | `hysteria://` | `hysteria2://` (`mport`) | `tuic://uuid:pass` | `anytls://` | `socks://` | `http://` | — |
| **Shadowrocket** | `ss://` (`obfs`->`obfs-local`) | `vmess://` (`tfo=1`, tcp/ws/grpc/h2/httpupgrade/xhttp) | `vless://` (`xtls=0\|1\|2`, tcp/ws/grpc/kcp/h2/httpupgrade/xhttp + TLS/Reality) | `trojan://` (ws via obfs-local/grpc/h2/httpupgrade/xhttp + Reality) | `hysteria://` (`mport`, unencoded `#name`) | `hysteria2://` (`mport`, `keepalive`, unencoded `#name`) | `tuic://` v4/v5 | `anytls://` | `socks://` | — | — |
| **Loon** | All (`obfs` plugin) | tcp/http/ws/grpc/h2/httpupgrade | tcp/ws/grpc/h2/httpupgrade + Reality | tcp/ws/grpc/h2/httpupgrade (Reality blocked) | — | Yes (v2 only) | — | Yes | — | — | — |
| **QuantumultX** | All (`obfs`) | tcp/http/ws + TLS | tcp/http/ws + TLS/Reality + `vless-flow` | tcp/http/ws + TLS/Reality | — | — | — | Yes | Yes | Yes | — |
| **Surge** | AEAD-4 + 2 SS2022 (no chacha20-2022) | tcp/ws + TLS | — | TLS | — | Yes (v2 only) | — | Yes | `socks5`/`socks5-tls` | `http`/`https` | — |
| **Surfboard** | AEAD-4 + all 3 SS2022 | tcp/ws + TLS | — | TLS | — | — | — | Yes | — | — | — |
| **Shadowsocks** | AEAD-4 SIP008 JSON | — | — | — | — | — | — | — | — | — | — |

Key shared transforms:
- `Helper::getTlsFingerprint($utls)`: if `$utls` is array/object and `enabled`, returns `fingerprint` (or random from `['chrome','firefox','safari','ios','edge','qq']` when `'random'`); returns `null` if disabled.
- `Helper::toMihomoEchConfig($config)`: strips `-----BEGIN/END ECH CONFIGS-----` PEM wrapper & whitespace for ClashMeta `ech-opts.config`; SingBox wraps raw string in `tls.ech.config: [$config]`.

---

## 5. Node Backend Protocol (V1/V2 HTTP, Machine API, Device Limit & WebSocket Sync)

### 5.1 Backend HTTP Endpoints & Auth
| Version | Prefix | Endpoints | Auth Middleware |
|---|---|---|---|
| V1 UniProxy | `/api/v1/server/UniProxy` | `GET config`, `GET user`, `POST push`, `POST alive`, `GET alivelist`, `POST status` | `server` (`token` === `server_token`, `node_id`, optional `node_type`) |
| V1 Legacy Tidalab | `/api/v1/server/ShadowsocksTidalab` | `GET user`, `POST submit` | `server:shadowsocks` *(bug: reads `$server->cipher` -> `null`!)* |
| V1 Legacy Tidalab | `/api/v1/server/TrojanTidalab` | `GET config`, `GET user`, `POST submit` | `server:trojan` |
| V2 Unified Server | `/api/v2/server` | `GET\|POST handshake`, `POST report`, `GET config`, `GET user`, `POST push`, `POST alive`, `GET alivelist`, `POST status` | `server.v2` (single-node `token`+`node_id` OR machine `machine_id`+`token`+`node_id`; ignores `node_type`) |
| V2 Machine | `/api/v2/server/machine` | `POST nodes`, `POST status` | Inline `authenticateMachine` (`machine_id` + `token` on active `ServerMachine`, else 403) |

- Node lookup (`ServerService::getServer($id, $type)`): prefers `code = $id` over `id = $id` (`ORDER BY CASE WHEN code = ? THEN 0 ELSE 1 END`) for V2Board legacy node ID compatibility. Machine mode strictly matches `Server::where('id', $nodeId)->where('machine_id', $machine->id)->where('enabled', true)`.

### 5.2 V2 Handshake & Combined Report
- **`GET|POST /api/v2/server/handshake`**: Returns `{"websocket": {"enabled": true, "ws_url": "..."}}` iff `server_ws_enable=1` AND `Cache::has('ws_server:heartbeat')` (`ws_url` defaults to `ws(s)://{Host}/ws`); otherwise `{"websocket": {"enabled": false}}`.
- **`POST /api/v2/server/report`**: Single-call telemetry combining `touchNode()`, optional `traffic` (`{uid: [u, d]}`), `alive` (`{uid: [ip...]}`), `online` (`{uid: connCount}`), `status` (`{cpu, mem, swap, disk, kernel_status}`), and `metrics` (`{uptime, goroutines, active_connections, total_connections, total_users, active_users, inbound_speed, outbound_speed, cpu_per_core, load, speed_limiter, gc, api, ws, limits, kernel_status}`). Returns `{"data": true}`.

### 5.3 Exact `/config` JSON Schema (All 11 Protocol Types)
ETag: `sha1(json_encode($response))`; returns `304` if `If-None-Match` contains `$eTag`.

Base fields on every type: `protocol`, `listen_ip: "0.0.0.0"`, `server_port: (int)`, `network`, `networkSettings` (`?: null`).

| Type | Protocol-Specific Fields |
|---|---|
| `shadowsocks` | `cipher`, `plugin`, `plugin_opts`, `server_key` (`getServerKey(created_at, 16)` for `aes-128-gcm`, `32` for `aes-256-gcm`, `null` for others — *upstream omits `2022-blake3-chacha20-poly1305`!*) |
| `vmess` | `tls` (int), `tls_settings`, `multiplex` |
| `trojan` | `host`, `server_name`, `multiplex`, `tls` (int), `tls_settings` (`reality_settings` if `tls==2` else `tls_settings`) |
| `vless` | `tls` (int), `flow`, `decryption` (`encryption.decryption` if `encryption.enabled` else `null`), `tls_settings` (`reality_settings` if `tls==2` else `tls_settings`), `multiplex` |
| `hysteria` | `version`, `host`, `server_name`, `tls_settings` (`protocol_settings.tls`), `up_mbps`, `down_mbps`; **v1**: `obfs` (`obfs.password`); **v2**: `obfs` (`obfs.open ? obfs.type : null`), `obfs-password` |
| `tuic` | `version`, `server_name`, `congestion_control`, `tls_settings`, `auth_timeout: "3s"`, `zero_rtt_handshake: false`, `heartbeat: "3s"` |
| `anytls` | `server_name`, `tls_settings`, `padding_scheme` |
| `socks` / `naive` / `http` | `tls` (int), `tls_settings` |
| `mieru` | `transport` (`TCP`\|`UDP`), `traffic_pattern` |

Optional top-level additions: `routes` (`ServerRoute` list), `custom_outbounds`, `custom_routes`, `cert_config` (normalizes `mode` -> `cert_mode`, omitted if `cert_mode === 'none'`), and `base_config: {push_interval, pull_interval}` (HTTP `/config` only, NOT WS `sync.config`).

### 5.4 `/user` Format, `/push` Traffic Pipeline & `/alive` Device Limit
- **`GET /user`**: Calls `touchNode()`, selects `id, uuid, speed_limit, device_limit` from `v2_user` where `group_id IN ($node->group_ids)`, `u + d < transfer_enable`, `(expired_at >= time() OR expired_at IS NULL)`, `banned = 0`, filtered by `server.users.get`. Returns `{"users": [...]}` + `ETag` / `304`.
- **`POST /push`**: Body `{uid: [u, d]}` -> updates `SERVER_{TYPE}_ONLINE_USER_{id}` and `SERVER_{TYPE}_LAST_PUSH_AT_{id}` (3600s), resolves `$node->getCurrentRate()`, fires `traffic.process.before` / `traffic.before_process`, chunks by **1000** users and dispatches:
  1. `TrafficFetchJob` (`traffic_fetch`): increments `v2_user.{u, d}` by `raw * rate`, sets `t = time()`, `SADD traffic:pending_check ...$userIds`.
  2. `StatUserJob` (`stat`): upserts `v2_stat_user` (`user_id, server_rate, record_at, record_type='d'`) with **rate-multiplied** bytes.
  3. `StatServerJob` (`stat`): upserts `v2_stat_server` with **raw unscaled** bytes AND increments `v2_server.{u, d}` (enforcing node traffic cap).
- **Online Device Limit (`DeviceStateService`)**:
  - Redis Hash `user_devices:{userId}` (TTL **300s**): fields `"{nodeId}:{normalizedIp}" => unixTimestamp` (strips `:port` from IPv4/IPv6).
  - Global cross-node IP deduplication: same IP across multiple nodes counts as **1 device**.
  - `POST /alive`: replaces node's IP fields per reported user, immediately updates `v2_user.{online_count, last_online_at}` *(DB throttle commented out in upstream!)*.
  - `GET /alivelist`: returns `{"alive": {uid: count}}` for users with `device_limit > 0` and `count > 0`.
  - Cron `cleanup:online-status` (every 5m) resets `v2_user.online_count = 0` when `last_online_at < -10m`.

### 5.5 Workerman WebSocket Real-Time Protocol (`php artisan ws-server`)
- Single-process Workerman daemon (`0.0.0.0:8076`).
- **Timers**: 10s `ws_server:heartbeat` (TTL 30s); 55s `{"event":"ping"}`; 10s drain `SPOP device:push_pending_nodes 100` -> `sync.devices`.
- **Auth on WS upgrade**: 10s timeout; accepts `?token=...&node_id=...` (`hash_equals` against `server_token`) OR `?token=...&machine_id=...` (active `ServerMachine`). Sets `node_ws_alive:{nodeId}` (86400s), clears stale node devices, sends `auth.success`, then pushes `sync.config` + `sync.users` for each node.
- **Wire envelope**: `{"event": "...", "data": {..., "node_id"?: int}, "timestamp": unix}`. Machine connections multiplex all enabled nodes over 1 socket (`node_id` injected on S->M and required on M->S except `pong`/`sync.nodes`).
- **Events**:
  - Server -> Node/Machine: `auth.success`, `error`, `ping`, `sync.config`, `sync.users`, `sync.user.delta` (`{action: "add"|"remove", users}`), `sync.devices` (`{users: {uid: [ip...]}}`), `sync.nodes` (`{nodes: [{id, type, name}]}`).
  - Node/Machine -> Server: `pong`, `node.status` (updates `LAST_CHECK_AT` + `METRICS`), `report.devices` (diffs node devices, sets `device:push_pending_nodes`), `request.devices` (immediate `sync.devices`).
- **Pub/Sub Bridge (`NodeSyncService` -> `NodeWorker`)**: Publishes JSON `{node_id|machine_id, event, data}` to Redis channel `{redis_prefix}node:push`. Triggered by `ServerObserver`, `ServerRouteObserver`, `UserObserver` -> `NodeUserSyncJob`, and `CheckTrafficExceeded` cron.

---

## 6. Core Business Logic Services

### 6.1 Order Lifecycle, Pricing Formulas, Surplus, Concurrency & Commissions (`OrderService`)

#### Order Constants & Period Months (`STR_TO_TIME`)
- **Statuses**: `0` Pending, `1` Processing, `2` Cancelled, `3` Completed, `4` Discounted (consumed by upgrade surplus).
- **Types**: `1` New Purchase, `2` Renewal, `3` Upgrade, `4` Reset Traffic.
- **Period Map**: `monthly` (`month_price`, 1 mo / 30d), `quarterly` (`quarter_price`, 3 mo / 90d), `half_yearly` (`half_year_price`, 6 mo / 180d), `yearly` (`year_price`, 12 mo / 365d), `two_yearly` (`two_year_price`, 24 mo / 730d), `three_yearly` (`three_year_price`, 36 mo / 1095d), `onetime` (`onetime_price`, `expired_at=NULL`), `reset_traffic` (`reset_price`).

#### Creation Pipeline (`OrderService::createFromRequest`)
1. `PlanService::validatePurchase($user, $period)` -> fires `order.create.before`.
2. `DB::transaction()` + `User::lockForUpdate()` -> rejects if user has any order in `status IN (0, 1)`.
3. Base amount: `(int) (optional($plan->prices)[$newPeriod] * 100)` (cents; `trade_no = Helper::generateOrderNo()`).
4. **Coupon** (`CouponService`, row-locked `lockForUpdate`): `type=1` fixed cents or `type=2` `total_amount * (value / 100)`, capped at `total_amount`; decrements `limit_use` (not restored on cancel!).
5. **VIP Discount**: `if ($user->discount) discount_amount += total_amount * (user.discount / 100)` (computed on gross `total_amount` before coupon!), then `total_amount -= discount_amount`. *(Uncapped bug: can go negative -> rejected at checkout with 400.)*
6. **Type Detection & Upgrade Surplus**:
   - `reset_traffic` -> `TYPE_RESET_TRAFFIC (4)`.
   - Different active plan (`plan_id !== null && order.plan_id !== user.plan_id && (expired_at > now || expired_at === null)`) -> requires `plan_change_enable=1`, sets `TYPE_UPGRADE (3)`. If `surplus_enable=1`:
     - **One-time plan (`expired_at === null`)**: uses latest completed `onetime` order (`paidTotal = total_amount + balance_amount`), `surplus_amount = (int) max(0, (paidTotal / transferGB) * remainingGB)`, `surplus_order_ids =` all completed non-reset orders.
     - **Periodic plan**: sums all completed periodic orders `orderAmountSum = SUM(total_amount + balance_amount + surplus_amount - surplus_credit)`, `orderMonthSum = SUM(STR_TO_TIME[period])`, `expiredAt = addMonths(MIN(created_at), orderMonthSum)`, `cycleRatio = max(0, expiredAt - now) / (expiredAt - firstOrderAt)`, `trafficRatio = max(0, planGB*orderMonthSum - usedGB) / (planGB*orderMonthSum)`; `ratio = (change_order_event_id == 1) ? min(cycleRatio, trafficRatio) : cycleRatio`; `surplus_amount = (int) max(0, orderAmountSum * ratio)`.
     - If `surplus_amount >= total_amount`: `surplus_credit = surplus_amount - total_amount`, `total_amount = 0`; else `total_amount -= surplus_amount`.
   - Same active plan -> `TYPE_RENEWAL (2)`. Else -> `TYPE_NEW_PURCHASE (1)`.
7. **User Balance Deduction**: if `user.balance > 0 && total_amount > 0`, deducts `min(user.balance, total_amount)` via locked `UserService::addBalance()`, recording `balance_amount`.
8. **Invite Commission Assignment**: skipped if `total_amount <= 0` (balance/coupon-covered orders yield **zero** commission!). Resolves inviter's `commission_type` (`0`=system `commission_first_time_enable`, `1`=every order, `2`=first valid order only). Rate = `inviter.commission_rate ?: invite_commission (10)`. `commission_balance = total_amount * (rate / 100)`.
9. Saves order, fires `order.create.after` & `order.after_create`.

#### Checkout, Payment Callback, Provisioning & Cancellation
- **Checkout (`V1\User\OrderController::checkout`)**:
  - Rejects `total_amount < 0` (HTTP 400).
  - If `total_amount <= 0`: calls `paid($order->trade_no)` synchronously -> returns `{"type": -1, "data": true}`.
  - Paid order: `handling_amount = (int) round(total_amount * (handling_fee_percent / 100) + handling_fee_fixed)`, passes `total_amount + handling_amount` to `PaymentService::pay()`.
- **Paid (`OrderService::paid`)**: Locks order in transaction, transitions `STATUS_PENDING (0) -> STATUS_PROCESSING (1)` idempotently, sets `paid_at` & `callback_no`, then dispatches `OrderHandleJob::dispatchSync($trade_no)`.
- **Open (`OrderService::open`)**:
  - Locks order ONLY when `status = STATUS_PROCESSING` (`lockCurrentOrderWhenStatus(1)`) -> idempotent against stale models.
  - Locks user; credits `surplus_credit` to `user.balance`; marks `surplus_order_ids` as `STATUS_DISCOUNTED (4)`.
  - Applies plan:
    - `onetime`: resets traffic (`SOURCE_ORDER`), sets `transfer_enable = plan.transfer_enable * 1073741824`, `plan_id`, `group_id`, `expired_at = NULL`.
    - `reset_traffic`: resets traffic (`SOURCE_ORDER`) only.
    - Periodic: on `TYPE_UPGRADE` sets base `expired_at = time()`; sets `transfer_enable`; resets traffic if migrating from `expired_at === NULL` OR `TYPE_NEW_PURCHASE`; extends `expired_at = Carbon::createFromTimestamp(max(now, expired_at))->addMonths(STR_TO_TIME[period])`; updates `plan_id`, `group_id`.
  - Sets `speed_limit`, `device_limit`, saves user (firing `UserObserver` -> recalculates `next_reset_at` & queues `NodeUserSyncJob`), sets order `STATUS_COMPLETED (3)`.
  - Post-tx: if matching `{new|renew|change}_order_event_id == 1`, calls `performReset()` *(note: double-resets on `TYPE_NEW_PURCHASE` when `new_order_event_id == 1`!)*; fires `order.open.after`.
- **Cancel (`OrderService::cancel`)**: Atomically locks `STATUS_PENDING`, sets `STATUS_CANCELLED (2)`, refunds `balance_amount` (coupon `limit_use` is NOT restored), fires `order.cancel.{before,after}`. Auto-cancelled after **2 hours** (`7200s`) by `check:order` -> `OrderHandleJob`.
- **3-Tier Commission Payout (`check:commission`)**:
  - `autoCheck`: if `commission_auto_check_enable=1`, transitions `commission_status 0 -> 1` on completed orders with `updated_at <= -3 days`.
  - `autoPayCommission`: distributes `commission_status=1` across up to 3 inviter ancestors (`[l1, l2, l3]` % if `commission_distribution_enable=1`, else `[100]`), crediting `balance` (if `withdraw_close_enable=1`) or `commission_balance`, inserting `v2_commission_log`, and marking `commission_status = 2`.

### 6.2 Coupon Service (`CouponService`)
Checks in order (under `lockForUpdate` during order creation): exists & `show=1`, `limit_use > 0`, `started_at <= now <= ended_at`, `limit_plan_ids` match, `limit_period` match (auto-normalizing legacy period names), and user's valid orders (`status NOT IN (0, 2)`) `< limit_use_with_user`.

### 6.3 Gift Card Service (`GiftCardService`)
- **Types**: `1` General (if reward has `transfer_enable`/`expire_days`/`reset_package`, requires `user.plan_id`), `2` Plan (requires `!user.isActive()`), `3` Mystery Box (weighted random draw from `rewards.random_rewards`, saved to `code.actual_rewards`).
- **Conditions & Limits**: `new_user_only` (`new_user_max_days` default 7), `paid_user_only` (completed order exists), `allowed_plans` (checked only when `user.plan_id` is set), `require_invite`, `max_use_per_user`, `cooldown_hours`.
- **Festival Bonus**: If `special_config.start_time <= now <= end_time` and `festival_bonus > 1.0`, multiplies all numeric reward values via `intval($val * $bonus)` *(bug: lacks key whitelist so can corrupt `plan_id` or `invite_reward_rate`!)*.
- **Redeem Locking**: Inside `DB::transaction()`, acquires row locks in fixed order `GiftCardCode -> GiftCardTemplate -> User (-> inviteUser)`, re-validates under locks, grants rewards (`balance`, `transfer_enable` bytes, `device_limit`, `reset_package`, `plan_id` + `plan_validity_days` OR `expire_days`) + inviter share (`invite_reward_rate`, default `0.2`), increments `usage_count` & sets `status = STATUS_USED`, inserts `v2_gift_card_usage`.

### 6.4 Traffic Reset Engine (`TrafficResetService`)
- **Methods**: `null` follow system (`admin_setting('reset_traffic_method', 1)`), `0` 1st of month `00:00`, `1` monthly anniversary of `expired_at` (`H:i:s`), `2` never, `3` Jan 1st `00:00`, `4` yearly anniversary of `expired_at`. One-time plans (`expired_at === null`) never reset.
- *(Bug: month-end / leap-year Carbon `->day($resetDay)` overflow before clamping in `getNextMonthlyReset`/`getNextYearlyReset`; `manualReset()` discards `$metadata`.)*
- **`performReset()`**: Transactionally snapshots old traffic, zeroes `u = 0, d = 0`, sets `last_reset_at = now`, increments `reset_count`, updates `next_reset_at`, writes `v2_traffic_reset_logs`, clears `user_traffic_{id}`/`user_reset_status_{id}`/`user_subscription_{token}`, fires `traffic.reset.after`.

### 6.5 Tickets, Statistics, Mail, Telegram, Theme & Update Services
- **Tickets (`TicketService`)**: Max 1 open ticket per user (row-locked on create); `reply_status`: `0` waiting, `1` admin replied; admin reply sends email throttled once per 30 min (`ticket_sendEmailNotify_{uid}`); auto-closed after 24h if `reply_status=1` and `last_reply_user_id !== user_id` (`check:ticket`).
- **Statistics (`StatisticalService`, `Admin\StatController`)**:
  - `v2_stat` rolled up daily at `00:10` by `xboard:statistics` (paid orders filtered by `paid_at`).
  - Live dashboard (`getOverride` / `getStats`) queries SQL directly in real time (online window `t >= time() - 600`; orders filtered by `created_at` — inconsistent with `v2_stat`).
  - `getServerRank()` bug: filters `whereHas` by date range, but `withSum` sums all-time history!
  - `v2_stat_user` & `v2_stat_server` retained 2 months; `v2_admin_audit_log` retained 3 months (`reset:log`).
- **Mail (`MailService`)**: Runtime SMTP config override from `v2_settings`; `{{key|default}}` placeholder engine; DB overrides in `v2_mail_templates` (cached 3600s under `mail_template:{name}`), fallback hardcoded to `resources/views/mail/default/*.blade.php` (`classic/` views unused). `sendEmail()` logs to `v2_mail_log` and returns `$log` containing `'config' => config('mail')` *(exposes SMTP password in `testSendMail` & passes nonexistent `config` column to `MailLog::create`!)*. Remind cron (`send:remindMail`, 11:30 daily): expiry warning within next 24h; traffic warning at `80% <= used < 100%` (deduped 24h).
- **Theme (`ThemeService`)**: System themes in `theme/` (`Xboard`, `v2board`), user ZIP themes in `storage/theme/`, published to `public/theme/{name}`. *(Inconsistency: `ThemeService` uses `current_theme` setting, while `routes/web.php` & `ThemeController` use `frontend_theme`.)*
- **Update (`UpdateService`)**: Tracks GitHub `cedar2025/xboard` commits; executes backup + `git reset --hard origin/master` + `composer install` + `migrate` + cache clear + `octane:stop` under 30m `UPDATE_LOCK` *(bug: calls static `Process::result()->successful()` in `backupDatabase()`)*.

---

## 7. Background Jobs, Horizon Queues, Cron Schedules & All 21 Console Commands

### 7.1 Queued Jobs & Horizon Supervisors
| Job | Queue | Supervisor (`horizon.php`) | Retries / Timeout | Purpose |
|---|---|---|---|---|
| `TrafficFetchJob` | `traffic_fetch` | `data-pipeline` (1..8, 30s) | `1` / `20s` | Atomic user `u/d/t` increment + `SADD traffic:pending_check` |
| `StatServerJob` | `stat` | `data-pipeline` | `3` / `60s` (`[1,5,10]`) | Upsert `v2_stat_server` (raw) + increment `v2_server.{u,d}` |
| `StatUserJob` | `stat` | `data-pipeline` | `3` / `60s` (`[1,5,10]`) | Upsert `v2_stat_user` (rate-scaled) |
| `OrderHandleJob` | `order_handle` | `business` (1..3, 30s) | `3` / `5s` | Cancel pending orders >2h OR open processing orders |
| `SendEmailJob` | `send_email` / `send_email_mass` | `notification` (1..3, 60s) | `3` / `10s` | `MailService::sendEmail()` (releases on error) |
| `SendTelegramJob` | `send_telegram` | `notification` | `3` / `10s` | `TelegramService::sendMessage(..., 'markdown')` |
| `NodeUserSyncJob` | `node_sync` | `notification` | `2` / `10s` | Push `sync.user.delta` to WS nodes via `NodeSyncService` |

### 7.2 Cron Schedule (`app/Console/Kernel.php` + Octane 30s Tick)
Every schedule tick updates `CacheKey::SCHEDULE_LAST_CHECK_AT`. Under Octane, `OctaneServiceProvider` runs `schedule:run` every 30s under `Cache::lock('scheduler-lock', 30)`.

| Command | Schedule | `onOneServer` | `withoutOverlapping` | Action |
|---|---|---|---|---|
| `check:order` | `* * * * *` | Yes | `5m` | Dispatches `OrderHandleJob` for all `status IN (0, 1)` orders |
| `check:commission` | `* * * * *` | Yes | `5m` | 3-day auto-confirm (`0->1`) + 3-tier payout (`1->2`) |
| `check:ticket` | `* * * * *` | Yes | `5m` | Auto-closes replied tickets idle >= 24h |
| `check:traffic-exceeded` | `* * * * *` (`runInBackground`) | Yes | `10m` | Pops `traffic:pending_check` -> WS removes exceeded users |
| `reset:traffic` | `* * * * *` | Yes | `10m` | Resets users where `next_reset_at <= time()` (also `--fix-null`, `--force`) |
| `horizon:snapshot` | `*/5 * * * *` | Yes | No | Horizon metrics snapshot |
| `cleanup:online-status` | `*/5 * * * *` | Yes | No | Zeroes `v2_user.online_count` when `last_online_at < -10m` |
| `reset:log` | `0 0 * * *` | Yes | No | Prunes `v2_stat_{user,server}` >2m and `v2_admin_audit_log` >3m |
| `xboard:statistics` | `10 0 * * *` | Yes | No | Computes previous day's `v2_stat` rollup |
| `send:remindMail --force` | `30 11 * * *` | Yes | No | Sends 24h expiry & 80–99% traffic reminder emails (if `remind_mail_enable`) |
| Plugin schedules | Plugin-defined | — | — | Loaded via `PluginManager::registerPluginSchedules($schedule)` |

*(Unscheduled commands also in `app/Console/Commands/`: `check:server` [Telegram offline alert >30m — NOT scheduled!], `backup:database {upload?}` [commented out in Kernel], `migrateFromV2b {version?}`, `xboard:install`, `xboard:update`, `xboard:rollback`, `clear:user`, `reset:user`, `reset:password {email} {password?}`, `hook:list`, `ws-server`, `test`.)*

---

## 8. Plugin System, Complete Hook Registry & All 7 Core Plugins

### 8.1 Plugin Architecture (`PluginManager`, `HookManager`, `AbstractPlugin`)
- **Paths & Precedence**: `plugins-core/{StudlyCode}` (protected, cannot delete) shadows user-uploaded `plugins/{StudlyCode}` (ZIP <= 10 MB). Namespace: `Plugin\{StudlyCode}\Plugin`.
- **Types**: `feature` and `payment`. Protected built-ins: `epay`, `alipay_f2f`, `btcpay`, `coinbase`, `coin_payments`, `mgate`, `telegram`.
- **Request Isolation**: `PluginManager` is container-`scoped`; `HookManager` stores actions/filters in request-scoped container instances (`hook.actions`, `hook.filters`), flushed by Octane on worker start/request end. Lower priority int executes first (default `20`). `HookManager::intercept($resp)` throws `InterceptResponseException` rendered directly by `Handler`.
- **Config Bug**: `PluginConfigService::updateConfig()` does NOT forget `plugin_config_{code}` (3600s TTL in `HasPluginConfig`).

### 8.2 Complete Hook Registry (35+ Active Hooks)
- **Auth & Users**: `user.register.before`, `user.register.after`, `user.login.after`, `user.password.reset.after`, `user.subscribe.response` (filter), `user.knowledge.resource` (filter), `user.telegram.bind.after`, `guest_comm_config` (filter).
- **Admin User**: `admin.user.{secret.reset, fetch.query, transform, detail, update.params, update.before, update.after, update.rules, update.messages, destroy.before, destroy.after}`.
- **Subscriptions & Nodes**: `subscribe.url` (filter), `client.subscribe.before`, `client.subscribe.unavailable`, `client.subscribe.servers` (filter), `protocol.servers.filtered` (filter), `server.users.get` (filter), `traffic.process.before` / `traffic.before_process` (filter), `traffic.reset.after`.
- **Orders & Payments**: `available_payment_methods` (filter), `order.create.before`, `order.create.after` / `order.after_create`, `order.open.before`, `order.open.after`, `order.cancel.before`, `order.cancel.after`, `payment.notify.{before, failed, verified, success}`.
- **Tickets & Telegram**: `ticket.create.after`, `ticket.reply.user.after`, `ticket.reply.admin.after`, `telegram.bot.commands` (filter), `telegram.message.{before, handle [filter], unhandled, after, error}`.

### 8.3 All 6 Core Payment Plugins (`PaymentService` & `plugins-core/*`)
`PaymentService::notify()` verifies `$this->configuredMethod === $this->method` and `$this->config['enable'] == true`. `notify_url` is `{notify_domain|app_url}/api/v1/guest/payment/notify/{method}/{uuid}`; `return_url` is `{source_base_url}/#/order/{trade_no}`.

| Plugin Code (`Method`) | Required Config Fields | `pay()` Behavior & Return `type` | `notify()` Verification & Upstream Caveats |
|---|---|---|---|
| `alipay_f2f` (`AlipayF2F`) | `app_id`, `private_key`, `public_key`, opt `product_name` | `alipay.trade.precreate` RSA2 (`total_amount / 100`) -> `type: 0` (QR URL) | Verifies `TRADE_SUCCESS` + RSA2 `openssl_verify`. *Caveat*: multi-line PEM `private_key` fails signing in `AlipayF2F::buildSign()`. |
| `btcpay` (`BTCPay`) | `btcpay_url`, `btcpay_storeId`, `btcpay_api_key`, `btcpay_webhook_key` | POST `/api/v1/stores/{id}/invoices` (hardcoded `CNY`) -> `type: 1` (checkout URL) | Verifies `Btcpay-Sig` HMAC-SHA256 + fetches invoice for `orderId`. **CRITICAL BUG**: never checks `event.type == InvoiceSettled` or invoice status! |
| `coinbase` (`Coinbase`) | `coinbase_url`, `coinbase_api_key`, `coinbase_webhook_key` | POST charge (`X-CC-Version: 2018-03-22`, hardcoded `CNY`) -> `type: 1` (`hosted_url`) | Verifies `X-Cc-Webhook-Signature` HMAC-SHA256. **CRITICAL BUG**: never checks `event.type == 'charge:confirmed'`! |
| `coin_payments` (`CoinPayments`) | `coinpayments_merchant_id`, `coinpayments_ipn_secret`, `coinpayments_currency` | Redirect URL to `coinpayments.net/index.php` -> `type: 1` | Checks merchant + `Hmac` HMAC-SHA512 over `ksort`ed params; `status >= 100 \|\| == 2` returns `custom_result: 'IPN OK'`. **BUG**: pending status returns string `'IPN OK: pending'` -> crashes `PaymentController::notify` (500)! |
| `epay` (`EPay`) | `url`, `pid`, `key`, opt `type` | Redirect `{url}/submit.php` with MD5 signature -> `type: 1` | Hardened scalar check, `pid`, `TRADE_SUCCESS`, `sign_type === 'MD5'`, `hash_equals` MD5. |
| `mgate` (`MGate`) | `mgate_url`, `mgate_app_id`, `mgate_app_secret`, opt `mgate_source_currency` | POST `{url}/v1/gateway/fetch` (**cents**, MD5 sign) -> `type: 1` (`pay_url`) | Hardened scalar check + `ksort` + `hash_equals` MD5. |

### 8.4 Core Telegram Plugin (`plugins-core/Telegram/*`)
- **Webhook Auth**: `access_token === md5(admin_setting('telegram_bot_token'))`.
- **Chat Join Requests**: Automatically approves `chat_join_request` iff bound `User` passes `UserService::isAvailable($user)`, else declines.
- **Commands**: `/start`, `/bind <subUrl>` (private, parses `?token=` or final path segment, fires `user.telegram.bind.after`), `/unbind` (private), `/traffic` (private), `/getlatesturl` (private).
- **Notifications**: `payment.notify.success` & `ticket.{create,reply.user}.after` -> notifies all admins & staff (`sendMessageWithAdmin($msg, true)` with GeoIP via `Ip2Region`).
- **CRITICAL Security Vulnerability (`handleTicketReply`)**: Replying to any message matching `/(📮.*?工单提醒.*?#?|工单ID: ?)(\d+)/` calls `TicketService::replyByAdmin($ticketId, $msg->text, $user->id)` checking ONLY that the sender is a bound user — **it does NOT verify `$user->is_admin || $user->is_staff`!** Any regular user with a bound Telegram account can impersonate admin replies on any ticket ID!

---

## 9. Master Catalog of Upstream Bugs, Security Vulnerabilities & Go Rewrite Notes

Yabox's Go rewrite should achieve **100% functional & DB compatibility** while **fixing** all critical security holes and upstream bugs discovered in this audit:

### High-Severity Security Fixes Required in Yabox
1. **Telegram Ticket Reply Authorization Bypass**: Require `user.IsAdmin || user.IsStaff` before invoking admin ticket reply from Telegram webhook.
2. **BTCPay & Coinbase Unpaid Webhook Settlement**: Verify `event.type == "InvoiceSettled"` (BTCPay) and `event.type == "charge:confirmed"` (Coinbase) before marking orders paid.
3. **Admin Filter/Sort Column Injection**: Enforce strict per-table column allowlists on all admin `filter` and `sort` parameters.
4. **Password Hashing & Token Security**: Use constant-time comparison (`subtle.ConstantTimeCompare`) for legacy `md5`/`sha256`/`md5salt`/`sha256salt`, auto-rehash legacy passwords to bcrypt on successful login, revoke active sessions on password reset (`forget`), enforce token expiry & `banned` check on quick-login token issuance, and apply proper HTTP rate limiting + Captcha options on login/forget/mail-link.
5. **SMTP Password Exposure**: Never include SMTP credentials in `v2_mail_log` or `/config/testSendMail` HTTP responses.
6. **Admin Gift Card Code PII Leak**: Do not dump raw `User` relations when returning paginated gift card codes.

### Functional Bugs to Fix Cleanly in Yabox (While Preserving Data Compatibility)
7. **Order Discount Stacking**: Cap combined `coupon + VIP discount` at `total_amount` (never produce negative `total_amount`) and avoid double traffic resets when `TYPE_NEW_PURCHASE` has `new_order_event_id == 1`.
8. **Gift Card Festival Bonus**: Whitelist only reward quantity keys (`balance`, `transfer_enable`, `expire_days`, `device_limit`, `plan_validity_days`) — never scale `plan_id` or `invite_reward_rate`.
9. **Traffic Reset Month-End / Leap-Year & Metadata**: Clamp target day before constructing date (avoid Feb 31 -> Mar 3 overflow) and persist `$metadata` on `manualReset()`.
10. **Subscription Protocol Engine Fixes**: Honor `base_version` and boolean `ech.enabled` version checks; handle invalid `?types=` as empty match rather than unfiltered; allow SingBox VLESS `h2`; include `2022-blake3-chacha20-poly1305` `server_key` in `/config`; support overnight `rate_time_ranges` (e.g. `23:00`–`06:00`); fix `ShadowsocksTidalab` cipher lookup from `protocol_settings.cipher`.
11. **Broken Routes & Null-Derefs**: Implement/cleanly handle `knowledge/getCategory`, `notice/update`, `stat/getRanking`, null checks on single-item `fetch`/`getUserInfoById`, `CouponController::update` response, `OrderController` `null`/`notnull` filter, `Admin\UserController::update` preserving `invite_user_id` unless explicitly changed, and `PaymentController::handle` returning false on missing order.
12. **Stats & Caching**: Filter `getServerRank` sums by the requested date window; unify `ThemeService` (`frontend_theme` vs `current_theme`); invalidate plugin config cache on update; throttle `DeviceStateService` DB `online_count` writes; fire node sync notifications on `batchDelete` and `ServerRoute` updates on hidden (`show=0`) nodes; include `record_type` in PostgreSQL upsert conflict targets.
13. **Consistent Money Units in Yabox's New API**: Eliminate Xboard's confusing yuan-vs-cents split across `v2_plan.prices` (yuan), `Admin\UserController::fetch/update` (yuan), `Admin\UserController::getUserInfoById` (cents), and `v2_order`/`v2_user` DB columns (cents) — keep DB storage 100% Xboard-compatible while documenting exact conversion boundaries in `API_SPEC.md`.
