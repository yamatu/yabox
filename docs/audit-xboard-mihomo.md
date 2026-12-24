# Xboard-Mihomo Read-Only Compatibility Audit & Yabox Zero-Fingerprint Bridge Specification

> **Audit Date**: 2026-12-24  
> **Auditor**: `mihomo-auditor` (Read-Only Client Compatibility Auditor)  
> **Audited Sources (Strictly Read-Only)**:
> - `C:\Users\98434\Desktop\Xboard-Mihomo` (`fl_clash` / `yaboard`, `v4.0.19+2026121901`)
> - `C:\Users\98434\AppData\Local\Pub\Cache\hosted\pub.dev\dio-5.8.0+1` (exact resolved HTTP client library)
> - `C:\Users\98434\Desktop\Xboard` (upstream Laravel Xboard V1 reference)
> - `C:\Users\98434\Desktop\yabox` (current Yabox backend Go codebase)

---

## Executive Summary

1. **What `Xboard-Mihomo` is**: A **Flutter/Dart + Go (`Clash.Meta` / Mihomo FFI)** multi-platform proxy client (branded `yaboard` / `sq`, forked from `FlClash`) embedding a local Dart SDK (`lib/sdk/flutter_xboard_sdk`) backed by `dio: ^5.8.0+1` and raw `dart:io` `HttpClient`.
2. **Path-Prefixed Base URL Support — VERIFIED `YES` (100% Preserved)**:
   - When configured with a path-prefixed panel URL such as `https://v5.yamatu.xyz:7001/c8x2`, **both** `DomainRacingService` (`domain_racing_service.dart:548-585`) **and** `Dio 5.8.0+1` (`RequestOptions.uri`, `dio-5.8.0+1/lib/src/options.dart:616-631`) join `baseUrl + path` via **literal string concatenation** (NOT RFC 3986 `Uri.resolve`), **100% preserving `/c8x2`** before `/api/v1/...`:
     `https://v5.yamatu.xyz:7001/c8x2` + `/api/v1/passport/auth/login` -> `https://v5.yamatu.xyz:7001/c8x2/api/v1/passport/auth/login`.
   - **Critical HTTPS Caveat**: `DomainRacingService._buildTestUrl` (`domain_racing_service.dart:558-561`) and `XBoardConfig.getFastestPanelUrl()` (`xboard_config.dart:91, 224`) **unconditionally rewrite `http://` -> `https://`** during domain racing. Plaintext `http://127.0.0.1:8080/client` will fail domain racing unless either served over HTTPS (note: `HttpService` and `DomainRacingService` auto-accept self-signed certificates for IP literals like `127.0.0.1`) or initialized directly via `XBoardSDK.initialize(baseUrl: ...)` bypassing racing.
3. **Can unmodified `Xboard-Mihomo` connect to Yabox today?** **NO.**
   - Yabox intentionally replaced `/api/v1/*` with `/gw/{pub,session,me}/*` and returns `stealth.NeutralNotFound` (404) on all `/api/v1/*` routes by default.
   - Even if routed, Yabox's native API envelope (`{"ok":true,"data":...}`), field names (`access_token` vs `auth_data`, `prices` map vs legacy `month_price`..`reset_price` cents, `is_mine` vs `is_me`, `sub_token` vs `token`), types (`method` sent as JSON string `"1"`, `remind_*` sent as `0`/`1`, `InviteCode.status` strict `bool`, `CouponData.limit_plan_ids` strict `List<String>`), and `reply_status` polarity are incompatible with `Xboard-Mihomo`.
4. **Recommended Zero-Modification, Zero-FOFA Bridge Architecture**:
   - **Primary Mode (Zero-FOFA Stealth Prefix)**: Add configurable `routes.client_prefix` (default `""` disabled; e.g. `"/c8x2"`) mounting the complete Xboard V1 client compatibility API + subscription endpoints under `{client_prefix}/api/v1/*` (and `{client_prefix}/s/:token`), with optional `user_agents` / `require_header` / `allowed_hosts` gating. Root `/` and `/api/v1/*` remain 100% unmounted (neutral 404 -> **0/12 FOFA fingerprints**).
   - **Secondary Mode (Opt-In Bare-Origin Transition, Disabled by Default)**: Add `legacy_bridge.client_bridge` (parallel to `node_bridge` and `sub_bridge`) gated by `enabled`, `sunset_at`, `allowed_hosts`, `allowed_cidrs`, **`allowed_user_agents`** (matching the exact `api_encrypted` + `domain_racing_test` UAs that `Xboard-Mihomo` already sends from `xboard.config.yaml`!), and `require_header`/`require_value`, returning byte-for-byte `stealth.NeutralNotFound` (404) on any gate failure. This allows even already-compiled immutable `Xboard-Mihomo` binaries pointing at bare `https://v5.yamatu.xyz:7001` to dock with **zero FOFA exposure**.

---

## 1. Architecture, Tech Stack & Configuration Bootstrap

### 1.1 Tech Stack & Repository Layout

| Component | Technology | Evidence / Path |
|---|---|---|
| Application UI & State | Flutter 3 / Dart (`sdk: >=3.1.0 <4.0.0`), `flutter_riverpod ^2.6.1`, `go_router ^14.6.2`, `freezed` + `json_serializable` | `pubspec.yaml:1-116` |
| Panel API SDK | Embedded local Dart package `flutter_xboard_sdk` (`path: lib/sdk/flutter_xboard_sdk`) | `pubspec.yaml:82-83`, `lib/sdk/flutter_xboard_sdk/` |
| HTTP Clients | `dio: ^5.8.0+1` (SDK API, update check, FlClash core requests), `dart:io` `HttpClient` (domain racing, remote config, subscription download), `package:http ^1.1.0` (online support REST), `web_socket_channel ^3.0.3` (online support & remote task WS) | `pubspec.yaml:44, 69, 77` |
| Proxy Core | Go Mihomo / `Clash.Meta` embedded via FFI (`libclash` / `FlClashCore.exe`) with custom `xhttp` + V2Ray share-link normalizer patches | `core/config_subscription_compat.go`, `core/Clash.Meta/adapter/outbound/{vless,anytls}.go`, `docs/changes/2026-03-01-add-xhttp-compat-for-mihomo-core.md` |
| Build & Platforms | `setup.dart` (`dart setup.dart android\|windows\|macos\|linux`); supports Windows, Android, macOS, Linux | `README.md:62-97`, `setup.dart` |

### 1.2 Configuration Loading Pipeline (Priority Order)

`Xboard-Mihomo` uses a **two-stage configuration architecture**:

1. **Stage 1 — Bootstrap YAML (`xboard.config.yaml`)** loaded by `ConfigFileLoader._loadBestYamlString()` (`lib/xboard/config/utils/config_file_loader.dart:77-113`):
   - **Priority 1**: Remote bootstrap URL from compile-time `--dart-define=XBOARD_BOOTSTRAP_URL=...` or `xboard.bootstrap.remote_url` in bundled asset (`config_file_loader.dart:138-188`), cached to `<homeDir>/xboard.remote.cached.yaml` when `cache_remote_to_disk: true`.
   - **Priority 2**: Cached remote YAML `<homeDir>/xboard.remote.cached.yaml`.
   - **Priority 3**: External local override `<homeDir>/xboard.config.yaml` (`config_file_loader.dart:124-136`).
   - **Priority 4**: Bundled Flutter asset `assets/config/xboard.config.yaml`.

   Current bundled `assets/config/xboard.config.yaml`:
   ```yaml
   xboard:
     provider: mihomo
     bootstrap:
       remote_url: ""
       timeout_seconds: 15
       cache_remote_to_disk: true
       headers: {}
     remote_config:
       sources:
         - name: redirect
           url: https://confs.yamatu.xyz:7002/config.json
           priority: 100
     app:
       title: sq
       website: yamatu.xyz
     subscription:
       prefer_encrypt: false
     network:
       doh:
         enabled: true
         url: https://dns.alidns.com/dns-query
       force_direct_domains:
         - yamatu.xyz
     security:
       obfuscation_prefix: ""
       user_agents:
         api_encrypted: "Mozilla/5.0 (compatible; YOUR_ENCRYPTED_STRING_HERE)"
         domain_racing_test: "FlClash/1.0 (Domain Racing Test)"
   ```

2. **Stage 2 — Remote Service Config JSON (`config.json` / `remote.config.json`)** loaded by `RemoteConfigManager` (`lib/xboard/config/fetchers/remote_config_manager.dart:548-655`):
   - Fetches configured `remote_config.sources` (`redirect`: plain JSON with `//` comment stripping; `gitee`: Base64 AES-GCM encrypted JSON using 16-byte nonce + ciphertext + 16-byte tag).
   - If all remote sources fail, automatically falls back to bundled `assets/config/remote.config.json` via `LocalAssetConfigSource` (`remote_config_manager.dart:618-624`).
   - Required top-level key: `"panelType": "xboard"` (or `"v2board"`) — parsed strictly by `ParsedConfiguration.fromJson` (`parsed_configuration.dart:36-41`), which selects `XBoard*Api` vs `V2Board*Api` in `ApiFactory` (`api_factory.dart:24-189`).
   - Panel URLs live under `panels.<provider>[*].url` (where `<provider>` must match `xboard.provider`, currently `"mihomo"`).

   Current bundled `assets/config/remote.config.json`:
   ```json
   {
       "panelType": "xboard",
       "dns": {
           "enableDohResolver": true,
           "dohResolverUrl": "https://dns.alidns.com/dns-query"
       },
       "panels": {
           "mihomo": [
               { "url": "https://v5.yamatu.xyz:7001", "description": "主面板" }
           ]
       },
       "onlineSupport": [
           {
               "url": "https://v5.yamatu.xyz:7001",
               "description": "在线客服",
               "apiBaseUrl": "https://v5.yamatu.xyz:7001",
               "wsBaseUrl": "wss://v5.yamatu.xyz:7001"
           }
       ]
   }
   ```
   Optional keys supported in `remote.config.json` (see root `config.json` & `remote.config.example.json`):
   - `proxy[]`: `{url, description, protocol}` — fallback HTTP/SOCKS5 proxies raced if direct connection fails.
   - `subscription.urls[]`: `{url, description, supportEncrypt, endpoints: {v2: {path, requiresToken, method, isEncrypt}}}` — used only when `prefer_encrypt: true`.
   - `update[]`: `{url, description, platform, version, releaseNotes, forceUpdate, directDownload, checksum}`.
   - `ws[]`: `{url, description}` — remote task WebSocket server (not Xboard).

---

## 2. Base URL Resolution, Path Prefix Preservation & Identifying Headers

### 2.1 End-to-End Trace of a Path-Prefixed Panel URL (`https://v5.yamatu.xyz:7001/c8x2`)

Every component along the panel discovery and API execution path was audited line-by-line:

