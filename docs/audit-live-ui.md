# Xboard Live Docker Deployment & Complete UI/UX Audit

> **Audit Target**: Live deployment of `cedar2025/Xboard` (`ghcr.io/cedar2025/xboard:latest`, build version `20261102-d826a3b`, image digest `sha256:493c71b7c991c40eb3e114ccc6cbeda89d42b31e5a6341dd3eb9d7929dd7c13f`)
> **Audit Method**: Full live Docker deployment + authenticated API schema capture + exhaustive static & runtime dissection of BOTH the closed-source Admin SPA (`public/assets/admin/assets/index-CEIYH7i8.js`, 6.53 MB + 3 locale bundles) and the User Portal SPA (`public/theme/Xboard/assets/umi.js`, 1.42 MB).

---

## 1. Running Reference Instance (Kept Alive for Verification)

This reference instance is running locally on non-conflicting loopback ports and MUST remain running for Phase 3/4 parity verification against Yabox.

| Property | Value |
| --- | --- |
| **Docker Compose Project** | `xboard-ref` |
| **Container Name** | `xboard-ref-app` |
| **Compose File** | `C:\Users\98434\.gemini\antigravity\brain\d0817a18-bf1d-4f59-a9c1-10c5bede2070\scratch\xboard-live\compose.ref.yaml` |
| **Image** | `ghcr.io/cedar2025/xboard:latest` (Version `20261102-d826a3b`) |
| **Database / Cache** | SQLite (`.docker/.data/database.sqlite`) + Built-in Redis (`/data/redis.sock`) |
| **Internal Services (5)** | `caddy` (`:7001`), `octane/swoole` (`127.0.0.1:7002`), `horizon` (4 supervisors / 10 workers), `redis-server`, `workerman ws-server` (`127.0.0.1:8076`) |
| **User Portal URL** | `http://127.0.0.1:17001/` |
| **Admin Console URL** | `http://127.0.0.1:17001/5248e11e` |
| **Admin `secure_path`** | `5248e11e` |
| **WebSocket URL** | `ws://127.0.0.1:17001/ws` |
| **Admin Login Email** | `admin@demo.com` |
| **Admin Login Password** | `7fbd31a1970f3aa6d068e78874fdb1dc` |
| **Admin Subscription Token** | `4adb98c3ba24f4ca3733dae2d6c9d782` |
| **Admin Subscribe URL** | `http://127.0.0.1:17001/s/4adb98c3ba24f4ca3733dae2d6c9d782` |

---

## 2. Closed-Source Admin Console Audit (`public/assets/admin/`)

### 2.1 Architecture & Global Chrome

- **Tech Stack**: React + TypeScript + Vite + Shadcn UI (Radix Primitives) + TailwindCSS + React Router (`createHashRouter` via `history: createHashHistory()`) + TanStack Query + TanStack Table v8 + React Hook Form + Zod + Recharts + Monaco Editor (with JSON/HTML/CSS/TS web workers) + `i18next` + Redux (user/auth slice) + Lucide Icons + Iconify (`ion:*`, `lucide:*`).
- **Bootstrap Config**: Reads `window.settings = { base_url, title, version, logo, secure_path }` injected by `resources/views/admin.blade.php`.
- **API Client**: Axios instance with `baseURL = "{base_url}api/v2"`, attaching `Authorization: <auth_data>` (`Bearer ...`) and `Content-Language: <i18nextLng>` headers. Public allowlist: `/passport/auth/login`, `/passport/auth/token2Login`, `/passport/auth/register`, `/guest/comm/config`, `/passport/comm/sendEmailVerify`, `/passport/auth/forget`. On HTTP `401` or `403`, automatically logs out and redirects to `#/sign-in`.
- **Supported Locales (3)**: `en-US`, `zh-CN` (fallback), `ru-RU` loaded via `/assets/admin/locales/*.js` populating `window.XBOARD_TRANSLATIONS`.
- **Global Top Bar & Chrome**:
  - **Collapsible Sidebar** (`256px` expanded / `56px` icon-only collapsed; mobile slide-out overlay; persists group expand/collapse state in `localStorage["sidebar-item-preferences"]`).
  - **Command Palette Search (`⌘K` / `Ctrl+K`)**: Global searchable modal indexing every static sidebar menu item and every dynamic plugin menu item (`parentText + itemTitle`).
  - **Theme Mode Switcher**: Light / Dark toggle (updates `<meta name="theme-color">`).
  - **Language Switcher**: Flag dropdown (`US` English, `CN` 中文, `RU` Русский).
  - **User Profile Dropdown**: Avatar (with 2-letter initials fallback), username, email, Settings shortcut (`⌘S` -> `/config/system`), Logout (`⇧⌘Q` -> clears token & navigates to `/sign-in`).

### 2.2 Complete Admin Route Tree & Sidebar Navigation

#### Sidebar Menu Hierarchy (`Vlt` + Dynamic Plugin Menus)

| Group | Item | Hash Route | Icon / Notes |
| --- | --- | --- | --- |
| *(top-level)* | **Dashboard** (`仪表盘`) | `/` | Direct link |
| **System Management** (`系统管理`) | System Configuration (`系统配置`) | `/config/system` | Has 9 sub-tabs (10 routes) |
| | Plugin Management (`插件管理`) | `/config/plugin` | Plus `/menu-demo`, `/crud-demo` |
| | Theme Configuration (`主题配置`) | `/config/theme` | Card grid + upload + preview |
| | Notice Management (`公告管理`) | `/config/notice` | Drag-to-sort + Markdown |
| | Payment Configuration (`支付配置`) | `/config/payment` | Dynamic gateway forms + sort |
| | Knowledge Management (`知识库管理`) | `/config/knowledge` | 7 languages + Markdown + sort |
| **Node Management** (`节点管理`) | Server/Machine Management (`服务器管理`) | `/server/machine` | Host agent fleet + metrics |
| | Node Management (`节点管理`) | `/server/manage` | 11 proxy protocols + batch ops |
| | Permission Group (`权限组管理`) | `/server/group` | Server/Plan access groups |
| | Route Management (`路由管理`) | `/server/route` | Domain/IP routing rules |
| **Subscription Management** (`订阅管理`) | Plan Management (`套餐管理`) | `/finance/plan` | 8 billing periods + sort |
| | Order Management (`订单管理`) | `/finance/order` | Commission & payment lifecycle |
| | Coupon Management (`优惠券管理`) | `/finance/coupon` | Fixed/Percentage + batch gen |
| | Gift Card Management (`礼品卡管理`) | `/finance/gift-card` | 4-tab module |
| **User Management** (`用户管理`) | User Management (`用户管理`) | `/user/manage` | 16-field filter + traffic reset |
| | Ticket Management (`工单管理`) | `/user/ticket` | Split-pane live chat modal |
| **Plugin Apps** *(Dynamic)* | `<Plugin Name>` (version badge) -> `<Menu Item>` | `/plugins/:pluginCode/*` | Auto-injected from enabled plugins declaring `admin_menus` |

#### Hidden / Deep-Link / System Routes
- `/sign-in` — Admin login page
- `/config/system` (index = Site), `/config/system/safe`, `/config/system/subscribe`, `/config/system/invite`, `/config/system/frontend` *(legacy route, hidden from sidebar)*, `/config/system/server`, `/config/system/email`, `/config/system/telegram`, `/config/system/APP` *(note: sidebar links `/config/system/app`, case-insensitive match in React Router)*, `/config/system/subscribe-template`
- `/config/plugin/menu-demo`, `/config/plugin/crud-demo` — Built-in plugin runtime demo pages
- `/plugins/:pluginCode/*` — Generic plugin host (renders JSON-schema CRUD table, README overview, or plugin config form)
- `/user/traffic-reset-logs` — Dedicated full-page traffic reset audit log (linked from User Management)
- `/404`, `/500`, `/503`, `*` — Error & maintenance screens

---

### 2.3 Exhaustive Admin Page-by-Page Specification

