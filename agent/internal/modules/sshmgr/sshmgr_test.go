package sshmgr

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "sshd_config")
	keys := filepath.Join(dir, "home", "ops", ".ssh", "authorized_keys")
	os.WriteFile(cfg, []byte(`# sshd_config(test)
Port 22
PermitRootLogin prohibit-password
PasswordAuthentication yes
PubkeyAuthentication yes
# commented Port 2222
`), 0o600)
	m := &Manager{
		Run: func(bin string, args []string, stdin string) (string, string, error) {
			return "", "", nil // 默认 sshd -t 恒过
		},
		ConfigPath: cfg, KeysPath: keys,
		BackupDir: filepath.Join(dir, "backups"),
		LogPath:   filepath.Join(dir, "sshd.log"),
		PamPath:   filepath.Join(dir, "pam.d", "sshd"),
		Now:       func() time.Time { return time.Now() },
	}
	return m, dir
}

func TestGetConfig_ParsesEffectiveLines(t *testing.T) {
	m, _ := testManager(t)
	cfg, err := m.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Ports) != 1 || cfg.Ports[0] != 22 {
		t.Fatalf("ports = %v, want [22]", cfg.Ports)
	}
	if cfg.PermitRootLogin != "prohibit-password" || cfg.PasswordAuthentication != "yes" {
		t.Fatalf("root=%q password=%q", cfg.PermitRootLogin, cfg.PasswordAuthentication)
	}
	for _, l := range cfg.RawLines {
		if strings.HasPrefix(l, "#") {
			t.Fatalf("comment leaked into effective lines: %q", l)
		}
	}
}

func TestGetConfig_MissingFileErrors(t *testing.T) {
	m, _ := testManager(t)
	m.ConfigPath = filepath.Join(t.TempDir(), "nope")
	if _, err := m.GetConfig(); err == nil {
		t.Fatal("want error for missing config")
	}
}

func TestSetPort_RewritesAndValidates(t *testing.T) {
	m, _ := testManager(t)
	var validated string
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		if bin == "sshd" {
			validated = args[len(args)-1]
		}
		return "", "", nil
	}
	if err := m.SetPort(19330); err != nil {
		t.Fatal(err)
	}
	if validated != m.ConfigPath {
		t.Fatalf("sshd -t ran on %q, want %q", validated, m.ConfigPath)
	}
	cfg, _ := m.GetConfig()
	if len(cfg.Ports) != 1 || cfg.Ports[0] != 19330 {
		t.Fatalf("ports = %v, want [19330]", cfg.Ports)
	}
	// 备份已落盘
	backups, _ := m.Backups()
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want 1", backups)
	}
}

func TestSetPort_MultiPortLinesCollapseToOne(t *testing.T) {
	m, _ := testManager(t)
	os.WriteFile(m.ConfigPath, []byte("Port 22\nPort 2222\nPermitRootLogin yes\n"), 0o600)
	if err := m.SetPort(19330); err != nil {
		t.Fatal(err)
	}
	cfg, _ := m.GetConfig()
	if len(cfg.Ports) != 1 || cfg.Ports[0] != 19330 {
		t.Fatalf("ports = %v, want single [19330]", cfg.Ports)
	}
}

func TestSetPort_ValidateFails_AutoRollback(t *testing.T) {
	m, _ := testManager(t)
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		return "", "sshd: bad configuration", fmt.Errorf("exit status 255")
	}
	if err := m.SetPort(19330); err == nil {
		t.Fatal("want error when sshd -t rejects")
	}
	// 配置必须原样保留（自动回滚）
	cfg, _ := m.GetConfig()
	if cfg.Ports[0] != 22 {
		t.Fatalf("config not rolled back, ports = %v", cfg.Ports)
	}
}

func TestSetPort_InvalidPortRejected(t *testing.T) {
	m, _ := testManager(t)
	for _, p := range []int{0, -1, 65536} {
		if err := m.SetPort(p); err == nil {
			t.Fatalf("port %d: want error", p)
		}
	}
}

func TestRollback_RestoresNewestValidBackup(t *testing.T) {
	m, _ := testManager(t)
	if err := m.SetPort(19330); err != nil {
		t.Fatal(err)
	}
	file, err := m.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	if file == "" {
		t.Fatal("want backup file")
	}
	cfg, _ := m.GetConfig()
	if cfg.Ports[0] != 22 {
		t.Fatalf("ports = %v, want restored [22]", cfg.Ports)
	}
}

