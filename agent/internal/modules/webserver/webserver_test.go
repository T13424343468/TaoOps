package webserver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeRunner(calls *[]string, which map[string]bool, phpModules string) Runner {
	return func(bin string, args []string, stdin string) (string, string, error) {
		*calls = append(*calls, bin+" "+strings.Join(args, " "))
		switch {
		case bin == "which":
			if len(args) == 1 && which[args[0]] {
				return "/usr/bin/" + args[0], "", nil
			}
			return "", "not found", fmt.Errorf("exit 1")
		case bin == "nginx" && args[0] == "-v":
			return "nginx version: nginx/1.24.0", "", nil
		case bin == "apache2" && args[0] == "-v":
			return "Server version: Apache/2.4.58", "", nil
		case bin == "httpd" && args[0] == "-v":
			return "Server version: Apache/2.4.58", "", nil
		case bin == "php-fpm" && args[0] == "-v":
			return "PHP 8.2.14 (fpm-fcgi)", "", nil
		case bin == "systemctl":
			return "", "", nil
		case bin == "dpkg" && args[0] == "--version":
			return "Debian dpkg 1.21", "", nil
		case bin == "dpkg" && args[0] == "--install":
			return "", "", nil
		case bin == "rpm" && args[0] == "--version":
			return "RPM 4.18", "", nil
		case bin == "rpm" && args[0] == "-ivh":
			return "", "", nil
		}
		if strings.HasSuffix(bin, "/php") && len(args) == 1 && args[0] == "-m" {
			return phpModules, "", nil
		}
		return "", "", nil
	}
}

func newMgr(t *testing.T, calls *[]string, which map[string]bool) *Manager {
	t.Helper()
	dir := t.TempDir()
	return &Manager{
		Run:         fakeRunner(calls, which, "Core\ncurl\njson\n"),
		VersionsDir: filepath.Join(dir, "php"),
		ConfPath:    filepath.Join(dir, "conf", "webserver.conf"),
		BackupDir:   filepath.Join(dir, "backup"),
		Now:         func() time.Time { return time.Unix(1700000000, 0) },
	}
}

func TestDetectFindsNginxOnly(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true, "php-fpm": true})
	servers, err := m.Detect()
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(servers) != 2 {
		t.Fatalf("servers = %+v", servers)
	}
	if servers[0].Name != "nginx" || servers[0].Kind != "webserver" || servers[0].Version == "" {
		t.Fatalf("nginx info = %+v", servers[0])
	}
	if servers[1].Name != "php-fpm" || servers[1].Kind != "php" {
		t.Fatalf("php info = %+v", servers[1])
	}
}

func TestDetectDeduplicatesApache(t *testing.T) {
	calls := &[]string{}
	// apache2 与 httpd 同时在位时只报一条 apache。
	m := newMgr(t, calls, map[string]bool{"apache2": true, "httpd": true})
	servers, _ := m.Detect()
	if len(servers) != 1 || servers[0].Name != "apache" {
		t.Fatalf("servers = %+v", servers)
	}
}

func TestDetectNoneFound(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{})
	servers, err := m.Detect()
	if err != nil || len(servers) != 0 {
		t.Fatalf("servers = %+v, err %v", servers, err)
	}
}

func TestServiceValidation(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	if err := m.Service("bogus", "nginx"); err == nil {
		t.Fatal("unknown action should fail")
	}
	if err := m.Service("start", ""); err == nil {
		t.Fatal("empty unit should fail")
	}
	if err := m.Service("start", "nginx; rm -rf /"); err == nil {
		t.Fatal("unit with shell metachars should fail")
	}
	if err := m.Service("reload", "nginx"); err != nil {
		t.Fatalf("Service reload: %v", err)
	}
}

