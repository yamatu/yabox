# Xboard-Mihomo Zero-Edit Client Compatibility Guide / Xboard-Mihomo 零修改客户端对接指南

> **Zero Client Code Changes · 0/12 FOFA Exposure · Full ClashMeta/Mihomo Protocol Support (`vless+xhttp`, `anytls`, `reality`, `hysteria2`, `tuic`, `ss2022`)**  
> **客户端零改动 · 0/12 FOFA 指纹暴露 · 完整支持全协议 ClashMeta/Mihomo 原生订阅**

Yabox ships a complete, opt-in Xboard V1 (and V2Board alias) client compatibility layer (`backend/internal/handler/client_v1.go`) engineered directly against `Xboard-Mihomo`'s Flutter/Dart `flutter_xboard_sdk` (`dio 5.8.0+1`) and embedded Mihomo core (`validateImportedRawConfig`).

By default, **both** `routes.client_prefix` (`""`) and `legacy_bridge.client_bridge.enabled` (`false`) are **disabled**, preserving stock Yabox's **0/12 FOFA fingerprint posture**.

---

## 1. Two Zero-FOFA Deployment Modes / 两种零指纹对接模式

### Mode A (Recommended / 推荐): Stealth Path-Prefixed Docking (`routes.client_prefix`)

Both `DomainRacingService` and `Dio 5.8.0+1` concatenate `baseUrl + "/api/v1/..."` literally, preserving arbitrary secret path prefixes such as `/c8x2` **without modifying a single line of `Xboard-Mihomo` code**.

#### Step 1 — Configure Yabox (`config.yaml`)

```yaml
routes:
  api_prefix: "/gw"
  console_prefix: "/ops"
  sub_prefix: "/feed"
  node_prefix: "/edge"
  client_prefix: "/c8x2"     # Choose your own random secret slug (or set YABOX_ROUTES_CLIENT_PREFIX=/c8x2)
  hook_prefix: "/cb"
  asset_prefix: "/static"

legacy_bridge:
  node_bridge:
    enabled: false
  sub_bridge:
    enabled: false
  client_bridge:
    enabled: false           # Root /api/v1/* stays 100% 404-blackholed (0/12 FOFA!)
```

#### Step 2 — Point Hosted `config.json` / `remote.config.json` to `https://<domain>:<port>/c8x2`

Update your remote config file (e.g. `https://confs.yamatu.xyz:7002/config.json`) — **zero client rebuild required**:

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

> **Important Notes / 注意事项**:
> - **HTTPS is required for Domain Racing**: `Xboard-Mihomo`'s `DomainRacingService` unconditionally rewrites `http://` to `https://` when racing panel URLs. Serve your panel over HTTPS (for local IP tests like `https://127.0.0.1:8443/c8x2`, the client automatically accepts self-signed certificates on IP literals).
> - **Disable unused external chat**: Set `"onlineSupport": []` (or omit it) unless you deploy a separate chat microservice, so the client does not poll `/messages/` or `/ws`.
> - **Nginx Compatibility**: Keep the root `location ~* ^/(api/v1|api/v2|...)(/|$) { return 404; }` block in [deploy/nginx-stealth.conf](../deploy/nginx-stealth.conf) **enabled** — `/c8x2/api/v1/*` passes cleanly via `location /` while scanners probing `/api/v1/*` at root still hit 404!

---

### Mode B (For Immutable Already-Shipped Binaries / 兼容已分发且无法改配置的老安装包): UA-Gated Bare-Origin Bridge (`legacy_bridge.client_bridge`)

If already-distributed `Xboard-Mihomo` binaries point directly at bare `https://v5.yamatu.xyz:7001` (without a path prefix), enable `legacy_bridge.client_bridge` gated by the exact `security.user_agents` strings already embedded in the client's `xboard.config.yaml`:

```yaml
routes:
  client_prefix: ""

legacy_bridge:
  client_bridge:
    enabled: true
    allowed_hosts:
      - "v5.yamatu.xyz"
    # Optional source IP/CIDR allowlist:
    allowed_cidrs: []
    # Match Xboard-Mihomo's security.user_agents.{api_encrypted,domain_racing_test}:
    allowed_user_agents:
      - "Mozilla/5.0 (compatible; YOUR_ENCRYPTED_STRING_HERE)"
      - "FlClash/1.0 (Domain Racing Test)"
    # Optional reverse-proxy shared-secret header gate:
    require_header: ""
    require_value: ""
    # Optional automatic shutoff time (RFC3339):
    sunset_at: "2027-06-01T00:00:00Z"
```

Every request that fails **any** gate (`enabled`, `sunset_at`, `allowed_hosts`, `allowed_cidrs`, `allowed_user_agents`, or `require_header`/`require_value`) receives **byte-for-byte identical `stealth.NeutralNotFound` (404)** — identical to any nonexistent path.

> **Nginx Note for Mode B**: If you use Mode B behind [deploy/nginx-stealth.conf](../deploy/nginx-stealth.conf), remove `api/v1` from the Nginx edge blackhole regex so requests reach Yabox's `ClientBridgeGate()`.

---

## 2. Native Stealth Subscription Flow / 原生隐蔽订阅优势

