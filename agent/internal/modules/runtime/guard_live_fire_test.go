package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestGuardLiveFire is the FR-B1-7/B9-3 live-fire chain, gated behind
// TAOOPS_RUNTIME_LIVE=1 (see scripts/testenv/runtime-live-fire.sh):
// real /proc probing against real processes → real controlled restart of a
// spawned process → crash detection and re-spawn → injection guards rejected
// at set time → state persisted across store instances.
func TestGuardLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_RUNTIME_LIVE") != "1" {
		t.Skip("live-fire: set TAOOPS_RUNTIME_LIVE=1 to run")
	}
	root := os.Getenv("TAOOPS_RUNTIME_LIVE_DIR")
	if root == "" {
		t.Fatal("live-fire: TAOOPS_RUNTIME_LIVE_DIR required")
	}
	dataDir := filepath.Join(root, "data")
	backupDir := filepath.Join(root, "backups")
	// 幂等：上次运行残留的规则与状态先清掉（脚本二跑 PASS 的前提）
	_ = os.RemoveAll(filepath.Join(dataDir, "runtime"))
	_ = os.RemoveAll(filepath.Join(backupDir, "runtime"))
	s := NewGuardStore(dataDir, backupDir)

	// ① 真实 /proc 探测：以测试二进制自身进程为靶（comm 必然存在且存活）。
	selfBin := filepath.Base(os.Args[0])
	ruleProbe := GuardRule{
		Name: "self-probe", Match: selfBin, MatchMode: "name",
		RestartCmd: "/bin/true", CooldownSec: 60, Enabled: true,
	}
	if err := s.SetRule(ruleProbe); err != nil {
		t.Fatalf("set probe rule: %v", err)
	}
	st, err := s.Check()
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if len(st) != 1 || !st[0].Alive {
		t.Fatalf("expected self process alive via real /proc: %+v", st)
	}
	if len(st[0].Pids) == 0 {
		t.Fatal("expected at least one matched pid")
	}

	// ② 真实受控拉起：守护脚本（sh 前台等待，cmdline 含脚本路径标记）。
	// 脚本由测试写入，restart_cmd 直接 exec 脚本路径（argv，无 shell）。
	appPath := filepath.Join(root, "taoops-live-app.sh")
	script := "#!/bin/sh\nsleep 300\n"
	if err := os.WriteFile(appPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ruleApp := GuardRule{
		Name: "live-app", Match: "taoops-live-app.sh", MatchMode: "cmdline",
		RestartCmd: appPath + ",run", CooldownSec: 0, Enabled: true,
	}
	if err := s.SetRule(ruleApp); err != nil {
		t.Fatalf("set app rule: %v", err)
	}
	// 首轮 check：进程不存在 → 真实拉起
	st, err = s.Check()
	if err != nil {
		t.Fatalf("check (spawn): %v", err)
	}
	if st[1].Restarted {
		// 拉起动作已执行；给进程一点启动时间再探
		time.Sleep(300 * time.Millisecond)
	}
	st, err = s.Check()
	if err != nil {
		t.Fatalf("check (verify alive): %v", err)
	}
	if !st[1].Alive || len(st[1].Pids) == 0 {
		t.Fatalf("expected live-app alive after real restart: %+v", st[1])
	}
	appPid := st[1].Pids[0]

	// ③ 真实崩溃 → 再拉起：kill 掉被守护进程，check 必须重新拉起
	if err := syscallKill(appPid); err != nil {
		t.Fatalf("kill: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	st, err = s.Check()
	if err != nil {
		t.Fatalf("check (after crash): %v", err)
	}
	if st[1].Alive || !st[1].Restarted {
		t.Fatalf("expected dead+restarted after real kill: %+v", st[1])
	}
	time.Sleep(300 * time.Millisecond)
	st, err = s.Check()
	if err != nil {
		t.Fatalf("check (verify respawn): %v", err)
	}
	if !st[1].Alive || len(st[1].Pids) == 0 || st[1].Pids[0] == appPid {
		t.Fatalf("expected new pid after respawn: %+v", st[1])
	}

	// ④ 注入防护：shell 包装与元字符在 set 时即拒，绝不落盘
	bad := GuardRule{
		Name: "injected", Match: "x", MatchMode: "name",
		RestartCmd: "/bin/sh,-c,rm -rf " + root, CooldownSec: 0, Enabled: true,
	}
	if err := s.SetRule(bad); err == nil {
		t.Fatal("expected shell injection rejection")
	}
	bad2 := ruleApp
	bad2.Name = "injected2"
	bad2.RestartCmd = appPath + ";rm -rf " + root
	if err := s.SetRule(bad2); err == nil {
		t.Fatal("expected metacharacter rejection")
	}
	rules, _ := s.LoadRules()
	for _, r := range rules {
		if strings.HasPrefix(r.Name, "injected") {
			t.Fatalf("injected rule persisted: %+v", r)
		}
	}

	// ⑤ 状态跨实例持久：新建 GuardStore 读同一目录，last_restart_ms 仍在
	s2 := NewGuardStore(dataDir, backupDir)
	raw, err := os.ReadFile(s2.statePath())
	if err != nil || !strings.Contains(string(raw), "last_restart_ms") {
		t.Fatalf("state not persisted across instances: %s err=%v", raw, err)
	}

	// ⑥ 清理：删除规则，杀掉残留守护进程
	rules, _ = s.LoadRules()
	for _, r := range rules {
		if r.Name == "live-app" {
			_ = s.DeleteRule(r.ID)
		}
	}
	if st, err := s.Check(); err != nil || len(st) == 0 {
		t.Fatalf("cleanup check: %+v err=%v", st, err)
	}
	for _, pid := range collectAppPids(s, "taoops-live-app.sh") {
		_ = syscallKill(pid)
	}
}

// syscallKill sends SIGKILL to a pid (thin wrapper for clarity).
func syscallKill(pid int) error { return syscall.Kill(pid, syscall.SIGKILL) }

// collectAppPids finds leftover live-app processes for cleanup.
func collectAppPids(s *GuardStore, marker string) []int {
	entries, _ := os.ReadDir(s.ProcDir)
	var out []int
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(s.ProcDir, e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		if strings.Contains(strings.ReplaceAll(string(data), "\x00", " "), marker) {
			n := 0
			for _, c := range e.Name() {
				if c < '0' || c > '9' {
					n = -1
					break
				}
				n = n*10 + int(c-'0')
			}
			if n > 0 {
				out = append(out, n)
			}
		}
	}
	return out
}
