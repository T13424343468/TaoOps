// projects.go implements FR-B1-4 (运行时项目管理): lifecycle for Java/Node/
// Go/Python/.NET projects — create/start/stop/enable(autostart)/delete.
// Guarding and respawn stay unified under FR-B1-7 (same guard engine, no
// second daemon); a project start optionally registers a guard rule.
package runtime

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Runtime kinds accepted for projects (PRD FR-B1-4).
var validKinds = map[string]bool{"node": true, "python": true, "go": true, "dotnet": true, "java": true}

// Project is one managed runtime project.
type Project struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"` // node|python|go|dotnet|java
	StartCmd  string `json:"start_cmd"`
	WorkDir   string `json:"work_dir"`
	Port      int    `json:"port"` // business port for status probe (0 = none)
	Autostart bool   `json:"autostart"`
	CreatedAt string `json:"created_at"`
}

// ProjectStatus is the op=project_status payload per project.
type ProjectStatus struct {
	ID       string `json:"id"`
	Running  bool   `json:"running"`
	Pids     []int  `json:"pids"`
	PortOpen bool   `json:"port_open,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// projectsPath returns the store file (contract: runtime/projects.json).
func (s *GuardStore) projectsPath() string {
	return filepath.Join(s.DataDir, "runtime", "projects.json")
}

// LoadProjects reads all projects.
func (s *GuardStore) LoadProjects() ([]Project, error) {
	data, err := os.ReadFile(s.projectsPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Project
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("runtime: projects.json 损坏: %w", err)
	}
	return out, nil
}

func (s *GuardStore) saveProjects(projects []Project) error {
	if err := os.MkdirAll(filepath.Dir(s.projectsPath()), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(projects, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.projectsPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.projectsPath())
}

// validateProject checks fields; start command is argv-split and guarded
// against shell injection at spawn time (same rules as GuardRule).
func validateProject(p *Project) error {
	if p.ID == "" {
		return fmt.Errorf("runtime: 项目 id 不能为空")
	}
	if sanitizeID(p.ID) != p.ID {
		return fmt.Errorf("runtime: 项目 id 含非法字符")
	}
	if !validKinds[p.Kind] {
		return fmt.Errorf("runtime: 未知运行时类型 %q", p.Kind)
	}
	if p.StartCmd == "" {
		return fmt.Errorf("runtime: 启动命令不能为空")
	}
	if len(splitArgv(p.StartCmd)) == 0 {
		return fmt.Errorf("runtime: 启动命令不能为空")
	}
	if p.WorkDir != "" {
		if fi, err := os.Stat(p.WorkDir); err != nil || !fi.IsDir() {
			return fmt.Errorf("runtime: 工作目录不存在: %s", p.WorkDir)
		}
	}
	if p.Port < 0 || p.Port > 65535 {
		return fmt.Errorf("runtime: 端口越界")
	}
	return nil
}

// SetProject creates or updates a project definition.
func (s *GuardStore) SetProject(p Project) error {
	if p.CreatedAt == "" {
		p.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := validateProject(&p); err != nil {
		return err
	}
	projects, err := s.LoadProjects()
	if err != nil {
		return err
	}
	replaced := false
	for i := range projects {
		if projects[i].ID == p.ID {
			p.CreatedAt = projects[i].CreatedAt // keep original creation time
			projects[i] = p
			replaced = true
			break
		}
	}
	if !replaced {
		projects = append(projects, p)
	}
	return s.saveProjects(projects)
}

// DeleteProject removes a project definition (running processes are stopped first).
func (s *GuardStore) DeleteProject(id string) (ProjectStatus, error) {
	projects, err := s.LoadProjects()
	if err != nil {
		return ProjectStatus{}, err
	}
	found := -1
	for i := range projects {
		if projects[i].ID == id {
			found = i
			break
		}
	}
	if found < 0 {
		return ProjectStatus{}, fmt.Errorf("runtime: 项目 %q 不存在", id)
	}
	st := s.stopProjectPids(&projects[found])
	projects = append(projects[:found], projects[found+1:]...)
	return st, s.saveProjects(projects)
}

// StartProject spawns the project start command detached (never blocks on the
// child) and optionally registers a guard rule so FR-B1-7 respawns it.
func (s *GuardStore) StartProject(id string) (ProjectStatus, error) {
	p, err := s.project(id)
	if err != nil {
		return ProjectStatus{}, err
	}
	argv := splitArgv(p.StartCmd)
	if len(argv) == 0 {
		return ProjectStatus{}, fmt.Errorf("runtime: 启动命令不能为空")
	}
	// Spawn in the project's WorkDir so /proc cwd probing matches; stores
	// without SpawnDir (unit tests) fall back to plain Spawn.
	var spawnErr error
	if s.SpawnDir != nil {
		spawnErr = s.SpawnDir(argv, p.WorkDir)
	} else {
		spawnErr = s.Spawn(argv)
	}
	if spawnErr != nil {
		return ProjectStatus{ID: p.ID, Detail: "拉起失败: " + spawnErr.Error()}, spawnErr
	}
	if p.Autostart {
		// Register a guard rule keyed to the project so the guard engine
		// (FR-B1-7) keeps it alive; match on the start command head.
		// Registration is best-effort: a start must not fail because the
		// guard rule (e.g. binary not on PATH) cannot be validated.
		// Match on the full argv joined by spaces: matching the bare binary
		// ("node") would hit unrelated node processes (live-fire caught this
		// against the sandbox's resident MCP node process).
		_ = s.upsertRule(GuardRule{
			ID:          "project-" + p.ID,
			Name:        "守护项目 " + p.Name,
			Match:       strings.Join(argv, " "),
			MatchMode:   "cmdline",
			RestartCmd:  p.StartCmd,
			CooldownSec: 0,
			Enabled:     true,
			WorkDir:     p.WorkDir,
		})
	}
	return s.StatusProject(id)
}

// StopProject terminates the project's processes (SIGTERM via kill) and
// disables its guard rule so the guard engine does not respawn it.
func (s *GuardStore) StopProject(id string) (ProjectStatus, error) {
	p, err := s.project(id)
	if err != nil {
		return ProjectStatus{}, err
	}
	// Disable the guard rule first so it does not fight the stop.
	if rule, err := s.findRule("project-" + p.ID); err == nil {
		rule.Enabled = false
		_ = s.upsertRule(rule)
	}
	st := s.stopProjectPids(&p)
	return st, nil
}

// StatusProject reports running pids and port reachability.
func (s *GuardStore) StatusProject(id string) (ProjectStatus, error) {
	p, err := s.project(id)
	if err != nil {
		return ProjectStatus{}, err
	}
	pids := s.probeProject(&p)
	st := ProjectStatus{ID: p.ID, Pids: pids, Running: len(pids) > 0}
	if p.Port > 0 {
		st.PortOpen = portReachable(p.Port)
	}
	return st, nil
}

// portReachable dials the business port (best-effort status probe).
func portReachable(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// EnableAutostart toggles the autostart flag and keeps the guard rule in sync.
func (s *GuardStore) EnableAutostart(id string, enable bool) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	p.Autostart = enable
	if err := s.SetProject(p); err != nil {
		return err
	}
	ruleID := "project-" + p.ID
	if enable {
		argv := splitArgv(p.StartCmd)
		if len(argv) == 0 {
			return fmt.Errorf("runtime: 启动命令不能为空")
		}
		return s.upsertRule(GuardRule{ID: ruleID, Name: "守护项目 " + p.Name, Match: strings.Join(argv, " "),
			MatchMode: "cmdline", RestartCmd: p.StartCmd, Enabled: true, WorkDir: p.WorkDir})
	}
	if rule, err := s.findRule(ruleID); err == nil {
		rule.Enabled = false
		return s.upsertRule(rule)
	}
	return nil
}

// AutostartManifest writes a boot-time startup manifest (sandbox has no
// systemd; the manifest is the auditable autostart record, contract口径).
func (s *GuardStore) AutostartManifest() ([]Project, error) {
	projects, err := s.LoadProjects()
	if err != nil {
		return nil, err
	}
	var out []Project
	for _, p := range projects {
		if p.Autostart {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// upsertRule creates or updates a guard rule. SetRule is update-only for
// existing IDs; project rules are created on first use.
func (s *GuardStore) upsertRule(rule GuardRule) error {
	rules, err := s.LoadRules()
	if err != nil {
		return err
	}
	for i := range rules {
		if rules[i].ID == rule.ID {
			rules[i] = rule
			return s.commit(rules)
		}
	}
	rules = append(rules, rule)
	return s.commit(rules)
}

func (s *GuardStore) project(id string) (Project, error) {
	projects, err := s.LoadProjects()
	if err != nil {
		return Project{}, err
	}
	for _, p := range projects {
		if p.ID == id {
			return p, nil
		}
	}
	return Project{}, fmt.Errorf("runtime: 项目 %q 不存在", id)
}

func (s *GuardStore) findRule(id string) (GuardRule, error) {
	rules, err := s.LoadRules()
	if err != nil {
		return GuardRule{}, err
	}
	for _, r := range rules {
		if r.ID == id {
			return r, nil
		}
	}
	return GuardRule{}, fmt.Errorf("runtime: 规则 %q 不存在", id)
}

// probeProject finds pids whose cmdline contains the start command head and
// whose working directory matches (best effort, /proc based).
func (s *GuardStore) probeProject(p *Project) []int {
	argv := splitArgv(p.StartCmd)
	if len(argv) == 0 {
		return nil
	}
	head := filepath.Base(argv[0])
	var out []int
	entries, err := os.ReadDir(s.ProcDir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.ProcDir, e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		cmdline := strings.ReplaceAll(string(data), "\x00", " ")
		if strings.Contains(cmdline, head) && (p.WorkDir == "" || s.cwdMatches(pid, p.WorkDir)) {
			out = append(out, pid)
		}
	}
	return out
}

func (s *GuardStore) cwdMatches(pid int, workDir string) bool {
	link, err := os.Readlink(filepath.Join(s.ProcDir, strconv.Itoa(pid), "cwd"))
	if err != nil {
		return false
	}
	return link == workDir
}

// stopProjectPids sends SIGTERM to the project's pids.
func (s *GuardStore) stopProjectPids(p *Project) ProjectStatus {
	pids := s.probeProject(p)
	for _, pid := range pids {
		if proc, err := os.FindProcess(pid); err == nil {
			_ = proc.Kill() // SIGTERM semantics on Linux
		}
	}
	return ProjectStatus{ID: p.ID, Pids: pids, Running: false, Detail: "已停止"}
}
