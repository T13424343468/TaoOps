// tasks.go implements FR-B9-2 (task manager): the four-pane data set —
// processes (/proc walk), services (systemctl list-units), users
// (/etc/passwd) and login sessions (`who`) — plus a guarded process-kill
// action. All sources are injectable so tests can fake them.
package apps

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"taoops/agent/internal/modules/registry"
)

// FileReader reads a file; tests inject fakes instead of touching /proc.
type FileReader func(path string) ([]byte, error)

// CommandRunner runs a command; tests inject fakes (same shape as Runner).
type CommandRunner func(bin string, args []string) (stdout string, err error)

// Proc is one process row of the task manager.
type Proc struct {
	PID    int     `json:"pid"`
	PPID   int     `json:"ppid"`
	Name   string  `json:"name"`
	User   string  `json:"user"`
	State  string  `json:"state"`
	CPUPct float64 `json:"cpu_pct"`
	MemKB  uint64  `json:"mem_kb"`
}

// Svc is one service row (systemd unit state).
type Svc struct {
	Unit   string `json:"unit"`
	Load   string `json:"load"`
	Active string `json:"active"`
	Desc   string `json:"desc"`
}

// User is one account from /etc/passwd.
type User struct {
	Name string `json:"name"`
	UID  int    `json:"uid"`
	Home string `json:"home"`
	Shell string `json:"shell"`
}

// Session is one login session from `who`.
type Session struct {
	User string `json:"user"`
	TTY  string `json:"tty"`
	From string `json:"from,omitempty"`
	When string `json:"when"`
}

// TaskSnapshot is the four-pane payload.
type TaskSnapshot struct {
	Processes []Proc    `json:"processes"`
	Services  []Svc     `json:"services"`
	Users     []User    `json:"users"`
	Sessions  []Session `json:"sessions"`
}

// TaskManager collects task-manager data with injectable sources.
type TaskManager struct {
	ReadFile  FileReader
	RunCmd    CommandRunner
	ListPids  func() []int // proc dir listing; defaults to real /proc
	SelfPID   int          // protected from kill; defaults to os.Getpid()
	ClockTicks uint64      // CLK_TCK, defaults 100; overridable in tests
}

// NewTaskManager wires a TaskManager with real /proc and command access.
func NewTaskManager() *TaskManager {
	return &TaskManager{
		ReadFile: os.ReadFile,
		RunCmd: func(bin string, args []string) (string, error) {
			out, _, err := runExec(bin, args, "")
			return out, err
		},
		ListPids: func() []int {
			entries, err := os.ReadDir("/proc")
			if err != nil {
				return nil
			}
			var pids []int
			for _, e := range entries {
				if pid, err := strconv.Atoi(e.Name()); err == nil && e.IsDir() {
					pids = append(pids, pid)
				}
			}
			return pids
		},
		SelfPID:    os.Getpid(),
		ClockTicks: 100,
	}
}

// Snapshot collects the four panes. A pane failing to collect yields an
// empty list rather than failing the whole snapshot (partial data beats
// none for a monitoring view).
func (t *TaskManager) Snapshot() TaskSnapshot {
	return TaskSnapshot{
		Processes: t.processes(),
		Services:  t.services(),
		Users:     t.users(),
		Sessions:  t.sessions(),
	}
}

// processes walks /proc and parses each stat file. CPU% is computed from
// utime+stime against process uptime (starttime-adjusted), matching top's
// IREFRESH approximation with a single sample.
func (t *TaskManager) processes() []Proc {
	if t.ListPids == nil {
		return nil
	}
	uptime := t.uptimeSeconds()
	ticks := t.ClockTicks
	if ticks == 0 {
		ticks = 100
	}
	var procs []Proc
	for _, pid := range t.ListPids() {
		name := strconv.Itoa(pid)
		b, err := t.ReadFile("/proc/" + name + "/stat")
		if err != nil {
			continue
		}
		p, ok := parseStat(string(b))
		if !ok {
			continue
		}
		p.PID = pid
		p.User = t.uidToName(name)
		if uptime > 0 {
			elapsed := uptime - p.starttimeSeconds(ticks)
			if elapsed > 0 {
				p.CPUPct = float64(p.cpuTicks) / (elapsed * float64(ticks)) * 100
			}
		}
		procs = append(procs, p.Proc)
	}
	sort.Slice(procs, func(i, j int) bool { return procs[i].CPUPct > procs[j].CPUPct })
	return procs
}

// statRaw holds the parsed fields of /proc/<pid>/stat needed here.
type statRaw struct {
	Proc
	cpuTicks   float64
	startTicks uint64
}

func (s *statRaw) starttimeSeconds(ticks uint64) float64 {
	if ticks == 0 {
		return 0
	}
	return float64(s.startTicks) / float64(ticks)
}

