# Xboard / V2Board -> Yabox Zero-Downtime Migration Handbook

**从现有 Xboard（或 V2Board 1.7.x）零数据丢失、零密码重置、零用户断连平滑迁移至 Yabox 完整操作手册**

---

## 1. What Stays 100% Intact / 迁移无缝保留清单

| Asset | Continuity Guarantee |
|---|---|
| **User Passwords** | PHP `$2y$` bcrypt hashes verify natively in Go (`x/crypto/bcrypt`). Legacy `md5`, `sha256`, `md5salt`, `sha256salt` hashes verify in constant-time and auto-rehash transparently to bcrypt on next login. **Zero forced password resets.** |
| **Active Sanctum Sessions** | Enable `auth.accept_legacy_sanctum: true` in `config.yaml` during cutover to accept existing non-expired Laravel `personal_access_tokens` SHA-256 hashes seamlessly. |
| **Proxy UUIDs & Sub Tokens** | `v2_user.uuid` and 32-hex `v2_user.token` stay byte-for-byte identical. Active proxy connections never drop. |
| **Shadowsocks 2022 `server_key`** | `v2_server.created_at` Unix timestamps (and `parent_id` inheritance) are preserved verbatim, deriving identical SS2022 server keys—including fixed 32-byte support for `2022-blake3-chacha20-poly1305`. |
| **All 11 Proxy Protocols** | `shadowsocks`, `vmess`, `vless`, `trojan`, `hysteria`, `tuic`, `anytls`, `socks`, `naive`, `http`, `mieru` + `protocol_settings`, `cert_config`, `custom_outbounds`, `custom_routes`, `rate_time_ranges`, and `group_ids` (`["1","2"]`). |
| **Commerce & Operations Data** | Plans (`v2_plan.prices` yuan <-> cents), balances, commissions, traffic `u`/`d`/`transfer_enable`, orders, coupons, gift cards, tickets, notices, knowledge base, settings, plugins, templates, stats, and host machines. |

---

## 2. Step 0 — Always Back Up First / 迁移前强制备份

Before touching any database, snapshot your live Xboard database and `.env`:

```bash
# MySQL / MariaDB
mysqldump --single-transaction --routines --triggers -u xboard -p xboard > xboard-backup-$(date +%F).sql

# PostgreSQL
pg_dump -Fc -U xboard xboard > xboard-backup-$(date +%F).dump

# SQLite (stop writes or copy with sqlite3 .backup)
cp /path/to/xboard/.docker/.data/database.sqlite ./xboard-backup-$(date +%F).sqlite
```

Prepare your Yabox `config.yaml` from [deploy/config.example.yaml](deploy/config.example.yaml), randomizing:
- `routes.*` (`api_prefix`, `console_prefix`, `sub_prefix`, `node_prefix`, `hook_prefix`, `asset_prefix`)
- `auth.jwt_secret` (64 random hex chars, or leave blank for auto-generation)
- `auth.cookie_name` (e.g. `sid`)
- `stealth.favicon_seed` (random per-instance hex seed)

---

## 3. Choose Your Database Migration Mode / 选择数据库迁移模式

### Mode A: Direct In-Place Attach (Recommended — <30s Cutover)
**Best for:** Keeping your existing MySQL, MariaDB, PostgreSQL, or SQLite database in place.

1. Point `database.*` in `config.yaml` at your existing Xboard DB (`table_prefix: "v2_"`).
2. Run **read-only** pre-flight diagnostics:
   ```bash
   yabox migrate check -c config.yaml
   ```
   Review the inspection report:
   - Detected DB driver & version, schema generation (`xboard-v2` / `v2board-1.7.x` / `yabox`)
   - Exact row counts for all 30 tables + any legacy V2Board 1.7.x split server tables
   - Password hash algorithm census (`bcrypt-$2y$`, `md5`, `sha256`, `md5salt`, `sha256salt`)
   - **Canonical NFC + UTS46 IDNA email collisions** (blocking if > 0)
   - Active users missing `next_reset_at`
   - Missing newer tables/columns (`v2_server_machine`, `v2_admin_audit_log`, `v2_order.surplus_credit`, `v2_ticket.last_reply_user_id`, etc.)

3. If email collisions or missing `next_reset_at` values were reported, dry-run and fix safely:
   ```bash
   # Preview changes first (zero writes)
   yabox migrate fix-email -c config.yaml --dry-run
   yabox migrate fix-reset -c config.yaml --dry-run

   # Apply repairs cleanly
   yabox migrate fix-email -c config.yaml
   yabox migrate fix-reset -c config.yaml
   ```
   > `fix-email` keeps the highest-priority account (admin -> active plan -> highest balance -> earliest ID) at the canonical email and suffixes colliding duplicates as `<local>+dup<id>@<domain>`, recording the original address in `remarks`.

