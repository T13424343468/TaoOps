package site

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"taoops/agent/internal/modules/registry"
)

// execLookPath is a thin indirection over os/exec for tests.
var execLookPath = func(bin string) (string, error) { return exec.LookPath(bin) }

// Runner abstracts external command execution (nginx -t validation).
// Mirrors sshmgr.Runner: injectable for tests, real exec in production.
type Runner func(bin string, args []string, stdin string) (stdout, stderr string, err error)

func runExec(bin string, args []string, stdin string) (string, string, error) {
	// 与 sshmgr.runExec 同构：真实执行外部命令。
	cmd := exec.Command(bin, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// ProxyRule is one reverse-proxy rule for a site: path prefix → upstream,
// with optional cache toggle and header rewrites. Persisted as JSON next to
// the site config, rendered into the nginx location blocks on apply.
type ProxyRule struct {
	ID        string            `json:"id"`
	Path      string            `json:"path"`
	Upstream  string            `json:"upstream"`
	Cache     bool              `json:"cache"`
	Headers   map[string]string `json:"headers,omitempty"` // set/replace headers
	RemoveHea []string          `json:"remove_headers,omitempty"`
}

// ProxyStore manages per-site proxy rules with backup → validate → rollback.
type ProxyStore struct {
	ConfDir   string
	BackupDir string
	Now       func() time.Time
	Run       Runner // nginx -t validation; nil or nginx missing → stub validation
}

// NewProxyStore wires a ProxyStore over real directories.
func NewProxyStore(confDir, backupDir string) *ProxyStore {
	return &ProxyStore{ConfDir: confDir, BackupDir: backupDir, Now: time.Now, Run: runExec}
}

func (s *ProxyStore) rulesPath(site string) string {
	return filepath.Join(s.ConfDir, sanitizeName(site)+".proxy.json")
}

// validate runs `nginx -t` against the rendered config when nginx exists;
// otherwise falls back to structural validation (balanced braces). The
// fallback is honest: it cannot catch nginx-only syntax errors.
func (s *ProxyStore) validate(cfgPath string) error {
	if _, err := execLookPath("nginx"); err == nil {
		if out, errb, err := s.Run("nginx", []string{"-t", "-c", cfgPath}, ""); err != nil {
			return fmt.Errorf("nginx -t: %s %s", strings.TrimSpace(out), strings.TrimSpace(errb))
		}
		return nil
	}
	// 桩校验：nginx 不在 PATH，做结构校验并如实标注（不冒充 nginx -t）。
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	depth := 0
	for i, line := range strings.Split(string(data), "\n") {
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if depth < 0 {
			return fmt.Errorf("stub validation: unbalanced braces at line %d", i+1)
		}
	}
	if depth != 0 {
		return fmt.Errorf("stub validation: unbalanced braces (depth %d)", depth)
	}
	return nil
}

// LoadRules reads the rule set for a site (empty list if none).
func (s *ProxyStore) LoadRules(siteName string) ([]ProxyRule, error) {
	data, err := os.ReadFile(s.rulesPath(siteName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var rules []ProxyRule
	if err := json.Unmarshal(data, &rules); err != nil {
		return nil, fmt.Errorf("proxy rules corrupt: %w", err)
	}
	return rules, nil
}

func (s *ProxyStore) saveRules(siteName string, rules []ProxyRule) error {
	if err := os.MkdirAll(s.ConfDir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.rulesPath(siteName), raw, 0o644)
}

// backupRules copies the current rules file (if any) before a change.
func (s *ProxyStore) backupRules(siteName string) (string, error) {
	src := s.rulesPath(siteName)
	if _, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	if err := os.MkdirAll(s.BackupDir, 0o755); err != nil {
		return "", err
	}
	stamp := s.Now().Format("20060102-150405")
	dst := filepath.Join(s.BackupDir, fmt.Sprintf("%s.proxy.%s.json", sanitizeName(siteName), stamp))
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return "", err
	}
	return dst, nil
}

// AddRule appends a rule (backup → save → validate → rollback on failure).
func (s *ProxyStore) AddRule(siteName string, rule ProxyRule) error {
	if rule.Path == "" || !strings.HasPrefix(rule.Path, "/") {
		return fmt.Errorf("site: rule path must start with /")
	}
	if rule.Upstream == "" {
		return fmt.Errorf("site: rule upstream is required")
	}
	if !strings.HasPrefix(rule.Upstream, "http://") && !strings.HasPrefix(rule.Upstream, "https://") {
		return fmt.Errorf("site: upstream must be http(s) URL")
	}
	if rule.ID == "" {
		rule.ID = fmt.Sprintf("r-%d", s.Now().UnixNano())
	}
	rules, err := s.LoadRules(siteName)
	if err != nil {
		return err
	}
	for _, r := range rules {
		if r.Path == rule.Path {
			return fmt.Errorf("site: rule for path %q already exists", rule.Path)
		}
	}
	backup, err := s.backupRules(siteName)
	if err != nil {
		return err
	}
	rules = append(rules, rule)
	if err := s.saveRules(siteName, rules); err != nil {
		return err
	}
	cfgPath := s.renderConfig(siteName, rules)
	if err := s.validate(cfgPath); err != nil {
		// 校验失败：回滚规则文件，绝不留下打不开的配置
		if backup != "" {
			if rbErr := s.restoreRules(siteName, backup); rbErr != nil {
				return fmt.Errorf("site: validate failed (%v) AND rollback failed: %v", err, rbErr)
			}
		} else if rmErr := os.Remove(s.rulesPath(siteName)); rmErr != nil && !os.IsNotExist(rmErr) {
			return fmt.Errorf("site: validate failed (%v) AND cleanup failed: %v", err, rmErr)
		}
		return fmt.Errorf("site: validation rejected new rules (rolled back): %v", err)
	}
	return nil
}

// UpdateRule replaces the rule with the same ID.
func (s *ProxyStore) UpdateRule(siteName string, rule ProxyRule) error {
	if rule.ID == "" {
		return fmt.Errorf("site: rule id is required for update")
	}
	rules, err := s.LoadRules(siteName)
	if err != nil {
		return err
	}
	found := false
	for i, r := range rules {
		if r.ID == rule.ID {
			rules[i] = rule
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("site: rule %q does not exist", rule.ID)
	}
	backup, err := s.backupRules(siteName)
	if err != nil {
		return err
	}
	if err := s.saveRules(siteName, rules); err != nil {
		return err
	}
	cfgPath := s.renderConfig(siteName, rules)
	if err := s.validate(cfgPath); err != nil {
		if rbErr := s.restoreRules(siteName, backup); rbErr != nil {
			return fmt.Errorf("site: validate failed (%v) AND rollback failed: %v", err, rbErr)
		}
		return fmt.Errorf("site: validation rejected new rules (rolled back): %v", err)
	}
	return nil
}

// DeleteRule removes the rule with the given ID.
func (s *ProxyStore) DeleteRule(siteName, ruleID string) error {
	rules, err := s.LoadRules(siteName)
	if err != nil {
		return err
	}
	var kept []ProxyRule
	found := false
	for _, r := range rules {
		if r.ID == ruleID {
			found = true
			continue
		}
		kept = append(kept, r)
	}
	if !found {
		return fmt.Errorf("site: rule %q does not exist", ruleID)
	}
	backup, err := s.backupRules(siteName)
	if err != nil {
		return err
	}
	if err := s.saveRules(siteName, kept); err != nil {
		return err
	}
	cfgPath := s.renderConfig(siteName, kept)
	if err := s.validate(cfgPath); err != nil {
		if rbErr := s.restoreRules(siteName, backup); rbErr != nil {
			return fmt.Errorf("site: validate failed (%v) AND rollback failed: %v", err, rbErr)
		}
		return fmt.Errorf("site: validation rejected new rules (rolled back): %v", err)
	}
	return nil
}

// restoreRules restores a rules backup (used on validation failure).
func (s *ProxyStore) restoreRules(siteName, backupPath string) error {
	data, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}
	return os.WriteFile(s.rulesPath(siteName), data, 0o644)
}

// RenderProxyConfig renders the nginx location blocks for the rule set.
// Exported for live-fire evidence: the rendered config is what nginx loads.
func RenderProxyConfig(rules []ProxyRule) string {
	var b strings.Builder
	// 长路径前缀优先（nginx 前缀匹配语义：最长匹配生效，显式排序保证确定性）
	sorted := make([]ProxyRule, len(rules))
	copy(sorted, rules)
	sort.Slice(sorted, func(i, j int) bool { return len(sorted[i].Path) > len(sorted[j].Path) })
	for _, r := range sorted {
		fmt.Fprintf(&b, "    location %s {\n", r.Path)
		fmt.Fprintf(&b, "        proxy_pass %s;\n", r.Upstream)
		fmt.Fprintf(&b, "        proxy_set_header Host $host;\n")
		fmt.Fprintf(&b, "        proxy_set_header X-Real-IP $remote_addr;\n")
		if r.Cache {
			b.WriteString("        proxy_cache app_cache;\n")
			b.WriteString("        proxy_cache_valid 200 10m;\n")
		}
		var keys []string
		for k := range r.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "        proxy_set_header %s %s;\n", k, r.Headers[k])
		}
		for _, h := range r.RemoveHea {
			fmt.Fprintf(&b, "        proxy_set_header %s \"\";\n", h)
		}
		b.WriteString("    }\n")
	}
	return b.String()
}

// renderConfig writes a full nginx config for the site with the rules
// rendered in, for validation. The site's own conf is the source of truth;
// this scratch render is what gets checked.
func (s *ProxyStore) renderConfig(siteName string, rules []ProxyRule) string {
	var b strings.Builder
	b.WriteString("# generated by TaoOps proxy rule manager (scratch for validation)\n")
	// nginx 全量配置必须有 events 节，否则真实 nginx -t 报
	// "no events section in configuration"（2026-12-01 云真机实跑暴露）。
	b.WriteString("events {\n}\n")
	b.WriteString("http {\n")
	b.WriteString("    proxy_cache_path /var/cache/taoops levels=1:2 keys_zone=app_cache:10m;\n")
	fmt.Fprintf(&b, "    server {\n        server_name %s;\n", siteName)
	b.WriteString(RenderProxyConfig(rules))
	b.WriteString("    }\n}\n")
	path := filepath.Join(s.ConfDir, ".proxy-validate", sanitizeName(siteName)+".conf")
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(b.String()), 0o644)
	return path
}