When `Xboard-Mihomo` calls `GET {prefix}/api/v1/user/getSubscribe`, Yabox returns its native stealth subscription URL (`https://v5.yamatu.xyz:7001/feed/<32-hex-token>`):

1. **Zero legacy path exposure**: Neither `/api/v1/client/subscribe` nor `/s/` appears on the wire.
2. **Automatic ClashMeta YAML mode**: Because `/feed/<token>` does not match `SubscriptionDownloader._looksLikeXBoardSubscriptionUrl`, `Xboard-Mihomo` automatically sends **`User-Agent: FlClash`**, causing Yabox to render **native ClashMeta/Mihomo YAML** in a single round-trip with full support for **`vless+xhttp` (`xhttp-opts`)**, **`anytls`**, **`vless+reality+vision`**, **`hysteria2`**, **`tuic`**, **`ss2022`**, **`ech-opts`**, and **`Subscription-Userinfo`**.
3. **Profile label parsing**: Yabox emits `Content-Disposition: attachment; filename="<ascii>"; filename*=UTF-8''<encoded>` so `SubscriptionDownloader` reliably extracts the profile name.
4. **0-node safety**: When a user has zero available nodes, Yabox iteratively prunes dropped `Auto` / `Fallback` group references from `select` groups (falling back to `["DIRECT"]`) so Mihomo's `validateImportedRawConfig` never rejects empty subscriptions.
5. **Alias support**: `{client_prefix}/api/v1/client/subscribe?token=<token>` and `{client_prefix}/s/:token` are also mounted (and deduplicated cleanly if `legacy_bridge.sub_bridge` is simultaneously enabled).

---

## 3. Supported Endpoints & Strict Dart/Flutter Contracts / 支持接口与严格协议适配

All standard endpoints return the Xboard V1 envelope (`{"status":"success","message":"操作成功","data":...,"error":null}`, plus top-level `"total"` on paginated feeds) with strict Dart type safety:

| Category | Endpoints | Key Dart/Flutter Compatibility Guarantees |
|---|---|---|
| **Guest** | `GET /api/v1/guest/comm/config`, `GET /api/v1/guest/plan/fetch` | Domain racing probe (`200`), neutral `app_description`, `0`/`1` flags |
| **Passport** | `POST /api/v1/passport/auth/{login,register,forget,token2Login,getQuickLoginUrl}`, `POST /api/v1/passport/comm/{sendEmailVerify,pv}` | `login` issues long-lived token (`Remember: true`) & `"Bearer <token>"` `auth_data`; `sendEmailVerify` & `forget` return strict JSON `bool` `true`; wrong password returns HTTP `400` |
| **Account** | `GET /api/v1/user/{info,getSubscribe,resetSecurity,checkLogin,getStat,comm/config}`, `POST /api/v1/user/{update,changePassword,getQuickLoginUrl}` | Accepts BOTH `Authorization: Bearer <token>` and raw `<token>`; `expired_at: null` when `<= 0`; `/user/update` accepts `flexBool` (`0`/`1`/`true`/`false`) |
| **Plans & Coupons** | `GET /api/v1/user/plan/fetch`, `POST /api/v1/user/coupon/check` | Legacy cent fields (`month_price`..`reset_price`, `null` when disabled) + `transfer_enable` in GiB; `CouponData.limit_plan_ids` is strictly `[]string` or `null` |
| **Orders & Checkout** | `GET /api/v1/user/order/{fetch,detail,check,status,getPaymentMethod}`, `POST /api/v1/user/order/{save,checkout,cancel}` | `order/save` returns raw `trade_no` string; `order/checkout` accepts string `"method":"1"` or int `1` and returns **raw `{"type": -1\|0\|1, "data": ...}` WITHOUT top-level `"status"`** |
| **Invites & Wallet** | `GET /api/v1/user/invite/{fetch,save,details}`, `POST /api/v1/user/{transfer,ticket/withdraw}` + V2Board aliases (`POST invite/save`, `comm/{fetch,transfer,withdraw}`) | `InviteCode.status` is strict JSON `bool` (`false`=unused, `true`=used); `InviteInfo.stat` is 5-element integer array |
| **Tickets & Content** | `GET /api/v1/user/{notice/fetch,ticket/fetch,server/fetch,knowledge/fetch,knowledge/getCategory,stat/getTrafficLog}`, `POST /api/v1/user/ticket/{save,reply,close}` | `TicketMessage.is_me` is strict JSON `bool`; `Ticket.reply_status` uses legacy polarity (`1`=waiting, `0`=replied) |
| **App & Ecosystem** | `GET /api/v1/user/app/{fetch,info,getConfig,getVersion}`, `POST /api/v1/user/app/generate`, `GET /api/v1/user/telegram/getBotInfo`, `POST /api/v1/user/gift-card/{check,redeem}`, `GET /api/v1/user/getActiveSession`, `POST /api/v1/user/removeActiveSession` | Neutral brand sanitization, full `v1OK` compatibility |

---

## 4. Verification / 验证命令

Run the complete Go vet & test suite (including `mihomo_compat_test.go`):

```bash
cd backend
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -count=1 ./...
```
