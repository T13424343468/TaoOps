package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *GuardStore {
	t.Helper()
	dir := t.TempDir()
	return &GuardStore{
		DataDir:   filepath.Join(dir, "data"),
		BackupDir: filepath.Join(dir, "backup"),
		Now:       time.Now,
		ProcDir:   filepath.Join(dir, "proc"), // empty fake proc for CRUD tests
		Spawn:     func(argv []string) error { return nil },
	}
}

func validRule() GuardRule {
	return GuardRule{
		Name: "web", Match: "myapp", MatchMode: "name",
		RestartCmd: "/bin/sleep,300", CooldownSec: 60, Enabled: true,
	}
}

func TestSetRule_PersistsAndLoads(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetRule(validRule()); err != nil {
		t.Fatalf("set: %v", err)
	}
	rules, err := s.LoadRules()
	if err != nil || len(rules) != 1 {
		t.Fatalf("load: %+v err=%v", rules, err)
	}
	if rules[0].Name != "web" || rules[0].MatchMode != "name" || !rules[0].Enabled {
		t.Fatalf("rule round-trip mismatch: %+v", rules[0])
	}
	if rules[0].ID == "" {
		t.Fatal("expected generated id")
	}
}

func TestSetRule_UpdateExisting(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetRule(validRule()); err != nil {
		t.Fatalf("set: %v", err)
	}
	rules, _ := s.LoadRules()
	rules[0].Match = "myapp2"
	if err := s.SetRule(rules[0]); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, _ := s.LoadRules()
	if len(got) != 1 || got[0].Match != "myapp2" {
		t.Fatalf("update not persisted: %+v", got)
	}
}

func TestSetRule_UpdateMissingID(t *testing.T) {
	s := newTestStore(t)
	r := validRule()
	r.ID = "g-nope"
	if err := s.SetRule(r); err == nil {
		t.Fatal("expected error for missing rule id")
	}
}

func TestSetRule_DuplicateName(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetRule(validRule()); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := s.SetRule(validRule()); err == nil {
		t.Fatal("expected duplicate name error")
	}
}

func TestValidateRule_Rejections(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*GuardRule)
		want string
	}{
		{"empty name", func(r *GuardRule) { r.Name = " " }, "name is required"},
		{"empty match", func(r *GuardRule) { r.Match = "" }, "match is required"},
		{"bad mode", func(r *GuardRule) { r.MatchMode = "regex" }, "match_mode must be name or cmdline"},
		{"empty cmd", func(r *GuardRule) { r.RestartCmd = "" }, "restart_cmd is required"},
		{"shell binary", func(r *GuardRule) { r.RestartCmd = "/bin/sh,-c,rm -rf /" }, "is a shell"},
		{"shell by name", func(r *GuardRule) { r.RestartCmd = "bash,script.sh" }, "is a shell"},
		{"metachar", func(r *GuardRule) { r.RestartCmd = "/bin/sleep,300;rm -rf /" }, "metacharacter"},
		{"backtick", func(r *GuardRule) { r.RestartCmd = "/bin/sleep,`id`" }, "metacharacter"},
		{"dollar", func(r *GuardRule) { r.RestartCmd = "/bin/sleep,$(id)" }, "metacharacter"},
		{"pipe", func(r *GuardRule) { r.RestartCmd = "/bin/sleep,300|id" }, "metacharacter"},
		{"binary missing", func(r *GuardRule) { r.RestartCmd = "/no/such/binary,run" }, "not found in PATH"},
		{"negative cooldown", func(r *GuardRule) { r.CooldownSec = -1 }, "cooldown must be >= 0"},
	}
	for _, tc := range cases {
		r := validRule()
		tc.mut(&r)
		err := validateRule(&r)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: expected %q, got %v", tc.name, tc.want, err)
		}
	}
}

func TestSetRule_InvalidRuleNotPersisted(t *testing.T) {
	s := newTestStore(t)
	r := validRule()
	r.RestartCmd = "/bin/sh,-c,id"
	if err := s.SetRule(r); err == nil {
		t.Fatal("expected injection guard rejection")
	}
	if _, err := os.Stat(s.rulesPath()); !os.IsNotExist(err) {
		t.Fatalf("invalid rule must not be persisted, stat err=%v", err)
	}
}

func TestSetRule_InvalidUpdateRollsBack(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetRule(validRule()); err != nil {
		t.Fatalf("set: %v", err)
	}
	rules, _ := s.LoadRules()
	rules[0].RestartCmd = "/bin/sh,-c,id"
	if err := s.SetRule(rules[0]); err == nil {
		t.Fatal("expected rejection")
	}
	got, err := s.LoadRules()
	if err != nil || len(got) != 1 || got[0].RestartCmd != "/bin/sleep,300" {
		t.Fatalf("rollback failed: %+v err=%v", got, err)
	}
}

