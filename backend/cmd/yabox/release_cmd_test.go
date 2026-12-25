package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupTestReleaseConfig(t *testing.T) (cfgPath string, releasesDir string) {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")
	releasesDir = filepath.Join(tmpDir, "releases")
	cfgPath = filepath.Join(tmpDir, "config.yaml")

	yamlContent := fmt.Sprintf(`server:
  listen: "127.0.0.1:0"
database:
  driver: sqlite
  dsn: %q
  table_prefix: "v2_"
  log_level: silent
storage:
  releases_dir: %q
routes:
  api_prefix: "/gw"
  console_prefix: "/ops"
  sub_prefix: "/feed"
  node_prefix: "/edge"
  hook_prefix: "/cb"
  asset_prefix: "/static"
`, dbPath, releasesDir)

	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0o600); err != nil {
		t.Fatalf("write test config.yaml: %v", err)
	}
	return cfgPath, releasesDir
}

func writeFakeReleaseFile(t *testing.T, dir, name string, magic []byte, size int, seed byte) (string, string, int64) {
	t.Helper()
	if size < 1024 {
		size = 1024
	}
	buf := make([]byte, size)
	copy(buf, magic)
	for i := len(magic); i < size; i++ {
		buf[i] = byte((i*7 + int(seed)) % 251)
	}
	sum := sha256.Sum256(buf)
	fullPath := filepath.Join(dir, name)
	if err := os.WriteFile(fullPath, buf, 0o644); err != nil {
		t.Fatalf("write fake release file %s: %v", name, err)
	}
	return fullPath, hex.EncodeToString(sum[:]), int64(size)
}

func countDirEntries(t *testing.T, dir string) (total int, tmpFiles int) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	for _, e := range entries {
		total++
		if strings.HasPrefix(e.Name(), ".tmp-") {
			tmpFiles++
		}
	}
	return total, tmpFiles
}

