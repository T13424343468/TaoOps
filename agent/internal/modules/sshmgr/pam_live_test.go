package sshmgr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FR-B9-5 PAM 2FA 装包后复验（实弹）：真实安装 libpam-google-authenticator 后，
// TotpStatus 应报模块在位；TotpEnable 真实写入 PAM 栈（防锁死前置检查通过），
// TotpDisable 真实回滚还原。仅在 TAOOPS_PAM_LIVE=1 时执行（run scripts/testenv/pam2fa-live-fire.sh）。
// 测试自身负责备份/恢复真实 PAM 文件，任何退出路径都还原。
func TestPam2faLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_PAM_LIVE") != "1" {
		t.Skip("live-fire gated: set TAOOPS_PAM_LIVE=1 (run scripts/testenv/pam2fa-live-fire.sh)")
	}
	if os.Geteuid() != 0 {
		t.Fatal("pam 2fa live-fire must run as root (writes /etc/pam.d/sshd)")
	}
	pamPath := os.Getenv("TAOOPS_PAM_LIVE_PAM_PATH")
	if pamPath == "" {
		pamPath = "/etc/pam.d/sshd"
	}
	raw, err := os.ReadFile(pamPath)
	if err != nil {
		t.Fatalf("read real pam file %s: %v", pamPath, err)
	}
	orig := string(raw)
	restore := func() { _ = os.WriteFile(pamPath, []byte(orig), 0o644) }
	defer restore()

	// 防锁死前置检查用的 sshd_config：显式保留密码登录路径（临时文件，不碰真实 sshd 配置）
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "sshd_config")
	if err := os.WriteFile(cfgPath, []byte("Port 22\nPasswordAuthentication yes\nPubkeyAuthentication yes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(cfgDir, "audit.log")
	m := NewManager(cfgPath, filepath.Join(cfgDir, "keys"), filepath.Join(cfgDir, "backups"), logPath, pamPath)

	// 1) 装包后 TotpStatus：模块必须在位
	st := m.TotpStatus()
	if !st.ModulePresent {
		t.Fatalf("pam_google_authenticator.so not found after install (paths probed: %v)", defaultModulePaths)
	}
	if st.WiredInPam {
		t.Fatalf("%s already wired with pam_google_authenticator before test; aborting to avoid double-wire", pamPath)
	}

	// 2) TotpEnable：真实写入 PAM 栈
	if err := m.TotpEnable(); err != nil {
		t.Fatalf("TotpEnable: %v", err)
	}
	wired, err := os.ReadFile(pamPath)
	if err != nil {
		t.Fatalf("re-read pam file: %v", err)
	}
	if !strings.Contains(string(wired), "pam_google_authenticator") {
		t.Fatalf("TotpEnable reported ok but %s lacks pam_google_authenticator line", pamPath)
	}
	if got := m.TotpStatus(); !got.WiredInPam {
		t.Fatalf("TotpStatus.WiredInPam = false after enable")
	}

	// 3) 重复启用必须被拒（防双写）
	if err := m.TotpEnable(); err == nil {
		t.Fatal("second TotpEnable should fail (already wired)")
	}

	// 4) TotpDisable：真实回滚还原
	if err := m.TotpDisable(); err != nil {
		t.Fatalf("TotpDisable: %v", err)
	}
	after, err := os.ReadFile(pamPath)
	if err != nil {
		t.Fatalf("re-read pam file after disable: %v", err)
	}
	if strings.Contains(string(after), "pam_google_authenticator") {
		t.Fatalf("TotpDisable left pam_google_authenticator in %s", pamPath)
	}
	if err := m.TotpDisable(); err == nil {
		t.Fatal("second TotpDisable should fail (not wired)")
	}

	// 5) 审计留证：enable/disable 均入账（审计账本在备份目录 audit.jsonl）
	audit, err := os.ReadFile(filepath.Join(cfgDir, "backups", "audit.jsonl"))
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	if !strings.Contains(string(audit), `"totp_enable"`) || !strings.Contains(string(audit), `"totp_disable"`) {
		t.Fatalf("audit log missing totp_enable/totp_disable entries:\n%s", audit)
	}
}
