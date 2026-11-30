package geoip

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func newMgr(t *testing.T) *Manager {
	t.Helper()
	p := filepath.Join(t.TempDir(), "geoip", "rules.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Manager{RulesPath: p}
}

func TestBuiltinClassification(t *testing.T) {
	m := newMgr(t)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ ip, region string }{
		{"127.0.0.1", "环回"},
		{"192.168.1.10", "内网"},
		{"10.2.3.4", "内网"},
		{"172.20.1.1", "内网"},
		{"169.254.9.9", "链路本地"},
		{"100.64.0.1", "运营商NAT"},
		{"203.0.113.7", "文档段"},
		{"224.0.0.5", "组播"},
		{"::1", "环回"},
		{"fe80::1", "链路本地"},
	}
	for _, c := range cases {
		res, err := m.Match(c.ip)
		if err != nil {
			t.Fatalf("%s: %v", c.ip, err)
		}
		if res.Region != c.region || res.Source != "builtin" || res.Action != "deny" {
			t.Fatalf("%s: got %+v, want region=%s builtin deny", c.ip, res, c.region)
		}
	}
}

func TestLongestPrefixWins(t *testing.T) {
	m := newMgr(t)
	rules := Rules{DefaultAction: "allow", Regions: []Rule{
		{Name: "宽段", Action: "deny", CIDRs: []string{"8.0.0.0/8"}},
		{Name: "窄段", Action: "allow", CIDRs: []string{"8.8.8.0/24"}},
	}}
	if err := m.Save(rules); err != nil {
		t.Fatal(err)
	}
	res, err := m.Match("8.8.8.1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Region != "窄段" || res.Action != "allow" || res.Source != "rule" {
		t.Fatalf("longest prefix: got %+v", res)
	}
	res, _ = m.Match("8.9.0.1")
	if res.Region != "宽段" || res.Action != "deny" {
		t.Fatalf("fallback to shorter rule: got %+v", res)
	}
	res, _ = m.Match("9.9.9.9")
	if res.Region != "未匹配" || res.Action != "allow" || res.Source != "default" {
		t.Fatalf("default action: got %+v", res)
	}
}

func TestBuiltinNotOverridable(t *testing.T) {
	m := newMgr(t)
	rules := Rules{DefaultAction: "allow", Regions: []Rule{
		{Name: "伪内网", Action: "allow", CIDRs: []string{"192.168.0.0/16"}},
	}}
	if err := m.Save(rules); err != nil {
		t.Fatal(err)
	}
	res, _ := m.Match("192.168.1.1")
	if res.Source != "builtin" || res.Action != "deny" {
		t.Fatalf("builtin must pin private space: got %+v", res)
	}
}

func TestSaveValidation(t *testing.T) {
	m := newMgr(t)
	if err := m.Save(Rules{DefaultAction: "maybe"}); err == nil {
		t.Fatal("bad default_action should be rejected")
	}
	if err := m.Save(Rules{DefaultAction: "allow", Regions: []Rule{{Name: "", Action: "deny", CIDRs: []string{"1.0.0.0/8"}}}}); err == nil {
		t.Fatal("empty region name should be rejected")
	}
	if err := m.Save(Rules{DefaultAction: "allow", Regions: []Rule{{Name: "x", Action: "deny", CIDRs: []string{"1.0.0.0/999"}}}}); err == nil {
		t.Fatal("bad cidr should be rejected")
	}
	if err := m.Save(Rules{DefaultAction: "allow", Regions: []Rule{{Name: "x", Action: "deny", CIDRs: nil}}}); err == nil {
		t.Fatal("empty cidr list should be rejected")
	}
}

