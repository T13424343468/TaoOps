package geoip

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"taoops/agent/internal/modules/registry"
)

func newRegMgr(t *testing.T) *Manager {
	t.Helper()
	m := &Manager{RulesPath: filepath.Join(t.TempDir(), "geoip", "rules.json")}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestHandlerMatchTest(t *testing.T) {
	h := Handler(newRegMgr(t))
	res, err := h(map[string]any{"op": "match_test", "ips": "192.168.1.1, 8.8.8.8"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("match_test: %v %+v", err, res)
	}
	var results []MatchResult
	_ = json.Unmarshal(res.Data["results"].(json.RawMessage), &results)
	if len(results) != 2 || results[0].Source != "builtin" || results[1].Source != "default" {
		t.Fatalf("results: %+v", results)
	}
	if _, err := h(map[string]any{"op": "match_test"}); err == nil {
		t.Fatal("missing ips should error")
	}
}

func TestHandlerRulesRoundTrip(t *testing.T) {
	m := newRegMgr(t)
	h := Handler(m)
	rulesJSON := `{"default_action":"deny","regions":[{"name":"A","action":"allow","cidrs":["1.0.0.0/8"]}]}`
	res, err := h(map[string]any{"op": "set_rules", "rules": rulesJSON})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("set_rules: %v", err)
	}
	res, err = h(map[string]any{"op": "rules"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("rules: %v", err)
	}
	var status struct {
		Rules     Rules  `json:"rules"`
		LoadError string `json:"load_error"`
	}
	_ = json.Unmarshal(res.Data["status"].(json.RawMessage), &status)
	if status.Rules.DefaultAction != "deny" || len(status.Rules.Regions) != 1 || status.LoadError != "" {
		t.Fatalf("status: %+v", status)
	}
	// 热重载生效：新规则即刻参与匹配
	mr, _ := m.Match("1.2.3.4")
	if mr.Region != "A" || mr.Action != "allow" {
		t.Fatalf("hot reload: %+v", mr)
	}
}

func TestHandlerSetRulesValidation(t *testing.T) {
	h := Handler(newRegMgr(t))
	if _, err := h(map[string]any{"op": "set_rules"}); err == nil {
		t.Fatal("missing rules should error")
	}
	if _, err := h(map[string]any{"op": "set_rules", "rules": "{bad"}); err == nil {
		t.Fatal("bad json should error")
	}
	if _, err := h(map[string]any{"op": "set_rules", "rules": `{"default_action":"x"}`}); err == nil {
		t.Fatal("bad default_action should error")
	}
}

func TestHandlerReloadAndReport(t *testing.T) {
	m := newRegMgr(t)
	h := Handler(m)
	if _, err := h(map[string]any{"op": "reload"}); err != nil {
		t.Fatalf("reload: %v", err)
	}
	res, err := h(map[string]any{"op": "report", "ips": "1.1.1.1,1.1.1.2,8.8.8.8"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("report: %v", err)
	}
	if !strings.Contains(string(res.Data["by_region"].(json.RawMessage)), "未匹配") {
		t.Fatalf("by_region: %s", res.Data["by_region"])
	}
	if _, err := h(map[string]any{"op": "report"}); err == nil {
		t.Fatal("missing ips should error")
	}
}

func TestHandlerUnknownOp(t *testing.T) {
	h := Handler(newRegMgr(t))
	res, err := h(map[string]any{"op": "nope"})
	if err == nil || res.ExitCode != 1 {
		t.Fatalf("unknown op should fail: %v", err)
	}
	if !strings.Contains(err.Error(), "unsupported op") {
		t.Fatalf("error text: %v", err)
	}
}

func TestRegisterWires(t *testing.T) {
	r := registry.New()
	if err := Register(r, newRegMgr(t)); err != nil {
		t.Fatal(err)
	}
	h, ok := r.Get("geoip.manage")
	if !ok {
		t.Fatal("geoip.manage not registered")
	}
	if _, err := h(map[string]any{"op": "rules"}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
}
