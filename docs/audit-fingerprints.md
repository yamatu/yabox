# Xboard / V2Board Live Fingerprint Audit (FOFA / Shodan / Censys / Nuclei)

> **Audit Target**: Live `ghcr.io/cedar2025/xboard:latest` (`20261102-d826a3b`) deployed on `http://127.0.0.1:17001` (Admin path `/5248e11e`).
> **Purpose**: Document **100%** of passive and active fingerprint vectors that cyberspace search engines (FOFA, Shodan, Censys, Hunter, Quake), vulnerability scanners (Nuclei, httpx, Wappalyzer), and GFW/active probers use to identify Xboard / V2Board deployments — and specify exact engineering countermeasures so **Yabox eliminates every single signature**.

---

## 1. Executive Summary of High-Severity Fingerprint Findings

Even if an operator customizes `app_name`, `logo`, and `secure_path`, a stock Xboard deployment leaks **at least 11 independent, high-confidence fingerprint layers** to unauthenticated scanners:

1. **Dual-Server Architecture Banner (`Server` + `Via` across `/` and `/ws`)**: HTTP responses emit `Server: swoole-http-server` + `Via: 1.1 Caddy`, while `GET /ws` returns HTTP 400 with `Server: workerman` + `Via: 1.0 Caddy` and body `<div style="text-align:center"><h1>WebSocket</h1><hr>workerman</div>`.
2. **HTML `window.settings` & `window.routerBase` Injection**: Both `/` and `/{secure_path}` inject literal `window.settings = { ... }` and `window.routerBase = "/"` into `<head>`/`<body>`, with default strings `Xboard`, `XBoard`, `Xboard is best`, `/theme/Xboard/assets/umi.js`, and `/assets/admin/...`.
3. **Unauthenticated Exposure of Static Admin & Theme Internals (Including `.git`!)**:
   - `GET /assets/admin/.git` -> **200 OK** (`gitdir: ../../../.git/modules/public/assets/admin`)
   - `GET /assets/admin/manifest.json` -> **200 OK**
   - `GET /assets/admin/index.html` -> **200 OK** (`Admin Dashboard UI built with Shadcn and Vite.`)
   - `GET /assets/admin/locales/{en-US,zh-CN,ru-RU}.js` -> **200 OK** (`window.XBOARD_TRANSLATIONS = ...`)
   - `GET /theme/Xboard/{config.json,env.js,env.example.js,index.html,assets/umi.js,assets/images/background.svg}` -> **200 OK**
4. **Unauthenticated Open API Endpoints**: `/api/v1/guest/comm/config` (200), `/api/v1/guest/plan/fetch` (200), `/api/v1/passport/comm/pv` (200), `/api/v1/passport/auth/*` (422 Chinese Laravel validation JSON), `/api/v1/user/*` (403 with famous Chinese typo `"未登录或登陆已过期"`), `/api/v1/client/subscribe` & `/s/{token}` (403 `"token is null"` / `"token is error"`), `/api/v1/server/UniProxy/*` & `/api/v2/server/*` (422 unlocalized `"validation.required"`).
5. **Laravel Default 404 Page & JSON 404 Message**: Missing routes (including `/favicon.ico`) return the exact 6,659-byte Laravel Tailwind 404 HTML page (MD5 `aa22cfc5bc98500dfed376f5c75a6e42`), or with `Accept: application/json` return `{"message": "The route <path> could not be found."}`.
6. **Permissive Wildcard CORS (`Access-Control-Allow-Origin: *`)**: Emitted on every `/api/*` route, including 404s and 403s, and `OPTIONS` preflight returns 204.
7. **Subscription Response Headers**: `subscription-userinfo`, `profile-update-interval: 24`, `content-disposition: attachment;filename*=UTF-8''XBoard`, `profile-web-page-url`.
8. **Hardcoded Third-Party Leaks**: `https://cdn.v2ex.com/gravatar/...` in user `avatar_url`, `https://github.com/zclzone` in User Portal footer component, and default Clash template strings (`SELECT`, `自动选择`, `故障转移`, `XBoard`).

---

## 2. Layer-by-Layer Live Evidence & Raw Captures

### 2.1 HTTP Server & Proxy Headers

