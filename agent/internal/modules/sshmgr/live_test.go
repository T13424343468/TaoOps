package sshmgr

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// FR-B9-5 实弹验证：真实 sshd（scripts/testenv/sshd-testenv.sh 起靶）跑
// 端口修改→sshd -t 校验→重启可达→回滚还原→密钥增删登录验证→登录日志解析。
// 仅在 TAOOPS_SSH_LIVE=1 时执行；普通单测环境静默跳过，不冒充实弹。
func TestSshmgrLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_SSH_LIVE") != "1" {
		t.Skip("live-fire gated: set TAOOPS_SSH_LIVE=1 (run scripts/testenv/sshd-live-fire.sh)")
	}
	dir := os.Getenv("SSHD_TESTENV_DIR")
	if dir == "" {
		dir = "/root/workspace/.local/testenv/sshd"
	}
	cfgPath := filepath.Join(dir, "sshd_config")
	logPath := filepath.Join(dir, "sshd-test.log")
	keyPath := filepath.Join(dir, "authorized_keys")
	clientKey := filepath.Join(dir, "client_ed25519_key")
	for _, p := range []string{cfgPath, logPath, keyPath, clientKey} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("live-fire env missing %s: %v (run sshd-testenv.sh start)", p, err)
		}
	}

	reload := func() {
		script := os.Getenv("SSHD_TESTENV_SCRIPT")
		if script == "" {
			t.Fatal("SSHD_TESTENV_SCRIPT not set (run scripts/testenv/sshd-live-fire.sh)")
		}
		out, err := exec.Command("bash", script, "reload").CombinedOutput()
		if err != nil {
			t.Fatalf("reload sshd: %v\n%s", err, out)
		}
	}
	sshOK := func(port int, key string) bool {
		cmd := exec.Command("/usr/bin/ssh", "-i", key, "-p", fmt.Sprint(port),
			"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
			"-o", "ConnectTimeout=5", "-o", "BatchMode=yes",
			"root@127.0.0.1", "echo ok")
		out, err := cmd.CombinedOutput()
		return err == nil && strings.Contains(string(out), "ok")
	}

	m := NewManager(cfgPath, keyPath, filepath.Join(dir, "backups"), logPath, filepath.Join(dir, "pam.d", "sshd"))

	// 1) 实读配置：初始端口 19330
	cfg, err := m.GetConfig()
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if len(cfg.Ports) != 1 || cfg.Ports[0] != 19330 {
		t.Fatalf("ports = %v, want [19330]", cfg.Ports)
	}

	// 2) 改端口 19331：真实 sshd -t 校验通过才落盘
	if err := m.SetPort(19331); err != nil {
		t.Fatalf("SetPort: %v", err)
	}
	reload()
	if !sshOK(19331, clientKey) {
		t.Fatal("ssh login on new port 19331 failed after SetPort")
	}

	// 3) 回滚：恢复 19330，重启后可达（PRD 回滚预案实弹）
	if _, err := m.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	reload()
	if !sshOK(19330, clientKey) {
		t.Fatal("ssh login on rolled-back port 19330 failed")
	}
	if sshOK(19331, clientKey) {
		t.Fatal("port 19331 must be closed after rollback")
	}

	// 4) 密钥管理实弹：新增一把真实密钥 → 登录成功；删除 → 登录失败
	tmpKey := filepath.Join(dir, "extra_ed25519_key")
	if out, err := exec.Command("/usr/bin/ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", tmpKey).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	pub, _ := os.ReadFile(tmpKey + ".pub")
	if _, err := m.KeysAdd(strings.TrimSpace(string(pub))); err != nil {
		t.Fatalf("KeysAdd: %v", err)
	}
	if !sshOK(19330, tmpKey) {
		t.Fatal("ssh login with newly added key failed")
	}
	// 用指纹删掉新加的钥匙（指纹按模块同口径计算：SHA256(base64 体) hex）
	pubFields := strings.Fields(strings.TrimSpace(string(pub)))
	if len(pubFields) < 2 {
		t.Fatalf("bad pub key: %q", string(pub))
	}
	sum := sha256.Sum256([]byte(pubFields[1]))
	extraFp := "SHA256:" + hex.EncodeToString(sum[:])
	if err := m.KeysRemove(extraFp); err != nil {
		t.Fatalf("KeysRemove: %v", err)
	}
	if sshOK(19330, tmpKey) {
		t.Fatal("removed key must not authenticate")
	}

	// 5) 登录日志实弹：日志里应有真实 Accepted 记录
	recs, err := m.Logins(20)
	if err != nil {
		t.Fatalf("Logins: %v", err)
	}
	if len(recs) == 0 {
		t.Fatal("want at least one login record from live sshd log")
	}
	hasAccepted := false
	for _, r := range recs {
		if r.Outcome == "accepted" {
			hasAccepted = true
		}
	}
	if !hasAccepted {
		t.Fatalf("want at least one accepted record, got %+v", recs)
	}

	// 6) 审计留痕实弹
	audit, err := os.ReadFile(filepath.Join(dir, "backups", "audit.jsonl"))
	if err != nil || !strings.Contains(string(audit), `"set_port"`) || !strings.Contains(string(audit), `"rollback"`) {
		t.Fatalf("audit trail incomplete: %v", err)
	}
	_ = base64.StdEncoding // keep import parity with unit tests
	_ = time.Now
}