#### Page 1: Sign-In (`/sign-in`)
- **Layout**: Centered card (`max-w-[420px]`) with top-right Language Switcher (`EN`/`CN`/`RU`), site `title` & `description` from `window.settings`.
- **Form Fields**: `email` (required, valid email), `password` (required, min 7 chars), `Remember me` checkbox, `Sign In` submit button -> `POST /api/v2/passport/auth/login`.
- **Forgot Password Modal**: Displays CLI command `php artisan reset:password admin-email` with one-click Copy button.

#### Page 2: Dashboard (`/`)
Consists of 4 stacked vertical sections:

1. **8 KPI Stat Cards** (`GET /{path}/stat/getStats`, auto-refreshes every 5 min):
   - **Today's Income** (`todayIncome`, trend `%` vs Yesterday `dayIncomeGrowth`)
   - **Monthly Income** (`currentMonthIncome`, trend `%` vs Last Month `monthIncomeGrowth`)
   - **Pending Tickets** (`ticketPendingTotal`, highlighted border when `> 0`, clickable -> `/user/ticket`)
   - **Pending Commission** (`commissionPendingTotal`, highlighted border when `> 0`, clickable -> `/finance/order?commission_status=0&status=3&commission_balance=gt:0`)
   - **Monthly New Users** (`currentMonthNewUsers`, trend `%` vs Last Month `userGrowth`)
   - **Total Users** (`totalUsers`, subtitle `Active Users: {activeUsers}`)
   - **Monthly Upload** (`monthTraffic.upload`, subtitle `Today: {todayTraffic.upload}`)
   - **Monthly Download** (`monthTraffic.download`, subtitle `Today: {todayTraffic.download}`)
2. **Revenue Overview Card** (`GET /{path}/stat/getOrder?start_date=&end_date=`, auto-refreshes every 30s):
   - **Controls**: Time Range dropdown (`Last 7 Days`, `Last 30 Days` [default], `Last 90 Days`, `Last 180 Days`, `Last Year`, `Custom Range` with 2-month calendar range picker) + Metric Mode toggle tabs (`Amount` -> Recharts dual AreaChart [`paid_total`, `commission_total`] vs `Count` -> Recharts grouped BarChart [`paid_count`, `commission_count`]).
   - **Summary Strip**: Total Income (`paid_total`), Total Transactions (`paid_count`), Avg Order Amount (`avg_paid_amount`), Total Commission (`commission_total`), Commission Transactions (`commission_count`), Commission Rate (`commission_rate%`).
3. **Traffic Ranking Split Cards** (`GET /{path}/stat/getTrafficRank?type=node|user&start_time=&end_time=`, auto-refreshes every 30s):
   - **Left Card**: Node Traffic Rank (`节点流量排行`) — independent range selector (`Today`, `Last 7 Days`, `Last 30 Days`, `Custom Range`), scrollable `400px` ranked bar list with `%` growth arrow (`+`/`-`) and hover tooltip showing Current Traffic, Previous Traffic, Change Rate.
   - **Right Card**: User Traffic Rank (`用户流量排行`) — identical layout & independent range selector.
4. **Queue Status & Horizon Monitoring** (`GET /{path}/system/getQueueStats`, `GET /{path}/system/getHorizonFailedJobs`):
   - **Left Card (Queue Status)**: Manual refresh button, Running Status badge (`Normal` / `Abnormal`) + current wait time (`seconds`), Recent Jobs progress metric (with statistics period tooltip), Jobs Per Minute progress metric (with max throughput tooltip).
   - **Right Card (Job Details)**: Failed Jobs (7 days) clickable counter + eye icon (opens **Failed Jobs Modal**), Longest Running Queue (`seconds` + queue name), Active Processes (`active / total` progress bar).
   - **Failed Jobs Modal**: Paginated table (`ID`, `Time`, `Queue`, `Job Name` truncated w/ tooltip, `Exception` first line w/ tooltip, `Action` eye button -> opens **Individual Job Detail Modal** showing ID, Time, Queue, Connection, Job Name, scrollable red Exception stack trace, and pretty-printed JSON Payload).

#### Page 3: System Configuration (`/config/system/*`)
- **Layout**: Left sticky vertical navigation (`9` sections on desktop; Select dropdown on mobile) + right form pane. All forms use **debounced auto-save** (`1000ms`, `1500ms` for Monaco editors) calling `POST /{path}/config/save` with `Saved automatically` toast!

| Sub-Route | Group Key | Every Setting Control (Exact Key, UI Control, Default, Behavior) |
| --- | --- | --- |
| `/config/system` | `site` | 1. `app_name` (Text, `"XBoard"`)<br>2. `app_description` (Text, `"XBoard is best!"`)<br>3. `app_url` (URL Text, no trailing `/`)<br>4. `force_https` (Switch `0/1`)<br>5. `logo` (URL Text)<br>6. `subscribe_url` (Text, comma-separated multi-domain URLs)<br>7. `tos_url` (URL Text)<br>8. `stop_register` (Switch `0/1`)<br>9. `ticket_must_wait_reply` (Switch `false`)<br>10. `try_out_plan_id` (Select from Plans, `0` = Disabled)<br>11. `try_out_hour` (Number, hours, `1`, shown when trial enabled)<br>12. `currency` (Text, `"CNY"`)<br>13. `currency_symbol` (Text, `"¥"`) |
| `/config/system/safe` | `safe` | 1. `email_verify` (Switch)<br>2. `email_gmail_limit_enable` (Switch — block Gmail `+`/dot aliases)<br>3. `safe_mode_enable` (Switch — HTTP 403 on mismatched Host)<br>4. `secure_path` (Text — Admin entry URL path; requires restart)<br>5. `email_whitelist_enable` (Switch) + 6. `email_whitelist_suffix` (Multiline Textarea, one suffix/line; default 9 domains)<br>7. `captcha_enable` (Switch) + 8. `captcha_type` (Select: `recaptcha` [v2], `recaptcha-v3`, `turnstile`) + conditional keys: `recaptcha_key`, `recaptcha_site_key` / `recaptcha_v3_secret_key`, `recaptcha_v3_site_key`, `recaptcha_v3_score_threshold` (`0.5`) / `turnstile_secret_key`, `turnstile_site_key`<br>9. `register_limit_by_ip_enable` (Switch) + `register_limit_count` (`3`) + `register_limit_expire` (`60` min)<br>10. `password_limit_enable` (Switch, `true`) + `password_limit_count` (`5`) + `password_limit_expire` (`60` min) |
| `/config/system/subscribe` | `subscribe` | 1. `plan_change_enable` (Switch, `true`)<br>2. `reset_traffic_method` (Select: `0` 1st of Month, `1` Monthly Purchase Day, `2` No Reset, `3` Jan 1st, `4` Yearly Purchase Day)<br>3. `surplus_enable` (Switch, `true` — prorated deduction on plan change)<br>4. `new_order_event_id` (Select: `0` No Action, `1` Reset Traffic)<br>5. `renew_order_event_id` (Select: `0` / `1`)<br>6. `change_order_event_id` (Select: `0` / `1`)<br>7. `subscribe_path` (Text, default `"s"`, displays preview `{path}/xxxxxxxxxx` + restart notice)<br>8. `show_info_to_server_enable` (Switch — inject expiry/traffic pseudo-nodes)<br>9. `show_protocol_to_server_enable` (Switch — prefix node names e.g. `[Hy2]`)<br>10. `default_remind_expire` (Switch, `true`)<br>11. `default_remind_traffic` (Switch, `true`) |
| `/config/system/invite` | `invite` | 1. `invite_force` (Switch)<br>2. `invite_commission` (Number `%`, `10`)<br>3. `invite_gen_limit` (Number, `5`)<br>4. `invite_never_expire` (Switch)<br>5. `commission_first_time_enable` (Switch, `true`)<br>6. `commission_auto_check_enable` (Switch, `true` — auto-confirm after 3 days)<br>7. `commission_withdraw_limit` (Number, `100`)<br>8. `commission_withdraw_method` (Comma-separated Text, `支付宝,USDT,Paypal`)<br>9. `withdraw_close_enable` (Switch — disables withdraw, routes directly to balance)<br>10. `commission_distribution_enable` (Switch) + `commission_distribution_l1`, `l2`, `l3` (3 Ratio Numbers, total <= 100%) |
| `/config/system/server` | `server` | 1. `server_token` (Text + Random Token Generator button)<br>2. `server_pull_interval` (Number, `60`s)<br>3. `server_push_interval` (Number, `60`s)<br>4. `device_limit_mode` (Select: `0` Strict Mode, `1` Relaxed Mode [same IP across nodes = 1 device])<br>5. `server_ws_enable` (Switch, `true` — notes Xboard Node support)<br>6. `server_ws_url` (Text, blank = site URL) |
| `/config/system/email` | `email` | **Sub-Tab 1 — Basic Settings**: `email_host`, `email_port`, `email_username`, `email_password`, `email_encryption` (Select: None / `ssl` / `tls`), `email_from_address`, `email_from_name`, `email_template` (Select from `GET /config/getEmailTemplate`: `default`, `classic`), `remind_mail_enable` (Switch), **Send Test Email** button (`POST /config/testSendMail`).<br>**Sub-Tab 2 — Email Templates** (`GET /mail/template/list`, `GET /mail/template/get?name=`, `POST /mail/template/save`, `reset`, `test`): 5 template tabs (`verify`, `notify`, `remindExpire`, `remindTraffic`, `mailLogin`), `Customized` badge, Subject input with `{{name}}` placeholders, clickable Required (`*`) & Optional placeholder chips (insert into content), **Monaco HTML Editor** + **Live Preview** pane, Unsaved Changes indicator + tab-switch Discard Confirm dialog, `Save`, `Send Test` (recipient email dialog), `Reset to Default` confirm. |
| `/config/system/telegram` | `telegram` | 1. `telegram_bot_token` (Text)<br>2. `telegram_webhook_url` (Text, shown when token is set) + **One-Click Setup** button (`POST /config/setTelegramWebhook` -> renders debug toast with `webhook_url` & `webhook_base_url`) + link to Telegram Webhook docs<br>3. `telegram_bot_enable` (Switch — displays Telegram binding guide on User Portal)<br>4. `telegram_discuss_link` (URL Text, `https://t.me/...`) |
| `/config/system/app` | `app` | `windows_version`, `windows_download_url`, `macos_version`, `macos_download_url`, `android_version`, `android_download_url` (6 Text inputs) |
| `/config/system/subscribe-template` | `subscribe_template` | **6 Client Template Tabs** rendered in `500px` **Monaco Editor** (`1500ms` debounced auto-save):<br>1. `Sing-box` (`json`) — `subscribe_template_singbox`<br>2. `Clash` (`yaml`) — `subscribe_template_clash`<br>3. `Clash Meta` (`yaml`) — `subscribe_template_clashmeta`<br>4. `Stash` (`yaml`) — `subscribe_template_stash`<br>5. `Surge` (`ini`) — `subscribe_template_surge`<br>6. `Surfboard` (`ini`) — `subscribe_template_surfboard` |

