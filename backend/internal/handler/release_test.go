package handler_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"yabox/internal/config"
	"yabox/internal/middleware"
	"yabox/internal/service"
)

func makeFakeEXE(size int, seed byte) ([]byte, string) {
	if size < 1024 {
		size = 1024
	}
	b := make([]byte, size)
	b[0] = 'M'
	b[1] = 'Z'
	for i := 2; i < size; i++ {
		b[i] = byte((i + int(seed)) % 251)
	}
	sum := sha256.Sum256(b)
	return b, hex.EncodeToString(sum[:])
}

func makeFakeAPK(size int, seed byte) ([]byte, string) {
	if size < 1024 {
		size = 1024
	}
	b := make([]byte, size)
	b[0] = 'P'
	b[1] = 'K'
	b[2] = 0x03
	b[3] = 0x04
	for i := 4; i < size; i++ {
		b[i] = byte((i*3 + int(seed)) % 251)
	}
	sum := sha256.Sum256(b)
	return b, hex.EncodeToString(sum[:])
}

func buildMultipartUpload(t *testing.T, fields map[string]string, fileField, fileName string, fileBytes []byte, fileFirst bool) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	writeFile := func() {
		if fileField == "" {
			return
		}
		h := make(textproto.MIMEHeader)
		// Write raw filename directly so path traversal tests aren't sanitized by Go's CreateFormFile.
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fileField, fileName))
		h.Set("Content-Type", "application/octet-stream")
		part, err := mw.CreatePart(h)
		if err != nil {
			t.Fatalf("CreatePart: %v", err)
		}
		if _, err := part.Write(fileBytes); err != nil {
			t.Fatalf("write multipart file: %v", err)
		}
	}
	writeFields := func() {
		for k, v := range fields {
			if err := mw.WriteField(k, v); err != nil {
				t.Fatalf("WriteField %s: %v", k, err)
			}
		}
	}

	if fileFirst {
		writeFile()
		writeFields()
	} else {
		writeFields()
		writeFile()
	}

	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return &buf, mw.FormDataContentType()
}

func (e *testEnv) doMultipart(method, target, token string, body *bytes.Buffer, contentType string, extraHeaders map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	e.t.Helper()
	req := httptest.NewRequest(method, target, body)
	req.RemoteAddr = "127.0.0.1:45678"
	req.Header.Set("Content-Type", contentType)
	if token != "" {
		req.Header.Set(e.cfg.Auth.HeaderName, token)
	}
	for k, v := range extraHeaders {
		if strings.EqualFold(k, "Host") {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	var parsed map[string]any
	if len(w.Body.Bytes()) > 0 {
		_ = json.Unmarshal(w.Body.Bytes(), &parsed)
	}
	return w, parsed
}

func countFilesInDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("ReadDir %s: %v", dir, err)
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.Name())
	}
	return out
}

func TestRelease_AuthGuardAndNeutral404(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix

	_, staffTok, _ := env.seedUserAndLogin("staff-rel@example.com", "StaffPass123!", false, true)
	_, userTok, _ := env.seedUserAndLogin("user-rel@example.com", "UserPass123!", false, false)
	baseline404 := env.doRaw(http.MethodGet, "/not-a-real-endpoint-probe", nil)

	consoleEndpoints := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, console + "/releases", nil},
		{http.MethodPost, console + "/releases", map[string]any{"platform": "windows", "version": "1.0.0", "external_url": "https://dl.example.com/a.exe"}},
		{http.MethodPut, console + "/releases/1", map[string]any{"version": "1.0.1"}},
		{http.MethodPut, console + "/releases/client-config", map[string]any{"panel_type": "xboard"}},
		{http.MethodPost, console + "/releases/1/activate", nil},
		{http.MethodDelete, console + "/releases/1", nil},
	}

	for _, tok := range []string{"", userTok, staffTok} {
		for _, tc := range consoleEndpoints {
			w, _ := env.doJSON(tc.method, tc.path, tok, tc.body)
			if w.Code != http.StatusNotFound || w.Body.String() != baseline404.Body.String() {
				t.Fatalf("expected neutral 404 for hasToken=%v on %s %s, got %d %q", tok != "", tc.method, tc.path, w.Code, w.Body.String())
			}
		}
	}

	// Public unknown ID / invalid platform / path traversal probes return neutral 404.
	for _, pubPath := range []string{
		api + "/pub/releases/dl/99999/fake.exe",
		api + "/pub/releases/dl/notanumber/fake.exe",
		api + "/pub/releases/dl/1/..%2Fetc%2Fpasswd",
		api + "/pub/releases/latest/windows",
		api + "/pub/releases/latest/solaris",
		api + "/pub/releases/latest/windows/..%2Fsecret.exe",
	} {
		w := env.doRaw(http.MethodGet, pubPath, nil)
		if w.Code != http.StatusNotFound || w.Body.String() != baseline404.Body.String() {
			t.Fatalf("expected neutral 404 on %s, got %d %q", pubPath, w.Code, w.Body.String())
		}
	}
}

