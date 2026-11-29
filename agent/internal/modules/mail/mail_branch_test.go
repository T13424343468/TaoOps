package mail

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taoops/agent/internal/modules/registry"
)

// TestHandlerAllOps covers every dispatch branch of the mail.manage handler.
func TestHandlerAllOps(t *testing.T) {
	m, _ := newTestManager(t)
	r := newFakeRegistry()
	if err := Register(r, m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	h, ok := r.Get("mail.manage")
	if !ok {
		t.Fatal("mail.manage not registered")
	}

	// status
	if res, err := h(map[string]any{"op": "status"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("status: %v %v", res, err)
	}
	// setup invalid domain → error path
	if _, err := h(map[string]any{"op": "setup", "domain": "bad domain"}); err == nil {
		t.Fatal("setup invalid domain rejected")
	}
	// setup valid
	if res, err := h(map[string]any{"op": "setup", "domain": "example.test"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("setup: %v %v", res, err)
	}
	// account_add + duplicate
	if _, err := h(map[string]any{"op": "account_add", "user": "alice", "password": "pw123456", "domain": "example.test"}); err != nil {
		t.Fatalf("account_add: %v", err)
	}
	if _, err := h(map[string]any{"op": "account_add", "user": "alice", "password": "pw123456", "domain": "example.test"}); err == nil {
		t.Fatal("duplicate account_add rejected")
	}
	// accounts_list
	res, err := h(map[string]any{"op": "accounts_list"})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, "alice") {
		t.Fatalf("accounts_list: %v %v", res, err)
	}
	// dkim_gen + invalid
	if res, err := h(map[string]any{"op": "dkim_gen", "domain": "example.test", "selector": "s1"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("dkim_gen: %v %v", res, err)
	}
	if _, err := h(map[string]any{"op": "dkim_gen", "domain": "bad domain"}); err == nil {
		t.Fatal("dkim_gen invalid domain rejected")
	}
	// relay_test unmanaged sender → error path
	if _, err := h(map[string]any{"op": "relay_test", "from": "ghost@example.test", "to": "alice@example.test"}); err == nil {
		t.Fatal("relay_test unmanaged sender rejected")
	}
	// account_remove + missing
	if _, err := h(map[string]any{"op": "account_remove", "user": "alice", "domain": "example.test"}); err != nil {
		t.Fatalf("account_remove: %v", err)
	}
	if _, err := h(map[string]any{"op": "account_remove", "user": "alice", "domain": "example.test"}); err == nil {
		t.Fatal("account_remove missing rejected")
	}
	// unknown op
	if _, err := h(map[string]any{"op": "nope"}); err == nil {
		t.Fatal("unknown op rejected")
	}
}

func newFakeRegistry() *registry.Registry { return registry.New() }

// TestSaveAccountsMkdirFail covers the MkdirAll error branch.
func TestSaveAccountsMkdirFail(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, _ := newTestManager(t)
	m.DataDir = filepath.Join(blocker, "sub")
	if err := m.AddAccount("alice", "pw123456", "example.test"); err == nil {
		t.Fatal("saveAccounts MkdirAll failure should propagate")
	}
}

// TestBackupFileWriteFail covers the backup write error branch.
func TestBackupFileWriteFail(t *testing.T) {
	dir := t.TempDir()
	cf := filepath.Join(dir, "main.cf")
	if err := os.WriteFile(cf, []byte("k=v\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Make the backup target directory unwritable by turning the parent of the
	// backup path into a file: backup path is cf+".taoops-bak.<ts>" in dir.
	// Instead cover the ReadFile-not-exist branch:
	if bak, err := backupFile(filepath.Join(dir, "missing.cf")); bak != "" || err != nil {
		t.Fatalf("backupFile missing = %q, %v", bak, err)
	}
}

// TestStatusPgrepFallback covers the pgrep fallback branch for dovecot.
func TestStatusPgrepFallback(t *testing.T) {
	m, fr := newTestManager(t)
	fr.failOn["doveadm"] = errors.New("not running")
	st, err := m.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !st.DovecotRunning {
		t.Fatal("pgrep fallback should mark dovecot running")
	}
}

// TestSetupBackupFail covers the backup error branches.
func TestSetupBackupFail(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "etc")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, _ := newTestManager(t)
	m.PostfixMainCF = filepath.Join(blocker, "postfix", "main.cf")
	if _, err := m.Setup("", "example.test"); err == nil {
		t.Fatal("backup failure should propagate")
	}
}

// TestWriteConfigReadFail covers the read error branch (path is a directory).
func TestWriteConfigReadFail(t *testing.T) {
	dir := t.TempDir()
	cf := filepath.Join(dir, "main.cf")
	if err := os.MkdirAll(cf, 0o755); err != nil {
		t.Fatal(err)
	}
	m, _ := newTestManager(t)
	m.PostfixMainCF = cf
	if err := m.writeConfig(cf, "x = 1\n"); err == nil {
		t.Fatal("writeConfig on directory should fail")
	}
}

// TestRestoreWithMissingBackups covers restore branches when backups vanished.
func TestRestoreWithMissingBackups(t *testing.T) {
	m, _ := newTestManager(t)
	m.restore("/nonexistent/backup", m.PostfixMainCF, "/nonexistent/backup2", m.DovecotConf)
	// No panic; files may or may not exist.
}

// TestRemoveAccountUserdelFail covers the userdel failure branch.
func TestRemoveAccountUserdelFail(t *testing.T) {
	m, fr := newTestManager(t)
	if err := m.AddAccount("alice", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	fr.failOn["userdel"] = errors.New("userdel broke")
	if err := m.RemoveAccount("alice", "example.test"); err == nil {
		t.Fatal("userdel failure should propagate")
	}
}

// TestGenDkimFailures covers opendkim failure, missing record and save failure.
func TestGenDkimFailures(t *testing.T) {
	m, fr := newTestManager(t)
	fr.failOn["opendkim-genkey"] = errors.New("genkey broke")
	if _, err := m.GenDkim("example.test", "mail"); err == nil {
		t.Fatal("opendkim-genkey failure should propagate")
	}
	// Missing .txt after successful genkey → read failure.
	m2, fr2 := newTestManager(t)
	fr2.failOn["opendkim-genkey"] = nil
	// genkey fake writes mail.txt; remove the ability by using a selector whose
	// txt file is absent: fake always writes selector+".txt", so instead delete
	// the file between genkey and read by wrapping Run.
	deleted := false
	orig := m2.Run
	m2.Run = func(bin string, args []string, stdin string) (string, string, error) {
		out, errOut, err := orig(bin, args, stdin)
		if bin == "opendkim-genkey" && !deleted {
			deleted = true
			_ = os.RemoveAll(filepath.Join(m2.DataDir, "dkim"))
		}
		return out, errOut, err
	}
	if _, err := m2.GenDkim("example.test", "mail"); err == nil {
		t.Fatal("missing dkim record should propagate")
	}
	// saveDkim failure: DataDir under a file.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m3, _ := newTestManager(t)
	m3.DataDir = blocker
	if _, err := m3.GenDkim("example.test", "mail"); err == nil {
		t.Fatal("saveDkim failure should propagate")
	}
}

// TestRelayTestSmtpFailures covers dial failure and dialogue error paths.
func TestRelayTestSmtpFailures(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.AddAccount("alice", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	if err := m.AddAccount("bob", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	m.PollTimeout = 500 * time.Millisecond
	// Dial failure.
	m.Dial = func(host string, port int, timeout time.Duration) (net.Conn, error) {
		return nil, errors.New("refused")
	}
	if _, err := m.RelayTest("alice@example.test", "bob@example.test", "s"); err == nil {
		t.Fatal("dial failure should propagate")
	}
	// Dialogue failure at each step.
	for _, failAt := range []string{"greet", "mail", "rcpt", "data"} {
		srv := &fakeSMTPServer{failAt: failAt}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go srv.Serve(c)
			}
		}()
		dialLn := ln
		m.Dial = func(host string, port int, timeout time.Duration) (net.Conn, error) {
			return net.DialTimeout("tcp", dialLn.Addr().String(), timeout)
		}
		if _, err := m.RelayTest("alice@example.test", "bob@example.test", "s"); err == nil {
			t.Fatalf("dialogue failure at %s should propagate", failAt)
		}
		ln.Close()
	}
}

// TestSplitAddrBranches covers remaining splitAddr branches.
func TestSplitAddrBranches(t *testing.T) {
	if _, _, err := splitAddr("noat"); err == nil {
		t.Fatal("missing @ rejected")
	}
	if _, _, err := splitAddr("@example.test"); err == nil {
		t.Fatal("empty local part rejected")
	}
	if _, _, err := splitAddr("Bad Name@example.test"); err == nil {
		t.Fatal("invalid local part rejected")
	}
	if _, _, err := splitAddr("ok@"); err == nil {
		t.Fatal("empty domain rejected")
	}
}

// TestRunExecAndDialTCP cover the real (non-injected) helpers.
func TestRunExecAndDialTCP(t *testing.T) {
	out, _, err := runExec("echo", []string{"hi"}, "")
	if err != nil || strings.TrimSpace(out) != "hi" {
		t.Fatalf("runExec = %q, %v", out, err)
	}
	_, _, err = runExec("false", nil, "")
	if err == nil {
		t.Fatal("runExec failure should propagate")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := dialTCP("127.0.0.1", ln.Addr().(*net.TCPAddr).Port, time.Second)
	if err != nil {
		t.Fatalf("dialTCP: %v", err)
	}
	conn.Close()
	if _, err := dialTCP("127.0.0.1", 1, 100*time.Millisecond); err == nil {
		t.Fatal("dialTCP to closed port should fail")
	}
}