#### Page 4: Plugin Management (`/config/plugin`) & Plugin Runtime (`/plugins/:pluginCode/*`)
- **Toolbar**: Search input (name/description), Install Status select (`all`, `installed`, `available`), `CRUD Demo` button, `Menu Demo` button, `Upload Plugin` button (opens Drag-and-Drop `.zip` upload modal -> `POST /{path}/plugin/upload`).
- **Type Tabs**: `All Plugins` + dynamic types from `GET /{path}/plugin/types` (`feature` 🔧, `payment` 💳).
- **Plugin Card List**: Displays Name, Version, Author, Type badge, Status badge (`Enabled` / `Disabled` / `Not Installed`), `Protected` badge (`is_protected`), Description.
- **Card Actions**: `Install`, `Upgrade` (when `need_upgrade`, with confirm dialog), `Configure` (opens dynamic schema form modal from `GET /{path}/plugin/config?code=` supporting `boolean`/`string`/`text`/`number`/`select`), `Enable`/`Disable` toggle, `View Documentation` (renders `readme` Markdown in modal), `Uninstall` (confirm dialog), `Delete` (when `can_be_deleted`, confirm dialog).
- **Default Installed Plugins (7)**: `alipay_f2f`, `btcpay`, `coin_payments`, `coinbase`, `epay`, `mgate` (all `payment` type, protected), and `telegram` (`feature` type, 9 config fields for ticket/payment notify & `/start` command texts).
- **Generic Plugin CRUD Runtime (`/plugins/:pluginCode/*`)**: Supports plugins declaring `admin_menus` + `admin_crud` JSON schemas (`columns` with types `string`/`number`/`boolean`/`tag`/`datetime`, searchable/sortable, `form` schema, `actions`: create/edit/delete -> calls `crudList`/`crudSave`/`crudDelete`).

#### Page 5: Theme Configuration (`/config/theme`)
- **Toolbar**: `Upload Theme` button (Drag-and-Drop `.zip` upload modal -> `POST /{path}/theme/upload`).
- **Theme Card Grid** (`GET /{path}/theme/getThemes`): Card displays Theme Name, Description, Version, active highlight border, Delete icon button (confirm dialog; blocked if active or `can_delete: false`), Preview Image Carousel icon button (multi-image lightbox w/ thumbnails if `images` array present), `Theme Settings` button (dynamic form modal from `theme.configs` supporting `select`, `input`, `textarea` -> `POST /{path}/theme/saveThemeConfig`), `Activate Theme` / `Current Theme` button (`POST /{path}/config/save` with `{ frontend_theme }`).

#### Page 6: Notice Management (`/config/notice`)
- **Toolbar**: `Add Notice` button, Search title input, `Edit Order` / `Save Order` drag-and-drop sort toggle (`POST /{path}/notice/sort`), Reset.
- **Table Columns**: Drag Handle (in sort mode), `ID`, `Display Status` (inline switch -> `POST /{path}/notice/show`), `Title`, `Actions` (`Edit`, `Delete` confirm).
- **Add/Edit Modal** (`POST /{path}/notice/save`): `title` (Text), `content` (Markdown editor), `img_url` (Background Image URL), `show` (Switch), `tags` (Tag chip input; note: User Portal triggers auto-popup modal for notices containing tag `"弹窗"`!).

#### Page 7: Payment Configuration (`/config/payment`)
- **Toolbar**: `Add Payment Method` button, Search input, Drag-and-Drop Sort toggle (`POST /{path}/payment/sort`).
- **Table Columns**: Drag Handle, `ID`, `Enable` (inline switch -> `POST /{path}/payment/show`), `Display Name`, `Payment Gateway`, `Notify URL` (with tooltip & click-to-copy), `Actions` (`Edit`, `Delete` confirm).
- **Add/Edit Modal** (`POST /{path}/payment/save`):
  - Base fields: `name` (2–30 chars), `icon` (URL), `notify_domain` (valid URL), `handling_fee_percent` (0–100), `handling_fee_fixed` (cents/yuan), `payment` (Select from `GET /{path}/payment/getPaymentMethods`: `AlipayF2F`, `BTCPay`, `CoinPayments`, `Coinbase`, `EPay`, `MGate`).
  - Dynamic **Payment Configuration** section: Selecting a gateway calls `POST /{path}/payment/getPaymentForm` and dynamically renders gateway-specific fields (e.g. `AlipayF2F` -> `app_id`, `private_key`, `public_key`, `product_name`; `EPay` -> `url`, `pid`, `key`, `type`).

#### Page 8: Knowledge Base Management (`/config/knowledge`)
- **Toolbar**: `Add Knowledge` button, Search input, Drag-and-Drop Sort toggle (`POST /{path}/knowledge/sort`).
- **Table Columns**: Drag Handle, `ID`, `Status` (inline `show` switch -> `POST /{path}/knowledge/show`), `Title`, `Category`, `Actions` (`Edit`, `Delete` confirm).
- **Add/Edit Modal** (`POST /{path}/knowledge/save`): `title`, `category` (free-text auto-grouped), `language` (Select: `en-US`, `ja-JP`, `ko-KR`, `vi-VN`, `zh-CN`, `zh-TW`, `ru-RU`), `content` (Markdown editor), `show` (Switch).

