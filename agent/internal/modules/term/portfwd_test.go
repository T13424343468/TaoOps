package term

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newPf(t *testing.T) *PortFwdManager {
	t.Helper()
	return NewPortFwdManager(filepath.Join(t.TempDir(), "portfwd", "rules.json"))
}

func TestPortFwdAddValidation(t *testing.T) {
	m := newPf(t)
	cases := []struct{ name, mode, listen, target string }{
		{"", "local", "127.0.0.1:8080", "127.0.0.1:3306"},
		{"x", "bogus", "127.0.0.1:8080", "127.0.0.1:3306"},
		{"x", "local", "no-port", "127.0.0.1:3306"},
		{"x", "local", "127.0.0.1:99999", "127.0.0.1:3306"},
		{"x", "local", "127.0.0.1:8080", "bad-target"},
	}
	for _, c := range cases {
		if _, err := m.Add(c.name, c.mode, c.listen, c.target); err == nil {
			t.Fatalf("Add(%+v) should fail", c)
		}
	}
}

func TestPortFwdRemoveNotFound(t *testing.T) {
	m := newPf(t)
	if err := m.Remove("pf-404"); err == nil {
		t.Fatal("remove unknown rule should fail")
	}
}

func TestPortFwdSetEnabledUnknown(t *testing.T) {
	m := newPf(t)
	if err := m.SetEnabled("pf-404", true); err == nil {
		t.Fatal("enable unknown rule should fail")
	}
}

func TestPortFwdLoadCorrupt(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(p, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewPortFwdManager(p)
	if err := m.Load(); err == nil {
		t.Fatal("corrupt rules should error")
	}
}

// Missing rules.json means an empty rule set, not an error (WP31 可达臂清账).
func TestPortFwdLoadMissing(t *testing.T) {
	m := NewPortFwdManager(filepath.Join(t.TempDir(), "missing", "rules.json"))
	if err := m.Load(); err != nil {
		t.Fatalf("missing rules should be empty set, got %v", err)
	}
	if len(m.Status()) != 0 {
		t.Fatal("missing rules should yield no rules")
	}
}

// TestPortFwdLiveFire exercises the real TCP forwarding path: a real
// HTTP server behind the target, a forwarder in front, and a client
// that only sees the listen side. Gated like other live-fire tests.
func TestPortFwdLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_PORTFWD_LIVE") != "1" {
		t.Skip("live-fire gate: set TAOOPS_PORTFWD_LIVE=1")
	}
	// Real backend: an HTTP server on an ephemeral port.
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "portfwd-live-fire")
	}))
	defer backend.Close()
	backendAddr := backend.Listener.Addr().String()

	m := newPf(t)
	rule, err := m.Add("web-forward", "local", "127.0.0.1:0-placeholder", backendAddr)
	if err == nil {
		t.Fatal("placeholder addr should fail validation")
	}

	// Real listen port: pick a free one.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listenAddr := ln.Addr().String()
	_ = ln.Close()

	rule, err = m.Add("web-forward", "local", listenAddr, backendAddr)
	if err != nil {
		t.Fatal(err)
	}

	// Enable → real forwarder starts.
	if err := m.SetEnabled(rule.ID, true); err != nil {
		t.Fatal(err)
	}
	// Status shows running.
	st := m.Status()
	if len(st) != 1 || !st[0].Running || !st[0].Enabled {
		t.Fatalf("status: %+v", st)
	}
	// WP31 可达臂清账：重复启用走 startLocked already-running 臂。
	if err := m.SetEnabled(rule.ID, true); err != nil {
		t.Fatalf("re-enable should be a no-op, got %v", err)
	}

	// Real request through the forwarder (retry: listener may need a beat).
	var body string
	for i := 0; i < 20; i++ {
		resp, err := http.Get("http://" + listenAddr)
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			body = string(b)
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if body != "portfwd-live-fire" {
		t.Fatalf("forwarded body = %q", body)
	}

	// Disable → forwarder stops; status reflects it.
	if err := m.SetEnabled(rule.ID, false); err != nil {
		t.Fatal(err)
	}
	if st := m.Status(); st[0].Running {
		t.Fatal("rule should not be running after disable")
	}

	// Persistence: a fresh manager loads the same rule set.
	m2 := NewPortFwdManager(m.RulesPath)
	if err := m2.Load(); err != nil {
		t.Fatal(err)
	}
	if len(m2.Status()) != 1 || m2.Status()[0].Name != "web-forward" {
		t.Fatalf("persisted rules: %+v", m2.Status())
	}

	// Remove works and persists.
	if err := m.Remove(rule.ID); err != nil {
		t.Fatal(err)
	}
	if len(m.Status()) != 0 {
		t.Fatal("rule should be gone")
	}
}

