package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"yabox/internal/model"
)

func (e *testEnv) doJSONWithHeaders(method, path, token string, payload any, host string, headers map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	e.t.Helper()
	var reqBody *bytes.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			e.t.Fatalf("marshal payload: %v", err)
		}
		reqBody = bytes.NewReader(b)
	} else {
		reqBody = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reqBody)
	if host != "" {
		req.Host = host
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set(e.cfg.Auth.HeaderName, token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)

	var decoded map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &decoded)
	return w, decoded
}

func TestHTTPImpersonateHandoffMagicLinkPreserveCustomPort(t *testing.T) {
	env := newFullTestEnv(t, nil)
	ctx := context.Background()
	adminTok := env.createAdmin("admin@yamatu.xyz", "AdminPass123!")

	// Seed a regular target user.
	wReg, bodyReg := env.doJSON(http.MethodPost, env.cfg.Routes.APIPrefix+"/session/signup", "", map[string]any{
		"email":    "customer@yamatu.xyz",
		"password": "UserPass123!",
	})
	mustOK(t, wReg, bodyReg, "signup customer")
	userTok := mustMap(t, bodyReg["data"])["access_token"].(string)

	var customer model.User
	if err := env.db.Where("email = ?", "customer@yamatu.xyz").First(&customer).Error; err != nil {
		t.Fatalf("load customer: %v", err)
	}

	// Configure app_url with custom port :7001.
	if err := env.services.Setting.SaveBatch(ctx, map[string]any{
		"app_url":                     "https://v5.yamatu.xyz:7001",
		"login_with_mail_link_enable": true,
	}); err != nil {
		t.Fatalf("set app_url: %v", err)
	}

	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix

	// 1. Admin impersonates customer while Nginx stripped :7001 from Host header!
	wImp, bodyImp := env.doJSONWithHeaders(
		http.MethodPost,
		fmt.Sprintf("%s/users/%d/impersonate", console, customer.ID),
		adminTok,
		nil,
		"v5.yamatu.xyz",
		map[string]string{"X-Forwarded-Proto": "https"},
	)
	mustOK(t, wImp, bodyImp, "impersonate with app_url :7001")
	impURL := mustMap(t, bodyImp["data"])["url"].(string)
	if !strings.HasPrefix(impURL, "https://v5.yamatu.xyz:7001/auth/exchange?") {
		t.Fatalf("Impersonate dropped :7001 port: got %q", impURL)
	}
	parsedImp, err := url.Parse(impURL)
	if err != nil {
		t.Fatalf("parse impURL: %v", err)
	}
	if parsedImp.Query().Get("redirect") != "/dashboard" {
		t.Fatalf("expected redirect=/dashboard, got %q", parsedImp.Query().Get("redirect"))
	}
	code := parsedImp.Query().Get("code")
	if code == "" {
		t.Fatalf("expected non-empty exchange code in %q", impURL)
	}

	// Clicking the link hits GET {api}/session/exchange?code=... -> succeeds!
	wEx, bodyEx := env.doJSON(http.MethodGet, api+"/session/exchange?code="+url.QueryEscape(code), "", nil)
	mustOK(t, wEx, bodyEx, "exchange impersonate token")

	// 2. User handoff endpoints (/session/handoff and /me/handoff) preserve :7001 even with stripped Host!
	for _, ep := range []string{api + "/session/handoff", api + "/me/handoff"} {
		wH, bodyH := env.doJSONWithHeaders(
			http.MethodPost,
			ep,
			userTok,
			map[string]any{"redirect": "/dashboard"},
			"v5.yamatu.xyz",
			map[string]string{"X-Forwarded-Proto": "https"},
		)
		mustOK(t, wH, bodyH, "handoff "+ep)
		hURL := mustMap(t, bodyH["data"])["url"].(string)
		if !strings.HasPrefix(hURL, "https://v5.yamatu.xyz:7001/auth/exchange?") {
			t.Fatalf("%s dropped :7001 port: got %q", ep, hURL)
		}
	}

	// 3. Magic-link endpoint succeeds cleanly with app_url :7001.
	wML, bodyML := env.doJSONWithHeaders(
		http.MethodPost,
		api+"/session/magic-link",
		"",
		map[string]any{"email": "customer@yamatu.xyz", "redirect": "/dashboard"},
		"v5.yamatu.xyz",
		map[string]string{"X-Forwarded-Proto": "https"},
	)
	mustOK(t, wML, bodyML, "magic-link with app_url :7001")

	// 4. With EMPTY app_url, fallback buildRequestOrigin uses X-Forwarded-Port: 7001 to preserve :7001!
	if err := env.services.Setting.Set(ctx, "app_url", ""); err != nil {
		t.Fatalf("clear app_url: %v", err)
	}
	wFB, bodyFB := env.doJSONWithHeaders(
		http.MethodPost,
		fmt.Sprintf("%s/users/%d/impersonate", console, customer.ID),
		adminTok,
		nil,
		"v5.yamatu.xyz",
		map[string]string{
			"X-Forwarded-Proto": "https",
			"X-Forwarded-Port":  "7001",
		},
	)
	mustOK(t, wFB, bodyFB, "impersonate fallback X-Forwarded-Port :7001")
	fbURL := mustMap(t, bodyFB["data"])["url"].(string)
	if !strings.HasPrefix(fbURL, "https://v5.yamatu.xyz:7001/auth/exchange?") {
		t.Fatalf("Impersonate fallback dropped :7001 port: got %q", fbURL)
	}
}

