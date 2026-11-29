// Package runtime implements FR-B1-7/B9-3 (process guard): supervisor-style
// process supervision with crash restart. Rules persist as JSON, every
// mutation backs up first, and restart actions run as argv (no shell) with a
// binary denylist + metacharacter check to prevent command injection.
// Sandbox note: systemd unit management is unavailable; supervision is
// process-level (/proc probing + controlled spawn), honestly labelled.
package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"taoops/agent/internal/modules/registry"
)

// Spawner starts a guarded process detached (no wait): a supervisor must not
// block on the process it guards (live-fire caught the blocking variant
// hanging the whole agent on `sleep 300`). Injectable for tests.
type Spawner func(argv []string) error

// spawnProcess starts argv[0] with argv[1:] detached, redirecting output to
// the rule's log file (FR-B1-7 崩溃拉起、日志).
func spawnProcess(logDir string) Spawner {
	return func(argv []string) error {
		return spawnProcessDir(logDir)(argv, "")
	}
}

// spawnProcessDir is spawnProcess with an optional working directory
// (FR-B1-4 projects run in their WorkDir so /proc cwd probing matches).
func spawnProcessDir(logDir string) func(argv []string, dir string) error {
	return func(argv []string, dir string) error {
		if err := os.MkdirAll(logDir, 0o755); err != nil {
			return err
		}
		logPath := filepath.Join(logDir, sanitizeID(argv[0])+".log")
		lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		defer lf.Close()
		cmd := exec.Command(argv[0], argv[1:]...)
		if dir != "" {
			cmd.Dir = dir
		}
		cmd.Stdout = lf
		cmd.Stderr = lf
		// 脱离父进程：新会话，守护器退出不影响被守护进程
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return cmd.Start()
	}
}

func sanitizeID(s string) string {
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

// GuardRule is one supervision rule: which process to watch and how to
// bring it back. RestartCmd is argv (no shell): element 0 is the binary.
type GuardRule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Match       string `json:"match"`       // process name (comm) or cmdline substring
	MatchMode   string `json:"match_mode"`  // "name" | "cmdline"
	RestartCmd  string `json:"restart_cmd"` // comma-separated argv, e.g. "/usr/bin/sleep,300"
	CooldownSec int    `json:"cooldown_sec"`
	Enabled     bool   `json:"enabled"`
	// WorkDir optionally runs the restarted process in a directory
	// (FR-B1-4 project rules); empty keeps the agent's cwd.
	WorkDir string `json:"work_dir,omitempty"`
}

// guardState persists per-rule supervision bookkeeping across agent restarts.
type guardState struct {
	LastRestartMs map[string]int64  `json:"last_restart_ms"`
	LastError     map[string]string `json:"last_error"`
}

// GuardStore manages guard rules with backup → save → validate → rollback.
type GuardStore struct {
	DataDir   string
	BackupDir string
	Now       func() time.Time
	ProcDir   string // defaults to /proc; injectable for tests
	Spawn     Spawner
	// SpawnDir is Spawn with a working directory (FR-B1-4 projects); nil
	// falls back to Spawn without dir (unit-test stores).
	SpawnDir func(argv []string, dir string) error
}

// NewGuardStore wires a GuardStore over real directories.
func NewGuardStore(dataDir, backupDir string) *GuardStore {
	return &GuardStore{
		DataDir: dataDir, BackupDir: backupDir, Now: time.Now, ProcDir: "/proc",
		Spawn:    spawnProcess(filepath.Join(dataDir, "runtime", "logs")),
		SpawnDir: spawnProcessDir(filepath.Join(dataDir, "runtime", "logs")),
	}
}

func (s *GuardStore) rulesPath() string { return filepath.Join(s.DataDir, "runtime", "guards.json") }
func (s *GuardStore) statePath() string {
	return filepath.Join(s.DataDir, "runtime", "guard-state.json")
}
func (s *GuardStore) backupDir() string { return filepath.Join(s.BackupDir, "runtime") }

// shellBinaries must never appear as the restart binary: they would turn the
// argv contract back into shell injection.
var shellBinaries = map[string]bool{"sh": true, "bash": true, "dash": true, "zsh": true, "ash": true}

