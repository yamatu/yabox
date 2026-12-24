# Yabox Drop-In Migration & Zero-Downtime Cutover Specification

> **Status:** Authoritative Engineering Specification (Phase 1B)
> **Purpose:** Guarantee 100% seamless, data-preserving migration from ANY existing Xboard (or V2Board 1.7.x) deployment to Yabox—covering database compatibility, cryptographic credential continuity, live proxy node cutover (V2bX / XrayR / xboard-node), user subscription transition, and post-cutover stealth hardening.
> **Companion Specs:** [ARCHITECTURE.md](ARCHITECTURE.md) · [API_SPEC.md](API_SPEC.md) · [audit-schema.md](audit-schema.md) · [audit-fingerprints.md](audit-fingerprints.md)

---

## 1. Migration Philosophy: Stealth-First, Zero Data Loss, Zero User Disruption

Existing Xboard operators have three live assets that MUST NOT break during migration:
1. **The Database:** User accounts, bcrypt/legacy passwords, proxy UUIDs, 32-char subscription tokens, active plans, remaining traffic/expiry, balances, commissions, orders, coupons, gift cards, tickets, notices, knowledge base, server configs (all 11 protocols), host machines, templates, and historical statistics.
2. **Deployed Proxy Nodes (V2bX / XrayR / xboard-node):** Running across dozens of VPS servers worldwide, polling `/api/v1/server/UniProxy/*` or `/api/v2/server/*` (or WebSocket `/ws`) and relying on deterministic SS2022 server keys.
3. **End-User Proxy Clients (Clash / Mihomo / Sing-box / Shadowrocket / Surge / V2rayN):** Already configured with existing subscription URLs (`https://old-domain/s/<32-hex-token>`).

Yabox handles all three with **zero forced password resets**, **zero client disconnects**, and **zero permanent fingerprint exposure**.

---

## 2. Three Supported Database Migration Modes

### Mode A: Direct In-Place Database Attachment (Recommended — <30s Cutover)
Point Yabox's `config.yaml` directly at the existing Xboard MySQL / MariaDB / PostgreSQL / SQLite database (`database.table_prefix: "v2_"`).

1. Run pre-flight inspection (read-only):
   ```bash
   yabox migrate check -c config.yaml
   ```
   Outputs a full JSON/table diagnostic report:
   - Detected DB driver & version (`mysql` / `postgres` / `sqlite`)
   - Detected Xboard schema generation (modern unified `v2_server` vs legacy V2Board 1.7.x per-type tables)
   - Row counts for all 30 tables
   - **Pre-flight Safety Checks:**
     - Email normalization collision check (runs exact NFC + UTS46 IDNA `NormalizeEmail()` across all `v2_user.email` rows and reports any collisions before touching data)
     - Legacy password algorithm census (`bcrypt $2y$`, `md5`, `sha256`, `md5salt`, `sha256salt`)
     - Missing column / missing table check (e.g. older Xboard missing `v2_server_machine`, `v2_mail_templates`, `v2_admin_audit_log`, `v2_order.surplus_credit`, or `v2_ticket.last_reply_user_id`)
     - `v2_plan.prices` format check (modern JSON yuan vs legacy cent columns)
     - `v2_user.next_reset_at` NULL audit
2. Apply safe additive schema upgrades (if attaching to an older Xboard or V2Board 1.7.x DB):
   ```bash
   yabox migrate upgrade -c config.yaml --backup ./pre-yabox-backup.jsonl.gz
   ```
   - Automatically exports a full portable backup archive first.
   - Runs **only** the missing historical evolution steps from [audit-schema.md](audit-schema.md) §7 (unifying legacy `v2_server_{type}` preserving `code = old_id`, migrating old plan cent columns to `v2_plan.prices` JSON yuan, normalizing `v2_order.period`, renaming `refund_amount -> surplus_credit`, handling `v2_ticket.reply_status` inversion if `last_reply_user_id` column was absent, backfilling VLESS Reality uTLS & Trojan `tls_settings`, migrating `subscribe_template_*` to `v2_subscribe_templates`, creating any missing tables).
   - Never drops user data tables or alters existing `v2_server.created_at` values!
3. Start Yabox (`yabox serve -c config.yaml`) and stop the old Xboard container/process.

