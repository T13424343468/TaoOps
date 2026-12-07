package fw

// 穷极补充测试覆盖度（老板令 2026-12-07）：NewManager/runExec、apply 校验与
// firewalld/失败臂、appendAudit/Audit 错误与脏行臂、RollbackLast 全臂、
// Handler 全 op 与默认 proto、toInt 全臂、Register。

import (
	"time"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taoops/agent/internal/modules/registry"
)

func newFwMgr(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	m := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) {
		return "", "", nil
	}, AuditPath: filepath.Join(dir, "audit.log"), Backend: "iptables", Now: time.Now}
	return m, dir
}

func TestNewManagerWiresRealRunner(t *testing.T) {
	m := NewManager("/tmp/taoops-fw-audit.log")
	if m.Run == nil || m.AuditPath != "/tmp/taoops-fw-audit.log" {
		t.Fatalf("NewManager wiring: %+v", m)
	}
}

func TestRunExecRealCommand(t *testing.T) {
	out, _, err := runExec("echo", []string{"fw-ok"}, "")
	if err != nil || strings.TrimSpace(out) != "fw-ok" {
		t.Fatalf("runExec: %v %q", err, out)
	}
}

func TestApplyValidationArms(t *testing.T) {
	m, _ := newFwMgr(t)
	if err := m.Allow(0, "tcp"); err == nil || !strings.Contains(err.Error(), "invalid port") {
		t.Fatalf("port-low arm: %v", err)
	}
	if err := m.Deny(70000, "tcp"); err == nil || !strings.Contains(err.Error(), "invalid port") {
		t.Fatalf("port-high arm: %v", err)
	}
	if err := m.Remove(80, "sctp"); err == nil || !strings.Contains(err.Error(), "proto") {
		t.Fatalf("proto arm: %v", err)
	}
}

func TestApplyFirewalldBackendArms(t *testing.T) {
	m, dir := newFwMgr(t)
	m.Backend = "firewalld"
	var got [][]string
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		got = append(got, append([]string{bin}, args...))
		return "", "", nil
	}
	if err := m.Allow(80, "tcp"); err != nil {
		t.Fatalf("firewalld allow: %v", err)
	}
	// firewalld 不支持 deny，走显式错误臂
	if err := m.Deny(81, "udp"); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("firewalld deny arm: %v", err)
	}
	if err := m.Remove(82, "tcp"); err != nil {
		t.Fatalf("firewalld remove: %v", err)
	}
	if len(got) != 2 || got[0][0] != "firewall-cmd" {
		t.Fatalf("firewalld calls: %v", got)
	}
	// Run 失败臂
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		return "", "boom", errors.New("exit 1")
	}
	if err := m.Allow(83, "tcp"); err == nil {
		t.Fatal("runner failure must propagate")
	}
	_ = dir
}

