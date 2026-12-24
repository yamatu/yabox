# Yabox Master System Architecture

> **Status:** Authoritative Engineering Specification (Phase 1B)
> **Project Root:** `C:\Users\98434\Desktop\yabox`
> **Baseline Compatibility Target:** Upstream Xboard (`commit d826a3b`, live `20261102-d826a3b`)
> **Companion Specs:** [API_SPEC.md](API_SPEC.md) · [MIGRATION_SPEC.md](MIGRATION_SPEC.md) · [audit-schema.md](audit-schema.md) · [audit-backend.md](audit-backend.md) · [audit-live-ui.md](audit-live-ui.md) · [audit-fingerprints.md](audit-fingerprints.md)

---

## 1. Architectural Vision & Core Principles

Yabox is a ground-up Go 1.25+ and React 18/TypeScript rewrite of Xboard designed around four non-negotiable engineering goals:

1. **Zero Cyberspace Fingerprints (0% FOFA / Shodan / Censys / Nuclei / Wappalyzer Detection):**
   Every single passive and active fingerprint identified in [audit-fingerprints.md](audit-fingerprints.md) (12 vectors) is eliminated structurally—not merely patched over. Dynamic route prefixes, zero HTML config injection, opaque hash-only asset bundles, unique per-deployment favicons, neutral error envelopes, strict same-origin CORS, and uniform 404/decoy responses make an unauthenticated Yabox deployment indistinguishable from a generic modern web app or benign static site.
2. **100%+ Functional Parity with Xboard (User Portal + Closed-Source Admin Console + Node/Subscription Engines):**
   Full feature parity across all 18 closed-source Admin Console modules, all 10 User Portal pages **plus** the 3 backend-only features missing from Xboard's stock theme (User Gift Card Redemption, Active Sessions Security Panel, Magic-Link Login), all 11 proxy protocols, all 11 subscription client serializers, all 6 payment gateways + Telegram bot, and real-time node WebSocket synchronization.
3. **Seamless Drop-In Xboard Migration:**
   Direct read/write compatibility with existing Xboard MySQL/MariaDB/PostgreSQL/SQLite `v2_*` databases (including Laravel `$2y$` bcrypt hashes, legacy hashes, SS2022 `created_at` server key derivation, `v2_plan.prices` yuan-vs-cents translation, mixed Unix/SQL timestamps, and JSON schemas), plus `yabox migrate` CLI, Admin Migration Wizard, opt-in hardened transition bridges (disabled by default), and automatic V2bX/XrayR/xboard-node config generation.
4. **Operational Simplicity & Hardened Security:**
   Replaces Xboard's 5-process PHP runtime (`Caddy + Swoole/Octane + Horizon + Workerman + Redis`) with a **single static Go binary** (`CGO_ENABLED=0`) containing the HTTP server, native Go WebSocket hub, in-process worker pools + cron scheduler, and SPA static host—running either standalone (SQLite + in-memory cache) or scaled horizontally (MySQL/PostgreSQL + Redis)—while fixing all 13 security vulnerabilities and functional bugs documented in [audit-backend.md](audit-backend.md) §9.

---

## 2. High-Level System Architecture

```mermaid
flowchart TB
    Client["Browsers / Proxy Clients / Proxy Nodes / Payment & TG Hooks"]
    Edge["Optional Stealth Reverse Proxy (Nginx / Caddy / CDN)"]

    subgraph Yabox["Single Go Binary (yabox)"]
        StealthMW["Stealth Middleware\nHeader Sanitizer · Neutral 404/Decoy · CORS Guard"]
        Router["Gin Engine (ReleaseMode)\nDynamic Prefixes from config.yaml"]

        SPA["SPA Static Host\nIn-Memory Token Rewrite\nDynamic Title & Unique Favicon"]
        PubAuth["Public & Auth Handlers\n{api}/pub/* · {api}/session/*"]
        Portal["User Portal Handlers\n{api}/me/*"]
        Console["Operator Console Handlers\n{api}/{console_slug}/*"]
        SubEng["Subscription Engine\n{sub}/:token (11 Clients × 11 Protocols)"]
        NodeSync["Node HTTP & WS Hub\n{node}/* · {node}/stream (gorilla/websocket)"]
        Hooks["Webhook Handlers\n{hook}/pay/* · {hook}/tg/*"]
        Bridge["Opt-In Legacy Bridge\n(DISABLED by default; Host/CIDR/Header gated)"]

        Services["Domain Services Layer\nAuth · User · Plan · Order · Coupon · GiftCard · Invite\nTicket · Notice · Knowledge · Server · Machine · DeviceState\nTrafficReset · Stat · Mail · Telegram · Payment · Migrate"]
        Jobs["In-Process Worker Pool & Cron Scheduler (robfig/cron/v3)\nTraffic · Stat · OrderExpiry · Commission · Reset · Reminders"]
    end

    DB[("SQL Database (GORM)\nMySQL / MariaDB / PostgreSQL / SQLite\nv2_* Schema Compatible")]
    Cache[("Cache & PubSub Adapter\nRedis (Cluster/HA) OR In-Memory")]

    Client --> Edge --> StealthMW --> Router
    Router --> SPA
    Router --> PubAuth & Portal & Console & SubEng & NodeSync & Hooks & Bridge
    PubAuth & Portal & Console & SubEng & NodeSync & Hooks & Bridge --> Services
    Services --> Jobs
    Services --> DB & Cache
    Jobs --> DB & Cache
```

---

## 3. Stealth & Anti-Fingerprint Architecture (`internal/stealth/`)

Every rule below is **mandatory** and enforced centrally so individual handlers cannot accidentally leak fingerprints.

### 3.1 The 12-Layer Zero-Fingerprint Defense Matrix

