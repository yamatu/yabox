package protocol

import (
	"context"
	"encoding/base64"
	"fmt"
	"math/rand/v2"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/crypto"
)

// RenderOptions supplies shared metadata to individual client renderers.
type RenderOptions struct {
	User        *model.User
	Client      ClientInfo
	BrandName   string
	RequestURL  string
	RequestHost string
	AppURL      string
	Now         time.Time
}

// SubRequest captures all inputs required to render a user subscription response.
type SubRequest struct {
	User        *model.User
	Nodes       []*ResolvedNode // optional pre-resolved nodes; if nil and SubEngine has DB, resolved automatically
	Flag        string
	UserAgent   string
	Types       string
	Filter      string
	RequestURL  string
	RequestHost string
	ResetDays   int
	Now         time.Time
}

// SubResponse contains the rendered client subscription payload and standard client HTTP headers.
type SubResponse struct {
	ContentType string
	Body        []byte
	Headers     map[string]string
	Client      ClientInfo
	NodeCount   int
}

// SubEngine orchestrates available server resolution, query/capability filtering,
// info nodes, protocol prefixes, and 11-client rendering.
type SubEngine struct {
	db            *gorm.DB
	settings      SettingReader
	templates     *TemplateStore
	brandFallback string
}

// NewSubEngine creates a SubEngine. brandFallback is sanitized via NeutralBrandName (defaults to "Profile").
func NewSubEngine(db *gorm.DB, settings SettingReader, templates *TemplateStore, brandFallback string) *SubEngine {
	if templates == nil {
		templates = NewTemplateStore(db, nil)
	}
	return &SubEngine{
		db:            db,
		settings:      settings,
		templates:     templates,
		brandFallback: NeutralBrandName(brandFallback, "Profile"),
	}
}

// ResolveAvailableServers fetches all enabled, visible, non-exhausted nodes for user.GroupID,
// resolves parent_id SS2022 timestamp inheritance, port hopping, and dynamic rate_time_ranges.
func (e *SubEngine) ResolveAvailableServers(ctx context.Context, user *model.User, now time.Time) ([]*ResolvedNode, error) {
	if e == nil || e.db == nil || user == nil || user.GroupID == nil {
		return nil, nil
	}
	if now.IsZero() {
		now = time.Now()
	}

	groupStr := strconv.FormatInt(*user.GroupID, 10)
	cond, args := database.JSONContainsString(e.db, "group_ids", groupStr)

	var servers []model.Server
	q := e.db.WithContext(ctx).
		Where(cond, args...).
		Where("show = ?", true).
		Where("(enabled IS NULL OR enabled = ?)", true).
		Where("(transfer_enable IS NULL OR transfer_enable = 0 OR (u + d) < transfer_enable)").
		Order("sort ASC, id ASC")
	if err := q.Find(&servers).Error; err != nil {
		return nil, err
	}
	if len(servers) == 0 {
		return nil, nil
	}

	// Preload any referenced parent servers for SS2022 created_at inheritance.
	parentIDs := make([]int64, 0)
	parentSeen := make(map[int64]struct{})
	for i := range servers {
		if servers[i].ParentID != nil && *servers[i].ParentID > 0 {
			pid := *servers[i].ParentID
			if _, ok := parentSeen[pid]; !ok {
				parentSeen[pid] = struct{}{}
				parentIDs = append(parentIDs, pid)
			}
		}
	}
	parents := make(map[int64]*model.Server, len(parentIDs))
	if len(parentIDs) > 0 {
		var parentRows []model.Server
		if err := e.db.WithContext(ctx).Where("id IN ?", parentIDs).Find(&parentRows).Error; err == nil {
			for i := range parentRows {
				p := parentRows[i]
				parents[p.ID] = &p
			}
		}
	}

	return ResolveServersForUser(servers, parents, user, now), nil
}

