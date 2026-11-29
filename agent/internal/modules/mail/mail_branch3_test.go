package mail

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSetupWriteConfigMkdirFail covers the writeConfig MkdirAll error branch:
// the config parent directory is a dangling symlink, so ReadFile reports the
// file as missing (ENOENT) while MkdirAll fails with ENOTDIR.
func TestSetupWriteConfigMkdirFail(t *testing.T) {
	m, _ := newTestManager(t)
	parent := filepath.Dir(m.PostfixMainCF)
	if err := os.MkdirAll(filepath.Dir(parent), 0o755); err != nil {
		t.Fatal(err)
	}
	// Target outside the subtree so ReadFile sees ENOENT (not ELOOP).
	if err := os.Symlink(filepath.Join(filepath.Dir(filepath.Dir(parent)), "gone"), parent); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Setup("", "example.test"); err == nil {
		t.Fatal("writeConfig MkdirAll failure should propagate")
	}
	// Same failure on the Dovecot config path (postfix path stays normal).
	m2, _ := newTestManager(t)
	dparent := filepath.Dir(m2.DovecotConf)
	if err := os.MkdirAll(filepath.Dir(dparent), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(filepath.Dir(filepath.Dir(dparent)), "gone2"), dparent); err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Setup("", "example.test"); err == nil {
		t.Fatal("writeConfig dovecot MkdirAll failure should propagate")
	}
}

// brokenWriteConn wraps a net.Conn and fails Write after failAfter successful
// writes, covering the smtpSend write-error branches.
type brokenWriteConn struct {
	net.Conn
	failAfter int
	n         int
}

func (c *brokenWriteConn) Write(p []byte) (int, error) {
	c.n++
	if c.n > c.failAfter {
		return 0, errors.New("injected write failure")
	}
	return c.Conn.Write(p)
}

// TestSmtpSendWriteFail covers both write-error branches of smtpSend: the
// command-step write (HELO) and the body write after DATA.
func TestSmtpSendWriteFail(t *testing.T) {
	cases := []int{0, 4} // fail on first write; fail on the body write (5th)
	for _, failAfter := range cases {
		m, _ := newTestManager(t)
		if err := m.AddAccount("alice", "pw123456", "example.test"); err != nil {
			t.Fatal(err)
		}
		if err := m.AddAccount("bob", "pw123456", "example.test"); err != nil {
			t.Fatal(err)
		}
		ln := serveFake(t, &failingEarlyServer{})
		dialLn := ln
		m.Dial = func(host string, port int, timeout time.Duration) (net.Conn, error) {
			c, err := net.DialTimeout("tcp", dialLn.Addr().String(), timeout)
			if err != nil {
				return nil, err
			}
			return &brokenWriteConn{Conn: c, failAfter: failAfter}, nil
		}
		if _, err := m.RelayTest("alice@example.test", "bob@example.test", "s"); err == nil {
			t.Fatalf("failAfter=%d: smtp write failure should propagate", failAfter)
		}
		ln.Close()
	}
}