func TestHTTPListUsers283PaginationPerPage500AndAll(t *testing.T) {
	env := newFullTestEnv(t, nil)
	adminTok := env.createAdmin("admin283@yamatu.xyz", "AdminPass123!")

	// Seed a plan & server group so hydration runs across all 283 users.
	grp := model.ServerGroup{Name: "VIP"}
	if err := env.db.Create(&grp).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
	gb := int64(100)
	plan := model.Plan{Name: "Pro", GroupID: &grp.ID, TransferEnable: &gb, Sell: true, Show: true, Renew: true}
	if err := env.db.Create(&plan).Error; err != nil {
		t.Fatalf("seed plan: %v", err)
	}

	// Admin is user #1; add 282 more users -> exactly 283 total users!
	const targetTotal = 283
	batch := make([]model.User, 0, targetTotal-1)
	for i := 1; i < targetTotal; i++ {
		pid := plan.ID
		gid := grp.ID
		batch = append(batch, model.User{
			Email:          fmt.Sprintf("cust%03d@yamatu.xyz", i),
			Password:       "hash",
			UUID:           fmt.Sprintf("11111111-2222-4333-8444-%012d", i),
			Token:          fmt.Sprintf("%032x", i+100),
			PlanID:         &pid,
			GroupID:        &gid,
			TransferEnable: 10 << 30,
			Balance:        500,
		})
	}
	if err := env.db.CreateInBatches(&batch, 100).Error; err != nil {
		t.Fatalf("seed users: %v", err)
	}

	console := env.cfg.Routes.APIPrefix + env.cfg.Routes.ConsolePrefix

	// 1. per_page=20 across pages 1..15 -> all 283 distinct users, 0 duplicates, 0 skips!
	seen := make(map[int64]bool, targetTotal)
	for page := 1; page <= 15; page++ {
		w, body := env.doJSON(http.MethodGet, fmt.Sprintf("%s/users?page=%d&per_page=20", console, page), adminTok, nil)
		mustOK(t, w, body, fmt.Sprintf("list users page %d", page))

		meta := mustMap(t, body["meta"])
		if int(meta["total"].(float64)) != targetTotal {
			t.Fatalf("page %d meta.total = %v, want %d", page, meta["total"], targetTotal)
		}
		if int(meta["total_pages"].(float64)) != 15 {
			t.Fatalf("page %d meta.total_pages = %v, want 15", page, meta["total_pages"])
		}
		if int(meta["per_page"].(float64)) != 20 {
			t.Fatalf("page %d meta.per_page = %v, want 20", page, meta["per_page"])
		}
		rows := body["data"].([]any)
		wantLen := 20
		if page == 15 {
			wantLen = 3
		}
		if len(rows) != wantLen {
			t.Fatalf("page %d len(data) = %d, want %d", page, len(rows), wantLen)
		}
		for _, raw := range rows {
			u := mustMap(t, raw)
			id := int64(u["id"].(float64))
			if seen[id] {
				t.Fatalf("duplicate user id %d on page %d", id, page)
			}
			seen[id] = true
		}
	}
	if len(seen) != targetTotal {
		t.Fatalf("collected %d distinct users across 15 pages, want %d", len(seen), targetTotal)
	}

	// 2. per_page=500 returns ALL 283 users in one response!
	w500, body500 := env.doJSON(http.MethodGet, console+"/users?page=1&per_page=500", adminTok, nil)
	mustOK(t, w500, body500, "list users per_page=500")
	rows500 := body500["data"].([]any)
	meta500 := mustMap(t, body500["meta"])
	if len(rows500) != targetTotal || int(meta500["total"].(float64)) != targetTotal || int(meta500["total_pages"].(float64)) != 1 {
		t.Fatalf("per_page=500 got len=%d meta=%+v, want %d rows & 1 page", len(rows500), meta500, targetTotal)
	}

	// 3. per_page=all returns ALL 283 users with page=1, total_pages=1, per_page=283!
	wAll, bodyAll := env.doJSON(http.MethodGet, console+"/users?page=3&per_page=all", adminTok, nil)
	mustOK(t, wAll, bodyAll, "list users per_page=all")
	rowsAll := bodyAll["data"].([]any)
	metaAll := mustMap(t, bodyAll["meta"])
	if len(rowsAll) != targetTotal ||
		int(metaAll["page"].(float64)) != 1 ||
		int(metaAll["total"].(float64)) != targetTotal ||
		int(metaAll["total_pages"].(float64)) != 1 ||
		int(metaAll["per_page"].(float64)) != targetTotal {
		t.Fatalf("per_page=all got len=%d meta=%+v", len(rowsAll), metaAll)
	}

	// 4. Verify other console paginated lists accept per_page=500 & per_page=all cleanly.
	for _, ep := range []string{
		console + "/orders?per_page=500",
		console + "/orders?per_page=all",
		console + "/ops/traffic-resets?per_page=500",
		console + "/ops/traffic-resets?per_page=all",
		console + "/cards/codes?per_page=500",
		console + "/cards/codes?per_page=all",
		console + "/cards/usages?per_page=500",
		console + "/cards/usages?per_page=all",
	} {
		w, body := env.doJSON(http.MethodGet, ep, adminTok, nil)
		mustOK(t, w, body, "GET "+ep)
	}
}
