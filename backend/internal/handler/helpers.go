package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
	"yabox/internal/database"
	"yabox/internal/middleware"
	"yabox/internal/model"
	"yabox/internal/nodesvc"
	"yabox/internal/payment"
	"yabox/internal/protocol"
	"yabox/internal/service"
	"yabox/pkg/resp"
)

// writeErr converts domain errors (service.AppError, nodesvc errors, payment errors, query errors)
// into uniform neutral API_SPEC.md JSON error envelopes without leaking internals.
func writeErr(c *gin.Context, err error) {
	if err == nil {
		return
	}
	if middleware.IsMaxBytesError(err) {
		resp.Error(c, http.StatusRequestEntityTooLarge, resp.CodeInvalidInput, "Request payload too large")
		return
	}
	if ae, ok := service.AsAppError(err); ok {
		if len(ae.Fields) > 0 {
			resp.ValidationError(c, ae.Message, ae.Fields)
			return
		}
		status := ae.HTTPStatus
		if status <= 0 {
			status = http.StatusBadRequest
		}
		code := ae.Code
		if code == "" {
			code = resp.CodeInvalidInput
		}
		resp.Error(c, status, code, ae.Message)
		return
	}

	switch {
	case errors.Is(err, nodesvc.ErrNodeNotFound),
		errors.Is(err, nodesvc.ErrGroupNotFound),
		errors.Is(err, nodesvc.ErrRouteNotFound),
		errors.Is(err, nodesvc.ErrMachineNotFound),
		errors.Is(err, payment.ErrGatewayNotFound),
		errors.Is(err, payment.ErrDriverNotFound):
		resp.NotFound(c, err.Error())
		return

	case errors.Is(err, nodesvc.ErrGroupInUse):
		resp.Conflict(c, err.Error())
		return

	case errors.Is(err, nodesvc.ErrInvalidProtocol),
		errors.Is(err, nodesvc.ErrInvalidAction),
		errors.Is(err, payment.ErrInvalidConfig),
		errors.Is(err, payment.ErrGatewayDisabled),
		errors.Is(err, database.ErrInvalidFilterJSON),
		errors.Is(err, database.ErrInvalidFilterField),
		errors.Is(err, database.ErrInvalidFilterOp),
		errors.Is(err, database.ErrInvalidFilterValue),
		errors.Is(err, database.ErrInvalidSortField),
		errors.Is(err, database.ErrInvalidSortDir):
		resp.BadRequest(c, resp.CodeInvalidInput, err.Error())
		return
	}

	resp.InternalError(c, "Internal server error")
}

// bindJSON decodes JSON into dst, returning 413 Payload Too Large when http.MaxBytesReader triggers
// and 400 Bad Request for malformed payloads.
func bindJSON(c *gin.Context, dst any, badReqMsg string) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		if middleware.IsMaxBytesError(err) {
			resp.Error(c, http.StatusRequestEntityTooLarge, resp.CodeInvalidInput, "Request payload too large")
			return false
		}
		resp.BadRequest(c, resp.CodeInvalidInput, badReqMsg)
		return false
	}
	return true
}

// requireAdminActor provides defense-in-depth enforcement that the current caller is a full administrator
// (is_admin=true, not merely is_staff=true) on privileged Operator Console endpoints.
func requireAdminActor(c *gin.Context) (*model.User, bool) {
	u := middleware.CurrentUser(c)
	if u == nil || !u.IsAdmin {
		resp.Forbidden(c, "Administrator privileges required")
		return nil, false
	}
	return u, true
}

func parseIDParam(c *gin.Context, name string) (int64, bool) {
	raw := strings.TrimSpace(c.Param(name))
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid "+name)
		return 0, false
	}
	return id, true
}

func parseUint64Param(c *gin.Context, name string) (uint64, bool) {
	raw := strings.TrimSpace(c.Param(name))
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id == 0 {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid "+name)
		return 0, false
	}
	return id, true
}