### Mode B: Cross-Engine Database Migration (`yabox migrate import`)
For operators switching database engines simultaneously (e.g. Xboard SQLite -> Yabox MySQL/PostgreSQL, or MySQL -> SQLite):
```bash
yabox migrate import \
  --from-driver mysql \
  --from-dsn "xboard:pass@tcp(127.0.0.1:3306)/xboard?parseTime=true" \
  --to-config ./config.yaml \
  --verify
```
- Initializes clean target schema with exact `v2_*` table layout.
- Streams every table in dependency order inside batched transactions (`1000` rows/batch), preserving **exact primary keys (`id`)**, **exact `created_at`/`updated_at` timestamps** (critical for SS2022 `server_key`!), **exact `uuid`s and `token`s**, **exact `password`/`password_algo`/`password_salt`**, and **exact JSON payloads**.
- Resets PostgreSQL `SERIAL`/`BIGSERIAL` sequences (`setval`) after inserting explicit IDs!
- Runs post-import verification comparing row counts, total user balance sum, total traffic sum, and sample SS2022 server key hashes between source and target.

### Mode C: Portable Snapshot Export/Import (CLI + Admin UI Wizard)
```bash
# Export full portable archive (optional AES-256-GCM encryption)
yabox export -c config.yaml -o ./snapshot.ybx.gz [--encrypt-key "..."]

# Dry-run validate & import via CLI or Operator Console (/ops/migration)
yabox import -c config.yaml -i ./snapshot.ybx.gz --dry-run
yabox import -c config.yaml -i ./snapshot.ybx.gz
```
Archive format: Gzipped tar containing `manifest.json` (schema version, table checksums, timestamp, currency/settings summary) + one newline-delimited JSON file (`tables/<name>.jsonl`) per table.

---

## 3. Exact Cryptographic & Data Compatibility Guarantees

| Data Asset | Xboard Format | Yabox Behavior |
|---|---|---|
| **Bcrypt Passwords** | PHP `$2y$10$...` (and `$2a$` / `$2b$`) | Verified natively by Go `golang.org/x/crypto/bcrypt.CompareHashAndPassword` (full `$2y$` support). Zero password resets required. |
| **Legacy Passwords** | `password_algo` = `md5`, `sha256`, `md5salt`, `sha256salt` + `password_salt` | Verified using `crypto/subtle.ConstantTimeCompare` (fixing upstream timing bug), then **transparently auto-rehashed to bcrypt** (`password_algo = NULL`, `password_salt = NULL`) on first successful login. |
| **Active Sanctum Sessions** | `personal_access_tokens` (`token = sha256(raw)`, `tokenable_type = App\Models\User`) | Yabox stores its own opaque session tokens in the **same** `personal_access_tokens` table using the exact same `SHA-256` hash convention. Existing non-expired Sanctum tokens can optionally remain valid during cutover (`auth.accept_legacy_sanctum: true`), or be revoked cleanly. |
| **Proxy UUIDs & Sub Tokens** | `v2_user.uuid` (UUID v4) & `v2_user.token` (32-hex) | Preserved 100% verbatim. Active proxy connections never drop. |
| **SS2022 `server_key`** | `base64(substr(md5(string(server.created_at_unix)), 0, 16\|32))` (using parent node if `parent_id` set) | Exact byte-for-byte replication in `internal/protocol/types.go` (`DeriveSS2022ServerKey`), plus fixed support for `2022-blake3-chacha20-poly1305` (32-byte key). |
| **11 Proxy Protocols** | `v2_server.protocol_settings` JSON + `cert_config` + `custom_outbounds` + `custom_routes` | All 11 protocol JSON schemas (`shadowsocks`, `vmess`, `vless`, `trojan`, `hysteria`, `tuic`, `anytls`, `socks`, `naive`, `http`, `mieru`) + TLS/Reality/uTLS/ECH/Multiplex/VLESS Encryption read and written with 100% schema fidelity. |
| **Plan Prices & Quotas** | `v2_plan.prices` (JSON major-unit float), `transfer_enable` (GiB) | Read/written in exact Xboard DB units; converted cleanly at service boundary to integer cents for Yabox APIs. |
| **Settings & Templates** | `v2_settings` (145+ keys), `v2_subscribe_templates` (6 clients), `v2_mail_templates` (5 HTML templates) | All existing settings, SMTP config, Telegram token, payment configs (`v2_payment`), subscribe rules, and custom email templates load immediately on first boot. **Stealth safeguard:** if `v2_settings.app_name` is literal `"XBoard"` or `"Xboard"`, Yabox substitutes `cfg.Stealth.BrandTitle` (`"Portal"`) in public HTML/headers until the operator sets a custom brand name! |
| **Orders, Coupons, Gift Cards, Tickets, Stats, Machines** | All remaining `v2_*` tables | 100% direct read/write compatibility including historical `v2_stat*`, `v2_traffic_reset_logs`, `v2_gift_card_*`, and `v2_server_machine*`. |

---

## 4. Seamless Node & Subscription Cutover (Opt-In Hardened Legacy Bridges)