// ResolveServersForUser converts raw Server models + optional parent map into ResolvedNodes.
func ResolveServersForUser(servers []model.Server, parents map[int64]*model.Server, user *model.User, now time.Time) []*ResolvedNode {
	if now.IsZero() {
		now = time.Now()
	}
	out := make([]*ResolvedNode, 0, len(servers))
	for i := range servers {
		srv := servers[i]
		var parent *model.Server
		if srv.ParentID != nil && parents != nil {
			parent = parents[*srv.ParentID]
		}
		portSpec := ParsePortSpec(srv.Port, srv.ServerPort)
		port := portSpec.Primary
		if port <= 0 {
			port = srv.ServerPort
		}
		ps := srv.ProtocolSettings
		if ps == nil {
			ps = &model.ProtocolSettings{}
		}
		out = append(out, &ResolvedNode{
			Server:           &srv,
			Parent:           parent,
			ID:               srv.ID,
			Type:             NormalizeProtocol(srv.Type),
			Name:             srv.Name,
			Host:             srv.Host,
			Port:             port,
			Ports:            portSpec.Ports,
			Password:         GenerateServerPassword(&srv, parent, user),
			Rate:             ResolveCurrentRate(&srv, now),
			Tags:             append([]string(nil), srv.Tags...),
			ProtocolSettings: ps,
		})
	}
	return out
}

// Render runs the full subscription pipeline for req and returns the rendered body + headers.
func (e *SubEngine) Render(ctx context.Context, req SubRequest) (*SubResponse, error) {
	now := req.Now
	if now.IsZero() {
		now = time.Now()
	}

	nodes := req.Nodes
	if nodes == nil && e.db != nil && req.User != nil {
		var err error
		nodes, err = e.ResolveAvailableServers(ctx, req.User, now)
		if err != nil {
			return nil, err
		}
	}

	// Clone slice elements so request-level mutations (prefixes / info nodes) never mutate caller state.
	working := make([]*ResolvedNode, 0, len(nodes))
	for _, n := range nodes {
		if n != nil {
			working = append(working, n.Clone())
		}
	}

	client := ParseClientInfo(req.Flag, req.UserAgent)

	// 1. Apply ?types= and ?filter= query filtering.
	working, excludedCount := FilterByQuery(working, req.Types, req.Filter)

	// 2. Apply 11-client × 11-protocol capability compatibility filter.
	working = FilterCompatibleNodes(client, working)

	// 3. Prepend fake info nodes if at least 1 real node survived.
	showInfo := e.getBool(ctx, "show_info_to_server_enable", false)
	if len(working) > 0 {
		infoNodes := buildInfoNodes(working[0], req.User, req.ResetDays, excludedCount, showInfo)
		if len(infoNodes) > 0 {
			working = append(infoNodes, working...)
		}
	}

	// 4. Optional protocol name prefixing.
	if e.getBool(ctx, "show_protocol_to_server_enable", false) {
		for _, n := range working {
			if pfx := protocolPrefix(n); pfx != "" {
				n.Name = pfx + n.Name
			}
		}
	}

	// 5. Neutral brand name resolution (NEVER "XBoard", "V2Board", or "Yabox"), scrubbed of CRLF.
	rawAppName := e.getString(ctx, "app_name", "")
	brandName := stripHeaderCRLF(NeutralBrandName(rawAppName, e.brandFallback))
	appURL := stripHeaderCRLF(strings.TrimSpace(e.getString(ctx, "app_url", "")))

	opts := RenderOptions{
		User:        req.User,
		Client:      client,
		BrandName:   brandName,
		RequestURL:  req.RequestURL,
		RequestHost: req.RequestHost,
		AppURL:      appURL,
		Now:         now,
	}

	var (
		body        []byte
		contentType string
		err         error
	)
	headers := make(map[string]string)
	userInfo := formatSubscriptionUserinfo(req.User)

	switch client.Client {
	case ClientClash:
		tpl := e.templates.GetTemplate(ctx, ClientClash)
		body, err = RenderClash(working, tpl, opts)
		contentType = "text/yaml; charset=utf-8"
		if userInfo != "" {
			headers["Subscription-Userinfo"] = userInfo
		}
		headers["Profile-Update-Interval"] = "24"
		headers["Content-Disposition"] = formatContentDisposition(brandName, "")
		if appURL != "" {
			headers["Profile-Web-Page-Url"] = appURL
		}

	case ClientClashMeta:
		tpl := e.templates.GetTemplate(ctx, ClientClashMeta)
		body, err = RenderClashMeta(working, tpl, opts)
		contentType = "text/yaml; charset=utf-8"
		if userInfo != "" {
			headers["Subscription-Userinfo"] = userInfo
		}
		headers["Profile-Update-Interval"] = "24"
		headers["Content-Disposition"] = formatContentDisposition(brandName, "")

	case ClientStash:
		tpl := e.templates.GetTemplate(ctx, ClientStash)
		body, err = RenderStash(working, tpl, opts)
		contentType = "text/yaml; charset=utf-8"
		if userInfo != "" {
			headers["Subscription-Userinfo"] = userInfo
		}
		headers["Profile-Update-Interval"] = "24"
		headers["Content-Disposition"] = formatContentDisposition(brandName, "")

	case ClientSingBox:
		tpl := e.templates.GetTemplate(ctx, ClientSingBox)
		body, err = RenderSingBox(working, tpl, opts)
		contentType = "application/json; charset=utf-8"
		if userInfo != "" {
			headers["Subscription-Userinfo"] = userInfo
		}
		headers["Profile-Update-Interval"] = "24"
		headers["Profile-Title"] = "base64:" + base64.StdEncoding.EncodeToString([]byte(brandName))

	case ClientShadowrocket:
		body, err = RenderShadowrocket(working, opts)
		contentType = "text/plain; charset=utf-8"

	case ClientShadowsocks:
		body, err = RenderShadowsocksSIP008(working, opts)
		contentType = "application/json; charset=utf-8"

	case ClientSurge:
		tpl := e.templates.GetTemplate(ctx, ClientSurge)
		body, err = RenderSurge(working, tpl, opts)
		contentType = "application/octet-stream"
		headers["Content-Disposition"] = formatContentDisposition(brandName, ".conf")

	case ClientSurfboard:
		tpl := e.templates.GetTemplate(ctx, ClientSurfboard)
		body, err = RenderSurfboard(working, tpl, opts)
		contentType = "text/plain; charset=utf-8"
		headers["Content-Disposition"] = formatContentDisposition(brandName, ".conf")

	case ClientLoon:
		body, err = RenderLoon(working, opts)
		contentType = "text/plain; charset=utf-8"
		if userInfo != "" {
			headers["Subscription-Userinfo"] = userInfo
		}

	case ClientQuantumultX:
		body, err = RenderQuantumultX(working, opts)
		contentType = "text/plain; charset=utf-8"
		if userInfo != "" {
			headers["Subscription-Userinfo"] = userInfo
		}

	default: // ClientGeneral
		body, err = RenderGeneral(working, opts)
		contentType = "text/plain; charset=utf-8"
		if userInfo != "" {
			headers["Subscription-Userinfo"] = userInfo
		}
	}

	if err != nil {
		return nil, err
	}

	// Defense-in-depth: strip any CR/LF/NUL characters from every outgoing response header.
	for k, v := range headers {
		headers[k] = stripHeaderCRLF(v)
	}

	return &SubResponse{
		ContentType: contentType,
		Body:        body,
		Headers:     headers,
		Client:      client,
		NodeCount:   len(working),
	}, nil
}