func parsePageArgs(c *gin.Context, defaultPerPage int) (int, int) {
	page, perPage, _ := parsePageArgsWithLimit(c, defaultPerPage, database.DefaultMaxPerPage, false)
	return page, perPage
}

func parseAdminPageArgs(c *gin.Context, defaultPerPage int) (int, int, bool) {
	return parsePageArgsWithLimit(c, defaultPerPage, database.AdminMaxPerPage, true)
}

func parsePageArgsWithLimit(c *gin.Context, defaultPerPage, maxPerPage int, allowAll bool) (int, int, bool) {
	if defaultPerPage <= 0 {
		defaultPerPage = database.DefaultPerPage
	}
	if maxPerPage <= 0 {
		maxPerPage = database.DefaultMaxPerPage
	}
	page := 1
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			page = n
		}
	}
	perPage := defaultPerPage
	all := false
	if raw := strings.ToLower(strings.TrimSpace(c.Query("per_page"))); raw != "" {
		if allowAll && (raw == "all" || raw == "0") {
			all = true
			page = 1
			perPage = maxPerPage
		} else if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			perPage = n
		}
	}
	if perPage > maxPerPage {
		perPage = maxPerPage
	}
	return page, perPage, all
}

func effectivePerPage(perPage int, all bool, total int64) int {
	if all && total > 0 && total < int64(perPage) {
		return int(total)
	}
	return perPage
}

func dedupeInt64s(in []int64) []int64 {
	if len(in) <= 1 {
		return in
	}
	seen := make(map[int64]struct{}, len(in))
	out := make([]int64, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func forEachIDChunk(ids []int64, chunkSize int, fn func(chunk []int64)) {
	uniq := dedupeInt64s(ids)
	if len(uniq) == 0 {
		return
	}
	if chunkSize <= 0 {
		chunkSize = 500
	}
	for i := 0; i < len(uniq); i += chunkSize {
		end := i + chunkSize
		if end > len(uniq) {
			end = len(uniq)
		}
		fn(uniq[i:end])
	}
}

func parseOptionalIntQuery(c *gin.Context, key string) (*int, bool) {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return nil, true
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid query parameter: "+key)
		return nil, false
	}
	return &v, true
}

func parseOptionalInt64Query(c *gin.Context, key string) (*int64, bool) {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return nil, true
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		resp.BadRequest(c, resp.CodeInvalidInput, "Invalid query parameter: "+key)
		return nil, false
	}
	return &v, true
}

func parseFlexibleDateUnix(raw string, endOfDay bool) (*int64, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, true
	}
	if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return &n, true
	}
	if t, err := time.Parse("2006-01-02", trimmed); err == nil {
		if endOfDay {
			t = t.Add(24*time.Hour - time.Second)
		}
		u := t.Unix()
		return &u, true
	}
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		u := t.Unix()
		return &u, true
	}
	return nil, false
}

func isHTTPSRequest(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	if xfProto := strings.ToLower(firstCSVToken(c.GetHeader("X-Forwarded-Proto"))); xfProto != "" {
		return xfProto == "https"
	}
	if fwdProto, _ := parseForwardedHeader(c.GetHeader("Forwarded")); fwdProto != "" {
		return fwdProto == "https"
	}
	return c.Request.TLS != nil
}