| Layer | Threat / Xboard Signature | Yabox Structural Implementation |
|---|---|---|
| **1. Server Banners** | `Server: swoole-http-server`, `Via: 1.1 Caddy`, `Server: workerman`, `X-Powered-By` | Go `net/http` with `StealthHeadersMiddleware`: strips `X-Powered-By`, `Via`; sets `Server` to `cfg.Stealth.ServerHeader` (default empty `""`, suppressed via `w.Header()["Server"] = nil`); replaces Symfony `Cache-Control: no-cache, private` with explicit per-route cache headers. |
| **2. Configurable Route Prefixes** | Hardcoded `/api/v1/*`, `/api/v2/*`, `/s/*`, `/ws`, `/theme/*`, `/assets/admin/*` | All 6 mount prefixes live in `config.yaml` (`routes.api_prefix` `/gw`, `routes.console_prefix` `/ops`, `routes.sub_prefix` `/feed`, `routes.node_prefix` `/edge`, `routes.hook_prefix` `/cb`, `routes.asset_prefix` `/static`). Operators can randomize every prefix without recompiling frontend or backend. |
| **3. Zero HTML Config Injection** | `window.settings`, `window.routerBase`, `window.XBOARD_TRANSLATIONS`, `Xboard is best` | `frontend/index.html` contains **zero inline `<script>` tags** and zero brand/framework strings. At startup, `internal/stealth/spa.go` loads `dist/` into memory, substitutes only three opaque placeholder tokens inside the compiled JS entry bundle (`__APP_API_PREFIX__`, `__APP_CONSOLE_PREFIX__`, `__APP_AUTH_HEADER__`), and sets `<title>` and `<link rel="icon">` from neutral operator branding (default `"Portal"`). |
| **4. Zero Admin Path Oracle** | `GET /api/v2/{real_secure_path}/*` -> `403`, wrong path -> `404` | When `stealth.hide_console_as_404` is `true` (default), **unauthenticated or non-admin requests** to `{api}/{console_slug}/*` AND `{console_prefix}` return the exact byte-for-byte neutral 404/decoy response used by Gin `NoRoute`. Attackers cannot distinguish valid vs invalid console slugs. |
| **5. Auth Before Validation** | `GET /api/v1/server/UniProxy/config` -> `422 validation.required` without token | Node HTTP endpoints (`{node}/*`), Node WebSocket (`{node}/stream`), Console endpoints, and Legacy Bridge endpoints authenticate credentials (and host/CIDR/header gates) **before** parsing or validating any request schema. Failed auth on stealth endpoints returns neutral `404` (never `422` or `400 workerman`). |
| **6. Neutral Legacy Path Blackhole** | Probes against `/api/v1/*`, `/api/v2/*`, `/s/*`, `/ws`, `/theme/*`, `/assets/admin/*`, `/horizon*` | By default, all legacy paths hit `stealth.NeutralNotFoundHandler`—identical status code, identical headers, zero CORS headers, zero body distinction from `/random-nonexistent-path`. |
| **7. Strict Same-Origin CORS** | `Access-Control-Allow-Origin: *` on `/api/*` (revealing API prefix even on 404s) | CORS headers are **omitted completely** unless `stealth.cors_allowed_origins` explicitly matches the request `Origin`. Unknown paths under `{api}/*` never emit CORS headers. |
| **8. Per-Instance Unique Favicon** | Missing `/favicon.ico` returning 6,659 B Laravel 404 (MMH3 `-1631962392`) or V2Board `-1386627685` | `internal/stealth/favicon.go` serves operator's custom `favicon_path` if set; otherwise deterministically generates a clean, valid minimal SVG/ICO from `SHA-256(stealth.favicon_seed)` (auto-generated random hex on first boot). Every deployment has a unique `icon_hash`. |
| **9. Neutral Cookies & Auth Headers** | `xboard_session`, `v2board_session`, `laravel_session`, `XSRF-TOKEN` | Configurable `auth.cookie_name` (default `sid`, `HttpOnly; SameSite=Lax`, `Secure` under TLS) and `auth.header_name` (default `X-Session-Token`, also accepting standard `Authorization: Bearer <token>`). Zero framework cookie names. |
| **10. Neutral JSON Envelopes & Errors** | `"未登录或登陆已过期"`, `"token is null/error"`, `"access_token is error"`, Laravel `(and N more error)` | Uniform neutral envelope across all JSON APIs (`pkg/resp`): `{"ok": true, "data": ..., "meta": ...}` / `{"ok": false, "code": "AUTH_REQUIRED", "message": "Authentication required"}`. Custom `NoRoute`, `NoMethod`, and `Recovery` handlers never echo route paths, allowed methods, or stack traces. |
| **11. Zero Third-Party Leaks** | `cdn.v2ex.com/gravatar`, `github.com/zclzone`, default `XBoard` sub filename | Avatars use local inline SVG initials (`avatar_url` optional/null unless configured). Subscription `Content-Disposition` uses operator's custom brand name (fallback `"Profile"`, never `"XBoard"` or `"Yabox"`). Invalid subscription tokens return neutral `404` (never `403 "token is error"`). |
| **12. Decoy / Camouflage Modes** | Passive crawlers hitting `/` | `stealth.decoy_mode`: `"none"` (standard neutral SPA), `"nginx404"` (returns minimal 153-byte generic 404 HTML on unknown paths and optionally on `/` when `portal_entry_path` is set), or `"static"` (serves benign static files from `stealth.decoy_dir` on `/`, mounting User Portal at `routes.portal_prefix` e.g. `/app` or via knock cookie/header). |

### 3.2 Runtime SPA Serving Flow (`internal/stealth/spa.go`)