// metachars rejected in any restart_cmd element: they have no meaning in argv
// and only appear when someone tries to smuggle shell syntax.
const metachars = ";|&$`><\n\r"

// validateRule enforces the FR-B1-7 value ranges and injection guards.
func validateRule(r *GuardRule) error {
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("runtime: rule name is required")
	}
	if strings.TrimSpace(r.Match) == "" {
		return fmt.Errorf("runtime: match is required")
	}
	if r.MatchMode != "name" && r.MatchMode != "cmdline" {
		return fmt.Errorf("runtime: match_mode must be name or cmdline")
	}
	argv := splitArgv(r.RestartCmd)
	if len(argv) == 0 {
		return fmt.Errorf("runtime: restart_cmd is required")
	}
	bin := argv[0]
	base := filepath.Base(bin)
	if shellBinaries[base] {
		return fmt.Errorf("runtime: restart binary %q is a shell (injection guard)", base)
	}
	for i, a := range argv {
		if strings.ContainsAny(a, metachars) {
			return fmt.Errorf("runtime: restart_cmd element %d contains shell metacharacter (injection guard)", i)
		}
	}
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("runtime: restart binary %q not found in PATH", bin)
	}
	if r.CooldownSec < 0 {
		return fmt.Errorf("runtime: cooldown must be >= 0")
	}
	return nil
}

