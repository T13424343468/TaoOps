package secguard

// 穷极补充测试覆盖度（老板令 2026-12-07）：FromEnv 全臂、Handler 全 op 与
// 未知 op、Register、ParseFailures 跳过臂、parseLineTime 年界回退臂、
// saveState/appendEvent 错误臂。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taoops/agent/internal/modules/registry"
)

func TestFromEnvArms(t *testing.T) {
	t.Setenv("TAOOPS_SEC_WINDOW_SECONDS", "120")
	t.Setenv("TAOOPS_SEC_THRESHOLD", "9")
	t.Setenv("TAOOPS_SEC_WHITELIST", " 10.0.0.1 , , 10.0.0.2 ")
	t.Setenv("TAOOPS_SSH_LOG_PATH", "/var/log/secure-custom")
	t.Setenv("TAOOPS_SEC_LOG_PATH", "/var/log/sec-custom.log")
	cfg := FromEnv("/tmp/state.json")
	if cfg.Window != 120*time.Second || cfg.Threshold != 9 {
		t.Fatalf("env overrides: %v %v", cfg.Window, cfg.Threshold)
	}
	if len(cfg.Whitelist) != 2 || cfg.Whitelist[0] != "10.0.0.1" || cfg.Whitelist[1] != "10.0.0.2" {
		t.Fatalf("whitelist: %v", cfg.Whitelist)
	}
	if cfg.LogPath != "/var/log/secure-custom" || cfg.EventLogPath != "/var/log/sec-custom.log" {
		t.Fatalf("paths: %s %s", cfg.LogPath, cfg.EventLogPath)
	}
	// 非法数值回落默认
	t.Setenv("TAOOPS_SEC_WINDOW_SECONDS", "abc")
	t.Setenv("TAOOPS_SEC_THRESHOLD", "-3")
	cfg2 := FromEnv("/tmp/state.json")
	if cfg2.Window != DefaultWindow || cfg2.Threshold != DefaultThreshold {
		t.Fatalf("invalid env must fall back: %v %v", cfg2.Window, cfg2.Threshold)
	}
	// 未设置 → 默认路径
	t.Setenv("TAOOPS_SSH_LOG_PATH", "")
	t.Setenv("TAOOPS_SEC_LOG_PATH", "")
	cfg3 := FromEnv("/tmp/state.json")
	if cfg3.LogPath != DefaultLogPath || cfg3.EventLogPath != DefaultEventLogPath {
		t.Fatalf("default paths: %s %s", cfg3.LogPath, cfg3.EventLogPath)
	}
}

func TestParseFailuresSkipsUnparseable(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	lines := []string{
		"garbage line without timestamp",
		"not-a-timestamp sshd[9]: Failed password for root from 10.1.1.9 port 22", // 匹配正则但时间戳不可解析 → skipped
		"2026-12-07T11:59:00Z sshd[1]: Failed password for root from 10.1.1.1 port 22",
		"Dec 7 11:59:30 host sshd[2]: Failed password for admin from 10.1.1.2 port 22",
		"Dec  7 11:59:40 host sshd[3]: Invalid user pi from 10.1.1.3 port 22",
		"2020-01-01T00:00:00+08:00 sshd[4]: Failed password for root from 10.1.1.4 port 22", // 窗口外
	}
	failures, skipped := ParseFailures(lines, now, time.Hour)
	if skipped != 1 {
		t.Fatalf("skipped = %d", skipped)
	}
	if len(failures) != 3 {
		t.Fatalf("failures = %v", failures)
	}
}

func TestParseLineTimeYearBoundaryFallback(t *testing.T) {
	// 1 月 1 日看到 12 月 31 日的时间戳 → 回退上一年
	now := time.Date(2026, 1, 1, 0, 30, 0, 0, time.Local)
	ts, ok := parseLineTime("Dec 31 23:59:00 host sshd: x", now)
	if !ok {
		t.Fatal("syslog line must parse")
	}
	if ts.Year() != now.Year()-1 {
		t.Fatalf("year-boundary fallback not applied: %v", ts)
	}
	// 完全不可解析
	if _, ok := parseLineTime("not a timestamp at all", now); ok {
		t.Fatal("unparseable line must fail")
	}
}

func TestSaveStateAndAppendEventErrors(t *testing.T) {
	dir := t.TempDir()
	// saveState：状态路径父目录是文件 → MkdirAll 失败
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(Config{StatePath: filepath.Join(blocker, "sub", "state.json"), EventLogPath: filepath.Join(dir, "ev.log")})
	if err := m.saveState(map[string]Lockout{}); err == nil {
		t.Fatal("saveState under file-parent must fail")
	}
	// appendEvent：事件路径父目录是文件 → MkdirAll 失败
	m2 := NewManager(Config{StatePath: filepath.Join(dir, "state.json"), EventLogPath: filepath.Join(blocker, "sub", "ev.log")})
	if err := m2.appendEvent(Lockout{IP: "1.2.3.4"}, time.Now()); err == nil {
		t.Fatal("appendEvent under file-parent must fail")
	}
}

func TestHandlerUnknownOpAndRegister(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(Config{
		LogPath:      filepath.Join(dir, "secure"),
		EventLogPath: filepath.Join(dir, "ev.log"),
		StatePath:    filepath.Join(dir, "state.json"),
		Window:       time.Hour,
		Threshold:    5,
	})
	h := Handler(m)
	if res, _ := h(map[string]any{"op": "nope"}); res.ExitCode != 2 {
		t.Fatalf("unknown op: %d", res.ExitCode)
	}
	// scan：日志不存在 → 错误臂
	if res, _ := h(map[string]any{"op": "scan"}); res.ExitCode != 1 {
		t.Fatalf("scan missing log: %d", res.ExitCode)
	}
	// lockouts：空状态 → 空表
	if res, err := h(map[string]any{"op": "lockouts"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("lockouts: %d %v", res.ExitCode, err)
	}
	// harden_scan
	if res, err := h(map[string]any{"op": "harden_scan"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("harden_scan: %d %v", res.ExitCode, err)
	}
	// wordscan：带 root 与词表
	if res, err := h(map[string]any{"op": "wordscan", "root": dir, "words": []any{"password", 1}, "extensions": []any{".txt"}, "max_depth": float64(2), "max_file_kb": float64(64)}); err != nil || res.ExitCode != 0 {
		t.Fatalf("wordscan: %d %v", res.ExitCode, err)
	}
	// report_export：默认打包最新加固扫描
	if res, err := h(map[string]any{"op": "report_export", "dir": dir}); err != nil || res.ExitCode != 0 {
		t.Fatalf("report_export: %d %v", res.ExitCode, err)
	}
	// report_export：坏格式 → 错误臂
	if res, _ := h(map[string]any{"op": "report_export", "dir": dir, "format": "xml"}); res.ExitCode != 1 {
		t.Fatalf("report_export bad format: %d", res.ExitCode)
	}

	r := registry.New()
	if err := Register(r, m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := Register(r, m); err != nil {
		t.Fatalf("re-Register: %v", err)
	}
	_ = errors.New
	_ = strings.TrimSpace
}