func TestAuditDirtyLinesAndReadError(t *testing.T) {
	m, dir := newFwMgr(t)
	// 不存在 → 空表
	entries, err := m.Audit()
	if err != nil || entries != nil {
		t.Fatalf("missing audit: %v %v", entries, err)
	}
	// 脏行跳过 + 空行跳过
	bad := "not-a-valid-line\n\n1|allow|80|tcp|iptables -x\n"
	if err := os.WriteFile(m.AuditPath, []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err = m.Audit()
	if err != nil || len(entries) != 1 || entries[0].Port != 80 {
		t.Fatalf("dirty-line audit: %v %v", entries, err)
	}
	// 读错误（路径是目录）
	m2, _ := newFwMgr(t)
	if err := os.Mkdir(m2.AuditPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Audit(); err == nil {
		t.Fatal("read error must propagate")
	}
	_ = dir
}

func TestAppendAuditError(t *testing.T) {
	m, _ := newFwMgr(t)
	if err := os.Mkdir(m.AuditPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.appendAudit(AuditEntry{Time: "t", Action: "allow", Port: 80, Proto: "tcp"}); err == nil {
		t.Fatal("append to dir must fail")
	}
}

func TestRollbackLastArms(t *testing.T) {
	m, _ := newFwMgr(t)
	// 空账
	if err := m.RollbackLast(); err == nil || !strings.Contains(err.Error(), "nothing to roll back") {
		t.Fatalf("empty arm: %v", err)
	}
	// 畸形回滚串
	if err := os.WriteFile(m.AuditPath, []byte("t|allow|80|tcp|\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.RollbackLast(); err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("malformed arm: %v", err)
	}
	// Run 失败臂
	if err := os.WriteFile(m.AuditPath, []byte("t|allow|80|tcp|iptables -D INPUT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		return "", "boom", errors.New("exit 1")
	}
	if err := m.RollbackLast(); err == nil || !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("run-fail arm: %v", err)
	}
	// 成功臂：回滚后账目去掉最后一条
	m.Run = func(bin string, args []string, stdin string) (string, string, error) { return "", "", nil }
	if err := os.WriteFile(m.AuditPath, []byte("t1|allow|80|tcp|iptables -D INPUT\nt2|allow|81|tcp|iptables -D INPUT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.RollbackLast(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	entries, err := m.Audit()
	if err != nil || len(entries) != 1 || entries[0].Port != 80 {
		t.Fatalf("post-rollback audit: %v %v", entries, err)
	}
}

func TestHandlerAllOps(t *testing.T) {
	m, _ := newFwMgr(t)
	h := Handler(m)
	// 默认 proto 空 → tcp
	if res, _ := h(map[string]any{"op": "allow", "port": 80}); res.ExitCode != 0 {
		t.Fatalf("allow default proto: %d", res.ExitCode)
	}
	if res, _ := h(map[string]any{"op": "deny", "port": 81, "proto": "udp"}); res.ExitCode != 0 {
		t.Fatalf("deny: %d", res.ExitCode)
	}
	if res, _ := h(map[string]any{"op": "remove", "port": 80}); res.ExitCode != 0 {
		t.Fatalf("remove: %d", res.ExitCode)
	}
	// 非法端口经 handler 走错误臂
	if res, _ := h(map[string]any{"op": "allow", "port": -1}); res.ExitCode != 1 {
		t.Fatalf("invalid port: %d", res.ExitCode)
	}
	// audit op
	if res, err := h(map[string]any{"op": "audit"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("audit: %d %v", res.ExitCode, err)
	}
	// rollback op（空账错误臂：用全新管理器保证账为空）
	mEmpty, _ := newFwMgr(t)
	if res, _ := Handler(mEmpty)(map[string]any{"op": "rollback"}); res.ExitCode != 1 {
		t.Fatalf("rollback empty: %d", res.ExitCode)
	}
	// 未知 op
	if res, _ := h(map[string]any{"op": "nope"}); res.ExitCode != 2 {
		t.Fatalf("unknown op: %d", res.ExitCode)
	}
}

func TestToIntArms(t *testing.T) {
	if v, ok := toInt(7); !ok || v != 7 {
		t.Fatalf("int arm: %v %v", v, ok)
	}
	if v, ok := toInt(int64(8)); !ok || v != 8 {
		t.Fatalf("int64 arm: %v %v", v, ok)
	}
	if v, ok := toInt(9.0); !ok || v != 9 {
		t.Fatalf("float64 arm: %v %v", v, ok)
	}
	if v, ok := toInt("10"); !ok || v != 10 {
		t.Fatalf("string arm: %v %v", v, ok)
	}
	if _, ok := toInt("abc"); ok {
		t.Fatal("bad string arm must fail")
	}
	if _, ok := toInt(nil); ok {
		t.Fatal("nil arm must fail")
	}
}

func TestRegisterInstallsHandler(t *testing.T) {
	r := registry.New()
	m, _ := newFwMgr(t)
	if err := Register(r, m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := Register(r, m); err != nil {
		t.Fatalf("re-Register: %v", err)
	}
}