func TestReleasePublishLocalEXEAndAPKAndIdempotency(t *testing.T) {
	cfgPath, releasesDir := setupTestReleaseConfig(t)
	srcDir := t.TempDir()

	exePath, exeSHA, exeSize := writeFakeReleaseFile(t, srcDir, "Yabox-1.2.3-setup.exe", []byte{'M', 'Z'}, 4096, 1)
	apkPath, apkSHA, apkSize := writeFakeReleaseFile(t, srcDir, "app-release.apk", []byte{'P', 'K', 0x03, 0x04}, 8192, 2)
	exeV2Path, exeV2SHA, _ := writeFakeReleaseFile(t, srcDir, "Yabox-1.2.4-setup.exe", []byte{'M', 'Z'}, 4096, 3)

	origin := "https://panel.example.com"

	// 1. Publish Windows MZ .exe release.
	var winOut bytes.Buffer
	if err := runReleaseTo([]string{
		"publish",
		"-c", cfgPath,
		"--platform", "windows",
		"--version", "1.2.3",
		"--description", "Windows 客户端",
		"--notes", "Initial Windows build",
		"--file", exePath,
		"--origin", origin,
	}, &winOut); err != nil {
		t.Fatalf("publish windows exe failed: %v", err)
	}

	var winRes releasePublishOutput
	if err := json.Unmarshal(winOut.Bytes(), &winRes); err != nil {
		t.Fatalf("unmarshal windows publish output: %v\nraw: %s", err, winOut.String())
	}
	if winRes.Action != "created" {
		t.Fatalf("expected action=created, got %q", winRes.Action)
	}
	if winRes.ID <= 0 || winRes.Platform != "windows" || winRes.Version != "1.2.3" {
		t.Fatalf("unexpected release identity: %+v", winRes)
	}
	if winRes.FileName != "Yabox-1.2.3-setup.exe" || winRes.FileSize != exeSize || winRes.SHA256 != exeSHA {
		t.Fatalf("unexpected file metadata: name=%s size=%d sha=%s", winRes.FileName, winRes.FileSize, winRes.SHA256)
	}
	if !winRes.Active || !winRes.DirectDownload || winRes.ForceUpdate || !winRes.FileExists {
		t.Fatalf("unexpected flags: active=%v direct=%v force=%v exists=%v",
			winRes.Active, winRes.DirectDownload, winRes.ForceUpdate, winRes.FileExists)
	}
	wantWinURL := fmt.Sprintf("%s/gw/pub/releases/dl/%d/Yabox-1.2.3-setup.exe", origin, winRes.ID)
	wantWinStable := origin + "/gw/pub/releases/latest/windows"
	if winRes.DownloadURL != wantWinURL {
		t.Fatalf("download_url = %q, want %q", winRes.DownloadURL, wantWinURL)
	}
	if winRes.StableDownloadURL != wantWinStable {
		t.Fatalf("stable_download_url = %q, want %q", winRes.StableDownloadURL, wantWinStable)
	}

	if total, tmps := countDirEntries(t, releasesDir); total != 1 || tmps != 0 {
		t.Fatalf("expected 1 stored file and 0 temp files, got total=%d tmp=%d", total, tmps)
	}

	// 2. Publish Android PK .apk with --file-name override and --force.
	var apkOut bytes.Buffer
	if err := runReleaseTo([]string{
		"publish",
		"-c", cfgPath,
		"--platform", "android",
		"--version", "2.0.0",
		"--description", "Android 客户端",
		"--notes", "Android launch",
		"--force",
		"--file", apkPath,
		"--file-name", "Yabox-2.0.0-universal.apk",
		"--origin", origin,
	}, &apkOut); err != nil {
		t.Fatalf("publish android apk failed: %v", err)
	}

	var apkRes releasePublishOutput
	if err := json.Unmarshal(apkOut.Bytes(), &apkRes); err != nil {
		t.Fatalf("unmarshal android publish output: %v", err)
	}
	if apkRes.Action != "created" || apkRes.Platform != "android" || apkRes.Version != "2.0.0" {
		t.Fatalf("unexpected android release: %+v", apkRes)
	}
	if apkRes.FileName != "Yabox-2.0.0-universal.apk" || apkRes.FileSize != apkSize || apkRes.SHA256 != apkSHA {
		t.Fatalf("unexpected android file metadata: %+v", apkRes)
	}
	if !apkRes.ForceUpdate || !apkRes.Active || !apkRes.FileExists {
		t.Fatalf("unexpected android flags: force=%v active=%v exists=%v", apkRes.ForceUpdate, apkRes.Active, apkRes.FileExists)
	}
	if !strings.HasSuffix(apkRes.DownloadURL, "/Yabox-2.0.0-universal.apk") {
		t.Fatalf("unexpected android download_url: %q", apkRes.DownloadURL)
	}

	if total, tmps := countDirEntries(t, releasesDir); total != 2 || tmps != 0 {
		t.Fatalf("expected 2 stored files and 0 temp files, got total=%d tmp=%d", total, tmps)
	}

	// 3. Re-publish exact same Windows .exe (same platform + version + sha256) with updated metadata.
	var repubOut bytes.Buffer
	if err := runReleaseTo([]string{
		"publish",
		"-c", cfgPath,
		"--platform", "windows",
		"--version", "1.2.3",
		"--description", "Windows 正式版",
		"--notes", "Updated release notes",
		"--force",
		"--file", exePath,
		"--origin", origin,
	}, &repubOut); err != nil {
		t.Fatalf("idempotent re-publish failed: %v", err)
	}

	var repubRes releasePublishOutput
	if err := json.Unmarshal(repubOut.Bytes(), &repubRes); err != nil {
		t.Fatalf("unmarshal re-publish output: %v", err)
	}
	if repubRes.Action != "updated" {
		t.Fatalf("expected action=updated on idempotent re-publish, got %q", repubRes.Action)
	}
	if repubRes.ID != winRes.ID {
		t.Fatalf("idempotent re-publish created duplicate id=%d (want %d)", repubRes.ID, winRes.ID)
	}
	if repubRes.Description != "Windows 正式版" || repubRes.ReleaseNotes != "Updated release notes" || !repubRes.ForceUpdate || !repubRes.Active {
		t.Fatalf("idempotent metadata update not applied: %+v", repubRes)
	}
	// Must NOT leave duplicate binary or .tmp-* file in releases_dir.
	if total, tmps := countDirEntries(t, releasesDir); total != 2 || tmps != 0 {
		t.Fatalf("expected still 2 stored files and 0 temp files after idempotent re-publish, got total=%d tmp=%d", total, tmps)
	}

	// 4. Publish newer Windows 1.2.4, then re-publish 1.2.3 to confirm it reactivates idempotently.
	var winV2Out bytes.Buffer
	if err := runReleaseTo([]string{
		"publish",
		"-c", cfgPath,
		"--platform", "windows",
		"--version", "1.2.4",
		"--description", "Windows 1.2.4",
		"--file", exeV2Path,
		"--origin", origin,
	}, &winV2Out); err != nil {
		t.Fatalf("publish windows 1.2.4 failed: %v", err)
	}
	var winV2Res releasePublishOutput
	if err := json.Unmarshal(winV2Out.Bytes(), &winV2Res); err != nil {
		t.Fatalf("unmarshal win 1.2.4 output: %v", err)
	}
	if winV2Res.Action != "created" || winV2Res.ID == winRes.ID || winV2Res.SHA256 != exeV2SHA || !winV2Res.Active {
		t.Fatalf("unexpected win 1.2.4 result: %+v", winV2Res)
	}

	var rollbackOut bytes.Buffer
	if err := runReleaseTo([]string{
		"publish",
		"-c", cfgPath,
		"--platform", "windows",
		"--version", "1.2.3",
		"--file", exePath,
		"--origin", origin,
	}, &rollbackOut); err != nil {
		t.Fatalf("re-publish 1.2.3 rollback failed: %v", err)
	}
	var rollbackRes releasePublishOutput
	if err := json.Unmarshal(rollbackOut.Bytes(), &rollbackRes); err != nil {
		t.Fatalf("unmarshal rollback output: %v", err)
	}
	if rollbackRes.Action != "updated" || rollbackRes.ID != winRes.ID || !rollbackRes.Active {
		t.Fatalf("expected 1.2.3 reactivated idempotently, got %+v", rollbackRes)
	}
	// Unset --description and --notes on re-publish must preserve prior values.
	if rollbackRes.Description != "Windows 正式版" || rollbackRes.ReleaseNotes != "Updated release notes" {
		t.Fatalf("expected existing description/notes preserved, got desc=%q notes=%q", rollbackRes.Description, rollbackRes.ReleaseNotes)
	}

	// Verify list shows 3 total releases (1.2.3 active, 1.2.4 inactive, android 2.0.0 active) and config.json has 2 updates.
	var listOut bytes.Buffer
	if err := runReleaseTo([]string{"list", "-c", cfgPath, "--origin", origin}, &listOut); err != nil {
		t.Fatalf("list failed: %v", err)
	}
	var listRes releaseListOutput
	if err := json.Unmarshal(listOut.Bytes(), &listRes); err != nil {
		t.Fatalf("unmarshal list output: %v", err)
	}
	if len(listRes.Items) != 3 {
		t.Fatalf("expected 3 total releases, got %d", len(listRes.Items))
	}
	activeByPlatform := map[string]string{}
	for _, it := range listRes.Items {
		if it.Active {
			activeByPlatform[it.Platform] = it.Version
		}
	}
	if activeByPlatform["windows"] != "1.2.3" || activeByPlatform["android"] != "2.0.0" {
		t.Fatalf("unexpected active versions: %+v", activeByPlatform)
	}
}