func TestPhpSwitchLifecycle(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	if _, err := m.PhpVersions(); err == nil {
		t.Fatal("versions of empty dir should fail")
	}
	for _, v := range []string{"8.1.31", "8.2.14"} {
		if err := os.MkdirAll(filepath.Join(m.VersionsDir, v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	versions, err := m.PhpVersions()
	if err != nil || len(versions) != 2 {
		t.Fatalf("PhpVersions = %v, err %v", versions, err)
	}
	if err := m.PhpSwitch("8.1.31"); err != nil {
		t.Fatalf("PhpSwitch: %v", err)
	}
	cur, err := m.PhpCurrent()
	if err != nil || cur != "8.1.31" {
		t.Fatalf("PhpCurrent = %q, err %v", cur, err)
	}
	if err := m.PhpSwitch("9.9.9"); err == nil {
		t.Fatal("switch to unknown version should fail")
	}
	if err := m.PhpSwitch("../../etc"); err == nil {
		t.Fatal("path traversal version should fail (sanitized to unknown)")
	}
	if err := m.PhpSwitch("8.2.14"); err != nil {
		t.Fatalf("PhpSwitch: %v", err)
	}
	if cur, _ := m.PhpCurrent(); cur != "8.2.14" {
		t.Fatalf("PhpCurrent = %q", cur)
	}
}

func TestExtListUsesCurrentPhp(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	if _, err := m.ExtList(); err == nil {
		t.Fatal("ext list without current version should fail")
	}
	if err := os.MkdirAll(filepath.Join(m.VersionsDir, "8.2.14", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.VersionsDir, "8.2.14", "bin", "php"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.PhpSwitch("8.2.14"); err != nil {
		t.Fatalf("PhpSwitch: %v", err)
	}
	exts, err := m.ExtList()
	if err != nil {
		t.Fatalf("ExtList: %v", err)
	}
	if len(exts) != 3 || exts[0] != "Core" || exts[2] != "json" {
		t.Fatalf("exts = %v", exts)
	}
	// current 指向的版本缺 bin/php 时报错
	if err := os.MkdirAll(filepath.Join(m.VersionsDir, "8.1.31"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.PhpSwitch("8.1.31"); err != nil {
		t.Fatalf("PhpSwitch: %v", err)
	}
	if _, err := m.ExtList(); err == nil {
		t.Fatal("ext list without CLI binary should fail")
	}
}

func TestExtInstallValidation(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	if err := m.ExtInstall(""); err == nil {
		t.Fatal("empty name should fail")
	}
	if err := m.ExtInstall("ext; rm -rf /"); err == nil {
		t.Fatal("name with metachars should fail")
	}
	if err := m.ExtInstall("php8.2-curl"); err != nil {
		t.Fatalf("ExtInstall: %v", err)
	}
}

func TestConfigSetBackupAndRollback(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})

	// 无原文件：直接写入
	backup, err := m.ConfigSet("listen = 80")
	if err != nil || backup != "" {
		t.Fatalf("first ConfigSet: backup=%q err=%v", backup, err)
	}
	block, err := m.ConfigGet()
	if err != nil || block != "listen = 80" {
		t.Fatalf("ConfigGet = %q, err %v", block, err)
	}

	// 有原文件：先备份再替换
	backup, err = m.ConfigSet("listen = 8080")
	if err != nil || backup == "" {
		t.Fatalf("second ConfigSet: backup=%q err=%v", backup, err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	prior, _ := os.ReadFile(backup)
	if !strings.Contains(string(prior), "listen = 80") || strings.Contains(string(prior), "listen = 8080") {
		t.Fatalf("backup content = %q", string(prior))
	}
	if block, _ := m.ConfigGet(); block != "listen = 8080" {
		t.Fatalf("block after replace = %q", block)
	}

	// 校验失败：回滚原文件
	m.Validate = func(string) error { return fmt.Errorf("boom") }
	backup, err = m.ConfigSet("listen = broken")
	if err == nil || backup == "" {
		t.Fatalf("rollback ConfigSet: backup=%q err=%v", backup, err)
	}
	if block, _ := m.ConfigGet(); block != "listen = 8080" {
		t.Fatalf("block after rollback = %q", block)
	}

	// 无原文件且校验失败：清理半成品
	m2 := newMgr(t, calls, map[string]bool{"nginx": true})
	m2.Validate = func(string) error { return fmt.Errorf("boom") }
	if _, err := m2.ConfigSet("x"); err == nil {
		t.Fatal("validation failure should fail")
	}
	if _, err := os.Stat(m2.ConfPath); !os.IsNotExist(err) {
		t.Fatalf("half-written config should be removed, stat err=%v", err)
	}
}

func TestConfigSetSameSecondBackups(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true})
	if _, err := m.ConfigSet("a"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := m.ConfigSet(fmt.Sprintf("v%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(m.BackupDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("backups = %d, want 2 (same-second collision must not overwrite)", len(entries))
	}
}

func TestExtractBlockAndReplace(t *testing.T) {
	full := "server {\n" + blockBegin + "\nold = 1\n" + blockEnd + "\n}\n"
	if got := extractBlock(full); got != "old = 1" {
		t.Fatalf("extractBlock = %q", got)
	}
	if got := extractBlock("no markers"); got != "" {
		t.Fatalf("extractBlock no markers = %q", got)
	}
	if got := extractBlock(blockBegin + "\nunterminated"); got != "" {
		t.Fatalf("extractBlock unterminated = %q", got)
	}
	out := replaceBlock(full, "new = 2")
	if !strings.Contains(out, "new = 2") || strings.Contains(out, "old = 1") {
		t.Fatalf("replaceBlock = %q", out)
	}
	if got := replaceBlock("plain", "x"); !strings.HasPrefix(got, "plain\n"+blockBegin) {
		t.Fatalf("replaceBlock without markers = %q", got)
	}
	// 未闭合标记：原样保留，不替换
	if got := replaceBlock(blockBegin+"\nno end", "x"); strings.Contains(got, "\n\nx") {
		t.Fatalf("replaceBlock unterminated = %q", got)
	}
}

func TestDefaultValidateStructural(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{}) // 无 nginx 二进制 → 结构校验
	if err := m.defaultValidate("a { b }"); err != nil {
		t.Fatalf("balanced should pass: %v", err)
	}
	if err := m.defaultValidate("a }"); err == nil {
		t.Fatal("unbalanced close should fail")
	}
	if err := m.defaultValidate("a {"); err == nil {
		t.Fatal("unbalanced open should fail")
	}
}

func TestDefaultValidateNginxT(t *testing.T) {
	calls := &[]string{}
	pass := newMgr(t, calls, map[string]bool{"nginx": true})
	if err := pass.defaultValidate("ok"); err != nil {
		t.Fatalf("nginx -t pass: %v", err)
	}
	// nginx -t 失败（fake runner 对 -t 返回错误）
	fail := newMgr(t, calls, map[string]bool{"nginx": true})
	fail.Run = func(bin string, args []string, stdin string) (string, string, error) {
		if bin == "nginx" && len(args) > 0 && args[0] == "-t" {
			return "", "nginx: config error", fmt.Errorf("exit 1")
		}
		return fakeRunner(calls, map[string]bool{"nginx": true}, "")(bin, args, stdin)
	}
	if err := fail.defaultValidate("bad"); err == nil {
		t.Fatal("nginx -t failure should propagate")
	}
}

func TestHandlerAllOps(t *testing.T) {
	calls := &[]string{}
	m := newMgr(t, calls, map[string]bool{"nginx": true, "php-fpm": true})
	h := Handler(m)

	if _, err := h(map[string]any{"op": "bogus"}); err == nil {
		t.Fatal("unknown op should fail")
	}
	if res, err := h(map[string]any{"op": "detect"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("detect: %v", err)
	}
	if res, err := h(map[string]any{"op": "service", "action": "status", "unit": "nginx"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("service: %v", err)
	}
	if _, err := h(map[string]any{"op": "service", "action": "bogus", "unit": "nginx"}); err == nil {
		t.Fatal("bad service should fail")
	}
	if _, err := h(map[string]any{"op": "php_versions"}); err == nil {
		t.Fatal("php_versions on empty dir should fail")
	}
	for _, v := range []string{"8.1.31", "8.2.14"} {
		if err := os.MkdirAll(filepath.Join(m.VersionsDir, v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	res, err := h(map[string]any{"op": "php_versions"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("php_versions: %v", err)
	}
	if _, err := h(map[string]any{"op": "php_switch", "version": "8.2.14"}); err != nil {
		t.Fatalf("php_switch: %v", err)
	}
	if _, err := h(map[string]any{"op": "php_switch", "version": "9.9.9"}); err == nil {
		t.Fatal("unknown switch should fail")
	}
	if res, err := h(map[string]any{"op": "php_current"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("php_current: %v", err)
	}
	if _, err := h(map[string]any{"op": "php_current"}); err != nil {
		t.Fatal("php_current after switch should pass")
	}
	// ext_list 需要 bin/php
	if err := os.MkdirAll(filepath.Join(m.VersionsDir, "8.2.14", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.VersionsDir, "8.2.14", "bin", "php"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if res, err := h(map[string]any{"op": "ext_list"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("ext_list: %v", err)
	}
	if _, err := h(map[string]any{"op": "ext_install", "name": "php8.2-curl"}); err != nil {
		t.Fatalf("ext_install: %v", err)
	}
	if _, err := h(map[string]any{"op": "ext_install", "name": ""}); err == nil {
		t.Fatal("empty ext name should fail")
	}
	if res, err := h(map[string]any{"op": "config_get"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("config_get: %v", err)
	}
	if res, err := h(map[string]any{"op": "config_set", "content": "listen = 80"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("config_set: %v", err)
	}
	if _, err := h(map[string]any{"op": "config_set", "content": "x"}); err != nil {
		t.Fatalf("config_set second: %v", err)
	}
	// 校验失败走错误臂
	m.Validate = func(string) error { return fmt.Errorf("boom") }
	if _, err := h(map[string]any{"op": "config_set", "content": "bad"}); err == nil {
		t.Fatal("config_set with failing validation should fail")
	}
}