// BuildSubURL constructs the user's subscription URL from v2_settings.subscribe_url (or fallbackOrigin),
// supporting comma-separated rotation and [min-max] / [uuid] placeholder expansion.
var reRandRange = regexp.MustCompile(`\[(\d+)-(\d+)\]`)

func (e *SubEngine) BuildSubURL(ctx context.Context, subPrefix, token, fallbackOrigin string) string {
	rawBases := strings.TrimSpace(e.getString(ctx, "subscribe_url", ""))
	var base string
	if rawBases != "" {
		candidates := make([]string, 0, 4)
		for _, part := range strings.Split(rawBases, ",") {
			if s := strings.TrimSpace(part); s != "" {
				candidates = append(candidates, s)
			}
		}
		if len(candidates) > 0 {
			base = candidates[rand.IntN(len(candidates))]
		}
	}
	if base == "" {
		base = strings.TrimSpace(e.getString(ctx, "app_url", ""))
	}
	if base == "" {
		base = strings.TrimSpace(fallbackOrigin)
	}
	base = expandSubURLTemplates(base)
	base = strings.TrimRight(base, "/")
	pfx := strings.TrimRight(subPrefix, "/")
	if pfx != "" && !strings.HasPrefix(pfx, "/") {
		pfx = "/" + pfx
	}
	return base + pfx + "/" + token
}

