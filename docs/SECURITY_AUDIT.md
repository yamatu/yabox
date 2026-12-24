# Security Audit & Backend Hardening Report

**Audit Date:** 2026-12-24  
**Scope:** `backend/**`, `deploy/**` (HTTP/WS handlers, auth/RBAC middleware, commerce/financial services, payment webhooks, node sync edge, migration engine, protocol subscription engine, mailer, stealth/favicon layer, Go module supply chain, container/reverse-proxy templates).  
**Stealth Posture Preserved:** 0/12 FOFA signatures (`Server`, `X-Powered-By`, `Via`, `X-AspNet-Version`, `X-Runtime` stripped; 404-masked Operator Console RBAC; zero legacy `/api/v1`/`/api/v2`/`/ws` exposure by default).

---

## 1. Executive Summary

A line-by-line white-box security audit was performed across all 16 Go packages in `backend/` and all deployment manifests in `deploy/`. Every discovered vulnerability was remediated directly in source code, verified with an automated 17-scenario red-team regression test suite (`backend/internal/handler/security_hardening_test.go`), and validated against all existing unit and integration tests (`CGO_ENABLED=0 go vet ./...` and `CGO_ENABLED=0 go test -count=1 ./...`).

| Severity | Found & Remediated | Key Areas |
| :--- | :---: | :--- |
| **Critical** | 5 | Machine-mode WebSocket cross-node IDOR; SQLite `FOR UPDATE` no-op financial race conditions (balance/commission double-spend, cancel double-refund, gift-card double-redeem, coupon over-redemption); payment webhook amount/currency/gateway verification; missing brute-force rate limiting on auth/commerce endpoints; Go dependency CVEs (`gin`, `pgx/v5`, `golang.org/x/crypto`) |
| **High** | 7 | Open redirects (`MagicLink`, `Handoff`, `Exchange`, `Impersonate`, `ClientV1`, `Checkout return_url`); single-use token & OTP TOCTOU races; cookie-only CSRF protection; ClientV1 `PassportForget` captcha bypass; SVG favicon XSS filter bypasses; migration gzip bomb & SQLite DSN URI/PRAGMA injection; missing global request body size limits (`413`) + audit middleware OOM on large bodies |
| **Medium** | 6 | Session hygiene on admin password reset / privilege demotion + JWT `TokenID` revocation check; defense-in-depth `RequireAdminOnly` + self-demotion/self-ban lockout guards; CRLF header injection defense (`SubEngine` & `mailer`); WebSocket inbound frame cap tightened to `1 MiB` + handshake timeout; `TrustedProxies` wildcard validation; neutral security headers (`X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`) + container hardening |
| **Informational** | 2 | `29.5 PB` traffic quota unit audit (confirmed zero double-multiplication; added `int64` overflow clamp in `Plan.TransferEnableBytes()`); Quick Single User Creation (`POST {api}{console}/users`) + custom-port (`:7001`) `subscribe_url` hydration |

---

## 2. Vulnerability Findings & Remediations

### A. Authentication, Sessions, RBAC & Privilege Escalation