func TestCorruptRulesKeepsLastGood(t *testing.T) {
	m := newMgr(t)
	if err := m.Save(Rules{DefaultAction: "deny", Regions: []Rule{{Name: "A", Action: "allow", CIDRs: []string{"1.1.1.0/24"}}}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.RulesPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Reload(); err == nil {
		t.Fatal("corrupt reload should error")
	}
	res, _ := m.Match("1.1.1.5")
	if res.Region != "A" {
		t.Fatalf("last good rules should survive: got %+v", res)
	}
	_, loadErr := m.Status()
	if loadErr == "" {
		t.Fatal("load error should be surfaced")
	}
}

func TestMissingRulesDefaultsAllow(t *testing.T) {
	m := newMgr(t)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	res, _ := m.Match("8.8.8.8")
	if res.Action != "allow" || res.Source != "default" {
		t.Fatalf("missing rules -> default allow: got %+v", res)
	}
}

func TestBadCIDRSkippedNotFatal(t *testing.T) {
	m := newMgr(t)
	raw := `{"default_action":"allow","regions":[{"name":"A","action":"deny","cidrs":["1.2.3.0/24","not-a-cidr"]}]}`
	if err := os.WriteFile(m.RulesPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Load(); err != nil {
		t.Fatalf("bad cidr line should be skipped: %v", err)
	}
	res, _ := m.Match("1.2.3.4")
	if res.Region != "A" || res.Action != "deny" {
		t.Fatalf("good cidr should still match: got %+v", res)
	}
}

func TestMatchBatchInlineErrors(t *testing.T) {
	m := newMgr(t)
	_ = m.Load()
	res := m.MatchBatch([]string{"8.8.8.8", "not-an-ip", "192.168.0.1"})
	if len(res) != 3 {
		t.Fatalf("batch length: %d", len(res))
	}
	if res[0].Source != "default" || res[1].Source != "error" || res[2].Source != "builtin" {
		t.Fatalf("batch sources: %+v", res)
	}
}

func TestReportAggregation(t *testing.T) {
	m := newMgr(t)
	if err := m.Save(Rules{DefaultAction: "allow", Regions: []Rule{
		{Name: "A区", Action: "deny", CIDRs: []string{"1.1.0.0/16"}},
	}}); err != nil {
		t.Fatal(err)
	}
	ips := []string{"1.1.1.1", "1.1.2.2", "1.1.3.3", "192.168.0.5", "8.8.8.8", "bad-ip"}
	counts := m.Report(ips)
	if len(counts) != 4 {
		t.Fatalf("expected 4 regions, got %+v", counts)
	}
	if counts[0].Region != "A区" || counts[0].Count != 3 {
		t.Fatalf("top region: %+v", counts[0])
	}
	// 稳定排序：同计数按区域名序（"-" < "内网" < "未匹配"）
	if counts[1].Region != "-" || counts[2].Region != "内网" || counts[3].Region != "未匹配" {
		t.Fatalf("tie order unstable: %+v", counts)
	}
	data, _ := json.Marshal(counts)
	if len(data) == 0 {
		t.Fatal("marshal failed")
	}
}

func TestMatchBadIP(t *testing.T) {
	m := newMgr(t)
	_ = m.Load()
	if _, err := m.Match("999.1.1.1"); err == nil {
		t.Fatal("bad ip should error")
	}
	if _, err := m.Match(""); err == nil {
		t.Fatal("empty ip should error")
	}
}

// TestGeoIpLiveFire is the live-fire gate (FR-B5-5): real filesystem rules
// save → hot reload → longest-prefix match → builtin pinning → report
// aggregation → corrupt-file recovery. Gated by TAOOPS_GEOIP_LIVE=1 so
// ordinary unit runs stay hermetic.
func TestGeoIpLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_GEOIP_LIVE") != "1" {
		t.Skip("live-fire gate: set TAOOPS_GEOIP_LIVE=1")
	}
	dir := os.Getenv("TAOOPS_GEOIP_RULES")
	if dir == "" {
		t.Fatal("TAOOPS_GEOIP_RULES required")
	}
	m := NewManager(dir)

	// ① 真实文件系统保存规则（落盘 0600）。
	rules := Rules{DefaultAction: "deny", Regions: []Rule{
		{Name: "海外宽段", Action: "deny", CIDRs: []string{"8.0.0.0/8"}},
		{Name: "信任窄段", Action: "allow", CIDRs: []string{"8.8.8.0/24"}},
	}}
	if err := m.Save(rules); err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("rules file missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("rules file perm = %v, want 0600", info.Mode().Perm())
	}

	// ② 新实例热加载（模拟进程重启后规则仍在）。
	m2 := NewManager(dir)
	if err := m2.Load(); err != nil {
		t.Fatalf("reload: %v", err)
	}

	// ③ 最长前缀匹配：窄段放行压过宽段封禁；未命中走默认封禁。
	res, err := m2.Match("8.8.8.1")
	if err != nil || res.Region != "信任窄段" || res.Action != "allow" {
		t.Fatalf("narrow match: %+v err=%v", res, err)
	}
	res, err = m2.Match("8.8.4.4")
	if err != nil || res.Region != "海外宽段" || res.Action != "deny" {
		t.Fatalf("wide match: %+v err=%v", res, err)
	}
	res, err = m2.Match("9.9.9.9")
	if err != nil || res.Source != "default" || res.Action != "deny" {
		t.Fatalf("default action: %+v err=%v", res, err)
	}

	// ④ 内置表钉住：内网 IP 不受用户规则影响。
	res, err = m2.Match("192.168.1.1")
	if err != nil || res.Source != "builtin" || res.Region != "内网" {
		t.Fatalf("builtin pin: %+v err=%v", res, err)
	}

	// ⑤ 报表聚合（真实规则集）。
	counts := m2.Report([]string{"8.8.8.1", "8.8.8.2", "8.8.4.4", "9.9.9.9", "192.168.0.1"})
	if len(counts) == 0 || counts[0].Region != "信任窄段" || counts[0].Count != 2 {
		t.Fatalf("report top: %+v", counts)
	}

	// ⑥ 规则文件损坏：Load 报错且保留内置表可用（不 panic、不拒服务）。
	if err := os.WriteFile(dir, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	m3 := NewManager(dir)
	if err := m3.Load(); err == nil {
		t.Fatal("corrupt rules should error")
	}
	if _, err := m3.Match("8.8.8.1"); err != nil {
		t.Fatalf("corrupt rules must not break matching: %v", err)
	}

	// ⑦ 恢复：写回合法规则后热重载恢复完整分类。
	if err := m.Save(rules); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := m.Match("8.8.8.1"); err != nil {
		t.Fatalf("restore match: %v", err)
	}
}

func TestNewManagerAndLoadErrors(t *testing.T) {
	// NewManager 构造 + Load 正常路径。
	dir := t.TempDir()
	p := filepath.Join(dir, "geoip", "rules.json")
	m := NewManager(p)
	if m.RulesPath != p {
		t.Fatal("RulesPath not set")
	}
	if err := m.Load(); err != nil {
		t.Fatalf("missing file load: %v", err)
	}

	// Load 读到目录（非 NotExist 错误分支）。
	dirPath := filepath.Join(dir, "as-dir")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	mDir := NewManager(dirPath)
	if err := mDir.Load(); err == nil {
		t.Fatal("directory as rules should error")
	} else if mDir.loadError == "" {
		t.Fatal("load error not recorded")
	}
}

func TestApplyInvalidActionDefaultsDeny(t *testing.T) {
	m := newMgr(t)
	rules := Rules{DefaultAction: "allow", Regions: []Rule{
		{Name: "坏动作", Action: "block", CIDRs: []string{"1.2.3.0/24"}},
	}}
	if err := m.Save(rules); err != nil {
		t.Fatal(err)
	}
	res, err := m.Match("1.2.3.4")
	if err != nil || res.Action != "deny" {
		t.Fatalf("invalid action should coerce to deny: %+v err=%v", res, err)
	}
}

func TestSaveErrorPaths(t *testing.T) {
	// MkdirAll 失败：父路径被文件占用。
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(filepath.Join(blocker, "sub", "rules.json"))
	if err := m.Save(Rules{DefaultAction: "allow", Regions: []Rule{
		{Name: "a", Action: "deny", CIDRs: []string{"1.0.0.0/8"}},
	}}); err == nil {
		t.Fatal("mkdir under file should fail")
	}

	// WriteFile 失败：规则路径本身是目录。
	dirPath := filepath.Join(dir, "as-rules-dir")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	m2 := NewManager(dirPath)
	if err := m2.Save(Rules{DefaultAction: "allow", Regions: []Rule{
		{Name: "a", Action: "deny", CIDRs: []string{"1.0.0.0/8"}},
	}}); err == nil {
		t.Fatal("write to directory should fail")
	}
}

func TestHandlerMatchTestRequiresIPs(t *testing.T) {
	m := newMgr(t)
	_ = m.Load()
	h := Handler(m)
	if _, err := h(map[string]any{"op": "match_test", "ips": ""}); err == nil {
		t.Fatal("empty ips should error")
	}
}

func TestHandlerReloadError(t *testing.T) {
	// reload 失败分支：规则路径是目录，Load 报错。
	dir := t.TempDir()
	dirPath := filepath.Join(dir, "as-dir")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewManager(dirPath)
	h := Handler(m)
	if _, err := h(map[string]any{"op": "reload"}); err == nil {
		t.Fatal("reload on directory should error")
	}
}
