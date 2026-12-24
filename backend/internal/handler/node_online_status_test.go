package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIntegration_NodeOnlineStatusEndToEndV2bXConsoleAndPortal(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := env.cfg.ConsoleAPIPrefix()
	nodePrefix := env.cfg.Routes.NodePrefix

	const serverToken = "v2bx-online-test-token-456"
	if err := env.services.Setting.SaveBatch(context.Background(), map[string]any{
		"server_token":         serverToken,
		"server_pull_interval": 60,
		"server_push_interval": 60,
	}); err != nil {
		t.Fatalf("SaveBatch settings: %v", err)
	}

	clock := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	env.serverSvc.SetClock(func() time.Time { return clock })

	adminTok := env.createAdmin("ops@cloudmesh.example", "AdminPass!1234")

	// Provision group, plan, host machine, and 4 nodes:
	//   1. Hysteria node (will be polled using node_type=hysteria2 alias, ZERO /push!)
	//   2. Child relay node pointing to Hysteria parent via parent_id
	//   3. Shadowsocks node (will be polled using node_type=ss alias)
	//   4. VMess node (will be polled using node_type=v2ray alias)
	w, body := env.doJSON(http.MethodPost, console+"/groups", adminTok, map[string]any{"name": "Default Group"})
	mustOK(t, w, body, "create group")
	groupID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/hosts", adminTok, map[string]any{
		"name":      "JP-Edge-Host",
		"is_active": true,
	})
	mustOK(t, w, body, "create host")
	hostID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/nodes", adminTok, map[string]any{
		"type":              "hysteria",
		"name":              "JP Hy2 Primary",
		"host":              "hy2.edge.example",
		"port":              "8443",
		"server_port":       8443,
		"machine_id":        hostID,
		"group_ids":         []int64{groupID},
		"rate":              1.0,
		"show":              true,
		"enabled":           true,
		"protocol_settings": map[string]any{"version": 2},
	})
	mustOK(t, w, body, "create hy2 node")
	hy2ID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/nodes", adminTok, map[string]any{
		"type":              "hysteria",
		"name":              "JP Hy2 Relay Child",
		"host":              "relay.edge.example",
		"port":              "9443",
		"server_port":       9443,
		"parent_id":         hy2ID,
		"group_ids":         []int64{groupID},
		"rate":              1.0,
		"show":              true,
		"enabled":           true,
		"protocol_settings": map[string]any{"version": 2},
	})
	mustOK(t, w, body, "create child node")
	childID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/nodes", adminTok, map[string]any{
		"type":              "shadowsocks",
		"name":              "SG SS Node",
		"host":              "ss.edge.example",
		"port":              "8388",
		"server_port":       8388,
		"group_ids":         []int64{groupID},
		"rate":              1.0,
		"show":              true,
		"enabled":           true,
		"protocol_settings": map[string]any{"cipher": "aes-256-gcm"},
	})
	mustOK(t, w, body, "create ss node")
	ssID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/nodes", adminTok, map[string]any{
		"type":              "vmess",
		"name":              "US VMess Node",
		"host":              "vm.edge.example",
		"port":              "10086",
		"server_port":       10086,
		"group_ids":         []int64{groupID},
		"rate":              1.0,
		"show":              true,
		"enabled":           true,
		"protocol_settings": map[string]any{"tls": 0, "network": "tcp"},
	})
	mustOK(t, w, body, "create vmess node")
	vmessID := int64(mustMap(t, body["data"])["id"].(float64))

	// Create Plan & User assigned to groupID so Portal /me/endpoints lists all 4 nodes.
	w, body = env.doJSON(http.MethodPost, console+"/plans", adminTok, map[string]any{
		"group_id":        groupID,
		"name":            "Standard",
		"transfer_enable": 100,
		"show":            true,
		"sell":            true,
		"renew":           true,
		"prices":          map[string]any{"monthly": 1000},
	})
	mustOK(t, w, body, "create plan")
	planID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, api+"/session/signup", "", map[string]any{
		"email":    "viewer@example.com",
		"password": "ViewerPassword!123",
	})
	mustOK(t, w, body, "signup user")
	userTok := mustMap(t, body["data"])["access_token"].(string)

	w, body = env.doJSON(http.MethodPost, console+"/orders/assign", adminTok, map[string]any{
		"email":        "viewer@example.com",
		"plan_id":      planID,
		"period":       "monthly",
		"total_amount": 0,
	})
	mustOK(t, w, body, "assign plan to user")
	tradeNo := mustMap(t, body["data"])["trade_no"].(string)

	w, body = env.doJSON(http.MethodPost, console+"/orders/"+tradeNo+"/mark-paid", adminTok, map[string]any{
		"callback_no": "test-manual-paid",
	})
	mustOK(t, w, body, "mark assigned order paid")

	findNode := func(items []any, id int64) map[string]any {
		t.Helper()
		for _, raw := range items {
			m := mustMap(t, raw)
			if int64(m["id"].(float64)) == id {
				return m
			}
		}
		t.Fatalf("node %d not found in response", id)
		return nil
	}

	// -------------------------------------------------------------------------
	// Baseline: All nodes start OFFLINE; capture Portal /me/endpoints ETag while offline!
	// -------------------------------------------------------------------------
	epOfflineW := env.doRaw(http.MethodGet, api+"/me/endpoints", map[string]string{
		env.cfg.Auth.HeaderName: userTok,
	})
	if epOfflineW.Code != http.StatusOK {
		t.Fatalf("GET /me/endpoints offline baseline failed: %d %s", epOfflineW.Code, epOfflineW.Body.String())
	}
	if !strings.Contains(epOfflineW.Header().Get("Cache-Control"), "no-cache") {
		t.Fatalf("expected Cache-Control to enforce no-cache revalidation, got %q", epOfflineW.Header().Get("Cache-Control"))
	}
	offlineETag := epOfflineW.Header().Get("ETag")
	if offlineETag == "" {
		t.Fatalf("missing ETag on /me/endpoints")
	}
	var epOfflineBody map[string]any
	_ = json.Unmarshal(epOfflineW.Body.Bytes(), &epOfflineBody)
	for _, id := range []int64{hy2ID, childID, ssID, vmessID} {
		ep := findNode(epOfflineBody["data"].([]any), id)
		if ep["is_online"] != false {
			t.Fatalf("expected node %d initially offline in portal, got %+v", id, ep)
		}
	}

	// Matching ETag while still offline returns 304 Not Modified.
	epStillOffline := env.doRaw(http.MethodGet, api+"/me/endpoints", map[string]string{
		env.cfg.Auth.HeaderName: userTok,
		"If-None-Match":         offlineETag,
	})
	if epStillOffline.Code != http.StatusNotModified {
		t.Fatalf("expected 304 while unchanged offline, got %d", epStillOffline.Code)
	}

	// -------------------------------------------------------------------------
	// Scenario 1 & 2: Idle V2bX node calling ONLY /config + /user (incl. 304!) + /status
	// with ZERO /push, using node_type aliases (hysteria2, ss, v2ray)!
	// -------------------------------------------------------------------------
	hy2QS := fmt.Sprintf("?node_id=%d&node_type=hysteria2&token=%s", hy2ID, serverToken)
	wCfg := env.doRaw(http.MethodGet, nodePrefix+"/api/v1/server/UniProxy/config"+hy2QS, nil)
	if wCfg.Code != http.StatusOK {
		t.Fatalf("V2bX hysteria2 /config failed: %d %s", wCfg.Code, wCfg.Body.String())
	}
	cfgETag := wCfg.Header().Get("ETag")

	wUser := env.doRaw(http.MethodGet, nodePrefix+"/api/v1/server/UniProxy/user"+hy2QS, nil)
	if wUser.Code != http.StatusOK {
		t.Fatalf("V2bX hysteria2 /user failed: %d %s", wUser.Code, wUser.Body.String())
	}
	userETag := wUser.Header().Get("ETag")

	// Advance clock by 250s (nearly past 300s), then send ETag 304 polls ONLY!
	// TouchNode MUST run BEFORE 304 so heartbeat refreshes to T+250s!
	clock = clock.Add(250 * time.Second)
	wCfg304 := env.doRaw(http.MethodGet, nodePrefix+"/api/v1/server/UniProxy/config"+hy2QS, map[string]string{
		"If-None-Match": cfgETag,
	})
	if wCfg304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 on V2bX /config, got %d", wCfg304.Code)
	}
	wUser304 := env.doRaw(http.MethodGet, nodePrefix+"/api/v1/server/UniProxy/user"+hy2QS, map[string]string{
		"If-None-Match": userETag,
	})
	if wUser304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 on V2bX /user, got %d", wUser304.Code)
	}

	// Send V2bX /status (no /push!)
	statusReq := httptest.NewRequest(
		http.MethodPost,
		nodePrefix+"/api/v1/server/UniProxy/status"+hy2QS,
		strings.NewReader(`{"cpu":14.2,"mem":{"total":4096,"used":1024},"swap":{"total":0,"used":0},"disk":{"total":50000,"used":10000}}`),
	)
	statusReq.Header.Set("Content-Type", "application/json")
	wStatus := httptest.NewRecorder()
	env.router.ServeHTTP(wStatus, statusReq)
	if wStatus.Code != http.StatusOK {
		t.Fatalf("V2bX /status failed: %d %s", wStatus.Code, wStatus.Body.String())
	}

	// Poll shadowsocks node with alias node_type=ss and vmess node with alias node_type=v2ray.
	ssW := env.doRaw(http.MethodGet, fmt.Sprintf("%s/api/v1/server/UniProxy/config?node_id=%d&node_type=ss&token=%s", nodePrefix, ssID, serverToken), nil)
	if ssW.Code != http.StatusOK {
		t.Fatalf("node_type=ss alias failed: %d %s", ssW.Code, ssW.Body.String())
	}
	vmW := env.doRaw(http.MethodGet, fmt.Sprintf("%s/api/v1/server/UniProxy/config?node_id=%d&node_type=v2ray&token=%s", nodePrefix, vmessID, serverToken), nil)
	if vmW.Code != http.StatusOK {
		t.Fatalf("node_type=v2ray alias failed: %d %s", vmW.Code, vmW.Body.String())
	}

	// Advance another 100s (total T+350s since first 200 poll, but only 100s since 304/status poll!).
	// If 304 hadn't refreshed TouchNode, hy2 would be falsely expired here!
	clock = clock.Add(100 * time.Second)

	// -------------------------------------------------------------------------
	// Verify Console /nodes: ALL 4 nodes (idle hy2, child relay, ss alias, v2ray alias)
	// MUST report status=1, available_status=1, is_online=true!
	// -------------------------------------------------------------------------
	w, consoleNodesBody := env.doJSON(http.MethodGet, console+"/nodes", adminTok, nil)
	mustOK(t, w, consoleNodesBody, "console list nodes online")
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on console /nodes, got %q", w.Header().Get("Cache-Control"))
	}
	consoleNodes := consoleNodesBody["data"].([]any)
	for _, id := range []int64{hy2ID, childID, ssID, vmessID} {
		n := findNode(consoleNodes, id)
		if int(n["status"].(float64)) != 1 || int(n["available_status"].(float64)) != 1 || n["is_online"] != true {
			t.Fatalf("expected console node %d ONLINE (status=1, available_status=1, is_online=true), got %+v", id, n)
		}
		if n["last_check_at"] == nil {
			t.Fatalf("expected non-nil last_check_at on console node %d, got %+v", id, n)
		}
	}

	// Verify Console /hosts: Host bound to online V2bX hy2 node MUST report is_online=true!
	w, consoleHostsBody := env.doJSON(http.MethodGet, console+"/hosts", adminTok, nil)
	mustOK(t, w, consoleHostsBody, "console list hosts online")
	hostItem := findNode(consoleHostsBody["data"].([]any), hostID)
	if hostItem["is_online"] != true || hostItem["last_seen_at"] == nil {
		t.Fatalf("expected host %d with online V2bX node to report is_online=true, got %+v", hostID, hostItem)
	}

	// -------------------------------------------------------------------------
	// Scenario 3 & 4: Portal /me/endpoints MUST NOT return stale 304 for offlineETag!
	// It MUST return 200 OK with a NEW ETag and is_online=true for ALL 4 nodes (incl. child)!
	// -------------------------------------------------------------------------
	epOnlineW := env.doRaw(http.MethodGet, api+"/me/endpoints", map[string]string{
		env.cfg.Auth.HeaderName: userTok,
		"If-None-Match":         offlineETag,
	})
	if epOnlineW.Code != http.StatusOK {
		t.Fatalf("expected 200 OK (not stale 304!) after offline->online transition, got %d", epOnlineW.Code)
	}
	onlineETag := epOnlineW.Header().Get("ETag")
	if onlineETag == "" || onlineETag == offlineETag {
		t.Fatalf("expected new ETag on offline->online transition: old=%q new=%q", offlineETag, onlineETag)
	}
	var epOnlineBody map[string]any
	_ = json.Unmarshal(epOnlineW.Body.Bytes(), &epOnlineBody)
	for _, id := range []int64{hy2ID, childID, ssID, vmessID} {
		ep := findNode(epOnlineBody["data"].([]any), id)
		if ep["is_online"] != true {
			t.Fatalf("expected portal node %d is_online=true, got %+v", id, ep)
		}
	}

	// -------------------------------------------------------------------------
	// Scenario 5: Advance clock past freshWindow (300s) -> ALL nodes cleanly transition OFFLINE!
	// -------------------------------------------------------------------------
	clock = clock.Add(250 * time.Second) // 350s since last heartbeat (> 300s freshWindow)

	w, consoleExpiredBody := env.doJSON(http.MethodGet, console+"/nodes", adminTok, nil)
	mustOK(t, w, consoleExpiredBody, "console list nodes expired")
	for _, id := range []int64{hy2ID, childID, ssID, vmessID} {
		n := findNode(consoleExpiredBody["data"].([]any), id)
		if int(n["status"].(float64)) != 0 || int(n["available_status"].(float64)) != 0 || n["is_online"] != false {
			t.Fatalf("expected expired console node %d OFFLINE (status=0, is_online=false), got %+v", id, n)
		}
	}

	epExpiredW := env.doRaw(http.MethodGet, api+"/me/endpoints", map[string]string{
		env.cfg.Auth.HeaderName: userTok,
		"If-None-Match":         onlineETag,
	})
	if epExpiredW.Code != http.StatusOK {
		t.Fatalf("expected 200 OK (new ETag) after online->offline transition, got %d", epExpiredW.Code)
	}
	var epExpiredBody map[string]any
	_ = json.Unmarshal(epExpiredW.Body.Bytes(), &epExpiredBody)
	for _, id := range []int64{hy2ID, childID, ssID, vmessID} {
		ep := findNode(epExpiredBody["data"].([]any), id)
		if ep["is_online"] != false {
			t.Fatalf("expected expired portal node %d is_online=false, got %+v", id, ep)
		}
	}
}
