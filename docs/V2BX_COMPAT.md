# V2bX Compatibility & Zero-Fingerprint Integration Guide

Yabox is **100% natively compatible with unmodified V2bX** (`xray`, `sing`, and `hysteria2` cores) while preserving Yabox's **0/12 FOFA stealth fingerprint** posture — **no sidecar proxy or V2bX patch is required**.

---

## 1. How Zero-Fingerprint Direct Docking Works

Unmodified V2bX uses `github.com/go-resty/resty/v2`, which joins `ApiHost` and endpoint paths via literal concatenation (`baseURL + path`). When you set `ApiHost` to include Yabox's configurable stealth `routes.node_prefix` (default `/edge`, customizable to any secret slug such as `/nd8`):

```json
"ApiHost": "https://panel.example.com/nd8"
```

V2bX sends all panel requests under your secret prefix:

| Method | Stealth-Prefixed Path (Default Enabled) | V2bX Client Call | Status & Auth Behavior |
|---|---|---|---|
| `GET` | `{node_prefix}/api/v1/server/UniProxy/config` | `GetNodeInfo()` | `200` JSON + `ETag`, `304` on `If-None-Match` |
| `GET` | `{node_prefix}/api/v1/server/UniProxy/user` | `GetUserList()` | `200` `{"users":[...]}` + `ETag`, `304` on match |
| `POST` | `{node_prefix}/api/v1/server/UniProxy/push` | `ReportUserTraffic()` | `200` `{"data":true}`; accepts `{"uid":[u,d]}` including `[0,0]` online users |
| `POST` | `{node_prefix}/api/v1/server/UniProxy/alive` | `ReportNodeOnlineUsers()` | `200` `{"data":true}`; accepts `{"uid":["ip",...]}` and `{"uid":[]}` offline clears |
| `GET` | `{node_prefix}/api/v1/server/UniProxy/alivelist` | `GetUserAlive()` | `200` `{"alive":{"uid":count}}` for users with `device_limit > 0` |
| `POST` | `{node_prefix}/api/v1/server/UniProxy/status` | `ReportNodeStatus()` | `200` `{"code":0,"message":"success","data":true}` (`cpu`, `mem`, `swap`, `disk`) |

Fallback V2 endpoints (`{node_prefix}/api/v2/server/{handshake,config,user,push,alive,alivelist,status,report,machine/nodes,machine/status}`) and `{node_prefix}/ws` are also mounted under `{node_prefix}`.

### Zero FOFA Fingerprint Guarantees

1. **Auth-Before-Validation Neutral 404**: Every `{node_prefix}/*` route runs `EdgeAuth` before parsing bodies or validating parameters. Missing/wrong `token`, unknown `node_id`, or mismatched `node_type` returns a **byte-for-byte identical neutral 404** matching any unknown URL.
2. **Root Paths Stay Blackholed**: Root `/api/v1/*`, `/api/v2/*`, and `/ws` are **not mounted** by default (`legacy_bridge.node_bridge.enabled: false`), returning exact neutral 404 even with a valid `server_token`.
3. **Opt-In Bare-Host Transition**: If you temporarily need bare-host `https://panel.example.com` (without `{node_prefix}`) during migration from Xboard/V2Board, enable `legacy_bridge.node_bridge` with `allowed_hosts`, `allowed_cidrs`, `require_header`, and `sunset_at`.

---

## 2. Authentication Query Parameters

Unmodified V2bX sends credentials via query parameters on every request:

- `token`: Yabox `v2_settings.server_token` (configured in Console -> Settings -> Node / Server Token)
- `node_id`: Numeric `v2_server.id` (or migrated V2Board legacy `code` fallback)
- `node_type`: Lowercase V2bX protocol identifier (`shadowsocks`, `vmess`, `v2ray`, `vless`, `trojan`, `hysteria`, `hysteria2`, `tuic`, `anytls`, `naive`)

Yabox automatically normalizes V2bX aliases (`hysteria2` -> `hysteria`, `v2ray` -> `vmess`).

---

## 3. Protocol & Core Compatibility Matrix

| Protocol (`v2_server.type`) | V2bX `NodeType` | Recommended Core | Verified Features & Notes |
|---|---|---|---|
| `shadowsocks` | `shadowsocks` | `xray` or `sing` | Classic AEAD (`aes-128-gcm`, `aes-256-gcm`, `chacha20-ietf-poly1305`) & SS2022 (`2022-blake3-aes-128-gcm`, `2022-blake3-aes-256-gcm`) with parent-ID `created_at` server-key derivation. **Note**: Per SIP022, multi-user mode is only supported for `2022-blake3-aes-*-gcm` (not `2022-blake3-chacha20-poly1305`) in both Xray-core and sing-box. |
| `vmess` | `vmess` (or `v2ray`) | `xray` or `sing` | `tcp` (default when omitted), `ws`, `grpc`, `httpupgrade`, TLS, ECH (`server_keys`/`private_key`/`config_list`). |
| `vless` | `vless` | `xray` (`sing` for non-XHTTP) | `tcp`, `ws`, `grpc`, `httpupgrade`, **`xhttp`/`splithttp`** (`xray` core), **XTLS Reality** (`tls: 2`, `server_port` defaults to `"443"`, `xver` serialized as string), **Vision (`xtls-rprx-vision`)**, **VLESS native encryption (`encryption` + `decryption`)**, and **ECH**. |
| `trojan` | `trojan` | `xray` or `sing` | `tcp` (default), `ws`, `grpc`, TLS, ECH, fallback configs. |
| `hysteria` (v1) | `hysteria` | `sing` | `up_mbps`, `down_mbps`, `obfs` password string, TLS cert (`CertMode` != `none`). |
| `hysteria` (v2) | `hysteria2` | `sing` or `hysteria2` | `up_mbps`, `down_mbps`, `ignore_client_bandwidth`, `obfs: "salamander"`, `obfs-password`, TLS cert (`CertMode` != `none`). Works on both `sing` and native `hysteria2` cores. |
| `tuic` (v5) | `tuic` | `sing` | `congestion_control` (default `"bbr"`), `zero_rtt_handshake`, ALPN `h3`, TLS cert (`CertMode` != `none`). |
| `anytls` | `anytls` | `sing` | Emits `tls: 1` (TLS) or `tls: 2` (Reality with `server_port` default `"443"`), plus 9-line `padding_scheme`. |
| `naive` | `naive` | `sing` | Emits `tls: 1` by default, empty `network` (TCP+UDP) unless overridden, TLS cert (`CertMode` != `none`). |

