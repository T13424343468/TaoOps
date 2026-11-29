package site

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newSettingsMgr(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	return NewManager(filepath.Join(dir, "conf"), filepath.Join(dir, "backup"))
}

func createSite(t *testing.T, m *Manager, name string) {
	t.Helper()
	if err := m.Create(name, []string{name + ".example.com"}, "", 80); err != nil {
		t.Fatalf("create: %v", err)
	}
}

func TestGetSettings_DefaultsWhenNoSidecar(t *testing.T) {
	m := newSettingsMgr(t)
	createSite(t, m, "a")
	st, err := m.GetSettings("a")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if st.Rewrite != "none" || st.Gzip || st.HTTP2 {
		t.Fatalf("unexpected defaults: %+v", st)
	}
}

func TestGetSettings_MissingSiteFails(t *testing.T) {
	m := newSettingsMgr(t)
	if _, err := m.GetSettings("ghost"); err == nil {
		t.Fatal("expected error for missing site")
	}
}

func TestSetSettings_RendersGzipAndHttp2(t *testing.T) {
	m := newSettingsMgr(t)
	createSite(t, m, "b")
	if err := m.SetSettings("b", &SiteSettings{Rewrite: "none", Gzip: true, HTTP2: true}); err != nil {
		t.Fatalf("set: %v", err)
	}
	data, _ := os.ReadFile(m.sitePath("b"))
	cfg := string(data)
	if !strings.Contains(cfg, "gzip on;") || !strings.Contains(cfg, "http2;") {
		t.Fatalf("tuning block missing:\n%s", cfg)
	}
	if !strings.Contains(cfg, tuningBegin) || !strings.Contains(cfg, tuningEnd) {
		t.Fatal("tuning markers missing")
	}
	// sidecar 落盘
	if _, err := m.GetSettings("b"); err != nil {
		t.Fatalf("sidecar missing: %v", err)
	}
}

func TestSetSettings_RewriteTemplates(t *testing.T) {
	cases := map[string]string{
		"wordpress": "try_files $uri $uri/ /index.php?$args;",
		"thinkphp":  "rewrite ^(.*)$ /index.php?s=$1 last;",
		"laravel":   "try_files $uri $uri/ /index.php?$query_string;",
	}
	for tpl, want := range cases {
		m := newSettingsMgr(t)
		createSite(t, m, "c")
		if err := m.SetSettings("c", &SiteSettings{Rewrite: tpl}); err != nil {
			t.Fatalf("%s set: %v", tpl, err)
		}
		data, _ := os.ReadFile(m.sitePath("c"))
		if !strings.Contains(string(data), want) {
			t.Fatalf("%s: want %q in:\n%s", tpl, want, data)
		}
	}
}

func TestSetSettings_CustomRewrite_RequiresBody(t *testing.T) {
	m := newSettingsMgr(t)
	createSite(t, m, "d")
	if err := m.SetSettings("d", &SiteSettings{Rewrite: "custom"}); err == nil {
		t.Fatal("expected error: custom without body")
	}
	if err := m.SetSettings("d", &SiteSettings{Rewrite: "custom", RewriteBody: "    rewrite ^/old /new permanent;"}); err != nil {
		t.Fatalf("custom with body: %v", err)
	}
	data, _ := os.ReadFile(m.sitePath("d"))
	if !strings.Contains(string(data), "rewrite ^/old /new permanent;") {
		t.Fatalf("custom body missing:\n%s", data)
	}
}

func TestSetSettings_UnknownTemplateFails(t *testing.T) {
	m := newSettingsMgr(t)
	createSite(t, m, "e")
	if err := m.SetSettings("e", &SiteSettings{Rewrite: "nginx-bofa"}); err == nil {
		t.Fatal("expected error for unknown template")
	}
}

func TestSetSettings_RedirectHttps(t *testing.T) {
	m := newSettingsMgr(t)
	createSite(t, m, "f")
	if err := m.SetSettings("f", &SiteSettings{Rewrite: "none", Redirect: "https"}); err != nil {
		t.Fatalf("set: %v", err)
	}
	data, _ := os.ReadFile(m.sitePath("f"))
	if !strings.Contains(string(data), "return 301 https://$host$request_uri;") {
		t.Fatalf("redirect missing:\n%s", data)
	}
}

func TestSetSettings_HotlinkTimeoutAuthQuota(t *testing.T) {
	m := newSettingsMgr(t)
	createSite(t, m, "g")
	st := &SiteSettings{Rewrite: "none", Hotlink: "deny-others", Timeout: 60,
		DirProtect: []string{"/secret"}, AuthPath: "/admin", AuthUser: "ops", QuotaMB: 1024}
	if err := m.SetSettings("g", st); err != nil {
		t.Fatalf("set: %v", err)
	}
	data, _ := os.ReadFile(m.sitePath("g"))
	cfg := string(data)
	for _, want := range []string{"valid_referers", "return 403;", "proxy_read_timeout 60s;", "autoindex off;", "auth_basic \"restricted\";", "quota: 1024MB"} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("want %q in:\n%s", want, cfg)
		}
	}
}