| ID | Severity | Finding | Remediation | Files |
| :--- | :--- | :--- | :--- | :--- |
| **AUTH-01** | High | **Open Redirects** on `redirect` parameter across `SendMagicLink`, `CreateQuickLoginURL`, `Handoff`, `Exchange`, `Impersonate`, `ClientV1` (`getQuickLoginUrl`, `token2Login`), and payment `Checkout` `return_url` allowed `//evil.com`, `/\evil.com`, `https://evil.com`, `javascript:alert(1)`, and CRLF payloads. | Added strict `service.ValidateLocalRedirect` (permits only empty or single-leading-slash relative paths with zero backslashes, control chars, scheme, or host) enforced across all handlers and services, plus `sanitizeCheckoutReturnURL` matching panel origin. | `internal/service/auth.go`, `internal/service/order.go`, `internal/handler/{auth,portal_account,console_users,client_v1}.go` |
| **AUTH-02** | High | **Single-Use Token & OTP TOCTOU Race**: `ExchangeTempToken` and `verifyAndConsumeOTP` performed non-atomic `cache.Get` followed by `cache.Del`, allowing concurrent requests to redeem the same magic-link / impersonation token or 6-digit OTP multiple times. | Added atomic `GetDel` and constant-time `CompareAndDel` to `cache.Store` (mutex-guarded in `MemoryStore`, `GETDEL` + atomic Lua scripts in `RedisStore`) and switched `ExchangeTempToken` and `verifyAndConsumeOTP` to use them. | `pkg/cache/{cache,memory,redis}.go`, `internal/service/auth.go` |
| **AUTH-03** | Critical | **Auth & Abuse Rate Limiting Unwired**: `middleware.RateLimiter` existed but was never mounted on auth, OTP, recovery, voucher, or gift-card routes, leaving endpoints open to high-rate credential stuffing and code brute-force. | Wired sliding-window `RateLimiter` onto all `/session/*` endpoints (`signin` 30/m, `signup` 20/m, `otp` 15/m, `recover` 15/m, `magic-link` 15/m, `exchange` 30/m, `oauth/tg` 30/m), Portal `/vouchers/verify` & `/cards/{preview,redeem}`, and ClientV1 passport/coupon/gift-card routes. | `internal/handler/{router,auth,portal_commerce,client_v1}.go` |
| **AUTH-04** | High | **ClientV1 `PassportForget` Captcha Bypass**: `ClientV1Handler.PassportForget` only verified CAPTCHA if the client supplied a non-empty captcha field; omitting the field bypassed `captcha_enable=true`. | Exported `AuthService.IsCaptchaEnabled(ctx)` and enforced `VerifyCaptcha` unconditionally whenever `IsCaptchaEnabled` is true. | `internal/service/auth.go`, `internal/handler/client_v1.go` |
| **AUTH-05** | Medium | **Session Hygiene Gaps**: Admin password resets and admin/staff privilege demotions via `UserService.AdminUpdate` did not revoke existing `personal_access_tokens`; HS256 JWT fallback did not verify `TokenID` revocation in DB. | Revoked all `PersonalAccessToken` rows for the target user on ban, admin password reset, and admin/staff demotion; verified `claims.TokenID` existence and non-expiry in `AuthMiddleware.ResolveSession`. Confirmed `Set-Cookie` sets `HttpOnly`, `SameSite=Lax`, and `Secure` on HTTPS / `X-Forwarded-Proto: https`. | `internal/service/user.go`, `internal/middleware/auth.go` |
| **AUTH-06** | Medium | **Staff vs Admin Defense-in-Depth & Self-Lockout**: While `{api}{console}` uses `AdminAuth()` (blocking `is_staff=true, is_admin=false` with neutral 404), handler methods lacked defense-in-depth admin checks and allowed admins to self-demote or self-ban. | Added `AuthMiddleware.RequireAdminOnly()` and handler-level `requireAdminActor(c)` on sensitive user, settings, payment gateway, migration, audit-log, and bridge endpoints; blocked self-demotion, self-ban, self-delete, and self `batch-ban` with `409 Conflict`. | `internal/middleware/auth.go`, `internal/handler/{helpers,console_users,console_system}.go` |
| **AUTH-07** | Medium | **Unsafe `TrustedProxies` Wildcards**: Accepting `0.0.0.0/0`, `::/0`, or `*` in `server.trusted_proxies` would allow any remote attacker to spoof `X-Forwarded-For` and bypass IP rate limits and console IP allowlists. | Added `validateTrustedProxies` in `Config.Validate()` strictly rejecting wildcards, `/0` masks, and malformed IPs/CIDRs; Gin uses `SetTrustedProxies(nil)` by default when empty. | `internal/config/config.go` |
| **AUTH-08** | Medium | **Length Leakage in `ConstantTimeEqual`**: `crypto.ConstantTimeEqual` returned early on `len(a) != len(b)`. | Updated `ConstantTimeEqual` to compare SHA-256 digests via `subtle.ConstantTimeCompare` so comparison runtime is independent of secret length. | `pkg/crypto/token.go` |

---

### B. Injection, XSS, CSRF, Path Safety & DoS Protection

