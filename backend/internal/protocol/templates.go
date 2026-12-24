package protocol

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/cache"
)

const templateCacheTTL = time.Hour

// TemplateClientNames lists the 6 subscription clients that use configurable templates.
var TemplateClientNames = []string{
	ClientClash,
	ClientClashMeta,
	ClientSingBox,
	ClientStash,
	ClientSurge,
	ClientSurfboard,
}

// DefaultTemplate returns a clean, brand-neutral built-in subscription template
// with ZERO legacy Xboard / V2Board / Yabox identifiers.
func DefaultTemplate(client string) string {
	switch strings.ToLower(strings.TrimSpace(client)) {
	case ClientClash:
		return defaultClashTemplate
	case ClientClashMeta:
		return defaultClashMetaTemplate
	case ClientStash:
		return defaultStashTemplate
	case ClientSingBox:
		return defaultSingBoxTemplate
	case ClientSurge:
		return defaultSurgeTemplate
	case ClientSurfboard:
		return defaultSurfboardTemplate
	default:
		return ""
	}
}

// TemplateStore resolves subscription templates from cache -> v2_subscribe_templates -> built-in default.
type TemplateStore struct {
	db    *gorm.DB
	store cache.Store
}

// NewTemplateStore creates a TemplateStore. Both db and store may be nil (falls back to built-in defaults).
func NewTemplateStore(db *gorm.DB, store cache.Store) *TemplateStore {
	return &TemplateStore{db: db, store: store}
}

func templateCacheKey(name string) string {
	return "subscribe_template:" + strings.ToLower(strings.TrimSpace(name))
}

// GetTemplate retrieves the active subscription template for client.
func (s *TemplateStore) GetTemplate(ctx context.Context, client string) string {
	name := strings.ToLower(strings.TrimSpace(client))
	if s == nil {
		return DefaultTemplate(name)
	}
	if s.store != nil {
		if cached, ok, err := s.store.Get(ctx, templateCacheKey(name)); err == nil && ok && strings.TrimSpace(cached) != "" {
			return cached
		}
	}
	if s.db != nil {
		var row model.SubscribeTemplate
		if err := s.db.WithContext(ctx).Where("name = ?", name).First(&row).Error; err == nil && row.Content != nil && strings.TrimSpace(*row.Content) != "" {
			if s.store != nil {
				_ = s.store.Set(ctx, templateCacheKey(name), *row.Content, templateCacheTTL)
			}
			return *row.Content
		}
	}
	return DefaultTemplate(name)
}

// SaveTemplate upserts a custom subscription template into v2_subscribe_templates and invalidates cache.
func (s *TemplateStore) SaveTemplate(ctx context.Context, client, content string) error {
	name := strings.ToLower(strings.TrimSpace(client))
	if s.db != nil {
		c := content
		row := model.SubscribeTemplate{
			Name:    name,
			Content: &c,
		}
		if err := database.Upsert(s.db.WithContext(ctx), []string{"name"}, []string{"content", "updated_at"}, &row); err != nil {
			return err
		}
	}
	if s.store != nil {
		_ = s.store.Del(ctx, templateCacheKey(name))
	}
	return nil
}

// ListTemplates returns all 6 standard client templates (DB overrides or built-in defaults).
func (s *TemplateStore) ListTemplates(ctx context.Context) map[string]string {
	out := make(map[string]string, len(TemplateClientNames))
	for _, name := range TemplateClientNames {
		out[name] = s.GetTemplate(ctx, name)
	}
	return out
}

const defaultClashTemplate = `port: 7890
socks-port: 7891
allow-lan: false
mode: rule
log-level: info
external-controller: 127.0.0.1:9090

dns:
  enable: true
  enhanced-mode: fake-ip
  nameserver:
    - 223.5.5.5
    - 119.29.29.29
  fallback:
    - 1.1.1.1
    - 8.8.8.8

proxies: []

proxy-groups:
  - name: $app_name
    type: select
    proxies:
      - Auto
      - Fallback
  - name: Auto
    type: url-test
    url: http://www.gstatic.com/generate_204
    interval: 300
    tolerance: 50
    proxies: []
  - name: Fallback
    type: fallback
    url: http://www.gstatic.com/generate_204
    interval: 300
    proxies: []

rules:
  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
  - GEOIP,CN,DIRECT
  - MATCH,$app_name
`