#### Page 9: Server / Machine Management (`/server/machine`)
Manages physical/VPS hosts running `xboard-node` in multi-node machine mode.
- **4 Overview KPI Cards**: `Total Servers` (total hosted nodes hint), `Online Servers` (heartbeat within 5 min), `Offline / Lost`, `High Load` (CPU/MEM/Disk near threshold).
- **Toolbar**: `Add Server` button, Search (name/notes/SID), Faceted Filters (`Status`: Online/Offline/Disabled; `Nodes`: Hosting nodes / Idle servers / High load).
- **Table Columns**: `Server Name` (Name + status dot + `SID:<id>` badge + High Load badge + notes + last seen + node count), `Status` badge, `Load` (inline CPU% & MEM% color-coded progress bars + DISK `used / total`), `Nodes` (count + `Server Detail` quick button), `Last Seen` (+ load report timestamp), `Actions` (`Server Detail`, `Edit`, `Delete` confirm [unbinds nodes without deleting them]).
- **Create/Edit Server Modal** (`POST /{path}/server/machine/save`): `name` (required), `notes` (optional), `is_active` (Switch).
- **Server Detail Drawer / Sheet**:
  1. **Real-Time Load Card**: CPU%, Memory `used / total`, Disk `used / total`, live Network Speed (`↓in ↑out`).
  2. **Load & Network Trend Chart** (`GET /{path}/server/machine/history`): Interactive Recharts dual-Y-axis AreaChart (`CPU`, `MEM`, `DISK` on left `%` axis; `↓ IN`, `↑ OUT` speed on right axis), clickable legend toggles to hide/show individual series, time-range switcher buttons.
  3. **Server Token Card** (`GET /server/machine/getToken`, `POST /server/machine/resetToken`): Hidden by default; `View Token` reveals token with a **3-minute (`3:00`) auto-hide countdown timer** (pulsing red in last 30s), Copy button, `Reset Token` confirm dialog.
  4. **Install `xboard-node` Card** (`GET /server/machine/installCommand`): Displays ready-to-run Linux systemd install command + Copy button.
  5. **Associated Nodes Card** (`GET /server/machine/nodes`): Lists bound nodes (`ID`, `Name`, `Type`, `Host`, `Port`, `Visible`, inline `Enabled` switch, `Unbind` button), plus `Bind Existing` multi-select searchable modal, `Add Node To This Server`, and `Open Node Management` deep-link.

#### Page 10: Node Management (`/server/manage`)
- **Deep-Link Context Banner**: When filtered to a specific Machine (`?machine_id=`), displays banner with `Add node to this server` and `Clear server filter`.
- **Toolbar**: `Add Node` button, Search nodes input, Faceted Filters (`Type` [color-coded protocols], `Server` [Standalone + all Machines], `Permission Groups`), `Edit Sort` / `Save Sort` drag-and-drop mode (`POST /{path}/server/manage/sort`), **Batch Actions Dropdown** (6 bulk actions on selected rows):
  - `Show Nodes` / `Hide Nodes` (`POST /server/manage/batchUpdate { ids, show }`)
  - `Enable Nodes` / `Disable Nodes` (`POST /server/manage/batchUpdate { ids, enabled }`)
  - `Reset Traffic` (`POST /server/manage/batchResetTraffic { ids }`, confirm)
  - `Delete Nodes` (`POST /server/manage/batchDelete { ids }`, confirm)
- **Table Columns**: Checkbox, Drag Handle (sort mode), `Node ID` (Original ID + Custom ID), `Show` (inline switch), `Node` (Status indicator dot [`0`=Not Running, `1`=Unused/Abnormal, `2`=Normal] + Protocol Color Badge + Name + Child Node badge + Tags), `Address` (`host:port` + click-to-copy + `Internal Port` if `server_port != port`), `Deployment` (inline popover to switch Standalone vs bind to Machine + toggle server-side `enabled`), `Online Users`, `Rate` (`Nx`), `Traffic Usage` (used / limit / `%`), `Permission Groups`, `Load Status` (hover details: CPU, Memory, Swap, Disk, Uptime, Real-time/Total Conns, Live Speed, Last Updated), `Actions` (`Edit`, `Copy`, `Reset Traffic` confirm, `Delete` confirm).
- **Node Create / Edit Form (`POST /server/manage/save`)**:
  - **Common Base Fields**:
    - `type`: Select among **11 Protocols** (with badge colors): `shadowsocks` (`#489851`), `vmess` (`#CB3180`), `trojan` (`#EBB749`), `hysteria` (`#5684e6`), `vless` (`#1a1a1a`), `tuic` (`#00C853`), `socks` (`#2196F3`), `naive` (`#9C27B0`), `http` (`#FF5722`), `mieru` (`#4CAF50`), `anytls` (`#7E57C2`).
    - `name` (required), `code` (Custom Node ID, optional), `tags` (chip input), `group_ids` (multi-select + inline Add Group), `machine_id` (Standalone or Machine) + `enabled` toggle, `host` (domain/IP, required), `port` (connection port + "Sync to server port" button), `server_port` (listening port), `parent_id` (Parent Node — disables base rate because child inherits parent rate), `route_ids` (multi-select), `rate` (Base Rate `>= 0`), `traffic_limit` (GB, `0` = unlimited), `banned` (Disable Node switch).
    - **Dynamic Rate Configuration**: `dynamic_rate` toggle + repeatable Time Period Rules array (`start_time`, `end_time`, `multiplier`).
  - **Protocol-Specific `protocol_settings` Forms (ALL 11 Protocols)**:
    1. **Shadowsocks**:
       - `cipher`: Searchable combobox supporting **7 presets** (`aes-128-gcm`, `aes-192-gcm`, `aes-256-gcm`, `chacha20-ietf-poly1305`, `2022-blake3-aes-128-gcm`, `2022-blake3-aes-256-gcm`, `2022-blake3-chacha20-poly1305`) + arbitrary custom cipher input.
       - `plugin`: `none`, `obfs` (Simple Obfs), `v2ray-plugin`, `gost-plugin`, `shadow-tls`, `restls`, `kcptun` (each shows inline syntax hint).
       - `plugin_opts`: `key=value;key2=value2` string.
       - `client_fingerprint`: `chrome`, `firefox`, `safari`, `ios`.
    2. **VMess**:
       - `tls`: `0` (None) / `1` (TLS) -> when `1`: `tls_settings.server_name`, `tls_settings.allow_insecure`, **uTLS** (`enabled`, `fingerprint`: `chrome`/`firefox`/`safari`/`ios`/`edge`/`random`), **ECH** (`enabled`, auto-generate via `GET /server/manage/generateEchKey`, `config` PEM, `key` PEM, `query_server_name`).
       - `network`: `tcp`, `ws`, `grpc`, `h2`, `httpupgrade`, `xhttp` + **Network Settings JSON Editor Modal** with one-click preset templates (`TCP`, `TCP + HTTP`, `WebSocket`, `gRPC`, `HTTP/2`, `HttpUpgrade`, `XHTTP` [including `xmux` & `downloadSettings`]).
    3. **VLESS**:
       - `tls`: `0` (None) / `1` (TLS -> SNI, Allow Insecure, uTLS, ECH) / `2` (Reality -> `reality_settings.server_name` [dest], `server_port` [443], `allow_insecure`, `private_key` + `public_key` with **client-side X25519 Key Pair Generator button**, `short_id` with **hex Short ID Generator button**, `fingerprint`).
       - `network`: `tcp`, `ws`, `grpc`, `h2`, `kcp` (mKCP), `httpupgrade`, `xhttp` + Network Settings JSON Editor Modal.
       - `flow`: `none`, `xtls-rprx-direct`, `xtls-rprx-splice`, `xtls-rprx-vision`.
       - `encryption`: `enabled` switch + `decryption` (server) + `encryption` (client) (`./xray vlessenc`).
    4. **Trojan**:
       - `tls`: `1` (TLS -> SNI, Allow Insecure, uTLS, ECH) / `2` (Reality -> same full Reality form with X25519 keygen & Short ID gen).
       - `network`: `tcp`, `ws`, `grpc`, `h2`, `httpupgrade`, `xhttp` + Network Settings JSON Editor Modal.
    5. **Hysteria**:
       - `version`: `V1` / `V2` (default `2`).
       - `alpn` (V1 only): `hysteria`, `http/1.1`, `h2`, `h3`.
       - `obfs`: `open` switch -> when on: `type` (`salamander` on V2) + `password` (with 16-char random generator button).
       - `tls`: `server_name`, `allow_insecure`, **ECH**.
       - `bandwidth`: `up` (Mbps, blank = BBR on V2), `down` (Mbps).
       - Optional `hop_interval`, `port_range`.
    6. **TUIC**:
       - `version`: `V5` (default) / `V4`.
       - `congestion_control`: `bbr`, `cubic`, `new_reno`.
       - `tls`: `server_name`, `allow_insecure`, **ECH**.
       - `alpn`: Multi-select (`h3` HTTP/3, `h2` HTTP/2, `http/1.1` HTTP/1.1).
       - `udp_relay_mode`: `native`, `quic`.
    7. **AnyTLS**:
       - `tls`: `server_name`, `allow_insecure`, **ECH**.
       - `padding_scheme`: Multiline rule list + **Use Default Scheme** button inserting the 9 standard AnyTLS rules (`stop=8`, `0=30-30`, `1=100-400`, `2=400-500,c,500-1000,c,500-1000,c,500-1000,c,500-1000`, `3=9-9,500-1000`, `4=500-1000` .. `7=500-1000`).
    8. **SOCKS**: No protocol-specific fields (uses base host/port/auth + Advanced Custom Routing).
    9. **HTTP**: `tls` (`0` Disabled / `1` Enabled) -> `tls_settings.server_name`, `allow_insecure`, **ECH**.
    10. **Naive**: `tls` (`0` Disabled / `1` Enabled) -> `tls_settings.server_name`, `allow_insecure`, **ECH**.
    11. **Mieru**: `transport` (`TCP` / `UDP`), `traffic_pattern` (Base64 string + random protobuf traffic pattern generator button).
  - **Advanced Protocol Configuration Modal** (triggered from Node Form with active indicator badges `TLS`, `MUX`, `RT`):
    - **Tab 1: TLS Cert (`cert_config`)**: `cert_mode` (`none`, `self` [10-yr auto-generated], `http` [domain, email, `http_port` default 80], `dns` [domain, email, `dns_provider` e.g. `cloudflare`/`alidns`/`dnspod` w/ lego docs link, `dns_env` multiline `KEY=VALUE`], `content`/`file` [`cert_content` PEM, `key_content` PEM]).
    - **Tab 2: Multiplex (`multiplex`)** (for VMess/VLESS/Trojan): `enabled`, `protocol` (`smux`/`yamux`/`h2mux`), `max_connections` (default `4`), `padding` switch, **TCP Brutal** (`enabled`, `up_mbps` default `100`, `down_mbps` default `100`).
    - **Tab 3: Custom Outbounds (`custom_outbounds`)**: Validated JSON Array editor.
    - **Tab 4: Custom Routes (`custom_routes`)**: Validated JSON Array editor.

