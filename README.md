# Yabox

**零指纹隐蔽架构 · 单二进制 Go 后端 + 现代 React 控制台 · 无缝平滑迁移 Xboard / V2Board**

**Zero-Fingerprint Stealth Architecture · Single Static Go Binary + Modern React SPA · Seamless Xboard / V2Board Drop-In Migration**

---

## 1. Overview / 项目概览

Yabox is a ground-up Go 1.25+ and React 18/TypeScript rewrite of Xboard designed for:

- **Zero Cyberspace Fingerprints (0% FOFA / Shodan / Censys / Nuclei Detection):** Dynamic operator-chosen route prefixes, zero inline HTML config injection, opaque hash-only asset names, unique per-deployment favicons, auth-before-validation on every stealth endpoint, strict same-origin CORS, neutral error envelopes, and 404-masked Console routes.
- **Single Static Binary (`CGO_ENABLED=0`):** Replaces Xboard's 5-process PHP stack (`Caddy + Swoole/Octane + Horizon + Workerman + Redis`) with one self-contained Go binary running HTTP, native Go WebSocket node sync hub, background worker pools, cron scheduler, and SPA static host—working standalone on SQLite + in-memory cache or scaled horizontally on MySQL/PostgreSQL + Redis.
- **100%+ Functional Parity:** All 11 proxy protocols (`shadowsocks`, `vmess`, `vless`, `trojan`, `hysteria`, `tuic`, `anytls`, `socks`, `naive`, `http`, `mieru`), 11 subscription renderers (Clash / ClashMeta / Sing-box 1.10–1.13 / Stash / Surge / Surfboard / Loon / Quantumult X / Shadowrocket / SIP008 / Base64), 6 payment gateways, Telegram Bot, 18 Operator Console modules, and 10+3 User Portal pages (including Gift Cards, Active Sessions, and Magic-Link Login).
- **Zero-Downtime Xboard Migration & Client Compatibility:** Direct read/write compatibility with existing `v2_*` databases (Mode A in-place attach, Mode B cross-engine import + V2Board 1.7.x auto-upgrade, Mode C portable `.jsonl.gz` snapshots), native PHP `$2y$` bcrypt + legacy hash auto-rehash, byte-for-byte SS2022 `server_key` compatibility, opt-in hardened transition bridges, zero-edit `Xboard-Mihomo` client docking (`routes.client_prefix` or UA-gated `legacy_bridge.client_bridge`), and automatic V2bX / XrayR / Edge-Agent config generation.

> 需要从现有 Xboard 或 V2Board 1.7.x 无感迁移？请参阅完整迁移手册：[MIGRATION.md](MIGRATION.md)

---

## 2. Architecture / 架构总览

```text
yabox/
├── backend/
│   ├── cmd/yabox/            # CLI entrypoint: serve, migrate, export, import, admin, node-config
│   ├── internal/
│   │   ├── config/           # YAML + YABOX_* ENV config, prefix normalization, secret auto-gen
│   │   ├── database/         # GORM SQLite (pure-Go WAL) / MySQL / PostgreSQL + additive migrator
│   │   ├── model/            # 30 Xboard-compatible v2_* + personal_access_tokens models
│   │   ├── stealth/          # Header sanitizer, neutral 404/decoy, seeded favicon, in-memory SPA
│   │   ├── middleware/       # Session/Sanctum auth, 404-masked AdminAuth, EdgeAuth, rate limit, audit
│   │   ├── protocol/         # 11 protocols, SS2022 key derivation, Reality/ECH keygen, 11 sub renderers
│   │   ├── nodesvc/          # Node/Machine/DeviceState services & native WebSocket sync hub
│   │   ├── service/          # Auth, Users, Plans, Orders, Coupons, GiftCards, Tickets, Stats, TG, Mail
│   │   ├── payment/          # AlipayF2F, EPay, MGate, BTCPay, Coinbase, CoinPayments
│   │   ├── scheduler/        # robfig/cron/v3 jobs & in-process goroutine worker pools
│   │   ├── migrate/          # Mode A/B/C migration engine, DB inspector, email/reset fixers, nodegen
│   │   └── handler/          # Gin REST handlers, Subscription, Node HTTP/WS & opt-in Legacy Bridge
│   └── pkg/                  # crypto (bcrypt/legacy/IDNA), cache (memory/redis), mailer, resp
├── frontend/                 # Vite 6 + React 18 + TS + Tailwind v4 SPA (User Portal + Lazy Console)
├── deploy/
│   ├── Dockerfile            # Multi-stage Node 22 + Go 1.25 -> non-root Alpine image
│   ├── docker-compose.yml    # Standalone SQLite default + `--profile ha` MySQL 8.4 & Redis 7
│   ├── config.example.yaml   # Complete annotated configuration template
│   └── nginx-stealth.conf    # Hardened TLS 1.3 stealth reverse proxy template
├── docs/                     # Architecture, API, Migration, and Compatibility Specifications
└── MIGRATION.md              # Zero-downtime Xboard / V2Board migration handbook
```