1. At startup, `SPAHandler` reads `frontend/dist/` (or embedded fallback) into an immutable in-memory map `map[string]cachedAsset` (with pre-computed ETag and `Content-Type`).
2. Inside the JS entry asset (`static/e-*.js`), it performs exact byte replacement:
   - `__APP_API_PREFIX__` -> `cfg.Routes.APIPrefix`
   - `__APP_CONSOLE_PREFIX__` -> `cfg.Routes.ConsolePrefix`
   - `__APP_AUTH_HEADER__` -> `cfg.Auth.HeaderName`
3. Inside `index.html`, it replaces `<title>Portal</title>` with `<title>{html.EscapeString(effectiveTitle)}</title>` (from `v2_settings.app_name` if not `"XBoard"`/`"Xboard"`, else `cfg.Stealth.BrandTitle` default `"Portal"`) and injects `<link rel="icon" type="image/svg+xml" href="/favicon.svg">` if enabled.
4. `GET {asset_prefix}/*` serves immutable hashed assets (`Cache-Control: public, max-age=31536000, immutable`). Any missing asset path returns `NeutralNotFound` (never falls back to `index.html`!).
5. `GET {console_prefix}` and `{console_prefix}/*`:
   - If `stealth.console_ip_allowlist` is non-empty and client IP is not in CIDR list -> `NeutralNotFound`.
   - Otherwise serves SPA `index.html` (which lazy-loads the opaque console chunk only after entering `{console_prefix}`). Note: the Console API itself enforces admin auth and returns `NeutralNotFound` if unauthenticated.
6. `GET /` and known SPA client-side routes serve `index.html` (unless `decoy_mode == "static"` and `portal_prefix` is separate, in which case `/` serves decoy files and `{portal_prefix}/*` serves `index.html`). Unknown deep paths like `/api/v1/*`, `/assets/admin/*`, `/theme/*`, `/wp-admin`, `/ws` ALWAYS hit `NeutralNotFound`.

---

## 4. Go Backend Architecture & Package Boundaries

