package site

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestProxyLiveFire is the FR-B1-5 live-fire chain, gated behind
// TAOOPS_PROXY_LIVE=1 (see scripts/testenv/proxy-live-fire.sh):
// real filesystem site create → proxy add (handler path, same as bridge) →
// rendered nginx location evidence on disk → update replaces → delete →
// backup trail → rollback on invalid upstream.
func TestProxyLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_PROXY_LIVE") != "1" {
		t.Skip("live-fire: set TAOOPS_PROXY_LIVE=1 to run")
	}
	root := os.Getenv("TAOOPS_PROXY_LIVE_DIR")
	if root == "" {
		t.Fatal("live-fire: TAOOPS_PROXY_LIVE_DIR required")
	}
	confDir := filepath.Join(root, "conf")
	backupDir := filepath.Join(root, "backups")
	// 实弹测试恢复真实 PATH 查找：TestMain 为单测注入了「nginx 缺位」桩，
	// 若不恢复，本测试 ②④ 永远走桩校验、⑥ 假 nginx 分支永远不触发（2026-12-01 云真机实跑暴露）。
	execLookPath = func(bin string) (string, error) { return exec.LookPath(bin) }
	m := NewManager(confDir, backupDir)

	// ① 真实建站（反代规则挂在站点下）；幂等：上次残留先清掉（Delete 不清 proxy 边车）
	_ = m.Delete("liveproxy")
	_ = os.Remove(filepath.Join(confDir, "liveproxy.proxy.json"))
	_ = os.RemoveAll(filepath.Join(confDir, ".proxy-validate"))
	if err := m.Create("liveproxy", []string{"proxy.example.com"}, "", 80); err != nil {
		t.Fatalf("create site: %v", err)
	}

	s := NewProxyStore(confDir, backupDir)
	h := ProxyHandler(s)

	// ② 走 Handler add（与下发桥同约定：字符串 headers / 逗号 remove_headers）
	if res, err := h(map[string]any{
		"op": "add", "site": "liveproxy", "id": "r-live-1",
		"path": "/api", "upstream": "http://127.0.0.1:8080",
		"cache": "true", "headers": "X-Forwarded-Proto=https", "remove_headers": "X-Powered-By,Server",
	}); err != nil || res.ExitCode != 0 {
		t.Fatalf("proxy add: exit=%d err=%v", res.ExitCode, err)
	}
	// 规则文件真实落盘
	rulesRaw, err := os.ReadFile(filepath.Join(confDir, "liveproxy.proxy.json"))
	if err != nil {
		t.Fatalf("rules file missing on disk: %v", err)
	}
	if !strings.Contains(string(rulesRaw), `"upstream": "http://127.0.0.1:8080"`) {
		t.Fatalf("rules file missing upstream:\n%s", rulesRaw)
	}

	// ③ 渲染证据：校验配置真实存在，含 location / proxy_pass / cache / 头改写
	rendered, err := os.ReadFile(filepath.Join(confDir, ".proxy-validate", "liveproxy.conf"))
	if err != nil {
		t.Fatalf("rendered validation config missing: %v", err)
	}
	renderStr := string(rendered)
	for _, want := range []string{
		"location /api {", "proxy_pass http://127.0.0.1:8080;",
		"proxy_cache app_cache;", "proxy_cache_valid 200 10m;",
		"proxy_set_header X-Forwarded-Proto https;",
		`proxy_set_header X-Powered-By "";`,
	} {
		if !strings.Contains(renderStr, want) {
			t.Fatalf("rendered config missing %q\n%s", want, renderStr)
		}
	}

	// ④ update：换上游，规则文件同步替换
	if res, err := h(map[string]any{
		"op": "update", "site": "liveproxy", "id": "r-live-1",
		"path": "/api", "upstream": "http://127.0.0.1:9090",
	}); err != nil || res.ExitCode != 0 {
		t.Fatalf("proxy update: exit=%d err=%v", res.ExitCode, err)
	}
	rules2, err := s.LoadRules("liveproxy")
	if err != nil || len(rules2) != 1 || rules2[0].Upstream != "http://127.0.0.1:9090" {
		t.Fatalf("update not persisted: %+v err=%v", rules2, err)
	}

	// ⑤ 备份留痕：update 留一份变更前规则（首次 add 时规则文件尚不存在，无备份）
	bks, _ := filepath.Glob(filepath.Join(backupDir, "liveproxy.proxy.*.json"))
	if len(bks) < 1 {
		t.Fatalf("expected >=1 proxy backup, got %v", bks)
	}

	// ⑥ 校验失败回滚：沙箱无 nginx 时 validate 走桩校验，不会调用 Runner；
	// 造一个必失败的假 nginx 进 PATH，走真实「nginx -t 失败 → 回滚」路径。
	fakeBin := t.TempDir()
	fakeNginx := filepath.Join(fakeBin, "nginx")
	if err := os.WriteFile(fakeNginx, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath := os.Getenv("PATH")
	os.Setenv("PATH", fakeBin+string(os.PathListSeparator)+oldPath)
	s.Run = runExec
	if err := s.AddRule("liveproxy", ProxyRule{ID: "r-bad", Path: "/bad", Upstream: "http://127.0.0.1:1"}); err == nil {
		t.Fatal("expected validation failure for forced-fail nginx")
	}
	os.Setenv("PATH", oldPath) // 还原：后续 delete 的校验要走桩
	after, err := s.LoadRules("liveproxy")
	if err != nil || len(after) != 1 || after[0].ID != "r-live-1" {
		t.Fatalf("rollback failed, rules mutated: %+v err=%v", after, err)
	}
	// 强制失败那次 add 也先备份过：备份内容应是 add 前的规则（r-live-1 @ 9090）
	bks2, _ := filepath.Glob(filepath.Join(backupDir, "liveproxy.proxy.*.json"))
	if len(bks2) < 1 {
		t.Fatalf("expected >=1 proxy backup, got %v", bks2)
	}
	bkRaw, err := os.ReadFile(bks2[len(bks2)-1])
	if err != nil || !strings.Contains(string(bkRaw), "http://127.0.0.1:9090") {
		t.Fatalf("latest backup should hold pre-fail rules: %s err=%v", bkRaw, err)
	}
	s.Run = runExec

	// ⑦ delete：规则移除，文件同步
	if res, err := h(map[string]any{"op": "delete", "site": "liveproxy", "id": "r-live-1"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("proxy delete: exit=%d err=%v", res.ExitCode, err)
	}
	final, err := s.LoadRules("liveproxy")
	if err != nil || len(final) != 0 {
		t.Fatalf("delete not persisted: %+v err=%v", final, err)
	}
}