func setSessionCookie(c *gin.Context, cfg *config.Config, token string, expiresAt int64) {
	if cfg == nil {
		cfg = config.Default()
	}
	name := strings.TrimSpace(cfg.Auth.CookieName)
	if name == "" {
		name = "sid"
	}
	maxAge := int(expiresAt - time.Now().Unix())
	if maxAge <= 0 {
		maxAge = cfg.Auth.AccessTTLSec
		if maxAge <= 0 {
			maxAge = 86400
		}
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   isHTTPSRequest(c),
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(c *gin.Context, cfg *config.Config) {
	if cfg == nil {
		cfg = config.Default()
	}
	name := strings.TrimSpace(cfg.Auth.CookieName)
	if name == "" {
		name = "sid"
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   isHTTPSRequest(c),
		SameSite: http.SameSiteLaxMode,
	})
}

func resolveSubscribeURL(ctx context.Context, settings *service.SettingService, cfg *config.Config, c *gin.Context, token string) string {
	if settings != nil {
		if u := settings.SubscribeURL(ctx, token); strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			return u
		}
	}
	subPrefix := "/feed"
	if cfg != nil && strings.TrimSpace(cfg.Routes.SubPrefix) != "" {
		subPrefix = strings.TrimRight(cfg.Routes.SubPrefix, "/")
	}
	origin := buildRequestOrigin(c)
	if settings != nil && settings.GetBool(ctx, "force_https", false) {
		origin = strings.TrimRight(service.UpgradeURLToHTTPS(origin), "/")
	}
	if origin != "" {
		return origin + subPrefix + "/" + token
	}
	return subPrefix + "/" + token
}

func resolvePanelOrigin(ctx context.Context, settings *service.SettingService, c *gin.Context) string {
	forceHTTPS := settings != nil && settings.GetBool(ctx, "force_https", false)
	origin := ""
	if settings != nil {
		origin = strings.TrimRight(strings.TrimSpace(settings.GetString(ctx, "app_url", "")), "/")
	}
	if origin == "" {
		origin = buildRequestOrigin(c)
	}
	if forceHTTPS {
		origin = strings.TrimRight(service.UpgradeURLToHTTPS(origin), "/")
	}
	return origin
}

func firstCSVToken(raw string) string {
	for _, part := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(part); t != "" {
			return t
		}
	}
	return ""
}

// parseForwardedHeader extracts the first RFC 7239 Forwarded entry's proto and host parameters.
func parseForwardedHeader(raw string) (proto, host string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	first := raw
	inQuotes := false
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '"':
			if i == 0 || raw[i-1] != '\\' {
				inQuotes = !inQuotes
			}
		case ',':
			if !inQuotes {
				first = raw[:i]
				i = len(raw)
			}
		}
	}
	start := 0
	inQuotes = false
	for i := 0; i <= len(first); i++ {
		if i < len(first) && first[i] == '"' && (i == 0 || first[i-1] != '\\') {
			inQuotes = !inQuotes
			continue
		}
		if i == len(first) || (first[i] == ';' && !inQuotes) {
			param := strings.TrimSpace(first[start:i])
			start = i + 1
			eq := strings.IndexByte(param, '=')
			if eq <= 0 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(param[:eq]))
			v := strings.TrimSpace(param[eq+1:])
			if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
				v = strings.ReplaceAll(v[1:len(v)-1], `\"`, `"`)
			}
			v = strings.TrimSpace(v)
			switch k {
			case "proto":
				if proto == "" {
					proto = strings.ToLower(v)
				}
			case "host":
				if host == "" {
					host = v
				}
			}
		}
	}
	return proto, host
}

func isValidPort(p string) bool {
	if p == "" {
		return false
	}
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535
}

func isSafeHostToken(h string) bool {
	if h == "" {
		return false
	}
	for i := 0; i < len(h); i++ {
		b := h[i]
		if b <= 0x20 || b == '/' || b == '\\' || b == '@' || b == '?' || b == '#' || b == 0x7f {
			return false
		}
	}
	return true
}

func splitHostPortSafe(raw string) (host, port string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if strings.HasPrefix(raw, "[") {
		if h, p, err := net.SplitHostPort(raw); err == nil {
			return h, p
		}
		if strings.HasSuffix(raw, "]") {
			return raw[1 : len(raw)-1], ""
		}
		return raw, ""
	}
	if strings.Count(raw, ":") == 1 {
		if h, p, err := net.SplitHostPort(raw); err == nil {
			return h, p
		}
	}
	return raw, ""
}

func formatHostPort(host, port string) string {
	if port != "" {
		return net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}
	return host
}

func isDefaultSchemePort(scheme, port string) bool {
	return (scheme == "http" && port == "80") || (scheme == "https" && port == "443")
}