---

## 3. Anti-Fingerprint Stealth Checklist / 12 层零指纹检查清单

| # | Vector | Yabox Protection |
|---|---|---|
| 1 | Server banners | Suppresses `Server`, `X-Powered-By`, `Via` (or mimics configured `stealth.server_header`) |
| 2 | Fixed URL paths | All 6 route prefixes (`api`, `console`, `sub`, `node`, `hook`, `asset`) customizable in `config.yaml` |
| 3 | Inline HTML config | Zero inline `<script>`, zero `window.settings` / `window.routerBase`, runtime token substitution in JS bundle |
| 4 | Admin path oracle | Unauthenticated or non-admin probes to `{console}` / `{api}{console}/*` return exact neutral `404` |
| 5 | Auth-after-validation | `{node}/*`, `{node}/stream`, and legacy bridges authenticate BEFORE parsing input (neutral `404`, never `422` / `400 workerman`) |
| 6 | Legacy path probes | `/api/v1/*`, `/api/v2/*`, `/s/*`, `/ws`, `/theme/*`, `/assets/admin/*`, `/horizon*` blackholed with identical neutral `404` |
| 7 | Wildcard CORS | Zero CORS headers emitted unless `stealth.cors_allowed_origins` explicitly matches `Origin` |
| 8 | Static favicon hash | Deterministic unique per-instance SVG/ICO derived from randomized `stealth.favicon_seed` (or custom `favicon_path`) |
| 9 | Framework cookies | Neutral configurable cookie (`sid`) & header (`X-Session-Token`), zero `xboard_session` / `laravel_session` |
| 10 | Framework errors | Uniform neutral JSON envelope (`{"ok":false,"code":"...","message":"..."}`), custom `NoRoute`/`NoMethod`/`Recovery` |
| 11 | Brand/CDN leaks | Zero Gravatar/V2EX/GitHub links; auto-strips literal `"XBoard"`/`"V2Board"`/`"Yabox"` in `<title>` and subscription filenames |
| 12 | Passive root crawl | Optional `stealth.decoy_mode: "static"` serves benign static site on `/` while mounting Portal at `routes.portal_prefix` |

---

## 4. Quick Start / 快速部署

### Option A: Docker Compose (Recommended / 推荐)

```bash
# 1. Copy and customize config (randomize routes.*, jwt_secret, favicon_seed)
cp deploy/config.example.yaml deploy/config.yaml

# 2A. Standalone mode (SQLite WAL + in-memory cache, zero external dependencies)
docker compose -f deploy/docker-compose.yml up -d --build

# 2B. High-Availability mode (MySQL 8.4 + Redis 7)
docker compose -f deploy/docker-compose.yml --profile ha up -d --build
```

Create your initial administrator account:

```bash
docker compose -f deploy/docker-compose.yml exec yabox \
  /app/yabox admin create -c /data/config.yaml --email admin@example.com --password 'StrongPassword!123'
```

