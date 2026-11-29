package apps

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FR-B9-1 实弹验证：真实 dpkg 列表→真实卸载（沙箱内小包）→版本切换（真实符号链接）。
// 仅在 TAOOPS_APPS_LIVE=1 时执行；普通单测环境静默跳过，不冒充实弹。
// 服务启停（systemctl）沙箱无 systemd，实弹受限，如实标注（单测桩覆盖）。
func TestAppsLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_APPS_LIVE") != "1" {
		t.Skip("live-fire gated: set TAOOPS_APPS_LIVE=1 (run scripts/testenv/apps-live-fire.sh)")
	}
	dir := os.Getenv("TAOOPS_APPS_VERSIONS_DIR")
	if dir == "" {
		dir = "/root/workspace/.local/testenv/apps-versions"
	}
	m := NewManager(dir)

	// 1. 真实 dpkg 列表（沙箱为 Debian 系，dpkg 必在）
	pkgs, err := m.List()
	if err != nil {
		t.Fatalf("live List: %v", err)
	}
	if len(pkgs) == 0 {
		t.Fatal("live List returned no packages")
	}

	// 2. 真实卸载：先确保目标小包已装（由脚本 apt-get install -y sl 保证），再经模块卸载
	if _, _, err := m.Run("dpkg", []string{"-s", "sl"}, ""); err != nil {
		t.Skip("package sl not installed (run scripts/testenv/apps-live-fire.sh to install)")
	}
	if err := m.Uninstall("sl"); err != nil {
		t.Fatalf("live Uninstall: %v", err)
	}
	if _, _, err := m.Run("dpkg", []string{"-s", "sl"}, ""); err == nil {
		t.Fatal("sl still installed after uninstall")
	}

	// 3. 版本切换：真实目录 + 真实符号链接
	root := filepath.Join(m.VersionsDir, "liveapp")
	for _, v := range []string{"1.0", "2.0"} {
		if err := os.MkdirAll(filepath.Join(root, v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SwitchVersion("liveapp", "1.0"); err != nil {
		t.Fatalf("live SwitchVersion: %v", err)
	}
	cur, err := m.CurrentVersion("liveapp")
	if err != nil || cur != "1.0" {
		t.Fatalf("live CurrentVersion = %q err %v", cur, err)
	}
	if err := m.SwitchVersion("liveapp", "2.0"); err != nil {
		t.Fatalf("live SwitchVersion: %v", err)
	}
	cur, _ = m.CurrentVersion("liveapp")
	if cur != "2.0" {
		t.Fatalf("live current after re-switch = %q", cur)
	}
	if !strings.HasPrefix(cur, "2.0") {
		t.Fatal("unreachable")
	}
}