// buildRequestOrigin reconstructs the external request origin (scheme://host[:port]),
// checking X-Forwarded-Proto, X-Forwarded-Host, RFC 7239 Forwarded, X-Forwarded-Port,
// and c.Request.Host while safely handling IPv6 bracketed hosts and custom ports.
func buildRequestOrigin(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	fwdProto, fwdHost := parseForwardedHeader(c.GetHeader("Forwarded"))

	scheme := "http"
	xfProto := strings.ToLower(firstCSVToken(c.GetHeader("X-Forwarded-Proto")))
	switch {
	case xfProto == "https" || xfProto == "http":
		scheme = xfProto
	case fwdProto == "https" || fwdProto == "http":
		scheme = fwdProto
	case c.Request.TLS != nil:
		scheme = "https"
	}

	rawHost := firstCSVToken(c.GetHeader("X-Forwarded-Host"))
	if !isSafeHostToken(rawHost) {
		rawHost = ""
	}
	if rawHost == "" && isSafeHostToken(fwdHost) {
		rawHost = fwdHost
	}
	if rawHost == "" {
		rawHost = strings.TrimSpace(c.Request.Host)
	}
	if !isSafeHostToken(rawHost) {
		return ""
	}

	host, port := splitHostPortSafe(rawHost)
	if host == "" {
		return ""
	}

	if port == "" {
		candidatePort := firstCSVToken(c.GetHeader("X-Forwarded-Port"))
		if !isValidPort(candidatePort) && fwdHost != "" {
			_, fp := splitHostPortSafe(fwdHost)
			if isValidPort(fp) {
				candidatePort = fp
			}
		}
		if isValidPort(candidatePort) && !isDefaultSchemePort(scheme, candidatePort) {
			port = candidatePort
		}
	}

	return scheme + "://" + formatHostPort(host, port)
}

func emptyStrNil(s string) *string {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return &t
}

