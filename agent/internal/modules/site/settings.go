package site

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// SiteSettings carries the FR-B1-6 tuning knobs for one site. Zero values
// mean "feature off"; the rendered config only emits directives for enabled
// features. Stored as JSON beside the site config, rendered into the nginx
// block on apply.
type SiteSettings struct {
	Rewrite     string   `json:"rewrite"`      // 伪静态模板: none|wordpress|thinkphp|laravel|custom
	RewriteBody string   `json:"rewrite_body"` // custom 模板的自定义规则体
	Redirect    string   `json:"redirect"`     // "" | "https" | 完整目标 URL
	Hotlink     string   `json:"hotlink"`      // "" | "deny-others"（仅允许空 Referer 与本站）
	HTTP2       bool     `json:"http2"`
	Gzip        bool     `json:"gzip"`
	Timeout     int      `json:"timeout"`     // 秒，0=默认
	DirProtect  []string `json:"dir_protect"` // 禁止列目录的路径
	AuthPath    string   `json:"auth_path"`   // 密码访问路径，""=off
	AuthUser    string   `json:"auth_user"`
	QuotaMB     int      `json:"quota_mb"` // 0=off
}

// RewriteTemplates lists the built-in pseudo-static template names.
var RewriteTemplates = []string{"none", "wordpress", "thinkphp", "laravel", "custom"}

// settingsPath returns the JSON sidecar path for a site.
func (m *Manager) settingsPath(name string) string {
	return filepath.Join(m.ConfDir, sanitizeName(name)+".settings.json")
}

// GetSettings loads the tuning settings for a site; missing sidecar = defaults.
func (m *Manager) GetSettings(name string) (*SiteSettings, error) {
	if _, err := os.Stat(m.sitePath(name)); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("site %q does not exist", name)
		}
		return nil, err
	}
	data, err := os.ReadFile(m.settingsPath(name))
	if err != nil {
		if os.IsNotExist(err) {
			return &SiteSettings{Rewrite: "none"}, nil
		}
		return nil, err
	}
	var st SiteSettings
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("site %q settings corrupt: %w", name, err)
	}
	return &st, nil
}

// validate enforces the FR-B1-6 value ranges; returns a human-readable error.
func (st *SiteSettings) validate() error {
	known := false
	for _, t := range RewriteTemplates {
		if st.Rewrite == t {
			known = true
			break
		}
	}
	if !known {
		return fmt.Errorf("site: unknown rewrite template %q", st.Rewrite)
	}
	if st.Rewrite == "custom" && strings.TrimSpace(st.RewriteBody) == "" {
		return fmt.Errorf("site: custom rewrite requires rewrite_body")
	}
	if st.Timeout < 0 || st.Timeout > 86400 {
		return fmt.Errorf("site: timeout out of range 0-86400")
	}
	if st.QuotaMB < 0 {
		return fmt.Errorf("site: quota must be >= 0")
	}
	if st.AuthPath != "" && st.AuthUser == "" {
		return fmt.Errorf("site: auth_path requires auth_user")
	}
	if st.AuthPath != "" && !strings.HasPrefix(st.AuthPath, "/") {
		return fmt.Errorf("site: auth_path must start with /")
	}
	for _, d := range st.DirProtect {
		if !strings.HasPrefix(d, "/") {
			return fmt.Errorf("site: dir_protect entries must start with /")
		}
	}
	return nil
}

// SetSettings validates, backs up, then persists the tuning settings and
// re-renders the site config with the tuning block merged in.
func (m *Manager) SetSettings(name string, st *SiteSettings) error {
	if _, err := os.Stat(m.sitePath(name)); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("site %q does not exist", name)
		}
		return err
	}
	if st == nil {
		return fmt.Errorf("site: settings required")
	}
	if st.Rewrite == "" {
		st.Rewrite = "none"
	}
	if err := st.validate(); err != nil {
		return err
	}
	if err := m.backup(name); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(m.settingsPath(name), raw, 0o644); err != nil {
		return err
	}
	// 重渲染配置：读现有配置主体，剥掉旧调优块，追加新调优块。
	cur, err := os.ReadFile(m.sitePath(name))
	if err != nil {
		return err
	}
	rendered := RenderSettings(stripTuningBlock(string(cur)), st)
	return os.WriteFile(m.sitePath(name), []byte(rendered), 0o644)
}

const tuningBegin = "# BEGIN TAOOPS-TUNING"
const tuningEnd = "# END TAOOPS-TUNING"

// stripTuningBlock removes a previously rendered tuning block, if any.
func stripTuningBlock(cfg string) string {
	i := strings.Index(cfg, tuningBegin)
	if i < 0 {
		return cfg
	}
	j := strings.Index(cfg[i:], tuningEnd)
	if j < 0 {
		return cfg
	}
	end := i + j + len(tuningEnd)
	return strings.TrimRight(cfg[:i], "\n") + "\n" + cfg[end:]
}

// RenderSettings appends the nginx directives for enabled tuning features.
// Pure function: no I/O, unit-testable in isolation.
func RenderSettings(cfg string, st *SiteSettings) string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(cfg, "\n"))
	b.WriteString("\n")
	var t strings.Builder
	t.WriteString(tuningBegin + "\n")
	if st.HTTP2 {
		t.WriteString("    listen 443 http2;\n")
	}
	if st.Gzip {
		t.WriteString("    gzip on;\n    gzip_types text/plain text/css application/json application/javascript;\n")
	}
	if st.Redirect == "https" {
		t.WriteString("    if ($scheme = http) { return 301 https://$host$request_uri; }\n")
	} else if st.Redirect != "" {
		t.WriteString(fmt.Sprintf("    if ($scheme = http) { return 301 %s; }\n", st.Redirect))
	}
	switch st.Rewrite {
	case "wordpress":
		t.WriteString("    location / { try_files $uri $uri/ /index.php?$args; }\n")
	case "thinkphp":
		t.WriteString("    location / { if (!-e $request_filename) { rewrite ^(.*)$ /index.php?s=$1 last; } }\n")
	case "laravel":
		t.WriteString("    location / { try_files $uri $uri/ /index.php?$query_string; }\n")
	case "custom":
		t.WriteString("    # custom rewrite\n" + st.RewriteBody + "\n")
	}
	if st.Hotlink == "deny-others" {
		t.WriteString("    location ~* \\.(jpg|jpeg|png|gif|css|js)$ {\n")
		t.WriteString("        valid_referers none blocked server_names;\n")
		t.WriteString("        if ($invalid_referer) { return 403; }\n")
		t.WriteString("    }\n")
	}
	if st.Timeout > 0 {
		t.WriteString("    proxy_read_timeout " + strconv.Itoa(st.Timeout) + "s;\n")
		t.WriteString("    proxy_send_timeout " + strconv.Itoa(st.Timeout) + "s;\n")
	}
	for _, d := range st.DirProtect {
		t.WriteString("    location " + d + " { autoindex off; }\n")
	}
	if st.AuthPath != "" {
		t.WriteString("    location " + st.AuthPath + " { auth_basic \"restricted\"; auth_basic_user_file /etc/nginx/htpasswd; }\n")
	}
	if st.QuotaMB > 0 {
		t.WriteString("    # quota: " + strconv.Itoa(st.QuotaMB) + "MB\n")
	}
	t.WriteString(tuningEnd + "\n")
	return b.String() + "\n" + t.String()
}
