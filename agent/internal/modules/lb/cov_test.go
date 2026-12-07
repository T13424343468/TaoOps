package lb

// 穷极补充测试覆盖度（老板令 2026-12-07）：toInt/toBool 全臂、sanitizeName、
// hostOf/pathOf/httpProbe（httptest 真实 HTTP 探测）、writeGroup 错误臂、
// readGroup 脏片段、loadOrCreate、target 校验臂、auditChange 空账短路、
// opRemove/opDrain 校验臂、Register。

import (
	"os"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taoops/agent/internal/modules/registry"
)

func TestToIntArms(t *testing.T) {
	if v, ok := toInt(7); !ok || v != 7 {
		t.Fatalf("int: %v %v", v, ok)
	}
	if v, ok := toInt(int64(8)); !ok || v != 8 {
		t.Fatalf("int64: %v %v", v, ok)
	}
	if v, ok := toInt(9.0); !ok || v != 9 {
		t.Fatalf("float64: %v %v", v, ok)
	}
	if v, ok := toInt("10"); !ok || v != 10 {
		t.Fatalf("string: %v %v", v, ok)
	}
	if _, ok := toInt("abc"); ok {
		t.Fatal("bad string must fail")
	}
	if _, ok := toInt(nil); ok {
		t.Fatal("nil must fail")
	}
}

func TestToBoolArms(t *testing.T) {
	if !toBool(true) {
		t.Fatal("true arm")
	}
	if toBool(false) {
		t.Fatal("false arm")
	}
	if !toBool("true") || !toBool("1") {
		t.Fatal("string truthy arms")
	}
	if toBool("yes") || toBool(1) || toBool(nil) {
		t.Fatal("falsy arms")
	}
}

func TestSanitizeName(t *testing.T) {
	if got := sanitizeName("web-pool_1"); got != "web-pool_1" {
		t.Fatalf("legal name mangled: %q", got)
	}
	if got := sanitizeName("bad name/with:stuff"); strings.ContainsAny(got, " /:") {
		t.Fatalf("illegal chars not replaced: %q", got)
	}
}

func TestHostOfAndPathOf(t *testing.T) {
	if got := hostOf("http://10.0.0.1:8080/status"); got != "10.0.0.1:8080" {
		t.Fatalf("hostOf: %q", got)
	}
	if got := hostOf("https://example.com"); got != "example.com" {
		t.Fatalf("hostOf https: %q", got)
	}
	if got := pathOf("http://h/a/b"); got != "/a/b" {
		t.Fatalf("pathOf: %q", got)
	}
	if got := pathOf("http://h"); got != "/" {
		t.Fatalf("pathOf root: %q", got)
	}
}

func TestHTTPProbeRealServer(t *testing.T) {
	// 200 → 探测成功
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte("ok"))
	}))
	defer okSrv.Close()
	code, err := httpProbe(okSrv.URL, 2*time.Second)
	if err != nil || code != 200 {
		t.Fatalf("httpProbe ok: %d %v", code, err)
	}
	// 连接拒绝 → 错误
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	badURL := badSrv.URL
	badSrv.Close() // 先关再探，端口拒绝
	if _, err := httpProbe(badURL, 500*time.Millisecond); err == nil {
		t.Fatal("closed server must fail probe")
	}
}

func TestWriteGroupErrorArms(t *testing.T) {
	m, dir := newTestManager(t)
	// lbDir 不可建（父路径是文件）
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.confDir = filepath.Join(blocker, "conf") // lbDir = conf/lb，父是文件 → MkdirAll 失败
	if err := m.writeGroup(&Group{Name: "g"}); err == nil || !strings.Contains(err.Error(), "mkdir") {
		t.Fatalf("mkdir arm: %v", err)
	}
}

func TestReadGroupDirtyFragment(t *testing.T) {
	m, _ := newTestManager(t)
	// 无嵌入状态行 → 报错
	path := m.groupPath("dirty")
	if err := os.MkdirAll(m.lbDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("upstream dirty {\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readGroup(path); err == nil || !strings.Contains(err.Error(), "no embedded state") {
		t.Fatalf("dirty fragment: %v", err)
	}
	// 嵌入状态行 JSON 坏 → 同样报错
	if err := os.WriteFile(path, []byte("# {bad json\nupstream dirty {\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readGroup(path); err == nil {
		t.Fatal("bad embedded json must fail")
	}
}

func TestLoadOrCreate(t *testing.T) {
	m, _ := newTestManager(t)
	if g := m.loadOrCreate("fresh"); g == nil || g.Name != "fresh" || len(g.Backends) != 0 {
		t.Fatalf("loadOrCreate fresh: %+v", g)
	}
}

func TestTargetValidationArms(t *testing.T) {
	m, _ := newTestManager(t)
	if _, _, _, err := m.target(map[string]any{"name": "g"}); err == nil {
		t.Fatal("missing host must fail")
	}
	if _, _, _, err := m.target(map[string]any{"name": "g", "host": "h"}); err == nil {
		t.Fatal("missing port must fail")
	}
	if _, _, _, err := m.target(map[string]any{"name": "g", "host": "h", "port": 70000}); err == nil {
		t.Fatal("bad port must fail")
	}
	if _, _, _, err := m.target(map[string]any{"name": "g", "host": "h", "port": 8080}); err != nil {
		t.Fatalf("valid target: %v", err)
	}
}

func TestAuditChangeShortCircuit(t *testing.T) {
	m, _ := newTestManager(t)
	m.audit = "" // 空账路径：直接短路不落盘
	m.auditChange("add", "g", "h", 80)
}

func TestOpRemoveValidationArms(t *testing.T) {
	m, _ := newTestManager(t)
	if res, err := run(m, map[string]any{"op": "remove"}); err == nil || res.ExitCode != 2 {
		t.Fatalf("remove missing args: %d %v", res.ExitCode, err)
	}
	if res, err := run(m, map[string]any{"op": "remove", "name": "ghost", "host": "h", "port": 80}); err == nil || res.ExitCode != 1 {
		t.Fatalf("remove not-found: %d %v", res.ExitCode, err)
	}
}

func TestOpDrainValidationArms(t *testing.T) {
	m, _ := newTestManager(t)
	if res, err := run(m, map[string]any{"op": "drain", "name": "ghost", "host": "h", "port": 80}); err == nil || res.ExitCode != 1 {
		t.Fatalf("drain not-found: %d %v", res.ExitCode, err)
	}
}

func TestRegisterInstallsHandler(t *testing.T) {
	r := registry.New()
	m, _ := newTestManager(t)
	if err := Register(r, m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := Register(r, m); err != nil {
		t.Fatalf("re-Register: %v", err)
	}
}