func TestReleasePublishExternalAndValidationErrors(t *testing.T) {
	cfgPath, releasesDir := setupTestReleaseConfig(t)
	srcDir := t.TempDir()

	// Invalid magic bytes (.exe with wrong header) must fail and leak no temp files.
	badExe, _, _ := writeFakeReleaseFile(t, srcDir, "bad.exe", []byte{'N', 'O', 'P', 'E'}, 2048, 5)
	var out bytes.Buffer
	err := runReleaseTo([]string{
		"publish", "-c", cfgPath,
		"--platform", "windows",
		"--version", "1.0.0",
		"--file", badExe,
	}, &out)
	if err == nil {
		t.Fatal("expected error for invalid .exe magic bytes, got nil")
	}
	if total, tmps := countDirEntries(t, releasesDir); total != 0 || tmps != 0 {
		t.Fatalf("expected empty releasesDir after rejected upload, got total=%d tmp=%d", total, tmps)
	}

	// Mutually exclusive --file and --external-url.
	if err := runReleaseTo([]string{
		"publish", "-c", cfgPath,
		"--platform", "windows",
		"--version", "1.0.0",
		"--file", badExe,
		"--external-url", "https://cdn.example.com/app.exe",
	}, &out); err == nil {
		t.Fatal("expected error when both --file and --external-url are provided")
	}

	// Missing both --file and --external-url.
	if err := runReleaseTo([]string{
		"publish", "-c", cfgPath,
		"--platform", "windows",
		"--version", "1.0.0",
	}, &out); err == nil {
		t.Fatal("expected error when neither --file nor --external-url is provided")
	}

	// Valid external release + idempotent re-publish.
	extSHA := strings.Repeat("ab", 32)
	out.Reset()
	if err := runReleaseTo([]string{
		"publish", "-c", cfgPath,
		"--platform", "macos",
		"--version", "1.5.0",
		"--description", "macOS Universal",
		"--external-url", "https://cdn.example.com/Yabox-1.5.0.dmg",
		"--sha256", extSHA,
		"--file-size", "123456",
		"--direct=false",
	}, &out); err != nil {
		t.Fatalf("publish external release failed: %v", err)
	}
	var firstExt releasePublishOutput
	if err := json.Unmarshal(out.Bytes(), &firstExt); err != nil {
		t.Fatalf("unmarshal external publish: %v", err)
	}
	if firstExt.Action != "created" || firstExt.StorageMode != "external" || firstExt.DownloadURL != "https://cdn.example.com/Yabox-1.5.0.dmg" {
		t.Fatalf("unexpected external publish output: %+v", firstExt)
	}
	if firstExt.DirectDownload || firstExt.FileSize != 123456 || firstExt.SHA256 != extSHA {
		t.Fatalf("unexpected external metadata: %+v", firstExt)
	}

	out.Reset()
	if err := runReleaseTo([]string{
		"publish", "-c", cfgPath,
		"--platform", "macos",
		"--version", "1.5.0",
		"--notes", "Signed notarized dmg",
		"--external-url", "https://cdn.example.com/Yabox-1.5.0.dmg",
		"--sha256", extSHA,
	}, &out); err != nil {
		t.Fatalf("re-publish external release failed: %v", err)
	}
	var secondExt releasePublishOutput
	if err := json.Unmarshal(out.Bytes(), &secondExt); err != nil {
		t.Fatalf("unmarshal second external publish: %v", err)
	}
	if secondExt.Action != "updated" || secondExt.ID != firstExt.ID || secondExt.ReleaseNotes != "Signed notarized dmg" {
		t.Fatalf("expected idempotent external update, got %+v", secondExt)
	}
}

