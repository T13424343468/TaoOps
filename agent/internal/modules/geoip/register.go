package geoip

import (
	"encoding/json"
	"fmt"
	"strings"

	"taoops/agent/internal/modules/registry"
)

// Handler returns the registry handler "geoip.manage" (FR-B5-5).
func Handler(m *Manager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "match_test":
			ips := splitIPs(args["ips"])
			if len(ips) == 0 {
				return registry.Result{ExitCode: 1}, fmt.Errorf("geoip: ips required")
			}
			results := m.MatchBatch(ips)
			data, _ := json.Marshal(results)
			return registry.Result{ExitCode: 0, Output: "match ok", Data: map[string]any{"results": json.RawMessage(data)}}, nil
		case "reload":
			if err := m.Reload(); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "reload ok"}, nil
		case "rules":
			rules, loadErr := m.Status()
			data, _ := json.Marshal(map[string]any{"rules": rules, "load_error": loadErr})
			return registry.Result{ExitCode: 0, Output: "rules ok", Data: map[string]any{"status": json.RawMessage(data)}}, nil
		case "set_rules":
			raw, _ := args["rules"].(string)
			if strings.TrimSpace(raw) == "" {
				return registry.Result{ExitCode: 1}, fmt.Errorf("geoip: rules required")
			}
			var rules Rules
			if err := json.Unmarshal([]byte(raw), &rules); err != nil {
				return registry.Result{ExitCode: 1}, fmt.Errorf("geoip: bad rules json: %w", err)
			}
			if err := m.Save(rules); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "set_rules ok"}, nil
		case "report":
			ips := splitIPs(args["ips"])
			if len(ips) == 0 {
				return registry.Result{ExitCode: 1}, fmt.Errorf("geoip: ips required")
			}
			counts := m.Report(ips)
			data, _ := json.Marshal(counts)
			return registry.Result{ExitCode: 0, Output: "report ok", Data: map[string]any{"by_region": json.RawMessage(data)}}, nil
		default:
			return registry.Result{ExitCode: 1}, fmt.Errorf("geoip: unsupported op %q", op)
		}
	}
}

// splitIPs parses the comma-separated ips argument.
func splitIPs(v any) []string {
	s, _ := v.(string)
	var out []string
	for _, p := range strings.Split(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// Register wires the geoip handler into the module registry.
func Register(r *registry.Registry, m *Manager) error {
	return r.Register("geoip.manage", Handler(m))
}
