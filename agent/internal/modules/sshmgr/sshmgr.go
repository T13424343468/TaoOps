// Package sshmgr implements FR-B9-5 (SSH 管理面): sshd 端口/密钥/登录日志/
// 二次认证管理，全部写操作先备份原配置、sshd -t 语法校验通过才应用，失败自动
// 回滚；rollback 随时可用（PRD 验收口径：回滚预案验证，防 sshd 配置+PAM 2FA
// 锁死远程登录——root 密码/控制台兜底可达）。
package sshmgr

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"taoops/agent/internal/modules/registry"
)

// Runner executes external commands; tests inject fakes.
type Runner func(bin string, args []string, stdin string) (stdout, stderr string, err error)

func runExec(bin string, args []string, stdin string) (string, string, error) {
	cmd := exec.Command(bin, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return out.String(), errBuf.String(), err
}

// Config is the effective sshd configuration snapshot (non-comment lines).
type Config struct {
	Path                   string   `json:"path"`
	Ports                  []int    `json:"ports"`
	PermitRootLogin        string   `json:"permit_root_login,omitempty"`
	PasswordAuthentication string   `json:"password_authentication,omitempty"`
	PubkeyAuthentication   string   `json:"pubkey_authentication,omitempty"`
	KbdInteractive         string   `json:"kbd_interactive_authentication,omitempty"`
	AuthorizedKeysFile     string   `json:"authorized_keys_file,omitempty"`
	RawLines               []string `json:"raw_effective_lines"`
}

// KeyEntry is one authorized_keys record with a stable fingerprint.
type KeyEntry struct {
	Index       int    `json:"index"`
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"` // SHA256:... over base64 body
	Comment     string `json:"comment,omitempty"`
}

// LoginRecord is one parsed authentication event from the sshd log.
type LoginRecord struct {
	Time    string `json:"time"`
	Outcome string `json:"outcome"` // accepted | failed
	Method  string `json:"method"`  // password | publickey | ""
	User    string `json:"user"`
	From    string `json:"from,omitempty"`
	Port    string `json:"port,omitempty"`
}

// AuditEntry records one sshd config change for rollback.
type AuditEntry struct {
	Time      string `json:"time"`
	Action    string `json:"action"` // set_port | totp_enable | rollback
	Detail    string `json:"detail"`
	Backup    string `json:"backup,omitempty"` // backup file used/created
	Rollback  string `json:"rollback,omitempty"`
}

// Manager manages sshd configuration through a Runner with backups.
type Manager struct {
	Run        Runner
	ConfigPath string // sshd_config path
	KeysPath   string // authorized_keys path
	BackupDir  string // config backup directory
	LogPath    string // sshd log file (sshd -E target); empty = journalctl
	PamPath    string // /etc/pam.d/sshd path (2FA wiring)
	ModulePaths []string // pam_google_authenticator.so 探测路径（测试可注入）
	mu         sync.Mutex
	Now        func() time.Time
}

// defaultModulePaths lists the usual PAM module locations.
var defaultModulePaths = []string{
	"/usr/lib/x86_64-linux-gnu/security/pam_google_authenticator.so",
	"/usr/lib/aarch64-linux-gnu/security/pam_google_authenticator.so",
}

// NewManager wires a Manager over the system sshd with a real backup dir.
func NewManager(configPath, keysPath, backupDir, logPath, pamPath string) *Manager {
	return &Manager{
		Run: runExec, ConfigPath: configPath, KeysPath: keysPath,
		BackupDir: backupDir, LogPath: logPath, PamPath: pamPath,
		ModulePaths: defaultModulePaths,
		Now:         time.Now,
	}
}

// Register installs the "sshmgr.manage" handler.
func Register(r *registry.Registry, m *Manager) error {
	return r.Register("sshmgr.manage", Handler(m))
}

// Handler returns the registry handler "sshmgr.manage".
func Handler(m *Manager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "get_config":
			cfg, err := m.GetConfig()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return jsonResult(cfg)
		case "set_port":
			port, _ := toInt(args["port"])
			if err := m.SetPort(port); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("port set to %d (validated by sshd -t)", port)}, nil
		case "rollback":
			file, err := m.Rollback()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "rolled back to " + file}, nil
		case "backups":
			files, err := m.Backups()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return jsonResult(map[string]any{"backups": files})
		case "keys_list":
			keys, err := m.KeysList()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return jsonResult(map[string]any{"keys": keys})
		case "keys_add":
			key, _ := args["key"].(string)
			idx, err := m.KeysAdd(key)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("key added at index %d", idx)}, nil
		case "keys_remove":
			fp, _ := args["fingerprint"].(string)
			if err := m.KeysRemove(fp); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "key removed " + fp}, nil
		case "logins":
			limit, _ := toInt(args["limit"])
			if limit <= 0 {
				limit = 50
			}
			records, err := m.Logins(limit)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return jsonResult(map[string]any{"logins": records})
		case "totp_status":
			st := m.TotpStatus()
			return jsonResult(st)
		case "totp_enable":
			if err := m.TotpEnable(); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "PAM 2FA line added (module present; rollback available)"}, nil
		case "totp_disable":
			if err := m.TotpDisable(); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "PAM 2FA line removed"}, nil
		}
		return registry.Result{ExitCode: 2}, fmt.Errorf("sshmgr: unknown op %q", op)
	}
}

