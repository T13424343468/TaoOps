// Package webserver implements FR-B1-1/B1-2 (web server & PHP multi-version
// management): Nginx/Apache detection, whitelisted service actions, PHP
// version switching over atomic symlinks (validate first, then repoint),
// PHP extension listing/installation, and a managed config block with
// backup-before-change and rollback-on-failure. All external commands go
// through a Runner so tests can fake them.
package webserver

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"taoops/agent/internal/modules/registry"
)

// Runner executes external commands; tests inject fakes.
type Runner func(bin string, args []string, stdin string) (stdout, stderr string, err error)

// Manager manages web server detection, service actions, PHP versions and
// the managed config block.
type Manager struct {
	Run         Runner
	VersionsDir string // PHP managed roots: VersionsDir/<version>/, current -> symlink
	ConfPath    string // managed config file (managed block markers)
	BackupDir   string // timestamped config backups
	Now         func() time.Time
	// Validate validates candidate config content before it is applied;
	// nil falls back to structural validation (nginx -t when available).
	Validate func(content string) error
}

// NewManager wires a Manager over real directories.
func NewManager(versionsDir, confPath, backupDir string) *Manager {
	return &Manager{Run: runExec, VersionsDir: versionsDir, ConfPath: confPath, BackupDir: backupDir, Now: time.Now}
}

func runExec(bin string, args []string, stdin string) (string, string, error) {
	cmd := exec.Command(bin, args...)
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return out.String(), errBuf.String(), err
}

// ServerInfo is one detected web server / runtime component.
type ServerInfo struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"` // webserver | php
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
}

var serviceActions = map[string]bool{
	"start": true, "stop": true, "restart": true, "reload": true, "status": true,
}