func TestRelease_StreamingUploadValidationLifecycleAndSync(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix
	adminTok := env.createAdmin("admin-rel@example.com", "AdminPass123!")

	ctx := context.Background()
	if err := env.services.Setting.SaveBatch(ctx, map[string]any{
		"app_url":     "https://v5.yamatu.xyz:7001",
		"force_https": true,
	}); err != nil {
		t.Fatalf("SaveBatch: %v", err)
	}

	releasesDir := env.services.Release.StorageDir()

	// 1. Validation rejections (must fail cleanly with ZERO files persisted on disk)
	validExeBytes, validExeSHA := makeFakeEXE(4096, 1)
	validApkBytes, validApkSHA := makeFakeAPK(6144, 2)

	rejectCases := []struct {
		name     string
		platform string
		version  string
		fileName string
		content  []byte
	}{
		{"invalid_extension", "windows", "4.0.20", "evil.sh", append([]byte("MZ"), bytes.Repeat([]byte("A"), 2048)...)},
		{"bad_exe_magic", "windows", "4.0.20", "bad.exe", bytes.Repeat([]byte("NOT_MZ"), 512)},
		{"bad_apk_magic", "android", "4.0.20", "bad.apk", bytes.Repeat([]byte("NOT_PK"), 512)},
		{"bad_zip_magic", "windows", "4.0.20", "bad.zip", bytes.Repeat([]byte("NOT_PK"), 512)},
		{"bad_msix_magic", "windows", "4.0.20", "bad.msix", bytes.Repeat([]byte("NOT_PK"), 512)},
		{"too_small", "windows", "4.0.20", "tiny.exe", append([]byte("MZ"), make([]byte, 500)...)},
		{"path_traversal_posix", "windows", "4.0.20", "../../evil.exe", validExeBytes},
		{"path_traversal_win", "windows", "4.0.20", `..\evil.exe`, validExeBytes},
		{"path_subdir", "windows", "4.0.20", "sub/evil.exe", validExeBytes},
		{"invalid_platform", "freebsd", "4.0.20", "app.exe", validExeBytes},
	}

	for _, tc := range rejectCases {
		buf, ct := buildMultipartUpload(t, map[string]string{
			"platform": tc.platform,
			"version":  tc.version,
			"active":   "true",
		}, "file", tc.fileName, tc.content, false)
		w, _ := env.doMultipart(http.MethodPost, console+"/releases", adminTok, buf, ct, nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("case %s: expected 400, got %d body=%s", tc.name, w.Code, w.Body.String())
		}
		if files := countFilesInDir(t, releasesDir); len(files) != 0 {
			t.Fatalf("case %s left stray files on disk: %v", tc.name, files)
		}
	}

	// 2. Upload Windows 4.0.19 (active=true, file part BEFORE text fields to verify stream order-independence)
	exe19Bytes, exe19SHA := makeFakeEXE(4096, 19)
	buf19, ct19 := buildMultipartUpload(t, map[string]string{
		"platform":      "windows",
		"version":       "4.0.19",
		"release_notes": "Initial 4.0.19 release",
		"active":        "true",
	}, "file", "sq-4.0.19-windows-amd64-setup.exe", exe19Bytes, true)
	w19, body19 := env.doMultipart(http.MethodPost, console+"/releases", adminTok, buf19, ct19, nil)
	mustOK(t, w19, body19, "upload win 4.0.19")
	item19 := mustMap(t, body19["data"])
	id19 := int64(item19["id"].(float64))
	if item19["sha256"] != exe19SHA || int64(item19["file_size"].(float64)) != int64(len(exe19Bytes)) {
		t.Fatalf("unexpected sha256/size for 4.0.19: %+v", item19)
	}
	if item19["description"] != "Windows 安装包" {
		t.Fatalf("expected fallback description 'Windows 安装包', got %#v", item19["description"])
	}
	if item19["direct_download"] != true || item19["active"] != true || item19["file_exists"] != true {
		t.Fatalf("unexpected flags on 4.0.19: %+v", item19)
	}

	// Verify legacy v2_settings auto-synced
	if got := env.services.Setting.GetString(ctx, "windows_version", ""); got != "4.0.19" {
		t.Fatalf("windows_version = %q, want 4.0.19", got)
	}
	if got := env.services.Setting.GetString(ctx, "windows_download_url", ""); !strings.HasPrefix(got, "https://v5.yamatu.xyz:7001/gw/pub/releases/dl/") {
		t.Fatalf("windows_download_url = %q, want :7001 dl URL", got)
	}

	// 3. Upload Windows 4.0.20+2026122503 (active=true) -> auto-deactivates 4.0.19 and updates v2_settings
	buf20, ct20 := buildMultipartUpload(t, map[string]string{
		"platform":      "windows",
		"version":       "4.0.20+2026122503",
		"description":   "Windows 安装包",
		"release_notes": "Unified icon & stability improvements",
		"force_update":  "false",
		"active":        "true",
	}, "file", "sq-4.0.20-windows-amd64-setup.exe", validExeBytes, false)
	w20, body20 := env.doMultipart(http.MethodPost, console+"/releases", adminTok, buf20, ct20, nil)
	mustOK(t, w20, body20, "upload win 4.0.20")
	item20 := mustMap(t, body20["data"])
	id20 := int64(item20["id"].(float64))
	if item20["sha256"] != validExeSHA {
		t.Fatalf("win 4.0.20 sha256 mismatch: got %v want %s", item20["sha256"], validExeSHA)
	}
	if got := env.services.Setting.GetString(ctx, "windows_version", ""); got != "4.0.20+2026122503" {
		t.Fatalf("windows_version = %q, want 4.0.20+2026122503", got)
	}

	// Verify only ONE windows release is active
	r19, _ := env.services.Release.GetByID(ctx, id19)
	r20, _ := env.services.Release.GetByID(ctx, id20)
	if r19.Active || !r20.Active {
		t.Fatalf("expected single active per platform: r19.Active=%v r20.Active=%v", r19.Active, r20.Active)
	}

	// 4. Rollback via Activate endpoint back to 4.0.19, then re-activate 4.0.20
	wAct19, bodyAct19 := env.doJSON(http.MethodPost, fmt.Sprintf("%s/releases/%d/activate", console, id19), adminTok, nil)
	mustOK(t, wAct19, bodyAct19, "rollback activate 4.0.19")
	if got := env.services.Setting.GetString(ctx, "windows_version", ""); got != "4.0.19" {
		t.Fatalf("after rollback windows_version = %q, want 4.0.19", got)
	}
	wAct20, bodyAct20 := env.doJSON(http.MethodPost, fmt.Sprintf("%s/releases/%d/activate", console, id20), adminTok, nil)
	mustOK(t, wAct20, bodyAct20, "re-activate 4.0.20")
	if got := env.services.Setting.GetString(ctx, "windows_version", ""); got != "4.0.20+2026122503" {
		t.Fatalf("after re-activate windows_version = %q, want 4.0.20+2026122503", got)
	}

	// 5. Replace file binary on 4.0.20 -> old binary deleted, new sha256/size updated, legacy URL updated
	filesBeforeReplace := countFilesInDir(t, releasesDir)
	if len(filesBeforeReplace) != 2 {
		t.Fatalf("expected 2 files on disk before replace, got %v", filesBeforeReplace)
	}
	oldStoredPath20 := r20.StoredPath
	newExe20Bytes, newExe20SHA := makeFakeEXE(8192, 99)
	bufRep, ctRep := buildMultipartUpload(t, nil, "file", "sq-4.0.20-windows-amd64-setup-r2.exe", newExe20Bytes, true)
	wRep, bodyRep := env.doMultipart(http.MethodPost, fmt.Sprintf("%s/releases/%d/file", console, id20), adminTok, bufRep, ctRep, nil)
	mustOK(t, wRep, bodyRep, "replace file")
	repItem := mustMap(t, bodyRep["data"])
	if repItem["sha256"] != newExe20SHA || int64(repItem["file_size"].(float64)) != int64(len(newExe20Bytes)) {
		t.Fatalf("replace file did not update sha256/size: %+v", repItem)
	}
	if _, err := os.Stat(filepath.Join(releasesDir, oldStoredPath20)); !os.IsNotExist(err) {
		t.Fatalf("expected old binary %s to be deleted after ReplaceFile", oldStoredPath20)
	}
	if got := env.services.Setting.GetString(ctx, "windows_download_url", ""); !strings.HasSuffix(got, "sq-4.0.20-windows-amd64-setup-r2.exe") {
		t.Fatalf("windows_download_url not synced after ReplaceFile: %q", got)
	}

	// 6. Upload Android 4.0.20+2026122503 APK
	bufApk, ctApk := buildMultipartUpload(t, map[string]string{
		"platform":      "android",
		"version":       "4.0.20+2026122503",
		"description":   "Android 安装包",
		"release_notes": "Android release notes",
		"active":        "true",
	}, "file", "sq-4.0.20-android-arm64-v8a.apk", validApkBytes, false)
	wApk, bodyApk := env.doMultipart(http.MethodPost, console+"/releases", adminTok, bufApk, ctApk, nil)
	mustOK(t, wApk, bodyApk, "upload apk")
	apkItem := mustMap(t, bodyApk["data"])
	apkID := int64(apkItem["id"].(float64))
	if apkItem["sha256"] != validApkSHA || apkItem["content_type"] != "application/vnd.android.package-archive" {
		t.Fatalf("unexpected apk metadata: %+v", apkItem)
	}
	if got := env.services.Setting.GetString(ctx, "android_version", ""); got != "4.0.20+2026122503" {
		t.Fatalf("android_version = %q, want 4.0.20+2026122503", got)
	}

	// 7. Update release metadata (PUT /releases/:id)
	wUpd, bodyUpd := env.doJSON(http.MethodPut, fmt.Sprintf("%s/releases/%d", console, apkID), adminTok, map[string]any{
		"force_update":  true,
		"release_notes": "Critical Android update",
	})
	mustOK(t, wUpd, bodyUpd, "update apk metadata")
	updItem := mustMap(t, bodyUpd["data"])
	if updItem["force_update"] != true || updItem["release_notes"] != "Critical Android update" {
		t.Fatalf("unexpected updated apk item: %+v", updItem)
	}

	// 8. Delete inactive 4.0.19 release -> file removed from disk, active 4.0.20 remains untouched
	stored19 := r19.StoredPath
	wDel19, bodyDel19 := env.doJSON(http.MethodDelete, fmt.Sprintf("%s/releases/%d", console, id19), adminTok, nil)
	mustOK(t, wDel19, bodyDel19, "delete 4.0.19")
	if _, err := os.Stat(filepath.Join(releasesDir, stored19)); !os.IsNotExist(err) {
		t.Fatalf("expected deleted release file %s to be removed from disk", stored19)
	}
	if got := env.services.Setting.GetString(ctx, "windows_version", ""); got != "4.0.20+2026122503" {
		t.Fatalf("deleting inactive release should keep active windows_version, got %q", got)
	}

	// 9. Delete active Android release -> file removed from disk AND android legacy settings cleared
	rApk, _ := env.services.Release.GetByID(ctx, apkID)
	wDelApk, bodyDelApk := env.doJSON(http.MethodDelete, fmt.Sprintf("%s/releases/%d", console, apkID), adminTok, nil)
	mustOK(t, wDelApk, bodyDelApk, "delete active apk")
	if _, err := os.Stat(filepath.Join(releasesDir, rApk.StoredPath)); !os.IsNotExist(err) {
		t.Fatalf("expected deleted apk file %s to be removed from disk", rApk.StoredPath)
	}
	if got := env.services.Setting.GetString(ctx, "android_version", ""); got != "" {
		t.Fatalf("deleting active android release should clear android_version, got %q", got)
	}
	if got := env.services.Setting.GetString(ctx, "windows_version", ""); got != "4.0.20+2026122503" {
		t.Fatalf("deleting android release must not affect windows_version, got %q", got)
	}
}

