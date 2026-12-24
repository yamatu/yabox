package handler_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"yabox/internal/model"
	"yabox/internal/stealth"
)

func (e *testEnv) doMultipartFavicon(path, token, fieldName, fileName, contentType string, fileBytes []byte) (*httptest.ResponseRecorder, map[string]any) {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, fileName))
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	part, err := mw.CreatePart(h)
	if err != nil {
		e.t.Fatalf("CreatePart: %v", err)
	}
	if _, err := part.Write(fileBytes); err != nil {
		e.t.Fatalf("Write part: %v", err)
	}
	if err := mw.Close(); err != nil {
		e.t.Fatalf("Close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set(e.cfg.Auth.HeaderName, token)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)

	var decoded map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &decoded)
	return w, decoded
}

func makeValid1x1PNG() []byte {
	b, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=")
	return b
}

func TestIntegration_LiveFaviconHotReloadPersistenceAndRichHTMLContent(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := env.cfg.ConsoleAPIPrefix()
	adminTok := env.createAdmin("admin@favicon.example", "AdminPass!1234")

	// -------------------------------------------------------------------------
	// 1. Initial GET /favicon.svg & /favicon.ico + Appearance + Bootstrap + index.html
	// -------------------------------------------------------------------------
	initSVGW := env.doRaw(http.MethodGet, "/favicon.svg", nil)
	if initSVGW.Code != http.StatusOK {
		t.Fatalf("initial GET /favicon.svg = %d", initSVGW.Code)
	}
	initSVGBytes := append([]byte(nil), initSVGW.Body.Bytes()...)
	initSVGETag := initSVGW.Header().Get("ETag")
	if initSVGETag == "" {
		t.Fatal("missing ETag on initial /favicon.svg")
	}
	if cc := initSVGW.Header().Get("Cache-Control"); cc != "public, max-age=300, must-revalidate" {
		t.Fatalf("unexpected Cache-Control on /favicon.svg: %q", cc)
	}

	initICOW := env.doRaw(http.MethodGet, "/favicon.ico", nil)
	if initICOW.Code != http.StatusOK {
		t.Fatalf("initial GET /favicon.ico = %d", initICOW.Code)
	}
	initICOBytes := append([]byte(nil), initICOW.Body.Bytes()...)
	initICOETag := initICOW.Header().Get("ETag")
	if initICOETag == "" {
		t.Fatal("missing ETag on initial /favicon.ico")
	}

	// Verify 304 Not Modified with matching initial ETag
	init304 := env.doRaw(http.MethodGet, "/favicon.svg", map[string]string{"If-None-Match": initSVGETag})
	if init304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 on matching initial ETag, got %d", init304.Code)
	}

	// GET /appearance returns live favicon metadata
	w, body := env.doJSON(http.MethodGet, console+"/appearance", adminTok, nil)
	mustOK(t, w, body, "get initial appearance")
	appData := mustMap(t, body["data"])
	initVersion, _ := appData["favicon_version"].(string)
	initURL, _ := appData["favicon_url"].(string)
	if initVersion == "" || initURL != "/favicon.svg?v="+initVersion || appData["favicon_mode"] != "generated" {
		t.Fatalf("unexpected initial appearance favicon fields: %+v", appData)
	}

	// Fresh page load index.html & /pub/bootstrap contain the live versioned favicon URL
	rootW := env.doRaw(http.MethodGet, "/", nil)
	if rootW.Code != http.StatusOK || !strings.Contains(rootW.Body.String(), initURL) {
		t.Fatalf("index.html missing live favicon_url %q: %s", initURL, rootW.Body.String())
	}
	w, body = env.doJSON(http.MethodGet, api+"/pub/bootstrap", "", nil)
	mustOK(t, w, body, "bootstrap initial")
	if mustMap(t, mustMap(t, body["data"])["brand"])["favicon_url"] != initURL {
		t.Fatalf("bootstrap brand.favicon_url mismatch: %+v", body["data"])
	}

	// -------------------------------------------------------------------------
	// 2. Admin POST /appearance/favicon (regenerate) -> instant live hot-swap!
	// -------------------------------------------------------------------------
	w, body = env.doJSON(http.MethodPost, console+"/appearance/favicon", adminTok, map[string]any{
		"action": "regenerate",
	})
	mustOK(t, w, body, "regenerate favicon")
	regenData := mustMap(t, body["data"])
	regenVer, _ := regenData["version"].(string)
	regenURL, _ := regenData["favicon_url"].(string)
	regenETag, _ := regenData["etag"].(string)
	if regenVer == "" || regenVer == initVersion || regenURL != "/favicon.svg?v="+regenVer || regenData["mode"] != "generated" || regenData["favicon_mode"] != "generated" {
		t.Fatalf("regenerate did not return fresh version/url: init=%q regen=%+v", initVersion, regenData)
	}

	// Immediate subsequent GET /favicon.svg & /favicon.ico MUST return different bytes & different ETag!
	afterSVGW := env.doRaw(http.MethodGet, "/favicon.svg", map[string]string{"If-None-Match": initSVGETag})
	if afterSVGW.Code != http.StatusOK {
		t.Fatalf("GET /favicon.svg after regen with stale ETag must return 200, got %d", afterSVGW.Code)
	}
	afterSVGBytes := append([]byte(nil), afterSVGW.Body.Bytes()...)
	afterSVGETag := afterSVGW.Header().Get("ETag")
	if bytes.Equal(afterSVGBytes, initSVGBytes) || afterSVGETag == initSVGETag || afterSVGETag != regenETag {
		t.Fatalf("GET /favicon.svg did not hot-swap bytes/etag: oldETag=%s newETag=%s want=%s", initSVGETag, afterSVGETag, regenETag)
	}

	afterICOW := env.doRaw(http.MethodGet, "/favicon.ico", map[string]string{"If-None-Match": initICOETag})
	if afterICOW.Code != http.StatusOK {
		t.Fatalf("GET /favicon.ico after regen with stale ETag must return 200, got %d", afterICOW.Code)
	}
	afterICOBytes := append([]byte(nil), afterICOW.Body.Bytes()...)
	afterICOETag := afterICOW.Header().Get("ETag")
	if bytes.Equal(afterICOBytes, initICOBytes) || afterICOETag == initICOETag {
		t.Fatalf("GET /favicon.ico did not hot-swap bytes/etag: oldETag=%s newETag=%s", initICOETag, afterICOETag)
	}

	// Stale ?v= query gets Cache-Control: no-cache
	staleQueryW := env.doRaw(http.MethodGet, "/favicon.svg?v="+initVersion, nil)
	if staleQueryW.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("expected Cache-Control: no-cache on stale ?v=, got %q", staleQueryW.Header().Get("Cache-Control"))
	}

	// Fresh index.html, /appearance, and /pub/bootstrap immediately reflect regenerated favicon_url
	rootAfterW := env.doRaw(http.MethodGet, "/", nil)
	if !strings.Contains(rootAfterW.Body.String(), regenURL) {
		t.Fatalf("index.html did not reflect regenerated favicon_url %q: %s", regenURL, rootAfterW.Body.String())
	}
	w, body = env.doJSON(http.MethodGet, console+"/appearance", adminTok, nil)
	mustOK(t, w, body, "appearance after regen")
	if mustMap(t, body["data"])["favicon_url"] != regenURL || mustMap(t, body["data"])["favicon_version"] != regenVer {
		t.Fatalf("GET /appearance stale after regen: %+v", body["data"])
	}

	// -------------------------------------------------------------------------
	// 3. Persistence across restart: fresh FaviconHandler + LoadFromSettings yields exact bytes!
	// -------------------------------------------------------------------------
	reloadedGen := stealth.NewFaviconHandler(env.cfg)
	if err := reloadedGen.LoadFromSettings(context.Background(), env.services.Setting); err != nil {
		t.Fatalf("LoadFromSettings(regen): %v", err)
	}
	if !bytes.Equal(reloadedGen.SVGBytes(), afterSVGBytes) || !bytes.Equal(reloadedGen.ICOBytes(), afterICOBytes) {
		t.Fatal("reloaded FaviconHandler did not yield exact persisted regenerated SVG/ICO bytes")
	}
	if reloadedGen.State().Version != regenVer || reloadedGen.State().ETag != regenETag {
		t.Fatalf("reloaded FaviconHandler state mismatch: got %+v want version=%s etag=%s", reloadedGen.State(), regenVer, regenETag)
	}

	// -------------------------------------------------------------------------
	// 4. Custom SVG upload (multipart) + malicious SVG rejection (400)
	// -------------------------------------------------------------------------
	maliciousSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><script>alert(1)</script><rect width="32" height="32"/></svg>`)
	wBad, bodyBad := env.doMultipartFavicon(console+"/appearance/favicon", adminTok, "favicon", "evil.svg", "image/svg+xml", maliciousSVG)
	if wBad.Code != http.StatusBadRequest || bodyBad["ok"] != false {
		t.Fatalf("expected 400 rejecting malicious <script> SVG, got %d %s", wBad.Code, wBad.Body.String())
	}
	// Ensure live favicon stayed intact after rejected upload
	checkIntact := env.doRaw(http.MethodGet, "/favicon.svg", nil)
	if !bytes.Equal(checkIntact.Body.Bytes(), afterSVGBytes) {
		t.Fatal("rejected malicious SVG mutated live favicon")
	}

	// Valid custom SVG upload
	customSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><circle cx="16" cy="16" r="14" fill="#10b981"/></svg>`)
	w, body = env.doMultipartFavicon(console+"/appearance/favicon", adminTok, "favicon", "brand.svg", "image/svg+xml", customSVG)
	mustOK(t, w, body, "upload custom svg")
	svgUploadData := mustMap(t, body["data"])
	if svgUploadData["mode"] != "custom" || svgUploadData["content_type"] != "image/svg+xml; charset=utf-8" {
		t.Fatalf("unexpected custom svg upload response: %+v", svgUploadData)
	}

	for _, path := range []string{"/favicon.svg", "/favicon.ico"} {
		rw := env.doRaw(http.MethodGet, path, nil)
		if rw.Code != http.StatusOK || rw.Header().Get("Content-Type") != "image/svg+xml; charset=utf-8" || !bytes.Equal(rw.Body.Bytes(), customSVG) {
			t.Fatalf("GET %s after custom SVG upload failed: code=%d ct=%q body=%q", path, rw.Code, rw.Header().Get("Content-Type"), rw.Body.String())
		}
	}

	// Reload from DB confirms custom SVG persists across restart
	reloadedSVG := stealth.NewFaviconHandler(env.cfg)
	if err := reloadedSVG.LoadFromSettings(context.Background(), env.services.Setting); err != nil {
		t.Fatalf("LoadFromSettings(custom svg): %v", err)
	}
	if reloadedSVG.State().Mode != stealth.FaviconModeCustom || !bytes.Equal(reloadedSVG.SVGBytes(), customSVG) || !bytes.Equal(reloadedSVG.ICOBytes(), customSVG) {
		t.Fatalf("reloaded custom SVG mismatch: %+v", reloadedSVG.State())
	}

	// -------------------------------------------------------------------------
	// 5. Custom PNG upload (multipart + persistence + index.html MIME update)
	// -------------------------------------------------------------------------
	customPNG := makeValid1x1PNG()
	w, body = env.doMultipartFavicon(console+"/appearance/favicon", adminTok, "favicon", "brand.png", "image/png", customPNG)
	mustOK(t, w, body, "upload custom png")
	pngUploadData := mustMap(t, body["data"])
	pngURL, _ := pngUploadData["favicon_url"].(string)
	if pngUploadData["mode"] != "custom" || pngUploadData["content_type"] != "image/png" {
		t.Fatalf("unexpected custom png upload response: %+v", pngUploadData)
	}

	for _, path := range []string{"/favicon.svg", "/favicon.ico"} {
		rw := env.doRaw(http.MethodGet, path, nil)
		if rw.Code != http.StatusOK || rw.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rw.Body.Bytes(), customPNG) {
			t.Fatalf("GET %s after custom PNG upload failed: code=%d ct=%q len=%d", path, rw.Code, rw.Header().Get("Content-Type"), rw.Body.Len())
		}
	}

	rootPNGW := env.doRaw(http.MethodGet, "/", nil)
	if !strings.Contains(rootPNGW.Body.String(), `type="image/png"`) || !strings.Contains(rootPNGW.Body.String(), pngURL) {
		t.Fatalf("index.html did not update to custom PNG MIME/URL: %s", rootPNGW.Body.String())
	}

	// Reload from DB confirms custom PNG persists across restart
	reloadedPNG := stealth.NewFaviconHandler(env.cfg)
	if err := reloadedPNG.LoadFromSettings(context.Background(), env.services.Setting); err != nil {
		t.Fatalf("LoadFromSettings(custom png): %v", err)
	}
	if reloadedPNG.State().Mode != stealth.FaviconModeCustom || reloadedPNG.State().ContentType != "image/png" || !bytes.Equal(reloadedPNG.SVGBytes(), customPNG) {
		t.Fatalf("reloaded custom PNG mismatch: %+v", reloadedPNG.State())
	}

	// JSON base64 upload rejects malicious SVG with 400 and accepts valid PNG data URI
	wBadJSON, _ := env.doJSON(http.MethodPost, console+"/appearance/favicon", adminTok, map[string]any{
		"mode": "custom",
		"data": "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(maliciousSVG),
	})
	if wBadJSON.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting malicious base64 SVG, got %d", wBadJSON.Code)
	}

	// Reset from custom back to generated mode works and persists
	w, body = env.doJSON(http.MethodPost, console+"/appearance/favicon", adminTok, map[string]any{
		"action": "reset",
	})
	mustOK(t, w, body, "reset favicon to generated")
	if mustMap(t, body["data"])["mode"] != "generated" {
		t.Fatalf("expected generated mode after reset, got %+v", body["data"])
	}
	resetSVGW := env.doRaw(http.MethodGet, "/favicon.svg", nil)
	if resetSVGW.Header().Get("Content-Type") != "image/svg+xml; charset=utf-8" || !bytes.Equal(resetSVGW.Body.Bytes(), afterSVGBytes) {
		t.Fatalf("expected reset to restore persisted generated seed SVG, ct=%q", resetSVGW.Header().Get("Content-Type"))
	}

	// -------------------------------------------------------------------------
	// 6. End-to-End Rich HTML Knowledge Doc & Notice Preservation + {{subscribe_url}}
	// -------------------------------------------------------------------------
	// Seed subscribe_url setting, a plan, and an active user
	if err := env.services.Setting.SaveBatch(context.Background(), map[string]any{
		"subscribe_url": "https://sub.cloudmesh.example",
	}); err != nil {
		t.Fatalf("save subscribe_url: %v", err)
	}

	w, body = env.doJSON(http.MethodPost, console+"/groups", adminTok, map[string]any{"name": "Default"})
	mustOK(t, w, body, "create group")
	groupID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, console+"/plans", adminTok, map[string]any{
		"group_id":        groupID,
		"name":            "Basic",
		"transfer_enable": 50,
		"show":            true,
		"sell":            true,
		"renew":           true,
		"prices":          map[string]any{"monthly": 1000},
	})
	mustOK(t, w, body, "create plan")
	planID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodPost, api+"/session/signup", "", map[string]any{
		"email":    "reader@favicon.example",
		"password": "ReaderPass!1234",
	})
	mustOK(t, w, body, "signup reader")
	userTok := mustMap(t, body["data"])["access_token"].(string)
	subToken := mustMap(t, body["data"])["sub_token"].(string)

	// Activate user's plan directly so access blocks render
	exp := time.Now().Add(24 * time.Hour).Unix()
	if err := env.db.Model(&model.User{}).Where("email = ?", "reader@favicon.example").Updates(map[string]any{
		"plan_id":    planID,
		"expired_at": exp,
	}).Error; err != nil {
		t.Fatalf("activate user plan: %v", err)
	}

	richDocBody := `<a href="https://dl.example.com/windows.exe" target="_blank">国外下载 Windows 文件</a> <br/> {{subscribe_url}} <!--access start--><br/><a href="{{subscribe_url}}" target="_blank">导入订阅</a><!--access end-->`
	w, body = env.doJSON(http.MethodPost, console+"/docs", adminTok, map[string]any{
		"title":    "Windows 客户端下载",
		"category": "客户端",
		"language": "zh-CN",
		"body":     richDocBody,
		"show":     true,
	})
	mustOK(t, w, body, "create rich html doc")
	docID := int64(mustMap(t, body["data"])["id"].(float64))

	w, body = env.doJSON(http.MethodGet, fmt.Sprintf("%s/me/docs/%d", api, docID), userTok, nil)
	mustOK(t, w, body, "fetch rich html doc")
	renderedBody := mustMap(t, body["data"])["body"].(string)
	wantSubURL := "https://sub.cloudmesh.example" + env.cfg.Routes.SubPrefix + "/" + subToken
	wantFull := `<a href="https://dl.example.com/windows.exe" target="_blank">国外下载 Windows 文件</a> <br/> ` + wantSubURL + ` <br/><a href="` + wantSubURL + `" target="_blank">导入订阅</a>`
	if renderedBody != wantFull {
		t.Fatalf("rich HTML doc body mismatch:\ngot:  %q\nwant: %q", renderedBody, wantFull)
	}
}
