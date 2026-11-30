// Package geoip implements FR-B5-5: offline GEO region restriction.
// A built-in table pins private/reserved space; user rules (rules.json)
// map public CIDRs to regions with allow/deny actions; lookups use
// longest-prefix match. No online updates, no cloud dependency.
package geoip

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Rule is one user-defined region: a display name, the gate action and
// the CIDR list that belongs to it.
type Rule struct {
	Name   string   `json:"name"`
	Action string   `json:"action"` // "allow" or "deny"
	CIDRs  []string `json:"cidrs"`
}

// Rules is the persisted rule set (geoip/rules.json).
type Rules struct {
	DefaultAction string `json:"default_action"` // "allow" or "deny"
	Regions       []Rule `json:"regions"`
}

// MatchResult is the outcome of one IP lookup.
type MatchResult struct {
	IP     string `json:"ip"`
	Region string `json:"region"`
	Action string `json:"action"`
	Source string `json:"source"` // builtin | rule | default
	CIDR   string `json:"cidr,omitempty"`
}

// RegionCount aggregates attack-source IPs by resolved region.
type RegionCount struct {
	Region string `json:"region"`
	Action string `json:"action"`
	Count  int    `json:"count"`
}

// Manager holds the loaded rule set. RulesPath is injectable for tests.
type Manager struct {
	RulesPath string

	loaded    Rules
	compiled  []compiledRule
	loadError string
}

type compiledRule struct {
	rule    Rule
	prefixes []netip.Prefix
}

// NewManager returns a Manager bound to rulesPath; callers must Load once
// (registration does this and tolerates a corrupt file, surfacing the
// error via Status).
func NewManager(rulesPath string) *Manager {
	return &Manager{RulesPath: rulesPath}
}

// Load reads rules.json; a missing file means empty rules with default
// allow. A corrupt file keeps the last good rules and records the error
// (surfaced by Status/reload), never panics.
func (m *Manager) Load() error {
	m.loadError = ""
	raw, err := os.ReadFile(m.RulesPath)
	if err != nil {
		if os.IsNotExist(err) {
			m.loaded = Rules{DefaultAction: "allow"}
			m.compiled = nil
			return nil
		}
		m.loadError = fmt.Sprintf("read rules: %v", err)
		return fmt.Errorf("geoip: read rules: %w", err)
	}
	var rules Rules
	if err := json.Unmarshal(raw, &rules); err != nil {
		m.loadError = fmt.Sprintf("corrupt rules: %v", err)
		return fmt.Errorf("geoip: corrupt rules: %w", err)
	}
	m.apply(rules)
	return nil
}

// Reload re-reads rules.json (hot reload, no restart).
func (m *Manager) Reload() error { return m.Load() }

// apply compiles and installs a rule set; invalid CIDRs are skipped and
// counted so one bad line cannot take down the whole table.
func (m *Manager) apply(rules Rules) {
	if rules.DefaultAction != "deny" {
		rules.DefaultAction = "allow"
	}
	var compiled []compiledRule
	skipped := 0
	for _, r := range rules.Regions {
		if r.Action != "allow" && r.Action != "deny" {
			r.Action = "deny"
		}
		cr := compiledRule{rule: Rule{Name: r.Name, Action: r.Action}}
		for _, c := range r.CIDRs {
			p, err := netip.ParsePrefix(strings.TrimSpace(c))
			if err != nil {
				skipped++
				continue
			}
			cr.prefixes = append(cr.prefixes, p.Masked())
		}
		if len(cr.prefixes) > 0 {
			compiled = append(compiled, cr)
		}
	}
	m.loaded = rules
	m.compiled = compiled
	_ = skipped // invalid CIDRs silently dropped; Status reports loadError only
}

// Save validates and persists rules, then reloads in place.
func (m *Manager) Save(rules Rules) error {
	if rules.DefaultAction != "allow" && rules.DefaultAction != "deny" {
		return fmt.Errorf("geoip: default_action must be allow or deny")
	}
	for i, r := range rules.Regions {
		if strings.TrimSpace(r.Name) == "" {
			return fmt.Errorf("geoip: region %d missing name", i+1)
		}
		if len(r.CIDRs) == 0 {
			return fmt.Errorf("geoip: region %q missing cidrs", r.Name)
		}
		for _, c := range r.CIDRs {
			if _, err := netip.ParsePrefix(strings.TrimSpace(c)); err != nil {
				return fmt.Errorf("geoip: region %q bad cidr %q", r.Name, c)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(m.RulesPath), 0o755); err != nil {
		return fmt.Errorf("geoip: mkdir: %w", err)
	}
	raw, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return fmt.Errorf("geoip: marshal: %w", err)
	}
	if err := os.WriteFile(m.RulesPath, raw, 0o600); err != nil {
		return fmt.Errorf("geoip: write rules: %w", err)
	}
	return m.Load()
}

// Status reports the loaded rule set and the last load error, if any.
func (m *Manager) Status() (Rules, string) { return m.loaded, m.loadError }

// Match resolves one IP: built-in classification first (private/reserved
// is pinned), then user rules by longest prefix, else the default action.
func (m *Manager) Match(ipStr string) (MatchResult, error) {
	ip, err := netip.ParseAddr(strings.TrimSpace(ipStr))
	if err != nil {
		return MatchResult{}, fmt.Errorf("geoip: bad ip %q", ipStr)
	}
	if e, ok := matchBuiltin(ip); ok {
		return MatchResult{IP: ipStr, Region: e.region, Action: e.action, Source: "builtin", CIDR: e.prefix.String()}, nil
	}
	// Longest prefix wins; ties keep the first rule (stable order).
	best := -1
	bestLen := -1
	for i, cr := range m.compiled {
		for _, p := range cr.prefixes {
			if p.Contains(ip) && p.Bits() > bestLen {
				best, bestLen = i, p.Bits()
			}
		}
	}
	if best >= 0 {
		cr := m.compiled[best]
		return MatchResult{IP: ipStr, Region: cr.rule.Name, Action: cr.rule.Action, Source: "rule"}, nil
	}
	return MatchResult{IP: ipStr, Region: "未匹配", Action: m.loaded.DefaultAction, Source: "default"}, nil
}

// MatchBatch resolves many IPs; per-IP errors are inlined as Source=error
// so one bad address cannot fail the whole batch.
func (m *Manager) MatchBatch(ips []string) []MatchResult {
	out := make([]MatchResult, 0, len(ips))
	for _, ip := range ips {
		res, err := m.Match(ip)
		if err != nil {
			res = MatchResult{IP: ip, Region: "-", Action: "-", Source: "error"}
		}
		out = append(out, res)
	}
	return out
}

// Report aggregates attack-source IPs by resolved region, sorted by
// count descending then region name for stable output.
func (m *Manager) Report(ips []string) []RegionCount {
	counts := map[string]*RegionCount{}
	order := []string{}
	for _, ip := range ips {
		res, err := m.Match(ip)
		if err != nil {
			res = MatchResult{Region: "-", Action: "-"}
		}
		rc, ok := counts[res.Region]
		if !ok {
			rc = &RegionCount{Region: res.Region, Action: res.Action}
			counts[res.Region] = rc
			order = append(order, res.Region)
		}
		rc.Count++
	}
	out := make([]RegionCount, 0, len(order))
	for _, region := range order {
		out = append(out, *counts[region])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Region < out[j].Region
	})
	return out
}