```text
backend/
├── cmd/yabox/
│   ├── main.go                 # Root CLI dispatcher (serve, migrate, export, import, admin, node-config, version)
│   ├── serve.go                # Server bootstrap, graceful shutdown (SIGINT/SIGTERM), signal handling
│   ├── migrate_cmd.go          # `yabox migrate check|import|fix-email|fix-reset`
│   ├── admin_cmd.go            # `yabox admin create|reset-password|show-path`
│   └── node_config_cmd.go      # `yabox node-config --format v2bx|xrayr|xboard-node ...`
├── internal/
│   ├── config/
│   │   └── config.go           # YAML + ENV config structs, defaults, validation, secret auto-gen
│   ├── database/
│   │   ├── database.go         # GORM init (MySQL/Postgres/SQLite), connection pool, dialect helpers
│   │   ├── migrations.go       # Fresh schema creation + safe additive schema checks for v2_* tables
│   │   └── query.go            # Safe allowlisted filter/sort/pagination builder (fixes SQL/column injection!)
│   ├── model/
│   │   ├── types.go            # Custom GORM JSON types (StringSlice, Int64Slice, JSONMap, UnixTime, FlexibleTime)
│   │   ├── user.go             # v2_user, personal_access_tokens
│   │   ├── plan.go             # v2_plan (prices JSON float yuan <-> cents helpers)
│   │   ├── order.go            # v2_order, v2_payment, v2_coupon, v2_commission_log, v2_invite_code
│   │   ├── server.go           # v2_server (all 11 ProtocolSettings structs), v2_server_group, v2_server_route
│   │   ├── machine.go          # v2_server_machine, v2_server_machine_load_history
│   │   ├── giftcard.go         # v2_gift_card_template, v2_gift_card_code, v2_gift_card_usage
│   │   ├── support.go          # v2_ticket, v2_ticket_message, v2_notice, v2_knowledge
│   │   ├── stats.go            # v2_stat, v2_stat_user, v2_stat_server, v2_traffic_reset_logs
│   │   └── system.go           # v2_settings, v2_plugins, v2_subscribe_templates, v2_mail_templates, v2_mail_log, v2_admin_audit_log
│   ├── stealth/
│   │   ├── stealth.go          # Header sanitizer, NeutralNotFound/NoMethod/Recovery, Decoy responder
│   │   ├── favicon.go          # Custom / deterministic per-instance SVG & ICO favicon generator
│   │   └── spa.go              # In-memory SPA server with runtime token replacement & route isolation
│   ├── middleware/
│   │   ├── auth.go             # UserAuth, AdminAuth (404-masked), StaffOrAdminAuth, Sanctum fallback verification
│   │   ├── node_auth.go        # Native Edge node/machine auth + Legacy bridge gate (host/CIDR/header/token)
│   │   ├── ratelimit.go        # Sliding-window IP & email rate limiter (Redis/memory)
│   │   ├── audit.go            # Admin mutation audit logger -> v2_admin_audit_log (redacts secrets)
│   │   └── cors.go             # Strict same-origin default CORS + language negotiation
│   ├── protocol/
│   │   ├── types.go            # Canonical protocol constants, SS2022 key derivation, dynamic rate resolver, port-hop
│   │   ├── keygen.go           # X25519 Reality keypair, hex ShortID, ECH HPKE key/config PEM generator
│   │   ├── node_config.go      # Exact /config (node profile) JSON builder for all 11 protocol types
│   │   ├── filter.go           # Client UA/flag version parser, priority matcher, protocol capability matrix
│   │   ├── templates.go        # Default built-in Clash/ClashMeta/SingBox/Stash/Surge/Surfboard templates
│   │   ├── sub_engine.go       # End-to-end subscription orchestrator (info nodes, prefix, filters, headers)
│   │   ├── render_clash.go     # Clash, ClashMeta (Mihomo), Stash YAML renderers
│   │   ├── render_singbox.go   # Sing-box JSON renderer + 1.10/1.11/1.12/1.13 version adapter
│   │   ├── render_uri.go       # General (V2rayN/Base64), Shadowrocket, Shadowsocks (SIP008) renderers
│   │   └── render_ini.go       # Surge, Surfboard, Loon, Quantumult X renderers
│   ├── payment/
│   │   ├── registry.go         # PaymentDriver interface, driver registry, schema form metadata
│   │   ├── alipay_f2f.go       # Alipay Face-to-Face RSA2 (fixes multi-line PEM bug!)
│   │   ├── epay.go             # EPay MD5 redirect & callback
│   │   ├── mgate.go            # MGate MD5 gateway & callback
│   │   ├── btcpay.go           # BTCPay HMAC-SHA256 (fixes InvoiceSettled check!)
│   │   ├── coinbase.go         # Coinbase Commerce HMAC-SHA256 (fixes charge:confirmed check!)
│   │   └── coinpayments.go     # CoinPayments HMAC-SHA512 (fixes pending IPN crash!)
│   ├── service/
│   │   ├── container.go        # Service container / dependency wiring + EventHooks callbacks
│   │   ├── setting.go          # Cached v2_settings store (typed getters, JSON decoding, cache invalidation)
│   │   ├── auth.go             # Register, Login, Forget, OTP, Captcha (reCAPTCHA v2/v3, Turnstile), MailLink, TG login, Sessions
│   │   ├── user.go             # User CRUD, batch generate, CSV export, ban, secret rotation, inviter cycle check
│   │   ├── plan.go             # Plan CRUD, capacity checks, template vars, force-update users, sort
│   │   ├── order.go            # Order creation (row locks), coupon+VIP cap, surplus calc, checkout, paid, open, cancel, 3-tier commission
│   │   ├── coupon.go           # Coupon CRUD, validation, usage tracking
│   │   ├── giftcard.go         # Templates, batch codes, eligibility/limits, Mystery Box, festival bonus (whitelisted!), locked redeem
│   │   ├── invite.go           # Invite codes, PV tracking, commission stats, balance transfer, withdraw ticket
│   │   ├── ticket.go           # Ticket CRUD, reply (wait-reply rule), close, auto-close, mail/TG notify
│   │   ├── content.go          # Notices & multi-lang Knowledge Base (access tags & {{vars}} substitution)
│   │   ├── traffic_reset.go    # All 5 reset methods (month-end safe!), next_reset_at calc, reset logs & stats
│   │   ├── stat.go             # Live dashboard KPIs, v2_stat rollup, revenue trends, fixed date-filtered server/user traffic rank
│   │   ├── mail_template.go    # 5 built-in HTML templates + v2_mail_templates DB overrides + test mail (zero password leak!)
│   │   ├── telegram.go         # Webhook handler, chat_join_request gate, bot commands, hardened admin-only ticket reply
│   │   ├── server.go           # Unified 11-protocol Node CRUD, Groups, Routes, batch ops, cache/WS invalidation
│   │   ├── machine.go          # Host machine CRUD, token rotation, install script, 24h load history + pruning
│   │   ├── device_state.go     # Online device limit tracking (300s TTL, cross-node IP dedup, throttled DB sync)
│   │   ├── node_sync.go        # Real-time WebSocket hub + Redis pub/sub bridge (replaces Workerman!)
│   │   └── plugin_ext.go       # Native Go extension registry & v2_plugins config/enable management
│   ├── scheduler/
│   │   ├── scheduler.go        # robfig/cron/v3 jobs (order, commission, ticket, reset, online cleanup, stat rollup, log prune, reminders)
│   │   └── worker.go           # Buffered goroutine worker pools (traffic, stats, email, telegram, node_sync) + failed job ring buffer
│   ├── migrate/
│   │   ├── inspector.go        # Inspects existing Xboard/V2Board DB schema, detects version/anomalies/email collisions
│   │   ├── importer.go         # Cross-DB importer (Xboard/V2Board -> Yabox) & V2Board 1.7.x legacy upgrader
│   │   ├── archive.go          # Portable JSONL.gz snapshot export/import
│   │   └── nodegen.go          # Automatic V2bX, XrayR, and xboard-node config generator
│   └── handler/
│       ├── router.go           # Central Gin router mounting all dynamic prefixes + optional Legacy Bridge
│       ├── public.go           # {api}/pub/*
│       ├── auth.go             # {api}/session/*
│       ├── portal_account.go   # {api}/me/{profile,password,status,summary,credentials,sessions,handoff,prefs,tg}
│       ├── portal_commerce.go  # {api}/me/{plans,vouchers,orders,gateways,cards,referrals,wallet}
│       ├── portal_support.go   # {api}/me/{access,endpoints,usage,cases,bulletins,docs}
│       ├── console_system.go   # {api}/{console}/{settings,mail-templates,sub-templates,gateways,extensions,appearance,ops,migration}
│       ├── console_users.go    # {api}/{console}/{users,cases,bulletins,docs}
│       ├── console_commerce.go # {api}/{console}/{plans,orders,vouchers,cards,metrics}
│       ├── console_nodes.go    # {api}/{console}/{nodes,groups,routes,hosts}
│       ├── sub.go              # {sub}/:token, app-config, app-version
│       ├── node.go             # {node}/{handshake,profile,roster,telemetry,presence,health,report,host/*}
│       ├── node_ws.go          # {node}/stream WebSocket upgrade & bidirectional JSON event loop
│       ├── webhook.go          # {hook}/pay/:driver/:uuid, {hook}/tg/:secret
│       └── legacy_bridge.go    # Opt-in hardened V1 UniProxy / V2 Server / Legacy Sub transition routes
└── pkg/
    ├── crypto/
    │   ├── password.go         # Bcrypt ($2y$/$2a$/$2b$) + constant-time legacy md5/sha256/salts + auto-rehash
    │   ├── token.go            # JWT HS256, opaque session token + SHA-256 Sanctum verification, random hex/UUID
    │   └── email.go            # Exact NFC + lowercase local + UTS46 IDNA ASCII normalization & Gmail alias check
    ├── cache/
    │   ├── cache.go            # Unified Cache/Hash/Set/PubSub interface
    │   ├── memory.go           # Zero-dependency thread-safe in-memory implementation (with TTL & PubSub)
    │   └── redis.go            # go-redis/v9 implementation (Redis DB + PubSub for multi-instance HA)
    ├── mailer/
    │   └── mailer.go           # SMTP/STARTTLS/SMTPS client with sanitized logging (never logs passwords)
    └── resp/
        └── resp.go             # Unified neutral Envelope helpers + error code constants
```