// TestPortFwdDeadTargetLiveFire exercises the dial-error arm of pipe: the
// forwarder accepts a real inbound conn but the target refuses; the inbound
// side must close promptly with no data. Gated like the main live-fire.
func TestPortFwdDeadTargetLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_PORTFWD_LIVE") != "1" {
		t.Skip("live-fire gate: set TAOOPS_PORTFWD_LIVE=1")
	}
	// A dead target: bound port with no acceptor... simplest is an unbound port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listenAddr := ln.Addr().String()
	_ = ln.Close()

	m := newPf(t)
	rule, err := m.Add("dead-target", "local", listenAddr, "127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(rule.ID, true); err != nil {
		t.Fatal(err)
	}
	defer m.StopAll()

	conn, err := net.DialTimeout("tcp", listenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("forwarder should accept: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 16)
	n, err := conn.Read(buf)
	if n != 0 {
		t.Fatalf("dead target should send no data, got %q", buf[:n])
	}
	if err == nil {
		t.Fatal("dead target should close the inbound conn")
	}
	_ = conn.Close()
}

func TestPortFwdStopAll(t *testing.T) {
	m := newPf(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listenAddr := ln.Addr().String()
	_ = ln.Close()
	rule, err := m.Add("r", "local", listenAddr, "127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(rule.ID, true); err != nil {
		t.Fatal(err)
	}
	m.StopAll()
	// 让 accept 协程走完 stop 关闭臂（WP31 可达臂清账），再断言。
	time.Sleep(100 * time.Millisecond)
	if st := m.Status(); st[0].Running {
		t.Fatal("StopAll should stop all forwarders")
	}
}

// WP31 可达臂清账：监听地址被占用时 SetEnabled 必须报错且回滚 Enabled。
func TestPortFwdListenConflict(t *testing.T) {
	m := newPf(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	rule, err := m.Add("conflict", "local", ln.Addr().String(), "127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(rule.ID, true); err == nil {
		t.Fatal("occupied listen addr should fail")
	}
	st := m.Status()
	if st[0].Enabled {
		t.Fatal("Enabled should roll back after listen failure")
	}
	if st[0].Running {
		t.Fatal("conflicted rule should not be running")
	}
}

func newLib(t *testing.T) *CmdLib {
	return NewCmdLib(filepath.Join(t.TempDir(), "cmdlib", "snippets.json"))
}

func TestCmdLibCRUD(t *testing.T) {
	l := newLib(t)
	s, err := l.Add("disk check", "df -h", "查看磁盘", "ops,disk")
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "snip-1" {
		t.Fatalf("id = %q", s.ID)
	}
	if err := l.Update(s.ID, "disk check v2", "df -hT", "查看磁盘", "ops"); err != nil {
		t.Fatal(err)
	}
	items := l.List()
	if len(items) != 1 || items[0].Command != "df -hT" {
		t.Fatalf("items: %+v", items)
	}
	// Persistence: fresh library sees the same snippet.
	l2 := NewCmdLib(l.Path)
	if err := l2.Load(); err != nil {
		t.Fatal(err)
	}
	if len(l2.List()) != 1 {
		t.Fatal("snippet not persisted")
	}
	if err := l2.Remove(s.ID); err != nil {
		t.Fatal(err)
	}
	if len(l2.List()) != 0 {
		t.Fatal("snippet should be gone")
	}
}

func TestCmdLibValidation(t *testing.T) {
	l := newLib(t)
	if _, err := l.Add("", "ls", "", ""); err == nil {
		t.Fatal("empty name should fail")
	}
	if _, err := l.Add("x", "  ", "", ""); err == nil {
		t.Fatal("empty command should fail")
	}
	if err := l.Update("snip-404", "n", "c", "", ""); err == nil {
		t.Fatal("update unknown should fail")
	}
	if err := l.Remove("snip-404"); err == nil {
		t.Fatal("remove unknown should fail")
	}
	// WP31 可达臂清账：Update 的 name/command 必填校验臂。
	s, err := l.Add("ok", "echo hi", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Update(s.ID, "  ", "c", "", ""); err == nil {
		t.Fatal("update empty name should fail")
	}
	if err := l.Update(s.ID, "n", "  ", "", ""); err == nil {
		t.Fatal("update empty command should fail")
	}
}

func TestCmdLibLoadCorrupt(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "snippets.json")
	if err := os.WriteFile(p, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewCmdLib(p)
	if err := l.Load(); err == nil {
		t.Fatal("corrupt snippets should error")
	}
}

// Missing snippets.json means an empty library, not an error (WP31 可达臂清账).
func TestCmdLibLoadMissing(t *testing.T) {
	l := NewCmdLib(filepath.Join(t.TempDir(), "missing", "snippets.json"))
	if err := l.Load(); err != nil {
		t.Fatalf("missing snippets should be empty library, got %v", err)
	}
	if len(l.List()) != 0 {
		t.Fatal("missing snippets should yield no items")
	}
}

func TestCmdLibListSorted(t *testing.T) {
	l := newLib(t)
	for _, n := range []string{"c", "a", "b"} {
		if _, err := l.Add(n, "echo "+n, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	items := l.List()
	if len(items) != 3 || items[0].Name != "c" || items[1].Name != "a" || items[2].Name != "b" {
		t.Fatalf("sort by id expected c,a,b: %+v", items)
	}
	data, _ := json.Marshal(items)
	if !strings.Contains(string(data), "echo a") {
		t.Fatal("marshal failed")
	}
}