func TestDeleteRule(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetRule(validRule()); err != nil {
		t.Fatalf("set: %v", err)
	}
	rules, _ := s.LoadRules()
	if err := s.DeleteRule(rules[0].ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	got, _ := s.LoadRules()
	if len(got) != 0 {
		t.Fatalf("delete not persisted: %+v", got)
	}
	if err := s.DeleteRule("g-nope"); err == nil {
		t.Fatal("expected missing rule error")
	}
}

func TestBackupRules_SameSecondNoClobber(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetRule(validRule()); err != nil {
		t.Fatalf("set: %v", err)
	}
	fixed := time.Date(2026, 11, 29, 21, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return fixed }
	// 同秒两次变更：备份不得互相覆盖（WP13 实弹教训）
	rules, _ := s.LoadRules()
	rules[0].Match = "v2"
	if err := s.SetRule(rules[0]); err != nil {
		t.Fatalf("update 1: %v", err)
	}
	rules, _ = s.LoadRules()
	rules[0].Match = "v3"
	if err := s.SetRule(rules[0]); err != nil {
		t.Fatalf("update 2: %v", err)
	}
	bks, _ := filepath.Glob(filepath.Join(s.backupDir(), "guards.*.json"))
	if len(bks) != 2 {
		t.Fatalf("same-second backups clobbered: got %d, want 2 (%v)", len(bks), bks)
	}
}

func TestProbe_NameAndCmdline(t *testing.T) {
	s := newTestStore(t)
	// 伪造 /proc：1234 comm=myapp；5678 cmdline=tail -f myapp.log
	p1 := filepath.Join(s.ProcDir, "1234")
	if err := os.MkdirAll(p1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p1, "comm"), []byte("myapp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p2 := filepath.Join(s.ProcDir, "5678")
	if err := os.MkdirAll(p2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p2, "cmdline"), []byte("tail\x00-f\x00myapp.log\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 非数字目录与缺 comm 的目录必须被跳过
	if err := os.MkdirAll(filepath.Join(s.ProcDir, "self"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.ProcDir, "9999"), 0o755); err != nil {
		t.Fatal(err)
	}

	byName := GuardRule{Match: "myapp", MatchMode: "name"}
	if got := s.probe(&byName); len(got) != 1 || got[0] != 1234 {
		t.Fatalf("name probe: %v", got)
	}
	byCmd := GuardRule{Match: "myapp.log", MatchMode: "cmdline"}
	if got := s.probe(&byCmd); len(got) != 1 || got[0] != 5678 {
		t.Fatalf("cmdline probe: %v", got)
	}
	none := GuardRule{Match: "ghost", MatchMode: "name"}
	if got := s.probe(&none); len(got) != 0 {
		t.Fatalf("empty probe: %v", got)
	}
}

func TestCheck_RestartsDeadProcess_RecordsState(t *testing.T) {
	s := newTestStore(t)
	rule := validRule()
	rule.CooldownSec = 0
	if err := s.SetRule(rule); err != nil {
		t.Fatalf("set: %v", err)
	}
	var spawned int
	s.Spawn = func(argv []string) error {
		spawned++
		if len(argv) != 2 || argv[0] != "/bin/sleep" || argv[1] != "300" {
			t.Fatalf("unexpected restart argv: %v", argv)
		}
		return nil
	}
	st, err := s.Check()
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if len(st) != 1 || st[0].Alive || !st[0].Restarted {
		t.Fatalf("expected dead+restarted: %+v", st)
	}
	if spawned != 1 {
		t.Fatalf("expected 1 spawn, got %d", spawned)
	}
	// 状态落盘：last_restart_ms 已记录
	raw, err := os.ReadFile(s.statePath())
	if err != nil || !strings.Contains(string(raw), "last_restart_ms") {
		t.Fatalf("state not persisted: %s err=%v", raw, err)
	}
}

func TestCheck_CooldownSuppressesRestart(t *testing.T) {
	s := newTestStore(t)
	rule := validRule()
	rule.CooldownSec = 3600
	if err := s.SetRule(rule); err != nil {
		t.Fatalf("set: %v", err)
	}
	spawned := 0
	s.Spawn = func(argv []string) error {
		spawned++
		return nil
	}
	// 首次发现死亡进程：立即拉起（冷却只防反复重启，不拦首次）
	if _, err := s.Check(); err != nil {
		t.Fatalf("check 1: %v", err)
	}
	if spawned != 1 {
		t.Fatalf("expected first spawn, got %d", spawned)
	}
	// 冷却期内再次 check：不重启
	if _, err := s.Check(); err != nil {
		t.Fatalf("check 2: %v", err)
	}
	if spawned != 1 {
		t.Fatalf("cooldown window should suppress, spawned=%d", spawned)
	}
}

func TestCheck_CooldownElapsed_RestartsAgain(t *testing.T) {
	s := newTestStore(t)
	rule := validRule()
	rule.CooldownSec = 60
	if err := s.SetRule(rule); err != nil {
		t.Fatalf("set: %v", err)
	}
	spawned := 0
	s.Spawn = func(argv []string) error {
		spawned++
		return nil
	}
	base := time.Now()
	s.Now = func() time.Time { return base }
	if _, err := s.Check(); err != nil {
		t.Fatalf("check 1: %v", err)
	}
	if spawned != 1 {
		t.Fatalf("expected first spawn, got %d", spawned)
	}
	// 冷却期内：不重启
	s.Now = func() time.Time { return base.Add(30 * time.Second) }
	if _, err := s.Check(); err != nil {
		t.Fatalf("check 2: %v", err)
	}
	if spawned != 1 {
		t.Fatalf("cooldown window should suppress, spawned=%d", spawned)
	}
	// 冷却期外：重启
	s.Now = func() time.Time { return base.Add(61 * time.Second) }
	st, err := s.Check()
	if err != nil {
		t.Fatalf("check 3: %v", err)
	}
	if !st[0].Restarted || spawned != 2 {
		t.Fatalf("expected restart after cooldown: %+v spawned=%d", st, spawned)
	}
}

func TestCheck_RestartErrorRecorded(t *testing.T) {
	s := newTestStore(t)
	rule := validRule()
	rule.CooldownSec = 0
	if err := s.SetRule(rule); err != nil {
		t.Fatalf("set: %v", err)
	}
	s.Spawn = func(argv []string) error {
		return os.ErrNotExist
	}
	st, err := s.Check()
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if st[0].Restarted || st[0].Error == "" {
		t.Fatalf("expected error recorded: %+v", st)
	}
	raw, _ := os.ReadFile(s.statePath())
	if !strings.Contains(string(raw), "last_error") {
		t.Fatalf("last_error not persisted: %s", raw)
	}
}

func TestCheck_DisabledRule_NoRestart(t *testing.T) {
	s := newTestStore(t)
	rule := validRule()
	rule.Enabled = false
	if err := s.SetRule(rule); err != nil {
		t.Fatalf("set: %v", err)
	}
	spawned := 0
	s.Spawn = func(argv []string) error {
		spawned++
		return nil
	}
	st, err := s.Check()
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if st[0].Restarted || spawned != 0 {
		t.Fatalf("disabled rule must not restart: %+v spawned=%d", st, spawned)
	}
}

func TestHandler_Ops(t *testing.T) {
	s := newTestStore(t)
	h := RuntimeHandler(s)
	if res, err := h(map[string]any{
		"op": "set", "name": "web", "match": "myapp", "match_mode": "name",
		"restart_cmd": "/bin/sleep,300", "cooldown_sec": "60", "enabled": "true",
	}); err != nil || res.ExitCode != 0 {
		t.Fatalf("handler set: exit=%d err=%v", res.ExitCode, err)
	}
	res, err := h(map[string]any{"op": "list"})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, `"web"`) {
		t.Fatalf("handler list: exit=%d out=%s err=%v", res.ExitCode, res.Output, err)
	}
	// status/check 会触发重启动作：桩掉 Run，不真拉进程
	s.Spawn = func(argv []string) error {
		return nil
	}
	res, err = h(map[string]any{"op": "status"})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, `"alive":false`) {
		t.Fatalf("handler status: exit=%d out=%s err=%v", res.ExitCode, res.Output, err)
	}
	if res, err := h(map[string]any{"op": "bogus"}); err == nil || res.ExitCode != 2 {
		t.Fatalf("unknown op: exit=%d err=%v", res.ExitCode, err)
	}
	// delete 走 handler
	rules, _ := s.LoadRules()
	if res, err := h(map[string]any{"op": "delete", "id": rules[0].ID}); err != nil || res.ExitCode != 0 {
		t.Fatalf("handler delete: exit=%d err=%v", res.ExitCode, err)
	}
}

func TestHandler_EnabledDefaultsTrue(t *testing.T) {
	s := newTestStore(t)
	h := RuntimeHandler(s)
	if res, err := h(map[string]any{
		"op": "set", "name": "web", "match": "myapp", "match_mode": "name",
		"restart_cmd": "/bin/sleep,300",
	}); err != nil || res.ExitCode != 0 {
		t.Fatalf("handler set: exit=%d err=%v", res.ExitCode, err)
	}
	rules, _ := s.LoadRules()
	if !rules[0].Enabled {
		t.Fatal("enabled should default to true")
	}
}
