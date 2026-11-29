package db

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPmaLiveFire is the FR-B1-3 live-fire chain, gated behind
// TAOOPS_PMA_LIVE=1: real filesystem deployment of a locally constructed
// phpMyAdmin release directory (sandbox has no internet; a real upstream
// download is honestly out of scope) — deploy → config generation →
// integrity manifest → status probe → tamper detection → one-time SSO
// entry token (encrypted at rest) → removal → redeploy.
func TestPmaLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_PMA_LIVE") != "1" {
		t.Skip("live-fire: set TAOOPS_PMA_LIVE=1 to run")
	}
	root := os.Getenv("TAOOPS_PMA_LIVE_DIR")
	if root == "" {
		t.Fatal("live-fire: TAOOPS_PMA_LIVE_DIR required")
	}
	_ = os.RemoveAll(root)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}

	// ① 本地构造发行目录（模拟下载解压产物；真实下载需外网，受限标注）。
	src := filepath.Join(root, "release", "phpMyAdmin-5.2.1")
	if err := os.MkdirAll(filepath.Join(src, "libraries", "classes"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"index.php":                      "<?php // phpMyAdmin 5.2.1 entry\n",
		"libraries/core.lib.php":         "<?php // core library\n",
		"libraries/classes/Config.php":   "<?php // config class\n",
		"config.sample.inc.php":          "<?php // sample config\n",
		"TAOOPS-PMA-VERSION":             "5.2.1\n",
	}
	for rel, body := range files {
		if err := os.WriteFile(filepath.Join(src, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i * 7 % 256)
	}
	dataDir := filepath.Join(root, "data")
	installBase := filepath.Join(root, "www")
	m := NewPmaManager(dataDir, installBase, key)
	m.Now = func() time.Time { return time.Now() }

	// ② 部署：复制发行目录 + 生成托管配置 + 完整性清单。
	out, err := m.Deploy(src, "5.2.1")
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	t.Logf("deploy: %s", out)

	cfg, err := os.ReadFile(filepath.Join(m.installDir(), "config.inc.php"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	for _, want := range []string{"blowfish_secret", "signon", "BEGIN TAOOPS-PMA", "127.0.0.1"} {
		if !strings.Contains(string(cfg), want) {
			t.Fatalf("config missing %s", want)
		}
	}
	t.Logf("config.inc.php generated (%d bytes, signon auth + blowfish secret)", len(cfg))

	// ③ 状态探测：完整且健康。
	st, err := m.Status()
	if err != nil || !st.Installed || !st.Healthy || st.Version != "5.2.1" {
		t.Fatalf("status = %+v err %v", st, err)
	}
	t.Logf("status: healthy, %d files in manifest", len(m.loadState().Manifest))

	// ④ 篡改检测：改动一个发行文件后状态必须转为不健康。
	target := filepath.Join(m.installDir(), "libraries", "core.lib.php")
	body, _ := os.ReadFile(target)
	if err := os.WriteFile(target, append(body, []byte("// tampered\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	st, _ = m.Status()
	if st.Healthy || !strings.Contains(st.Reason, "integrity") {
		t.Fatalf("tampered status = %+v", st)
	}
	t.Logf("tamper detected: %s", st.Reason)

	// ⑤ 单点跳转：一次性 token 返回，落盘只有密文。
	entry, err := m.Entry()
	if err != nil {
		t.Fatalf("entry: %v", err)
	}
	if entry.Token == "" || !strings.Contains(entry.URL, "index.php") {
		t.Fatalf("entry = %+v", entry)
	}
	rawState, err := os.ReadFile(m.statePath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawState), entry.Token) {
		t.Fatal("plaintext signon token leaked to state file")
	}
	t.Logf("entry: url=%s token=<%d chars, encrypted at rest, expires %s>", entry.URL, len(entry.Token), entry.ExpiresAt)

	// ⑥ 卸载清理。
	out, err = m.Remove()
	if err != nil || !strings.Contains(out, "removed") {
		t.Fatalf("remove = %q, %v", out, err)
	}
	if _, err := os.Stat(m.installDir()); !os.IsNotExist(err) {
		t.Fatal("install dir should be gone")
	}
	t.Logf("remove: %s", out)

	// ⑦ 重装回归。
	if _, err := m.Deploy(src, "5.2.1"); err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	if st, _ := m.Status(); !st.Healthy {
		t.Fatalf("redeploy status = %+v", st)
	}
	t.Logf("redeploy: healthy again")
}