// parseStat handles the comm field possibly containing spaces (wrapped in
// parentheses) before splitting the rest on whitespace.
func parseStat(line string) (statRaw, bool) {
	line = strings.TrimSpace(line)
	open := strings.IndexByte(line, '(')
	close_ := strings.LastIndexByte(line, ')')
	if open < 0 || close_ < open {
		return statRaw{}, false
	}
	name := line[open+1 : close_]
	rest := strings.Fields(line[close_+2:])
	// rest[0]=state rest[1]=ppid ... per proc(5); indexes shift by 2
	// because pid and comm were consumed.
	if len(rest) < 21 {
		return statRaw{}, false
	}
	state := rest[0]
	ppid, _ := strconv.Atoi(rest[1])
	utime, _ := strconv.ParseFloat(rest[11], 64)
	stime, _ := strconv.ParseFloat(rest[12], 64)
	startTicks, _ := strconv.ParseUint(rest[19], 10, 64)
	rssPages, _ := strconv.ParseUint(rest[21], 10, 64)
	return statRaw{
		Proc: Proc{
			Name:  name,
			State: state,
			PPID:  ppid,
			MemKB: rssPages * 4, // page = 4KB on all supported archs
		},
		cpuTicks:   utime + stime,
		startTicks: startTicks,
	}, true
}

func (t *TaskManager) totalMemKB() uint64 {
	b, err := t.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "MemTotal:") {
			f := strings.Fields(l)
			if len(f) >= 2 {
				kb, _ := strconv.ParseUint(f[1], 10, 64)
				return kb
			}
		}
	}
	return 0
}

func (t *TaskManager) uptimeSeconds() float64 {
	b, err := t.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(strings.TrimSpace(string(b)))
	if len(f) < 1 {
		return 0
	}
	up, _ := strconv.ParseFloat(f[0], 64)
	return up
}

// uidToName resolves the owner of /proc/<pid> via the link owner; falls
// back to the numeric uid when no passwd entry matches.
func (t *TaskManager) uidToName(pid string) string {
	info, err := os.Stat("/proc/" + pid)
	if err != nil {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	uid := int(st.Uid)
	for _, u := range t.users() {
		if u.UID == uid {
			return u.Name
		}
	}
	return strconv.Itoa(uid)
}

// services lists systemd units via systemctl; on systems without systemd
// it returns an empty list (the pane renders "not available").
func (t *TaskManager) services() []Svc {
	out, err := t.RunCmd("systemctl", []string{"list-units", "--type=service", "--no-legend", "--no-pager"})
	if err != nil {
		return nil
	}
	var svcs []Svc
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 4 {
			continue
		}
		desc := strings.Join(f[4:], " ")
		svcs = append(svcs, Svc{Unit: f[0], Load: f[1], Active: f[2], Desc: desc})
	}
	return svcs
}

// users parses /etc/passwd.
func (t *TaskManager) users() []User {
	b, err := t.ReadFile("/etc/passwd")
	if err != nil {
		return nil
	}
	var users []User
	for _, line := range strings.Split(string(b), "\n") {
		parts := strings.Split(strings.TrimSpace(line), ":")
		if len(parts) < 7 {
			continue
		}
		uid, _ := strconv.Atoi(parts[2])
		users = append(users, User{Name: parts[0], UID: uid, Home: parts[5], Shell: parts[6]})
	}
	return users
}

// sessions parses `who` output: "user tty [from] when".
func (t *TaskManager) sessions() []Session {
	out, err := t.RunCmd("who", nil)
	if err != nil {
		return nil
	}
	var sessions []Session
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 3 {
			continue
		}
		s := Session{User: f[0], TTY: f[1], When: strings.Join(f[2:], " ")}
		// `who` appends the remote host in parentheses as the last field.
		if last := f[len(f)-1]; len(f) >= 4 && strings.HasPrefix(last, "(") && strings.HasSuffix(last, ")") {
			s.From = strings.Trim(last, "()")
			s.When = strings.Join(f[2:len(f)-1], " ")
		}
		sessions = append(sessions, s)
	}
	return sessions
}

// killSignals whitelists the signals a remote operator may send.
var killSignals = map[string]string{"TERM": "TERM", "KILL": "KILL", "HUP": "HUP"}

// Kill sends a whitelisted signal to a PID. Refuses PID 1, itself and
// non-positive PIDs; the signal name is sanitized.
func (t *TaskManager) Kill(pid int, signal string) error {
	if pid <= 1 {
		return fmt.Errorf("tasks: refusing to signal pid %d", pid)
	}
	if pid == t.SelfPID {
		return fmt.Errorf("tasks: refusing to signal own process")
	}
	sig, ok := killSignals[strings.ToUpper(strings.TrimSpace(signal))]
	if signal == "" {
		sig = "TERM"
	} else if !ok {
		return fmt.Errorf("tasks: signal %q not allowed", signal)
	}
	if _, err := t.RunCmd("kill", []string{"-s", sig, strconv.Itoa(pid)}); err != nil {
		return fmt.Errorf("tasks: kill -s %s %d failed: %v", sig, pid, err)
	}
	return nil
}

// TasksHandler returns the registry handler "apps.tasks".
func TasksHandler(t *TaskManager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "snapshot":
			snap := t.Snapshot()
			raw, _ := json.Marshal(snap)
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{
				"processes": snap.Processes, "services": snap.Services,
				"users": snap.Users, "sessions": snap.Sessions,
			}}, nil
		case "kill":
			pidF, _ := args["pid"].(float64)
			pid := int(pidF)
			signal, _ := args["signal"].(string)
			if err := t.Kill(pid, signal); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("signal %s sent to %d", signal, pid)}, nil
		}
		return registry.Result{ExitCode: 2}, fmt.Errorf("tasks: unknown op %q", op)
	}
}

// RegisterTasks installs the tasks handler into r.
func RegisterTasks(r *registry.Registry, t *TaskManager) error {
	return r.Register("apps.tasks", TasksHandler(t))
}