// Detect probes well-known web server and PHP binaries via the runner.
func (m *Manager) Detect() ([]ServerInfo, error) {
	var out []ServerInfo
	probes := []struct{ name, kind, bin string }{
		{"nginx", "webserver", "nginx"},
		{"apache", "webserver", "apache2"},
		{"apache", "webserver", "httpd"},
		{"php-fpm", "php", "php-fpm"},
	}
	seen := map[string]bool{}
	for _, p := range probes {
		if seen[p.name] {
			continue
		}
		stdout, _, err := m.Run("which", []string{p.bin}, "")
		if err != nil || strings.TrimSpace(stdout) == "" {
			continue
		}
		seen[p.name] = true
		info := ServerInfo{Name: p.name, Kind: p.kind, Path: strings.TrimSpace(stdout)}
		if vOut, _, vErr := m.Run(p.bin, []string{"-v"}, ""); vErr == nil {
			info.Version = firstLine(vOut)
		}
		out = append(out, info)
	}
	return out, nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

// Service runs a whitelisted action for a sanitized unit name.
func (m *Manager) Service(action, unit string) error {
	if !serviceActions[action] {
		return fmt.Errorf("webserver: unknown service action %q", action)
	}
	if unit == "" || strings.ContainsAny(unit, " \t;&|") {
		return fmt.Errorf("webserver: invalid unit name")
	}
	_, stderr, err := m.Run("systemctl", []string{action, unit}, "")
	if err != nil {
		return fmt.Errorf("webserver: systemctl %s %s failed: %s", action, unit, stderr)
	}
	return nil
}

// PhpVersions lists managed PHP versions under VersionsDir.
func (m *Manager) PhpVersions() ([]string, error) {
	entries, err := os.ReadDir(m.VersionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("webserver: no managed PHP versions")
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// PhpSwitch repoints the "current" symlink atomically (temp symlink then
// rename). Refuses unknown versions: validate first, then repoint.
func (m *Manager) PhpSwitch(version string) error {
	target := filepath.Join(m.VersionsDir, sanitize(version))
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		return fmt.Errorf("webserver: PHP version %q not found", version)
	}
	if err := os.MkdirAll(m.VersionsDir, 0o755); err != nil {
		return err
	}
	link := filepath.Join(m.VersionsDir, "current")
	tmp := link + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(sanitize(version), tmp); err != nil {
		return err
	}
	return os.Rename(tmp, link)
}

// PhpCurrent resolves the active PHP version.
func (m *Manager) PhpCurrent() (string, error) {
	dest, err := os.Readlink(filepath.Join(m.VersionsDir, "current"))
	if err != nil {
		return "", fmt.Errorf("webserver: no current PHP version")
	}
	return dest, nil
}

// phpBin returns the CLI binary of the current PHP version.
func (m *Manager) phpBin() (string, error) {
	cur, err := m.PhpCurrent()
	if err != nil {
		return "", err
	}
	bin := filepath.Join(m.VersionsDir, cur, "bin", "php")
	if info, err := os.Stat(bin); err != nil || info.IsDir() {
		return "", fmt.Errorf("webserver: PHP CLI not found for version %q", cur)
	}
	return bin, nil
}

// ExtList lists loaded PHP extensions of the current version (php -m).
func (m *Manager) ExtList() ([]string, error) {
	bin, err := m.phpBin()
	if err != nil {
		return nil, err
	}
	stdout, stderr, err := m.Run(bin, []string{"-m"}, "")
	if err != nil {
		return nil, fmt.Errorf("webserver: php -m failed: %s", stderr)
	}
	var exts []string
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.Contains(line, "[") {
			exts = append(exts, line)
		}
	}
	return exts, nil
}

// ExtInstall installs a PHP extension package via the local package manager
// (name sanitized; dpkg/rpm backend probed like the apps module).
func (m *Manager) ExtInstall(name string) error {
	if name == "" || strings.ContainsAny(name, " \t;&|") {
		return fmt.Errorf("webserver: invalid extension name")
	}
	if _, _, err := m.Run("dpkg", []string{"--version"}, ""); err == nil {
		if _, stderr, err := m.Run("dpkg", []string{"--install", name}, ""); err != nil {
			return fmt.Errorf("webserver: ext install failed: %s", stderr)
		}
		return nil
	}
	if _, _, err := m.Run("rpm", []string{"--version"}, ""); err == nil {
		if _, stderr, err := m.Run("rpm", []string{"-ivh", name}, ""); err != nil {
			return fmt.Errorf("webserver: ext install failed: %s", stderr)
		}
		return nil
	}
	return fmt.Errorf("webserver: no supported package manager (dpkg/rpm) found")
}

const (
	blockBegin = "# TaoOps-managed begin"
	blockEnd   = "# TaoOps-managed end"
)

// ConfigGet returns the managed block content (empty when absent).
func (m *Manager) ConfigGet() (string, error) {
	data, err := os.ReadFile(m.ConfPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return extractBlock(string(data)), nil
}

func extractBlock(content string) string {
	start := strings.Index(content, blockBegin)
	if start < 0 {
		return ""
	}
	start += len(blockBegin)
	end := strings.Index(content[start:], blockEnd)
	if end < 0 {
		return ""
	}
	return strings.Trim(strings.TrimSpace(content[start:start+end]), "\n")
}

// ConfigSet replaces the managed block: backup current file first, validate
// candidate, then write; on validation failure the original file is restored
// (rollback chain). Returns the backup path (empty when no prior file).
func (m *Manager) ConfigSet(content string) (string, error) {
	var prior []byte
	hadPrior := false
	if data, err := os.ReadFile(m.ConfPath); err == nil {
		prior = data
		hadPrior = true
	} else if !os.IsNotExist(err) {
		return "", err
	}

	backupPath := ""
	if hadPrior {
		if err := os.MkdirAll(m.BackupDir, 0o755); err != nil {
			return "", err
		}
		stamp := m.Now().Format("20060102-150405")
		backupPath = filepath.Join(m.BackupDir, fmt.Sprintf("webserver.%s.conf", stamp))
		// 同秒多次变更时时间戳相同，直接写会覆盖上一份备份（WP13 实弹同款问题）：
		// 追加 -2/-3 序号保证每份变更前配置都留痕。
		for i := 2; ; i++ {
			if _, err := os.Stat(backupPath); err == nil {
				backupPath = filepath.Join(m.BackupDir, fmt.Sprintf("webserver.%s-%d.conf", stamp, i))
				continue
			}
			break
		}
		if err := os.WriteFile(backupPath, prior, 0o644); err != nil {
			return "", err
		}
	}

	candidate := replaceBlock(string(prior), content)
	validate := m.Validate
	if validate == nil {
		validate = m.defaultValidate
	}
	if err := validate(candidate); err != nil {
		// 回滚链：校验失败恢复原文件（无原文件则清理半成品）。
		if hadPrior {
			_ = os.WriteFile(m.ConfPath, prior, 0o644)
		} else {
			_ = os.Remove(m.ConfPath)
		}
		return backupPath, fmt.Errorf("webserver: config validation failed: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(m.ConfPath), 0o755); err != nil {
		return backupPath, err
	}
	if err := os.WriteFile(m.ConfPath, []byte(candidate), 0o644); err != nil {
		return backupPath, err
	}
	return backupPath, nil
}

// defaultValidate prefers nginx -t when the binary is available; otherwise
// falls back to structural checks (balanced braces, no stray markers).
// 校验候选配置写到同目录临时文件（nginx -t 需要文件真实存在；候选尚未落盘，
// 直接 -c 指向目标路径会报 No such file or directory——云真机实弹抓出）。
func (m *Manager) defaultValidate(content string) error {
	if stdout, _, err := m.Run("which", []string{"nginx"}, ""); err == nil && strings.TrimSpace(stdout) != "" {
		if err := os.MkdirAll(filepath.Dir(m.ConfPath), 0o755); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(m.ConfPath), "webserver-validate-*.conf")
		if err != nil {
			return err
		}
		tmpPath := tmp.Name()
		defer os.Remove(tmpPath)
		if _, err := tmp.WriteString("events {}\n" + content); err != nil {
			tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		// 非 root 环境（云真机 runner）下 nginx -t 会尝试打开默认 pid/error_log
		// 路径报 Permission denied：用 -g 覆盖到临时目录，只保留语法校验语义。
		if _, stderr, err := m.Run("nginx", []string{"-t", "-c", tmpPath, "-g", "pid /tmp/taoops-nginx-test.pid; error_log /tmp/taoops-nginx-test-error.log;"}, ""); err != nil {
			return fmt.Errorf("%s", stderr)
		}
		return nil
	}
	depth := 0
	for _, r := range content {
		switch r {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				return fmt.Errorf("unbalanced braces")
			}
		}
	}
	if depth != 0 {
		return fmt.Errorf("unbalanced braces")
	}
	return nil
}

func replaceBlock(original, block string) string {
	var b strings.Builder
	rest := original
	replaced := false
	for {
		start := strings.Index(rest, blockBegin)
		if start < 0 {
			break
		}
		end := strings.Index(rest[start:], blockEnd)
		if end < 0 {
			break
		}
		// end 相对 rest[start:] 起算，块尾绝对下标 = start + end + len(blockEnd)。
		b.WriteString(rest[:start])
		b.WriteString(blockBegin)
		b.WriteString("\n")
		b.WriteString(strings.Trim(block, "\n"))
		b.WriteString("\n")
		b.WriteString(blockEnd)
		rest = rest[start+end+len(blockEnd):]
		replaced = true
		continue
	}
	b.WriteString(rest)
	if !replaced {
		// 无既有托管块：追加到文件末尾（空文件即全新写入）。
		s := b.String()
		if s != "" && !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		return s + blockBegin + "\n" + strings.Trim(block, "\n") + "\n" + blockEnd + "\n"
	}
	return b.String()
}

func sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return b.String()
}

// Handler returns the registry handler "webserver.manage".
func Handler(m *Manager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "detect":
			servers, err := m.Detect()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"servers": servers})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"servers": servers}}, nil
		case "service":
			action, _ := args["action"].(string)
			unit, _ := args["unit"].(string)
			if err := m.Service(action, unit); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("service %s %s ok", action, unit)}, nil
		case "php_versions":
			versions, err := m.PhpVersions()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"versions": versions})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"versions": versions}}, nil
		case "php_switch":
			version, _ := args["version"].(string)
			if err := m.PhpSwitch(version); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			current, _ := m.PhpCurrent()
			return registry.Result{ExitCode: 0, Output: "switched php -> " + current}, nil
		case "php_current":
			current, err := m.PhpCurrent()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"current": current})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"current": current}}, nil
		case "ext_list":
			exts, err := m.ExtList()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"extensions": exts})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"extensions": exts}}, nil
		case "ext_install":
			name, _ := args["name"].(string)
			if err := m.ExtInstall(name); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "installed " + name}, nil
		case "config_get":
			block, err := m.ConfigGet()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: block, Data: map[string]any{"block": block}}, nil
		case "config_set":
			content, _ := args["content"].(string)
			backupPath, err := m.ConfigSet(content)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "config applied, backup: " + backupPath, Data: map[string]any{"backup": backupPath}}, nil
		}
		return registry.Result{ExitCode: 2}, fmt.Errorf("webserver: unknown op %q", op)
	}
}

// Register installs the webserver handler into r.
func Register(r *registry.Registry, m *Manager) error {
	return r.Register("webserver.manage", Handler(m))
}