func TestRelease_RemoteConfigManifestCheckUpdateAndRangeDownloads(t *testing.T) {
	env := newFullTestEnv(t, func(cfg *config.Config) {
		cfg.Routes.ClientPrefix = "/c8x2"
	})
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix
	adminTok := env.createAdmin("admin-cfg@example.com", "AdminPass123!")

	ctx := context.Background()
	if err := env.services.Setting.SaveBatch(ctx, map[string]any{
		"app_url":     "http://v5.yamatu.xyz:7001",
		"force_https": true,
	}); err != nil {
		t.Fatalf("SaveBatch: %v", err)
	}

	winBytes, winSHA := makeFakeEXE(10240, 7)
	apkBytes, apkSHA := makeFakeAPK(12288, 11)

	// Upload Android first, Windows second -> config.json update[] MUST still order Windows before Android!
	bufApk, ctApk := buildMultipartUpload(t, map[string]string{
		"platform":      "android",
		"version":       "4.0.20+2026122503",
		"release_notes": "Android 4.0.20",
		"active":        "true",
	}, "file", "sq-4.0.20-android-arm64-v8a.apk", apkBytes, false)
	wApk, bodyApk := env.doMultipart(http.MethodPost, console+"/releases", adminTok, bufApk, ctApk, nil)
	mustOK(t, wApk, bodyApk, "upload apk")
	apkID := int64(mustMap(t, bodyApk["data"])["id"].(float64))

	bufWin, ctWin := buildMultipartUpload(t, map[string]string{
		"platform":      "windows",
		"version":       "4.0.20+2026122503",
		"release_notes": "Windows 4.0.20",
		"force_update":  "false",
		"active":        "true",
	}, "file", "sq-4.0.20-windows-amd64-setup.exe", winBytes, false)
	wWin, bodyWin := env.doMultipart(http.MethodPost, console+"/releases", adminTok, bufWin, ctWin, nil)
	mustOK(t, wWin, bodyWin, "upload win")
	winID := int64(mustMap(t, bodyWin["data"])["id"].(float64))

	// Create external macOS release via JSON
	extMacSHA := strings.Repeat("ab", 32)
	wMac, bodyMac := env.doJSON(http.MethodPost, console+"/releases", adminTok, map[string]any{
		"platform":      "macos",
		"version":       "4.0.20+2026122503",
		"description":   "macOS 安装包",
		"release_notes": "macOS dmg",
		"external_url":  "https://cdn.example.com/sq-4.0.20-macos.dmg",
		"sha256":        "sha256:" + strings.ToUpper(extMacSHA),
		"file_size":     44000000,
		"active":        true,
	})
	mustOK(t, wMac, bodyMac, "create external macos")

	// 1. Inspect GET /gw/ops/releases payload contract
	wList, bodyList := env.doJSON(http.MethodGet, console+"/releases", adminTok, nil)
	mustOK(t, wList, bodyList, "list releases")
	listData := mustMap(t, bodyList["data"])
	endpoints := mustMap(t, listData["endpoints"])
	if endpoints["config_json_url"] != "https://v5.yamatu.xyz:7001/gw/pub/releases/config.json" {
		t.Fatalf("unexpected config_json_url: %#v", endpoints["config_json_url"])
	}
	if endpoints["manifest_json_url"] != "https://v5.yamatu.xyz:7001/gw/pub/releases/manifest.json" {
		t.Fatalf("unexpected manifest_json_url: %#v", endpoints["manifest_json_url"])
	}
	if endpoints["check_update_base_url"] != "https://v5.yamatu.xyz:7001/gw/pub/releases" {
		t.Fatalf("unexpected check_update_base_url: %#v", endpoints["check_update_base_url"])
	}
	if endpoints["latest_base_url"] != "https://v5.yamatu.xyz:7001/gw/pub/releases/latest" {
		t.Fatalf("unexpected latest_base_url: %#v", endpoints["latest_base_url"])
	}
	if int64(listData["max_upload_bytes"].(float64)) != middleware.AppReleaseBodyLimit {
		t.Fatalf("unexpected max_upload_bytes: %#v", listData["max_upload_bytes"])
	}

	// 2. Verify GET /gw/pub/releases/config.json and /panel.json byte-for-byte against Xboard-Mihomo ConfigValidator
	reHex64 := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, cfgPath := range []string{api + "/pub/releases/config.json", api + "/pub/releases/panel.json"} {
		wCfg := env.doRaw(http.MethodGet, cfgPath, nil)
		if wCfg.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d %s", cfgPath, wCfg.Code, wCfg.Body.String())
		}
		if cc := wCfg.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("%s expected Cache-Control: no-store, got %q", cfgPath, cc)
		}
		var doc map[string]any
		if err := json.Unmarshal(wCfg.Body.Bytes(), &doc); err != nil {
			t.Fatalf("unmarshal %s: %v", cfgPath, err)
		}
		if doc["panelType"] != "xboard" {
			t.Fatalf("%s panelType = %#v, want 'xboard'", cfgPath, doc["panelType"])
		}
		panels := mustMap(t, doc["panels"])
		mihomoList := panels["mihomo"].([]any)
		if mustMap(t, mihomoList[0])["url"] != "https://v5.yamatu.xyz:7001" {
			t.Fatalf("%s panels.mihomo[0].url did not preserve :7001 + https: %#v", cfgPath, mihomoList[0])
		}
		supportList := doc["onlineSupport"].([]any)
		if mustMap(t, supportList[0])["wsBaseUrl"] != "wss://v5.yamatu.xyz:7001" {
			t.Fatalf("%s onlineSupport[0].wsBaseUrl = %#v", cfgPath, supportList[0])
		}

		updates := doc["update"].([]any)
		if len(updates) != 3 {
			t.Fatalf("%s expected 3 update entries (windows, android, macos), got %d", cfgPath, len(updates))
		}
		wantOrder := []string{"windows", "android", "macos"}
		for idx, wantPlat := range wantOrder {
			u := mustMap(t, updates[idx])
			if u["platform"] != wantPlat {
				t.Fatalf("update[%d].platform = %#v, want %s", idx, u["platform"], wantPlat)
			}
			uURL, _ := u["url"].(string)
			uDesc, _ := u["description"].(string)
			if uURL == "" || uDesc == "" {
				t.Fatalf("ConfigValidator violation on update[%d]: url=%q description=%q", idx, uURL, uDesc)
			}
			// UpdateInfo.fromJson ONLY reads checksum (NOT sha256!)
			if _, hasSHAKey := u["sha256"]; hasSHAKey {
				t.Fatalf("update[%d] must use 'checksum' instead of 'sha256'", idx)
			}
			checksum, _ := u["checksum"].(string)
			if !reHex64.MatchString(checksum) {
				t.Fatalf("update[%d].checksum invalid: %q", idx, checksum)
			}
			if u["directDownload"] != true {
				t.Fatalf("update[%d].directDownload = %#v, want true", idx, u["directDownload"])
			}
			if int64(u["fileSize"].(float64)) <= 0 {
				t.Fatalf("update[%d].fileSize = %#v, want > 0", idx, u["fileSize"])
			}
		}
		winUpd := mustMap(t, updates[0])
		wantWinURL := fmt.Sprintf("https://v5.yamatu.xyz:7001/gw/pub/releases/dl/%d/sq-4.0.20-windows-amd64-setup.exe", winID)
		if winUpd["url"] != wantWinURL || winUpd["checksum"] != winSHA {
			t.Fatalf("unexpected win update entry: %+v", winUpd)
		}
		apkUpd := mustMap(t, updates[1])
		wantApkURL := fmt.Sprintf("https://v5.yamatu.xyz:7001/gw/pub/releases/dl/%d/sq-4.0.20-android-arm64-v8a.apk", apkID)
		if apkUpd["url"] != wantApkURL || apkUpd["checksum"] != apkSHA {
			t.Fatalf("unexpected apk update entry: %+v", apkUpd)
		}
		macUpd := mustMap(t, updates[2])
		if macUpd["url"] != "https://cdn.example.com/sq-4.0.20-macos.dmg" || macUpd["checksum"] != extMacSHA {
			t.Fatalf("unexpected macos update entry: %+v", macUpd)
		}
	}

	// 3. Verify GET /gw/pub/releases/manifest.json
	wMan := env.doRaw(http.MethodGet, api+"/pub/releases/manifest.json", nil)
	if wMan.Code != http.StatusOK || wMan.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("manifest.json status=%d cc=%q", wMan.Code, wMan.Header().Get("Cache-Control"))
	}
	var man map[string]any
	if err := json.Unmarshal(wMan.Body.Bytes(), &man); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if _, ok := man["generatedAt"].(string); !ok {
		t.Fatalf("manifest missing generatedAt: %+v", man)
	}
	manWin := mustMap(t, man["windows"])
	if manWin["version"] != "4.0.20+2026122503" || manWin["sha256"] != winSHA || int64(manWin["size"].(float64)) != int64(len(winBytes)) || manWin["contentType"] != "application/vnd.microsoft.portable-executable" {
		t.Fatalf("unexpected manifest.windows: %+v", manWin)
	}

	// 4. Verify Mode B check-update on BOTH /gw/pub/releases/api/v1/check-update AND /c8x2/api/v1/check-update
	checkCases := []struct {
		endpoint string
		query    string
		wantUpd  bool
		wantVer  string
	}{
		{api + "/pub/releases/api/v1/check-update", "version=4.0.19&platform=windows", true, "4.0.20+2026122503"},
		{api + "/pub/releases/api/v1/check-update", "version=v4.0.19&platform=windows", true, "4.0.20+2026122503"},
		{api + "/pub/releases/api/v1/check-update", "version=4.0.20&platform=windows", true, "4.0.20+2026122503"},
		{api + "/pub/releases/api/v1/check-update", "version=4.0.20%2B2026122502&platform=windows", true, "4.0.20+2026122503"},
		{api + "/pub/releases/api/v1/check-update", "version=4.0.20+2026122502&platform=windows", true, "4.0.20+2026122503"},
		{api + "/pub/releases/api/v1/check-update", "version=4.0.20%2B2026122503&platform=windows", false, "4.0.20+2026122503"},
		{api + "/pub/releases/api/v1/check-update", "version=4.0.20+2026122503&platform=windows", false, "4.0.20+2026122503"},
		{api + "/pub/releases/api/v1/check-update", "version=4.1.0&platform=windows", false, "4.0.20+2026122503"},
		{api + "/pub/releases/api/v1/check-update", "version=4.0.19&platform=linux", false, ""},
		{"/c8x2/api/v1/check-update", "version=4.0.19&platform=android", true, "4.0.20+2026122503"},
		{"/c8x2/api/v1/check-update", "version=4.0.20%2B2026122503&platform=android", false, "4.0.20+2026122503"},
		{"/c8x2/api/v1/check-update", "version=4.0.20+2026122503&platform=android", false, "4.0.20+2026122503"},
	}
	for _, tc := range checkCases {
		w := env.doRaw(http.MethodGet, tc.endpoint+"?"+tc.query, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s?%s status=%d body=%s", tc.endpoint, tc.query, w.Code, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s missing Cache-Control: no-store", tc.endpoint)
		}
		var res service.CheckUpdateResponse
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal check-update: %v", err)
		}
		if res.UpdateAvailable != tc.wantUpd || res.LatestVersion != tc.wantVer {
			t.Fatalf("%s?%s got (%v, %q), want (%v, %q)", tc.endpoint, tc.query, res.UpdateAvailable, res.LatestVersion, tc.wantUpd, tc.wantVer)
		}
		if tc.wantUpd && (res.DownloadURL == "" || res.SHA256 == "") {
			t.Fatalf("%s?%s expected non-empty download_url and sha256: %+v", tc.endpoint, tc.query, res)
		}
	}

	// 5. Verify PUT /gw/ops/releases/client-config (custom download_base_url, safe extra_json merge,
	//    and automatic apiBaseUrl/wsBaseUrl derivation when omitted on online_support items)
	wSaveCfg, bodySaveCfg := env.doJSON(http.MethodPut, console+"/releases/client-config", adminTok, map[string]any{
		"panel_type": "xboard",
		"panels": map[string]any{
			"mihomo": []map[string]any{
				{"url": "https://v5.yamatu.xyz:7001/c8x2", "description": "隐匿主面板"},
			},
		},
		"online_support": []map[string]any{
			{"url": "https://v5.yamatu.xyz:7001", "description": "客服"},
		},
		"download_base_url": "https://dl.yamatu.xyz:12343",
		"extra_json":        `{"dns":{"enable":true},"update":[{"url":"https://evil.example/hijack.exe","description":"Hijack"}]}`,
	})
	mustOK(t, wSaveCfg, bodySaveCfg, "save client-config")
	savedGen := mustMap(t, mustMap(t, bodySaveCfg["data"])["generated_config"])
	if savedGen["dns"] == nil {
		t.Fatalf("expected extra_json dns key to be merged: %+v", savedGen)
	}
	savedSupport := savedGen["onlineSupport"].([]any)
	if len(savedSupport) != 1 {
		t.Fatalf("expected 1 onlineSupport entry, got %d", len(savedSupport))
	}
	sup0 := mustMap(t, savedSupport[0])
	if sup0["url"] != "https://v5.yamatu.xyz:7001" ||
		sup0["description"] != "客服" ||
		sup0["apiBaseUrl"] != "https://v5.yamatu.xyz:7001" ||
		sup0["wsBaseUrl"] != "wss://v5.yamatu.xyz:7001" {
		t.Fatalf("onlineSupport[0] must include all 4 ConfigValidator keys with derived apiBaseUrl/wsBaseUrl, got %+v", sup0)
	}
	// Also verify live public /config.json reflects all 4 keys on onlineSupport[0]
	wPubCfgAfter := env.doRaw(http.MethodGet, api+"/pub/releases/config.json", nil)
	if wPubCfgAfter.Code != http.StatusOK {
		t.Fatalf("GET config.json after save status=%d", wPubCfgAfter.Code)
	}
	var pubDocAfter map[string]any
	if err := json.Unmarshal(wPubCfgAfter.Body.Bytes(), &pubDocAfter); err != nil {
		t.Fatalf("unmarshal public config.json: %v", err)
	}
	pubSup0 := mustMap(t, pubDocAfter["onlineSupport"].([]any)[0])
	for _, reqKey := range []string{"url", "description", "apiBaseUrl", "wsBaseUrl"} {
		if v, ok := pubSup0[reqKey].(string); !ok || v == "" {
			t.Fatalf("public config.json onlineSupport[0] missing required key %q: %+v", reqKey, pubSup0)
		}
	}
	savedUpdates := savedGen["update"].([]any)
	firstUpd := mustMap(t, savedUpdates[0])
	if !strings.HasPrefix(firstUpd["url"].(string), "https://dl.yamatu.xyz:12343/gw/pub/releases/dl/") {
		t.Fatalf("extra_json hijacked update or download_base_url not applied: %+v", firstUpd)
	}

	// 6. Verify HEAD, Full GET, Range 206, If-Range, ETag, DownloadCount on BOTH /dl/:id/:filename AND /latest/:platform
	winDLPath := fmt.Sprintf("%s/pub/releases/dl/%d/sq-4.0.20-windows-amd64-setup.exe", api, winID)
	winLatestPath := api + "/pub/releases/latest/windows"

	// HEAD does not increment download_count
	wHead := env.doRaw(http.MethodHead, winDLPath, nil)
	if wHead.Code != http.StatusOK {
		t.Fatalf("HEAD %s status=%d", winDLPath, wHead.Code)
	}
	if wHead.Header().Get("ETag") != `"`+winSHA+`"` {
		t.Fatalf("unexpected ETag: %q", wHead.Header().Get("ETag"))
	}
	if !strings.Contains(wHead.Header().Get("Content-Disposition"), "sq-4.0.20-windows-amd64-setup.exe") {
		t.Fatalf("unexpected Content-Disposition: %q", wHead.Header().Get("Content-Disposition"))
	}
	if wHead.Body.Len() != 0 {
		t.Fatalf("HEAD should return empty body, got %d bytes", wHead.Body.Len())
	}
	relAfterHead, _ := env.services.Release.GetByID(ctx, winID)
	if relAfterHead.DownloadCount != 0 {
		t.Fatalf("HEAD must not increment download_count, got %d", relAfterHead.DownloadCount)
	}

	// Full GET on /dl/:id/:filename
	wFull := env.doRaw(http.MethodGet, winDLPath, nil)
	if wFull.Code != http.StatusOK || !bytes.Equal(wFull.Body.Bytes(), winBytes) {
		t.Fatalf("GET %s failed: status=%d len=%d want=%d", winDLPath, wFull.Code, wFull.Body.Len(), len(winBytes))
	}
	relAfterGet, _ := env.services.Release.GetByID(ctx, winID)
	if relAfterGet.DownloadCount != 1 {
		t.Fatalf("GET should increment download_count to 1, got %d", relAfterGet.DownloadCount)
	}

	// Range + matching If-Range on /dl/:id/:filename -> 206 Partial Content
	wRange := env.doRaw(http.MethodGet, winDLPath, map[string]string{
		"Range":    "bytes=100-199",
		"If-Range": `"` + winSHA + `"`,
	})
	if wRange.Code != http.StatusPartialContent {
		t.Fatalf("Range GET expected 206, got %d", wRange.Code)
	}
	if !bytes.Equal(wRange.Body.Bytes(), winBytes[100:200]) {
		t.Fatalf("Range GET returned wrong slice")
	}
	if cr := wRange.Header().Get("Content-Range"); cr != fmt.Sprintf("bytes 100-199/%d", len(winBytes)) {
		t.Fatalf("unexpected Content-Range: %q", cr)
	}

	// Range + mismatched If-Range -> 200 full file
	wBadIfRange := env.doRaw(http.MethodGet, winDLPath, map[string]string{
		"Range":    "bytes=100-199",
		"If-Range": `"` + strings.Repeat("0", 64) + `"`,
	})
	if wBadIfRange.Code != http.StatusOK || !bytes.Equal(wBadIfRange.Body.Bytes(), winBytes) {
		t.Fatalf("mismatched If-Range expected 200 full body, got %d len=%d", wBadIfRange.Code, wBadIfRange.Body.Len())
	}

	// Range + HEAD on /latest/:platform
	wLatestHead := env.doRaw(http.MethodHead, winLatestPath, nil)
	if wLatestHead.Code != http.StatusOK || wLatestHead.Header().Get("ETag") != `"`+winSHA+`"` {
		t.Fatalf("HEAD %s failed: status=%d etag=%q", winLatestPath, wLatestHead.Code, wLatestHead.Header().Get("ETag"))
	}
	wLatestRange := env.doRaw(http.MethodGet, winLatestPath, map[string]string{
		"Range": "bytes=0-255",
	})
	if wLatestRange.Code != http.StatusPartialContent || !bytes.Equal(wLatestRange.Body.Bytes(), winBytes[:256]) {
		t.Fatalf("Range GET %s failed: status=%d len=%d", winLatestPath, wLatestRange.Code, wLatestRange.Body.Len())
	}

	// External release on /latest/macos -> 302 redirect
	wExt := env.doRaw(http.MethodGet, api+"/pub/releases/latest/macos", nil)
	if wExt.Code != http.StatusFound || wExt.Header().Get("Location") != "https://cdn.example.com/sq-4.0.20-macos.dmg" {
		t.Fatalf("external /latest/macos expected 302 redirect, got %d loc=%q", wExt.Code, wExt.Header().Get("Location"))
	}
}