const defaultClashMetaTemplate = `mixed-port: 7890
allow-lan: false
mode: rule
log-level: info
ipv6: true
unified-delay: true
tcp-concurrent: true
external-controller: 127.0.0.1:9090

dns:
  enable: true
  ipv6: true
  enhanced-mode: fake-ip
  fake-ip-range: 198.18.0.1/16
  default-nameserver:
    - 223.5.5.5
    - 119.29.29.29
  nameserver:
    - https://dns.alidns.com/dns-query
    - https://doh.pub/dns-query
  fallback:
    - https://1.1.1.1/dns-query
    - https://dns.google/dns-query

proxies: []

proxy-groups:
  - name: $app_name
    type: select
    proxies:
      - Auto
      - Fallback
  - name: Auto
    type: url-test
    url: https://www.gstatic.com/generate_204
    interval: 300
    tolerance: 50
    proxies: []
  - name: Fallback
    type: fallback
    url: https://www.gstatic.com/generate_204
    interval: 300
    proxies: []

rules:
  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
  - GEOIP,LAN,DIRECT,no-resolve
  - GEOIP,CN,DIRECT
  - MATCH,$app_name
`

const defaultStashTemplate = `mixed-port: 7890
allow-lan: false
mode: rule
log-level: info

dns:
  default-nameserver:
    - 223.5.5.5
    - 119.29.29.29
  nameserver:
    - https://dns.alidns.com/dns-query
    - https://doh.pub/dns-query

proxies: []

proxy-groups:
  - name: $app_name
    type: select
    proxies:
      - Auto
  - name: Auto
    type: url-test
    url: http://www.gstatic.com/generate_204
    interval: 300
    proxies: []

rules:
  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
  - GEOIP,CN,DIRECT
  - MATCH,$app_name
`

const defaultSingBoxTemplate = `{
  "log": {
    "level": "info",
    "timestamp": true
  },
  "dns": {
    "servers": [
      {
        "tag": "remote",
        "type": "https",
        "server": "1.1.1.1"
      },
      {
        "tag": "local",
        "type": "udp",
        "server": "223.5.5.5"
      }
    ],
    "final": "remote"
  },
  "inbounds": [
    {
      "type": "tun",
      "tag": "tun-in",
      "address": [
        "172.19.0.1/30",
        "fdfe:dcba:9876::1/126"
      ],
      "auto_route": true,
      "strict_route": true
    },
    {
      "type": "mixed",
      "tag": "mixed-in",
      "listen": "127.0.0.1",
      "listen_port": 2080
    }
  ],
  "outbounds": [
    {
      "type": "selector",
      "tag": "Proxy",
      "outbounds": [
        "Auto",
        "direct"
      ],
      "include": ".*",
      "default": "Auto"
    },
    {
      "type": "urltest",
      "tag": "Auto",
      "outbounds": [],
      "include": ".*",
      "url": "https://www.gstatic.com/generate_204",
      "interval": "5m",
      "tolerance": 50
    },
    {
      "type": "direct",
      "tag": "direct"
    }
  ],
  "route": {
    "rules": [
      {
        "protocol": "dns",
        "action": "hijack-dns"
      },
      {
        "ip_is_private": true,
        "outbound": "direct"
      }
    ],
    "final": "Proxy",
    "auto_detect_interface": true
  }
}
`

const defaultSurgeTemplate = `#!MANAGED-CONFIG $subs_link interval=86400 strict=false

[General]
loglevel = notify
bypass-system = true
skip-proxy = 127.0.0.1, 192.168.0.0/16, 10.0.0.0/8, 172.16.0.0/12, localhost, *.local
dns-server = 223.5.5.5, 119.29.29.29, system
ipv6 = true

[Proxy]
DIRECT = direct
REJECT = reject
$proxies

[Proxy Group]
Proxy = select, Auto, DIRECT, $proxy_group
Auto = url-test, $proxy_group, url=http://www.gstatic.com/generate_204, interval=300, tolerance=50

[Panel]
UsageInfo = title="Subscription", content="$subscribe_info"

[Rule]
DOMAIN,$subs_domain,DIRECT
IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
GEOIP,CN,DIRECT
FINAL,Proxy,dns-failed
`

const defaultSurfboardTemplate = `#!MANAGED-CONFIG $subs_link interval=86400 strict=false

[General]
loglevel = notify
skip-proxy = 127.0.0.1, 192.168.0.0/16, 10.0.0.0/8, 172.16.0.0/12, localhost, *.local
dns-server = 223.5.5.5, 119.29.29.29

[Proxy]
DIRECT = direct
REJECT = reject
$proxies

[Proxy Group]
Proxy = select, Auto, DIRECT, $proxy_group
Auto = url-test, $proxy_group, url=http://www.gstatic.com/generate_204, interval=300, tolerance=50

[Panel]
UsageInfo = title="Subscription", content="$subscribe_info"

[Rule]
DOMAIN,$subs_domain,DIRECT
IP-CIDR,127.0.0.0/8,DIRECT,no-resolve
IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
IP-CIDR,172.16.0.0/12,DIRECT,no-resolve
IP-CIDR,192.168.0.0/16,DIRECT,no-resolve
GEOIP,CN,DIRECT
FINAL,Proxy
`