| Step | File & Lines | Exact Code Behavior | Path `/c8x2` Preserved? |
|---|---|---|---|
| 1. Config Parse | `lib/xboard/config/models/panel_configuration.dart:16-33` | Reads `item['url']` verbatim as `ConfigEntry.url` | **YES** |
| 2. Domain Racing | `lib/xboard/infrastructure/network/domain_racing_service.dart:548-585` | `_buildTestUrl`: strips `^https?://`, prepends **`https://`**, strips trailing `/`, then concatenates `'$baseUrl/api/v1/guest/comm/config'` | **YES** -> `https://v5.yamatu.xyz:7001/c8x2/api/v1/guest/comm/config` |
| 3. Racing Winner Normalization | `lib/xboard/infrastructure/network/domain_racing_service.dart:642-653` | `_convertToHttpsUrl` replaces `http://` with `https://` without altering path | **YES** -> `https://v5.yamatu.xyz:7001/c8x2` |
| 4. Endpoint Equality Check | `lib/xboard/sdk/src/xboard_client.dart:41-59` | `_normalizeEndpoint` explicitly preserves `path`: `'$scheme://$host$port$path'` | **YES** |
| 5. SDK Init | `lib/sdk/flutter_xboard_sdk/lib/src/xboard_sdk.dart:111-113` | `cleanUrl = baseUrl.endsWith('/') ? baseUrl.substring(0, length - 1) : baseUrl` | **YES** -> `https://v5.yamatu.xyz:7001/c8x2` |
| 6. Dio BaseOptions | `lib/sdk/flutter_xboard_sdk/lib/src/core/http/http_service.dart:40-41` | `Dio(BaseOptions(baseUrl: baseUrl, ...))` | **YES** |
| 7. **Dio URI Joining** | **`dio-5.8.0+1/lib/src/options.dart:616-631`** | `RequestOptions.uri`: when `!path.startsWith(RegExp(r'https?:'))`, executes **`url = baseUrl + url`**, collapses duplicate `//` after `:/`, appends query, calls `Uri.parse(url).normalizePath()` | **YES** -> `https://v5.yamatu.xyz:7001/c8x2/api/v1/...` |
| 8. AuthInterceptor Public Check | `lib/sdk/flutter_xboard_sdk/lib/src/core/auth/auth_interceptor.dart:29, 50-67` | Checks `options.path` (which is still `"/api/v1/passport/auth/login"`, NOT joined with `baseUrl`) against `_defaultPublicEndpoints` | **YES** (public endpoints still match accurately!) |
| 9. Online Support REST | `lib/xboard/features/online_support/services/api_service.dart:72, 113, 169, 204, 286` & `file_upload_service.dart:77, 134, 241, 275` | String interpolation `'$baseUrl/messages/...'`, `'$baseUrl/files/...'` | **YES** |
| 10. Online Support WS | `lib/xboard/features/online_support/services/websocket_service.dart:88-107` | Appends `'ws'` to existing `uri.pathSegments` | **YES** -> `wss://v5.yamatu.xyz:7001/c8x2/ws` |
| 11. Update Check API | `lib/xboard/features/update_check/services/update_service.dart:170-173` | `'${serverUrl.replaceFirst(RegExp(r'/+$'), '')}/api/v1/check-update?...'` | **YES** |
| 12. Encrypted Sub URL Builder | `lib/xboard/config/models/subscription_info.dart:100-111` | Concatenates `url` + `endpoint.path` + `?flag=flclash` | **YES** |

#### Three Nuances / Caveats to Know About Path-Prefixed Panel URLs

1. **Domain Racing Forces `https://`** (`domain_racing_service.dart:558-561`, `xboard_config.dart:91, 224`):
   - Even if `remote.config.json` contains `"url": "http://127.0.0.1:8080/client"`, `DomainRacingService._buildTestUrl` rewrites it to `https://127.0.0.1:8080/client/api/v1/guest/comm/config` and `XBoardConfig.getFastestPanelUrl()` forces `forceHttpsResult: true`.
   - **Impact**: Real `Xboard-Mihomo` client runs ALWAYS require HTTPS on the panel URL. (Note: for IP literals such as `https://127.0.0.1:8443/client`, both `DomainRacingService` at line 406 and `HttpService` at line 124 automatically bypass TLS certificate/hostname validation, so local self-signed HTTPS works cleanly!)
   - **Racing Success Criterion** (`domain_racing_service.dart:440`): `GET {panelUrl}/api/v1/guest/comm/config` MUST return HTTP `200..399` (200 JSON). Any 404/401/500 fails racing and disables the Login button (`domainStatus.isReady == false`).
2. **CAPTCHA WebView Origin Stripping (Intentional & Harmless)**:
   - `CaptchaVerificationService._normalizeOrigin` (`captcha_verification_service.dart:132-160`) intentionally strips the path to `/` **only** for the in-app WebView `baseUrl` when rendering Cloudflare Turnstile / Google reCAPTCHA widgets. It does NOT affect any panel API calls.