func splitArgv(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// LoadRules reads the guard rule set (empty list if none).
func (s *GuardStore) LoadRules() ([]GuardRule, error) {
	data, err := os.ReadFile(s.rulesPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var rules []GuardRule
	if err := json.Unmarshal(data, &rules); err != nil {
		return nil, fmt.Errorf("runtime: guard rules corrupt: %w", err)
	}
	return rules, nil
}

func (s *GuardStore) saveRules(rules []GuardRule) error {
	if err := os.MkdirAll(filepath.Join(s.DataDir, "runtime"), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.rulesPath(), raw, 0o644)
}

// backupRules copies the current rules file (if any) before a change.
// Same-second changes append -2/-3 sequence numbers so no backup is clobbered
// (defect caught by WP13 live-fire; applied here from the start).
func (s *GuardStore) backupRules() (string, error) {
	src := s.rulesPath()
	if _, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	if err := os.MkdirAll(s.backupDir(), 0o755); err != nil {
		return "", err
	}
	stamp := s.Now().Format("20060102-150405")
	dst := filepath.Join(s.backupDir(), fmt.Sprintf("guards.%s.json", stamp))
	for i := 2; ; i++ {
		if _, err := os.Stat(dst); err == nil {
			dst = filepath.Join(s.backupDir(), fmt.Sprintf("guards.%s-%d.json", stamp, i))
			continue
		}
		break
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return "", err
	}
	return dst, nil
}

func (s *GuardStore) restoreRules(backupPath string) error {
	data, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}
	return os.WriteFile(s.rulesPath(), data, 0o644)
}

// SetRule adds or updates a rule (backup → save → validate → rollback on
// failure). An empty ID means create.
func (s *GuardStore) SetRule(rule GuardRule) error {
	if rule.ID == "" {
		rule.ID = fmt.Sprintf("g-%d", s.Now().UnixNano())
	} else {
		rules, err := s.LoadRules()
		if err != nil {
			return err
		}
		found := false
		for i := range rules {
			if rules[i].ID == rule.ID {
				rules[i] = rule
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("runtime: rule %q does not exist", rule.ID)
		}
		return s.commit(rules)
	}
	rules, err := s.LoadRules()
	if err != nil {
		return err
	}
	for _, r := range rules {
		if r.Name == rule.Name {
			return fmt.Errorf("runtime: rule name %q already exists", rule.Name)
		}
	}
	rules = append(rules, rule)
	return s.commit(rules)
}

// commit runs the shared backup → save → validate → rollback chain.
func (s *GuardStore) commit(rules []GuardRule) error {
	backup, err := s.backupRules()
	if err != nil {
		return err
	}
	if err := s.saveRules(rules); err != nil {
		return err
	}
	for _, r := range rules {
		if verr := validateRule(&r); verr != nil {
			if backup != "" {
				if rbErr := s.restoreRules(backup); rbErr != nil {
					return fmt.Errorf("runtime: validate failed (%v) AND rollback failed: %v", verr, rbErr)
				}
			} else if rmErr := os.Remove(s.rulesPath()); rmErr != nil && !os.IsNotExist(rmErr) {
				return fmt.Errorf("runtime: validate failed (%v) AND cleanup failed: %v", verr, rmErr)
			}
			return fmt.Errorf("runtime: validation rejected rules (rolled back): %v", verr)
		}
	}
	return nil
}

// DeleteRule removes the rule with the given ID.
func (s *GuardStore) DeleteRule(id string) error {
	rules, err := s.LoadRules()
	if err != nil {
		return err
	}
	var kept []GuardRule
	found := false
	for _, r := range rules {
		if r.ID == id {
			found = true
			continue
		}
		kept = append(kept, r)
	}
	if !found {
		return fmt.Errorf("runtime: rule %q does not exist", id)
	}
	backup, err := s.backupRules()
	if err != nil {
		return err
	}
	if err := s.saveRules(kept); err != nil {
		return err
	}
	for _, r := range kept {
		if verr := validateRule(&r); verr != nil {
			if rbErr := s.restoreRules(backup); rbErr != nil {
				return fmt.Errorf("runtime: validate failed (%v) AND rollback failed: %v", verr, rbErr)
			}
			return fmt.Errorf("runtime: validation rejected rules (rolled back): %v", verr)
		}
	}
	return nil
}

// loadState reads supervision bookkeeping (zero state if missing).
func (s *GuardStore) loadState() guardState {
	st := guardState{LastRestartMs: map[string]int64{}, LastError: map[string]string{}}
	data, err := os.ReadFile(s.statePath())
	if err != nil {
		return st
	}
	_ = json.Unmarshal(data, &st)
	if st.LastRestartMs == nil {
		st.LastRestartMs = map[string]int64{}
	}
	if st.LastError == nil {
		st.LastError = map[string]string{}
	}
	return st
}

func (s *GuardStore) saveState(st guardState) error {
	if err := os.MkdirAll(filepath.Dir(s.statePath()), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.statePath(), raw, 0o644)
}

// probe scans the proc directory for processes matching the rule.
// name mode matches /proc/<pid>/comm; cmdline mode matches the full
// /proc/<pid>/cmdline (NUL-separated args joined with spaces).
func (s *GuardStore) probe(rule *GuardRule) []int {
	entries, err := os.ReadDir(s.ProcDir)
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue // not a numeric proc dir
		}
		var content []byte
		if rule.MatchMode == "name" {
			content, err = os.ReadFile(filepath.Join(s.ProcDir, e.Name(), "comm"))
		} else {
			content, err = os.ReadFile(filepath.Join(s.ProcDir, e.Name(), "cmdline"))
		}
		if err != nil {
			continue // process vanished between readdir and read
		}
		text := string(content)
		if rule.MatchMode == "name" {
			text = strings.TrimSpace(text)
		} else {
			text = strings.ReplaceAll(text, "\x00", " ")
		}
		if strings.Contains(text, rule.Match) {
			pids = append(pids, pid)
		}
	}
	sort.Ints(pids)
	return pids
}

// GuardStatus is the supervision snapshot for one rule.
type GuardStatus struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Alive     bool   `json:"alive"`
	Pids      []int  `json:"pids"`
	Restarted bool   `json:"restarted"` // true when this check cycle restarted it
	Error     string `json:"error,omitempty"`
}

