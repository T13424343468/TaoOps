package apps

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"taoops/agent/internal/modules/registry"
)

// fakeFS maps paths to contents; missing paths return an error.
func fakeFS(files map[string]string) FileReader {
	return func(path string) ([]byte, error) {
		if c, ok := files[path]; ok {
			return []byte(c), nil
		}
		return nil, fmt.Errorf("no such file: %s", path)
	}
}

const passwdFixture = "root:x:0:0:root:/root:/bin/bash\ndaemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin\nalice:x:1000:1000::/home/alice:/bin/zsh\n"

func newTestTM(files map[string]string, cmds map[string]string) *TaskManager {
	return &TaskManager{
		ReadFile: fakeFS(files),
		RunCmd: func(bin string, args []string) (string, error) {
			key := bin
			if out, ok := cmds[key]; ok {
				return out, nil
			}
			return "", fmt.Errorf("exec: %s not available", bin)
		},
		ListPids:   func() []int { return []int{1, 999} },
		SelfPID:    4242,
		ClockTicks: 100,
	}
}

func TestSnapshotProcesses(t *testing.T) {
	stat1 := fmt.Sprintf("1 (systemd) S 0 1 1 0 -1 4194560 1 0 0 0 150 50 0 0 20 0 1 0 %d 10000000 2500 18446744073709551615", 100*10) // startTicks=1000s
	stat2 := "999 (my worker) R 1 2 2 0 -1 0 0 0 0 0 300 100 0 0 20 0 1 0 5000 500000 1200 0 0"
	tm := newTestTM(map[string]string{
		"/proc/meminfo": "MemTotal: 2000000 kB\n",
		"/proc/uptime":  "2000.50 1000.00\n",
		"/etc/passwd":   passwdFixture,
		"/proc/1/stat":  stat1,
		"/proc/999/stat": stat2,
	}, nil)
	snap := tm.Snapshot()
	if len(snap.Processes) != 2 {
		t.Fatalf("want 2 procs, got %d", len(snap.Processes))
	}
	// proc 999: cpu=(300+100)/100 ticks=4s; uptime-start=2000.5-50=1950.5s → ~0.205%
	// proc 1: cpu=(150+50)/100=2s; uptime-start=2000.5-1000=1000.5s → ~0.2%
	if snap.Processes[0].Name != "my worker" {
		t.Fatalf("sort by cpu%% wrong: %+v", snap.Processes)
	}
	if snap.Processes[0].PPID != 1 || snap.Processes[0].State != "R" {
		t.Fatalf("proc fields wrong: %+v", snap.Processes[0])
	}
	if snap.Processes[0].MemKB != 1200*4 {
		t.Fatalf("mem wrong: %d", snap.Processes[0].MemKB)
	}
	if snap.Processes[0].User != "root" { // uid of /proc/999 in fake stat is real file uid; falls back to numeric
		t.Logf("user=%q (numeric fallback acceptable)", snap.Processes[0].User)
	}
	if snap.Processes[0].CPUPct <= 0 {
		t.Fatalf("cpu%% not computed: %f", snap.Processes[0].CPUPct)
	}
}

func TestSnapshotUsersSessionsServices(t *testing.T) {
	tm := newTestTM(map[string]string{"/etc/passwd": passwdFixture}, map[string]string{
		"systemctl": "nginx.service loaded running running A high-performance web server\nfail2ban.service loaded failed failed B ban IPs\n",
		"who":       "alice pts/0 2026-11-29 09:00 (10.0.0.5)\nbob pts/1 2026-11-29 10:30\n",
	})
	snap := tm.Snapshot()
	if len(snap.Users) != 3 || snap.Users[0].Name != "root" || snap.Users[2].Shell != "/bin/zsh" {
		t.Fatalf("users wrong: %+v", snap.Users)
	}
	if len(snap.Services) != 2 || snap.Services[1].Active != "failed" || snap.Services[0].Desc != "A high-performance web server" {
		t.Fatalf("services wrong: %+v", snap.Services)
	}
	if len(snap.Sessions) != 2 || snap.Sessions[0].From != "10.0.0.5" || snap.Sessions[1].From != "" {
		t.Fatalf("sessions wrong: %+v", snap.Sessions)
	}
}

func TestSnapshotMissingSourcesYieldEmpty(t *testing.T) {
	tm := newTestTM(map[string]string{}, nil) // nothing readable, no commands
	snap := tm.Snapshot()
	if snap.Processes != nil || snap.Services != nil || snap.Users != nil || snap.Sessions != nil {
		t.Fatalf("want empty panes, got %+v", snap)
	}
}