func TestSetSettings_ValidationFailures(t *testing.T) {
	m := newSettingsMgr(t)
	createSite(t, m, "h")
	bad := []*SiteSettings{
		{Rewrite: "none", Timeout: -1},
		{Rewrite: "none", Timeout: 86401},
		{Rewrite: "none", QuotaMB: -5},
		{Rewrite: "none", AuthPath: "/admin"},               // 缺 user
		{Rewrite: "none", AuthPath: "admin", AuthUser: "u"}, // 不以 / 开头
		{Rewrite: "none", DirProtect: []string{"secret"}},   // 不以 / 开头
	}
	for i, st := range bad {
		if err := m.SetSettings("h", st); err == nil {
			t.Fatalf("case %d: expected validation error", i)
		}
	}
}

func TestSetSettings_MissingSiteFails(t *testing.T) {
	m := newSettingsMgr(t)
	if err := m.SetSettings("ghost", &SiteSettings{Rewrite: "none"}); err == nil {
		t.Fatal("expected error for missing site")
	}
}

func TestSetSettings_Reapply_ReplacesOldBlock(t *testing.T) {
	m := newSettingsMgr(t)
	createSite(t, m, "i")
	if err := m.SetSettings("i", &SiteSettings{Rewrite: "none", Gzip: true}); err != nil {
		t.Fatalf("set1: %v", err)
	}
	if err := m.SetSettings("i", &SiteSettings{Rewrite: "none", HTTP2: true}); err != nil {
		t.Fatalf("set2: %v", err)
	}
	data, _ := os.ReadFile(m.sitePath("i"))
	cfg := string(data)
	if strings.Contains(cfg, "gzip on;") {
		t.Fatal("old gzip block not stripped")
	}
	if !strings.Contains(cfg, "http2;") {
		t.Fatal("new http2 block missing")
	}
	if strings.Count(cfg, tuningBegin) != 1 {
		t.Fatalf("expected exactly one tuning block:\n%s", cfg)
	}
}

func TestSetSettings_BackupCreated(t *testing.T) {
	m := newSettingsMgr(t)
	createSite(t, m, "j")
	if err := m.SetSettings("j", &SiteSettings{Rewrite: "none", Gzip: true}); err != nil {
		t.Fatalf("set: %v", err)
	}
	backups, _ := m.ListBackups("j")
	if len(backups) == 0 {
		t.Fatal("expected backup before settings change")
	}
}

// 实弹发现：同秒两次变更时间戳相同，备份会互相覆盖。固定时钟确定性复现。
func TestSetSettings_BackupSameSecondNoClobber(t *testing.T) {
	m := newSettingsMgr(t)
	createSite(t, m, "k")
	fixed := time.Date(2026, 11, 29, 21, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return fixed }
	if err := m.SetSettings("k", &SiteSettings{Rewrite: "none", Gzip: true}); err != nil {
		t.Fatalf("set #1: %v", err)
	}
	if err := m.SetSettings("k", &SiteSettings{Rewrite: "none", Gzip: false}); err != nil {
		t.Fatalf("set #2: %v", err)
	}
	backups, _ := m.ListBackups("k")
	if len(backups) != 2 {
		t.Fatalf("same-second backups clobbered: got %d, want 2 (%v)", len(backups), backups)
	}
}

func TestRenderSettings_PureFunction(t *testing.T) {
	out := RenderSettings("server {\n}\n", &SiteSettings{Rewrite: "none", Gzip: true})
	if !strings.Contains(out, "gzip on;") {
		t.Fatalf("render missing gzip:\n%s", out)
	}
	// 空设置不改配置主体
	plain := RenderSettings("server {\n}\n", &SiteSettings{Rewrite: "none"})
	if strings.Contains(plain, "gzip") || strings.Contains(plain, "http2") {
		t.Fatalf("empty settings leaked directives:\n%s", plain)
	}
}

func TestStripTuningBlock_Idempotent(t *testing.T) {
	cfg := "server {\n    listen 80;\n}"
	with := RenderSettings(cfg, &SiteSettings{Rewrite: "none", Gzip: true})
	stripped := stripTuningBlock(with)
	if strings.Contains(stripped, tuningBegin) {
		t.Fatalf("strip failed:\n%s", stripped)
	}
	if !strings.Contains(stripped, "listen 80;") {
		t.Fatalf("original body lost:\n%s", stripped)
	}
}