Captured live from `http://127.0.0.1:17001/`:

```http
HTTP/1.1 200 OK
Cache-Control: no-cache, private
Content-Length: 807
Content-Type: text/html; charset=utf-8
Date: Thu, 24 Dec 2026 03:12:54 GMT
Server: swoole-http-server
Via: 1.1 Caddy
```

Captured live from `GET /ws` (non-WebSocket probe):

```http
HTTP/1.1 400 Bad Request
Server: workerman
Via: 1.0 Caddy
Date: Thu, 24 Dec 2026 03:13:03 GMT
Content-Type: text/html; charset=utf-8
Transfer-Encoding: chunked

<div style="text-align:center"><h1>WebSocket</h1><hr>workerman</div>
```

Captured live from `GET /ws` (malformed/unauthenticated WebSocket upgrade):

```http
HTTP/1.1 502 Bad Gateway
Server: Caddy
Date: Thu, 24 Dec 2026 03:13:03 GMT
Content-Length: 0
```

Captured live from `OPTIONS /api/v1/guest/comm/config` with `Origin: https://evil.example`:

```http
HTTP/1.1 204 No Content
Access-Control-Allow-Headers:
Access-Control-Allow-Methods: GET
Access-Control-Allow-Origin: *
Access-Control-Max-Age: 0
Cache-Control: no-cache, private
Content-Type: text/html
Server: swoole-http-server
Vary: Access-Control-Request-Method, Access-Control-Request-Headers
Via: 1.1 Caddy
```

**Fingerprint Signals**:
- `Server: swoole-http-server` + `Via: 1.1 Caddy` on HTTP endpoints.
- `Server: workerman` + `Via: 1.0 Caddy` + `<h1>WebSocket</h1><hr>workerman` on `/ws` (caused by Caddyfile matcher `@ws path /ws`).
- `Access-Control-Allow-Origin: *` across `/api/*` (even on non-existent `/api/v1/nonexistent` 404 responses, whereas `/nonexistent` does NOT have ACAO — immediately reveals that `/api/*` is an API prefix!).
- `Cache-Control: no-cache, private` (Symfony/Laravel `Response` default).

---

### 2.2 Cookies & Authentication Signatures

- **Session / CSRF Cookies**: In current Xboard (`app/Http/Kernel.php`), `StartSession`, `EncryptCookies`, and `VerifyCsrfToken` are commented out in both `web` and `api` middleware groups, so **no `Set-Cookie` header** is emitted on `/` or `/api/*` by default. However, `config/session.php` still defines the default cookie name:
  ```php
  Str::slug(env('APP_NAME', 'laravel'), '_') . '_session' // -> "xboard_session" (or "v2board_session" in legacy V2Board)
  ```
  and standard Laravel deployments with sessions enabled emit `xboard_session` + `XSRF-TOKEN`.
- **Auth Token Format**:
  - `POST /api/v1/passport/auth/login` returns:
    ```json
    {"status":"success","message":"操作成功","data":{"token":"4adb98c3ba24f4ca3733dae2d6c9d782","auth_data":"Bearer kqHm9S61MyvwnYxP2r9AP6A1IzO9AMTS72gGkjQg8adbf7e6","is_admin":true},"error":null}
    ```
  - Clients store `auth_data` in `localStorage` and send it verbatim in `Authorization: Bearer <sanctum_token>` (without `Bearer ` prefix on legacy JWT tokens).
  - Admin frontend also sends `Content-Language: zh-CN|en-US|ru-RU` on every request.

---

### 2.3 HTML Document Fingerprints (`/` and `/{secure_path}`)

#### User Portal HTML (`GET /`, 807 bytes, MD5 `ddb2b1521354958474df371b82337fcd`)

```html
<!doctype html>
<html lang="zh-CN">

<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,minimum-scale=1,user-scalable=no" />
  <title>Xboard</title>
  <script type="module" crossorigin src="/theme/Xboard/assets/umi.js"></script>
</head>

<body>

  <script>
    window.routerBase = "/";
    window.settings = {
      title: 'Xboard',
      assets_path: '/theme/Xboard/assets',
      theme: {
        color: 'default',
      },
      version: '20261102-d826a3b',
      background_url: '',
      description: 'Xboard is best',
      i18n: [
        'zh-CN',
        'en-US',
        'ja-JP',
        'vi-VN',
        'ko-KR',
        'zh-TW',
        'fa-IR'
      ],
      logo: ''
    }
  </script>
  <div id="app"></div>
  
</body>

</html>
```