func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func derefFloat64(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func int64PtrOrNil(v int64) *int64 {
	if v == 0 {
		return nil
	}
	return &v
}

// wirePlanDTO aligns 100% with BOTH frontend PlanDTO / ConsolePlanDTO (`transfer_enable`, `sort`, `active_users_count`)
// AND API_SPEC.md (`transfer_gb`).
type wirePlanDTO struct {
	ID                 int64            `json:"id"`
	GroupID            int64            `json:"group_id"`
	Name               string           `json:"name"`
	Content            *string          `json:"content"`
	TransferEnable     int64            `json:"transfer_enable"`
	TransferGB         int64            `json:"transfer_gb"`
	SpeedLimit         *int             `json:"speed_limit"`
	DeviceLimit        *int             `json:"device_limit"`
	CapacityLimit      *int             `json:"capacity_limit"`
	RemainingCapacity  *int             `json:"remaining_capacity"`
	ActiveUsersCount   int64            `json:"active_users_count"`
	UsersCount         int64            `json:"users_count"`
	SoldOut            bool             `json:"sold_out"`
	Tags               []string         `json:"tags"`
	Show               bool             `json:"show"`
	Sell               bool             `json:"sell"`
	Renew              bool             `json:"renew"`
	Sort               int              `json:"sort"`
	ResetTrafficMethod *int             `json:"reset_traffic_method"`
	Prices             map[string]int64 `json:"prices"`
	CreatedAt          int64            `json:"created_at"`
	UpdatedAt          int64            `json:"updated_at"`
}

func toWirePlanDTO(p service.PlanDTO, useRawContent bool) wirePlanDTO {
	contentStr := p.Content
	if useRawContent {
		contentStr = p.RawContent
	}
	var contentPtr *string
	if contentStr != "" {
		c := contentStr
		contentPtr = &c
	}
	tags := p.Tags
	if tags == nil {
		tags = []string{}
	}
	prices := p.Prices
	if prices == nil {
		prices = map[string]int64{}
	}
	return wirePlanDTO{
		ID:                 p.ID,
		GroupID:            derefInt64(p.GroupID),
		Name:               p.Name,
		Content:            contentPtr,
		TransferEnable:     p.TransferGB,
		TransferGB:         p.TransferGB,
		SpeedLimit:         p.SpeedLimit,
		DeviceLimit:        p.DeviceLimit,
		CapacityLimit:      p.CapacityLimit,
		RemainingCapacity:  p.RemainingCapacity,
		ActiveUsersCount:   p.ActiveUsersCount,
		UsersCount:         p.UsersCount,
		SoldOut:            p.SoldOut,
		Tags:               tags,
		Show:               p.Show,
		Sell:               p.Sell,
		Renew:              p.Renew,
		Sort:               derefInt(p.Sort),
		ResetTrafficMethod: p.ResetTrafficMethod,
		Prices:             prices,
		CreatedAt:          p.CreatedAt,
		UpdatedAt:          p.UpdatedAt,
	}
}

func toWirePlanDTOs(list []service.PlanDTO, useRawContent bool) []wirePlanDTO {
	out := make([]wirePlanDTO, 0, len(list))
	for _, p := range list {
		out = append(out, toWirePlanDTO(p, useRawContent))
	}
	return out
}

// wirePortalGatewayDTO matches frontend PortalGatewayDTO 1:1.
type wirePortalGatewayDTO struct {
	ID                 int64   `json:"id"`
	Name               string  `json:"name"`
	Driver             string  `json:"driver"`
	Icon               *string `json:"icon"`
	HandlingFeeFixed   int64   `json:"handling_fee_fixed"`
	HandlingFeePercent float64 `json:"handling_fee_percent"`
}

func toWirePortalGatewayDTO(g payment.GatewayPublicDTO) wirePortalGatewayDTO {
	return wirePortalGatewayDTO{
		ID:                 g.ID,
		Name:               g.Name,
		Driver:             g.Driver,
		Icon:               g.Icon,
		HandlingFeeFixed:   derefInt64(g.HandlingFeeFixed),
		HandlingFeePercent: derefFloat64(g.HandlingFeePercent),
	}
}

// wireConsoleGatewayDTO matches frontend ConsoleGatewayDTO 1:1.
type wireConsoleGatewayDTO struct {
	ID                 int64          `json:"id"`
	UUID               string         `json:"uuid"`
	Name               string         `json:"name"`
	Driver             string         `json:"driver"`
	Icon               *string        `json:"icon"`
	NotifyDomain       *string        `json:"notify_domain"`
	NotifyURL          string         `json:"notify_url"`
	HandlingFeeFixed   int64          `json:"handling_fee_fixed"`
	HandlingFeePercent float64        `json:"handling_fee_percent"`
	Enable             bool           `json:"enable"`
	Sort               int            `json:"sort"`
	Config             map[string]any `json:"config"`
	CreatedAt          int64          `json:"created_at"`
	UpdatedAt          int64          `json:"updated_at"`
}

func toWireConsoleGatewayDTO(g payment.GatewayAdminDTO) wireConsoleGatewayDTO {
	cfg := g.Config
	if cfg == nil {
		cfg = map[string]any{}
	}
	return wireConsoleGatewayDTO{
		ID:                 g.ID,
		UUID:               g.UUID,
		Name:               g.Name,
		Driver:             g.Driver,
		Icon:               g.Icon,
		NotifyDomain:       g.NotifyDomain,
		NotifyURL:          g.NotifyURL,
		HandlingFeeFixed:   derefInt64(g.HandlingFeeFixed),
		HandlingFeePercent: derefFloat64(g.HandlingFeePercent),
		Enable:             g.Enable,
		Sort:               derefInt(g.Sort),
		Config:             cfg,
		CreatedAt:          g.CreatedAt,
		UpdatedAt:          g.UpdatedAt,
	}
}

// flexInt64 unmarshals either a JSON number or a numeric JSON string into int64.
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = 0
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		if strings.TrimSpace(s) == "" {
			*f = 0
			return nil
		}
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return err
		}
		*f = flexInt64(n)
		return nil
	}
	var n int64
	if err := json.Unmarshal(data, &n); err != nil {
		var fl float64
		if err2 := json.Unmarshal(data, &fl); err2 != nil {
			return err
		}
		n = int64(fl)
	}
	*f = flexInt64(n)
	return nil
}

