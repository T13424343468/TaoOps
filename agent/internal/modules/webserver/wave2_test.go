package webserver

// 第二波可达分支补齐：错误臂与后端分支逐条覆盖；
// 其余磁盘故障类臂定性为防御性不可达，入豁免清单 WP23 节。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taoops/agent/internal/modules/registry"
)

func TestDetectMultiLineVersion(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		if bin == "nginx" && args[0] == "-v" {
			return "nginx version: nginx/1.24.0\nbuilt by gcc 12\n", "", nil
		}
		return fakeRunner(calls, map[string]bool{"nginx": true}, "")(bin, args, stdin)
	}
	servers, err := m.Detect()
	if err != nil || servers[0].Version != "nginx version: nginx/1.24.0" {
		t.Fatalf("servers = %+v, err %v", servers, err)
	}
}

func TestServiceSystemctlFailure(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		if bin == "systemctl" {
			return "", "systemctl: unit not found", fmt.Errorf("exit 5")
		}
		return fakeRunner(calls, map[string]bool{"nginx": true}, "")(bin, args, stdin)
	}
	if err := m.Service("start", "nginx"); err == nil {
		t.Fatal("systemctl failure should propagate")
	}
}

func TestPhpVersionsReadError(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	// VersionsDir 是文件 → ReadDir 返回非 NotExist 错误
	if err := os.WriteFile(m.VersionsDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PhpVersions(); err == nil {
		t.Fatal("ReadDir error should propagate")
	}
}

func TestPhpSwitchTmpCollision(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	if err := os.MkdirAll(filepath.Join(m.VersionsDir, "8.2.14"), 0o755); err != nil {
		t.Fatal(err)
	}
	// current.tmp 是非空目录 → os.Remove 失败 → Symlink 前清理失败
	if err := os.MkdirAll(filepath.Join(m.VersionsDir, "current.tmp", "stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.PhpSwitch("8.2.14"); err == nil {
		t.Fatal("tmp collision should fail")
	}
}

func TestExtListPhpRunFailure(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	if err := os.MkdirAll(filepath.Join(m.VersionsDir, "8.2.14", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.VersionsDir, "8.2.14", "bin", "php"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.PhpSwitch("8.2.14"); err != nil {
		t.Fatal(err)
	}
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		if strings.HasSuffix(bin, "/php") {
			return "", "php: segfault", fmt.Errorf("exit 139")
		}
		return fakeRunner(calls, map[string]bool{"nginx": true}, "")(bin, args, stdin)
	}
	if _, err := m.ExtList(); err == nil {
		t.Fatal("php -m failure should propagate")
	}
}

func TestExtInstallRpmBackend(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		switch {
		case bin == "dpkg":
			return "", "not found", fmt.Errorf("exit 127")
		case bin == "rpm" && args[0] == "--version":
			return "RPM 4.18", "", nil
		case bin == "rpm" && args[0] == "-ivh":
			return "", "", nil
		}
		return "", "", nil
	}
	if err := m.ExtInstall("php-curl"); err != nil {
		t.Fatalf("ExtInstall rpm: %v", err)
	}
}

func TestExtInstallRpmFailure(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		switch {
		case bin == "dpkg":
			return "", "not found", fmt.Errorf("exit 127")
		case bin == "rpm" && args[0] == "--version":
			return "RPM 4.18", "", nil
		case bin == "rpm" && args[0] == "-ivh":
			return "", "rpm: install failed", fmt.Errorf("exit 1")
		}
		return "", "", nil
	}
	if err := m.ExtInstall("php-curl"); err == nil {
		t.Fatal("rpm install failure should propagate")
	}
}

func TestExtInstallNoPackageManager(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		if bin == "dpkg" || bin == "rpm" {
			return "", "not found", fmt.Errorf("exit 127")
		}
		return "", "", nil
	}
	if err := m.ExtInstall("php-curl"); err == nil {
		t.Fatal("no package manager should fail")
	}
}

func TestExtInstallDpkgFailure(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		switch {
		case bin == "dpkg" && args[0] == "--version":
			return "Debian dpkg 1.21", "", nil
		case bin == "dpkg" && args[0] == "--install":
			return "", "dpkg: error", fmt.Errorf("exit 2")
		}
		return "", "", nil
	}
	if err := m.ExtInstall("php-curl"); err == nil {
		t.Fatal("dpkg install failure should propagate")
	}
}

func TestConfigPathIsDirectory(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	// ConfPath 是目录 → ReadFile 返回非 NotExist 错误
	if err := os.MkdirAll(m.ConfPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ConfigGet(); err == nil {
		t.Fatal("ConfigGet on directory should fail")
	}
	if _, err := m.ConfigSet("x"); err == nil {
		t.Fatal("ConfigSet on directory should fail")
	}
}

func TestConfigSetBackupDirIsFile(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	if _, err := m.ConfigSet("a"); err != nil {
		t.Fatal(err)
	}
	// BackupDir 是文件 → MkdirAll 失败
	if err := os.WriteFile(m.BackupDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ConfigSet("b"); err == nil {
		t.Fatal("backup dir creation failure should propagate")
	}
}

func TestConfigSetConfParentIsFile(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	// ConfPath 父目录是文件 → 无原文件路径下 MkdirAll 失败
	if err := os.WriteFile(filepath.Dir(m.ConfPath), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ConfigSet("x"); err == nil {
		t.Fatal("conf parent as file should fail MkdirAll")
	}
}

func TestDefaultValidateNginxMkdirFailure(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	// ConfPath 父目录是文件 → nginx -t 前置 MkdirAll 失败
	parent := filepath.Dir(m.ConfPath)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(parent, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.defaultValidate("ok"); err == nil {
		t.Fatal("MkdirAll failure should propagate")
	}
}

func TestHandlerErrorArms(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true, "php-fpm": true})
	h := Handler(m)
	// 未切换版本时 php_current / ext_list 错误臂
	if _, err := h(map[string]any{"op": "php_current"}); err == nil {
		t.Fatal("php_current without versions should fail")
	}
	if _, err := h(map[string]any{"op": "ext_list"}); err == nil {
		t.Fatal("ext_list without versions should fail")
	}
	// detect 恒成功；php_versions 错误臂
	if _, err := h(map[string]any{"op": "php_versions"}); err == nil {
		t.Fatal("php_versions on empty dir should fail")
	}
	// config_get 错误臂（ConfPath 为目录）
	if err := os.MkdirAll(m.ConfPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := h(map[string]any{"op": "config_get"}); err == nil {
		t.Fatal("config_get on directory should fail")
	}
}

func TestNewManagerAndRegister(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(filepath.Join(dir, "php"), filepath.Join(dir, "conf", "webserver.conf"), filepath.Join(dir, "backup"))
	if m.Run == nil || m.VersionsDir == "" {
		t.Fatal("NewManager wiring incomplete")
	}
	if m.Now().IsZero() {
		t.Fatal("Now should default to time.Now")
	}
	r := registry.New()
	if err := Register(r, m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, ok := r.Get("webserver.manage"); !ok {
		t.Fatal("webserver.manage not registered")
	}
}
