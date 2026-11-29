package mail

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMailLiveFire is the FR-B11-1 live-fire chain, gated behind
// TAOOPS_MAIL_LIVE=1: real Postfix/Dovecot/OpenDKIM on the local machine —
// one-shot setup (backup → validate → apply) → two real mailbox accounts →
// local SMTP relay alice→bob → Maildir delivery echo → DKIM keygen with DNS
// record texts → anti-spam basics on chain → account cleanup. External
// delivery (public MX + real domain) is out of scope and honestly annotated.
func TestMailLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_MAIL_LIVE") != "1" {
		t.Skip("live-fire: set TAOOPS_MAIL_LIVE=1 to run")
	}
	root := os.Getenv("TAOOPS_MAIL_LIVE_DIR")
	if root == "" {
		t.Fatal("live-fire: TAOOPS_MAIL_LIVE_DIR required")
	}
	dataDir := filepath.Join(root, "data")
	_ = os.RemoveAll(dataDir)
	m := NewManager(dataDir)

	// 幂等：上次运行残留的系统用户先清掉。
	for _, u := range []string{"alice", "bob"} {
		if _, err := m.runCmd("id", "-u", u); err == nil {
			if _, err := m.runCmd("userdel", "-r", u); err != nil {
				t.Fatalf("cleanup userdel %s: %v", u, err)
			}
		}
	}

	// ① 一键配置邮局。
	out, err := m.Setup("", "example.test")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	t.Logf("setup: %s", out)

	// ② 建两个真实邮箱账号。
	for _, u := range []string{"alice", "bob"} {
		if err := m.AddAccount(u, "LiveFire-2026", "example.test"); err != nil {
			t.Fatalf("account_add %s: %v", u, err)
		}
	}
	list, err := m.ListAccounts()
	if err != nil || len(list) != 2 {
		t.Fatalf("accounts_list = %v err %v", list, err)
	}

	// ③ 本机投递测试：真实 SMTP 25 端口 + Maildir 落盘回显。
	delivered, err := m.RelayTest("alice@example.test", "bob@example.test", "live-fire-mail")
	if err != nil {
		t.Fatalf("relay_test: %v", err)
	}
	t.Logf("relay_test: %s", delivered)
	if !strings.Contains(delivered, "delivered") {
		t.Fatalf("delivery not confirmed: %s", delivered)
	}

	// ④ DKIM 密钥生成与 DNS 记录文本。
	key, err := m.GenDkim("example.test", "mail")
	if err != nil {
		t.Fatalf("dkim_gen: %v", err)
	}
	for _, want := range []string{"v=DKIM1", "v=spf1", "v=DMARC1"} {
		if !strings.Contains(key.DnsRecord+key.SpfRecord+key.DmarcRecord, want) {
			t.Fatalf("dns records missing %s: %+v", want, key)
		}
	}
	t.Logf("dkim dns record: %s", key.DnsRecord)

	// ⑤ 反垃圾基础设置在链。
	mainCF, err := os.ReadFile(m.PostfixMainCF)
	if err != nil {
		t.Fatalf("read main.cf: %v", err)
	}
	for _, want := range []string{"reject_unauth_destination", "disable_vrfy_command = yes"} {
		if !strings.Contains(string(mainCF), want) {
			t.Fatalf("main.cf missing %s", want)
		}
	}

	// ⑥ 清理测试账号。
	for _, u := range []string{"alice", "bob"} {
		if err := m.RemoveAccount(u, "example.test"); err != nil {
			t.Fatalf("account_remove %s: %v", u, err)
		}
	}
}