| ID | Severity | Finding | Remediation | Files |
| :--- | :--- | :--- | :--- | :--- |
| **WEB-01** | High | **Cookie-Only CSRF**: State-changing endpoints accepting the HttpOnly session cookie (`sid`) without a custom header (`X-Session-Token` / `Authorization`) relied solely on `SameSite=Lax` without validating `Origin` / `Referer` / `Sec-Fetch-Site`. | Added `ExtractTokenWithSource` and `AuthMiddleware.ValidateCookieCSRF`, enforcing same-origin checks (`Sec-Fetch-Site`, `Origin` rejecting `"null"`, and `Referer`) on all cookie-only `POST`/`PUT`/`PATCH`/`DELETE` requests across Portal, Console, and ClientV1, while seamlessly allowing header-authenticated API/mobile clients. | `internal/middleware/auth.go`, `internal/handler/client_v1.go` |
| **WEB-02** | High | **SVG Favicon XSS Filter Bypasses**: Regex-only SVG validation could be bypassed via `<animate>`, `<set>`, `<use href=...>`, `<style>@import`, XML entity encoding (`&#x6a;avascript:`), `<!ENTITY>`, `<?xml-stylesheet?>`, or `<foreignObject>`. | Replaced regex check with strict `encoding/xml.NewDecoder` tag/attribute allowlist (`svgAllowedTags`), rejecting XML directives/PIs, event handlers, external `href`/`xlink:href`, CSS expressions/imports, and dangerous URI schemes; added `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; sandbox` when serving `image/svg+xml`. | `internal/stealth/favicon.go` |
| **WEB-03** | High | **Missing Request Body Size Limits & Audit OOM**: JSON API routes had no global `http.MaxBytesReader`, and `AdminAudit` buffered arbitrary request bodies via unbounded `io.ReadAll` when >64 KiB. | Added `middleware.BodySizeLimit` & `RouteBodySizeLimit` (`2 MiB` default JSON API, `8 MiB` node telemetry, `100 MiB` migration archive import only) returning `413 Payload Too Large`; fixed `AdminAudit` to bound preview reads to `64 KiB` using `io.MultiReader` without loading full bodies into RAM, skipping `multipart/form-data`, and redacting `dsn`/`encrypt_key`/`passphrase`. | `internal/middleware/{bodylimit,audit}.go`, `internal/handler/{router,helpers,auth,portal_*,console_*,client_v1}.go` |
| **WEB-04** | High | **Migration Gzip Bomb & SQLite DSN/PRAGMA Injection**: `ImportArchive` decompressed arbitrary `.jsonl.gz` streams without byte caps; `InspectDSN`/`ImportFromDSN` passed user-supplied SQLite DSNs directly to the driver without rejecting URI query/PRAGMA injection, path traversal, or arbitrary file creation (`mode=rwc`). | Added `boundedReader` + `readBoundedLine` enforcing `100 MiB` compressed, `512 MiB` decompressed, and `16 MiB` per-line caps; added `ValidateMigrationDSN` rejecting `file:` URIs, `?` params, `..` traversal, `:memory:`, nonexistent SQLite files, and MySQL `allowAllFiles`/`multiStatements`, and opened SQLite migration sources strictly read-only (`mode=ro&_pragma=query_only(1)`). | `internal/migrate/{archive,inspector}.go` |
| **WEB-05** | Medium | **CRLF / Header Injection**: Malicious `app_name` or `app_url` could inject `\r\n` into subscription headers (`Content-Disposition`, `Profile-Title`, `Profile-Web-Page-Url`); `mailer.Config.FromName` was not validated against CR/LF in `sendInternal`. | Added `stripHeaderCRLF` scrubbing across all outgoing subscription headers in `SubEngine` and inside `mailer.BuildMessage`, plus strict CR/LF/NUL rejection on `FromName` in `SMTPMailer.sendInternal`. | `internal/protocol/sub_engine.go`, `pkg/mailer/mailer.go` |
| **WEB-06** | Medium | **Missing Neutral Security Headers**: Responses lacked clickjacking/MIME-sniffing protection headers. | Added neutral non-fingerprinting headers (`X-Content-Type-Options: nosniff`, `X-Frame-Options: SAMEORIGIN`, `Referrer-Policy: same-origin`) globally in `headerSanitizingWriter` while keeping all framework/server headers stripped (0/12 FOFA). | `internal/stealth/stealth.go` |
| **WEB-07** | Pass | **SQL Injection Audit**: Audited every raw/GORM query across `database/`, `service/`, `nodesvc/`, `handler/`, `migrate/`. | All user-controlled filters/sorts pass through strict allowlisted column maps (`database.QueryConfig`); migration table/column identifiers pass strict `[A-Za-z0-9_]` validation (`isSafeIdent`). Also scoped `OrderService.GetDetail` `SurplusOrders` lookup with `AND user_id = ?`. | `internal/database/query.go`, `internal/service/order.go` |

