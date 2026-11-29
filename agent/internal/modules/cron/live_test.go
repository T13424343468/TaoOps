package cron

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FR-B9-6 实弹验证：真实文件系统保存→运行（真实 /bin/sh 执行）→运行日志→删除。
// 仅在 TAOOPS_CRON_SCRIPTS_LIVE=1 时执行；普通单测环境静默跳过，不冒充实弹。
func TestCronScriptsLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_CRON_SCRIPTS_LIVE") != "1" {
		t.Skip("live-fire gated: set TAOOPS_CRON_SCRIPTS_LIVE=1 (run scripts/testenv/cron-scripts-live-fire.sh)")
	}
	dir := os.Getenv("TAOOPS_CRON_SCRIPTS_DIR")
	if dir == "" {
		dir = "/root/workspace/.local/testenv/cron-scripts"
	}
	m := NewManager(filepath.Join(dir, "run-logs"), filepath.Join(dir, "scripts"))

	// 1. 保存（真实落盘，0700）
	if err := m.ScriptSave("demo-cleanup", "#!/bin/sh\necho live-fire-ok\n"); err != nil {
		t.Fatalf("ScriptSave: %v", err)
	}
	path := filepath.Join(m.ScriptsDir, "demo-cleanup.sh")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("script not on disk: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("perm = %v, want 0700", info.Mode().Perm())
	}

	// 2. 运行（真实 /bin/sh 执行 + 运行日志）
	logPath, err := m.ScriptRun("demo-cleanup")
	if err != nil {
		t.Fatalf("ScriptRun: %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("run log missing: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "status=success") {
		t.Fatalf("log status wrong: %q", log)
	}
	if !strings.Contains(log, "stdout=live-fire-ok") {
		t.Fatalf("log missing real stdout: %q", log)
	}

	// 3. 删除
	if err := m.ScriptDelete("demo-cleanup"); err != nil {
		t.Fatalf("ScriptDelete: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("script still on disk after delete")
	}
}
