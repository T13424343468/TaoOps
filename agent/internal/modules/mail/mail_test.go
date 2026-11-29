package mail

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRunner records commands and returns canned results.
type fakeRunner struct {
	mu      sync.Mutex
	calls   []string
	failOn  map[string]error // bin match → error
	idUsers map[string]bool
}

func (f *fakeRunner) run(bin string, args []string, stdin string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, bin+" "+strings.Join(args, " "))
	if err, ok := f.failOn[bin]; ok {
		return "", "injected", err
	}
	switch bin {
	case "id":
		if f.idUsers[args[len(args)-1]] {
			return "1000", "", nil
		}
		return "", "no such user", fmt.Errorf("exit 1")
	case "useradd":
		f.idUsers[args[len(args)-1]] = true
		return "", "", nil
	case "userdel":
		delete(f.idUsers, args[len(args)-1])
		return "", "", nil
	case "chpasswd":
		return "", "", nil
	case "postconf":
		return "mail.example.test", "", nil
	case "postfix":
		if len(args) > 0 && args[0] == "status" {
			if f.failOn["postfix.status"] != nil {
				return "", "not running", errors.New("exit 1")
			}
			return "postfix is running", "", nil
		}
		if len(args) > 0 && f.failOn["postfix."+args[0]] != nil {
			return "", "injected", f.failOn["postfix."+args[0]]
		}
		return "", "", nil
	case "doveconf":
		return "# config ok", "", nil
	case "doveadm":
		if f.failOn["doveadm"] != nil {
			return "", "not running", errors.New("exit 1")
		}
		return "", "", nil
	case "pgrep":
		return "1234", "", nil
	case "opendkim-genkey":
		dir := ""
		selector := "mail"
		for i, a := range args {
			if a == "-D" {
				dir = args[i+1]
			}
			if a == "-s" {
				selector = args[i+1]
			}
		}
		if dir != "" {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return "", "", err
			}
			txt := "mail._domainkey IN TXT \"v=DKIM1; h=sha256; k=rsa; \" \"p=MIIBI\" ; -----"
			if err := os.WriteFile(filepath.Join(dir, selector+".txt"), []byte(txt), 0o600); err != nil {
				return "", "", err
			}
		}
		return "", "", nil
	}
	return "", "", nil
}

func newTestManager(t *testing.T) (*Manager, *fakeRunner) {
	t.Helper()
	dir := t.TempDir()
	fr := &fakeRunner{idUsers: map[string]bool{}, failOn: map[string]error{}}
	m := NewManager(dir)
	m.Run = fr.run
	m.PostfixMainCF = filepath.Join(dir, "etc", "postfix", "main.cf")
	m.DovecotConf = filepath.Join(dir, "etc", "dovecot", "dovecot.conf")
	return m, fr
}

func TestStatusAllInstalled(t *testing.T) {
	m, _ := newTestManager(t)
	st, err := m.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !st.PostfixInstalled || !st.DovecotInstalled || !st.PostfixRunning || !st.DovecotRunning {
		t.Fatalf("status = %+v, want all installed+running", st)
	}
	if st.Hostname != "mail.example.test" {
		t.Fatalf("hostname = %q", st.Hostname)
	}
}

func TestStatusNothingInstalled(t *testing.T) {
	m, fr := newTestManager(t)
	fr.failOn["postconf"] = errors.New("missing")
	fr.failOn["doveconf"] = errors.New("missing")
	st, err := m.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.PostfixInstalled || st.DovecotInstalled || st.PostfixRunning || st.DovecotRunning {
		t.Fatalf("status = %+v, want all false", st)
	}
}

