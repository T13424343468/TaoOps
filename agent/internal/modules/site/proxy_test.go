package site

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain 统一注入 nginx 缺位：单测的站点片段含假 upstream（如 "a"），
// 真实 nginx -t 对片段必失败（无 events 节、upstream 域名不可解析），
// 真实校验由实弹脚本与生产覆盖；单测固定走桩校验臂，环境无关。
func TestMain(m *testing.M) {
	execLookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	os.Exit(m.Run())
}

func newProxyStore(t *testing.T) *ProxyStore {
	t.Helper()
	dir := t.TempDir()
	return NewProxyStore(filepath.Join(dir, "conf"), filepath.Join(dir, "backup"))
}

func TestProxyAddAndList(t *testing.T) {
	s := newProxyStore(t)
	if err := s.AddRule("app1", ProxyRule{Path: "/api", Upstream: "http://127.0.0.1:3000"}); err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	rules, err := s.LoadRules("app1")
	if err != nil || len(rules) != 1 {
		t.Fatalf("LoadRules: %v rules=%v", err, rules)
	}
	if rules[0].Path != "/api" || rules[0].Upstream != "http://127.0.0.1:3000" {
		t.Fatalf("rule = %+v", rules[0])
	}
	if rules[0].ID == "" {
		t.Fatal("rule ID should be auto-generated")
	}
}

func TestProxyAddValidation(t *testing.T) {
	s := newProxyStore(t)
	if err := s.AddRule("app1", ProxyRule{Path: "api", Upstream: "http://x"}); err == nil {
		t.Fatal("path without leading / should fail")
	}
	if err := s.AddRule("app1", ProxyRule{Path: "/api", Upstream: ""}); err == nil {
		t.Fatal("empty upstream should fail")
	}
	if err := s.AddRule("app1", ProxyRule{Path: "/api", Upstream: "ftp://x"}); err == nil {
		t.Fatal("non-http upstream should fail")
	}
}

func TestProxyDuplicatePathFails(t *testing.T) {
	s := newProxyStore(t)
	if err := s.AddRule("app1", ProxyRule{Path: "/api", Upstream: "http://a"}); err != nil {
		t.Fatalf("first AddRule: %v", err)
	}
	if err := s.AddRule("app1", ProxyRule{Path: "/api", Upstream: "http://b"}); err == nil {
		t.Fatal("duplicate path should fail")
	}
}

func TestProxyUpdateAndDelete(t *testing.T) {
	s := newProxyStore(t)
	if err := s.AddRule("app1", ProxyRule{ID: "r1", Path: "/api", Upstream: "http://a"}); err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	if err := s.UpdateRule("app1", ProxyRule{ID: "r1", Path: "/api", Upstream: "http://b", Cache: true}); err != nil {
		t.Fatalf("UpdateRule: %v", err)
	}
	rules, _ := s.LoadRules("app1")
	if rules[0].Upstream != "http://b" || !rules[0].Cache {
		t.Fatalf("updated rule = %+v", rules[0])
	}
	if err := s.UpdateRule("app1", ProxyRule{ID: "nope", Path: "/x", Upstream: "http://a"}); err == nil {
		t.Fatal("update unknown id should fail")
	}
	if err := s.DeleteRule("app1", "r1"); err != nil {
		t.Fatalf("DeleteRule: %v", err)
	}
	if rules, _ := s.LoadRules("app1"); len(rules) != 0 {
		t.Fatalf("rules after delete = %v", rules)
	}
	if err := s.DeleteRule("app1", "r1"); err == nil {
		t.Fatal("delete unknown id should fail")
	}
}

func TestProxyRollbackOnValidationFailure(t *testing.T) {
	s := newProxyStore(t)
	if err := s.AddRule("app1", ProxyRule{ID: "r1", Path: "/api", Upstream: "http://a"}); err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	// 注入校验失败（模拟 nginx -t 拒绝），规则必须回滚到原状
	s.Run = func(bin string, args []string, stdin string) (string, string, error) {
		return "", "nginx: configuration file test failed", os.ErrPermission
	}
	// 有 nginx 时走 Run；无 nginx 时走桩校验——两种路径都要能触发失败。
	// TestMain 已统一注入 nginx 缺位，这里直接改查找到假 nginx 走真实 Run 臂。
	fakeBin := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeBin, "nginx"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	origLook := execLookPath
	execLookPath = func(string) (string, error) { return filepath.Join(fakeBin, "nginx"), nil }
	defer func() { execLookPath = origLook }()
	if err := s.AddRule("app1", ProxyRule{ID: "r2", Path: "/v2", Upstream: "http://b"}); err == nil {
		t.Fatal("validation failure should propagate")
	} else if !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("error should mention rollback: %v", err)
	}
	rules, err := s.LoadRules("app1")
	if err != nil || len(rules) != 1 || rules[0].ID != "r1" {
		t.Fatalf("rules must be rolled back to pre-failure state: %v %v", rules, err)
	}
}

