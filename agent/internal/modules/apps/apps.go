// Package apps implements FR-B9-1 (unified software management): installed
// package listing, service start/stop/restart, uninstall and version
// switching. All package-manager access goes through a Runner so tests can
// fake it; version switching manages symlinks under VersionsDir.
package apps

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"taoops/agent/internal/modules/registry"
)

// Runner executes external commands; tests inject fakes.
type Runner func(bin string, args []string, stdin string) (stdout, stderr string, err error)

// Manager manages installed packages, service actions and version switching.
type Manager struct {
	Run         Runner
	VersionsDir string // managed roots: VersionsDir/<name>/<version>/, current -> symlink
}

// NewManager wires a Manager with the real runner.
func NewManager(versionsDir string) *Manager {
	return &Manager{Run: runExec, VersionsDir: versionsDir}
}

func runExec(bin string, args []string, stdin string) (string, string, error) {
	cmd := exec.Command(bin, args...)
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return out.String(), errBuf.String(), err
}

// Pkg is one installed software entry.
type Pkg struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Status  string `json:"status"`
}

var serviceActions = map[string]string{
	"start": "start", "stop": "stop", "restart": "restart", "status": "status",
}

func (m *Manager) pkgManager() string {
	if _, _, err := m.Run("dpkg", []string{"--version"}, ""); err == nil {
		return "dpkg"
	}
	if _, _, err := m.Run("rpm", []string{"--version"}, ""); err == nil {
		return "rpm"
	}
	return ""
}

// List returns installed packages from the local package manager.
func (m *Manager) List() ([]Pkg, error) {
	pm := m.pkgManager()
	if pm == "" {
		return nil, fmt.Errorf("apps: no supported package manager (dpkg/rpm) found")
	}
	var stdout, stderr string
	var err error
	if pm == "dpkg" {
		stdout, stderr, err = m.Run("dpkg", []string{"-l"}, "")
	} else {
		stdout, stderr, err = m.Run("rpm", []string{"-qa", "--qf", "%{NAME}|%{VERSION}|%{STATUS}\n"}, "")
	}
	if err != nil {
		return nil, fmt.Errorf("apps: package list failed: %s", stderr)
	}
	return parsePkgList(pm, stdout), nil
}

func parsePkgList(pm, out string) []Pkg {
	var pkgs []Pkg
	for _, line := range strings.Split(out, "\n") {
		if pm == "dpkg" {
			if !strings.HasPrefix(line, "ii ") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 3 {
				continue
			}
			pkgs = append(pkgs, Pkg{Name: fields[1], Version: fields[2], Status: "installed"})
		} else {
			parts := strings.SplitN(strings.TrimSpace(line), "|", 3)
			if len(parts) != 3 {
				continue
			}
			pkgs = append(pkgs, Pkg{Name: parts[0], Version: parts[1], Status: parts[2]})
		}
	}
	return pkgs
}

// Service runs a whitelisted systemctl action for a unit.
func (m *Manager) Service(action, unit string) error {
	sysctl, ok := serviceActions[action]
	_ = sysctl
	if !ok {
		return fmt.Errorf("apps: unknown service action %q", action)
	}
	if unit == "" || strings.ContainsAny(unit, " \t;&|") {
		return fmt.Errorf("apps: invalid unit name")
	}
	_, stderr, err := m.Run("systemctl", []string{action, unit}, "")
	if err != nil {
		return fmt.Errorf("apps: systemctl %s %s failed: %s", action, unit, stderr)
	}
	return nil
}

// Uninstall removes a package via the local package manager.
func (m *Manager) Uninstall(name string) error {
	if name == "" || strings.ContainsAny(name, " \t;&|") {
		return fmt.Errorf("apps: invalid package name")
	}
	pm := m.pkgManager()
	if pm == "" {
		return fmt.Errorf("apps: no supported package manager (dpkg/rpm) found")
	}
	var args []string
	if pm == "dpkg" {
		args = []string{"--remove", name}
	} else {
		args = []string{"erase", "-y", name}
	}
	_, stderr, err := m.Run(pm, args, "")
	if err != nil {
		return fmt.Errorf("apps: uninstall %s failed: %s", name, stderr)
	}
	return nil
}

// Versions lists available managed versions for a software name.
func (m *Manager) Versions(name string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(m.VersionsDir, sanitize(name)))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("apps: no managed versions for %q", name)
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

// SwitchVersion repoints the "current" symlink atomically (write temp
// symlink then rename). Refuses unknown versions.
func (m *Manager) SwitchVersion(name, version string) error {
	root := filepath.Join(m.VersionsDir, sanitize(name))
	target := filepath.Join(root, sanitize(version))
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		return fmt.Errorf("apps: version %q of %q not found", version, name)
	}
	link := filepath.Join(root, "current")
	tmp := link + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(sanitize(version), tmp); err != nil {
		return err
	}
	return os.Rename(tmp, link)
}

// CurrentVersion resolves the active version for a software name.
func (m *Manager) CurrentVersion(name string) (string, error) {
	dest, err := os.Readlink(filepath.Join(m.VersionsDir, sanitize(name), "current"))
	if err != nil {
		return "", fmt.Errorf("apps: no current version for %q", name)
	}
	return dest, nil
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

// Handler returns the registry handler "apps.manage".
func Handler(m *Manager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		name, _ := args["name"].(string)
		switch op {
		case "list":
			pkgs, err := m.List()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"packages": pkgs})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"packages": pkgs}}, nil
		case "service":
			action, _ := args["action"].(string)
			unit, _ := args["unit"].(string)
			if err := m.Service(action, unit); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("service %s %s ok", action, unit)}, nil
		case "uninstall":
			if err := m.Uninstall(name); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "uninstalled " + name}, nil
		case "versions":
			versions, err := m.Versions(name)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"versions": versions})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"versions": versions}}, nil
		case "version_switch":
			version, _ := args["version"].(string)
			if err := m.SwitchVersion(name, version); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			current, _ := m.CurrentVersion(name)
			return registry.Result{ExitCode: 0, Output: "switched " + name + " -> " + current}, nil
		}
		return registry.Result{ExitCode: 2}, fmt.Errorf("apps: unknown op %q", op)
	}
}

// Register installs the apps handler into r.
func Register(r *registry.Registry, m *Manager) error {
	return r.Register("apps.manage", Handler(m))
}