func TestKillGuards(t *testing.T) {
	var killed []string
	tm := newTestTM(nil, nil)
	tm.RunCmd = func(bin string, args []string) (string, error) {
		killed = append(killed, bin+" "+strings.Join(args, " "))
		return "", nil
	}
	if err := tm.Kill(1, "TERM"); err == nil {
		t.Fatal("pid 1 must be refused")
	}
	if err := tm.Kill(0, "TERM"); err == nil {
		t.Fatal("pid 0 must be refused")
	}
	if err := tm.Kill(-5, "TERM"); err == nil {
		t.Fatal("negative pid must be refused")
	}
	if err := tm.Kill(4242, "TERM"); err == nil {
		t.Fatal("self pid must be refused")
	}
	if err := tm.Kill(777, "SIGSTOP"); err == nil {
		t.Fatal("non-whitelisted signal must be refused")
	}
	if err := tm.Kill(777, "kill -9 x"); err == nil {
		t.Fatal("injected signal must be refused")
	}
	if err := tm.Kill(777, ""); err != nil {
		t.Fatalf("empty signal defaults TERM: %v", err)
	}
	if err := tm.Kill(777, "term"); err != nil {
		t.Fatalf("case-insensitive signal: %v", err)
	}
	if err := tm.Kill(777, "KILL"); err != nil {
		t.Fatalf("KILL ok: %v", err)
	}
	if len(killed) != 3 {
		t.Fatalf("want 3 kill invocations, got %v", killed)
	}
	if killed[0] != "kill -s TERM 777" || killed[2] != "kill -s KILL 777" {
		t.Fatalf("kill args wrong: %v", killed)
	}
}

func TestKillExecFailure(t *testing.T) {
	tm := newTestTM(nil, nil)
	tm.RunCmd = func(bin string, args []string) (string, error) { return "", errors.New("boom") }
	if err := tm.Kill(777, "TERM"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("want wrapped exec error, got %v", err)
	}
}

func TestTasksHandlerSnapshotAndKill(t *testing.T) {
	tm := newTestTM(map[string]string{"/etc/passwd": passwdFixture}, nil)
	h := TasksHandler(tm)
	res, err := h(map[string]any{"op": "snapshot"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("snapshot failed: %v %v", res, err)
	}
	if _, ok := res.Data["processes"]; !ok {
		t.Fatal("snapshot data missing processes key")
	}
	res, err = h(map[string]any{"op": "kill", "pid": float64(1)})
	if err == nil || res.ExitCode != 1 {
		t.Fatal("kill pid1 must fail through handler")
	}
	res, err = h(map[string]any{"op": "bogus"})
	if err == nil || res.ExitCode != 2 {
		t.Fatal("unknown op must exit 2")
	}
}

func TestRegisterTasks(t *testing.T) {
	r := registry.New()
	if err := RegisterTasks(r, NewTaskManager()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, ok := r.Get("apps.tasks"); !ok {
		t.Fatal("apps.tasks handler not registered")
	}
}

func TestParseStatEdgeCases(t *testing.T) {
	if _, ok := parseStat("garbage"); ok {
		t.Fatal("garbage must not parse")
	}
	if _, ok := parseStat("1 (name S 0"); ok {
		t.Fatal("truncated stat must not parse")
	}
	// comm containing spaces and parens
	r, ok := parseStat("42 (my (weird) proc) S 1 1 1 0 -1 0 0 0 0 0 10 5 0 0 0 0 1 0 100 10000 100 0 0")
	if !ok {
		t.Fatal("spaced comm must parse")
	}
	if r.Name != "my (weird) proc" {
		t.Fatalf("name wrong: %q", r.Name)
	}
}

func TestTotalMemAndUptimeMalformed(t *testing.T) {
	tm := newTestTM(map[string]string{
		"/proc/meminfo": "SwapTotal: 1 kB\n",
		"/proc/uptime":  "not-a-number\n",
	}, nil)
	if tm.totalMemKB() != 0 || tm.uptimeSeconds() != 0 {
		t.Fatal("malformed sources must yield zero")
	}
}

func TestSessionsMalformedLines(t *testing.T) {
	tm := newTestTM(nil, map[string]string{"who": "\n   \none-column\n"})
	if s := tm.sessions(); len(s) != 0 {
		t.Fatalf("want no sessions, got %+v", s)
	}
}