### 4.1 Default Posture: 100% Stealth (All Bridges Disabled)
Out of the box (`deploy/config.example.yaml`), `legacy_bridge.node_bridge.enabled` and `legacy_bridge.sub_bridge.enabled` are **`false`**.
- Every legacy Xboard URL (`/api/v1/*`, `/api/v2/*`, `/s/*`, `/ws`) returns the exact neutral `404` / decoy response.
- Zero scanners (FOFA, Shodan, Censys, Nuclei) can detect Xboard or V2Board.

### 4.2 Opt-In `legacy_bridge.node_bridge` (Zero-Downtime V2bX / XrayR / xboard-node Transition)
Operators with live proxy nodes pointing at Xboard's `/api/v1/server/UniProxy/*` or `/api/v2/server/*` can enable `node_bridge` temporarily during fleet rollout:

```yaml
legacy_bridge:
  node_bridge:
    enabled: true
    # Defense-in-depth gates — ANY request failing a configured gate receives neutral 404!
    allowed_hosts:
      - "node-sync.internal-domain.example"  # Recommended: isolate node sync onto a dedicated non-public hostname
    allowed_cidrs:
      - "203.0.113.10/32"                    # Whitelist exact VPS node IPs!
      - "198.51.100.0/24"
    require_header: "X-Sync-Gate"            # Optional extra shared header gate
    require_value: "9f3b...random"
    enable_v1_uniproxy: true                 # /api/v1/server/UniProxy/{config,user,push,alive,alivelist,status}
    enable_v1_tidalab: false                 # /api/v1/server/{Shadowsocks,Trojan}Tidalab/*
    enable_v2_server: true                   # /api/v2/server/{handshake,report,config,user,push,alive,alivelist,status,machine/*}
    enable_legacy_ws: false                  # /ws (ONLY upgrades after passing ALL gates + valid token; else neutral 404!)
    sunset_at: "2027-01-15T00:00:00Z"        # Optional automatic shutoff timestamp
```

**Critical Stealth Guarantee of `node_bridge`:**
Even while `node_bridge.enabled: true`, an unauthenticated scanner probing the main panel domain (`https://panel.example.com/api/v1/server/UniProxy/config`) fails `allowed_hosts` / `allowed_cidrs` / `token` auth **before** validation and receives the **exact neutral `404`**—NEVER Xboard's `422 validation.required` or `400 workerman`!

**Real-Time Cutover Telemetry:**
Yabox tracks every node's last sync channel in memory/Redis (`yabox_edge_http`, `yabox_edge_ws`, `legacy_v1_uniproxy`, `legacy_v2_server`, `legacy_ws`) and surfaces it in `GET {api}{console}/migration/bridge-status` and the Operator Console **Migration Wizard**, showing exact fleet progress (`e.g. 14 / 15 nodes using Yabox native /edge`).

### 4.3 Opt-In `legacy_bridge.sub_bridge` (Zero-Disruption User Subscription Transition)
Allows existing user clients configured with old `https://domain/s/<token>` or `/api/v1/client/subscribe?token=<token>` URLs to continue updating seamlessly while users gradually switch to Yabox's new `{sub_prefix}/:token` URLs:

```yaml
legacy_bridge:
  sub_bridge:
    enabled: true
    legacy_paths:
      - "/s"                       # Existing v2_settings.subscribe_path
      - "/api/v1/client/subscribe" # Legacy V2Board/Xboard query endpoint
    allowed_hosts:
      - "sub.example.com"          # Strongly recommended: separate sub domain from main panel domain
    require_query: ""              # Optional extra query key=value gate
    sunset_at: "2027-02-01T00:00:00Z"
```