// Check runs one supervision cycle: probe every enabled rule, restart dead
// processes whose cooldown has elapsed. Returns status for all rules.
func (s *GuardStore) Check() ([]GuardStatus, error) {
	rules, err := s.LoadRules()
	if err != nil {
		return nil, err
	}
	st := s.loadState()
	nowMs := s.Now().UnixMilli()
	var out []GuardStatus
	for _, rule := range rules {
		gs := GuardStatus{ID: rule.ID, Name: rule.Name}
		pids := s.probe(&rule)
		gs.Pids = pids
		gs.Alive = len(pids) > 0
		if !rule.Enabled {
			gs.Restarted = false
			out = append(out, gs)
			continue
		}
		if !gs.Alive {
			last := st.LastRestartMs[rule.ID]
			if int64(rule.CooldownSec)*1000 <= nowMs-last {
				argv := splitArgv(rule.RestartCmd)
				// 异步拉起：守护器不等待被守护进程（同步等待会挂死守护器，实弹抓出）
				// 项目规则带 WorkDir：在项目目录内拉起，保证 /proc cwd 探测一致
				var rerr error
				if rule.WorkDir != "" && s.SpawnDir != nil {
					rerr = s.SpawnDir(argv, rule.WorkDir)
				} else {
					rerr = s.Spawn(argv)
				}
				st.LastRestartMs[rule.ID] = nowMs
				if rerr != nil {
					st.LastError[rule.ID] = rerr.Error()
					gs.Error = rerr.Error()
				} else {
					delete(st.LastError, rule.ID)
					gs.Restarted = true
				}
			}
		}
		out = append(out, gs)
	}
	if err := s.saveState(st); err != nil {
		return out, err
	}
	return out, nil
}

// RuntimeHandler returns the registry handler "runtime.guard".
// args: op = set|list|status|delete|check, plus rule fields.
func RuntimeHandler(s *GuardStore) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "set":
			rule := GuardRule{
				ID:          str(args["id"]),
				Name:        str(args["name"]),
				Match:       str(args["match"]),
				MatchMode:   str(args["match_mode"]),
				RestartCmd:  str(args["restart_cmd"]),
				CooldownSec: int(argInt(args["cooldown_sec"])),
				Enabled:     str(args["enabled"]) != "false",
			}
			if err := s.SetRule(rule); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "set ok"}, nil
		case "list":
			rules, err := s.LoadRules()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"rules": rules})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"rules": rules}}, nil
		case "status", "check":
			st, err := s.Check()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"status": st})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"status": st}}, nil
		case "delete":
			if err := s.DeleteRule(str(args["id"])); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "deleted " + str(args["id"])}, nil
		default:
			return registry.Result{ExitCode: 2}, fmt.Errorf("runtime: unknown op %q", op)
		}
	}
}

// Register installs the "runtime.guard" and "runtime.projects" handlers.
func Register(r *registry.Registry, s *GuardStore) error {
	if err := r.Register("runtime.guard", RuntimeHandler(s)); err != nil {
		return err
	}
	return r.Register("runtime.projects", ProjectHandler(s))
}

// ProjectHandler returns the registry handler "runtime.projects"
// (FR-B1-4): op = project_create|project_start|project_stop|project_status|
// project_enable|project_delete|project_list|project_autostart.
func ProjectHandler(s *GuardStore) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		id, _ := args["id"].(string)
		switch op {
		case "project_create":
			p := Project{
				ID:        id,
				Name:      str(args["name"]),
				Kind:      str(args["kind"]),
				StartCmd:  str(args["start_cmd"]),
				WorkDir:   str(args["work_dir"]),
				Port:      int(argInt(args["port"])),
				Autostart: str(args["autostart"]) == "true",
			}
			if err := s.SetProject(p); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "project_create ok"}, nil
		case "project_start":
			st, err := s.StartProject(id)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return marshalProjectStatus(st)
		case "project_stop":
			st, err := s.StopProject(id)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return marshalProjectStatus(st)
		case "project_status":
			st, err := s.StatusProject(id)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return marshalProjectStatus(st)
		case "project_enable":
			enable := str(args["enable"]) != "false"
			if err := s.EnableAutostart(id, enable); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "project_enable ok"}, nil
		case "project_delete":
			st, err := s.DeleteProject(id)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return marshalProjectStatus(st)
		case "project_list":
			projects, err := s.LoadProjects()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"projects": projects})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"projects": projects}}, nil
		case "project_autostart":
			projects, err := s.AutostartManifest()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"autostart": projects})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"autostart": projects}}, nil
		}
		return registry.Result{ExitCode: 2}, fmt.Errorf("runtime: unknown op %q", op)
	}
}

func marshalProjectStatus(st ProjectStatus) (registry.Result, error) {
	raw, _ := json.Marshal(st)
	return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"status": json.RawMessage(raw)}}, nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func argInt(v any) int64 {
	switch t := v.(type) {
	case int:
		return int64(t)
	case int64:
		return t
	case float64:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	}
	return 0
}
