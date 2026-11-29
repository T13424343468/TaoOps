package mail

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRunExecStdin covers the stdin branch of the real runner.
func TestRunExecStdin(t *testing.T) {
	out, _, err := runExec("cat", nil, "hello-stdin")
	if err != nil || strings.TrimSpace(out) != "hello-stdin" {
		t.Fatalf("runExec stdin = %q, %v", out, err)
	}
}

// TestSaveAccountsWriteFail covers the WriteFile error branch (path is a dir).
func TestSaveAccountsWriteFail(t *testing.T) {
	m, _ := newTestManager(t)
	if err := os.MkdirAll(m.accountsPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.AddAccount("alice", "pw123456", "example.test"); err == nil {
		t.Fatal("saveAccounts WriteFile failure should propagate")
	}
}

// TestLoadDkimCorrupt covers the Unmarshal error branch (ignored by design).
func TestLoadDkimCorrupt(t *testing.T) {
	m, _ := newTestManager(t)
	if err := os.MkdirAll(m.DataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.dkimPath(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := m.GenDkim("example.test", "mail")
	if err != nil {
		t.Fatalf("GenDkim with corrupt store: %v", err)
	}
	if key.Selector != "mail" {
		t.Fatalf("key = %+v", key)
	}
}

// TestSaveDkimWriteFail covers the saveDkim WriteFile error branch.
func TestSaveDkimWriteFail(t *testing.T) {
	m, _ := newTestManager(t)
	if err := os.MkdirAll(m.dkimPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.GenDkim("example.test", "mail"); err == nil {
		t.Fatal("saveDkim WriteFile failure should propagate")
	}
}

// TestSetupBackupDovecotFail covers the dovecot backup error branch.
func TestSetupBackupDovecotFail(t *testing.T) {
	m, _ := newTestManager(t)
	if err := os.MkdirAll(m.DovecotConf, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Setup("", "example.test"); err == nil {
		t.Fatal("dovecot backup failure should propagate")
	}
}

// TestSetupWriteConfigFails covers the writeConfig error branches via Setup.
func TestSetupWriteConfigFails(t *testing.T) {
	// Postfix config path is a directory → writeConfig read error.
	m, _ := newTestManager(t)
	if err := os.MkdirAll(m.PostfixMainCF, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Setup("", "example.test"); err == nil {
		t.Fatal("writeConfig postfix failure should propagate")
	}
	// Dovecot config path is a directory → writeConfig read error.
	m2, _ := newTestManager(t)
	if err := os.MkdirAll(m2.DovecotConf, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Setup("", "example.test"); err == nil {
		t.Fatal("writeConfig dovecot failure should propagate")
	}
}

// TestSetupPostfixReloadFailRollsBack covers the reload failure branch.
func TestSetupPostfixReloadFailRollsBack(t *testing.T) {
	m, fr := newTestManager(t)
	fr.failOn["postfix.reload"] = errors.New("reload broke")
	if _, err := m.Setup("", "example.test"); err == nil {
		t.Fatal("postfix reload failure should propagate")
	}
	// Rollback restored: managed block gone.
	data, err := os.ReadFile(m.PostfixMainCF)
	if err == nil && strings.Contains(string(data), beginMarker) {
		t.Fatal("rollback should remove managed block")
	}
}

// TestRestoreExistingBackups covers restore with readable backup files.
func TestRestoreExistingBackups(t *testing.T) {
	dir := t.TempDir()
	bak1 := filepath.Join(dir, "bak1")
	bak2 := filepath.Join(dir, "bak2")
	if err := os.WriteFile(bak1, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak2, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, _ := newTestManager(t)
	m.restore(bak1, filepath.Join(dir, "main.cf"), bak2, filepath.Join(dir, "dovecot.conf"))
	data, err := os.ReadFile(filepath.Join(dir, "main.cf"))
	if err != nil || string(data) != "one" {
		t.Fatalf("restore main = %q, %v", data, err)
	}
	data, err = os.ReadFile(filepath.Join(dir, "dovecot.conf"))
	if err != nil || string(data) != "two" {
		t.Fatalf("restore dovecot = %q, %v", data, err)
	}
	// bak2 == "" → remove branch.
	m.restore(bak1, filepath.Join(dir, "main.cf"), "", filepath.Join(dir, "dovecot.conf"))
	if _, err := os.Stat(filepath.Join(dir, "dovecot.conf")); !os.IsNotExist(err) {
		t.Fatal("restore with empty bak2 should remove target")
	}
}

// TestRelayTestInvalidRecipient covers the splitAddr(to) error branch.
func TestRelayTestInvalidRecipient(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.AddAccount("alice", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RelayTest("alice@example.test", "bad-addr", "s"); err == nil {
		t.Fatal("invalid recipient rejected")
	}
}

// TestFindDeliveredBrokenSymlink covers the open-error skip branch.
func TestFindDeliveredBrokenSymlink(t *testing.T) {
	m, _ := newTestManager(t)
	home := t.TempDir()
	m.HomeBase = home
	newDir := filepath.Join(home, "bob", "Maildir", "new")
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "gone"), filepath.Join(newDir, "broken")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.findDelivered("bob", "subject"); err == nil {
		t.Fatal("broken symlink should be skipped → not found")
	}
}

// TestFindDeliveredNoMatch covers the loop-exhausted not-found branch.
func TestFindDeliveredNoMatch(t *testing.T) {
	m, _ := newTestManager(t)
	home := t.TempDir()
	m.HomeBase = home
	newDir := filepath.Join(home, "bob", "Maildir", "new")
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newDir, "msg1"), []byte("Subject: other\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.findDelivered("bob", "wanted"); err == nil {
		t.Fatal("non-matching maildir should report not found")
	}
}

// failingEarlyServer closes the connection at a chosen stage.
type failingEarlyServer struct {
	afterGreeting bool
	multiLine     bool
	badReply      string // raw line to send instead of a proper reply
}

func (s *failingEarlyServer) Serve(conn net.Conn) {
	defer conn.Close()
	write := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	read := func() (string, error) {
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		if err != nil {
			return "", err
		}
		return string(buf[:n]), nil
	}
	if s.badReply != "" {
		write(s.badReply)
		return
	}
	write("220 fake ESMTP")
	if _, err := read(); err != nil {
		return
	}
	if s.afterGreeting {
		conn.Close()
		return
	}
	if s.multiLine {
		write("250-CONT")
		write("250 OK")
	} else {
		write("250 OK")
	}
	if _, err := read(); err != nil {
		return
	}
	write("250 OK")
	if _, err := read(); err != nil {
		return
	}
	write("250 OK")
	if _, err := read(); err != nil {
		return
	}
	write("354 go")
	if _, err := read(); err != nil {
		return
	}
	write("250 queued")
	if _, err := read(); err != nil {
		return
	}
}

func serveFake(t *testing.T, srv *failingEarlyServer) net.Listener {
	t.Helper()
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
	return ln
}

// TestSmtpSendProtocolEdges covers short reply, bad code, early close and
// multi-line replies.
func TestSmtpSendProtocolEdges(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.AddAccount("alice", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	if err := m.AddAccount("bob", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	m.PollTimeout = 300 * time.Millisecond
	cases := []*failingEarlyServer{
		{badReply: "a"},           // reply shorter than 4 bytes
		{badReply: "abc"},         // short reply
		{badReply: "xyz garbage"}, // bad code
		{afterGreeting: true},     // read error after greeting
		{multiLine: true},         // multi-line reply (then timeout on delivery)
	}
	for i, srv := range cases {
		ln := serveFake(t, srv)
		dialLn := ln
		m.Dial = func(host string, port int, timeout time.Duration) (net.Conn, error) {
			return net.DialTimeout("tcp", dialLn.Addr().String(), timeout)
		}
		_, err := m.RelayTest("alice@example.test", "bob@example.test", "s")
		if err == nil {
			t.Fatalf("case %d should fail", i)
		}
		ln.Close()
	}
}

// TestHandlerRelaySuccess covers the relay_test success branch via handler.
func TestHandlerRelaySuccess(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.AddAccount("alice", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	if err := m.AddAccount("bob", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	// Fake SMTP that completes the dialogue.
	ln := serveFake(t, &failingEarlyServer{})
	dialLn := ln
	m.Dial = func(host string, port int, timeout time.Duration) (net.Conn, error) {
		return net.DialTimeout("tcp", dialLn.Addr().String(), timeout)
	}
	m.PollTimeout = 2 * time.Second
	// Pre-seed the recipient Maildir so the poll finds the subject.
	home := t.TempDir()
	m.HomeBase = home
	newDir := filepath.Join(home, "bob", "Maildir", "new")
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newDir, "msg"), []byte("Subject: handler-subject\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := Handler(m)
	res, err := h(map[string]any{"op": "relay_test", "from": "alice@example.test", "to": "bob@example.test", "subject": "handler-subject"})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, "delivered") {
		t.Fatalf("relay_test via handler = %v, %v", res, err)
	}
	ln.Close()
}

// TestJsonResultMarshal covers the happy path of jsonResult.
func TestJsonResultMarshal(t *testing.T) {
	res, err := jsonResult(map[string]string{"k": "v"})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, "k") {
		t.Fatalf("jsonResult = %v, %v", res, err)
	}
}

var _ = fmt.Sprintf // keep fmt imported for future cases