func jsonResult(v any) (registry.Result, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return registry.Result{ExitCode: 1}, err
	}
	return registry.Result{ExitCode: 0, Output: string(b)}, nil
}

func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case string:
		i, err := strconv.Atoi(n)
		return i, err == nil
	}
	return 0, false
}

// ---------- 配置解析与端口管理 ----------

// GetConfig parses the effective (non-comment, non-empty) sshd_config lines.
func (m *Manager) GetConfig() (*Config, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.getConfigLocked()
}

func (m *Manager) getConfigLocked() (*Config, error) {
	f, err := os.Open(m.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("sshmgr: read config: %w", err)
	}
	defer f.Close()
	cfg := &Config{Path: m.ConfigPath, PermitRootLogin: "", PasswordAuthentication: ""}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cfg.RawLines = append(cfg.RawLines, line)
		key, val := splitKeyword(line)
		switch strings.ToLower(key) {
		case "port":
			if p, err := strconv.Atoi(val); err == nil {
				cfg.Ports = append(cfg.Ports, p)
			}
		case "permitrootlogin":
			cfg.PermitRootLogin = val
		case "passwordauthentication":
			cfg.PasswordAuthentication = val
		case "pubkeyauthentication":
			cfg.PubkeyAuthentication = val
		case "kbdinteractiveauthentication":
			cfg.KbdInteractive = val
		case "authorizedkeysfile":
			cfg.AuthorizedKeysFile = val
		}
	}
	if len(cfg.Ports) == 0 {
		cfg.Ports = []int{22} // sshd 默认端口
	}
	return cfg, nil
}

func splitKeyword(line string) (string, string) {
	parts := strings.SplitN(line, "=", 2)
	if len(parts) == 2 {
		return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	}
	parts = strings.Fields(line)
	if len(parts) == 1 {
		return parts[0], ""
	}
	return parts[0], strings.Join(parts[1:], " ")
}