---

## 5. Database Compatibility & Model Rules

All models live in `internal/model/` and map directly to `v2_*` tables (configurable via `database.table_prefix`, default `"v2_"`).

### 5.1 Mandatory Compatibility Invariants (from [audit-schema.md](audit-schema.md))

1. **Mixed Timestamp Handling (`model/types.go`):**
   - `v2_user`, `v2_plan`, `v2_order`, `v2_coupon`, `v2_payment`, `v2_commission_log`, `v2_invite_code`, `v2_server_group`, `v2_server_route`, `v2_stat*`, `v2_ticket*`, `v2_notice`, `v2_knowledge`, `v2_mail_log`, `v2_gift_card_*`, `v2_admin_audit_log`: store `created_at` / `updated_at` as **`int64` Unix epoch seconds**.
   - `v2_server`, `v2_server_machine`, `v2_server_machine_load_history`, `v2_settings`, `v2_plugins`, `v2_traffic_reset_logs`, `v2_subscribe_templates`, `v2_mail_templates`, `personal_access_tokens`: store `created_at` / `updated_at` as **SQL `TIMESTAMP`/`DATETIME`**, and `v2_user.last_online_at` is **SQL `TIMESTAMP`**.
   - `FlexibleTime` custom scanner handles both SQL `time.Time` and SQLite text timestamps cleanly across MySQL, PostgreSQL, and SQLite.
   - **`v2_server.created_at` SS2022 Preservation:** `Server.CreatedAtUnix()` returns `server.CreatedAt.Unix()` so `base64(md5(strconv.FormatInt(unixTs, 10))[0:N])` produces the **exact byte-for-byte identical SS2022 `server_key`** as upstream Xboard!
2. **Unit Conversions (DB vs Yabox API):**
   - **DB storage stays 100% Xboard-compatible:**
     - `v2_plan.prices` JSON stores major currency float (`19.99`).
     - `v2_plan.transfer_enable` stores integer **GiB** (`100`).
     - `v2_order.*_amount`, `v2_user.balance`, `v2_user.commission_balance`, `v2_commission_log.*`, `v2_coupon.value` (`type=1`), `v2_payment.handling_fee_fixed` store integer **cents** (`1999`).
     - `v2_user.{u,d,transfer_enable}`, `v2_server.{u,d,transfer_enable}`, `v2_stat_*` store **bytes**.
   - **Yabox native APIs normalize ALL money to integer cents** (documented in [API_SPEC.md](API_SPEC.md)). `Plan.PricesInCents()` / `Plan.SetPricesFromCents()` convert cleanly using `math.Round(v * 100)` / `float64(cents) / 100.0`.
3. **JSON String Arrays (`v2_server.group_ids`):**
   - Custom `StringIDSlice` type scans both JSON string arrays `["1","2"]` and integer arrays `[1,2]` cleanly, and **always marshals as JSON string array `["1","2"]`** to stay 100% compatible with Xboard's `JSON_CONTAINS(group_ids, '"1"')`.
4. **Canonical Email Normalization (`pkg/crypto/email.go`):**
   - Exact Go implementation of `User::normalizeEmail`: `strings.TrimSpace` -> `norm.NFC.String` -> split on last `@` -> lowercase local + NFC -> `idna.Lookup.ToASCII` (UTS46) + lowercase domain.
5. **Dual-Engine Dialect Safety (`internal/database/database.go`):**
   - SQLite runs with pure-Go `github.com/glebarez/sqlite` (`PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=30000; PRAGMA foreign_keys=ON;`).
   - Upserts (`v2_stat`, `v2_stat_user`, `v2_stat_server`, `v2_settings`, `v2_subscribe_templates`, `v2_mail_templates`) use GORM `clause.OnConflict` compatible across MySQL, PostgreSQL, and SQLite.

---

## 6. Security & Upstream Bug Fix Enforcement

Every upstream bug/vulnerability discovered in [audit-backend.md](audit-backend.md) §9 is fixed by architecture in Yabox:

1. **Telegram Ticket Reply AuthZ:** `TelegramService.HandleTicketReply` MUST verify `user.IsAdmin || user.IsStaff` before replying; non-admin replies are silently ignored.
2. **Crypto Payment Settlement Verification:** `BTCPay.VerifyNotify` requires `event.Type == "InvoiceSettled"`; `Coinbase.VerifyNotify` requires `event.Type == "charge:confirmed"`; `CoinPayments.VerifyNotify` handles pending IPNs (`0 <= status < 100 && status != 2`) cleanly returning HTTP `200 OK` without marking paid or crashing.
3. **AlipayF2F PEM Parsing:** Uses Go `encoding/pem` + `crypto/x509` accepting both PKCS#1/PKCS#8 multi-line PEM and raw unwrapped base64 keys.
4. **Strict Admin Filter/Sort Column Allowlists:** `internal/database/query.go` rejects any `filter` or `sort` field not explicitly listed in the handler's `AllowedColumns` map.
5. **Password & Session Hardening:** Constant-time comparison (`subtle.ConstantTimeCompare`) for legacy hashes; automatic transparent rehash to bcrypt on successful login; `POST {api}/session/recover` revokes all active sessions; quick-login verifies `!user.Banned` and token expiry; SMTP password is never logged or returned in API payloads.
6. **Order Discount Stacking & Double Reset:** Combined coupon + VIP discount is clamped to `[0, subtotal]` (`total_amount >= 0`); `OrderService.Open` tracks `didResetTraffic` so `new_order_event_id == 1` never double-resets on `TYPE_NEW_PURCHASE`.
7. **Gift Card Festival Bonus Whitelist & PII Hygiene:** Scales ONLY `{balance, transfer_enable, expire_days, device_limit, plan_validity_days}` (never `plan_id` or `invite_reward_rate`); admin codes listing returns only `{id, email}` for bound users (never raw user row).
8. **Month-End Traffic Reset Safety:** `TrafficResetService` clamps target day to `daysInMonth(targetYear, targetMonth)` before building the next reset date and persists `metadata` on manual resets.
9. **Subscription & Node Protocol Fixes:** Honors `base_version` and boolean `ech.enabled` requirements; invalid `?types=` yields empty node list (not unfiltered); SingBox VLESS supports `h2`; SS2022 `2022-blake3-chacha20-poly1305` receives 32-byte `server_key`; overnight `rate_time_ranges` (e.g. `23:00`–`06:00`) handled properly; `getServerRank` filters sums strictly by date window; `DeviceStateService` throttles DB `online_count` updates (30s interval) to avoid write storms.

---

## 7. Frontend Architecture (`frontend/`)

### 7.1 Tech Stack & Stealth Build Pipeline
- **Stack:** Vite 6 + React 18.3 + TypeScript 5.9 (strict) + Tailwind CSS v4 + React Router v7 + TanStack Query v5 + Zustand v5 + Lucide React + Recharts v3 + Sonner + `qrcode.react` + `react-markdown` (`remark-gfm`).
- **Stealth Build Output (`vite.config.ts`):**
  - `assetsDir: 'static'`
  - `entryFileNames: 'static/e-[hash].js'`, `chunkFileNames: 'static/c-[hash].js'`, `assetFileNames: 'static/a-[hash][extname]'`
  - `sourcemap: false`
  - Zero semantic filenames (`admin`, `xboard`, `v2board`, `nodes`, `vless`) in output files.
  - Operator Console is lazily imported via `React.lazy(() => import('@/features/console/ConsoleApp'))` so unauthenticated users visiting `/` never even download admin bundle code!
- **Design System (`src/index.css` & `src/components/ui/*`):**
  - Modern, crisp SaaS aesthetic with CSS custom properties (`--surface-canvas`, `--surface-card`, `--surface-subtle`, `--border-default`, `--ink-primary`, `--ink-secondary`, `--accent-primary`), instant Light / Dark / System mode switching, responsive mobile drawers, keyboard-first Command Palette (`⌘K`), and zero Xboard/V2Board/NaiveUI CSS class names.
- **i18n (`src/i18n/`):**
  - Lightweight built-in translation store bundled cleanly into Vite chunks (zero `/locales/*.js`, zero `window.XBOARD_TRANSLATIONS`), supporting `en-US`, `zh-CN`, `ru-RU` (full UI) plus locale selector codes `ja-JP`, `ko-KR`, `vi-VN`, `zh-TW`, `fa-IR` (with English fallback) for knowledge base & portal compatibility.

### 7.2 Complete Frontend Directory & Page Coverage

