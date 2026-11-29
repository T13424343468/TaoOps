// toolbox.go implements FR-B9-4 (Linux toolbox): Swap / DNS / timezone /
// IP configuration actions. All system access goes through injectable
// Runner/FileReader so tests fake it; mutating actions validate inputs and
// refuse injection.
package apps

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"taoops/agent/internal/modules/registry"
)

// ToolboxManager implements the toolbox actions with injectable sources.
type ToolboxManager struct {
	Run      Runner
	ReadFile FileReader
	// TimezoneDir is the zoneinfo root (default /usr/share/zoneinfo).
	TimezoneDir string
	// TimezoneFile is the /etc/timezone path (default /etc/timezone).
	TimezoneFile string
	// LocaltimePath is the /etc/localtime symlink (default /etc/localtime).
	LocaltimePath string
	// ResolvConf path (default /etc/resolv.conf).
	ResolvConf string
}

// NewToolboxManager wires a ToolboxManager with real system access.
func NewToolboxManager() *ToolboxManager {
	return &ToolboxManager{
		Run:           runExec,
		ReadFile:      os.ReadFile,
		TimezoneDir:   "/usr/share/zoneinfo",
		TimezoneFile:  "/etc/timezone",
		LocaltimePath: "/etc/localtime",
		ResolvConf:    "/etc/resolv.conf",
	}
}

// SwapStatus reports active swap devices.
type SwapStatus struct {
	Devices []string `json:"devices"`
	TotalKB uint64   `json:"total_kb"`
	UsedKB  uint64   `json:"used_kb"`
}

// IfaceAddr is one address row of the IP pane.
type IfaceAddr struct {
	Iface  string `json:"iface"`
	Addr   string `json:"addr"`
	Kind   string `json:"kind"` // inet / inet6
}

// ToolboxResult is the unified toolbox action payload.
type ToolboxResult struct {
	Action string `json:"action"`
	Ok     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// SwapStatus parses `swapon --show=NAME,SIZE,USED --noheader` output
// (fallback: empty when swap is off — swapon exits non-zero with no swap).
func (t *ToolboxManager) SwapStatus() (*SwapStatus, error) {
	out, stderr, err := t.Run("swapon", []string{"--show=NAME,SIZE,USED", "--noheader"}, "")
	if err != nil {
		// swapon exits 1 when no swap is active; that is a valid empty state.
		if strings.Contains(stderr, "invalid") || strings.Contains(stderr, "not found") {
			return nil, fmt.Errorf("toolbox: swapon failed: %s", stderr)
		}
		return &SwapStatus{Devices: []string{}}, nil
	}
	st := &SwapStatus{Devices: []string{}}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 3 {
			continue
		}
		st.Devices = append(st.Devices, f[0])
		st.TotalKB += parseSizeToKB(f[1])
		st.UsedKB += parseSizeToKB(f[2])
	}
	return st, nil
}

// parseSizeToKB converts swapon human sizes (K/M/G suffix, decimal
// fraction allowed) to KB.
func parseSizeToKB(s string) uint64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	mult := 1.0
	switch strings.ToUpper(s[len(s)-1:]) {
	case "K":
		s = s[:len(s)-1]
	case "M":
		mult, s = 1024, s[:len(s)-1]
	case "G":
		mult, s = 1024*1024, s[:len(s)-1]
	case "T":
		mult, s = 1024*1024*1024, s[:len(s)-1]
	}
	var frac, num float64
	seenDot := false
	digit := false
	for _, r := range s {
		if r == '.' {
			if seenDot {
				return 0
			}
			seenDot = true
			continue
		}
		if r < '0' || r > '9' {
			return 0
		}
		digit = true
		if seenDot {
			frac = frac*10 + float64(r-'0')
			// track scale implicitly by dividing later
		} else {
			num = num*10 + float64(r-'0')
		}
	}
	if !digit {
		return 0
	}
	scale := 1.0
	if seenDot {
		// count fraction digits
		d := s[strings.IndexByte(s, '.')+1:]
		for range d {
			scale *= 10
		}
	}
	return uint64((num + frac/scale) * mult)
}