func expandSubURLTemplates(s string) string {
	if s == "" {
		return ""
	}
	if strings.Contains(s, "[uuid]") {
		s = strings.ReplaceAll(s, "[uuid]", crypto.GenerateUUID())
	}
	s = reRandRange.ReplaceAllStringFunc(s, func(match string) string {
		sub := reRandRange.FindStringSubmatch(match)
		if len(sub) != 3 {
			return match
		}
		lo, err1 := strconv.Atoi(sub[1])
		hi, err2 := strconv.Atoi(sub[2])
		if err1 != nil || err2 != nil {
			return match
		}
		if lo > hi {
			lo, hi = hi, lo
		}
		return strconv.Itoa(lo + rand.IntN(hi-lo+1))
	})
	return s
}

func buildInfoNodes(templateNode *ResolvedNode, user *model.User, resetDays, excludedCount int, showInfo bool) []*ResolvedNode {
	if templateNode == nil {
		return nil
	}
	var out []*ResolvedNode
	makeInfo := func(name string) *ResolvedNode {
		cp := templateNode.Clone()
		cp.Name = name
		cp.IsInfoNode = true
		return cp
	}

	if showInfo && user != nil {
		out = append(out, makeInfo("Remaining Traffic: "+FormatTraffic(user.RemainingTraffic())))
		if resetDays > 0 {
			out = append(out, makeInfo(fmt.Sprintf("Traffic Reset: %d days", resetDays)))
		}
		if user.ExpiredAt != nil && *user.ExpiredAt > 0 {
			exp := time.Unix(*user.ExpiredAt, 0).UTC().Format("2006-01-02")
			out = append(out, makeInfo("Expire: "+exp))
		} else {
			out = append(out, makeInfo("Expire: Never"))
		}
	}
	if excludedCount > 0 {
		out = append(out, makeInfo(fmt.Sprintf("Filtered: %d nodes", excludedCount)))
	}
	return out
}

func protocolPrefix(n *ResolvedNode) string {
	if n == nil {
		return ""
	}
	switch NormalizeProtocol(n.Type) {
	case ProtocolHysteria:
		if n.ProtocolSettings != nil && intVal(n.ProtocolSettings.Version, 2) == 1 {
			return "[Hy]"
		}
		return "[Hy2]"
	case ProtocolVLESS:
		return "[vless]"
	case ProtocolShadowsocks:
		return "[ss]"
	case ProtocolVMess:
		return "[vmess]"
	case ProtocolTrojan:
		return "[trojan]"
	case ProtocolTUIC:
		return "[tuic]"
	case ProtocolSocks:
		return "[socks]"
	case ProtocolAnyTLS:
		return "[anytls]"
	default:
		return ""
	}
}

func formatContentDisposition(brandName, ext string) string {
	cleanBrand := stripHeaderCRLF(brandName)
	cleanExt := stripHeaderCRLF(ext)
	safe := asciiSafeFilename(cleanBrand)
	encoded := url.PathEscape(cleanBrand)
	if cleanExt != "" {
		safe += cleanExt
		encoded += url.PathEscape(cleanExt)
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, safe, encoded)
}

func stripHeaderCRLF(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == 0 {
			return -1
		}
		return r
	}, s)
}

func asciiSafeFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == ' ' {
			b.WriteRune(r)
		}
	}
	safe := strings.TrimSpace(b.String())
	if safe == "" {
		return "Profile"
	}
	return safe
}

func formatSubscriptionUserinfo(u *model.User) string {
	if u == nil {
		return ""
	}
	expire := int64(0)
	if u.ExpiredAt != nil && *u.ExpiredAt > 0 {
		expire = *u.ExpiredAt
	}
	return fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", u.U, u.D, u.TransferEnable, expire)
}

func (e *SubEngine) getString(ctx context.Context, key, def string) string {
	if e == nil || e.settings == nil {
		return def
	}
	return e.settings.GetString(ctx, key, def)
}

func (e *SubEngine) getBool(ctx context.Context, key string, def bool) bool {
	if e == nil || e.settings == nil {
		return def
	}
	return e.settings.GetBool(ctx, key, def)
}