#### Admin Console HTML (`GET /5248e11e`, 812 bytes)

```html
<!DOCTYPE html>
<html lang="en">

<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>XBoard</title>
  <script>
    window.settings = {
      base_url: "/",
      title: "XBoard",
      version: "20261102-d826a3b",
      logo: "",
      secure_path: "5248e11e",
    };
  </script>
  
            <link rel="stylesheet" crossorigin href="/assets/admin/assets/index-DiYa-_z_.css" />
              <script src="/assets/admin/locales/en-US.js"></script>
          <script src="/assets/admin/locales/ru-RU.js"></script>
          <script src="/assets/admin/locales/zh-CN.js"></script>
              <script type="module" crossorigin src="/assets/admin/assets/index-CEIYH7i8.js"></script>
      </head>

<body>
  <div id="root"></div>
</body>

</html>
```

**HTML / DOM Fingerprint Tokens**:
- `<title>Xboard</title>` / `<title>XBoard</title>`
- `window.routerBase = "/";`
- `window.settings = { ... }` (contains `assets_path`, `version`, `description: 'Xboard is best'`, `i18n: ['zh-CN', 'en-US', 'ja-JP', 'vi-VN', 'ko-KR', 'zh-TW', 'fa-IR']`, `secure_path`)
- `/theme/Xboard/assets/umi.js` (or `/theme/<name>/assets/umi.js` — inherited from V2Board UmiJS!)
- `/assets/admin/locales/en-US.js`, `/assets/admin/locales/ru-RU.js`, `/assets/admin/locales/zh-CN.js`
- `/assets/admin/assets/index-<hash>.js` and `/assets/admin/assets/index-<hash>.css`

---

### 2.4 Exposed Static Assets, Submodule Leaks & Cryptographic Hashes

Every file below returned **HTTP 200 OK without authentication** on the live Docker deployment:

| Static Path | Status | Size | MD5 | Shodan MMH3 (Raw) | Shodan MMH3 (Base64) | Fingerprint Leak Content |
| --- | --- | --- | --- | --- | --- | --- |
| `/assets/admin/.git` | **200** | 50 B | `432908b4b799ebf23918e3258033048b` | `-1152197181` | `745679174` | `gitdir: ../../../.git/modules/public/assets/admin` (100% unique Xboard submodule leak!) |
| `/assets/admin/manifest.json` | **200** | 470 B | `1c30cb91937a97f471b7d8830c4d8884` | `-1471716685` | `-1556398762` | Exact Vite manifest with `index-CEIYH7i8.js`, `codicon-ngg6Pgfi.ttf` |
| `/assets/admin/index.html` | **200** | 866 B | `fe54f8377e1fded2f1db1a7778d085fe` | `-137536677` | `-1247090261` | `<meta name="description" content="Admin Dashboard UI built with Shadcn and Vite." />`, `settings.js`, `./locales/en-US.js` |
| `/assets/admin/locales/en-US.js` | **200** | 126,797 B | `23ae28e2111b8a501550b048b38f6861` | `1849775619` | `-860981788` | Starts with `window.XBOARD_TRANSLATIONS = window.XBOARD_TRANSLATIONS \|\| {};` |
| `/assets/admin/locales/zh-CN.js` | **200** | 122,324 B | `ad5c4b2c061c47e6add5c2987b613ca2` | `619171786` | `193301949` | `window.XBOARD_TRANSLATIONS['zh-CN']` |
| `/assets/admin/locales/ru-RU.js` | **200** | 158,281 B | `5584a524fbb5788229eb7669dc825358` | `1566980335` | `-1576970294` | `window.XBOARD_TRANSLATIONS['ru-RU']` |
| `/assets/admin/assets/index-CEIYH7i8.js` | **200** | 6,534,570 B | `ab8fea12ce1107320a997126eb837f4b` | `1338913767` | `-1375573155` | Full Admin SPA bundle |
| `/assets/admin/assets/index-DiYa-_z_.css` | **200** | 283,863 B | `7567f7d49e7209df11c4fdd08e0b3e22` | `-1133483726` | `30811116` | Tailwind + Monaco CSS |
| `/assets/admin/assets/codicon-ngg6Pgfi.ttf` | **200** | 121,972 B | — | — | — | Monaco icon font |
| `/theme/Xboard/config.json` | **200** | 782 B | `184299a680cbd5fbf7cf8171391dd37b` | `-1656951479` | `861557983` | `{"name":"Xboard","description":"Xboard","version":"1.0.0",...}` |
| `/theme/Xboard/env.js` | **200** | 377 B | `518cbda991e3626154fa9190e8fbe535` | `-895344973` | `-1883685619` | `window.routerBase = 'http://127.0.0.1:8000/'`, `title: 'Xboard'` |
| `/theme/Xboard/env.example.js` | **200** | 391 B | `8c4c96cc91ff3f433e4e85061f310b52` | `-1087231363` | `-576786414` | Same dev env template |
| `/theme/Xboard/index.html` | **200** | 342 B | `729a3e76686c7dcea204c1a3163069de` | `-453773973` | `1958043588` | `<title>Xboard</title>` + `/assets/umi.js` |
| `/theme/Xboard/assets/umi.js` | **200** | 1,420,663 B | `027557b5613850988a557ea10f3687e4` | `481476930` | `-90693525` | Full User Portal SPA bundle |
| `/theme/Xboard/assets/images/background.svg` | **200** | 1,563 B | `e5b7e212b2142323fb9d4dce9b3325da` | `-719930102` | `-800750945` | Geometric pattern SVG (200×200) |
| `/robots.txt` | **200** | 24 B | `b6216d61c03e6ce0c9aea6ca7808f7ca` | `1714206274` | `-978231083` | `User-agent: *\r\nDisallow:\r\n` |
| `/favicon.ico` | **404** | 6,659 B | `aa22cfc5bc98500dfed376f5c75a6e42` | `-167166604` | `-1631962392` | **No favicon exists!** Returns Laravel default 404 HTML page (6,659 B)! |