#### Page 11: Permission Groups (`/server/group`)
- **Toolbar**: `Add Group` button, Search groups input, Reset.
- **Table Columns**: `Group ID`, `Group Name`, `Users Count`, `Nodes Count`, `Actions` (`Edit`, `Delete` confirm).
- **Modal** (`POST /{path}/server/group/save`): `name` (2–50 chars, letters/numbers/Chinese/`_`/`-`).

#### Page 12: Route Management (`/server/route`)
- **Toolbar**: `Add Route` button, Search routes input, Reset.
- **Table Columns**: `Group ID`, `Remarks`, `Match N rules`, `Action` & `Action Value` badge, `Actions` (`Edit`, `Delete` confirm).
- **Modal** (`POST /{path}/server/route/save`): `remarks`, `match` (multiline domain/IP rules, e.g., `example.com\n*.example.com`), `action` (`block`, `direct`, `dns` -> shows `DNS Server` input, `proxy` -> shows `Outbound Tag` input).

#### Page 13: Plan Management (`/finance/plan`)
- **Toolbar**: `Add Plan` button, Search plans input, Drag-and-Drop Sort Mode (`POST /{path}/plan/sort`).
- **Table Columns**: Drag Handle, `ID`, `Show` switch, `Sell` switch, `Renew` switch (w/ tooltip), `Name`, `Statistics` (active user count), `Permission Group`, `Prices` (formatted badges for configured periods), `Actions` (`Edit`, `Delete` confirm).
- **Add/Edit Modal** (`POST /{path}/plan/save`):
  - `name`, `group_id` (+ inline Quick Add Group), `transfer_enable` (GB), `speed_limit` (Mbps), `device_limit` (devices), `capacity_limit` (users), `tags` (chip input), `reset_traffic_method` (6 options: `null` Follow System, `0` Monthly 1st, `1` Monthly Purchase Day, `2` No Reset, `3` Yearly Jan 1st, `4` Yearly Purchase Day).
  - **Price Matrix Card**: Quick `Base monthly price` input auto-calculates all 6 recurring periods with discount multipliers + Clear button; 6 recurring inputs (`monthly`, `quarterly`, `half_yearly`, `yearly`, `two_yearly`, `three_yearly`) + 2 special inputs (`onetime`, `reset_traffic`).
  - **Plan Description**: Markdown editor + `Use Template` button + `Show/Hide Preview` split pane.
  - **Edit-only**: `Force Update to Users` checkbox.

#### Page 14: Order Management (`/finance/order`)
- **Toolbar**: `Add Order` / `Assign Order` button, Search orders input, Faceted Filters (Order Status, Commission Status, Order Type, plus URL query support for `?user_id=`, `?status=`, `?commission_status=`, `?commission_balance=`).
- **Table Columns**: `Order No.` (`trade_no`, clickable -> Detail Modal), `Type` (`1` New, `2` Renewal, `3` Upgrade, `4` Reset Traffic), `Subscription Plan`, `Period` (8 labels), `Payment Amount`, `Order Status` (`0` Pending, `1` Processing, `2` Cancelled, `3` Completed, `4` Discounted), `Commission Amount`, `Commission Status` (`0` Pending [inline dropdown to approve Valid / mark Invalid when order Completed], `1` Processing, `2` Valid, `3` Invalid), `Created At`, `Actions` (`Mark as Paid` -> `POST /order/paid`, `Cancel Order` -> `POST /order/cancel`).
- **Order Detail Modal** (`POST /order/detail`): 4 structured sections — Basic Info (`email`, `phone`, `plan`, `period`, `callback_no`), Amount Info (`total_amount`, `balance_amount`, `discount_amount`, `refund_amount`, `surplus_amount`), Time Info (`created_at`, `updated_at`), Commission Info (`commission_status`, `commission_balance`, `actual_commission_balance`, `invite_user`, `invite_user_id`).
- **Assign Order Modal** (`POST /order/assign`): `email`, `plan_id`, `period`, `total_amount`.

#### Page 15: Coupon Management (`/finance/coupon`)
- **Toolbar**: `Add Coupon` button, Search input, Type Filter (`1` Fixed Amount, `2` Percentage), Reset.
- **Table Columns**: `ID`, `Enable` switch (`POST /coupon/update`), `Coupon Name`, `Type`, `Code`, `Remaining Uses`, `Uses Per User`, `Validity Period` (Not Started / Remaining N days / Expired N days), `Actions` (`Edit`, `Delete` confirm).
- **Add/Edit Modal** (`POST /coupon/generate`): `name`, `type` (`1` ¥ / `2` %) + `value` (converts Yuan <-> Cents when Fixed Amount), Validity DateTime Range Picker (6 Quick Presets: `1w`, `2w`, `1m`, `3m`, `6m`, `1y` + 2-month calendar + start/end time selectors), `limit_use`, `limit_use_with_user`, `limit_period` multi-select (8 periods), `limit_plan_ids` multi-select, custom `code`, batch `generate_count`.