4. Apply safe additive schema upgrades (creates missing tables/columns, unifies V2Board 1.7.x split server tables, converts legacy plan cent columns, normalizes `v2_order.period`, copies `refund_amount -> surplus_credit`, fixes pre-2026-04 `v2_ticket.reply_status`, backfills VLESS Reality uTLS & Trojan TLS, migrates `subscribe_template_*` settings—**never dropping data or changing `v2_server.created_at`**):
   ```bash
   yabox migrate upgrade -c config.yaml --backup ./pre-yabox-backup.jsonl.gz
   ```

5. Start Yabox (`yabox serve -c config.yaml`), switch your reverse proxy upstream from Xboard (`:7001`) to Yabox (`:8080`), and stop Xboard.

---

### Mode B: Cross-Engine Database Import (`SQLite <-> MySQL <-> PostgreSQL`)
**Best for:** Switching database engines simultaneously OR importing from legacy V2Board 1.7.x into a brand-new Yabox database without touching the old database.

```bash
# 1. Dry-run validate source schema & data first
yabox migrate import \
  --from-driver mysql \
  --from-dsn "xboard:password@tcp(127.0.0.1:3306)/xboard?charset=utf8mb4&parseTime=True" \
  --from-prefix "v2_" \
  -c config.yaml \
  --dry-run

# 2. Execute live cross-engine import with automatic post-import verification
yabox migrate import \
  --from-driver mysql \
  --from-dsn "xboard:password@tcp(127.0.0.1:3306)/xboard?charset=utf8mb4&parseTime=True" \
  --from-prefix "v2_" \
  -c config.yaml \
  --truncate \
  --verify
```

What `--verify` guarantees automatically after import:
- Exact row counts across all 30 imported tables
- Exact sum of `v2_user.balance` and `v2_user.u + v2_user.d` between source and target
- Byte-for-byte identical SS2022 `server_key` derivation on every Shadowsocks-2022 server (including `parent_id` relays)
- PostgreSQL `SERIAL`/`BIGSERIAL` sequences automatically advanced via `setval()`

You can also run Mode B interactively from the Operator Console at **`https://<domain>{console_prefix}` -> Migration -> Import & Snapshots**.

---

### Mode C: Portable `.jsonl.gz` Snapshot Export & Import
**Best for:** Air-gapped server moves, cross-cloud migrations, scheduled portable backups, or Operator Console upload/download.

```bash
# Export full deterministic .jsonl.gz snapshot (with SHA-256 per-table & archive checksums)
yabox export -c config.yaml -o ./yabox-snapshot.jsonl.gz

# Optional: encrypt snapshot at rest with AES-256-GCM
yabox export -c config.yaml -o ./yabox-snapshot.ybx.enc --encrypt-key "your-strong-passphrase"

# Optional: mask sensitive secrets for safe staging/debug copies
yabox export -c config.yaml -o ./staging-sanitized.jsonl.gz --mask-secrets

# Validate integrity & checksums without touching target DB
yabox import -c config.yaml -i ./yabox-snapshot.jsonl.gz --dry-run

# Restore atomically into any target DB dialect (SQLite / MySQL / PostgreSQL)
yabox import -c config.yaml -i ./yabox-snapshot.jsonl.gz --truncate
```

> If a single byte of the archive is corrupted or tampered with, checksum validation fails before commit and the entire restore transaction rolls back atomically.

---

## 4. Phased Zero-Downtime Node & Subscription Cutover / 节点与订阅无感切换

By default, all legacy bridges are **disabled** (`legacy_bridge.*.enabled: false`) so your Yabox panel has **zero** Xboard/V2Board fingerprint surface.

If you have live proxy nodes (V2bX / XrayR / xboard-node) and active end-user subscriptions that cannot be updated simultaneously, follow this 3-phase cutover:

### Phase 1: Enable Hardened Opt-In Transition Bridges (Time-Bounded)

Configure `legacy_bridge` in `config.yaml` with defense-in-depth gates:

```yaml
legacy_bridge:
  node_bridge:
    enabled: true
    # Isolate node sync onto a dedicated non-public hostname (NEVER your main panel domain!)
    allowed_hosts:
      - "sync-9k2m.internal.example"
    # Whitelist exact VPS node IP CIDRs
    allowed_cidrs:
      - "203.0.113.10/32"
      - "198.51.100.0/24"
    # Optional extra secret header gate
    require_header: "X-Sync-Gate"
    require_value: "replace-with-random-hex"
    enable_v1_uniproxy: true
    enable_v2_server: true
    enable_legacy_ws: false
    sunset_at: "2027-02-01T00:00:00Z"

  sub_bridge:
    enabled: true
    legacy_paths:
      - "/s"
      - "/api/v1/client/subscribe"
    allowed_hosts:
      - "sub.example.com"
    sunset_at: "2027-03-01T00:00:00Z"
```

