package env

// 穷极补充测试覆盖度（老板令 2026-12-07）：NewManager/runExec/Register、
// ImportPackage 后缀臂、Install 全失败臂、Detect 错误臂、Handler 未知 op 与错误臂。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taoops/agent/internal/modules/registry"
)

func TestNewManagerWiresRealRunner(t *testing.T) {
	m := NewManager("/tmp/taoops-env-pkg", "/tmp/taoops-env-opt")
	if m.Run == nil {
		t.Fatal("NewManager must wire the real runner")
	}
	if m.PackageDir != "/tmp/taoops-env-pkg" || m.InstallDir != "/tmp/taoops-env-opt" {
		t.Fatalf("dirs = %s %s", m.PackageDir, m.InstallDir)
	}
}

func TestRunExecRealCommand(t *testing.T) {
	out, stderr, err := runExec("echo", []string{"cov-ok"}, "")
	if err != nil || stderr != "" {
		t.Fatalf("runExec: %v %q", err, stderr)
	}
	if strings.TrimSpace(out) != "cov-ok" {
		t.Fatalf("out = %q", out)
	}
	if _, _, err := runExec("false", nil, ""); err == nil {
		t.Fatal("failing command must return error")
	}
}

func TestImportPackageWrongSuffix(t *testing.T) {
	m, _ := newMgr(t, nil)
	dir := t.TempDir()
	src := filepath.Join(dir, "nginx.zip")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ImportPackage("nginx", src); err == nil || !strings.Contains(err.Error(), ".tar.gz") {
		t.Fatalf("wrong-suffix arm: %v", err)
	}
}

func TestInstallFailureArms(t *testing.T) {
	// 未知环境
	m, _ := newMgr(t, nil)
	if _, err := m.Install("oracle"); err == nil {
		t.Fatal("unknown env must fail")
	}
	// 未导入包
	if _, err := m.Install("nginx"); err == nil || !strings.Contains(err.Error(), "no offline package") {
		t.Fatalf("missing package arm: %v", err)
	}
	// 解压失败（Run 对 tar 返回错误）
	m2, _ := newMgr(t, nil)
	m2.Run = func(bin string, args []string, stdin string) (string, string, error) {
		if bin == "tar" {
			return "", "tar: boom", errors.New("exit 2")
		}
		return "", "", nil
	}
	dir := t.TempDir()
	src := makePkg(t, dir, "nginx")
	if _, err := m2.ImportPackage("nginx", src); err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Install("nginx"); err == nil || !strings.Contains(err.Error(), "extract failed") {
		t.Fatalf("extract-fail arm: %v", err)
	}
	// 解压成功但缺 install.sh
	m3, _ := newMgr(t, nil)
	m3.Run = func(bin string, args []string, stdin string) (string, string, error) {
		return "", "", nil // tar 成功，且不会走到 installer
	}
	if _, err := m3.ImportPackage("nginx", src); err != nil {
		t.Fatal(err)
	}
	if _, err := m3.Install("nginx"); err == nil || !strings.Contains(err.Error(), "missing install.sh") {
		t.Fatalf("missing install.sh arm: %v", err)
	}
	// install.sh 执行失败
	m4, _ := newMgr(t, nil)
	installerPath := filepath.Join(m4.InstallDir, "nginx", "install.sh")
	m4.Run = func(bin string, args []string, stdin string) (string, string, error) {
		if bin == "tar" {
			// 假解压：真落一个 install.sh，让存在性检查通过
			if err := os.MkdirAll(filepath.Dir(installerPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(installerPath, []byte("exit 1"), 0o755); err != nil {
				t.Fatal(err)
			}
			return "", "", nil
		}
		if bin == "/bin/sh" && len(args) == 1 && strings.HasSuffix(args[0], "install.sh") {
			return "", "sh: boom", errors.New("exit 1")
		}
		return "", "", nil
	}
	if _, err := m4.ImportPackage("nginx", src); err != nil {
		t.Fatal(err)
	}
	if _, err := m4.Install("nginx"); err == nil || !strings.Contains(err.Error(), "install failed") {
		t.Fatalf("install-fail arm: %v", err)
	}
}

func TestDetectUnknownEnvAndRunnerError(t *testing.T) {
	m, _ := newMgr(t, nil)
	if _, err := m.Detect("oracle"); err == nil {
		t.Fatal("unknown env must fail")
	}
	m2, _ := newMgr(t, nil)
	m2.Run = func(bin string, args []string, stdin string) (string, string, error) {
		return "", "", errors.New("runner down")
	}
	if _, err := m2.Detect("nginx"); err == nil {
		t.Fatal("runner error must propagate")
	}
}

func TestHandlerUnknownOpAndErrorArms(t *testing.T) {
	m, _ := newMgr(t, nil)
	h := Handler(m)
	if res, _ := h(map[string]any{"op": "nope"}); res.ExitCode != 2 {
		t.Fatalf("unknown op exit = %d", res.ExitCode)
	}
	// import 失败臂：未知环境
	if res, _ := h(map[string]any{"op": "import", "env": "oracle", "src": "/x.tar.gz"}); res.ExitCode != 1 {
		t.Fatalf("import-fail exit = %d", res.ExitCode)
	}
	// install 失败臂：未导入包
	if res, _ := h(map[string]any{"op": "install", "env": "nginx"}); res.ExitCode != 1 {
		t.Fatalf("install-fail exit = %d", res.ExitCode)
	}
	// detect 失败臂：runner 错误
	m2, _ := newMgr(t, nil)
	m2.Run = func(bin string, args []string, stdin string) (string, string, error) {
		return "", "", errors.New("down")
	}
	if res, _ := Handler(m2)(map[string]any{"op": "detect", "env": "nginx"}); res.ExitCode != 1 {
		t.Fatalf("detect-fail exit = %d", res.ExitCode)
	}
}

func TestRegisterInstallsHandler(t *testing.T) {
	r := registry.New()
	m, _ := newMgr(t, nil)
	if err := Register(r, m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	// 重复注册覆盖不报错
	if err := Register(r, m); err != nil {
		t.Fatalf("re-Register: %v", err)
	}
}
