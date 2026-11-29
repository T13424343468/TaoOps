package apps

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"os"
	"strings"
	"testing"
)

func fakeRunner(calls *[]string, listOut string) Runner {
	return func(bin string, args []string, stdin string) (string, string, error) {
		*calls = append(*calls, bin+" "+strings.Join(args, " "))
		switch {
		case bin == "dpkg" && args[0] == "--version":
			return "Debian dpkg 1.21", "", nil
		case bin == "dpkg" && args[0] == "-l":
			return listOut, "", nil
		case bin == "dpkg" && args[0] == "--remove":
			return "", "", nil
		case bin == "systemctl":
			return "", "", nil
		}
		return "", "", nil
	}
}

func newMgr(t *testing.T, calls *[]string, listOut string) *Manager {
	t.Helper()
	return &Manager{Run: fakeRunner(calls, listOut), VersionsDir: t.TempDir()}
}

const dpkgOut = `Desired=Unknown/Install/Remove/Purge/Hold
ii  nginx  1.24.0  amd64  web server
rc  oldpkg 2.0     amd64  removed config
ii  git    2.43.0  amd64  dvcs
`

func TestListParsesDpkg(t *testing.T) {
	m := newMgr(t, &[]string{}, dpkgOut)
	pkgs, err := m.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(pkgs) != 2 || pkgs[0].Name != "nginx" || pkgs[0].Version != "1.24.0" || pkgs[1].Name != "git" {
		t.Fatalf("pkgs = %+v", pkgs)
	}
}

func TestListNoPackageManager(t *testing.T) {
	m := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) {
		return "", "not found", fmt.Errorf("exit 127")
	}, VersionsDir: t.TempDir()}
	if _, err := m.List(); err == nil {
		t.Fatal("List without package manager should fail")
	}
	if err := m.Uninstall("x"); err == nil {
		t.Fatal("Uninstall without package manager should fail")
	}
}

func TestServiceValidation(t *testing.T) {
	m := newMgr(t, &[]string{}, dpkgOut)
	if err := m.Service("bogus", "nginx"); err == nil {
		t.Fatal("unknown action should fail")
	}
	if err := m.Service("start", ""); err == nil {
		t.Fatal("empty unit should fail")
	}
	if err := m.Service("start", "nginx; rm -rf /"); err == nil {
		t.Fatal("unit with shell metachars should fail")
	}
	if err := m.Service("restart", "nginx"); err != nil {
		t.Fatalf("Service restart: %v", err)
	}
}

func TestUninstallValidation(t *testing.T) {
	m := newMgr(t, &[]string{}, dpkgOut)
	if err := m.Uninstall(""); err == nil {
		t.Fatal("empty name should fail")
	}
	if err := m.Uninstall("nginx && evil"); err == nil {
		t.Fatal("name with metachars should fail")
	}
	if err := m.Uninstall("nginx"); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
}

func TestVersionSwitchLifecycle(t *testing.T) {
	m := newMgr(t, &[]string{}, dpkgOut)
	if _, err := m.Versions("myapp"); err == nil {
		t.Fatal("versions of unknown app should fail")
	}
	root := filepath.Join(m.VersionsDir, "myapp")
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if err := os.MkdirAll(filepath.Join(root, v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	versions, err := m.Versions("myapp")
	if err != nil || len(versions) != 2 {
		t.Fatalf("Versions = %v, err %v", versions, err)
	}
	if err := m.SwitchVersion("myapp", "1.0.0"); err != nil {
		t.Fatalf("SwitchVersion: %v", err)
	}
	cur, err := m.CurrentVersion("myapp")
	if err != nil || cur != "1.0.0" {
		t.Fatalf("CurrentVersion = %q, err %v", cur, err)
	}
	if err := m.SwitchVersion("myapp", "9.9.9"); err == nil {
		t.Fatal("switch to unknown version should fail")
	}
	if err := m.SwitchVersion("myapp", "1.1.0"); err != nil {
		t.Fatalf("SwitchVersion: %v", err)
	}
	cur, _ = m.CurrentVersion("myapp")
	if cur != "1.1.0" {
		t.Fatalf("current after re-switch = %q", cur)
	}
}

func TestHandlerOps(t *testing.T) {
	m := newMgr(t, &[]string{}, dpkgOut)
	h := Handler(m)
	if _, err := h(map[string]any{"op": "bogus"}); err == nil {
		t.Fatal("unknown op should fail")
	}
	res, err := h(map[string]any{"op": "list"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var parsed struct {
		Packages []map[string]any `json:"packages"`
	}
	if err := json.Unmarshal([]byte(res.Output), &parsed); err != nil || len(parsed.Packages) != 2 {
		t.Fatalf("list output = %q err %v", res.Output, err)
	}
	if _, err := h(map[string]any{"op": "service", "action": "stop", "unit": "nginx"}); err != nil {
		t.Fatalf("service: %v", err)
	}
	if _, err := h(map[string]any{"op": "uninstall", "name": "git"}); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if _, err := h(map[string]any{"op": "versions", "name": "nope"}); err == nil {
		t.Fatal("versions of unknown app should fail")
	}
	root := filepath.Join(m.VersionsDir, "myapp")
	_ = os.MkdirAll(filepath.Join(root, "2.0"), 0o755)
	if _, err := h(map[string]any{"op": "version_switch", "name": "myapp", "version": "2.0"}); err != nil {
		t.Fatalf("version_switch: %v", err)
	}
}

func TestParsePkgListRpm(t *testing.T) {
	out := "nginx|1.24.0|installed\ngit|2.43.0|installed\nbadline\n"
	pkgs := parsePkgList("rpm", out)
	if len(pkgs) != 2 || pkgs[0].Name != "nginx" || pkgs[0].Status != "installed" {
		t.Fatalf("pkgs = %+v", pkgs)
	}
}

func TestRpmPaths(t *testing.T) {
	calls := &[]string{}
	m := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) {
		*calls = append(*calls, bin)
		switch {
		case bin == "dpkg":
			return "", "not found", fmt.Errorf("exit 127")
		case bin == "rpm" && args[0] == "--version":
			return "RPM 4.18", "", nil
		case bin == "rpm" && args[0] == "-qa":
			return "nginx|1.24.0|installed\n", "", nil
		case bin == "rpm" && args[0] == "erase":
			return "", "", nil
		}
		return "", "", nil
	}, VersionsDir: t.TempDir()}
	pkgs, err := m.List()
	if err != nil || len(pkgs) != 1 || pkgs[0].Name != "nginx" {
		t.Fatalf("rpm List = %+v err %v", pkgs, err)
	}
	if err := m.Uninstall("nginx"); err != nil {
		t.Fatalf("rpm Uninstall: %v", err)
	}
	if (*calls)[0] != "dpkg" || (*calls)[1] != "rpm" {
		t.Fatalf("fallback order = %v", *calls)
	}
}

func TestVersionsReadDirError(t *testing.T) {
	base := t.TempDir()
	blocker := filepath.Join(base, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Run: fakeRunner(&[]string{}, dpkgOut), VersionsDir: blocker}
	if _, err := m.Versions("x"); err == nil || strings.Contains(err.Error(), "no managed") {
		t.Fatalf("Versions should surface real error, got %v", err)
	}
}