func TestReleaseSetConfigPartialMergeAndList(t *testing.T) {
	cfgPath, _ := setupTestReleaseConfig(t)
	srcDir := t.TempDir()

	exePath, exeSHA, exeSize := writeFakeReleaseFile(t, srcDir, "Yabox-win.exe", []byte{'M', 'Z'}, 2048, 10)
	apkPath, apkSHA, apkSize := writeFakeReleaseFile(t, srcDir, "Yabox-android.apk", []byte{'P', 'K', 0x03, 0x04}, 3072, 11)

	// Publish two active releases first.
	var pubOut bytes.Buffer
	if err := runReleaseTo([]string{
		"publish", "-c", cfgPath,
		"--platform", "windows", "--version", "1.0.0", "--description", "Win",
		"--file", exePath,
	}, &pubOut); err != nil {
		t.Fatalf("publish windows: %v", err)
	}
	pubOut.Reset()
	if err := runReleaseTo([]string{
		"publish", "-c", cfgPath,
		"--platform", "android", "--version", "1.0.1", "--description", "And",
		"--file", apkPath,
	}, &pubOut); err != nil {
		t.Fatalf("publish android: %v", err)
	}

	// Step 1: Set only --download-base-url on fresh DB (must NOT clobber dynamic panels/onlineSupport defaults).
	var cfgOut1 bytes.Buffer
	if err := runReleaseTo([]string{
		"set-config", "-c", cfgPath,
		"--download-base-url", "https://dl.example.com",
	}, &cfgOut1); err != nil {
		t.Fatalf("set-config step 1 failed: %v", err)
	}

	// Verify list with --origin still synthesizes dynamic panels/onlineSupport from origin while keeping download-base-url.
	var listDynamicOut bytes.Buffer
	if err := runReleaseTo([]string{
		"list", "-c", cfgPath,
		"--origin", "https://live.example.com",
	}, &listDynamicOut); err != nil {
		t.Fatalf("list after step 1 failed: %v", err)
	}
	var listDynamic releaseListOutput
	if err := json.Unmarshal(listDynamicOut.Bytes(), &listDynamic); err != nil {
		t.Fatalf("unmarshal listDynamic: %v", err)
	}
	if got := listDynamic.ClientConfig.Panels["mihomo"]; len(got) != 1 || got[0].URL != "https://live.example.com" {
		t.Fatalf("expected dynamic default panel preserved, got %+v", listDynamic.ClientConfig.Panels)
	}
	if got := listDynamic.ClientConfig.OnlineSupport; len(got) != 1 || got[0].WSBaseURL != "wss://live.example.com" {
		t.Fatalf("expected dynamic default onlineSupport preserved, got %+v", got)
	}

	// Step 2: Set --panel-type and --panels-json (preserving --download-base-url).
	var cfgOut2 bytes.Buffer
	if err := runReleaseTo([]string{
		"set-config", "-c", cfgPath,
		"--panel-type", "xboard",
		"--panels-json", `{"mihomo":[{"url":"https://panel.example.com","description":"主面板"}]}`,
		"--origin", "https://panel.example.com",
	}, &cfgOut2); err != nil {
		t.Fatalf("set-config step 2 failed: %v", err)
	}
	var gen2 map[string]any
	if err := json.Unmarshal(cfgOut2.Bytes(), &gen2); err != nil {
		t.Fatalf("unmarshal set-config step 2 output: %v\nraw: %s", err, cfgOut2.String())
	}
	if gen2["panelType"] != "xboard" {
		t.Fatalf("expected panelType=xboard, got %v", gen2["panelType"])
	}

	// Step 3: Set ONLY --online-support-json and --extra-json (must preserve panelType, panels, download_base_url).
	var cfgOut3 bytes.Buffer
	if err := runReleaseTo([]string{
		"set-config", "-c", cfgPath,
		"--online-support-json", `[{"url":"https://support.example.com","description":"在线客服","apiBaseUrl":"https://support.example.com","wsBaseUrl":"wss://support.example.com"}]`,
		"--extra-json", `{"announcement":"v1-ready","update":"must-not-override"}`,
	}, &cfgOut3); err != nil {
		t.Fatalf("set-config step 3 failed: %v", err)
	}
	var gen3 map[string]any
	if err := json.Unmarshal(cfgOut3.Bytes(), &gen3); err != nil {
		t.Fatalf("unmarshal set-config step 3 output: %v", err)
	}
	if gen3["panelType"] != "xboard" {
		t.Fatalf("panelType not preserved: %v", gen3["panelType"])
	}
	if gen3["announcement"] != "v1-ready" {
		t.Fatalf("extra_json key not merged: %v", gen3["announcement"])
	}
	panelsMap, ok := gen3["panels"].(map[string]any)
	if !ok {
		t.Fatalf("panels missing or wrong type: %T", gen3["panels"])
	}
	mihomoList, ok := panelsMap["mihomo"].([]any)
	if !ok || len(mihomoList) != 1 {
		t.Fatalf("panels.mihomo not preserved: %+v", panelsMap)
	}
	if entry, _ := mihomoList[0].(map[string]any); entry["url"] != "https://panel.example.com" {
		t.Fatalf("panels.mihomo[0].url not preserved: %+v", entry)
	}

	supportList, ok := gen3["onlineSupport"].([]any)
	if !ok || len(supportList) != 1 {
		t.Fatalf("onlineSupport missing: %+v", gen3["onlineSupport"])
	}
	if s0, _ := supportList[0].(map[string]any); s0["url"] != "https://support.example.com" || s0["wsBaseUrl"] != "wss://support.example.com" {
		t.Fatalf("unexpected onlineSupport[0]: %+v", s0)
	}

	updates, ok := gen3["update"].([]any)
	if !ok || len(updates) != 2 {
		t.Fatalf("expected 2 active update entries (never overridden by extra_json), got %+v", gen3["update"])
	}
	seenUpdate := map[string]map[string]any{}
	for _, raw := range updates {
		m, _ := raw.(map[string]any)
		plat, _ := m["platform"].(string)
		seenUpdate[plat] = m
	}
	if winU := seenUpdate["windows"]; winU == nil ||
		!strings.HasPrefix(winU["url"].(string), "https://dl.example.com/gw/pub/releases/dl/") ||
		winU["checksum"] != exeSHA ||
		int64(winU["fileSize"].(float64)) != exeSize {
		t.Fatalf("unexpected windows update entry: %+v", winU)
	}
	if andU := seenUpdate["android"]; andU == nil ||
		!strings.HasPrefix(andU["url"].(string), "https://dl.example.com/gw/pub/releases/dl/") ||
		andU["checksum"] != apkSHA ||
		int64(andU["fileSize"].(float64)) != apkSize {
		t.Fatalf("unexpected android update entry: %+v", andU)
	}

	// Step 4: Set ONLY --panel-type and verify everything else remains intact via `list`.
	var cfgOut4 bytes.Buffer
	if err := runReleaseTo([]string{
		"set-config", "-c", cfgPath,
		"--panel-type", "v2board",
	}, &cfgOut4); err != nil {
		t.Fatalf("set-config step 4 failed: %v", err)
	}

	var listOut bytes.Buffer
	if err := runReleaseTo([]string{
		"list", "-c", cfgPath,
		"--origin", "https://panel.example.com",
	}, &listOut); err != nil {
		t.Fatalf("release list failed: %v", err)
	}
	var listRes releaseListOutput
	if err := json.Unmarshal(listOut.Bytes(), &listRes); err != nil {
		t.Fatalf("unmarshal release list output: %v", err)
	}
	if len(listRes.Items) != 2 {
		t.Fatalf("expected 2 items in list, got %d", len(listRes.Items))
	}
	if listRes.ClientConfig.PanelType != "v2board" || listRes.ClientConfig.DownloadBaseURL != "https://dl.example.com" {
		t.Fatalf("unexpected client_config after partial merge: %+v", listRes.ClientConfig)
	}
	if listRes.GeneratedConfig["panelType"] != "v2board" || listRes.GeneratedConfig["announcement"] != "v1-ready" {
		t.Fatalf("unexpected generated_config from list: %+v", listRes.GeneratedConfig)
	}

	// Invalid JSON flags must return errors cleanly.
	var errOut bytes.Buffer
	if err := runReleaseTo([]string{"set-config", "-c", cfgPath, "--panels-json", `{bad-json`}, &errOut); err == nil {
		t.Fatal("expected error for malformed --panels-json")
	}
	if err := runReleaseTo([]string{"set-config", "-c", cfgPath, "--online-support-json", `{"not":"array"}`}, &errOut); err == nil {
		t.Fatal("expected error for non-array --online-support-json")
	}
	if err := runReleaseTo([]string{"set-config", "-c", cfgPath, "--extra-json", `[1,2,3]`}, &errOut); err == nil {
		t.Fatal("expected error for non-object --extra-json")
	}
}
