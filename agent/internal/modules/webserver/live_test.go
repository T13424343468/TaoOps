package webserver

// 实弹门控用例（TAOOPS_WEBSERVER_LIVE=1）：对真实文件系统验证
// 配置托管块读写、备份回滚链与符号链接原子切换。
// 沙箱无 nginx/php 二进制，命令链路（systemctl/php -m）维持单测桩口径，不冒充实弹。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLiveFireConfigAndSwitch(t *testing.T) {
	if os.Getenv("TAOOPS_WEBSERVER_LIVE") != "1" {
		t.Skip("live-fire gated: set TAOOPS_WEBSERVER_LIVE=1")
	}
	dir := t.TempDir()
	m := &Manager{
		Run:         runExec,
		VersionsDir: filepath.Join(dir, "php"),
		ConfPath:    filepath.Join(dir, "conf", "webserver.conf"),
		BackupDir:   filepath.Join(dir, "backup"),
		Now:         time.Now,
	}

	// 1) 无原文件写入（nginx 在位时走真实 -t 校验，用合法 main 级指令）
	if _, err := m.ConfigSet("worker_processes 4;"); err != nil {
		t.Fatalf("first config_set: %v", err)
	}
	if block, _ := m.ConfigGet(); block != "worker_processes 4;" {
		t.Fatalf("block = %q", block)
	}

	// 2) 替换并留备份
	backup, err := m.ConfigSet("worker_processes 8;")
	if err != nil || backup == "" {
		t.Fatalf("second config_set: backup=%q err=%v", backup, err)
	}
	data, err := os.ReadFile(backup)
	if err != nil || !strings.Contains(string(data), "worker_processes 4;") {
		t.Fatalf("backup content = %q, err %v", string(data), err)
	}

	// 3) 校验失败回滚
	m.Validate = func(string) error { return os.ErrPermission }
	if _, err := m.ConfigSet("broken"); err == nil {
		t.Fatal("failing validation should error")
	}
	if block, _ := m.ConfigGet(); block != "worker_processes 8;" {
		t.Fatalf("block after rollback = %q", block)
	}
	m.Validate = nil

	// 4) PHP 版本真实符号链接切换
	for _, v := range []string{"8.1.31", "8.2.14"} {
		if err := os.MkdirAll(filepath.Join(m.VersionsDir, v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.PhpSwitch("8.1.31"); err != nil {
		t.Fatalf("php_switch: %v", err)
	}
	dest, err := os.Readlink(filepath.Join(m.VersionsDir, "current"))
	if err != nil || dest != "8.1.31" {
		t.Fatalf("readlink = %q, err %v", dest, err)
	}
	if err := m.PhpSwitch("8.2.14"); err != nil {
		t.Fatalf("php_switch: %v", err)
	}
	if cur, _ := m.PhpCurrent(); cur != "8.2.14" {
		t.Fatalf("current = %q", cur)
	}
	if err := m.PhpSwitch("9.9.9"); err == nil {
		t.Fatal("unknown version must be refused")
	}
}