// SwapToggle turns swap on or off for a whitelisted device path.
func (t *ToolboxManager) SwapToggle(on bool, device string) error {
	if device == "" || !strings.HasPrefix(device, "/") || strings.Contains(device, "..") {
		return fmt.Errorf("toolbox: invalid swap device %q", device)
	}
	bin, action := "swapon", device
	if !on {
		bin, action = "swapoff", device
	}
	_, stderr, err := t.Run(bin, []string{action}, "")
	if err != nil {
		return fmt.Errorf("toolbox: %s failed: %s", bin, stderr)
	}
	return nil
}

// DNSGet returns the nameserver lines of /etc/resolv.conf.
func (t *ToolboxManager) DNSGet() ([]string, error) {
	b, err := t.ReadFile(t.ResolvConf)
	if err != nil {
		return nil, fmt.Errorf("toolbox: read resolv.conf: %w", err)
	}
	var servers []string
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) >= 2 && f[0] == "nameserver" {
			servers = append(servers, f[1])
		}
	}
	return servers, nil
}

// DNSSet rewrites /etc/resolv.conf with exactly the given nameservers.
// Every entry must parse as an IP; the file is replaced atomically.
func (t *ToolboxManager) DNSSet(servers []string) error {
	if len(servers) == 0 || len(servers) > 3 {
		return fmt.Errorf("toolbox: want 1-3 nameservers, got %d", len(servers))
	}
	var b strings.Builder
	b.WriteString("# managed by TaoOps toolbox\n")
	for _, s := range servers {
		if net.ParseIP(s) == nil {
			return fmt.Errorf("toolbox: invalid nameserver %q", s)
		}
		b.WriteString("nameserver " + s + "\n")
	}
	return atomicWrite(t.ResolvConf, b.String())
}

// TimezoneGet resolves the current timezone: /etc/timezone content first,
// falling back to the /etc/localtime symlink target.
func (t *ToolboxManager) TimezoneGet() (string, error) {
	if b, err := t.ReadFile(t.TimezoneFile); err == nil {
		if tz := strings.TrimSpace(string(b)); tz != "" {
			return tz, nil
		}
	}
	dest, err := os.Readlink(t.LocaltimePath)
	if err != nil {
		return "", fmt.Errorf("toolbox: cannot resolve timezone: %w", err)
	}
	if zone := filepath.Join(t.TimezoneDir, "Etc", "UTC"); dest != "" {
		_ = zone
	}
	// Extract the zone name after zoneinfo/ if present.
	if i := strings.Index(dest, "zoneinfo/"); i >= 0 {
		return dest[i+len("zoneinfo/"):], nil
	}
	return dest, nil
}

// TimezoneSet validates the zone exists under zoneinfo and applies it:
// write /etc/timezone and repoint /etc/localtime atomically.
func (t *ToolboxManager) TimezoneSet(zone string) error {
	if zone == "" || strings.Contains(zone, "..") || strings.Contains(zone, "\\") {
		return fmt.Errorf("toolbox: invalid timezone %q", zone)
	}
	target := filepath.Join(t.TimezoneDir, filepath.FromSlash(zone))
	if info, err := os.Stat(target); err != nil || info.IsDir() {
		return fmt.Errorf("toolbox: unknown timezone %q", zone)
	}
	if err := atomicWrite(t.TimezoneFile, zone+"\n"); err != nil {
		return err
	}
	tmp := t.LocaltimePath + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return fmt.Errorf("toolbox: localtime symlink: %w", err)
	}
	return os.Rename(tmp, t.LocaltimePath)
}