#### Page 16: Gift Card Management (`/finance/gift-card`)
**4-Tab Module**:
1. **Templates Tab** (`POST /gift-card/templates`, `create-template`, `update-template`, `delete-template`):
   - Table Columns: `ID`, `Name`, `Type` (`1` General, `2` Plan, `3` Mystery, `4` Task), `Status`, `Sort`, `Rewards` summary, `Created At`, `Actions` (`Edit`, `Delete` confirm).
   - Template Form (6 sections): Basic (`name`, `sort`, `type`, `description`, `status`), Display (`theme_color`, `icon`, `background_image`), Conditions (`new_user_max_days`, `new_user_only`, `paid_user_only`, `require_invite`, `allowed_plans`, `disallowed_plans`), Limits (`max_use_per_user`, `cooldown_hours`, `invite_reward_rate`), Rewards (`balance`, `transfer_enable` GB, `expire_days`, `device_limit`, `reset_package` switch, `plan_id`, `plan_validity_days`, weighted `random_rewards` pool for Mystery cards), Special Config (`start_time`, `end_time`, `festival_bonus` multiplier).
2. **Redemption Codes Tab** (`POST /gift-card/codes`, `generate-codes`, `toggle-code`):
   - Table Columns: `ID`, `Code`, `Template Name`, `Status` (`0` Unused, `1` Used, `2` Disabled, `3` Expired), `Expires At`, `Used Count`, `Available Count`, `Created At`, `Actions` (`Enable`/`Disable`, `Export`).
   - Generate Codes Modal: `template_id`, `count`, `prefix`, `expires_hours`, `max_usage`, `download_csv` checkbox.
3. **Usage Records Tab** (`POST /gift-card/usages`):
   - Table Columns: `ID`, `Code`, `Template Name`, `User Email`, `Rewards Given`, `Invitation Rewards`, `Multiplier Applied`, `IP Address`, `Usage Time`, `Actions` (`View Details`).
4. **Statistics Tab** (`POST /gift-card/statistics`):
   - 6 Total Stat Cards (`Total Templates`, `Active Templates`, `Total Codes`, `Used Codes`, `Usage Records`), Date Range Picker, Daily Usage Trend Chart, Type Distribution Chart.

#### Page 17: User Management (`/user/manage`) & Traffic Reset Logs (`/user/traffic-reset-logs`)
- **Toolbar**: Email quick search (supports `?email=` deep link), **Advanced Filter Sheet** (add/remove multiple conditions across **16 fields**: `email`, `phone`, `id`, `plan_id`, `transfer_enable`, `total_used`, `online_count`, `expired_at`, `uuid`, `token`, `banned`, `remark`, `inviter_email`, `invite_user_id`, `is_admin`, `is_staff` × **4 operators**: `contains`, `eq`, `gt`, `lt`), Column Visibility selector, **Actions Dropdown**:
  - `Create User` (`POST /user/generate` — single or batch: `email_prefix`, `email_domain`, `password`, `expired_at` / Permanent, `plan_id`, `generate_count`, `download_csv`).
  - `Send Email` (`POST /user/sendMail` — sends `subject` + `content` to currently filtered or all users).
  - `Export CSV` (`POST /user/dumpCSV`).
  - `Traffic Reset Stats` modal (`GET /traffic-reset/stats` — Last Week/Month/Quarter/Year; Total/Auto/Manual/Cron reset counts & percentage breakdown).
  - `Batch Ban` (`POST /user/ban` — confirm dialog for filtered/all users).