### Option B: Bare-Metal / Local Source Build

```bash
# Build frontend SPA
cd frontend
pnpm install --frozen-lockfile
pnpm build

# Build static Go binary
cd ../backend
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ../bin/yabox ./cmd/yabox

# Prepare config and run
cp ../deploy/config.example.yaml ../config.yaml
../bin/yabox admin create -c ../config.yaml --email admin@example.com --password 'StrongPassword!123'
../bin/yabox serve -c ../config.yaml
```

---

## 5. Customizing Route Prefixes & Stealth Reverse Proxy / 自定义路径与隐蔽反代

Edit `routes` in `config.yaml`—**no frontend rebuild required** (Yabox patches the entry bundle in memory on startup):

```yaml
routes:
  api_prefix: "/gw"          # JSON API root
  console_prefix: "/ops"     # Operator Console SPA & Console API (/gw/ops/*)
  sub_prefix: "/feed"        # User subscriptions (/feed/:token)
  node_prefix: "/edge"       # Proxy node HTTP & WebSocket (/edge/stream)
  client_prefix: "/c8x2"     # Optional stealth Xboard-Mihomo client prefix (blank = disabled)
  hook_prefix: "/cb"         # Payment & Telegram webhooks
  asset_prefix: "/static"    # Immutable hashed SPA assets
```

Then point Nginx at `127.0.0.1:8080` using [deploy/nginx-stealth.conf](deploy/nginx-stealth.conf), updating `location = /edge/stream` and `location ^~ /static/` to match your customized `node_prefix` and `asset_prefix`.

---

## 6. CLI Command Reference / CLI 命令速查

```bash
# Run HTTP + WebSocket + Cron + Worker server
yabox serve -c config.yaml

# Administrator management
yabox admin create -c config.yaml --email admin@example.com --password '...'
yabox admin reset-password -c config.yaml --email admin@example.com --password '...'
yabox admin show-path -c config.yaml

# Xboard / V2Board Migration & Repair (see MIGRATION.md)
yabox migrate check -c config.yaml
yabox migrate upgrade -c config.yaml --backup ./pre-yabox.jsonl.gz
yabox migrate fix-email -c config.yaml [--dry-run]
yabox migrate fix-reset -c config.yaml [--dry-run]
yabox migrate import --from-driver mysql --from-dsn "..." -c config.yaml --verify

# Portable .jsonl.gz Snapshots (Mode C)
yabox export -c config.yaml -o ./snapshot.jsonl.gz [--mask-secrets] [--encrypt-key "..."]
yabox import -c config.yaml -i ./snapshot.jsonl.gz [--dry-run] [--truncate] [--encrypt-key "..."]

# Fleet Proxy Node Config Generator (V2bX / XrayR / Edge-Agent)
yabox node-config -c config.yaml --node-id 1 --format v2bx --mode native
yabox node-config -c config.yaml --node-id 1 --format xrayr --mode bridge
yabox node-config -c config.yaml --machine-id 1 --format edge-agent --mode native

# Print build version
yabox version
```

---

## 7. Documentation / 文档索引

- [MIGRATION.md](MIGRATION.md) — Step-by-step zero-downtime Xboard / V2Board migration & rollback handbook
- [docs/XBOARD_MIHOMO_COMPAT.md](docs/XBOARD_MIHOMO_COMPAT.md) — Zero-edit `Xboard-Mihomo` client stealth docking guide (path-prefixed & UA-gated bare-origin)
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — System architecture & 12-layer anti-fingerprint specification
- [docs/API_SPEC.md](docs/API_SPEC.md) — Complete API contract & legacy endpoint mapping
- [docs/MIGRATION_SPEC.md](docs/MIGRATION_SPEC.md) — Engineering migration & legacy bridge specification
- [docs/audit-schema.md](docs/audit-schema.md) — Full 30-table `v2_*` schema compatibility reference