---

### C. Financial Integrity, Concurrency Races & Payment Webhooks

| ID | Severity | Finding | Remediation | Files |
| :--- | :--- | :--- | :--- | :--- |
| **FIN-01** | Critical | **SQLite `FOR UPDATE` No-Op Double-Spend Races**: `lockForUpdate` is a no-op on SQLite (the default database engine). Read-modify-write patterns allowed concurrent requests to double-spend `balance` (on `CreateOrder`), double-refund `balance` (on concurrent `Cancel`), double-transfer `commission_balance` (on `TransferToBalance`), double-redeem single-use gift cards (`Redeem`), double-use `limit_use` coupons, or double-consume single-use invite codes. | Replaced all financial/quota read-modify-write updates with atomic conditional SQL mutations (`WHERE id = ? AND balance >= ?`, `WHERE id = ? AND commission_balance >= ?`, `WHERE id = ? AND status = ? AND usage_count < max_usage`, `WHERE id = ? AND limit_use > 0`, `WHERE id = ? AND status = Pending`) using `gorm.Expr` and checking `RowsAffected == 1` inside transactions, plus post-insert uniqueness/limit invariant checks. | `internal/service/{order,invite,giftcard,user,auth}.go` |
| **FIN-02** | Critical | **Payment Webhook Amount, Currency & Gateway Binding Validation**: `NotifyResult` did not verify callback paid amount or currency against the order, nor check that the callback gateway matched `order.PaymentID`. | Extended `payment.NotifyResult` with `PaidAmountCents` and `Currency` across all 6 drivers (`EPay`, `AlipayF2F`, `MGate`, `CoinPayments`, `Coinbase`, `BTCPay`); updated `WebhookHandler.PaymentNotify` to enforce idempotent replay ACK on completed orders, verify `order.PaymentID == gw.ID`, reject underpayments (`PaidAmountCents < total + handling`), and reject currency mismatches. | `internal/payment/{registry,epay,alipay_f2f,mgate,coinpayments,coinbase,btcpay}.go`, `internal/handler/webhook.go` |

---

### D. WebSocket & Node Edge Security

| ID | Severity | Finding | Remediation | Files |
| :--- | :--- | :--- | :--- | :--- |
| **NODE-01** | Critical | **Machine-Mode WebSocket Cross-Node IDOR**: In `NodeSyncService.handleInboundMessage`, a `machine`-mode WS client could pass any arbitrary `node_id` in inbound frames (`sync.config`, `sync.users`, `report.traffic`, `report.alive`, `request.devices`) without verifying that `node_id` belonged to `cl.nodeIDs` (bound to `cl.machineID`). | Strictly checked `reqNID` membership in `cl.nodeIDs` under `cl.mu`; unauthorized cross-node requests now receive an `"error"` frame and are rejected immediately. | `internal/nodesvc/node_sync.go` |
| **NODE-02** | Medium | **WebSocket Frame Cap & Handshake Timeout**: `wsMaxMessageBytes` was `4 MiB` and `websocket.Upgrader` omitted `HandshakeTimeout`. | Tightened `wsMaxMessageBytes` to `1 MiB` (`SetReadLimit`) and set `HandshakeTimeout: 10 * time.Second`; verified read/write deadlines and constant-time token checks (`crypto.ConstantTimeEqual`) on both `server_token` and `machine.Token`. | `internal/nodesvc/node_sync.go`, `internal/handler/node_ws.go`, `internal/middleware/node_auth.go` |

---

### E. Go Dependency Supply-Chain CVE Upgrades