> **Stealth Guarantee:** Even while bridges are active, ANY request failing `allowed_hosts`, `allowed_cidrs`, `require_header`, `sunset_at`, or token authentication receives the exact neutral `404`—never Xboard's `422 validation.required`, `400 workerman`, or `403 "token is error"`.

### Phase 2: Generate & Roll Out Native Stealth Node Configs

Use the built-in Node Config Generator via CLI or Operator Console (**Migration -> Node Config Generator**):

```bash
# V2bX (JSON or YAML)
yabox node-config -c config.yaml --node-id 1 --format v2bx --mode native
yabox node-config -c config.yaml --node-id 1 --format v2bx-yaml --mode bridge

# XrayR (YAML)
yabox node-config -c config.yaml --node-id 1 --format xrayr --mode native

# Edge-Agent / xboard-node (Single node or full ServerMachine fleet)
yabox node-config -c config.yaml --machine-id 1 --format edge-agent --mode native
```

### Phase 3: Monitor Telemetry & Sunset Bridges

1. Open Operator Console -> **Migration -> Transition Bridge** (`GET {api}{console}/migration/bridge-status`).
2. Watch **Native Sync Nodes** climb to `100%` and **Legacy Sub Hits (24h)** drop toward `0`.
3. Set `legacy_bridge.node_bridge.enabled: false` and `legacy_bridge.sub_bridge.enabled: false`, remove any temporary bridge Nginx block, and reload Yabox.

---

## 5. Payment Gateway & Telegram Webhook Cutover / 支付与机器人回调切换

1. **Dynamic-Notify Payment Gateways (AlipayF2F, EPay, MGate, CoinPayments):**
   Yabox passes the new stealth `notify_url` (`https://<domain>{hook_prefix}/pay/{driver}/{uuid}`) per order automatically—**no merchant dashboard edits needed** for new orders.
2. **Static-Webhook Crypto Gateways (BTCPay, Coinbase Commerce):**
   Open Operator Console -> **Gateways**, copy the displayed Yabox `notify_url` for each gateway, and update the webhook URL in your BTCPay / Coinbase merchant portal.
3. **Telegram Bot:**
   Open Operator Console -> **Settings -> Telegram** and click **Register Webhook** (updates Telegram `setWebhook` to `https://<domain>{hook_prefix}/tg/{secret}` with `X-Telegram-Bot-Api-Secret-Token`).

---

## 6. Post-Cutover Zero-Fingerprint Verification / 迁移后隐蔽性自检

Run the following checks against your public panel domain after sunsetting bridges:

```bash
DOMAIN="https://portal.example.com"

# 1. All legacy Xboard/V2Board endpoints must return identical neutral 404 with zero CORS headers
for p in /api/v1/guest/comm/config /api/v1/server/UniProxy/config /api/v2/server/config /assets/admin/index.html /theme/Xboard/config.json /ws /s/invalidtoken /random-probe-404; do
  echo "=== $p ==="
  curl -sS -D - -o /dev/null "$DOMAIN$p" | grep -iE '^(HTTP/|server:|x-powered-by:|via:|access-control-)'
done

# 2. Root HTML must contain zero Xboard/V2Board/Yabox or window.settings strings
curl -sS "$DOMAIN/" | grep -iE 'xboard|v2board|yabox|window\.settings|routerBase' || echo "PASS: clean HTML"

# 3. Favicon must return HTTP 200 with a unique per-instance icon (not 404)
curl -sS -o /dev/null -w "favicon.ico HTTP %{http_code} (%{size_download} bytes)\n" "$DOMAIN/favicon.ico"
```

---

## 7. Instant Rollback Plan / 零损回滚方案

- **Mode A (In-Place Attach):** Yabox's migrations are strictly additive and preserve every `v2_*` table, column, password hash, unit convention, and timestamp format required by Xboard. To roll back immediately:
  1. Stop Yabox (`docker compose stop yabox` or `systemctl stop yabox`).
  2. Switch Nginx upstream back to Xboard (`127.0.0.1:7001`) and reload Nginx.
  3. Start your original Xboard container/process and re-register the Xboard Telegram webhook if needed.
- **Mode B / Mode C:** Your original source database and pre-migration backup snapshot (`pre-yabox-backup.jsonl.gz` / SQL dump) remain completely untouched.