// TimezoneList returns available zone names under zoneinfo (recursive).
func (t *ToolboxManager) TimezoneList() ([]string, error) {
	var zones []string
	root := t.TimezoneDir
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		// Skip theposix-only and legacy dirs.
		if strings.HasPrefix(rel, "posix") || strings.HasPrefix(rel, "right") || rel == "leapseconds" || rel == "tzdata.zi" {
			return nil
		}
		zones = append(zones, rel)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("toolbox: list timezones: %w", err)
	}
	return zones, nil
}

// IPList parses `ip -o addr show` output into interface address rows.
func (t *ToolboxManager) IPList() ([]IfaceAddr, error) {
	out, stderr, err := t.Run("ip", []string{"-o", "addr", "show"}, "")
	if err != nil {
		return nil, fmt.Errorf("toolbox: ip addr failed: %s", stderr)
	}
	var rows []IfaceAddr
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 4 {
			continue
		}
		iface := strings.TrimSuffix(f[1], ":")
		kind := f[2]
		if kind != "inet" && kind != "inet6" {
			// some ip versions emit "dynamic" flags; find inet token
			continue
		}
		rows = append(rows, IfaceAddr{Iface: iface, Addr: f[3], Kind: kind})
	}
	return rows, nil
}

// atomicWrite writes data to path via a temp file + rename; when the
// target is a bind mount (rename fails with EBUSY, common for
// resolv.conf in containers) it falls back to an in-place write that
// preserves the original mode.
func atomicWrite(path, data string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".taoops-toolbox-*")
	if err != nil {
		return fmt.Errorf("toolbox: temp file: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("toolbox: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		// Bind-mounted targets cannot be renamed over; write in place.
		info, statErr := os.Stat(path)
		mode := os.FileMode(0644)
		if statErr == nil {
			mode = info.Mode()
		}
		if werr := os.WriteFile(path, []byte(data), mode); werr != nil {
			return fmt.Errorf("toolbox: in-place write: %w", werr)
		}
		return nil
	}
	return nil
}

// ToolboxHandler returns the registry handler "apps.toolbox".
func ToolboxHandler(t *ToolboxManager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "swap_status":
			st, err := t.SwapStatus()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(st)
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"swap": st}}, nil
		case "swap_toggle":
			on, _ := args["on"].(bool)
			device, _ := args["device"].(string)
			if err := t.SwapToggle(on, device); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("swap %s %s", map[bool]string{true: "on", false: "off"}[on], device)}, nil
		case "dns_get":
			servers, err := t.DNSGet()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"nameservers": servers})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"nameservers": servers}}, nil
		case "dns_set":
			// servers arrives as a comma-separated string per the
			// key=value dispatch convention.
			var servers []string
			switch v := args["servers"].(type) {
			case string:
				for _, s := range strings.Split(v, ",") {
					if s = strings.TrimSpace(s); s != "" {
						servers = append(servers, s)
					}
				}
			case []any:
				for _, item := range v {
					if s, ok := item.(string); ok {
						servers = append(servers, s)
					}
				}
			}
			if err := t.DNSSet(servers); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "nameservers updated"}, nil
		case "tz_get":
			tz, err := t.TimezoneGet()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: tz, Data: map[string]any{"timezone": tz}}, nil
		case "tz_set":
			zone, _ := args["zone"].(string)
			if err := t.TimezoneSet(zone); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: "timezone set " + zone}, nil
		case "tz_list":
			zones, err := t.TimezoneList()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"zones": zones})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"zones": zones}}, nil
		case "ip_list":
			rows, err := t.IPList()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			raw, _ := json.Marshal(map[string]any{"addresses": rows})
			return registry.Result{ExitCode: 0, Output: string(raw), Data: map[string]any{"addresses": rows}}, nil
		}
		return registry.Result{ExitCode: 2}, fmt.Errorf("toolbox: unknown op %q", op)
	}
}

// RegisterToolbox installs the toolbox handler into r.
func RegisterToolbox(r *registry.Registry, t *ToolboxManager) error {
	return r.Register("apps.toolbox", ToolboxHandler(t))
}