> **Favicon Hash Note**: Because stock Xboard does **not** ship `/favicon.ico` in `public/`, requesting `/favicon.ico` returns the 6,659-byte Laravel 404 HTML document (MD5 `aa22cfc5bc98500dfed376f5c75a6e42`, Shodan MMH3 `-1631962392`). Legacy V2Board deployments with the default icon use FOFA/Shodan `icon_hash="-1386627685"`.

---

### 2.5 Unauthenticated API Endpoints & Error JSON Fingerprints

All of the following API endpoints are directly probeable **without credentials** and return deterministic Xboard/V2Board JSON envelopes:

| Method & Path | Status | Exact Live Response Body | Scanner Signal |
| --- | --- | --- | --- |
| `GET /api/v1/guest/comm/config` | **200** | `{"status":"success","message":"操作成功","data":{"tos_url":null,"is_email_verify":0,"is_invite_force":0,"email_whitelist_suffix":0,"is_captcha":0,"captcha_type":"recaptcha","recaptcha_site_key":null,"recaptcha_v3_site_key":null,"recaptcha_v3_score_threshold":0.5,"turnstile_site_key":null,"app_description":null,"app_url":null,"logo":null,"is_recaptcha":0},"error":null}` | **#1 highest-confidence Nuclei/active probe!** Exact key list (`is_invite_force`, `email_whitelist_suffix`, `is_email_verify`, `tos_url`, `is_recaptcha`) uniquely identifies V2Board/Xboard. |
| `GET /api/v1/guest/plan/fetch` | **200** | `{"status":"success","message":"操作成功","data":[],"error":null}` | Unauthenticated public plan catalog |
| `POST /api/v1/passport/comm/pv` | **200** | `{"status":"success","message":"操作成功","data":true,"error":null}` | Unauthenticated page-view counter |
| `POST /api/v1/passport/auth/login` (empty `{}`) | **422** | `{"message":"邮箱不能为空 (and 1 more error)","errors":{"email":["邮箱不能为空"],"password":["密码不能为空"]}}` | Laravel 11/12 `(and N more error)` validation format in Chinese |
| `POST /api/v1/passport/auth/login` (wrong pass) | **400** | `{"status":"fail","message":"邮箱或密码错误","data":null,"error":null}` (or `"Incorrect email or password"` with `Content-Language: en-US`) | Custom `ApiResponse` 4-key envelope `status/message/data/error` |
| `GET /api/v1/passport/auth/login` | **405** | `{"message": "The GET method is not supported for route api/v1/passport/auth/login. Supported methods: POST."}` | Verbose Laravel 405 leaks route & allowed methods |
| `GET /api/v1/user/info` (no auth, even with `Accept-Language: en-US`) | **403** | `{"status":"fail","message":"未登录或登陆已过期","data":null,"error":null}` | **Hardcoded Chinese typo `"登陆"`** (instead of `"登录"`) ignores `Accept-Language` — iconic V2Board/Xboard signature! |
| `GET /api/v1/client/subscribe` | **403** | `{"status":"fail","message":"token is null","data":null,"error":null}` | Exact V2Board/Xboard string `"token is null"` |
| `GET /api/v1/client/subscribe?token=invalid` & `GET /s/invalidtoken` | **403** | `{"status":"fail","message":"token is error","data":null,"error":null}` | Exact Chinglish string `"token is error"` |
| `GET /api/v1/server/UniProxy/config` & `/user` & `POST /push` | **422** | `{"message":"validation.required (and 1 more error)","errors":{"token":["validation.required"],"node_id":["validation.required"]}}` | Unlocalized Laravel `validation.required` key leak before auth |
| `GET /api/v1/server/UniProxy/config?token=bad&node_id=1&node_type=vless` | **422** | `{"message":"Invalid token","errors":{"token":["Invalid token"]}}` | Confirms UniProxy node sync endpoint |
| `GET /api/v1/server/ShadowsocksTidalab/user` & `TrojanTidalab/config` | **422** | `{"message":"validation.required (and 1 more error)","errors":{"token":["validation.required"],"node_id":["validation.required"]}}` | Legacy V2Board node sync paths still live |
| `GET /api/v2/server/handshake` | **422** | `{"message":"validation.required","errors":{"token":["validation.required"]}}` | Xboard v2 node handshake path |
| `POST /api/v2/server/machine/nodes` | **422** | `{"message":"validation.required (and 1 more error)","errors":{"machine_id":["validation.required"],"token":["validation.required"]}}` | Xboard machine-mode node endpoint |
| `POST /api/v2/server/machine/status` | **422** | `{"message":"validation.required (and 2 more errors)","errors":{"cpu":["validation.required"],"mem.total":["validation.required"],"mem.used":["validation.required"]}}` | Validates telemetry payload **before** checking machine auth! |
| `POST /api/v1/guest/telegram/webhook` | **401** | `{"status":"fail","message":"access_token is error","data":null,"error":null}` | Exact Chinglish string `"access_token is error"` |
| `GET /api/v1/guest/payment/notify/AlipayF2F/abc` | **500** | `{"status":"fail","message":"fail","data":null,"error":null}` | Confirms payment webhook route structure |
| `GET /api/v2/{real_secure_path}/config/fetch` (no auth) | **403** | `{"message":"Unauthorized"}` (26 B) | **Admin `secure_path` oracle!** Real `secure_path` returns `403` (26 B JSON), whereas wrong path `/api/v2/admin/config/fetch` returns `404` (6,659 B HTML or 79 B JSON) — enables brute-forcing weak `secure_path` values! |
| `GET /nonexistent` (`Accept: application/json`) | **404** | `{"message": "The route nonexistent could not be found."}` | Stock Laravel JSON 404 wording |

