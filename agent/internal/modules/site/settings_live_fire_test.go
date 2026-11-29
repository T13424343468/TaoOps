package site

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSiteSettingsLiveFire is the FR-B1-6 live-fire chain, gated behind
// TAOOPS_SITE_LIVE=1 (see scripts/testenv/sitesettings-live-fire.sh):
// real filesystem site create → settings_set (base64 handler path) →
// rendered config assertions → re-apply replaces old tuning block →
// backup evidence → settings_get round-trip.
func TestSiteSettingsLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_SITE_LIVE") != "1" {
		t.Skip("live-fire: set TAOOPS_SITE_LIVE=1 to run")
	}
	root := os.Getenv("TAOOPS_SITE_LIVE_DIR")
	if root == "" {
		t.Fatal("live-fire: TAOOPS_SITE_LIVE_DIR required")
	}
	confDir := filepath.Join(root, "conf")
	backupDir := filepath.Join(root, "backups")
	m := NewManager(confDir, backupDir)

	// ① 真实建站
	if err := m.Create("liveapp", []string{"live.example.com"}, "", 80); err != nil {
		t.Fatalf("create site: %v", err)
	}
	if _, err := os.Stat(filepath.Join(confDir, "liveapp.conf")); err != nil {
		t.Fatalf("site config missing on disk: %v", err)
	}

	h := Handler(m)

	// ② 走 Handler settings_set（base64 通道，与下发桥同约定）
	st := SiteSettings{
		Rewrite: "wordpress", Redirect: "https", HTTP2: true, Gzip: true,
		Timeout: 60, DirProtect: []string{"/.git"}, AuthPath: "/admin", AuthUser: "ops",
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	res, err := h(map[string]any{"op": "settings_set", "name": "liveapp", "settings_b64": base64.StdEncoding.EncodeToString(raw)})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("settings_set: exit=%d err=%v", res.ExitCode, err)
	}

	// ③ 配置落盘断言：真实文件含 gzip on / http2 / 301 / auth_basic / 禁目录
	cfg, err := os.ReadFile(filepath.Join(confDir, "liveapp.conf"))
	if err != nil {
		t.Fatal(err)
	}
	cfgStr := string(cfg)
	for _, want := range []string{
		"gzip on;", "listen 443 http2;", "return 301 https://$host$request_uri;",
		"try_files $uri $uri/ /index.php?$args;", "autoindex off;", "auth_basic \"restricted\";",
		"proxy_read_timeout 60s;", "# BEGIN TAOOPS-TUNING", "# END TAOOPS-TUNING",
	} {
		if !strings.Contains(cfgStr, want) {
			t.Fatalf("rendered config missing %q\n%s", want, cfgStr)
		}
	}

	// ④ 重应用：换一组设置，旧调优块必须被替换（不残留旧 gzip/伪静态）
	st2 := SiteSettings{Rewrite: "none", Gzip: false, HTTP2: false, Timeout: 0}
	raw2, _ := json.Marshal(st2)
	if res, err := h(map[string]any{"op": "settings_set", "name": "liveapp", "settings_b64": base64.StdEncoding.EncodeToString(raw2)}); err != nil || res.ExitCode != 0 {
		t.Fatalf("settings_set #2: exit=%d err=%v", res.ExitCode, err)
	}
	cfg2raw, err := os.ReadFile(filepath.Join(confDir, "liveapp.conf"))
	if err != nil {
		t.Fatal(err)
	}
	cfg2 := string(cfg2raw)
	if strings.Contains(cfg2, "gzip on;") || strings.Contains(cfg2, "listen 443 http2;") || strings.Contains(cfg2, "try_files") {
		t.Fatalf("stale tuning directives survived re-apply:\n%s", cfg2)
	}
	if strings.Count(cfg2, "# BEGIN TAOOPS-TUNING") != 1 {
		t.Fatalf("expected exactly one tuning block:\n%s", cfg2)
	}

	// ⑤ 备份留痕：两次 settings_set 各留一份变更前配置
	bks, err := m.ListBackups("liveapp")
	if err != nil || len(bks) < 2 {
		t.Fatalf("expected >=2 backups, got %v err=%v", bks, err)
	}

	// ⑥ settings_get 回读与落盘一致
	res3, err := h(map[string]any{"op": "settings_get", "name": "liveapp"})
	if err != nil || res3.ExitCode != 0 {
		t.Fatalf("settings_get: exit=%d err=%v", res3.ExitCode, err)
	}
	var got SiteSettings
	if err := json.Unmarshal([]byte(res3.Output), &got); err != nil {
		t.Fatalf("settings_get payload: %v", err)
	}
	if got.Rewrite != "none" || got.Gzip || got.HTTP2 || got.Timeout != 0 {
		t.Fatalf("settings round-trip mismatch: %+v", got)
	}

	// ⑦ sidecar JSON 真实存在
	if _, err := os.Stat(filepath.Join(confDir, "liveapp.settings.json")); err != nil {
		t.Fatalf("settings sidecar missing: %v", err)
	}
}