### Key Protocol Compatibility Guarantees Built Into Yabox

- **No `null` `networkSettings`**: Empty `network_settings` is omitted rather than serialized as `null` (preventing V2bX's `json.RawMessage` from receiving 4-byte `[]byte("null")`). When populated, both `networkSettings` and `network_settings` are emitted for full `VAllssNode`, `TrojanNode`, and `NaiveNode` compatibility.
- **Panic-Safe `routes`**: `routes[*].match` is always serialized as a JSON array (never `null`), and empty-match `dns` routes are omitted so V2bX's route parser never panics.
- **Zero-Traffic Online Count Parity**: `POST .../push` counts all reported UIDs (including `[0, 0]` entries V2bX sends for active zero-traffic sessions) toward node `online_users`, while only positive byte deltas are billed to `v2_user.{u,d}` and `v2_stat_*`.
- **TLS Certificate Handling in V2bX**: V2bX reads local TLS certificate configuration (`CertConfig`) from its own `config.json` (not from `/config`). For direct-TLS protocols (`hysteria`, `hysteria2`, `tuic`, `anytls` TLS, `naive`), `CertConfig.CertMode` must be `file`, `http`, `dns`, or `self` (not `none`).

---

## 4. Generating Ready-to-Run V2bX `config.json`

### Via CLI (`yabox node-config`)

Single node:
```bash
yabox node-config -c config.yaml --format v2bx --mode native --node-id 1 -o /etc/V2bX/config.json
```

All enabled nodes bound to a host machine (automatically includes only the required `xray`/`sing` cores and uses `server_token` as `ApiKey`):
```bash
yabox node-config -c config.yaml --format v2bx --mode native --machine-id 1 -o /etc/V2bX/config.json
```

### Via Operator Console API

```http
GET {api_prefix}{console_prefix}/nodes/{id}/agent-config?format=v2bx&mode=native
```

### Example Generated `config.json` (Multi-Core Stealth Mode)

```json
{
  "Log": { "Level": "warning" },
  "Cores": [
    {
      "Type": "xray",
      "Log": { "Level": "warning" },
      "XrayConnectionConfig": {
        "handshake": 4,
        "connIdle": 300,
        "uplinkOnly": 2,
        "downlinkOnly": 4
      }
    },
    {
      "Type": "sing",
      "Log": { "Level": "warn", "Timestamp": true },
      "NTP": { "Enable": false, "Server": "time.apple.com", "ServerPort": 0 }
    }
  ],
  "Nodes": [
    {
      "Name": "node-5-vless",
      "Core": "xray",
      "ApiHost": "https://panel.example.com/nd8",
      "ApiKey": "<server_token>",
      "NodeID": 5,
      "NodeType": "vless",
      "Timeout": 30,
      "ListenIP": "0.0.0.0",
      "SendIP": "0.0.0.0",
      "DeviceOnlineMinTraffic": 200,
      "EnableProxyProtocol": false,
      "EnableTFO": false,
      "EnableDNS": false,
      "DNSType": "AsIs",
      "LimitConfig": {
        "EnableRealtime": true,
        "OnlineTimeout": 300,
        "SpeedLimit": 0,
        "DeviceLimit": 0,
        "ConnLimit": 0,
        "EnableIpRecorder": false,
        "IpRecorderConfig": { "Periodic": 30, "EnableIpSync": true }
      },
      "CertConfig": { "CertMode": "none", "RejectUnknownSni": false }
    }
  ]
}
```

---

## 5. End-to-End Verification Summary

Verified against unmodified V2bX compiled with all three cores (`xray v26.10.21`, `sing v1.12.0`, `hysteria2 v2.12.2`) docking live against Yabox with custom stealth prefix `/nd8`:

- **13/13 nodes booted simultaneously** with zero errors across `shadowsocks` (SS2022 AES-128, SS2022 AES-256, AEAD AES-256), `vmess` (WS+TLS), `vless` (TCP+Reality+Vision, XHTTP+Reality+VLESS Encryption), `trojan` (gRPC+TLS), `hysteria` (v1), `hysteria2` (both `sing` and native `hysteria2` cores with Salamander obfs & `ignore_client_bandwidth`), `tuic` (v5 BBR + 0-RTT), `anytls` (TLS + Reality), and `naive` (TLS).
- **ETag / `304 Not Modified`** verified on both `/config` and `/user` poll cycles.
- **Telemetry & Billing** verified live: `/status` populates node `status=1`, `last_check_at`, and `load_status`; `/push` credits rate-multiplied `v2_user.{u,d}` and raw `v2_server.{u,d}` while tracking `[0,0]` online users; `/alive` + `/alivelist` synchronize `online_count` and device counts accurately.
- **0/12 FOFA Stealth** verified byte-for-byte across unauthenticated `/nd8/api/v1/*` and root `/api/v1/*`, `/api/v2/*`, `/ws` probes.