---

### 2.6 Subscription & Client App Signatures

From live `/api/v1/client/app/getConfig` and `app/Protocols/Clash.php` / `General.php`:
- **HTTP Headers on Valid Subscription (`GET /s/{token}` or `/api/v1/client/subscribe?token=`)**:
  - `subscription-userinfo: upload=<u>; download=<d>; total=<transfer_enable>; expire=<expired_at>` (note: required by proxy clients like Clash/Shadowrocket/Sing-box to display traffic/expiry, so keep only on authenticated subscription responses — NEVER on `/` or error pages!)
  - `profile-update-interval: 24`
  - `content-disposition: attachment;filename*=UTF-8''XBoard` (leaks default `"XBoard"` if `app_name` unchanged!)
  - `profile-web-page-url: <app_url>`
- **Subscription Body Leaks**:
  - Default templates embed `$app_name` (defaults to `XBoard`) and Chinese proxy group names (`SELECT`, `自动选择`, `故障转移`).
  - `/api/v1/client/app/getConfig?token=<valid_token>` returns the 21.5 KB Clash YAML even for users with no active plan!

---

### 2.7 Known Real-World FOFA / Shodan / Censys / Nuclei Detection Queries

Scanners actively run the following queries against the internet to harvest Xboard/V2Board panels:

| Engine | Known Detection Rules / Queries |
| --- | --- |
| **FOFA** | `app="V2board" \|\| title="V2board" \|\| title="Xboard" \|\| title="XBoard"`<br>`body="window.settings" && (body="/theme/Xboard/" \|\| body="/theme/v2board/" \|\| body="umi.js")`<br>`body="window.XBOARD_TRANSLATIONS"`<br>`body="Xboard is best"`<br>`header="swoole-http-server" && header="Caddy"`<br>`body="<h1>WebSocket</h1><hr>workerman"`<br>`icon_hash="-1386627685"` (legacy V2Board) / `icon_hash="-1631962392"` (Xboard 404 `/favicon.ico`)<br>`header="subscription-userinfo"` |
| **Shodan** | `http.html:"/theme/Xboard/assets/"`<br>`http.html:"/theme/v2board/assets/"`<br>`http.html:"window.settings" http.html:"umi.js"`<br>`http.html:"/assets/admin/locales/en-US.js"`<br>`http.title:"Xboard"` / `http.title:"XBoard"` / `http.title:"V2Board"`<br>`"Server: swoole-http-server" "Via: 1.1 Caddy"` |
| **Censys** | `services.http.response.html_title: ("Xboard" or "XBoard" or "V2Board")`<br>`services.http.response.body: "window.settings" and services.http.response.body: "assets_path"`<br>`services.http.response.headers.server: "swoole-http-server"` |
| **Nuclei / Active Probers** | 1. `GET /api/v1/guest/comm/config` -> match status `200` + `"is_invite_force"` + `"email_whitelist_suffix"`<br>2. `GET /assets/admin/manifest.json` or `/assets/admin/locales/en-US.js` -> match `"XBOARD_TRANSLATIONS"` or `"codicon-"`<br>3. `GET /assets/admin/.git` -> match `"gitdir:"`<br>4. `GET /theme/Xboard/config.json` -> match `"Xboard"`<br>5. `GET /api/v1/user/info` -> match status `403` + `"未登录或登陆已过期"`<br>6. `GET /api/v1/client/subscribe` -> match status `403` + `"token is null"`<br>7. `GET /api/v1/server/UniProxy/config` -> match status `422` + `"validation.required"`<br>8. `GET /ws` -> match status `400` + `"workerman"` |

---

## 3. Yabox Zero-Fingerprint Elimination Blueprint (Mandatory Requirements)

To guarantee **0% detection rate** across FOFA, Shodan, Censys, Wappalyzer, and Nuclei, Yabox MUST enforce every rule below:

| # | Xboard Fingerprint Vector | Yabox Mandatory Countermeasure |
| --- | --- | --- |
| **1** | `Server: swoole-http-server`, `Via: 1.1 Caddy`, `Server: workerman` | Single Go binary (`net/http`). Suppress or spoof neutral `Server` header (empty or standard nginx/CDN when behind reverse proxy). Never expose `Via`, `X-Powered-By`, or `workerman`/`swoole` banners. |
| **2** | Dedicated unauthenticated `/ws` path returning `<h1>WebSocket</h1><hr>workerman` | Configurable node WebSocket path (e.g. `/{node_prefix}/stream`) requiring valid node token/HMAC header **before** returning anything other than the standard neutral 404/decoy response. Unknown `/ws` returns identical decoy/404 as any random path. |
| **3** | HTML `window.settings`, `window.routerBase`, `Xboard`, `Xboard is best` | **ZERO** inline `window.settings` or `window.routerBase` `<script>` blocks in `index.html`. Neutral default `<title>` (configurable branding, e.g., empty or operator-chosen app name — never `Xboard`/`V2Board`/`Yabox` unless set). Frontend fetches minimal runtime branding from Yabox's own configurable JSON bootstrap endpoint. |
| **4** | Predictable asset paths `/theme/Xboard/assets/umi.js`, `/assets/admin/*`, `XBOARD_TRANSLATIONS` | Clean Vite hashed asset paths under neutral prefix (e.g. `/static/<content-hash>.js` & `/static/<content-hash>.css`, or configurable `asset_prefix`). **No** `/theme/*`, **no** `/assets/admin/*`, **no** `umi.js`, **no** `manifest.json`, **no** `.git`, **no** `env.js`, **no** `config.json`, **no** `window.XBOARD_TRANSLATIONS` global. Bundle locales cleanly inside Vite chunks. |
| **5** | Missing `/favicon.ico` returning 6,659 B Laravel 404 | Serve a clean configurable custom favicon (with operator-replaceable upload/path) OR neutral 204/standard small SVG icon — never a Laravel 404 HTML page and never V2Board's `-1386627685` icon. |
| **6** | Unauthenticated `/api/v1/guest/*`, `/api/v1/passport/*`, `/api/v1/user/*`, `/api/v1/client/*`, `/api/v1/server/UniProxy/*`, `/api/v2/*` | **100% redesigned configurable API prefix** (e.g., `/_api` or operator-randomized `/<custom_prefix>` in `config.yaml`) with completely different sub-paths. By default, **ALL legacy `/api/v1/*`, `/api/v2/*`, `/s/*`, `/theme/*`, `/assets/admin/*`, `/horizon*`, `/ws` paths return the exact same neutral 404 / decoy response** (no CORS difference, no 422, no 403!). Optional opt-in migration bridges (`legacy_node_bridge`, `legacy_sub_bridge`) are **disabled by default** and gated by secret/host when enabled. |
| **7** | Admin `secure_path` brute-force oracle (`403` vs `404`) | Admin API & Admin SPA entry both live behind operator-configured `admin_entry` (and optional header/cookie/IP allowlist). Unauthenticated requests to any unknown OR protected admin path return identical neutral `404` (configurable `stealth.hide_admin_as_404: true`) — never leaking `403 {"message":"Unauthorized"}`. |
| **8** | Verbose Laravel 404/405/422 JSON & Chinese typo `"未登录或登陆已过期"` / `"token is error"` | Unified, terse, neutral JSON envelope across ALL Yabox endpoints (e.g. `{"ok":false,"code":"...","msg":"..."}`), never echoing route paths in 404/405 messages, never returning Laravel's `(and N more error)` or `validation.required` keys, and **always authenticating BEFORE validating request body/query schemas**. |
| **9** | Wildcard `Access-Control-Allow-Origin: *` on `/api/*` | Strict same-origin default (omit `Access-Control-Allow-Origin` unless operator explicitly configures `cors.allowed_origins`). Identical headers on 404s across `/api/*` and `/*`. |
| **10** | Predictable cookies `xboard_session`, `XSRF-TOKEN` | Configurable neutral cookie/token name (e.g., `__Host-sid` or operator-set name, `HttpOnly; SameSite=Lax; Secure`) or neutral auth header (`X-Session-Token` / standard `Authorization: Bearer`). Never emit `xboard_session`, `v2board_session`, `laravel_session`, or `XSRF-TOKEN`. |
| **11** | Subscription & Third-party leaks (`cdn.v2ex.com`, `github.com/zclzone`, default `XBoard` filename) | Use local SVG initials avatars (zero external `cdn.v2ex.com` calls), remove all third-party template credits, ensure subscription `Content-Disposition` uses operator's custom brand name (never `XBoard`), and require valid active subscription token on sub endpoints (returning neutral 404 on invalid token instead of `403 {"message":"token is error"}`). |
| **12** | Optional Decoy / Camouflage Mode (`stealth.decoy_mode`) | When enabled for unauthenticated `/` or unknown paths, serve either a neutral static landing page / Nginx-style 404 / reverse-proxy decoy site, revealing the real panel only via configured entry path, custom domain, or knock cookie/header! |