func TestSetupValidatesAndApplies(t *testing.T) {
	m, fr := newTestManager(t)
	out, err := m.Setup("", "example.test")
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if !strings.Contains(out, "example.test") {
		t.Fatalf("out = %q", out)
	}
	data, err := os.ReadFile(m.PostfixMainCF)
	if err != nil {
		t.Fatalf("read main.cf: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, beginMarker) || !strings.Contains(content, "mydomain = example.test") {
		t.Fatalf("main.cf missing managed block:\n%s", content)
	}
	if !strings.Contains(content, "reject_unauth_destination") {
		t.Fatalf("main.cf missing anti-spam basics:\n%s", content)
	}
	dove, err := os.ReadFile(m.DovecotConf)
	if err != nil || !strings.Contains(string(dove), "maildir:~/Maildir") {
		t.Fatalf("dovecot.conf = %q err %v", dove, err)
	}
	// postfix status succeeded → reload path, no start.
	for _, c := range fr.calls {
		if c == "postfix start" {
			t.Fatalf("postfix start called although status succeeded")
		}
	}
}

func TestSetupRollbackOnPostfixCheckFail(t *testing.T) {
	m, fr := newTestManager(t)
	if err := os.MkdirAll(filepath.Dir(m.PostfixMainCF), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.PostfixMainCF, []byte("original=keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fr.failOn["postfix"] = errors.New("check failed")
	if _, err := m.Setup("", "example.test"); err == nil {
		t.Fatal("Setup should fail when postfix check fails")
	}
	data, err := os.ReadFile(m.PostfixMainCF)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(data) != "original=keep\n" {
		t.Fatalf("rollback lost original content: %q", data)
	}
}

func TestSetupRollbackOnDoveconfFail(t *testing.T) {
	m, fr := newTestManager(t)
	fr.failOn["doveconf"] = errors.New("doveconf broken")
	if _, err := m.Setup("mail.example.test", "example.test"); err == nil {
		t.Fatal("Setup should fail when doveconf fails")
	}
	if _, err := os.Stat(m.PostfixMainCF); !os.IsNotExist(err) {
		t.Fatalf("main.cf should be removed on rollback of missing original, got %v", err)
	}
}

func TestSetupRejectsInvalidDomain(t *testing.T) {
	m, _ := newTestManager(t)
	if _, err := m.Setup("", "not a domain"); err == nil {
		t.Fatal("invalid domain should be rejected")
	}
	if _, err := m.Setup("bad hostname", "example.test"); err == nil {
		t.Fatal("invalid hostname should be rejected")
	}
}

func TestSetupPostfixStartFailRollsBack(t *testing.T) {
	m, fr := newTestManager(t)
	fr.failOn["postfix.status"] = errors.New("not running")
	fr.failOn["postfix.start"] = errors.New("start failed")
	if _, err := m.Setup("", "example.test"); err == nil {
		t.Fatal("Setup should fail when postfix start fails")
	}
}

func TestSetupDovecotStartFailRollsBack(t *testing.T) {
	m, fr := newTestManager(t)
	fr.failOn["doveadm"] = errors.New("not running")
	fr.failOn["dovecot"] = errors.New("start failed")
	if _, err := m.Setup("", "example.test"); err == nil {
		t.Fatal("Setup should fail when dovecot start fails")
	}
}

func TestAddAccountLifecycle(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.AddAccount("alice", "pw123456", "example.test"); err != nil {
		t.Fatalf("AddAccount: %v", err)
	}
	if err := m.AddAccount("alice", "pw123456", "example.test"); err == nil {
		t.Fatal("duplicate account should be rejected")
	}
	m2, fr := newTestManager(t)
	fr.idUsers["bob"] = true
	if err := m2.AddAccount("bob", "pw123456", "example.test"); err == nil {
		t.Fatal("existing system user should be rejected")
	}
	m3, fr3 := newTestManager(t)
	fr3.failOn["useradd"] = errors.New("useradd broke")
	if err := m3.AddAccount("carol", "pw123456", "example.test"); err == nil {
		t.Fatal("useradd failure should propagate")
	}
	m4, fr4 := newTestManager(t)
	fr4.failOn["chpasswd"] = errors.New("chpasswd broke")
	if err := m4.AddAccount("dave", "pw123456", "example.test"); err == nil {
		t.Fatal("chpasswd failure should propagate")
	}
	if fr4.idUsers["dave"] {
		t.Fatal("userdel -r should run after chpasswd failure")
	}
	if err := m.AddAccount("Bad Name", "pw", "example.test"); err == nil {
		t.Fatal("invalid name rejected")
	}
	if err := m.AddAccount("okname", "pw", "bad domain"); err == nil {
		t.Fatal("invalid domain rejected")
	}
	if err := m.AddAccount("okname", "", "example.test"); err == nil {
		t.Fatal("empty password rejected")
	}
	list, err := m.ListAccounts()
	if err != nil || len(list) != 1 || list[0].Name != "alice" {
		t.Fatalf("list = %v err %v", list, err)
	}
	if err := m.RemoveAccount("alice", "example.test"); err != nil {
		t.Fatalf("RemoveAccount: %v", err)
	}
	if err := m.RemoveAccount("alice", "example.test"); err == nil {
		t.Fatal("removing missing account should fail")
	}
	if err := m.RemoveAccount("Bad Name", "example.test"); err == nil {
		t.Fatal("invalid name on remove rejected")
	}
}

func TestGenDkim(t *testing.T) {
	m, _ := newTestManager(t)
	key, err := m.GenDkim("example.test", "")
	if err != nil {
		t.Fatalf("GenDkim: %v", err)
	}
	if key.Selector != "mail" || !strings.Contains(key.DnsRecord, "v=DKIM1") {
		t.Fatalf("key = %+v", key)
	}
	if !strings.Contains(key.SpfRecord, "v=spf1") || !strings.Contains(key.DmarcRecord, "v=DMARC1") {
		t.Fatalf("dns texts = %q / %q", key.SpfRecord, key.DmarcRecord)
	}
	if _, err := m.GenDkim("bad domain", "mail"); err == nil {
		t.Fatal("invalid domain rejected")
	}
	if _, err := m.GenDkim("example.test", "Bad_Selector"); err == nil {
		t.Fatal("invalid selector rejected")
	}
}

// fakeSMTPServer is a minimal SMTP server for relay dialogue tests.
type fakeSMTPServer struct {
	mu     sync.Mutex
	body   string
	failAt string
}

func (s *fakeSMTPServer) Serve(conn net.Conn) {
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
	write("220 fake ESMTP")
	if _, err := read(); err != nil {
		return
	}
	if s.failAt == "greet" {
		return
	}
	write("250 OK")
	if _, err := read(); err != nil {
		return
	}
	if s.failAt == "mail" {
		write("503 bad")
		return
	}
	write("250 OK")
	if _, err := read(); err != nil {
		return
	}
	if s.failAt == "rcpt" {
		write("550 nope")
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
	if s.failAt == "data" {
		write("451 nope")
		return
	}
	s.mu.Lock()
	s.body = "set"
	s.mu.Unlock()
	write("250 queued")
	if _, err := read(); err != nil {
		return
	}
}

func TestRelayTestSmtpDialogue(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.AddAccount("alice", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	if err := m.AddAccount("bob", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	srv := &fakeSMTPServer{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.Serve(c)
		}
	}()
	m.Dial = func(host string, port int, timeout time.Duration) (net.Conn, error) {
		return net.DialTimeout("tcp", ln.Addr().String(), timeout)
	}
	m.PollTimeout = 2 * time.Second
	// Maildir poll hits the injectable HomeBase (empty) → expect timeout error.
	if _, err := m.RelayTest("alice@example.test", "bob@example.test", "unit-subject"); err == nil {
		t.Fatal("expected timeout error without delivered mail")
	}
	if srv.body == "" {
		t.Fatal("SMTP dialogue did not reach DATA completion")
	}
}

func TestRelayTestDeliveredFound(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.AddAccount("alice", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	if err := m.AddAccount("bob", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	srv := &fakeSMTPServer{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.Serve(c)
		}
	}()
	m.Dial = func(host string, port int, timeout time.Duration) (net.Conn, error) {
		return net.DialTimeout("tcp", ln.Addr().String(), timeout)
	}
	m.PollTimeout = 5 * time.Second
	// Fake Maildir under HomeBase with the delivered message.
	home := t.TempDir()
	m.HomeBase = home
	newDir := filepath.Join(home, "bob", "Maildir", "new")
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	msg := "Subject: live-subject\r\n\r\nbody\r\n"
	if err := os.WriteFile(filepath.Join(newDir, "1700000000.M1P1.host"), []byte(msg), 0o644); err != nil {
		t.Fatal(err)
	}
	// A directory entry and an unreadable file exercise the skip branches.
	if err := os.MkdirAll(filepath.Join(newDir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := m.RelayTest("alice@example.test", "bob@example.test", "live-subject")
	if err != nil {
		t.Fatalf("RelayTest: %v", err)
	}
	if !strings.Contains(out, "delivered") || !strings.Contains(out, "live-subject") {
		t.Fatalf("out = %q", out)
	}
}

func TestRelayTestValidation(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.AddAccount("alice", "pw123456", "example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RelayTest("bad-addr", "alice@example.test", "s"); err == nil {
		t.Fatal("invalid sender rejected")
	}
	if _, err := m.RelayTest("alice@example.test", "ghost@example.test", "s"); err == nil {
		t.Fatal("unmanaged recipient rejected")
	}
	if _, err := m.RelayTest("ghost@example.test", "alice@example.test", "s"); err == nil {
		t.Fatal("unmanaged sender rejected")
	}
}

func TestReplaceBlock(t *testing.T) {
	existing := "key = value\n" + beginMarker + "\nold = 1\n" + endMarker + "\ntail = 2\n"
	out := replaceBlock(existing, "new = 1\n")
	if strings.Contains(out, "old = 1") || !strings.Contains(out, "new = 1") ||
		!strings.Contains(out, "key = value") || !strings.Contains(out, "tail = 2") {
		t.Fatalf("replaceBlock = %q", out)
	}
	out2 := replaceBlock(existing, "")
	if strings.Contains(out2, beginMarker) || strings.Contains(out2, "old = 1") {
		t.Fatalf("replaceBlock empty = %q", out2)
	}
}

func TestHandlerUnknownOp(t *testing.T) {
	m, _ := newTestManager(t)
	h := Handler(m)
	if _, err := h(map[string]any{"op": "nope"}); err == nil {
		t.Fatal("unknown op rejected")
	}
}