```text
frontend/src/
├── api/
│   ├── client.ts               # Typed fetch wrapper (dynamic runtime.apiPrefix, custom auth header, 401 handler)
│   ├── auth.ts                 # Public bootstrap + Session auth API functions
│   ├── portal.ts               # All User Portal API functions ({api}/me/*)
│   └── console.ts              # All Operator Console API functions ({api}/{console}/*)
├── types/
│   ├── common.ts               # Envelope, pagination, filter/sort, shared enums
│   ├── portal.ts               # User Portal DTOs
│   └── console.ts              # Operator Console DTOs (11 protocol schemas, machines, gift cards, migration)
├── i18n/
│   ├── index.ts                # useT() hook + locale store
│   ├── en.ts                   # Complete English dictionary
│   └── zh.ts                   # Complete Simplified Chinese dictionary
├── components/
│   ├── ui/                     # Button, Input, Select, Switch, Modal, Drawer, DataTable, Tabs, Badge, Card, ConfirmDialog, MarkdownView, QRCodeModal, StatCard
│   └── layout/                 # PortalLayout, ConsoleLayout (collapsible sidebar + ⌘K palette + theme/lang switchers)
├── features/
│   ├── auth/
│   │   ├── LoginPage.tsx       # Password + Magic-Link + Telegram Login + Token Exchange callback
│   │   ├── RegisterPage.tsx    # Whitelist suffix, Email OTP (60s timer), Invite code (?code=), Captcha, TOS
│   │   └── RecoverPage.tsx     # Password recovery with Email OTP
│   ├── portal/                 # ALL 10 Xboard User Pages + 3 Parity-Plus Features
│   │   ├── DashboardPage.tsx   # Alert banners, Notice carousel (+ popup tag), Subscription progress, Quick import modal (10 client deep-links + QR protocol filter)
│   │   ├── PlansPage.tsx       # Plan catalog (All/Cycle/Onetime) + Plan checkout config (8 periods + Coupon verify + active-order guard)
│   │   ├── OrdersPage.tsx      # Order history + Cashier detail (1.5s poll, gateway fees, QR/redirect/balance)
│   │   ├── NodesPage.tsx       # Live node online status, multiplier pills, tags
│   │   ├── TrafficPage.tsx     # 30-day upload/download/rate/deducted ledger
│   │   ├── ReferralsPage.tsx   # Commission hero, transfer/withdraw modals, invite codes, payout history
│   │   ├── GiftCardsPage.tsx   # [PARITY+] Gift card code preview, redeem & redemption history
│   │   ├── TicketsPage.tsx     # Ticket list + New ticket modal + 2s auto-polling chat view
│   │   ├── KnowledgePage.tsx   # Multi-lang searchable docs + slide-over Markdown reader w/ copy helper
│   │   └── ProfilePage.tsx     # Wallet, password, email reminders, TG bind guide, [PARITY+] Active Sessions manager, Reset credentials
│   └── console/                # ALL 18 Closed-Source Admin Pages + Migration Wizard
│       ├── ConsoleApp.tsx      # Lazy-loaded Console Router mounted at runtime.consolePrefix
│       ├── DashboardPage.tsx   # 8 KPI cards, Recharts Revenue Area/Bar chart, Node & User Traffic Rank, Queue/Worker & Failed Jobs monitor
│       ├── SettingsPage.tsx    # All 9 config sections w/ debounced auto-save + Mail Templates live HTML editor + 6-client Subscribe Template editor
│       ├── NodesPage.tsx       # 11-protocol Node CRUD (all protocol_settings, Reality X25519/ECH keygen, Cert/Mux/Routes modal), batch ops, drag/order sort, V2bX/XrayR config generator modal
│       ├── HostsPage.tsx       # Server/Machine fleet KPIs, table, Detail Drawer (Recharts dual-axis CPU/MEM/Net chart, 3-min auto-hide token, install cmd, bind/unbind nodes)
│       ├── GroupsRoutesPage.tsx# Permission Groups tab + Route Rules tab
│       ├── PlansPage.tsx       # Plan CRUD (8-period price matrix + quick monthly auto-calc + Markdown preview + force-update + reorder)
│       ├── OrdersPage.tsx      # Order table (filters, detail modal, assign order, mark paid, cancel, inline commission approve)
│       ├── VouchersPage.tsx    # Coupon CRUD, validity presets, batch CSV generation
│       ├── GiftCardsPage.tsx   # 4-tab module: Templates, Redemption Codes (batch gen/export), Usage Records, Statistics
│       ├── UsersPage.tsx       # 16-field multi-filter User table, 10 row actions, Edit Drawer, Batch Generate/Ban/Mail/CSV, Traffic Reset modal + Traffic Reset Logs view
│       ├── TicketsPage.tsx     # Split-pane 5s polling live chat + Quick User/Traffic/Orders context buttons
│       ├── ContentPage.tsx     # Notices tab (reorder + popup tag) + Knowledge Base tab (7 langs + reorder)
│       ├── GatewaysPage.tsx    # Payment gateway CRUD with dynamic driver schema forms + reorder
│       ├── ExtensionsPage.tsx  # Built-in & custom plugin config/enable/docs + Theme/Appearance & Stealth branding manager
│       └── MigrationPage.tsx   # [YABOX+] Xboard DB Inspector, Live Import/Export Wizard, Legacy Bridge Cutover Controls & Fleet Node Config Generator
└── stores/
    └── session.ts              # Auth token, user profile, theme mode, locale
```

---

## 8. Phase 2 Parallel Worker File Ownership Map (Zero-Collision Plan)

Phase 2 is partitioned into **6 parallel implementation workers** (4 Backend + 2 Frontend) with strictly **disjoint file ownership** so no two workers ever edit the same file simultaneously.

### 8.1 Shared Pre-Locked Files (Owned by `yabox-architect` — Do NOT modify without coordination)
- `backend/go.mod`, `backend/go.sum` (all dependencies pre-installed in Phase 1B)
- `frontend/package.json`, `frontend/pnpm-lock.yaml`, `frontend/vite.config.ts`, `frontend/tsconfig*.json`, `frontend/index.html`, `frontend/src/index.css`, `frontend/src/lib/runtime.ts`, `frontend/src/lib/cn.ts`
- `docs/*.md`

### 8.2 Strict Per-Worker Ownership Table