// ProxyHandler returns the registry handler "site.proxy".
// args: op = list|add|update|delete, site, id, path, upstream, cache, headers, remove_headers.
func ProxyHandler(s *ProxyStore) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		siteName, _ := args["site"].(string)
		if siteName == "" {
			return registry.Result{ExitCode: 2}, fmt.Errorf("site: site name is required")
		}
		switch op {
		case "list":
			rules, err := s.LoadRules(siteName)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"rules": rules})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"rules": rules}}, nil
		case "add", "update":
			rule := ProxyRule{
				ID:       str(args["id"]),
				Path:     str(args["path"]),
				Upstream: str(args["upstream"]),
				Cache:    str(args["cache"]) == "true" || str(args["cache"]) == "1",
				Headers:  parseHeaders(args["headers"]),
				RemoveHea: splitList(args["remove_headers"]),
			}
			var err error
			if op == "add" {
				err = s.AddRule(siteName, rule)
			} else {
				err = s.UpdateRule(siteName, rule)
			}
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: op + " ok"}, nil
		case "delete":
			if err := s.DeleteRule(siteName, str(args["id"])); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "deleted " + str(args["id"])}, nil
		default:
			return registry.Result{ExitCode: 2}, fmt.Errorf("site: unknown proxy op %q", op)
		}
	}
}

// RegisterProxy installs the "site.proxy" handler.
func RegisterProxy(r *registry.Registry, s *ProxyStore) error {
	return r.Register("site.proxy", ProxyHandler(s))
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func parseHeaders(v any) map[string]string {
	switch t := v.(type) {
	case map[string]string:
		return t
	case map[string]any:
		out := make(map[string]string, len(t))
		for k, x := range t {
			if s, ok := x.(string); ok {
				out[k] = s
			}
		}
		return out
	case string:
		out := make(map[string]string)
		for _, pair := range strings.Split(t, ";") {
			if k, val, ok := strings.Cut(strings.TrimSpace(pair), "="); ok && k != "" {
				out[k] = val
			}
		}
		return out
	}
	return nil
}

func splitList(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		var out []string
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		if t == "" {
			return nil
		}
		return strings.Split(t, ",")
	}
	return nil
}