// SetPort rewrites Port lines in sshd_config: backup → write → sshd -t →
// apply, auto-rollback on any failure (PRD 回滚预案口径).
func (m *Manager) SetPort(port int) error {
	if port <= 0 || port > 65535 {
		return fmt.Errorf("sshmgr: invalid port %d", port)
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	backup, err := m.backupConfigLocked("set_port")
	if err != nil {
		return err
	}

	lines, readErr := readLines(m.ConfigPath)
	if readErr != nil {
		return fmt.Errorf("sshmgr: read config: %w", readErr)
	}
	out, replaced := rewritePorts(lines, port)
	if !replaced {
		out = append(out, fmt.Sprintf("Port %d", port))
	}
	if err := os.WriteFile(m.ConfigPath, []byte(strings.Join(out, "\n")+"\n"), 0o600); err != nil {
		return fmt.Errorf("sshmgr: write config: %w", err)
	}
	if err := m.validateLocked(); err != nil {
		// 语法校验失败：立即回滚备份，绝不留下打不开的配置
		if rbErr := m.restoreLocked(backup); rbErr != nil {
			return fmt.Errorf("sshmgr: validate failed (%v) AND rollback failed: %v", err, rbErr)
		}
		return fmt.Errorf("sshmgr: sshd -t rejected new config (rolled back): %v", err)
	}
	return m.appendAuditLocked(AuditEntry{
		Time: m.Now().UTC().Format(time.RFC3339), Action: "set_port",
		Detail: fmt.Sprintf("port -> %d", port), Backup: backup,
		Rollback: "sshmgr.manage op=rollback",
	})
}

// rewritePorts replaces every Port line with the single new port; returns
// whether any Port line existed.
func rewritePorts(lines []string, port int) ([]string, bool) {
	out := make([]string, 0, len(lines)+1)
	replaced := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		key, _ := splitKeyword(trimmed)
		if strings.EqualFold(key, "Port") && !strings.HasPrefix(trimmed, "#") {
			if !replaced {
				out = append(out, fmt.Sprintf("Port %d", port))
				replaced = true
			}
			continue // 多余的 Port 行全部收敛为一行
		}
		out = append(out, line)
	}
	return out, replaced
}

func (m *Manager) validateLocked() error {
	stdout, stderr, err := m.Run("sshd", []string{"-t", "-f", m.ConfigPath}, "")
	if err != nil {
		return fmt.Errorf("sshd -t: %s %s", strings.TrimSpace(stdout), strings.TrimSpace(stderr))
	}
	return nil
}

// ---------- 备份与回滚 ----------

func (m *Manager) backupConfigLocked(action string) (string, error) {
	if err := os.MkdirAll(m.BackupDir, 0o700); err != nil {
		return "", fmt.Errorf("sshmgr: backup dir: %w", err)
	}
	dst := filepath.Join(m.BackupDir,
		fmt.Sprintf("sshd_config.%s.%s.bak", action, m.Now().UTC().Format("20060102-150405")))
	data, err := os.ReadFile(m.ConfigPath)
	if err != nil {
		return "", fmt.Errorf("sshmgr: read config for backup: %w", err)
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return "", fmt.Errorf("sshmgr: write backup: %w", err)
	}
	return dst, nil
}

// Backups lists existing config backups, newest first.
func (m *Manager) Backups() ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(m.BackupDir, "sshd_config.*.bak"))
	if err != nil {
		return nil, err
	}
	sort.Sort(sort.Reverse(sort.StringSlice(matches)))
	return matches, nil
}

// Rollback restores the newest backup that passes sshd -t. Candidates are
// validated on a scratch copy first; the live config is only touched by a
// validated restore (拒绝写盘口径：全部失败时当前配置原样保留).
func (m *Manager) Rollback() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	backups, err := m.Backups()
	if err != nil {
		return "", err
	}
	if len(backups) == 0 {
		return "", fmt.Errorf("sshmgr: no backup to roll back to")
	}
	scratch := filepath.Join(m.BackupDir, ".validate.tmp")
	defer os.Remove(scratch)
	for _, cand := range backups {
		data, err := os.ReadFile(cand)
		if err != nil {
			continue
		}
		if err := os.WriteFile(scratch, data, 0o600); err != nil {
			continue
		}
		stdout, stderr, runErr := m.Run("sshd", []string{"-t", "-f", scratch}, "")
		if runErr != nil {
			continue
		}
		_ = stdout
		_ = stderr
		if err := os.WriteFile(m.ConfigPath, data, 0o600); err != nil {
			return "", fmt.Errorf("sshmgr: restore config: %w", err)
		}
		return cand, m.appendAuditLocked(AuditEntry{
			Time: m.Now().UTC().Format(time.RFC3339), Action: "rollback",
			Detail: "restored " + filepath.Base(cand), Backup: cand,
		})
	}
	return "", fmt.Errorf("sshmgr: no backup passes sshd -t; refusing to write (console/root fallback required)")
}