func TestProxyRenderConfig_LongestPathFirst(t *testing.T) {
	rules := []ProxyRule{
		{Path: "/api", Upstream: "http://a"},
		{Path: "/api/v2/specific", Upstream: "http://b"},
	}
	out := RenderProxyConfig(rules)
	if strings.Index(out, "location /api/v2/specific") > strings.Index(out, "location /api {") {
		t.Fatalf("longest path should render first:\n%s", out)
	}
	if !strings.Contains(out, "proxy_pass http://a;") || !strings.Contains(out, "proxy_pass http://b;") {
		t.Fatalf("both upstreams must render:\n%s", out)
	}
}

func TestProxyRenderCacheAndHeaders(t *testing.T) {
	rules := []ProxyRule{{
		Path: "/api", Upstream: "http://a", Cache: true,
		Headers:   map[string]string{"X-Frame-Options": "SAMEORIGIN"},
		RemoveHea: []string{"X-Powered-By"},
	}}
	out := RenderProxyConfig(rules)
	for _, want := range []string{
		"proxy_cache app_cache;", "proxy_cache_valid 200 10m;",
		"proxy_set_header X-Frame-Options SAMEORIGIN;",
		`proxy_set_header X-Powered-By "";`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("rendered config missing %q:\n%s", want, out)
		}
	}
}

func TestProxyHandlerCRUD(t *testing.T) {
	s := newProxyStore(t)
	h := ProxyHandler(s)
	res, err := h(map[string]any{"op": "add", "site": "app1", "path": "/api", "upstream": "http://a", "cache": "true", "headers": "X-A=1;X-B=2", "remove_headers": "X-Powered-By,X-Host"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("handler add: %v %v", res, err)
	}
	res, err = h(map[string]any{"op": "list", "site": "app1"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("handler list: %v %v", res, err)
	}
	var parsed struct {
		Rules []ProxyRule `json:"rules"`
	}
	if err := json.Unmarshal([]byte(res.Output), &parsed); err != nil {
		t.Fatalf("list output not JSON: %v", err)
	}
	if len(parsed.Rules) != 1 || !parsed.Rules[0].Cache {
		t.Fatalf("parsed rules = %+v", parsed.Rules)
	}
	if parsed.Rules[0].Headers["X-A"] != "1" || parsed.Rules[0].Headers["X-B"] != "2" {
		t.Fatalf("headers not parsed: %+v", parsed.Rules[0].Headers)
	}
	if len(parsed.Rules[0].RemoveHea) != 2 {
		t.Fatalf("remove_headers not parsed: %+v", parsed.Rules[0].RemoveHea)
	}
	id := parsed.Rules[0].ID
	if res, err = h(map[string]any{"op": "delete", "site": "app1", "id": id}); err != nil || res.ExitCode != 0 {
		t.Fatalf("handler delete: %v %v", res, err)
	}
	if _, err := h(map[string]any{"op": "bogus", "site": "app1"}); err == nil {
		t.Fatal("unknown op should fail")
	}
	if _, err := h(map[string]any{"op": "list"}); err == nil {
		t.Fatal("missing site should fail")
	}
}

func TestProxyBackupCreatedOnChange(t *testing.T) {
	s := newProxyStore(t)
	if err := s.AddRule("app1", ProxyRule{ID: "r1", Path: "/api", Upstream: "http://a"}); err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	if err := s.UpdateRule("app1", ProxyRule{ID: "r1", Path: "/api", Upstream: "http://b"}); err != nil {
		t.Fatalf("UpdateRule: %v", err)
	}
	entries, err := os.ReadDir(s.BackupDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("backup dir should have entries: %v", err)
	}
}