- **Table Columns** (15 columns, server-side pagination/sorting/filtering): Checkbox, `ID`, `Email`, `Online Devices` (online status dot + device limit tooltip + last online / offline duration), `Status` (Normal/Banned), `Subscription`, `Group`, `Used Traffic`, `Total Traffic`, `Expire Time` (Permanent / Remaining N days / Expired N days), `Next Reset At`, `Balance`, `Commission`, `Register Time`, `Admin`/`Staff` (hidden by default), `Actions`.
- **Row Actions Menu (10 actions)**:
  1. `Edit` (Edit User Drawer/Modal — 25+ fields: email, phone country + number, inviter_email, password, balance, commission_balance, upload/download GB [dirty-field submission], total traffic, expire time [with quick presets: End of Today / Permanent / 1 Month / 3 Months], plan, banned switch, commission_type [System/Cycle/Onetime], commission_rate, discount, speed_limit, device_limit, is_admin, is_staff, remarks)
  2. `View Details` (32-field read-only dialog grouped into 8 sections: Basic, Subscription, Traffic, Financial, Activity, Invite, Time, Subscription URL w/ copy)
  3. `Assign Order`
  4. `Copy Subscribe URL`
  5. `Reset UUID & URL` (`POST /user/resetSecret`)
  6. `TA's Orders` (navigates to `/finance/order?user_id=`)
  7. `TA's Invites` (filters user list by `invite_user_id`)
  8. `TA's Traffic Records` (opens paginated modal `POST /stat/getStatUser` showing Time, Upload, Download, Rate, Total)
  9. `Reset Traffic` (2-tab dialog: Tab 1 manual reset w/ optional reason -> `POST /traffic-reset/reset-user`; Tab 2 user's reset overview + recent 10 history records -> `GET /traffic-reset/user/{id}/history`)
  10. `Delete` (`POST /user/destroy` — destructive confirm warning about cascading deletion)
- **Traffic Reset Logs Page (`/user/traffic-reset-logs`)**: Search user email, Reset Type select (`monthly`, `first_day_month`, `yearly`, `first_day_year`, `manual`), Trigger Source select (`auto`, `manual`, `cron`), Start/End Date pickers, Client-side CSV Export; Table (`Log ID`, `User`, `Trigger Source` w/ tooltip, `Reset Type`, `Cleared Traffic` w/ upload/download hover tooltip, `Reset Time`, `Log Time`).

#### Page 18: Ticket Management (`/user/ticket`)
- **Toolbar**: Status Tabs (`0` Processing / `1` Closed) + Priority Faceted Filter (`0` Low, `1` Medium, `2` High).
- **Table Columns**: `Ticket ID`, `Subject`, `Priority` badge, `Status` badge (`Pending` / `Replied` / `Closed`), `Last Updated`, `Created At`, `Actions` (`View Details`, `Close Ticket` confirm).
- **Split-Pane Ticket Detail Modal** (`90vh` × `max-w-6xl`):
  - **Left Collapsible Sidebar (`320px`)**: Live searchable list of tickets matching current status filter (subject + user email + status badge + priority pill + updated time).
  - **Right Chat Pane**:
    - Header: Sidebar toggle, Subject, Status badge, inline `Close Ticket` confirm button, User email, Created timestamp, Priority badge, and **3 Quick-Context Action Buttons**: `User Info` (opens Edit User modal directly!), `Traffic Records` (opens User Traffic Log modal directly!), `Order Records` (navigates to `/finance/order?user_id=`).
    - Transcript: Auto-polls `GET /ticket/fetch?id=` every **5 seconds**; renders `Admin` (right/sent) vs `User` (left/received) chat bubbles with timestamps.
    - Footer Composer: Multi-line input (`Enter` to send, `Shift+Enter` for newline). Admins can still append replies even when the ticket is closed.

---

## 3. User Portal Audit (`theme/Xboard/assets/umi.js` + Backend User APIs)

### 3.1 Architecture & Global Chrome

- **Tech Stack**: Vue 3 + TypeScript + Naive UI + Pinia + Vue Router (`createWebHashHistory` -> `/#/dashboard`, `/#/plan`, etc.) + `vue-i18n` + `markdown-it` + Axios (`baseURL = /api/v1`).
- **Bootstrap Config**: Reads `window.routerBase` and `window.settings = { title, assets_path, theme: { color }, version, background_url, description, i18n, logo }` injected by `theme/Xboard/dashboard.blade.php`.
- **Supported Locales (7)**: `zh-CN`, `en-US`, `ja-JP`, `vi-VN`, `ko-KR`, `zh-TW`, `fa-IR`.
- **Theme Colors (4)**: `default` (green), `blue`, `black`, `darkblue` + Dark/Light Mode toggle.
- **Third-Party Chat Context Hooks**: Automatically pushes authenticated user context (`email`, `Balance`, `Plan`, `ExpireTime`, `UsedTraffic`, `AllTraffic`) into `window.$crisp` (Crisp Chat) and `window.tidioChatApi` (Tidio) if loaded via `custom_html`.
- **Layout Chrome**:
  - **Left Sidebar (`220px`, mobile drawer `<= 950px`)**: Logo + Site Title, Accordion Navigation Menu (grouped into top items + 3 named groups: `订阅` Subscribe, `财务` Finance, `用户` User).
  - **Top Header**: Left: Sidebar Collapse toggle + Breadcrumb; Right: Dark/Light Mode toggle, Language Switcher dropdown, Fullscreen toggle, User Avatar dropdown (`Profile`, `Logout` w/ confirm dialog).

### 3.2 Complete User Portal Route & Navigation Map

| Menu Group | Menu Label | Hash Route | Page Purpose |
| --- | --- | --- | --- |
| *(ungrouped)* | **Dashboard** (`仪表盘`) | `/#/dashboard` | Alerts, notices, subscription usage, shortcuts, one-click import |
| *(ungrouped)* | **Knowledge** (`使用文档`) | `/#/knowledge` | Searchable tutorial docs with right drawer |
| **Subscribe** (`订阅`) | **Buy Subscription** (`购买订阅`) | `/#/plan` | Plan catalog & filter; child `/#/plan/:plan_id` checkout config |
| | **Node Status** (`节点状态`) | `/#/node` | Live node online indicator, billing rates, tags |
| **Finance** (`财务`) | **My Orders** (`我的订单`) | `/#/order` | Order history; child `/#/order/:trade_no` cashier & payment |
| | **My Invites** (`我的邀请`) | `/#/invite` | Commission balance, transfer/withdraw, invite codes, payout logs |
| **User** (`用户`) | **Profile** (`个人中心`) | `/#/profile` | Wallet, password, email reminders, Telegram bind, reset UUID/URL |
| | **My Tickets** (`我的工单`) | `/#/ticket` | Ticket list & create; child `/#/ticket/:ticket_id` live chat |
| | **Traffic Details** (`流量明细`) | `/#/traffic` | 30-day upload/download/multiplier billing log |
| *(public/auth)* | Login / Register / Reset Password | `/#/login`, `/#/register`, `/#/forgetpassword` | Unified auth card component |

### 3.3 Exhaustive User Page-by-Page Specification

#### 1. Authentication (`/login`, `/register`, `/forgetpassword`)
- **Loads** `GET /api/v1/guest/comm/config` on mount to configure TOS link, email verification, invite force, email whitelist suffix dropdown, Captcha provider, and Telegram Login widget.
- **Login**: Email, Password, Submit (`POST /api/v1/passport/auth/login`), optional **Telegram Login Widget** (`POST /api/v1/passport/auth/telegramLogin` via both widget callback and URL query params), automatic **Token2Login** when `?verify=&redirect=` query params exist (`GET /api/v1/passport/auth/token2Login`).
- **Register**: Email (+ whitelist suffix select if enabled), Email Verification Code input + `Send` button (60s cooldown, triggers Captcha if enabled -> `POST /api/v1/passport/comm/sendEmailVerify`), Password, Confirm Password, Invite Code (pre-filled & locked when `?code=` in URL), TOS Agreement checkbox (if `tos_url` set), Captcha verification (`reCAPTCHA v2` modal / `reCAPTCHA v3` invisible exec / `Cloudflare Turnstile` modal), Submit (`POST /api/v1/passport/auth/register`).
- **Forgot Password**: Email (+ suffix), Email Verification Code + Send, New Password, Confirm Password, Submit (`POST /api/v1/passport/auth/forget`).
- **Footer**: Links between Login / Register / Forgot Password + Language Switcher.

#### 2. Dashboard (`/dashboard`)
- **Top Conditional Alert Banners** (from `GET /api/v1/user/getStat` -> `[pendingOrders, pendingTickets, invitedUsers]`):
  - Warning banner: `N tickets in progress` + `View Now` (`/ticket`).
  - Error banner: `Unpaid order exists` + `Pay Now` (`/order`).
  - Info banner: When active subscription traffic usage `>= 70%`, shows `Traffic used reached X%` + `Reset Used Traffic` CTA (triggers confirm -> cancels pending order if confirmed -> creates `reset_price` order -> navigates to `/order/:trade_no`).
- **Notice Carousel Card** (`GET /api/v1/user/notice/fetch`): Auto-playing banner carousel (`img_url` or fallback `background.svg`), clicking any slide opens Markdown Notice Modal. Any notice containing tag `"弹窗"` auto-opens the modal immediately on page load!
- **My Subscription Card** (`GET /api/v1/user/getSubscribe`):
  - If subscribed: Plan Name, Expiry status (`Permanent` / `Expired` / `Expires on YYYY-MM-DD, N days left` + `Used traffic will reset at YYYY-MM-DD HH:mm`), animated linear Progress Bar (`<70%` green, `70–99%` yellow, `>=100%` red), `Used X GB / Total Y GB`, contextual action button (`Renew Subscription` if expired; `Reset Used Traffic` if `>= 70%`).
  - If unsubscribed: Clickable `Buy Subscription` empty-state card -> `/plan`.
- **Shortcuts Card** (4 quick links): `View Tutorial` (`/knowledge`), `One-Click Subscribe` (opens Subscribe Import Modal), `Renew / Buy Subscription`, `Encountered an Issue` (`/ticket`).
- **One-Click Subscribe & Import Modal**:
  - Auto-detects client OS (`windows`, `mac`, `ios`, `android`, `unknown`) via `navigator.userAgent` and filters client list accordingly.
  - **Quick Items**: `Copy HY2 Subscribe URL` (shown if user's available nodes include `hysteria2`, appends `&types=hysteria2`), `Scan QR Code` (opens **QR Code Modal** with interactive protocol filter checkboxes: `auto`, `all`, `anytls`, `vless`, `hysteria`, `hysteria2`, `shadowsocks`, `vmess`, `trojan` dynamically updating `?types=...` on the QR payload), `Copy Subscribe URL`, plus **8 Client Deep-Link Importers**:
    - **Clash** (Windows): `clash://install-config?url=${encUrl}&name=${encTitle}`
    - **Clash Meta** (macOS/Android): `clash://install-config?url=${encUrl}&name=${encTitle}`
    - **Hiddify** (Win/macOS/iOS/Android): `hiddify://import/${rawUrl}#${encTitle}`
    - **SingBox** (macOS/iOS/Android): `sing-box://import-remote-profile?url=${encUrl}#${encTitle}`
    - **Shadowrocket** (macOS/iOS): `shadowrocket://add/sub://${base64url(rawUrl)}?remark=${encTitle}`
    - **QuantumultX** (macOS/iOS): `quantumult-x:///update-configuration?remote-resource=${encJson({"server_remote":[`${rawUrl}, tag=${title}`]})}`
    - **Surge** (macOS/iOS): `surge:///install-config?url=${encUrl}&name=${encTitle}`
    - **Stash** (macOS/iOS): `stash://install-config?url=${encUrl}&name=${encTitle}`
    - **NekoBox** (Android): `clash://install-config?url=${encUrl}&name=${encTitle}`
    - **Surfboard** (Android): `surfboard:///install-config?url=${encUrl}&name=${encTitle}`
  - Footer CTA button: `Don't know how to use? View Tutorial` (`/knowledge`).

#### 3. Plans (`/plan`) & Plan Configuration (`/plan/:plan_id`)
- **Plan List (`/plan`)**: Filter segmented radio (`All`, `By Cycle` [recurring], `By Traffic` [one-time]); Responsive Plan Cards showing Name, lowest available price + cycle label, Content rendered either as JSON feature checklist (`[{feature, support}]` w/ check/cross icons) OR Markdown HTML, and `Subscribe Now` CTA.
- **Plan Checkout Config (`/plan/:plan_id`)**:
  - Left column: Plan Details card + **Billing Cycle Selector** card (lists only configured non-null periods out of the 8 periods: monthly, quarterly, half-yearly, yearly, 2-year, 3-year, one-time, reset traffic).
  - Right column (dark summary panel): **Coupon Input + Verify** (`POST /api/v1/user/coupon/check`), **Order Summary** (Plan price, Coupon name & live discount calculation for Fixed vs `%`, Final Total), `Place Order` button (`POST /api/v1/user/order/save`).
  - Pre-submit Guards: Checks for existing `PENDING` order (offers to cancel it or jump to `/order`) and checks for active different plan (warns that changing plan overwrites current subscription).

#### 4. Orders (`/order`) & Order Cashier (`/order/:trade_no`)
- **Order List (`/order`)**: Table (`# Trade No` clickable, `Period` tag, `Amount`, `Status` w/ color dot, `Created At`, `Actions`: `View Details` / `Cancel` w/ confirm dialog for pending orders).
- **Order Detail & Cashier (`/order/:trade_no`)**:
  - Auto-polls `GET /api/v1/user/order/check?trade_no=` every **1.5 seconds** while status is `PENDING` or `PROCESSING`.
  - Status Hero Card (for Cancelled/Completed/Processing, with `View Tutorial` button on Completed).
  - Product Info Card (`Plan Name`, `Period`, `Traffic GB`).
  - Order Info Card (`Trade No`, conditional rows for `Discount`, `Old Plan Surplus Deduction`, `Refund`, `Balance Paid`, `Handling Fee`, `Created At`, plus `Close Order` button when Pending).
  - Payment Method Selector (`GET /api/v1/user/order/getPaymentMethod`): Selectable payment gateway cards with icons; dynamically computes `handling_fee = payable * percent/100 + fixed`.
  - Right Dark Checkout Card: Full line-item breakdown + `Checkout` button (`POST /api/v1/user/order/checkout`):
    - If `data === true`: Instant completion (e.g., 100% balance/coupon paid).
    - If `type === 0`: Opens **Payment QR Code Modal** (`Waiting for payment...`) while 1.5s polling detects completion.
    - If `type === 1`: Redirects browser to external payment gateway URL.

#### 5. Node Status (`/node`)
- Calls `GET /api/v1/user/server/fetch`.
- List Columns: `Name`, `Status` (5-min online indicator: blue dot = online, red dot = offline, w/ help tooltip), `Multiplier` (`Nx` pill w/ billing tooltip), `Tags` chips. Empty state prompts user to `/plan`.

#### 6. Traffic Details (`/traffic`)
- Calls `GET /api/v1/user/stat/getTrafficLog`.
- Info banner: `Traffic details only retain recent month data`.
- Table Columns: `Record Time`, `Actual Upload` (`u / server_rate`), `Actual Download` (`d / server_rate`), `Multiplier` (`Nx`), `Total Deducted` (`u + d`, w/ formula tooltip `(Actual Up + Actual Down) x Rate = Deducted`).

#### 7. Invite & Commission (`/invite`)
- **Remaining Commission Card**: Animated numeric balance counter (`commission_balance`), `Transfer to Balance` modal (`POST /api/v1/user/transfer`), `Withdraw Commission` modal (hidden when `withdraw_close == 1`; submits `withdraw_method` + `withdraw_account` -> `POST /api/v1/user/ticket/withdraw` and redirects to `/ticket`).
- **4-Metric Overview Card**: `Registered Users` (`stat[0]`), `Commission Rate` (`stat[3]%`, or `L1%,L2%,L3%` when 3-level distribution enabled), `Pending Commission` (`stat[2]`), `Total Earned Commission` (`stat[1]`).
- **Invite Code Management Card**: `Generate Invite Code` (`GET /api/v1/user/invite/save`), Table (`Code` + `Copy Invite Link` -> `{origin}/#/register?code={code}`, `Created At`).
- **Commission Payout History Card**: Server-paginated table (`GET /api/v1/user/invite/details?current=&page_size=`) showing `Payout Time` & `Commission Amount`.

#### 8. Tickets (`/ticket`) & Ticket Chat (`/ticket/:ticket_id`)
- **Ticket List (`/ticket`)**: `New Ticket` modal (`subject`, `level` [Low/Medium/High], `message` -> `POST /api/v1/user/ticket/save`), Table (`Subject`, `Level`, `Status` [Closed / Replied / Waiting Reply], `Created At`, `Last Reply`, `Actions`: `View` / `Close`).
- **Ticket Chat (`/ticket/:ticket_id`)**: Auto-polls `GET /api/v1/user/ticket/fetch?id=` every **2 seconds**, auto-scrolls to bottom, right-aligned user bubbles vs left-aligned admin bubbles, Enter-to-send reply bar (`POST /api/v1/user/ticket/reply`).

#### 9. Knowledge Base (`/knowledge`)
- Search input + Search button (`GET /api/v1/user/knowledge/fetch?keyword=&language={lang}`).
- Renders one card per Category containing clickable article rows (`Title`, `Last Updated`).
- Clicking an article fetches `GET /api/v1/user/knowledge/fetch?id=&language={lang}` and opens an `80%`-width right slide-over Drawer rendering HTML/Markdown (`markdown-it` with `html: true`) and exposing global helpers `window.copy(text)` and `window.jump(articleId)` for interactive tutorial links!

#### 10. Profile (`/profile`)
- **My Wallet Card**: Balance display (`balance / 100` + currency, consumption-only note).
- **Change Password Card**: `Old Password`, `New Password`, `Confirm New Password` (`POST /api/v1/user/changePassword`).
- **Notification Card**: Two immediate-save switches (`POST /api/v1/user/update`): `Expiration Email Reminder` (`remind_expire`), `Traffic Email Reminder` (`remind_traffic`).
- **Telegram Binding Card** (shown when `appConfig.is_telegram`): `Start Now` / `Bound` button -> opens 2-step Bind Guide Modal fetching bot username (`GET /api/v1/user/telegram/getBotInfo`) and displaying clickable `/bind <subscribe_url>` command to copy.
- **Telegram Discussion Group Card** (shown when `telegram_discuss_link` set): `Join Now` external redirect button.
- **Reset Subscription Info Card**: Warning alert + red `Reset` button -> confirm dialog -> `GET /api/v1/user/resetSecurity` (rotates UUID & subscribe token).

---

### 3.4 CRITICAL PARITY GAP: Backend-Supported User Features Missing from Stock `Xboard` Theme

During our live API + bundle audit, we verified that the stock `Xboard` Vue theme (`umi.js`) has **zero** UI wired for three features that ARE implemented in Xboard's backend (`app/Http/Routes/V1/UserRoute.php` & `PassportRoute.php`):

1. **User Gift Card Redemption & History** (0 references in `umi.js`, live backend routes confirmed `200 OK`):
   - `POST /api/v1/user/gift-card/check` (preview gift card rewards & eligibility before redeeming)
   - `POST /api/v1/user/gift-card/redeem` (redeem code -> grants balance/traffic/validity/plan/mystery reward)
   - `GET /api/v1/user/gift-card/history` (paginated user redemption records)
   - `GET /api/v1/user/gift-card/detail` & `GET /api/v1/user/gift-card/types`
   - **Yabox Requirement**: Implement a first-class User Gift Card Redemption page/card (code input -> preview card with theme color/icon/rewards -> confirm redeem + redemption history table).
2. **Active Sessions Management** (0 references in `umi.js`, live backend route confirmed `200 OK` returning Sanctum token metadata):
   - `GET /api/v1/user/getActiveSession` (returns active session list with `id`, `name`, `last_used_at`, `created_at`, `expires_at`)
   - `POST /api/v1/user/removeActiveSession` (revoke individual active sessions)
   - **Yabox Requirement**: Include an **Active Sessions** security panel in User Profile allowing users to view and revoke active login sessions.
3. **Passwordless Email Magic-Link Login** (backend supports `POST /api/v1/passport/auth/loginWithMailLink` and `POST /api/v1/user/getQuickLoginUrl`, while stock theme only handles the receiving `?verify=&redirect=` landing callback):
   - **Yabox Requirement**: Optionally expose "Login with Email Link" on the Login page when SMTP is enabled.