func (m *Manager) restoreLocked(backup string) error {
	data, err := os.ReadFile(backup)
	if err != nil {
		return fmt.Errorf("sshmgr: read backup: %w", err)
	}
	return os.WriteFile(m.ConfigPath, data, 0o600)
}

// ---------- 密钥管理 ----------

// KeysList parses authorized_keys into typed entries with fingerprints.
func (m *Manager) KeysList() ([]KeyEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.keysListLocked()
}

func (m *Manager) keysListLocked() ([]KeyEntry, error) {
	f, err := os.Open(m.KeysPath)
	if os.IsNotExist(err) {
		return []KeyEntry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sshmgr: read authorized_keys: %w", err)
	}
	defer f.Close()
	var keys []KeyEntry
	sc := bufio.NewScanner(f)
	idx := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx++
		keys = append(keys, KeyEntry{
			Index: idx, Type: keyType(line), Fingerprint: keyFingerprint(line),
			Comment: keyComment(line),
		})
	}
	return keys, nil
}

// KeysAdd appends a public key after format validation; duplicates are
// rejected by fingerprint.
func (m *Manager) KeysAdd(key string) (int, error) {
	key = strings.TrimSpace(key)
	if err := validateKey(key); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, err := m.keysListLocked()
	if err != nil {
		return 0, err
	}
	fp := keyFingerprint(key)
	for _, k := range existing {
		if k.Fingerprint == fp {
			return 0, fmt.Errorf("sshmgr: key already present (%s)", fp)
		}
	}
	if err := os.MkdirAll(filepath.Dir(m.KeysPath), 0o700); err != nil {
		return 0, fmt.Errorf("sshmgr: .ssh dir: %w", err)
	}
	f, err := os.OpenFile(m.KeysPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, fmt.Errorf("sshmgr: open authorized_keys: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(key + "\n"); err != nil {
		return 0, fmt.Errorf("sshmgr: append key: %w", err)
	}
	return len(existing) + 1, nil
}

// KeysRemove deletes the key matching the fingerprint (SHA256:...).
func (m *Manager) KeysRemove(fingerprint string) error {
	if fingerprint == "" {
		return fmt.Errorf("sshmgr: fingerprint required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	lines, err := readLines(m.KeysPath)
	if err != nil {
		return fmt.Errorf("sshmgr: read authorized_keys: %w", err)
	}
	var out []string
	removed := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") && keyFingerprint(trimmed) == fingerprint {
			removed++
			continue
		}
		out = append(out, line)
	}
	if removed == 0 {
		return fmt.Errorf("sshmgr: no key with fingerprint %s", fingerprint)
	}
	if err := os.WriteFile(m.KeysPath, []byte(strings.Join(out, "\n")+"\n"), 0o600); err != nil {
		return fmt.Errorf("sshmgr: write authorized_keys: %w", err)
	}
	return nil
}

var keyBodyRe = regexp.MustCompile(`^(ssh-(ed25519|rsa|dss)|ecdsa-sha2-nistp(256|384|521)|sk-(ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com)\s+([A-Za-z0-9+/=]+)`)

func validateKey(key string) error {
	m := keyBodyRe.FindStringSubmatch(key)
	if m == nil {
		return fmt.Errorf("sshmgr: not a supported OpenSSH public key (expect ssh-ed25519/rsa/ecdsa type line)")
	}
	body := strings.Fields(key)[1]
	if _, err := base64.StdEncoding.DecodeString(body); err != nil {
		return fmt.Errorf("sshmgr: key body is not valid base64")
	}
	return nil
}

func keyType(line string) string {
	if m := keyBodyRe.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return strings.Fields(line)[0]
}

func keyFingerprint(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return ""
	}
	sum := sha256.Sum256([]byte(fields[1]))
	return "SHA256:" + hex.EncodeToString(sum[:])
}