3. **Invite QR Code Share Link**:
   - `InviteQrCard` (`invite_qr_card.dart:19-21`) constructs `'$baseUrl/#/register?code=${firstCode.code}'` using `XBoardConfig.panelUrl`. If `panelUrl` is `https://panel.example.com/c8x2`, the QR URL becomes `https://panel.example.com/c8x2/#/register?code=...`. (Optional UX polish: Yabox can optionally redirect `{client_prefix}/` or leave web portal registration on the operator's chosen portal URL.)

### 2.2 Distinguishing HTTP Headers, User-Agents & Obfuscation Mechanisms

`Xboard-Mihomo` sends **no custom `X-*` headers** to panel APIs by default, **no encryption headers**, and relies primarily on **User-Agent** + standard JSON headers:

| Call Context | Exact `User-Agent` Header | Other Request Headers | Source File & Line |
|---|---|---|---|
| **Domain Racing (hostname)** | `xboard.config.yaml` -> `security.user_agents.domain_racing_test` (bundled: `"FlClash/1.0 (Domain Racing Test)"`) | `Accept: */*` | `domain_racing_service.dart:426-432`, `user_agent_config.dart:45-57` |
| **Domain Racing (IP:port)** | `xboard.config.yaml` -> `security.user_agents.api_encrypted` (bundled: `"Mozilla/5.0 (compatible; YOUR_ENCRYPTED_STRING_HERE)"`) | `Accept: */*` | `domain_racing_service.dart:421-425` |
| **All XBoard SDK API Calls** (`Dio`) | `xboard.config.yaml` -> `security.user_agents.api_encrypted`; fallback `'FlClash-XBoard-SDK/1.0'` if config load fails | `Content-Type: application/json`, `Accept: application/json`, `Authorization: Bearer <token>` (for non-public endpoints) | `xboard_client.dart:271-294`, `http_service.dart:46-51`, `auth_interceptor.dart:38-40` |
| **Subscription Download (XBoard-shaped URL)** — URL contains `/s/`, `/api/v1/client/subscribe`, `token=`, or `/apiback` | **`v2rayN/6.45`** (hardcoded primary UA!) | None extra | `subscription_downloader.dart:28, 907-909, 1016-1032` |
| **Subscription Download (non-XBoard URL, e.g. `/feed/<token>`) OR Metadata Backfill** | **`FlClash`** (hardcoded in `UserAgentConfig._subscription`) | None extra | `user_agent_config.dart:23`, `subscription_downloader.dart:601-649, 907-909` |
| **Encrypted Subscription Download** (`prefer_encrypt: true`) | Single: **`FlClash`**; Concurrent race: **`FlClash/1.0 (XBoard Race Subscription Client)`** | `Accept: */*`; appends `?flag=flclash` query param | `user_agent_config.dart:23-24`, `encrypted_subscription_service.dart:236-238`, `concurrent_subscription_service.dart:356-358`, `subscription_info.dart:109-110` |
| **FlClash Core `Profile.update()` fallback** (non-XBoard URL on HTTP 5xx) | `globalState.ua`, then fallback `'mihomo/1.19.0'`, `'v2rayN/6.45'` | None extra | `lib/models/profile.dart:206-226`, `lib/common/request.dart:40` |
| **Online Support REST** | Dart `http` default (`Dart/3.x (dart:io)`) | `Authorization: Bearer <token>`, `Content-Type: application/json` | `api_service.dart:78-81, 117-120` |
| **Update Check API** | Dio default | `Accept: application/json` | `update_service.dart:180-182` |

#### Response De-obfuscation (`security.obfuscation_prefix`)
- In `HttpService._deobfuscateResponse` (`http_service.dart:273-303`), if `xboard.config.yaml` sets a non-empty `security.obfuscation_prefix` (e.g. `OBFS_9K8L7M6N_`), the SDK strips all occurrences of that prefix from the raw response string before `jsonDecode`.
- In current `assets/config/xboard.config.yaml:31`, `obfuscation_prefix: ""` (disabled) — Yabox should emit plain valid JSON without any prefix.

#### DoH & Direct Routing Behavior
- When `network.doh.enabled: true` (default in `xboard.config.yaml` & `remote.config.json`), `HttpService`, `DomainRacingService`, `SimpleHttpClient`, and `SubscriptionDownloader` resolve hostnames via DoH (`https://dns.alidns.com/dns-query`) and connect directly to the resolved IP with SNI set to the original hostname.
- `network.force_direct_domains` (bundled: `["yamatu.xyz"]`) forces `DIRECT` (bypassing configured `proxy` list and local Clash core proxy).

---

## 3. Complete Endpoint-by-Endpoint Inventory

### 3.1 Critical SDK Response Normalization Rule (`HttpService._normalizeResponse`)

**MUST READ — #1 Potential Implementation Trap!**

In `lib/sdk/flutter_xboard_sdk/lib/src/core/http/http_service.dart:384-414`:
```dart
if (jsonResponse.containsKey('status')) {
  // XBoard format -> normalized
  return {
    'success': jsonResponse['status'] == 'success',
    'status': jsonResponse['status'],
    'message': jsonResponse['message'],
    'data': jsonResponse['data'],
    'total': jsonResponse['total'],
  };
} else if (jsonResponse.containsKey('success')) {
  return jsonResponse;
} else {
  // WARNING: Double-wraps {"data": ...} into {"success": true, "data": {"data": ...}}!
  return {
    'success': true,
    'data': jsonResponse,
  };
}
```

**Consequences for Yabox**:
1. **Every standard V1 endpoint MUST return the Xboard envelope with `"status": "success"`**:
   ```json
   { "status": "success", "message": "操作成功", "data": <payload>, "error": null }
   ```
   (and top-level `"total": <int>` on paginated endpoints like `notice/fetch` and `invite/details`).  
   If `"status"` is omitted (e.g. raw `{"data": {...}}` or Yabox's native `{"ok": true, "data": {...}}`), `_normalizeResponse` **double-wraps** the entire object inside `data`, breaking `result['data']` on nearly every endpoint!
2. **ONE CRITICAL EXCEPTION — `POST /api/v1/user/order/checkout`**:
   - Look closely at `XBoardOrderApi.submitPayment` (`xboard_order_api.dart:111-126`):
     - If server returns exact upstream Xboard `{"type": -1, "data": true}` or `{"type": 1, "data": "https://pay..."}` (NO `status`, NO `success`), `_normalizeResponse` wraps it into `{"success": true, "data": {"type": 1, "data": "https://pay..."}}`, and `XBoardOrderApi` extracts `resultData['type']` & `resultData['data']` cleanly! `XBoardPaymentApi.submitOrderPayment` (`json as Map<String, dynamic>`) ALSO succeeds!
     - If server returned `{"status": "success", "type": 1, "data": "https://pay..."}`, `_normalizeResponse` **DROPS the top-level `"type"` key** (lines 395-401 only copy `success, status, message, data, total`), causing `type` to silently become `0` and breaking free/balance checkout (`type == -1`)!
     - **Therefore**: `POST /api/v1/user/order/checkout` MUST return `{"type": <int>, "data": <bool|string>}` (upstream Xboard `OrderController.php:129,152`) OR `{"status": "success", "message": "操作成功", "data": {"type": <int>, "data": <bool|string>}, "error": null}`. (Exact upstream `{"type": ..., "data": ...}` is recommended for 100% Xboard parity; note if `panelType: "v2board"` is ever used with `V2BoardOrderApi.submitPayment`, `{"success": true, "type": ..., "data": ...}` passes `_normalizeResponse` untouched AND works for both `XBoardOrderApi` 格式2 and `V2BoardOrderApi`! Let's check: in `XBoardOrderApi` 格式2, `result['data']` is `bool|String` (not Map) and `result['type']` is preserved -> works! In `V2BoardOrderApi`, `CheckoutResult.fromJson(result)` reads `result['type']` and `result['data']` -> works! Only unused `XBoardPaymentApi.submitOrderPayment` casts `result['data'] as Map`, whereas `XBoardSDK.submitPayment` calls `sdkClient.order.submitPayment` (`xboard_sdk.dart:480`). Returning `{"type": <int>, "data": <bool|string>}` matches upstream Xboard 100% for `panelType: "xboard"`.)
3. **Error Envelope & HTTP Status Mapping** (`http_service.dart:417-487`):
   - HTTP `401` -> `AuthException` (triggers `validateToken() == false` -> session expired dialog).
   - HTTP `400..499` (non-401) -> `ApiException(message, statusCode)`.
   - HTTP `500+` -> `NetworkException(message)`.
   - Error message extraction priority: `body.message` > `body.error` > `body.data` (if string) > raw text body.
   - Standard V1 error envelope:
     ```json
     { "status": "fail", "message": "<human readable error>", "data": null, "error": null }
     ```

### 3.2 Complete XBoard Panel API Endpoint Table (`panelType: "xboard"`, Default)

Auth header for ALL `Auth = Bearer` endpoints: `Authorization: Bearer <token>` (added automatically by `AuthInterceptor`, `auth_interceptor.dart:38-40`).  
Public endpoints skipped by `AuthInterceptor` (`auth_interceptor.dart:18-24`): `/api/v1/passport/auth/login`, `/api/v1/passport/auth/register`, `/api/v1/passport/comm/sendEmailVerify`, `/api/v1/passport/auth/forget`, `/api/v1/guest/comm/config`.

#### A. Guest & Passport (Authentication)

| # | Method & Path | Auth | Request Params / JSON Body | Response `data` Shape & Exact Dart Field Types / Cast Hazards | Caller(s) |
|---|---|---|---|---|---|
| 1 | `GET /api/v1/guest/comm/config` | Public (also probed by Domain Racing) | None | Object (`ConfigData`, `xboard_config_models.g.dart`):<br>- `tos_url`: `string?`<br>- `is_email_verify`: `0\|1\|bool` (default `false`)<br>- `is_invite_force`: `0\|1\|bool` (default `false`)<br>- `email_whitelist_suffix`: `string[]` or `0` (empty -> `[]`)<br>- `is_captcha`: `0\|1\|bool`<br>- `captcha_type`: `string` (`"turnstile"`, `"recaptcha"`, `"recaptcha-v3"`, or `""`)<br>- `recaptcha_site_key`: `string?`<br>- `recaptcha_v3_site_key`: `string?`<br>- `recaptcha_v3_score_threshold`: `number` (default `0.5`)<br>- `turnstile_site_key`: `string?`<br>- `app_description`: `string`<br>- `app_url`: `string`<br>- `logo`: `string?`<br>- `is_recaptcha`: `0\|1\|bool` | `DomainRacingService` (health probe!), `XBoardConfigApi.getConfig`, `RegisterPage`, `ForgotPasswordPage` |
| 2 | `POST /api/v1/passport/auth/login` | Public | `{"email": string, "password": string}` | Object (`LoginData`, `xboard_login_models.dart`):<br>- `token`: `string?` (32-hex sub token)<br>- `auth_data`: `string?` (**preferred by `loginWithCredentials`** at `xboard_sdk.dart:241`; e.g. `"Bearer <access_token>"` or `<access_token>`)<br>- `is_admin`: `bool?` (optional)<br>- `user`: `map?` (optional) | `XBoardLoginApi.login`, `LoginPage` |
| 3 | `POST /api/v1/passport/auth/register` | Public | `{"email": string, "password": string, "invite_code"?: string, "email_code"?: string, "turnstile_token"?: string, "recaptcha_data"?: string, "recaptcha_v3_token"?: string}` | Object (`LoginData`: `{token, auth_data}`) or `true` (`ApiResponse` ignores inner data type; `RegisterPage` navigates back to login) | `XBoardRegisterApi.register`, `RegisterPage` |
| 4 | `POST /api/v1/passport/comm/sendEmailVerify` | Public | `{"email": string, "turnstile_token"?: string, "recaptcha_data"?: string, "recaptcha_v3_token"?: string}` | **`bool` (`true`)** — **STRICT CAST**: `result['data'] as bool? ?? false` (`xboard_send_email_code_api.dart:35`)! Must be JSON boolean `true`, NOT an object! | `XBoardSendEmailCodeApi.sendEmailCode`, `RegisterPage`, `ForgotPasswordPage` |
| 5 | `POST /api/v1/passport/auth/forget` | Public | `{"email": string, "password": string, "email_code": string, "turnstile_token"?: string, "recaptcha_data"?: string, "recaptcha_v3_token"?: string}` | **`bool` (`true`)** — `XBoardSDK.resetPassword` returns `result.data ?? false` (`lib/xboard/sdk/xboard_sdk.dart:270`) | `XBoardResetPasswordApi.resetPassword`, `ForgotPasswordPage` |

#### B. User Profile & Subscription Metadata

| # | Method & Path | Auth | Request Params / JSON Body | Response `data` Shape & Exact Dart Field Types / Cast Hazards | Caller(s) |
|---|---|---|---|---|---|
| 6 | `GET /api/v1/user/info` | Bearer | None | Object (`UserInfo`, `xboard_user_info_models.g.dart`):<br>- `email`: **`string` (REQUIRED non-null!)**<br>- `uuid`: **`string` (REQUIRED non-null!)**<br>- `transfer_enable`: `number` (**bytes**)<br>- `last_login_at`: `int?` (Unix sec; omit/`null` if `0`)<br>- `created_at`: `int?` (Unix sec)<br>- `expired_at`: `int?` (Unix sec; **MUST be `null` when `<= 0`**, else parsed as `1970-01-01`!)<br>- `banned`: `0\|1\|bool`<br>- `remind_expire`: `0\|1\|bool`<br>- `remind_traffic`: `0\|1\|bool`<br>- `balance`: `number` (**integer cents**; UI divides by `100`)<br>- `commission_balance`: `number` (**integer cents**; UI divides by `100`)<br>- `plan_id`: `int?`<br>- `discount`: `number?`<br>- `commission_rate`: `number?`<br>- `telegram_id`: `string\|int\|null`<br>- `avatar_url`: `string` (default `""`) | `XBoardUserInfoApi.getUserInfo`, `XBoardUserRepository`, `InviteNotifier`, `PlanPurchasePage` |
| 7 | `GET /api/v1/user/getSubscribe` | Bearer | None | Object (`SubscriptionInfo`, `xboard_subscription_models.g.dart`):<br>- `subscribe_url`: `string?` (**MUST be non-null** — `validateToken()` checks `json['subscribe_url'] != null` at `xboard_user_info_api.dart:31`!)<br>- `token`: `string?` (32-hex sub token)<br>- `email`: `string?`<br>- `uuid`: `string?`<br>- `plan_id`: `int?`<br>- `plan`: `PlanDetails?` (`{id: int?, name: string?, price: number?, description: string?, transfer_enable: int? (GB), speed_limit: int?}` — `SubscriptionInfo.planName` reads `plan.name`!)<br>- `u`: `int?` (**bytes**)<br>- `d`: `int?` (**bytes**)<br>- `transfer_enable`: `int?` (**bytes**)<br>- `expired_at`: `int?` (Unix sec; **MUST be `null` when `<= 0`**, else `SubscriptionStatusService` falsely marks account expired!)<br>- `next_reset_at`: `int?` (Unix sec; `null` when `<= 0`)<br>- `reset_day`: `int?` (optional)<br>- `device_limit`: `int?`<br>- `speed_limit`: `int?` | `XBoardSubscriptionApi.getSubscriptionInfo`, `XBoardUserInfoApi.validateToken`, `XBoardUserInfoApi.getSubscriptionLink`, `XBoardUserAuthNotifier` |
| 8 | `GET /api/v1/user/resetSecurity` | Bearer | None (**Note: HTTP `GET`!**) | `string` (new `subscribe_url`) — cast `json as String?` (`xboard_user_info_api.dart:64`) | `XBoardUserInfoApi.resetSubscriptionLink` |
| 9 | `POST /api/v1/user/update` | Bearer | `{"remind_traffic": 0\|1}` or `{"remind_expire": 0\|1}` (**NOTE: client sends integer `0`/`1`, NOT JSON bool!**) | `bool` (`true`) | `XBoardUserInfoApi.toggleTrafficReminder`, `toggleExpireReminder` |

#### C. Plans, Coupons, Orders & Payments

| # | Method & Path | Auth | Request Params / JSON Body | Response `data` Shape & Exact Dart Field Types / Cast Hazards | Caller(s) |
|---|---|---|---|---|---|
| 10 | `GET /api/v1/user/plan/fetch` | Bearer | None | `Plan[]` (`xboard_plan_models.g.dart`):<br>- `id`: **`int` (REQUIRED)**<br>- `group_id`: **`int` (REQUIRED)** (must not be `null`; use `0` if unset)<br>- `transfer_enable`: **`number` (REQUIRED, in GiB!** — `PriceCalculator.formatTraffic` treats `100` as `100GB`!)<br>- `name`: **`string` (REQUIRED)**<br>- `tags`: `string[]?` (**elements cast `e as String`**)<br>- `speed_limit`: `int?`<br>- `device_limit`: `int?`<br>- `show`: `0\|1\|bool` (REQUIRED)<br>- `sell`: `0\|1\|bool?` (default `true`)<br>- `renew`: `0\|1\|bool` (REQUIRED)<br>- `content`: `string?`<br>- **Legacy cent prices (all `int?` in CENTS; `_priceFromJson` divides by `100` -> yuan!)**:<br>  `month_price`, `quarter_price`, `half_year_price`, `year_price`, `two_year_price`, `three_year_price`, `onetime_price`, `reset_price` (omit or `null` for disabled periods; **do NOT emit `0` for disabled periods**, as `PlanPurchasePage` checks `!= null`!)<br>- `capacity_limit`: `int\|string\|null`<br>- `reset_traffic_method`: `int?`<br>- `sort`: `int?`<br>- `created_at`: `int?` (Unix sec)<br>- `updated_at`: `int?` (Unix sec) | `XBoardPlanApi.fetchPlans`, `PlansPage`, `PlanPurchasePage` |
| 11 | `POST /api/v1/user/coupon/check` | Bearer | `{"code": string, "plan_id": int}` | Object (`CouponData`, `xboard_coupon_models.g.dart`):<br>- `id`: `int?`<br>- `name`: `string?`<br>- `code`: `string?`<br>- `type`: `int?` (`1` = fixed cents, `2` = percent `1..100`)<br>- `value`: `int?` (cents if `type==1`, integer percent if `type==2`)<br>- `limit_use`: `int?`<br>- `limit_use_with_user`: `int?`<br>- `limit_plan_ids`: **`string[]?` (CRITICAL CAST HAZARD: `e as String` at `xboard_coupon_models.g.dart:19` — MUST be JSON string array `["1","2"]` or `null`, NEVER `[1,2]` ints!)**<br>- `limit_period`: `string[]?`<br>- `started_at`: `int?` (Unix sec)<br>- `ended_at`: `int?` (Unix sec)<br>- `show`: `0\|1\|bool?`<br>- `created_at`, `updated_at`: `int?` (Unix sec) | `XBoardCouponApi.checkCoupon`, `PlanPurchasePage` |
| 12 | `GET /api/v1/user/order/fetch` | Bearer | Optional `?status=0\|1\|2\|3` | `Order[]` (`xboard_order_models.g.dart`):<br>- `plan_id`: `int?`<br>- `trade_no`: `string?`<br>- `total_amount`: `number?` (**integer cents**)<br>- `period`: `string?` (legacy key: `month_price`, `quarter_price`, `half_year_price`, `year_price`, `two_year_price`, `three_year_price`, `onetime_price`, `reset_price`)<br>- `status`: `int?` (`0`=pending, `1`=processing, `2`=cancelled, `3`=completed, `4`=discounted)<br>- `created_at`: `int?` (Unix sec)<br>- `plan`: `OrderPlan?` (`{id: int (REQ), name: string (REQ), onetime_price: number?, content: string?}` — omit/`null` only if plan deleted) | `XBoardOrderApi.fetchUserOrders`, `XBoardPaymentNotifier.loadPendingOrders`, `cancelPendingOrders` |
| 13 | `GET /api/v1/user/order/detail` | Bearer | Query `?trade_no=<string>` | Single `Order` object (same schema as #12, with `plan` hydrated) | `XBoardOrderApi.getOrderDetails`, `PaymentWaitingOverlay` (polls every 5s!) |
| 14 | `POST /api/v1/user/order/save` | Bearer | `{"plan_id": int, "period": string, "coupon_code"?: string}` (`period` is legacy `month_price`..`onetime_price` sent by `PlanPurchasePage:100-156`) | **`string` (`trade_no`)** — `ApiResponse.fromJson(result, (data) => data.toString())` (`xboard_order_api.dart:66`) | `XBoardOrderApi.createOrder`, `PlanPurchasePage` |
| 15 | `POST /api/v1/user/order/cancel` | Bearer | `{"trade_no": string}` | `bool` (`true`) | `XBoardOrderApi.cancelOrder`, `XBoardPaymentApi.cancelPayment`, `XBoardPaymentNotifier.cancelPendingOrders` |
| 16 | `GET /api/v1/user/order/getPaymentMethod` | Bearer | None | `PaymentMethodInfo[]` (`xboard_payment_models.dart:118-130`):<br>- `id`: `int` (SDK parses `id?.toString()`, repo parses back to `int`)<br>- `name`: `string`<br>- `payment`: `string` (driver name, optional)<br>- `icon`: `string?`<br>- `handling_fee_fixed`: `int?` (cents)<br>- `handling_fee_percent`: `number?` (parsed via `handling_fee_percent ?? fee_percent`)<br>- `is_available`: `bool` (optional; defaults `true` if omitted, false only when literally `false`) | `XBoardPaymentApi.getPaymentMethods`, `XBoardOrderApi.getPaymentMethods`, `PlanPurchasePage` |
| 17 | `POST /api/v1/user/order/checkout` | Bearer | `{"trade_no": string, "method": string\|int}` (**CRITICAL: `XBoardSDK.submitPayment` sends `"method"` as JSON STRING `"1"`!** `xboard_sdk.dart:482`) | **RAW UPSTREAM FORMAT (NO top-level `"status"` key!)**:<br>`{"type": -1, "data": true}` (free / fully balance-covered order)<br>`{"type": 0, "data": "<qr_payload>"}` (QR code)<br>`{"type": 1, "data": "<payment_url>"}` (redirect URL)<br>*(See §3.1 for why `"status"` must NOT be placed at top level alongside `"type"`!)* | `XBoardOrderApi.submitPayment`, `XBoardPaymentApi.submitOrderPayment`, `PlanPurchasePage` |
| 18 | `GET /api/v1/user/order/check` | Bearer | Query `?trade_no=<string>` | **`int`** (`0`=pending, `1`=processing, `2`=cancelled, `3`=completed, `4`=discounted) | `XBoardPaymentApi.checkOrderStatus`, `V2BoardPaymentApi.checkPaymentStatus` |
| 19 | `GET /api/v1/user/order/status` | Bearer | Query `?trade_no=<string>` | Object (`PaymentStatusResult`, `xboard_payment_models.dart:48-55`):<br>`{"isSuccess": bool, "isCanceled": bool, "isPending": bool, "message": string?}` | `XBoardPaymentApi.checkPaymentStatus` (called by `XBoardSDK.checkPaymentStatus`, `xboard_sdk.dart:497`) |

#### D. Invite, Commission & Balance

| # | Method & Path | Auth | Request Params / JSON Body | Response `data` Shape & Exact Dart Field Types / Cast Hazards | Caller(s) |
|---|---|---|---|---|---|
| 20 | `GET /api/v1/user/invite/fetch` | Bearer | None | Object (`InviteInfo`, `xboard_invite_models.g.dart`):<br>- `codes`: `InviteCode[]`, each:<br>  - `user_id`: **`int` (REQUIRED)**<br>  - `code`: **`string` (REQUIRED)**<br>  - `pv`: **`int` (REQUIRED)**<br>  - `status`: **`bool` (CRITICAL STRICT CAST: `json['status'] as bool` at `xboard_invite_models.g.dart:14`! `false` = unused/available, `true` = used! Emitting int `0`/`1` CRASHES!)**<br>  - `created_at`: **`int` (REQUIRED Unix sec)**<br>  - `updated_at`: **`int` (REQUIRED Unix sec)**<br>- `stat`: **`int[5]` (REQUIRED 5-element integer array)**:<br>  `[0]` invited count (`int`), `[1]` total/valid commission (**cents**), `[2]` pending commission (**cents**), `[3]` commission rate (`int` percent e.g. `10`), `[4]` available commission balance (**cents**) | `XBoardInviteApi.getInviteInfo`, `InvitePage`, `InviteNotifier` |
| 21 | `GET /api/v1/user/invite/save` | Bearer | None (**Note: HTTP `GET` for `xboard`; `POST` for `v2board`**) | `bool` (`true`) — `XBoardInviteApi.generateInviteCode` checks `response['data'] != true` (`xboard_invite_api.dart:20`) then immediately re-fetches `/api/v1/user/invite/fetch` | `XBoardInviteApi.generateInviteCode`, `InvitePage` |
| 22 | `GET /api/v1/user/invite/details` | Bearer | Query `?current=<int>&page_size=<int>&t=<epoch_ms>` | `CommissionDetail[]` + top-level `"total": <int>` (`xboard_invite_models.g.dart:44-52`):<br>- `id`: **`int` (REQUIRED)**<br>- `order_amount`: **`int` (REQUIRED, cents)**<br>- `trade_no`: **`string` (REQUIRED)**<br>- `get_amount`: **`int` (REQUIRED, cents)**<br>- `created_at`: **`int` (REQUIRED, Unix sec)** | `XBoardInviteApi.fetchCommissionDetails`, `InviteNotifier.loadCommissionHistory` |
| 23 | `POST /api/v1/user/transfer` | Bearer | `{"transfer_amount": int}` (integer **cents**, converted by `xboard_sdk.dart:595`) | `bool` (`true`) — `XBoardBalanceApi.transferCommission` checks `response['data'] == true` (`xboard_balance_api.dart:21`) | `XBoardBalanceApi.transferCommission`, `TransferDialog` |
| 24 | `POST /api/v1/user/ticket/withdraw` | Bearer | `{"withdraw_method": string, "withdraw_account": string}` | `bool` (`true`) — `XBoardBalanceApi.withdrawFunds` checks `response['data'] == true` (`xboard_balance_api.dart:43`). *(Note: `XBoardInviteRepository.withdrawCommission` currently throws `UnimplementedError`, though `XBoardSDK.withdrawCommission` and `XBoardBalanceApi` are wired and ready.)* | `XBoardBalanceApi.withdrawFunds`, `XBoardSDK.withdrawCommission` |

#### E. Notices, Tickets & Dedicated App

| # | Method & Path | Auth | Request Params / JSON Body | Response `data` Shape & Exact Dart Field Types / Cast Hazards | Caller(s) |
|---|---|---|---|---|---|
| 25 | `GET /api/v1/user/notice/fetch` | Bearer | Optional `?current=1` | `Notice[]` + top-level `"total": <int>` (`xboard_notice_models.g.dart`):<br>- `id`: **`int` (REQUIRED)**<br>- `title`: **`string` (REQUIRED)**<br>- `content`: **`string` (REQUIRED)**<br>- `show`: `0\|1\|bool` (REQUIRED)<br>- `img_url`: `string?`<br>- `tags`: `string[]?` (elements cast `e as String`)<br>- `created_at`: **`int` (Unix sec)**<br>- `updated_at`: **`int` (Unix sec)** | `XBoardNoticeApi.fetchNotices`, `NoticeProvider`, `NoticeBanner` |
| 26 | `GET /api/v1/user/ticket/fetch` | Bearer | None (list) OR `?id=<int>` (detail) | **List mode (no `id`)**: `Ticket[]` (`xboard_ticket_models.g.dart`):<br>- `id`: **`int` (REQ)**, `level`: **`int` (REQ)** (`0`=low,`1`=med,`2`=high), `reply_status`: **`int` (REQ)** (**SEE POLARITY WARNING BELOW!**), `status`: **`int` (REQ)** (`0`=open,`1`=closed), `subject`: **`string` (REQ)**, `message`: `string?`, `created_at`: **`int` (REQ)**, `updated_at`: **`int` (REQ)**, `user_id`: **`int` (REQ)**<br>**Detail mode (`?id=<int>`)**: Single `TicketDetail` with `message` (or `messages`): `TicketMessage[]`, each:<br>- `id`: **`int` (REQ)**, `ticket_id`: **`int` (REQ)**, `is_me`: **`bool` (CRITICAL STRICT CAST `json['is_me'] as bool` at `xboard_ticket_models.g.dart:38`!)**, `message`: **`string` (REQ)**, `created_at`: **`int` (REQ)**, `updated_at`: **`int` (REQ)** | `XBoardTicketApi.fetchTickets`, `XBoardTicketApi.getTicketDetail` |
| 27 | `POST /api/v1/user/ticket/save` | Bearer | `{"subject": string, "level": int, "message": string}` | `Ticket` object (or `true` — `XBoardTicketApi` handles both, and `XBoardTicketRepository` falls back to `getTickets()` if `data` is bool `true`; returning the created `Ticket` object satisfies BOTH `xboard` and `v2board`!) | `XBoardTicketApi.createTicket` |
| 28 | `POST /api/v1/user/ticket/reply` | Bearer | `{"id": int, "message": string}` | `bool` (`true`) | `XBoardTicketApi.replyTicket` |
| 29 | `POST /api/v1/user/ticket/close` | Bearer | `{"id": int}` | `bool` (`true`) | `XBoardTicketApi.closeTicket` |
| 30 | `GET /api/v1/user/app/fetch` | Bearer | None | `AppInfo` (`{name: string, icon: string, description: string}`) | `XBoardAppApi.fetchDedicatedAppInfo` (rarely used) |
| 31 | `POST /api/v1/user/app/generate` | Bearer | `{}` | `AppInfo` (`{name: string, icon: string, description: string}`) | `XBoardAppApi.generateDedicatedApp` (rarely used) |

#### F. Additional V2Board Panel Aliases (`panelType: "v2board"` if ever configured)
Most paths are identical to XBoard above; only these 5 differ in `lib/sdk/flutter_xboard_sdk/lib/src/panels/v2board/apis/`:
- `POST /api/v1/user/invite/save` (returns `InviteCode` object instead of `GET` returning `true`)
- `GET /api/v1/user/comm/fetch?current=&page_size=` (alias for `/api/v1/user/invite/details`)
- `POST /api/v1/user/comm/transfer` (alias for `/api/v1/user/transfer`)
- `POST /api/v1/user/comm/withdraw` (alias for `/api/v1/user/ticket/withdraw`)
- `GET /api/v1/user/app/info` (alias for `/api/v1/user/app/fetch`)

#### G. Xboard V1 Endpoints **NOT** Called by `Xboard-Mihomo` (Optional Ecosystem Parity)
Confirmed via exhaustive repository grep (`lib/` excluding l10n/generated): `Xboard-Mihomo` makes **zero** calls to:
- `GET /api/v1/user/comm/config` (mentioned only in a `TODO` comment in `withdraw_dialog.dart:21` and `SystemConfig` model in `xboard_balance_models.dart`)
- `GET /api/v1/user/server/fetch`
- `GET /api/v1/user/knowledge/fetch` / `getCategory`
- `GET /api/v1/user/stat/getTrafficLog` / `GET /api/v1/user/getStat`
- `POST /api/v1/user/gift-card/*` (or `/api/v1/user/redeemgiftcard`)
- `POST /api/v1/user/changePassword`, `GET /api/v1/user/telegram/getBotInfo`, `GET /api/v1/user/getActiveSession`, `POST /api/v1/user/removeActiveSession`, `POST /api/v1/passport/auth/getQuickLoginUrl`, `GET /api/v1/user/checkLogin`

*(Because Yabox's service layer already implements every single one of these, adding thin V1 adapters for `/user/comm/config`, `/user/server/fetch`, `/user/knowledge/fetch`, `/user/stat/getTrafficLog`, `/user/getStat`, `/user/changePassword`, `/user/gift-card/*`, `/user/telegram/getBotInfo`, and `/user/checkLogin` under the same stealth `{client_prefix}` costs ~150 lines of trivial glue and provides 100% compatibility with other Xboard-ecosystem clients as well!)*

#### H. Non-Xboard Auxiliary Services Configured in `remote.config.json`

These are **NOT** Xboard panel endpoints — they talk to separate URLs configured in `remote.config.json` and can be left unconfigured (`[]` or omitted) when not deployed:

1. **Online Support Chat** (`remote.config.json -> onlineSupport[]` -> `apiBaseUrl` / `wsBaseUrl`):
   - `GET {apiBaseUrl}/messages/?limit=20&offset=0` (`Authorization: Bearer <token>`) -> `{items: ChatMessage[], total: int}`
   - `POST {apiBaseUrl}/messages/` (`{"content": string}`) -> `ChatMessage`
   - `GET {apiBaseUrl}/messages/unread` -> raw integer text
   - `POST {apiBaseUrl}/messages/mark-read` (`{"message_ids": string[]}`) (+ fallbacks `/messages/read/`, `/messages/mark_read/`, `/messages/read-status/`, `/mark-read/`)
   - `POST {apiBaseUrl}/files/upload`, `/files/upload-multiple`, `/files/send-with-attachment`, `GET /files/:id/info`, `GET /files/:id`, `DELETE /files/:id`
   - `WS {wsBaseUrl}/ws` (sends `{"type":"auth","token":"Bearer ..."}`, `{"type":"ping",...}`, `{"type":"message",...}`, `{"type":"mark_read",...}`)
   - **Important note on `assets/config/remote.config.json`**: The bundled example points `onlineSupport` at `https://v5.yamatu.xyz:7001`. When deploying with Yabox (which does not run that external chat server), operators should omit `onlineSupport` (or set `"onlineSupport": []`) in their hosted `config.json` so `CustomerSupportServiceConfig.isConfigServiceAvailable` cleanly disables live chat instead of polling `/messages/` or `/ws`!
2. **App Update Server** (`remote.config.json -> update[]`):
   - When `directDownload: true`, client compares `version` locally and downloads `url` directly (zero API calls).
   - Otherwise calls `GET {url}/api/v1/check-update?version=<v>&platform=<windows|android|macos|linux>`.
3. **Remote Task WS** (`remote.config.json -> ws[]`):
   - `WS {wsUrl}/{nodeId}` with hardcoded `Authorization: Bearer a-very-secret-token`. Unused when `ws` is absent.

---

### 3.3 Exact Subscription Fetch & Parsing Flow

This is one of the most nuanced areas in `Xboard-Mihomo`. Trace (`profile_import_service.dart` -> `subscription_downloader.dart` -> `core/config_subscription_compat.go`):

1. **Obtaining `subscribe_url`**:
   - After login (and on refresh), client calls `GET {panelUrl}/api/v1/user/getSubscribe` and reads `data.subscribe_url` (and `data.token`).
2. **Branch 1 — Standard Subscription (`xboard.subscription.prefer_encrypt: false`, CURRENT DEFAULT)**:
   - Calls `SubscriptionDownloader.downloadSubscription(subscribeUrl, enableRacing: true)`.
   - **Adaptive User-Agent Selection** (`subscription_downloader.dart:1016-1032`):
     ```dart
     static bool _looksLikeXBoardSubscriptionUrl(String url) {
       final lower = url.toLowerCase();
       final path = Uri.tryParse(url)?.path.toLowerCase() ?? lower;
       return lower.contains('/s/') ||
           lower.contains('/api/v1/client/subscribe') ||
           lower.contains('token=') ||
           RegExp(r'/apiback(?:/|$)').hasMatch(path);
     }
     ```
     - **Case 1A — URL is stealth path (e.g. `https://panel.example.com/feed/<32-hex>`)**:
       - `_looksLikeXBoardSubscriptionUrl` is **`false`**.
       - Sends **`User-Agent: FlClash`** (no `?flag=` query param).
       - Yabox's `protocol.ParseClientInfo("", "FlClash")` matches **`ClientClashMeta`** (`filter.go:54`)!
       - Yabox renders **native ClashMeta/Mihomo YAML** with **ALL protocols** (`ss`, `vmess`, `vless` incl. Reality/Vision/XHTTP `xhttp-opts`/Encryption/ECH, `trojan`, `hysteria`, `hysteria2`, `tuic`, `anytls`, `socks5`, `http`, `mieru`) + `Subscription-Userinfo` header!
       - `SubscriptionDownloader` sees valid YAML (`uriLineCount == 0`, non-empty `proxies:`), skips `normalizeConfig`, passes directly to `clashCore.validateConfig(content)` -> **fastest, highest protocol fidelity, zero legacy path leakage!**
     - **Case 1B — URL is XBoard-shaped (e.g. `https://panel.example.com/c8x2/api/v1/client/subscribe?token=<32-hex>` or `.../s/<32-hex>`)**:
       - `_looksLikeXBoardSubscriptionUrl` is **`true`**.
       - Primary request sends **`User-Agent: v2rayN/6.45`**.
       - Yabox's `ParseClientInfo("", "v2rayN/6.45")` matches **`ClientGeneral`** (`filter.go:53`) and returns **Base64-encoded share-URI lines** + `Subscription-Userinfo` header!
       - If the `v2rayN/6.45` response lacks BOTH `Subscription-Userinfo` AND `Content-Disposition`, `_backfillXBoardMetadata` (`subscription_downloader.dart:601-649`) fires a second probe with **`User-Agent: FlClash`**.
       - Then `SubscriptionDownloader` decodes Base64 (`_normalizeSubscriptionText`) and invokes `clashCore.normalizeConfig(content)` (`core/config_subscription_compat.go:205-272`), which runs `convert.ConvertsV2Ray` to build synthetic `PROXY` (`select`) + `AUTO` (`url-test`) groups + CN/LAN bypass rules!
       - **Protocol Gap in Case 1B (`ConvertsV2Ray`)**: `core/config_subscription_compat.go:108-127` (`isSupportedShareLinkLine`) and `core/Clash.Meta/common/convert/converter.go` do **NOT** parse `anytls://` share URIs! Thus `anytls` nodes are silently dropped in Case 1B (`v2rayN/6.45`), whereas in Case 1A (`FlClash` -> ClashMeta YAML) `anytls` works natively (`core/Clash.Meta/adapter/outbound/anytls.go` exists!).
   - **Response Headers Parsed**:
     - `subscription-userinfo`: parsed by `SubscriptionInfo.formHString` (`lib/models/profile.dart:31-45`): `upload=<int>; download=<int>; total=<int>; expire=<int>` (NOTE: `split("=")` with `keyValue[1]` — every segment must be valid `key=int` without trailing empty `;`!).
     - `content-disposition`: parsed by `RegExp(r'filename="?([^";\n]+)"?')` (`subscription_downloader.dart:935`).
       - **GAP FOUND**: Yabox currently sends `Content-Disposition: attachment;filename*=UTF-8''Profile` (RFC 5987 `filename*=` only, without `filename=`), so `SubscriptionDownloader`'s regex misses the profile label and falls back to timestamp ID! Adding `filename="<ascii-safe-brand>"; filename*=UTF-8''<encoded-brand>` fixes profile naming cleanly!
   - **Validation Trap (`validateImportedRawConfig`)**:
     - `core/config_subscription_compat.go:167-182` rejects Clash YAML if `len(rawCfg.Proxy) == 0 && len(rawCfg.ProxyGroup) > 0` AND any proxy group references a missing proxy or dropped group name!
     - **GAP FOUND IN YABOX `render_clash.go:88-107`**: When a user has 0 visible nodes, Yabox's `renderClashFamily` drops `Auto` and `Fallback` (because they are empty `url-test`/`fallback` groups), **but leaves `"Auto"` and `"Fallback"` inside the `select` group's `proxies` list**, causing `Xboard-Mihomo`'s `validateConfig` to **FAIL** with `proxy group[Profile] references missing proxy or group "Auto"`!
3. **Branch 2 — Encrypted Subscription (`xboard.subscription.prefer_encrypt: true`)**:
   - Extracts 32-hex `token` from `subscribe_url` via `SubscriptionUrlHelper.extractTokenFromUrl` (`subscription_url_helper.dart:21-42`, supports **both** `?token=<hex>` AND path suffix `/<32-hex>` such as `/feed/<32-hex>`!).
   - Fetches from `remote.config.json -> subscription.urls[*]` with `endpoint.path` (e.g. `/api/v2/subscription-encrypt/{token}?flag=flclash`) using `User-Agent: FlClash` (or `FlClash/1.0 (XBoard Race Subscription Client)`).
   - Decrypts payload via `XBoardDecryptHelper` (`xboard_decrypt_helper.dart:36-62`): `Base64.decode -> XOR(key) -> Base64.decode -> optional Base64.decode`. (Only active if operator explicitly sets `prefer_encrypt: true` and `subscription.urls`.)

---

## 4. Gap Analysis vs Current Yabox (`C:\Users\98434\Desktop\yabox`)

### 4.1 Why Unmodified `Xboard-Mihomo` Cannot Connect to Yabox Today

| # | Gap Category | Current Yabox Behavior | `Xboard-Mihomo` Requirement | Severity |
|---|---|---|---|---|
| 1 | **Route Paths Blackholed** | Only `/gw/{pub,session,me}/*`, `/feed/:token`, `/edge/*`, `/cb/*` are mounted (`router.go:142-212`). All `/api/v1/*` return `NeutralNotFound` (404). | Domain racing probes `GET {baseUrl}/api/v1/guest/comm/config` (`200..399` required); all 31 SDK endpoints use `/api/v1/{guest,passport,user}/*`. | **Blocker** |
| 2 | **JSON Response Envelope** | Yabox `resp.OK` emits `{"ok": true, "data": ...}` (neither `"status"` nor `"success"` key). | `HttpService._normalizeResponse` (`http_service.dart:394-413`) **double-wraps** any JSON lacking `"status"` or `"success"` into `{"success": true, "data": {"ok": true, "data": ...}}`, breaking every parser! | **Blocker** |
| 3 | **Login / Auth Response Shape & TTL** | `/gw/session/signin` returns `{"access_token", "expires_at", "role", "sub_token"}` and defaults to `Remember: false` (24h TTL). | Expects `data: {"token": "<sub_token>", "auth_data": "Bearer <access_token>"}`; `TokenManager` assumes long-lived token (no refresh flow), so V1 login must issue `Remember: true` (`RefreshTTLSec`, 30d). | **Blocker** |
| 4 | **Plan DTO Legacy Period Fields** | `wirePlanDTO` (`helpers.go:296-318`) returns nested `prices: {"monthly": 1999}` and omits `month_price`..`reset_price`. | `Plan.fromJson` (`xboard_plan_models.g.dart:17-24`) reads top-level `month_price`, `quarter_price`, `half_year_price`, `year_price`, `two_year_price`, `three_year_price`, `onetime_price`, `reset_price` in **integer cents** (nullable when unavailable). | **Blocker** |
| 5 | **Checkout Request & Response** | `PayOrder` expects JSON integer `method: int64` and returns `{"ok": true, "data": {"mode": ..., "payload": ...}}`. | Client sends `"method": "1"` (**string!**) and expects `{"type": -1\|0\|1, "data": true\|"<url>"}` WITHOUT top-level `"status"` key (so `_normalizeResponse` doesn't strip `"type"`). | **Blocker** |
| 6 | **Order Save Response & Period Keys** | `CreateOrder` returns `{"trade_no", "status", "total_amount"}`; `formatPortalOrder` outputs canonical `period: "monthly"`. | `createOrder` expects `data` to be the raw **`trade_no` string** (`xboard_order_api.dart:66`); `Order` expects legacy `period: "month_price"` etc. (`model.LegacyPeriodKey`). | **Blocker** |
| 7 | **Order Status Polling Endpoints** | Yabox only has `/gw/me/orders/:tradeNo/state` (path param). | Client calls `GET /api/v1/user/order/detail?trade_no=`, `GET /api/v1/user/order/check?trade_no=`, AND `GET /api/v1/user/order/status?trade_no=` (returns `{isSuccess, isCanceled, isPending, message}`). | **Blocker** |
| 8 | **Strict Dart JSON Type Casts** | Yabox DTOs differ in field names/types: `InviteCode.status` is `int` (`0`/`1`), `TicketMessage` uses `is_mine`, `Coupon` returns minimal fields, `User` has `expired_at: 0` on new users. | Strict casts that **throw `TypeError` at runtime** if wrong:<br>- `InviteCode.status` MUST be JSON **`bool`** (`false`=unused, `true`=used)<br>- `InviteInfo.stat` MUST be **`int[5]`** array (not object)<br>- `TicketMessage.is_me` MUST be JSON **`bool`** (named `is_me`, not `is_mine`)<br>- `CouponData.limit_plan_ids` MUST be **`string[]`** or `null` (never `int[]`)<br>- `UserInfo.expired_at` & `SubscriptionInfo.expired_at` MUST be **`null`** when `<= 0` (not `0` -> 1970 expired!)<br>- `sendEmailVerify` & `forget` `data` MUST be JSON **`bool`** `true`. | **Blocker** |
| 9 | **Ticket `reply_status` Polarity** | Yabox (`model/support.go:12-14`) uses post-2026-04-21 semantics: `0` = waiting for admin reply, `1` = admin replied. | `Xboard-Mihomo` (`xboard_ticket_repository.dart:226-231`) uses legacy semantics: `1` = pending/waiting, `0` = replied! V1 bridge should invert (`1 - t.ReplyStatus`) so UI status badges display accurately. | **Medium** |
| 10 | **Request Field Mismatches** | `UpdateProfile` expects `*bool`; `SignUp`/`Recover` expect `otp_code`/`new_password`/`captcha_token`; `RequestWithdraw` expects `method`/`account`. | `Xboard-Mihomo` sends:<br>- `POST /user/update`: `remind_traffic: 0\|1` / `remind_expire: 0\|1` (ints!)<br>- `POST /passport/*`: `email_code`, `password`, `turnstile_token` / `recaptcha_data` / `recaptcha_v3_token`<br>- `POST /user/ticket/withdraw`: `withdraw_method`, `withdraw_account`<br>- `GET /user/resetSecurity` (GET, not POST) & `GET /user/invite/save` (GET, not POST). | **Blocker** |
| 11 | **`render_clash.go` Empty-Nodes Bug** | When `len(proxyNames) == 0`, `render_clash.go:93-102` drops `Auto`/`Fallback` groups while keeping `"Auto"`, `"Fallback"` in the `select` group's `proxies`. | `Xboard-Mihomo` `validateImportedRawConfig` (`config_subscription_compat.go:167-182`) rejects configs whose `select` group references missing groups! | **High** |
| 12 | **`Content-Disposition` Label Regex** | Yabox `sub_engine.go:255` sends `attachment;filename*=UTF-8''Brand` only. | `SubscriptionDownloader` (`subscription_downloader.dart:935`) matches `filename="?([^";\n]+)"?` only — misses `filename*=`, leaving profile label as numeric timestamp. | **Low** |

---

## 5. Exact Zero-Modification Compatibility Bridge Design for Yabox

This section is the exact, implementation-ready specification for `mihomo-compat-eng`.

### 5.1 Dual-Mode Zero-FOFA Stealth Architecture

Mirroring Yabox's verified V2bX stealth pattern (`routes.node_prefix` + opt-in `legacy_bridge.node_bridge`), introduce **two clean, zero-FOFA mounting layers** backed by a single shared `ClientV1Handler`:

#### Mode A (Recommended Primary): Stealth Path-Prefixed Client Mount (`routes.client_prefix`)

Add `ClientPrefix` to `config.RoutesConfig` (`backend/internal/config/config.go`):
```yaml
routes:
  api_prefix: "/gw"
  console_prefix: "/ops"
  portal_prefix: ""
  sub_prefix: "/feed"
  node_prefix: "/edge"
  client_prefix: ""          # Empty by default (disabled -> 0 extra routes). Set e.g. "/c8x2" to enable stealth client docking!
  hook_prefix: "/cb"
  asset_prefix: "/static"
```
- **ENV override**: `YABOX_ROUTES_CLIENT_PREFIX`
- **Collision validation** in `Config.Validate()`: include `routes.client_prefix` in the prefix collision map ONLY when non-empty (exact same pattern as `routes.portal_prefix`, `config.go:467-469`).
- When `routes.client_prefix` is non-empty (e.g. `"/c8x2"`), `NewRouter` mounts `ClientV1Handler` at `r.Group(clientPrefix)`:
  - All XBoard V1 client endpoints live under `{client_prefix}/api/v1/*`
  - Subscription aliases live under `{client_prefix}/api/v1/client/subscribe` and `{client_prefix}/s/:token`
- **Zero-FOFA Guarantee**:
  - Root `/` and root `/api/v1/*` are **NEVER** mounted -> FOFA/Shodan/Censys probes get byte-for-byte `stealth.NeutralNotFound` (404).
  - Unauthenticated requests to `{client_prefix}/api/v1/user/*` return HTTP `401` JSON (required by `Xboard-Mihomo`'s `AuthInterceptor`/`validateToken` flow), while unknown paths under `{client_prefix}/*` fall through to `NeutralNotFound` (404).
  - Optional defense-in-depth: if `legacy_bridge.client_bridge.allowed_user_agents` or `require_header` is also configured on a dedicated stealth gate (or `client_prefix_gate`), non-matching probes to `{client_prefix}/api/v1/guest/comm/config` ALSO get `NeutralNotFound` (404)!

#### Mode B (Opt-In Bare-Origin Transition, Disabled by Default): `legacy_bridge.client_bridge`

Add `ClientBridge LegacyClientBridgeConfig` to `config.LegacyBridgeConfig` (`backend/internal/config/config.go`):
```go
type LegacyClientBridgeConfig struct {
	Enabled           bool     `yaml:"enabled"`             // MUST default to false!
	AllowedHosts      []string `yaml:"allowed_hosts"`       // optional Host allowlist (e.g. ["v5.yamatu.xyz"])
	AllowedCIDRs      []string `yaml:"allowed_cidrs"`       // optional source IP allowlist
	AllowedUserAgents []string `yaml:"allowed_user_agents"` // exact or substring match against User-Agent (matches Xboard-Mihomo's api_encrypted & domain_racing_test UAs!)
	RequireHeader     string   `yaml:"require_header"`      // optional custom header name (e.g. "X-Client-Gate")
	RequireValue      string   `yaml:"require_value"`       // expected value for require_header
	SunsetAt          string   `yaml:"sunset_at"`           // optional RFC3339 automatic shutoff time
}
```
- **Middleware `LegacyClientBridgeGate()`**:
  - Checks in order: `IsClientBridgeActive(now)` -> `matchesAllowedHost` -> `IsIPAllowed(clientIP, cidrs)` -> `matchesAllowedUserAgent(UA, allowedUAs)` (constant-time exact match if non-empty, or prefix/exact check — exact trimmed match recommended since `api_encrypted` is a secret string!) -> `require_header`/`require_value` (constant-time).
  - **On ANY failed gate check**: aborts with **byte-for-byte `stealth.NeutralNotFound` (404)** (identical headers, status, body to any unknown URL!).
  - **Why this achieves 0/12 FOFA exposure even on bare root**: `Xboard-Mihomo` ALREADY supports secret UA authentication (`security.user_agents.api_encrypted` & `domain_racing_test` in `xboard.config.yaml`)! Any internet scanner hitting `https://v5.yamatu.xyz:7001/api/v1/guest/comm/config` with `curl`, `Mozilla/5.0`, or Go/Python UA receives the exact 153-byte nginx 404 decoy, while unmodified `Xboard-Mihomo` passes the gate seamlessly!
  - **Config Guard**: If `legacy_bridge.client_bridge.enabled: true` is set in production, log a startup warning if ALL of `allowed_hosts`, `allowed_cidrs`, `allowed_user_agents`, and `require_header` are empty (just like a security lint, without breaking local tests).
- **Important Route Sharing Rule**: If BOTH `legacy_bridge.client_bridge.enabled` AND `legacy_bridge.sub_bridge.enabled` are `true`, avoid duplicate registration of `GET /api/v1/client/subscribe` and `GET /s/:token` on the root Gin router (`router.go` / `legacy_bridge.go` must deduplicate!).

### 5.2 Complete Route Table for `ClientV1Handler` (`backend/internal/handler/client_v1.go`)

Mount all routes under `rg` (either `r.Group(cfg.Routes.ClientPrefix)` or root `r` wrapped with `LegacyClientBridgeGate()`):

#### Public & Passport Routes (`{prefix}/api/v1/...`)
| Method | Path | Service Backing | Response & Special Handling |
|---|---|---|---|
| `GET` | `/api/v1/guest/comm/config` | `SettingService` | Xboard V1 envelope (`{"status":"success","message":"操作成功","data":{...},"error":null}`). Fields: `tos_url`, `is_email_verify` (`0`/`1`), `is_invite_force` (`0`/`1`), `email_whitelist_suffix` (`[]string` when enabled, `0` when disabled), `is_captcha` (`0`/`1`), `captcha_type`, `recaptcha_site_key`, `recaptcha_v3_site_key`, `recaptcha_v3_score_threshold`, `turnstile_site_key`, `app_description` (brand-sanitized), `app_url` (`resolvePanelOrigin`), `logo`, `is_recaptcha` (`0`/`1`). |
| `POST` | `/api/v1/passport/auth/login` | `AuthService.SignIn` | Pass **`Remember: true`**! Return `{"token": res.SubToken, "auth_data": "Bearer " + res.AccessToken, "is_admin": res.Role == "admin"}`. Map auth failures to HTTP `400` (`{"status":"fail","message":...}`) matching Xboard (note: do NOT return `401` on wrong password if avoidable, or `401` also works since `HttpService` shows `AuthException(message)` — `400` matches upstream Xboard `AuthController`!). |
| `POST` | `/api/v1/passport/auth/register` | `AuthService.SignUp` | Accept `email`, `password`, `invite_code`, `email_code` (fallback `otp_code`), and coalesce `turnstile_token` / `recaptcha_data` / `recaptcha_v3_token` / `captcha_token`. Return `{"token": res.SubToken, "auth_data": "Bearer " + res.AccessToken}`. |
| `POST` | `/api/v1/passport/comm/sendEmailVerify` | `AuthService.SendOTP` | Accept `email` + coalesced captcha tokens; pass `Purpose: ""` (so existing users doing password recovery bypass email whitelist, matching `auth.go:473`). Return `data: true` (**boolean**). |
| `POST` | `/api/v1/passport/auth/forget` | `AuthService.RecoverPassword` | Accept `email`, `password` (fallback `new_password`), `email_code` (fallback `otp_code`), plus optional captcha verification if enabled. Return `data: true` (**boolean**). |

#### Authenticated User Routes (`{prefix}/api/v1/user/...`, Auth: `ClientV1Auth`)

> **`ClientV1Auth` middleware**: Reuses `authMW.ExtractToken(c)` (which already supports `Authorization: Bearer <token>`, raw `Authorization: <token>`, `X-Session-Token`, and cookie — `middleware/auth.go:130-149` + `crypto.StripBearerPrefix`!) and `authMW.ResolveSession(ctx, raw)` (which already validates DB `personal_access_tokens` SHA-256 hash, optional Sanctum `{id}|{plain}` when `accept_legacy_sanctum: true`, and HS256 JWT fallback!). On failure, returns HTTP `401` (or `403` for banned user) with Xboard V1 error envelope `{"status":"fail","message":"...","data":null,"error":null}` so `Xboard-Mihomo`'s `HttpService._convertDioError` raises `AuthException` cleanly!

| Method | Path | Service Backing | Response `data` & Exact Compatibility Rules |
|---|---|---|---|
| `GET` | `/api/v1/user/info` | `UserService.GetByID` | `email`, `uuid`, `transfer_enable` (bytes), `last_login_at` (`nil` if `<=0`), `created_at`, `expired_at` (**`nil` if `<=0`**), `banned` (`0`/`1`), `remind_expire` (`0`/`1`), `remind_traffic` (`0`/`1`), `balance` (cents), `commission_balance` (cents), `plan_id`, `discount`, `commission_rate`, `telegram_id`, `avatar_url` (`""`). |
| `GET` | `/api/v1/user/getSubscribe` | `UserService.GetByID`, `PlanService.GetDTOByID`, `TrafficResetService` | `plan_id`, `plan` (full V1 plan object if `plan_id != nil`, incl. `id`, `name`, `transfer_enable` in GiB, `speed_limit`, `description` = `content`, `price` = first available cent price, plus all `*_price`), `token` (`user.Token`), `subscribe_url` (**see §5.3 below!**), `u`, `d`, `transfer_enable` (bytes), `expired_at` (**`nil` if `<=0`**), `next_reset_at` (`nil` if `<=0`), `reset_day`, `email`, `uuid`, `device_limit`, `speed_limit`. |
| `GET` | `/api/v1/user/resetSecurity` | `UserService.RotateCredentials` | `data: "<new_subscribe_url>"` (plain string). |
| `POST` | `/api/v1/user/update` | `UserService.UpdatePreferences` | Parse `remind_expire` & `remind_traffic` via **`flexBool`** (accepts JSON `0`/`1`, `true`/`false`, `"0"`/`"1"`!). Return `data: true`. |
| `GET` | `/api/v1/user/plan/fetch` | `PlanService.ListForUser` (or `GetDTOByID` if `?id=`) | Array of V1 Plan objects (`toV1PlanDTO`): `id`, `group_id` (int, `0` if nil), `name`, `content`, `tags` (`[]string`), `transfer_enable` (**GiB**), `speed_limit`, `device_limit`, `capacity_limit`, `show` (`bool`), `sell` (`bool`), `renew` (`bool`), `reset_traffic_method`, `sort`, `created_at`, `updated_at`, AND top-level nullable cent prices: `month_price`, `quarter_price`, `half_year_price`, `year_price`, `two_year_price`, `three_year_price`, `onetime_price`, `reset_price` (`*int64`, **`nil`/omitted when not set in `plan.Prices`!**). |
| `POST` | `/api/v1/user/coupon/check` | `CouponService.Validate` | Accept `code` + `plan_id` (`flexInt64`, optional) + `period` (optional). Return full `CouponData`: `id`, `code`, `name`, `type`, `value`, `limit_use`, `limit_use_with_user`, **`limit_plan_ids` as `[]string` (nil if empty — NEVER `[]int`!)**, `limit_period` (`[]string`), `started_at`, `ended_at`, `show`, `created_at`, `updated_at`. |
| `GET` | `/api/v1/user/order/fetch` | `OrderService.ListForUser` (up to 100 rows, optional `?status=`) | Array of V1 Order objects with hydrated `plan` (V1 plan object), `period` converted via `model.LegacyPeriodKey(o.Period)` (`month_price`, etc.), `total_amount` (cents), `status`, `trade_no`, `plan_id`, `created_at`, `paid_at`, `discount_amount`, `balance_amount`, `handling_amount`, `surplus_amount`, `refund_amount`. |
| `GET` | `/api/v1/user/order/detail` | `OrderService.GetDetail` (`?trade_no=`) | Single V1 Order object with hydrated `plan` + `payment` + `surplus_orders`. |
| `POST` | `/api/v1/user/order/save` | `OrderService.CreateOrder` | Accept `plan_id` (`flexInt64`), `period` (legacy or canonical; `CreateOrder` normalizes via `NormalizePeriodKey`), `coupon_code`. Return `data: order.TradeNo` (**string!**). |
| `POST` | `/api/v1/user/order/cancel` | `OrderService.Cancel` | Accept `{"trade_no": string}`. Return `data: true`. |
| `GET` | `/api/v1/user/order/getPaymentMethod` | `Payment.ListPublic` | Array of `{id, name, payment, icon, handling_fee_fixed, handling_fee_percent, is_available: true}`. |
| `POST` | `/api/v1/user/order/checkout` | `OrderService.Checkout` | Accept `{"trade_no": string, "method": flexInt64, "token"?: string, "return_url"?: string}` (**`flexInt64` accepts BOTH `"1"` and `1`!**). Return raw Xboard checkout JSON: **`{"type": res.Type, "data": res.Payload}`** (HTTP 200; NO top-level `"status"` key!). |
| `GET` | `/api/v1/user/order/check` | `OrderService.GetByTradeNo` (`?trade_no=`) | `data: order.Status` (**integer** `0..4`). |
| `GET` | `/api/v1/user/order/status` | `OrderService.GetByTradeNo` (`?trade_no=`) | `data: {"isSuccess": status==3\|\|status==4, "isCanceled": status==2, "isPending": status==0\|\|status==1, "message": "<label>"}`. |
| `GET` | `/api/v1/user/invite/fetch` | `InviteService.GetOverview` | `data: {"codes": [{user_id, code, pv, status: ic.Status != 0 (BOOL!), created_at, updated_at}], "stat": [invitedCount, validCommCents, pendingCommCents, commRate, availCommCents]}` (all 5 `int64`). |
| `GET` / `POST` | `/api/v1/user/invite/save` | `InviteService.CreateCode` | For `GET`: return `data: true` (XBoard SDK contract). For `POST`: return created `InviteCode` object with `status: false` (V2Board SDK contract). |
| `GET` | `/api/v1/user/invite/details` (+ alias `/api/v1/user/comm/fetch`) | `InviteService.GetLedger` | Parse `current` (default 1) and `page_size` (default 10, max 100). Return `{"status": "success", "message": "操作成功", "data": [{id, trade_no, order_amount, get_amount, created_at}], "total": total, "error": null}`. |
| `POST` | `/api/v1/user/transfer` (+ alias `/api/v1/user/comm/transfer`) | `InviteService.TransferToBalance` | Accept `transfer_amount` (`flexInt64`, cents). Return `data: true`. |
| `POST` | `/api/v1/user/ticket/withdraw` (+ alias `/api/v1/user/comm/withdraw`) | `InviteService.RequestWithdraw` | Accept `withdraw_method`, `withdraw_account`. Return `data: true`. |
| `GET` | `/api/v1/user/notice/fetch` | `ContentService.ListNotices` | Parse `current` (default 1) and `page_size` (default 20). Return `{"status": "success", "message": "操作成功", "data": [{id, title, content, show: n.Show, img_url, tags, created_at, updated_at}], "total": total, "error": null}`. |
| `GET` | `/api/v1/user/ticket/fetch` | `TicketService.ListForUser` / `GetDetail` | If `?id=` present: return single `TicketDetail` with `id`, `user_id`, `subject`, `level`, `status`, **`reply_status: 1 - t.ReplyStatus`** (legacy polarity: `1`=pending, `0`=replied!), `created_at`, `updated_at`, AND `message`: `[{id, ticket_id, is_me: m.IsMine (BOOL!), message, created_at, updated_at}]`. Else: return `Ticket[]` with same `reply_status` mapping (`1 - t.ReplyStatus`). |
| `POST` | `/api/v1/user/ticket/save` | `TicketService.Create` | Accept `subject`, `level` (`flexInt64`), `message`. Return created `Ticket` object (`id`, `user_id`, `subject`, `level`, `status`, `reply_status: 1`, `created_at`, `updated_at`) — satisfies BOTH `XBoardTicketApi` (`data is Map` -> `Ticket.fromJson`) AND `V2BoardTicketApi`! |
| `POST` | `/api/v1/user/ticket/reply` | `TicketService.ReplyByUser` | Accept `id` (`flexInt64`), `message`. Return `data: true`. |
| `POST` | `/api/v1/user/ticket/close` | `TicketService.Close` | Accept `id` (`flexInt64`). Return `data: true`. |
| `GET` | `/api/v1/user/app/fetch` (+ alias `/api/v1/user/app/info`) | `SettingService` | Return `{name: brandName, icon: logo, description: appDescription}`. |
| `POST` | `/api/v1/user/app/generate` | `SettingService` | Return `{name: brandName, icon: logo, description: appDescription}`. |
| `GET` | `/api/v1/client/subscribe` & `/s/:token` | `SubHandler.serveSubscribe` | Mounted under `{client_prefix}` (and optionally gated under `legacy_bridge.client_bridge` if not already mounted by `sub_bridge`). Auth via `:token` or `?token=` (32-hex); invalid/missing token -> `NeutralNotFound` (404). |

#### Optional Ecosystem Parity Endpoints (Recommended under same `{client_prefix}` / `client_bridge`)
Low-effort thin wrappers over existing Yabox services (~10 lines each) for complete Xboard V1 client compatibility:
- `GET /api/v1/user/comm/config` -> `{is_telegram, telegram_discuss_link, stripe_pk, withdraw_methods, withdraw_close, currency, currency_symbol, commission_distribution_enable, commission_distribution_l1..l3}`
- `GET /api/v1/user/checkLogin` -> `{is_login: true, is_admin?: true}`
- `POST /api/v1/user/changePassword` -> `old_password`, `new_password` -> `data: true`
- `GET /api/v1/user/getStat` -> `[pendingOrders, openTickets, invitedUsers]`
- `GET /api/v1/user/stat/getTrafficLog` -> `[{record_at, u, d, server_rate}]`
- `GET /api/v1/user/server/fetch` -> user-visible server list with ETag/304
- `GET /api/v1/user/knowledge/fetch` & `/api/v1/user/knowledge/getCategory` -> `ContentService`
- `GET /api/v1/user/telegram/getBotInfo` -> `TelegramBotInfo`
- `POST /api/v1/user/gift-card/check` & `/api/v1/user/gift-card/redeem` -> `GiftCardService`

### 5.3 Subscription URL Strategy & Two Required Fixes in `backend/internal/protocol/`

1. **What `subscribe_url` should `GET {prefix}/api/v1/user/getSubscribe` return?**
   - Use Yabox's existing `resolveSubscribeURL(ctx, settings, cfg, c, user.Token)` -> e.g. `https://v5.yamatu.xyz:7001/feed/<32-hex-token>` (Yabox's native stealth `routes.sub_prefix`).
   - **Why `/feed/<token>` is strictly superior to `/api/v1/client/subscribe?token=...` for `Xboard-Mihomo`**:
     1. Zero `/api/v1/client/subscribe` or `/s/` signature on the wire or in client logs.
     2. `SubscriptionDownloader._looksLikeXBoardSubscriptionUrl` returns `false`, so `Xboard-Mihomo` sends **`User-Agent: FlClash`** -> Yabox renders **native ClashMeta/Mihomo YAML** with **all 11 protocols** (including **`anytls`**, **`vless+xhttp`**, `reality`, `hysteria2`, `tuic`, `ss2022`) + `Subscription-Userinfo` in a **single HTTP round-trip** (no Base64->URI conversion, no `anytls` drop, no metadata backfill probe!).
     3. If an operator ever enables `prefer_encrypt: true`, `SubscriptionUrlHelper.extractTokenFromUrl` still extracts the 32-hex token from the last path segment `/feed/<32-hex>` cleanly!
   - Still mount `{client_prefix}/api/v1/client/subscribe` and `{client_prefix}/s/:token` as aliases so manual or legacy links work too.

2. **Protocol Fix #1 — `backend/internal/protocol/render_clash.go:79-107` (Prevent Dangling Group References When 0 Nodes)**:
   - Currently, when `len(proxyNames) == 0`, `Auto` (`url-test`) and `Fallback` (`fallback`) are dropped, leaving `"Auto"` and `"Fallback"` inside `$app_name` (`select`), which fails `Xboard-Mihomo`'s `validateImportedRawConfig`!
   - **Fix**: Two-pass proxy-group pruning in `renderClashFamily`:
     1. Collect valid `keptGroupNames` (and `proxyNames` + builtins `DIRECT`/`REJECT`/`REJECT-DROP`/`PASS`/`COMPATIBLE`).
     2. Filter every remaining group's `proxies` list to remove references to dropped groups; if a `select` group becomes empty after filtering, set `proxies: ["DIRECT"]`.

3. **Protocol Fix #2 — `backend/internal/protocol/sub_engine.go:255, 267, 278` (`Content-Disposition` Filename Header)**:
   - Emit both ASCII fallback `filename="..."` AND RFC 5987 `filename*=UTF-8''...`:
     ```go
     headers["Content-Disposition"] = fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiBrand, encodedBrand)
     ```
   - This makes `SubscriptionDownloader`'s regex `RegExp(r'filename="?([^";\n]+)"?')` (`subscription_downloader.dart:935`) extract the profile label cleanly while preserving full UTF-8 filename support for all other clients.

---

## 6. Operator Deployment Examples (Zero Modification to `Xboard-Mihomo` Code!)

### Option 1 (Recommended): Stealth Path-Prefixed Docking (`0/12 FOFA`, No Root Legacy Routes)

**Yabox `config.yaml`**:
```yaml
routes:
  api_prefix: "/gw"
  console_prefix: "/ops"
  sub_prefix: "/feed"
  node_prefix: "/edge"
  client_prefix: "/c8x2"       # Secret unguessable client prefix!
  hook_prefix: "/cb"
  asset_prefix: "/static"

legacy_bridge:
  node_bridge:
    enabled: false
  sub_bridge:
    enabled: false
  client_bridge:
    enabled: false             # Root /api/v1/* stays 100% 404-blackholed!
```

**Hosted `config.json` (served at `https://confs.yamatu.xyz:7002/config.json`)**:
```json
{
  "panelType": "xboard",
  "dns": {
    "enableDohResolver": true,
    "dohResolverUrl": "https://dns.alidns.com/dns-query"
  },
  "panels": {
    "mihomo": [
      {
        "url": "https://v5.yamatu.xyz:7001/c8x2",
        "description": "主面板"
      }
    ]
  },
  "onlineSupport": []
}
```

### Option 2 (Zero-Config-Change Cutover for Already-Shipped Binaries): UA-Gated Bare-Origin Bridge

When already-distributed clients point at bare `https://v5.yamatu.xyz:7001` with `xboard.config.yaml` UAs:
```yaml
legacy_bridge:
  client_bridge:
    enabled: true
    allowed_hosts:
      - "v5.yamatu.xyz"
    allowed_user_agents:
      - "Mozilla/5.0 (compatible; YOUR_ENCRYPTED_STRING_HERE)"
      - "FlClash/1.0 (Domain Racing Test)"
    sunset_at: "2027-06-01T00:00:00Z"
```
Every scanner or browser hitting `https://v5.yamatu.xyz:7001/api/v1/*` receives byte-for-byte `nginx` 404 (`NeutralNotFound`), while `Xboard-Mihomo` connects unmodified.

---

## 7. Implementation Checklist & Verification Matrix for `mihomo-compat-eng`

1. **Config & Middleware (`backend/internal/config/config.go`, `backend/internal/middleware/node_auth.go` or `client_bridge.go`)**:
   - Add `RoutesConfig.ClientPrefix` (`YABOX_ROUTES_CLIENT_PREFIX`) with prefix collision validation.
   - Add `LegacyBridgeConfig.ClientBridge` (`LegacyClientBridgeConfig`) with `IsClientBridgeActive`, `ParsedClientBridgeCIDRs`, and `LegacyClientBridgeGate()` returning `NeutralNotFound` on any gate mismatch.
2. **Handler (`backend/internal/handler/client_v1.go`, `router.go`, `legacy_bridge.go`)**:
   - Implement `ClientV1Handler` covering all 31 SDK endpoints (#1-#31 + V2Board aliases + optional ecosystem endpoints).
   - Add `flexBool` helper (accepting `0`/`1`/`true`/`false`) for `/api/v1/user/update`.
   - Use `flexInt64` for `method` in `/api/v1/user/order/checkout` and `id`/`plan_id`/`transfer_amount` across POST handlers.
   - Enforce every strict Dart type invariant:
     - Standard envelope: `{"status":"success","message":"操作成功","data":...,"error":null}` (plus `"total"` for `notice/fetch` and `invite/details`).
     - Checkout exception: raw `{"type": -1|0|1, "data": true|"<url>"}` (NO top-level `"status"`).
     - `InviteCode.status`: JSON `bool` (`false` = unused, `true` = used).
     - `TicketMessage.is_me`: JSON `bool`; `Ticket.reply_status`: legacy polarity (`1 - t.ReplyStatus`).
     - `CouponData.limit_plan_ids`: `[]string` or `null` (never `[]int`).
     - `UserInfo.expired_at` & `SubscriptionInfo.expired_at`: `null` when `<= 0`.
     - `Plan`: top-level nullable cent prices (`month_price`..`reset_price`), `transfer_enable` in GiB.
     - `Order`: legacy `period` (`model.LegacyPeriodKey`), `total_amount` in cents, `save` returns `data: "<trade_no>"` string.
     - `Login`: pass `Remember: true`, return `auth_data: "Bearer " + res.AccessToken` and `token: res.SubToken`.
3. **Subscription Rendering Fixes (`backend/internal/protocol/render_clash.go`, `sub_engine.go`)**:
   - Prune dropped group references from `select` groups when 0 nodes exist (falling back to `["DIRECT"]`).
   - Emit `filename="..."; filename*=UTF-8''...` in `Content-Disposition`.
4. **Automated Tests (`backend/internal/handler/mihomo_compat_test.go`)**:
   - **Full Client Lifecycle Test (Stealth Prefix `/c8x2`)**:
     - Domain racing probe `GET /c8x2/api/v1/guest/comm/config` -> `200`, valid `ConfigData`.
     - Register + SendOTP + Forget + Login -> `auth_data` works on all authenticated endpoints.
     - `GET /user/info`, `GET /user/getSubscribe`, `GET /user/resetSecurity`, `POST /user/update` (with `{"remind_traffic": 0}`).
     - `GET /user/plan/fetch` (verify legacy `*_price` in cents & `transfer_enable` in GiB), `POST /user/coupon/check` (verify `limit_plan_ids` are strings!).
     - Full order lifecycle: `POST /user/order/save` -> returns string `trade_no` -> `GET /user/order/fetch` -> `GET /user/order/detail?trade_no=` -> `GET /user/order/getPaymentMethod` -> `POST /user/order/checkout` with **string `"method": "1"`** -> verify raw `{"type":..., "data":...}` -> `GET /user/order/check` + `GET /user/order/status` -> `POST /user/order/cancel`.
     - Invite lifecycle: `GET /user/invite/save` -> `GET /user/invite/fetch` (verify `codes[*].status` is JSON `bool` `false`, `stat` is 5-int array) -> `GET /user/invite/details` -> `POST /user/transfer` -> `POST /user/ticket/withdraw`.
     - Notice & Ticket lifecycle: `GET /user/notice/fetch`, `POST /user/ticket/save`, `GET /user/ticket/fetch`, `GET /user/ticket/fetch?id=` (verify `is_me` is JSON `bool` and `reply_status` polarity), `POST /user/ticket/reply`, `POST /user/ticket/close`.
     - Subscription fetch: BOTH `GET /feed/<token>` (`User-Agent: FlClash` -> ClashMeta YAML with `xhttp-opts`, `anytls`, `Subscription-Userinfo`, `Content-Disposition` `filename=`, AND 0-node case passes without dangling `Auto`/`Fallback` refs!) AND `GET /c8x2/api/v1/client/subscribe?token=<token>` (`User-Agent: v2rayN/6.45` -> Base64 URIs + `Subscription-Userinfo`).
   - **FOFA 0/12 Stealth Tests**:
     - With `routes.client_prefix: "/c8x2"` and `legacy_bridge.client_bridge.enabled: false`: root `/api/v1/guest/comm/config`, `/api/v1/passport/auth/login`, `/api/v1/user/info`, `/api/v1/client/subscribe`, `/s/<token>` return **byte-for-byte identical `NeutralNotFound` (404)** matching `/totally-unknown-path`.
     - With `legacy_bridge.client_bridge.enabled: true` + `allowed_user_agents: ["SecretUA"]`: root `/api/v1/guest/comm/config` with `curl/8.0` or `Mozilla/5.0` returns **byte-for-byte `NeutralNotFound` (404)**, while `User-Agent: SecretUA` returns `200` JSON!