Upgraded `backend/go.mod` direct and transitive dependencies and ran `go mod tidy` (matching `deploy/Dockerfile` updated to `golang:1.26-alpine`):

| Module | Previous | Upgraded | Addressed Advisories / Improvements |
| :--- | :--- | :--- | :--- |
| `github.com/gin-gonic/gin` | `v1.10.1` | `v1.12.0` | Fixes BSON binding validation bypass & router security fixes |
| `github.com/jackc/pgx/v5` | `v5.5.5` | `v5.13.0` | Fixes PostgreSQL protocol / SQL-escaping advisories (CVE-2026-33815, CVE-2026-33816, CVE-2026-41889) |
| `golang.org/x/crypto` | `v0.38.0` | `v0.62.0` | Fixes SSH/TLS/crypto advisories (CVE-2026-42508, CVE-2026-46595, CVE-2026-46597, CVE-2026-56855, CVE-2026-78662) |
| `golang.org/x/net` | `v0.40.0` | `v0.65.0` | Latest HTTP/2, HTML, and proxy parsing security patches |
| `golang.org/x/text` | `v0.25.0` | `v0.45.0` | Latest Unicode/language parsing security patches |
| `github.com/golang-jwt/jwt/v5` | `v5.2.2` | `v5.4.0` | Latest JWT validation hardening |
| `github.com/redis/go-redis/v9` | `v9.8.0` | `v9.24.1` | Latest RESP/TLS client fixes |
| `github.com/go-sql-driver/mysql` | `v1.7.0` | `v1.11.0` | Latest MySQL driver security/protocol fixes |
| `gorm.io/gorm` + drivers | `v1.26.1` | `v1.31.2` (`mysql v1.6.0`, `postgres v1.6.3`) | Latest ORM fixes |

---

## 3. Usability & Data Investigations

### 3.1 `29.5 PB` Traffic Quota Anomaly Audit
- **Root Cause Confirmed:** Audited every code path touching `transfer_enable` (`model/plan.go`, `service/user.go`, `service/order.go`, `service/giftcard.go`, `migrate/importer.go`, `handler/console_users.go`, `frontend/src/features/console/UsersPage.tsx`). **Zero double-multiplication bugs exist** (`plan.transfer_enable` is stored in GiB and converted once via `Plan.TransferEnableBytes()`; `user.transfer_enable`, `u`, `d` are stored in Bytes; `migrate/importer.go` copies values verbatim).
- The `29.5 PB` (`~33,214,000,000,000,000` bytes) shown in the screenshot is verbatim migrated Xboard "unlimited quota" user data.
- **Defensive Hardening Added:**
  - Clamped `Plan.TransferEnableBytes()` against `int64` overflow (`maxTransferGB = math.MaxInt64 / (1 << 30)`).
  - Rejected negative `transfer_enable`, `u`, `d` values in `UserService.AdminUpdate`, `CreateSingleUser`, and `BatchGenerate`.
  - Coordinated with frontend (`@ux-users-qr`) so quotas `>= 100 TB` display cleanly as `Unlimited` / `不限流量` and unchanged huge quotas avoid JS float precision loss on `PUT /users/:id`.

### 3.2 User Subscription URL & Quick Single User Creation
- Verified `GET {api}{console}/users`, `GET {api}{console}/users/:id`, and `POST {api}{console}/users` ALWAYS hydrate `subscribe_url`, `token`, and `uuid` using `resolveSubscribeURL` (honoring `v2_settings.subscribe_url` / `v2_settings.app_url` including custom ports such as `:7001`).
- Added `POST {api}{console}/users` (`ConsoleUsersHandler.CreateUser` -> `UserService.CreateSingleUser`) supporting clean single-user creation with optional auto-generated strong 12-char `initial_password`, plan inheritance, custom quota/balance/expiry, and duplicate email `409 Conflict` detection.
- Enhanced `POST {api}{console}/users/generate` to accept optional direct `email` (when `count=1`), `transfer_enable`, `balance`, strong random default passwords (instead of email-as-password), and full custom-port `subscribe_url` hydration.

---

## 4. Verification Results