**Critical Stealth Guarantee of `sub_bridge`:**
- Requests with missing or invalid tokens ALWAYS return **neutral `404`** (eliminating Xboard's `403 "token is null"` and `403 "token is error"` fingerprints!).
- Only a valid, authenticated 32-hex active user token receives a subscription payload.
- Tracks daily hit counts (`legacy_sub_hits` vs `native_sub_hits`) so the operator sees when legacy traffic approaches zero and safely shuts off `sub_bridge`.

---

## 5. Automatic Node Config Generator (`internal/migrate/nodegen.go`)

Available via CLI (`yabox node-config`) and Operator Console (`GET {api}{console}/nodes/:id/agent-config` & `GET {api}{console}/migration/fleet-configs`):

### 5.1 Supported Node Daemons & Output Formats

1. **V2bX (`--format v2bx` -> `config.json`):**
   - Generates complete `Nodes[]` JSON entries (`ApiHost`, `ApiKey`, `NodeID`, `NodeType`, `Timeout`).
   - **Mode `bridge` (Unmodified Stock V2bX Binary):** Points `ApiHost` at the operator's dedicated IP-whitelisted `node_bridge` domain (e.g. `https://sync-9k2m.example.com`), using `v2_settings.server_token` and the node's `id`. Zero public fingerprint on the main panel domain!
   - **Mode `native` (With Stealth Nginx/Caddy Edge Rewrite or Native Yabox Node Adapter):** Generates both the V2bX `config.json` pointing to a local/sidecar path-rewriting proxy OR custom base path mapping `/api/v1/server/UniProxy/config -> {node_prefix}/profile`, `/user -> {node_prefix}/roster`, `/push -> {node_prefix}/telemetry`, `/alive -> {node_prefix}/presence`, `/alivelist -> {node_prefix}/presence`, `/status -> {node_prefix}/health` plus injecting `X-Edge-Token`.
2. **XrayR (`--format xrayr` -> `config.yml`):**
   - Generates `Nodes[]` YAML (`PanelType: "NewV2board"`, `ApiConfig: {ApiHost, ApiKey, NodeID, NodeType, EnableVless, VlessFlow, SpeedLimit, DeviceLimit}`, `ControllerConfig`).
3. **xboard-node Machine Mode (`--format xboard-node` -> `config.yaml` + systemd install snippet):**
   - Generates Machine Mode configuration using `v2_server_machine.id` + `token` and `{node_prefix}/stream` WebSocket endpoint (or hardened `node_bridge` V2 endpoint during transition).

---

## 6. Payment & Telegram Webhook Cutover

1. **Payment Gateways:**
   - Yabox generates new stealth callback URLs: `https://<notify_domain>{hook}/pay/{driver}/{uuid}`.
   - Because gateways like AlipayF2F, EPay, MGate, and CoinPayments receive `notify_url` dynamically per checkout request in `pay()`, **no gateway dashboard reconfiguration is required** for those 4 drivers—new orders automatically receive callbacks on Yabox's `{hook}/pay/*`!
   - For **BTCPay** and **Coinbase Commerce** (which configure static webhook URLs in their merchant dashboards), the Operator Console Gateway table highlights the new `{hook}/pay/{driver}/{uuid}` URL with one-click copy.
2. **Telegram Bot Webhook:**
   - One click on **"Register Webhook"** (`POST {api}{console}/settings/tg-webhook`) updates Telegram's `setWebhook` to `https://<domain>{hook}/tg/{secret}` with `secret_token` header, immediately cutting over bot commands and notifications with zero downtime.

---

## 7. Operator Zero-Downtime Cutover Runbook

1. **Backup:** Snapshot existing Xboard DB (`mysqldump` / `pg_dump` / copy `database.sqlite`) and `.env`.
2. **Configure Yabox:** Copy `deploy/config.example.yaml` -> `config.yaml`, set randomized `routes.*`, `auth.jwt_secret`, `auth.cookie_name`, `stealth.favicon_seed`, and point `database.*` at existing DB (`table_prefix: "v2_"`).
3. **Pre-Flight Check:** Run `yabox migrate check -c config.yaml` (verify zero email collisions and check schema status; run `yabox migrate upgrade` if upgrading from older Xboard/V2Board).
4. **Optional Transition Window:** If migrating a live fleet, temporarily enable `legacy_bridge.node_bridge` (restricted to `allowed_cidrs` of your VPS nodes and/or dedicated sync host) and `legacy_bridge.sub_bridge` (on dedicated sub host) with a `sunset_at` date.
5. **Swap Traffic:** Start `yabox serve -c config.yaml`, switch reverse proxy upstream from Xboard (`:7001`) to Yabox (`:8080`), stop Xboard container.
6. **Verify Core Flows:** Log into Operator Console (`https://domain{console_prefix}`), verify Dashboard KPIs, existing user login, subscription fetch, and live node sync status.
7. **Re-register Telegram Webhook & Static Crypto Webhooks:** Click "Set Telegram Webhook" in Console Settings; update BTCPay/Coinbase webhook URLs if used.
8. **Roll Out Native Node Configs & Sunset Bridges:** Use the Console Migration Wizard / `yabox node-config` to transition nodes to `{node_prefix}`, watch bridge telemetry hit `0`, then set `legacy_bridge.*.enabled: false`.
9. **Fingerprint Verification:** Confirm `GET /api/v1/guest/comm/config`, `GET /assets/admin/.git`, `GET /theme/Xboard/config.json`, `GET /ws`, `GET /api/v1/server/UniProxy/config`, and `GET /favicon.ico` all return zero Xboard/V2Board/Yabox signatures!
10. **Rollback Plan:** Because Mode A keeps `v2_*` tables 100% Xboard-compatible (and Mode B/C preserve the untouched source backup), rolling back requires only switching the reverse proxy back to Xboard and restarting the old container.