| Worker ID | Role | Owned Files / Directories (EXCLUSIVE WRITE) | Depends On (Read-Only Contracts) |
|---|---|---|---|
| **B1** (`backend-foundation`) | Config, DB, Models, Crypto, Cache, Mailer, Stealth, Middleware | `backend/internal/config/*`<br>`backend/internal/database/*`<br>`backend/internal/model/*`<br>`backend/internal/stealth/*`<br>`backend/internal/middleware/*`<br>`backend/pkg/crypto/*`<br>`backend/pkg/cache/*`<br>`backend/pkg/mailer/*`<br>`backend/pkg/resp/*` | `docs/ARCHITECTURE.md`<br>`docs/API_SPEC.md`<br>`docs/audit-schema.md` |
| **B2** (`backend-services`) | Core Business Services, Payment Drivers & Scheduler/Workers | `backend/internal/service/container.go`<br>`backend/internal/service/setting.go`<br>`backend/internal/service/auth.go`<br>`backend/internal/service/user.go`<br>`backend/internal/service/plan.go`<br>`backend/internal/service/order.go`<br>`backend/internal/service/coupon.go`<br>`backend/internal/service/giftcard.go`<br>`backend/internal/service/invite.go`<br>`backend/internal/service/ticket.go`<br>`backend/internal/service/content.go`<br>`backend/internal/service/traffic_reset.go`<br>`backend/internal/service/stat.go`<br>`backend/internal/service/mail_template.go`<br>`backend/internal/service/telegram.go`<br>`backend/internal/service/plugin_ext.go`<br>`backend/internal/payment/*`<br>`backend/internal/scheduler/*` | B1 exports (`model`, `database`, `config`, `pkg/*`)<br>`docs/audit-backend.md` |
| **B3** (`backend-proto-nodes`) | 11 Proxy Protocols, 11 Subscription Renderers, Node/Machine/Device Services, Node HTTP/WS & Legacy Bridge Handlers | `backend/internal/protocol/*`<br>`backend/internal/service/server.go`<br>`backend/internal/service/machine.go`<br>`backend/internal/service/device_state.go`<br>`backend/internal/service/node_sync.go`<br>`backend/internal/handler/sub.go`<br>`backend/internal/handler/node.go`<br>`backend/internal/handler/node_ws.go`<br>`backend/internal/handler/legacy_bridge.go` | B1 exports (`model`, `cache`, `stealth`, `middleware`)<br>B2 `SettingService` + `TrafficQueue` interface<br>`docs/audit-backend.md` §4–5 |
| **B4** (`backend-api-migrate`) | REST API Handlers, Central Router, Migration Engine, CLI & Deploy Templates | `backend/internal/handler/router.go`<br>`backend/internal/handler/public.go`<br>`backend/internal/handler/auth.go`<br>`backend/internal/handler/portal_*.go`<br>`backend/internal/handler/console_*.go`<br>`backend/internal/handler/webhook.go`<br>`backend/internal/migrate/*`<br>`backend/cmd/yabox/*`<br>`deploy/*` | B1, B2, B3 exported packages<br>`docs/API_SPEC.md`<br>`docs/MIGRATION_SPEC.md` |
| **F1** (`frontend-portal`) | Shared UI Kit, i18n, Types, Layouts, Auth & Complete User Portal | `frontend/src/types/*`<br>`frontend/src/i18n/*`<br>`frontend/src/stores/session.ts`<br>`frontend/src/api/client.ts`<br>`frontend/src/api/auth.ts`<br>`frontend/src/api/portal.ts`<br>`frontend/src/components/*`<br>`frontend/src/features/auth/*`<br>`frontend/src/features/portal/*` | `docs/API_SPEC.md`<br>`docs/audit-live-ui.md` §3 |
| **F2** (`frontend-console`) | Operator Console API, All 18 Admin Pages + Migration Wizard, Root Router Wiring | `frontend/src/api/console.ts`<br>`frontend/src/features/console/*`<br>`frontend/src/App.tsx` | F1 shared UI components (`components/ui/*`, `components/layout/ConsoleLayout.tsx`, `types/*`, `i18n/*`, `api/client.ts`)<br>`docs/API_SPEC.md`<br>`docs/audit-live-ui.md` §2 |

### 8.3 Wave Scheduling for Clean Compilation
- **Wave 1 (Parallel immediately):** **B1** (`backend-foundation`) + **F1** (`frontend-portal`) — zero upstream code dependencies; both compile and unit-test independently against the specs!
- **Wave 2 (Parallel once B1 lands models/pkg):** **B2** (`backend-services`) + **B3** (`backend-proto-nodes`) + **F2** (`frontend-console`, once F1 lands UI kit & types).
- **Wave 3 (Integration & CLI):** **B4** (`backend-api-migrate`) wires all services/handlers into `router.go`, implements `internal/migrate/*` & `cmd/yabox/*`, updates `deploy/*`, and runs full end-to-end `go test ./...` + `pnpm build`.
- **Wave 4 (Verification & Fingerprint Audit):** Dedicated verifier tests live Yabox against the running Xboard Docker reference (`http://127.0.0.1:17001`), runs automated migration tests on a copy of Xboard's live SQLite DB, and executes all 12 FOFA/Shodan/Censys/Nuclei probes verifying **0/12 fingerprint detections**.

---

## 9. Inter-Package Contract Guidelines (B1 -> B2/B3/B4)

To guarantee zero integration friction across backend workers:

1. **B1 (`service` prerequisites):**
   - `model` defines all table structs with explicit `TableName()` honoring `model.TablePrefix` (default `"v2_"`).
   - `cache.Store` exposes `Get/Set/Del/Incr/Expire`, `HSet/HGetAll/HDel/HKeys`, `SAdd/SPop/SMembers`, and `Publish/Subscribe` (implemented identically by `cache.MemoryStore` and `cache.RedisStore`).
   - `middleware.UserID(c *gin.Context) int64`, `middleware.CurrentUser(c *gin.Context) *model.User`, `middleware.CurrentNode(c *gin.Context) *model.Server`, `middleware.CurrentMachine(c *gin.Context) *model.ServerMachine` are the single canonical context accessors.
2. **B2 <-> B3 Boundary (Decoupled via small interfaces in `service/container.go`):**
   - `NodeSyncNotifier` interface (`NotifyUserDelta(userID int64, action string, oldGroupID *int64)`, `NotifyServerConfig(serverID int64)`, `NotifyServerFullSync(serverID int64)`, `NotifyMachineNodes(machineID int64)`) — implemented by B3's `NodeSyncService`, injected into B2's `UserService`, `OrderService`, `TrafficResetService`, and `Scheduler`.
   - `TrafficRecorder` interface (`EnqueueTraffic(server *model.Server, rate float64, deltas map[int64][2]int64)`) — implemented by B2's `WorkerPool` (`scheduler`), injected into B3's `NodeHandler`.
   - `SettingReader` interface (`GetString`, `GetInt`, `GetBool`, `GetJSON`, `All`) — implemented by B2's `SettingService`, injected into B3's `Protocol` & `Node` handlers.