- **Static Analysis:** `CGO_ENABLED=0 go vet ./...` -> **0 warnings, exit 0**
- **Full Test Suite (16 Go packages + 17 new security tests in `security_hardening_test.go`):** `CGO_ENABLED=0 go test -count=1 ./...` -> **ALL 16 packages PASS**
- **Security Test Matrix (`TestSecurity_*`):**
  1. `TestSecurity_IDOR_BOLA_PortalAndClientV1`
  2. `TestSecurity_StaffVsAdmin_RBAC_AndSelfLockout`
  3. `TestSecurity_OpenRedirectRejection`
  4. `TestSecurity_SingleUseTokenAtomicRace`
  5. `TestSecurity_ConcurrentFinancialRaces` (balance, cancel refund, commission transfer, gift card, limited coupon)
  6. `TestSecurity_PaymentWebhookVerification` (underpayment, currency/gateway mismatch, exact settlement, idempotent replay)
  7. `TestSecurity_GzipBombAndMigrationDSNSafety`
  8. `TestSecurity_OversizedRequestBody413` (known Content-Length & chunked stream)
  9. `TestSecurity_CookieCSRFDefense` (cross-origin/null/Referer/Sec-Fetch-Site cookie blocked; same-origin cookie & header-auth API allowed)
  10. `TestSecurity_CRLFAndHeaderInjection` (`SubEngine` & `mailer`)
  11. `TestSecurity_SVG_XSS_BypassResistance` (10 XSS bypass vectors blocked; sandbox CSP verified)
  12. `TestSecurity_WebSocketReadLimitAndMachineIDOR` (cross-node IDOR blocked; >1 MiB frame terminates connection)
  13. `TestSecurity_SessionHygieneAndRevocation` (password change, admin reset, admin demotion, HTTPS cookie flags)
  14. `TestSecurity_RateLimitingAndTrustedProxies` (429 + `Retry-After`, spoofed `X-Forwarded-For` ignored, wildcard `trusted_proxies` rejected)
  15. `TestSecurity_NeutralHeadersAndZeroFOFA`
  16. `TestSecurity_ClientV1_ForgetCaptchaEnforced`
  17. `TestSecurity_QuickCreateUserAndCustomPortSubURL`

---

## 5. Production Deployment Hardening Checklist

1. **Secrets & Configuration (`config.yaml`)**:
   - Set unique random `auth.jwt_secret` (>= 32 bytes), random `routes.*` prefixes (`api_prefix`, `console_prefix`, `node_prefix`, `sub_prefix`, `hook_prefix`), and strong `server_token` in System Settings.
   - Configure `server.trusted_proxies` **ONLY** with the exact IP/CIDR of your reverse proxy (e.g. `["127.0.0.1"]`); NEVER use wildcards.
   - Restrict `stealth.console_allowlist` to administrator VPN/bastion CIDRs whenever possible.
   - Keep `legacy_bridge.*.enabled: false` after migration completes.
2. **Reverse Proxy (`deploy/nginx-stealth.conf`)**:
   - Enforce TLS 1.2/1.3 with `ssl_ecdh_curve X25519:prime256v1:secp384r1` and `server_tokens off`.
   - Keep `client_max_body_size 16m` by default (raise up to `100m` ONLY on your secret migration archive upload route if needed).
   - Enable the commented `limit_req_zone` on `/session/*` for edge-level volumetric DDoS protection.
   - Forward `X-Forwarded-Proto`, `X-Forwarded-Host`, `X-Forwarded-Port`, and `X-Forwarded-For` cleanly so custom ports (`:7001`) and `Secure` cookies work accurately.
3. **Containers & Runtime (`deploy/Dockerfile`, `deploy/docker-compose.yml`)**:
   - Run non-root (`10001:10001`), read-only root filesystem (`read_only: true`), `cap_drop: [ALL]`, `no-new-privileges:true`, and immutable binary (`chmod 555`).
   - Bind backend strictly to `127.0.0.1:8080` behind TLS reverse proxy; set strong passwords for MySQL and Redis (`--requirepass`) in HA mode.
4. **Operational Monitoring**:
   - Regularly review `GET {api}{console}/ops/audit-logs` for unexpected admin actions, payment gateway changes, or migration invocations.
   - Keep Go toolchain and module dependencies patched via periodic `go list -m -u all` and `govulncheck ./...`.
