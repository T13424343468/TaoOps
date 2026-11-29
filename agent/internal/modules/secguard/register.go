// Package secguard wires the FR-C2 SSH brute-force handlers into the registry.
package secguard

import (
	"encoding/json"
	"fmt"

	"taoops/agent/internal/modules/registry"
)

// Handler returns the registry handler "sec.manage".
func Handler(m *Manager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "scan":
			summary, err := m.Scan()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			data, _ := json.Marshal(summary)
			return registry.Result{ExitCode: 0, Output: "scan ok", Data: map[string]any{"summary": json.RawMessage(data)}}, nil
		case "lockouts":
			lockouts, err := m.Lockouts()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			data, _ := json.Marshal(lockouts)
			return registry.Result{ExitCode: 0, Output: "ok", Data: map[string]any{"lockouts": json.RawMessage(data)}}, nil
		case "harden_scan":
			rep, err := m.ScanHarden()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			data, _ := json.Marshal(rep)
			return registry.Result{ExitCode: 0, Output: "harden_scan ok", Data: map[string]any{"report": json.RawMessage(data)}}, nil
		case "harden_apply":
			rep, err := m.ApplyHarden()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			data, _ := json.Marshal(rep)
			return registry.Result{ExitCode: 0, Output: "harden_apply ok", Data: map[string]any{"report": json.RawMessage(data)}}, nil
		case "wordscan":
			cfg := WordscanConfig{}
			if root, ok := args["root"].(string); ok {
				cfg.Root = root
			}
			if raw, ok := args["words"].([]any); ok {
				for _, w := range raw {
					if s, ok := w.(string); ok {
						cfg.Words = append(cfg.Words, s)
					}
				}
			}
			if raw, ok := args["extensions"].([]any); ok {
				for _, e := range raw {
					if s, ok := e.(string); ok {
						cfg.Extensions = append(cfg.Extensions, s)
					}
				}
			}
			if v, ok := args["max_depth"].(float64); ok {
				cfg.MaxDepth = int(v)
			}
			if v, ok := args["max_file_kb"].(float64); ok {
				cfg.MaxFileKB = int64(v)
			}
			rep, err := m.ScanWords(cfg)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			data, _ := json.Marshal(rep)
			return registry.Result{ExitCode: 0, Output: "wordscan ok", Data: map[string]any{"report": json.RawMessage(data)}}, nil
		case "report_export":
			dir, _ := args["dir"].(string)
			format, _ := args["format"].(string)
			if format == "" {
				format = "json"
			}
			sections := map[string]any{}
			if raw, ok := args["sections"].(map[string]any); ok {
				sections = raw
			}
			// Default: bundle the latest harden scan so the op is self-contained.
			if len(sections) == 0 {
				rep, err := m.ScanHarden()
				if err != nil {
					return registry.Result{ExitCode: 1}, err
				}
				sections["加固基线"] = rep
			}
			path, err := m.ExportReport(dir, format, sections)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "report_export ok", Data: map[string]any{"path": path}}, nil
		}
		return registry.Result{ExitCode: 2}, fmt.Errorf("secguard: unknown op %q", op)
	}
}

// Register installs the secguard handlers into r.
func Register(r *registry.Registry, m *Manager) error {
	return r.Register("sec.manage", Handler(m))
}