func TestRelease_LargeMultipartAbove2MiBAndRealHTTPServerDeadlines(t *testing.T) {
	env := newFullTestEnv(t, nil)
	api := env.cfg.Routes.APIPrefix
	console := api + env.cfg.Routes.ConsolePrefix
	adminTok := env.createAdmin("admin-big@example.com", "AdminPass123!")

	// 1. JSON POST to /releases > 2 MiB MUST still be rejected with 413
	bigJSON := `{"platform":"windows","version":"1.0.0","external_url":"https://example.com/a.exe","release_notes":"` + strings.Repeat("x", int(middleware.DefaultAPIBodyLimit)+4096) + `"}`
	reqBigJSON := httptest.NewRequest(http.MethodPost, console+"/releases", strings.NewReader(bigJSON))
	reqBigJSON.Header.Set("Content-Type", "application/json")
	reqBigJSON.Header.Set(env.cfg.Auth.HeaderName, adminTok)
	wBigJSON := httptest.NewRecorder()
	env.router.ServeHTTP(wBigJSON, reqBigJSON)
	if wBigJSON.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized JSON POST /releases expected 413, got %d", wBigJSON.Code)
	}

	// 2. Multipart upload > 2 MiB (2.5 MiB) MUST succeed over real httptest.NewServer (verifies ResponseController.Unwrap too!)
	srv := httptest.NewServer(env.router)
	defer srv.Close()

	bigExe, bigSHA := makeFakeEXE((2<<20)+(512<<10), 42)
	buf, ct := buildMultipartUpload(t, map[string]string{
		"platform": "windows",
		"version":  "4.0.21",
		"active":   "true",
	}, "file", "sq-4.0.21-windows.exe", bigExe, false)

	req, err := http.NewRequest(http.MethodPost, srv.URL+console+"/releases", buf)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", ct)
	req.Header.Set(env.cfg.Auth.HeaderName, adminTok)

	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("upload over httptest.Server failed: %v", err)
	}
	defer res.Body.Close()
	rawBody, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for 2.5 MiB multipart release upload, got %d body=%s", res.StatusCode, string(rawBody))
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		t.Fatalf("unmarshal upload response: %v", err)
	}
	item := mustMap(t, parsed["data"])
	if item["sha256"] != bigSHA || int64(item["file_size"].(float64)) != int64(len(bigExe)) {
		t.Fatalf("unexpected 2.5 MiB upload result: %+v", item)
	}

	// Download back over real HTTP server
	dlRes, err := srv.Client().Get(srv.URL + api + "/pub/releases/latest/windows")
	if err != nil {
		t.Fatalf("download over httptest.Server failed: %v", err)
	}
	defer dlRes.Body.Close()
	dlBytes, _ := io.ReadAll(dlRes.Body)
	if dlRes.StatusCode != http.StatusOK || !bytes.Equal(dlBytes, bigExe) {
		t.Fatalf("real HTTP download mismatch: status=%d len=%d want=%d", dlRes.StatusCode, len(dlBytes), len(bigExe))
	}
}