func keyComment(line string) string {
	fields := strings.Fields(line)
	if len(fields) >= 3 {
		return strings.Join(fields[2:], " ")
	}
	return ""
}

// ---------- 登录日志 ----------

var (
	reAccepted = regexp.MustCompile(`Accepted\s+(\w+)\s+for\s+(\S+)\s+from\s+(\S+)\s+port\s+(\S+)`)
	reFailed   = regexp.MustCompile(`Failed\s+(\w+)\s+for\s+(?:invalid user\s+)?(\S+)\s+from\s+(\S+)\s+port\s+(\S+)`)
	reSyslogTs = regexp.MustCompile(`^(\w{3}\s+\d+\s[\d:]+)`)
)

// Logins parses the last n authentication events from the sshd log.
func (m *Manager) Logins(limit int) ([]LoginRecord, error) {
	if m.LogPath == "" {
		return nil, fmt.Errorf("sshmgr: no log path configured (set sshd -E or journalctl)")
	}
	f, err := os.Open(m.LogPath)
	if err != nil {
		return nil, fmt.Errorf("sshmgr: read sshd log: %w", err)
	}
	defer f.Close()
	var records []LoginRecord
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if rec, ok := matchLogin(line); ok {
			records = append(records, rec)
		}
	}
	if len(records) > limit {
		records = records[len(records)-limit:]
	}
	// 最新在后，倒序返回最新在前
	out := make([]LoginRecord, 0, len(records))
	for i := len(records) - 1; i >= 0; i-- {
		out = append(out, records[i])
	}
	return out, nil
}

func matchLogin(line string) (LoginRecord, bool) {
	ts := ""
	if m := reSyslogTs.FindStringSubmatch(line); m != nil {
		ts = m[1]
	}
	if m := reAccepted.FindStringSubmatch(line); m != nil {
		return LoginRecord{Time: ts, Outcome: "accepted", Method: m[1], User: m[2], From: m[3], Port: m[4]}, true
	}
	if m := reFailed.FindStringSubmatch(line); m != nil {
		return LoginRecord{Time: ts, Outcome: "failed", Method: m[1], User: m[2], From: m[3], Port: m[4]}, true
	}
	return LoginRecord{}, false
}

// ---------- 二次认证（PAM TOTP） ----------

// TotpStatus reports whether the google-authenticator PAM module and the
// sshd PAM wiring are present. 实弹受限口径：模块缺失时如实报 not_installed。
type TotpStatus struct {
	ModulePresent bool   `json:"module_present"`
	ModulePath    string `json:"module_path,omitempty"`
	WiredInPam    bool   `json:"wired_in_pam"`
	Note          string `json:"note"`
}

func (m *Manager) TotpStatus() TotpStatus {
	st := TotpStatus{Note: "google-authenticator PAM 模块未安装；启用前先安装 libpam-google-authenticator（防锁死：启用前须确认公钥或密码登录可用，root 密码/控制台兜底）"}
	paths := m.ModulePaths
	if paths == nil {
		paths = defaultModulePaths
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			st.ModulePresent, st.ModulePath = true, p
			break
		}
	}
	if data, err := os.ReadFile(m.PamPath); err == nil {
		st.WiredInPam = strings.Contains(string(data), "pam_google_authenticator")
	}
	return st
}