// flexString unmarshals either a JSON string or JSON number into a string.
type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	var num json.Number
	if err := json.Unmarshal(data, &num); err == nil {
		*f = flexString(num.String())
		return nil
	}
	*f = flexString(trimmed)
	return nil
}

// flexIDSlice unmarshals an array of either integers or strings into []string (for StringIDSlice).
type flexIDSlice []string

func (f *flexIDSlice) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = nil
		return nil
	}
	var raw []any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		switch v := item.(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				out = append(out, s)
			}
		case float64:
			out = append(out, strconv.FormatInt(int64(v), 10))
		case json.Number:
			out = append(out, v.String())
		default:
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
				out = append(out, s)
			}
		}
	}
	*f = out
	return nil
}

func parsePlanPriceMap(raw map[string]any) map[string]int64 {
	out := make(map[string]int64, len(raw))
	for k, v := range raw {
		if v == nil {
			continue
		}
		norm := model.NormalizePeriodKey(k)
		if norm == "" {
			continue
		}
		switch typed := v.(type) {
		case float64:
			if typed >= 0 {
				out[norm] = int64(typed)
			}
		case int64:
			if typed >= 0 {
				out[norm] = typed
			}
		case json.Number:
			if n, err := typed.Int64(); err == nil && n >= 0 {
				out[norm] = n
			}
		case string:
			if strings.TrimSpace(typed) != "" {
				if n, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64); err == nil && n >= 0 {
					out[norm] = n
				}
			}
		}
	}
	return out
}

func parseRateTimeRangesPayload(raw json.RawMessage) model.RateTimeRanges {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var items []struct {
		Start      string   `json:"start"`
		End        string   `json:"end"`
		Rate       *float64 `json:"rate"`
		StartTime  string   `json:"start_time"`
		EndTime    string   `json:"end_time"`
		Multiplier *float64 `json:"multiplier"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	out := make(model.RateTimeRanges, 0, len(items))
	for _, it := range items {
		start := strings.TrimSpace(it.StartTime)
		if start == "" {
			start = strings.TrimSpace(it.Start)
		}
		end := strings.TrimSpace(it.EndTime)
		if end == "" {
			end = strings.TrimSpace(it.End)
		}
		rate := 1.0
		if it.Multiplier != nil {
			rate = *it.Multiplier
		} else if it.Rate != nil {
			rate = *it.Rate
		}
		if start != "" && end != "" {
			out = append(out, model.RateTimeRange{
				Start: start,
				End:   end,
				Rate:  rate,
			})
		}
	}
	return out
}

type wireDynamicRateRule struct {
	StartTime  string  `json:"start_time"`
	EndTime    string  `json:"end_time"`
	Multiplier float64 `json:"multiplier"`
}

func toWireRateTimeRanges(ranges model.RateTimeRanges) []wireDynamicRateRule {
	if len(ranges) == 0 {
		return []wireDynamicRateRule{}
	}
	out := make([]wireDynamicRateRule, 0, len(ranges))
	for _, r := range ranges {
		out = append(out, wireDynamicRateRule{
			StartTime:  r.Start,
			EndTime:    r.End,
			Multiplier: r.Rate,
		})
	}
	return out
}

func normalizeBridgeChannelName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yabox_edge_http", "native_http":
		return "native_http"
	case "yabox_edge_ws", "native_ws":
		return "native_ws"
	case "legacy_v1_uniproxy", "legacy_v1_tidalab", "legacy_v1":
		return "legacy_v1"
	case "legacy_v2_server", "legacy_v2":
		return "legacy_v2"
	case "legacy_ws":
		return "legacy_ws"
	default:
		return "idle"
	}
}

func mapProtocolFilter(p string) string {
	return protocol.NormalizeProtocol(p)
}