func TestConfig_ResolveReleasesDir(t *testing.T) {
	// 1. Explicit env override
	t.Run("env_override", func(t *testing.T) {
		custom := filepath.Join(t.TempDir(), "custom-releases")
		t.Setenv("YABOX_RELEASES_DIR", custom)
		cfg, err := config.LoadBytes(nil)
		if err != nil {
			t.Fatalf("LoadBytes: %v", err)
		}
		if got := cfg.ResolveReleasesDir(); got != filepath.Clean(custom) {
			t.Fatalf("ResolveReleasesDir = %q, want %q", got, filepath.Clean(custom))
		}
	})

	// 2. SQLite DSN file path -> <dir>/releases
	t.Run("sqlite_dsn_dir", func(t *testing.T) {
		base := t.TempDir()
		cfg := config.Default()
		cfg.Database.Driver = "sqlite"
		cfg.Database.DSN = filepath.Join(base, "app.db")
		want := filepath.Join(base, "releases")
		if got := cfg.ResolveReleasesDir(); got != want {
			t.Fatalf("ResolveReleasesDir = %q, want %q", got, want)
		}
	})

	// 3. In-memory SQLite -> fallback (never ":memory:/releases")
	t.Run("sqlite_memory_fallback", func(t *testing.T) {
		cfg := config.Default()
		cfg.Database.Driver = "sqlite"
		cfg.Database.DSN = ":memory:"
		got := cfg.ResolveReleasesDir()
		if strings.Contains(got, ":memory:") {
			t.Fatalf("ResolveReleasesDir leaked :memory: -> %q", got)
		}
	})
}