func TestRollback_NoBackupErrors(t *testing.T) {
	m, _ := testManager(t)
	if _, err := m.Rollback(); err == nil {
		t.Fatal("want error with no backups")
	}
}

func TestRollback_AllBackupsInvalid_RefusesToWrite(t *testing.T) {
	m, _ := testManager(t)
	if err := m.SetPort(19330); err != nil {
		t.Fatal(err)
	}
	// 回滚时 sshd -t 全部拒绝：必须拒绝写盘（控制台兜底口径）
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		return "", "bad", fmt.Errorf("exit 255")
	}
	if _, err := m.Rollback(); err == nil {
		t.Fatal("want error when no backup validates")
	}
	cfg, _ := m.GetConfig()
	if cfg.Ports[0] != 19330 {
		t.Fatalf("refusal must leave current config intact, ports = %v", cfg.Ports)
	}
}

func TestKeysAddListRemove_RoundTrip(t *testing.T) {
	m, _ := testManager(t)
	// 用真实可解码的 base64 体（32 字节 → 44 字符含填充）
	body1 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xA1}, 32))
	body2 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xB2}, 32))
	k1 := "ssh-ed25519 " + body1 + " ops@laptop"
	k2 := "ssh-rsa " + body2 + " ops@desktop"
	i1, err := m.KeysAdd(k1)
	if err != nil || i1 != 1 {
		t.Fatalf("add1 = %d, %v", i1, err)
	}
	if _, err := m.KeysAdd(k2); err != nil {
		t.Fatal(err)
	}
	// 重复指纹拒绝
	if _, err := m.KeysAdd(k1); err == nil {
		t.Fatal("want duplicate rejection")
	}
	keys, _ := m.KeysList()
	if len(keys) != 2 || keys[0].Type != "ssh-ed25519" || keys[1].Type != "ssh-rsa" {
		t.Fatalf("keys = %+v", keys)
	}
	if keys[0].Fingerprint == keys[1].Fingerprint {
		t.Fatal("fingerprints must differ")
	}
	if keys[0].Comment != "ops@laptop" {
		t.Fatalf("comment = %q", keys[0].Comment)
	}
	if err := m.KeysRemove(keys[0].Fingerprint); err != nil {
		t.Fatal(err)
	}
	keys, _ = m.KeysList()
	if len(keys) != 1 || keys[0].Type != "ssh-rsa" {
		t.Fatalf("after remove: %+v", keys)
	}
}

func TestKeysAdd_InvalidFormatRejected(t *testing.T) {
	m, _ := testManager(t)
	for _, bad := range []string{
		"", "not a key",
		"ssh-ed25519 not-base64!!",
		"unknown-type AAAAB3NzaC1yc2EAAA body",
	} {
		if _, err := m.KeysAdd(bad); err == nil {
			t.Fatalf("key %q: want error", bad)
		}
	}
}

func TestKeysRemove_MissingFingerprintErrors(t *testing.T) {
	m, _ := testManager(t)
	if err := m.KeysRemove("SHA256:deadbeef"); err == nil {
		t.Fatal("want error for missing key")
	}
	if err := m.KeysRemove(""); err == nil {
		t.Fatal("want error for empty fingerprint")
	}
}

func TestKeysList_MissingFileReturnsEmpty(t *testing.T) {
	m, _ := testManager(t)
	keys, err := m.KeysList()
	if err != nil || len(keys) != 0 {
		t.Fatalf("keys = %v, %v", keys, err)
	}
}

func TestLogins_ParsesAcceptedAndFailed(t *testing.T) {
	m, _ := testManager(t)
	os.WriteFile(m.LogPath, []byte(`Nov 29 10:00:01 host sshd[111]: Accepted publickey for ops from 10.0.0.9 port 51234 ssh2
Nov 29 10:01:00 host sshd[112]: Failed password for invalid user admin from 10.9.9.9 port 1234 ssh2
Nov 29 10:02:00 host sshd[113]: Failed password for root from 10.9.9.9 port 1235 ssh2
Nov 29 10:03:00 host sshd[114]: Server listening on 0.0.0.0 port 22.
`), 0o600)
	recs, err := m.Logins(50)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 {
		t.Fatalf("records = %d, want 3", len(recs))
	}
	// 最新在前
	if recs[0].Outcome != "failed" || recs[0].User != "root" {
		t.Fatalf("first = %+v", recs[0])
	}
	if recs[2].Outcome != "accepted" || recs[2].Method != "publickey" || recs[2].From != "10.0.0.9" {
		t.Fatalf("last = %+v", recs[2])
	}
}