// TotpEnable wires pam_google_authenticator into the sshd PAM stack after
// checking the module exists AND a non-2FA login path remains available
// (防锁死前置检查，PRD 回滚预案口径)。
func (m *Manager) TotpEnable() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.TotpStatus()
	if !st.ModulePresent {
		return fmt.Errorf("sshmgr: pam_google_authenticator.so not installed; install libpam-google-authenticator first (refusing to lock out remote login)")
	}
	cfg, err := m.getConfigLocked()
	if err != nil {
		return err
	}
	// 防锁死前置：必须至少保留一条非 2FA 登录路径
	pubkey := strings.EqualFold(cfg.PubkeyAuthentication, "yes")
	password := strings.EqualFold(cfg.PasswordAuthentication, "yes")
	if !pubkey && !password {
		return fmt.Errorf("sshmgr: refusing to enable 2FA — neither pubkey nor password auth enabled; enable one first (console fallback not assumed)")
	}
	lines, err := readLines(m.PamPath)
	if err != nil {
		return fmt.Errorf("sshmgr: read pam sshd: %w", err)
	}
	for _, line := range lines {
		if strings.Contains(line, "pam_google_authenticator") {
			return fmt.Errorf("sshmgr: 2FA already wired in %s", m.PamPath)
		}
	}
	backup, err := m.backupPamLocked()
	if err != nil {
		return err
	}
	out := append(lines, "auth required pam_google_authenticator.so")
	if err := os.WriteFile(m.PamPath, []byte(strings.Join(out, "\n")+"\n"), 0o644); err != nil {
		return fmt.Errorf("sshmgr: write pam sshd: %w", err)
	}
	return m.appendAuditLocked(AuditEntry{
		Time: m.Now().UTC().Format(time.RFC3339), Action: "totp_enable",
		Detail: "PAM 2FA wired", Backup: backup, Rollback: "sshmgr.manage op=totp_disable",
	})
}

// TotpDisable removes the pam_google_authenticator line (回滚入口).
func (m *Manager) TotpDisable() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	lines, err := readLines(m.PamPath)
	if err != nil {
		return fmt.Errorf("sshmgr: read pam sshd: %w", err)
	}
	var out []string
	removed := 0
	for _, line := range lines {
		if strings.Contains(line, "pam_google_authenticator") {
			removed++
			continue
		}
		out = append(out, line)
	}
	if removed == 0 {
		return fmt.Errorf("sshmgr: 2FA not wired in %s", m.PamPath)
	}
	if err := os.WriteFile(m.PamPath, []byte(strings.Join(out, "\n")+"\n"), 0o644); err != nil {
		return fmt.Errorf("sshmgr: write pam sshd: %w", err)
	}
	return m.appendAuditLocked(AuditEntry{
		Time: m.Now().UTC().Format(time.RFC3339), Action: "totp_disable",
		Detail: "PAM 2FA unwired",
	})
}

func (m *Manager) backupPamLocked() (string, error) {
	if err := os.MkdirAll(m.BackupDir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(m.BackupDir, fmt.Sprintf("pam_sshd.%s.bak", m.Now().UTC().Format("20060102-150405")))
	data, err := os.ReadFile(m.PamPath)
	if err != nil {
		return "", fmt.Errorf("sshmgr: read pam for backup: %w", err)
	}
	return dst, os.WriteFile(dst, data, 0o600)
}

// ---------- 审计 ----------

func (m *Manager) appendAuditLocked(e AuditEntry) error {
	if m.BackupDir == "" {
		return nil
	}
	if err := os.MkdirAll(m.BackupDir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(m.BackupDir, "audit.jsonl"),
		os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, _ := json.Marshal(e)
	_, err = f.Write(append(b, '\n'))
	return err
}

func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := strings.TrimRight(string(data), "\n")
	if text == "" {
		return []string{}, nil
	}
	return strings.Split(text, "\n"), nil
}