func TestLogins_LimitCapsAndNoLogErrors(t *testing.T) {
	m, _ := testManager(t)
	if _, err := m.Logins(10); err == nil {
		t.Fatal("want error without log path")
	}
	m.LogPath = filepath.Join(t.TempDir(), "x.log")
	var b strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, "Nov 29 10:%02d:00 host sshd[%d]: Accepted publickey for ops from 10.0.0.1 port 1 ssh2\n", i, i)
	}
	os.WriteFile(m.LogPath, []byte(b.String()), 0o600)
	recs, err := m.Logins(5)
	if err != nil || len(recs) != 5 {
		t.Fatalf("records = %d, %v, want 5", len(recs), err)
	}
}

func TestTotpStatus_ModuleAbsent_ReportsTruthfully(t *testing.T) {
	m, _ := testManager(t)
	st := m.TotpStatus()
	if st.ModulePresent {
		t.Fatal("module must be absent in test env")
	}
	if st.WiredInPam {
		t.Fatal("pam must be unwired")
	}
}

func TestTotpEnable_ModuleAbsent_Refuses(t *testing.T) {
	m, _ := testManager(t)
	if err := m.TotpEnable(); err == nil {
		t.Fatal("want refusal without module")
	}
}

func TestTotpEnable_ModulePresent_NoLoginPath_Refuses(t *testing.T) {
	m, dir := testManager(t)
	// 注入一个存在的假模块路径，绕过模块探测
	fakeMod := filepath.Join(dir, "pam_google_authenticator.so")
	os.WriteFile(fakeMod, []byte("fake"), 0o644)
	m.ModulePaths = []string{fakeMod}
	// 公钥与密码认证全关：启用 2FA 必须拒绝（防锁死口径）
	os.WriteFile(m.ConfigPath, []byte("PasswordAuthentication no\nPubkeyAuthentication no\n"), 0o600)
	err := m.TotpEnable()
	if err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("want lockout refusal, got %v", err)
	}
	// PAM 文件不得被写入
	if _, statErr := os.Stat(m.PamPath); !os.IsNotExist(statErr) {
		t.Fatal("PAM file must not be created on refusal")
	}
}

func TestTotpEnable_ModulePresent_LoginPathKept_WiresPam(t *testing.T) {
	m, dir := testManager(t)
	fakeMod := filepath.Join(dir, "pam_google_authenticator.so")
	os.WriteFile(fakeMod, []byte("fake"), 0o644)
	m.ModulePaths = []string{fakeMod}
	os.MkdirAll(filepath.Dir(m.PamPath), 0o755)
	os.WriteFile(m.PamPath, []byte("# PAM sshd\nauth required pam_unix.so\n"), 0o644)
	if err := m.TotpEnable(); err != nil {
		t.Fatal(err)
	}
	st := m.TotpStatus()
	if !st.WiredInPam {
		t.Fatal("want wired after enable")
	}
	// 重复启用拒绝
	if err := m.TotpEnable(); err == nil {
		t.Fatal("want duplicate rejection")
	}
	// 回滚（disable）后解除
	if err := m.TotpDisable(); err != nil {
		t.Fatal(err)
	}
	if m.TotpStatus().WiredInPam {
		t.Fatal("want unwired after disable")
	}
}

func TestTotpDisable_NotWiredErrors(t *testing.T) {
	m, _ := testManager(t)
	if err := m.TotpDisable(); err == nil {
		t.Fatal("want error when 2FA not wired")
	}
}

func TestAudit_AppendsEntries(t *testing.T) {
	m, _ := testManager(t)
	if err := m.SetPort(19330); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Rollback(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(m.BackupDir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"set_port"`) || !strings.Contains(string(data), `"rollback"`) {
		t.Fatalf("audit missing entries: %s", data)
	}
}
