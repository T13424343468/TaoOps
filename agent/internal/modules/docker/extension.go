// extension.go implements FR-B3-1~4 (Docker 补全): network CRUD + container
// attach (B3-1), volume CRUD + usage stats (B3-2), compose file management +
// stack lifecycle with a plugin availability precheck (B3-3), and
// domain→container-port site mapping that lands in the SAME conf directory
// the site module serves, so the site page keeps a single source of truth
// with a 「容器」 source marker (B3-4). All operations go through the local
// docker.sock only and leave an audit trail.
package docker

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"taoops/agent/internal/modules/registry"
)

// ResourceName matches docker network/volume/compose-project names
// (same whitelist shape as ContainerName).
var ResourceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// ComposeFile matches a managed compose file name (no path separators, so
// traversal is impossible by construction).
var ComposeFile = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// Domain matches a single FQDN label chain (one entry of server_name).
var Domain = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?)+$`)

// siteSourceMarker marks a site conf as created by docker site_map (FR-B3-4).
// The site module (agent/internal/modules/site) parses the same literal —
// keep the two in sync; the marker is the ONLY coupling between the modules.
const siteSourceMarker = "# taoops: source=container"

// composeFileLimit caps one managed compose file (256KB).
const composeFileLimit = 256 << 10

// composeInstallHint is returned verbatim when the host lacks the compose
// plugin: guidance only, the agent never installs plugins on its own.
const composeInstallHint = "docker compose 插件未安装。安装指引（二选一，装完重试）：\n" +
	"1) apt 系发行版：sudo apt-get update && sudo apt-get install -y docker-compose-plugin\n" +
	"2) 手动安装：curl -SL https://github.com/docker/compose/releases/latest/download/docker-compose-linux-$(uname -m) " +
	"-o /usr/local/lib/docker/cli-plugins/docker-compose && chmod +x /usr/local/lib/docker/cli-plugins/docker-compose"

// networkDrivers whitelists the drivers creatable through the panel.
var networkDrivers = map[string]bool{
	"": true, "bridge": true, "host": true, "none": true,
	"overlay": true, "macvlan": true, "ipvlan": true,
}

// ---- FR-B3-1 网络管理 ----

// Network is one row of the network list.
type Network struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
	Scope  string `json:"scope"`
}

// NetworkList returns all docker networks.
func (m *Manager) NetworkList() ([]Network, error) {
	out, err := m.run("network", "ls", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	m.audit("network_list", "*", "")
	var list []Network
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row struct {
			Name   string `json:"Name"`
			Driver string `json:"Driver"`
			Scope  string `json:"Scope"`
		}
		if jerr := json.Unmarshal([]byte(line), &row); jerr != nil {
			return nil, fmt.Errorf("docker: parse network row: %w", jerr)
		}
		list = append(list, Network{Name: row.Name, Driver: row.Driver, Scope: row.Scope})
	}
	return list, nil
}

// NetworkCreate creates a network with an optional whitelisted driver and
// subnet (CIDR validated before it ever reaches argv).
func (m *Manager) NetworkCreate(name, driver, subnet string) error {
	if !ResourceName.MatchString(name) {
		return fmt.Errorf("docker: invalid network name %q", name)
	}
	if !networkDrivers[driver] {
		return fmt.Errorf("docker: unsupported network driver %q", driver)
	}
	args := []string{"network", "create"}
	if driver != "" {
		args = append(args, "--driver", driver)
	}
	if subnet != "" {
		if _, _, err := net.ParseCIDR(subnet); err != nil {
			return fmt.Errorf("docker: invalid subnet %q", subnet)
		}
		args = append(args, "--subnet", subnet)
	}
	args = append(args, name)
	if _, err := m.run(args...); err != nil {
		return err
	}
	m.audit("network_create", name, driver+"/"+subnet)
	return nil
}

// NetworkRemove removes a network by name.
func (m *Manager) NetworkRemove(name string) error {
	if !ResourceName.MatchString(name) {
		return fmt.Errorf("docker: invalid network name %q", name)
	}
	if _, err := m.run("network", "rm", name); err != nil {
		return err
	}
	m.audit("network_remove", name, "")
	return nil
}

// NetworkConnect attaches a container to a network.
func (m *Manager) NetworkConnect(name, container string) error {
	if !ResourceName.MatchString(name) || !ContainerName.MatchString(container) {
		return fmt.Errorf("docker: invalid network connect %q/%q", name, container)
	}
	if _, err := m.run("network", "connect", name, container); err != nil {
		return err
	}
	m.audit("network_connect", name, container)
	return nil
}

// NetworkDisconnect detaches a container from a network.
func (m *Manager) NetworkDisconnect(name, container string) error {
	if !ResourceName.MatchString(name) || !ContainerName.MatchString(container) {
		return fmt.Errorf("docker: invalid network disconnect %q/%q", name, container)
	}
	if _, err := m.run("network", "disconnect", name, container); err != nil {
		return err
	}
	m.audit("network_disconnect", name, container)
	return nil
}

// ---- FR-B3-2 存储卷管理 ----

// Volume is one row of the volume list.
type Volume struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
}

// VolumeList returns all docker volumes.
func (m *Manager) VolumeList() ([]Volume, error) {
	out, err := m.run("volume", "ls", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	m.audit("volume_list", "*", "")
	var list []Volume
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row struct {
			Name   string `json:"Name"`
			Driver string `json:"Driver"`
		}
		if jerr := json.Unmarshal([]byte(line), &row); jerr != nil {
			return nil, fmt.Errorf("docker: parse volume row: %w", jerr)
		}
		list = append(list, Volume{Name: row.Name, Driver: row.Driver})
	}
	return list, nil
}

// VolumeCreate creates a volume with an optional driver name.
func (m *Manager) VolumeCreate(name, driver string) error {
	if !ResourceName.MatchString(name) {
		return fmt.Errorf("docker: invalid volume name %q", name)
	}
	if driver != "" && !ResourceName.MatchString(driver) {
		return fmt.Errorf("docker: invalid volume driver %q", driver)
	}
	args := []string{"volume", "create"}
	if driver != "" {
		args = append(args, "--driver", driver)
	}
	args = append(args, name)
	if _, err := m.run(args...); err != nil {
		return err
	}
	m.audit("volume_create", name, driver)
	return nil
}

// VolumeRemove removes a volume by name.
func (m *Manager) VolumeRemove(name string) error {
	if !ResourceName.MatchString(name) {
		return fmt.Errorf("docker: invalid volume name %q", name)
	}
	if _, err := m.run("volume", "rm", name); err != nil {
		return err
	}
	m.audit("volume_remove", name, "")
	return nil
}

// VolumeUsage reports one volume's mountpoint, on-disk bytes (du -sb) and
// the containers currently using it.
type VolumeUsage struct {
	Name       string   `json:"name"`
	Mountpoint string   `json:"mountpoint"`
	Bytes      int64    `json:"bytes"`
	Containers []string `json:"containers"`
}

// VolumeUsage inspects a volume and measures real disk usage.
func (m *Manager) VolumeUsage(name string) (*VolumeUsage, error) {
	if !ResourceName.MatchString(name) {
		return nil, fmt.Errorf("docker: invalid volume name %q", name)
	}
	out, err := m.run("volume", "inspect", "--format", "{{json .}}", name)
	if err != nil {
		return nil, err
	}
	var row struct {
		Name       string `json:"Name"`
		Mountpoint string `json:"Mountpoint"`
	}
	if jerr := json.Unmarshal([]byte(strings.TrimSpace(out)), &row); jerr != nil {
		return nil, fmt.Errorf("docker: parse volume inspect: %w", jerr)
	}
	u := &VolumeUsage{Name: row.Name, Mountpoint: row.Mountpoint, Containers: []string{}}
	if du, _, derr := m.Run("du", []string{"-sb", row.Mountpoint}, ""); derr == nil {
		fields := strings.Fields(strings.TrimSpace(du))
		if len(fields) > 0 {
			if n, perr := strconv.ParseInt(fields[0], 10, 64); perr == nil {
				u.Bytes = n
			}
		}
	}
	if ps, perr := m.run("ps", "-a", "--filter", "volume="+name, "--format", "{{.Names}}"); perr == nil {
		for _, line := range strings.Split(strings.TrimSpace(ps), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				u.Containers = append(u.Containers, line)
			}
		}
	}
	m.audit("volume_usage", name, fmt.Sprintf("%d", u.Bytes))
	return u, nil
}

// ---- FR-B3-3 容器编排（Compose）----

// ComposeCheckResult reports compose plugin availability. When missing,
// InstallHint carries the install guidance shown verbatim in the panel.
type ComposeCheckResult struct {
	Available   bool   `json:"available"`
	Version     string `json:"version,omitempty"`
	InstallHint string `json:"install_hint,omitempty"`
}

// ComposeCheck probes `docker compose version` (read-only, no side effects).
func (m *Manager) ComposeCheck() *ComposeCheckResult {
	out, _, err := m.Run("docker", append(m.baseArgs(), "compose", "version"), "")
	if err != nil {
		return &ComposeCheckResult{Available: false, InstallHint: composeInstallHint}
	}
	return &ComposeCheckResult{Available: true, Version: strings.TrimSpace(out)}
}

// composeAvailable is the precheck every lifecycle op runs first: without
// the plugin nothing is attempted and the install guidance is returned.
func (m *Manager) composeAvailable() error {
	if c := m.ComposeCheck(); !c.Available {
		return fmt.Errorf("docker: %s", c.InstallHint)
	}
	return nil
}

// composeDir resolves the managed compose directory: field override, then
// TAOOPS_DATA_DIR, then the production default.
func (m *Manager) composeDir() string {
	if m.ComposeDir != "" {
		return m.ComposeDir
	}
	if env := os.Getenv("TAOOPS_DATA_DIR"); env != "" {
		return filepath.Join(env, "compose")
	}
	return "/var/lib/taoops/compose"
}

// ComposeSave stores a compose file (base64 body — the key=value bridge
// cannot carry raw newlines) under the managed directory.
func (m *Manager) ComposeSave(name, contentB64 string) error {
	if !ComposeFile.MatchString(name) {
		return fmt.Errorf("docker: invalid compose file name %q", name)
	}
	raw, err := base64.StdEncoding.DecodeString(contentB64)
	if err != nil || len(raw) == 0 {
		return fmt.Errorf("docker: compose content_b64 required")
	}
	if len(raw) > composeFileLimit {
		return fmt.Errorf("docker: compose file too large (%d > %d bytes)", len(raw), composeFileLimit)
	}
	if err := os.MkdirAll(m.composeDir(), 0o755); err != nil {
		return fmt.Errorf("docker: mkdir compose dir: %w", err)
	}
	if err := os.WriteFile(filepath.Join(m.composeDir(), name), raw, 0o644); err != nil {
		return fmt.Errorf("docker: write compose file: %w", err)
	}
	m.audit("compose_save", name, strconv.Itoa(len(raw)))
	return nil
}

// ComposeFiles lists managed compose files (name/size/updated).
func (m *Manager) ComposeFiles() ([]map[string]any, error) {
	entries, err := os.ReadDir(m.composeDir())
	if err != nil {
		if os.IsNotExist(err) {
			return []map[string]any{}, nil
		}
		return nil, fmt.Errorf("docker: read compose dir: %w", err)
	}
	out := []map[string]any{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		out = append(out, map[string]any{
			"name": e.Name(), "size": info.Size(), "updated": info.ModTime().Unix(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
	return out, nil
}

// ComposeDelete removes a managed compose file.
func (m *Manager) ComposeDelete(name string) error {
	if !ComposeFile.MatchString(name) {
		return fmt.Errorf("docker: invalid compose file name %q", name)
	}
	p := filepath.Join(m.composeDir(), name)
	if _, err := os.Stat(p); err != nil {
		return fmt.Errorf("docker: compose file %q does not exist", name)
	}
	if err := os.Remove(p); err != nil {
		return fmt.Errorf("docker: delete compose file: %w", err)
	}
	m.audit("compose_delete", name, "")
	return nil
}

// composePath validates project/file and returns the absolute file path.
func (m *Manager) composePath(project, file string) (string, error) {
	if !ResourceName.MatchString(project) {
		return "", fmt.Errorf("docker: invalid compose project %q", project)
	}
	if !ComposeFile.MatchString(file) {
		return "", fmt.Errorf("docker: invalid compose file %q", file)
	}
	return filepath.Join(m.composeDir(), file), nil
}

// ComposeUp brings a stack up detached.
func (m *Manager) ComposeUp(project, file string) (string, error) {
	if err := m.composeAvailable(); err != nil {
		return "", err
	}
	path, err := m.composePath(project, file)
	if err != nil {
		return "", err
	}
	out, err := m.run("compose", "-f", path, "-p", project, "up", "-d")
	if err == nil {
		m.audit("compose_up", project, file)
	}
	return out, err
}

// ComposeDown tears a stack down.
func (m *Manager) ComposeDown(project, file string) (string, error) {
	if err := m.composeAvailable(); err != nil {
		return "", err
	}
	path, err := m.composePath(project, file)
	if err != nil {
		return "", err
	}
	out, err := m.run("compose", "-f", path, "-p", project, "down")
	if err == nil {
		m.audit("compose_down", project, file)
	}
	return out, err
}

// ComposePs lists a stack's containers.
func (m *Manager) ComposePs(project, file string) (string, error) {
	if err := m.composeAvailable(); err != nil {
		return "", err
	}
	path, err := m.composePath(project, file)
	if err != nil {
		return "", err
	}
	out, err := m.run("compose", "-f", path, "-p", project, "ps")
	if err == nil {
		m.audit("compose_ps", project, file)
	}
	return out, err
}

// ComposeLogs tails a stack's logs (capped like container logs).
func (m *Manager) ComposeLogs(project, file string, tail int) (string, error) {
	if err := m.composeAvailable(); err != nil {
		return "", err
	}
	path, err := m.composePath(project, file)
	if err != nil {
		return "", err
	}
	if tail <= 0 {
		tail = 100
	}
	if tail > 10000 {
		tail = 10000
	}
	out, err := m.run("compose", "-f", path, "-p", project, "logs", "--tail", strconv.Itoa(tail))
	if err == nil {
		m.audit("compose_logs", project, file)
	}
	return out, err
}

// ---- FR-B3-4 Docker 建站（域名→容器端口映射）----

// siteConfDir resolves the site conf directory — the SAME directory the
// site module serves (TAOOPS_CONF_DIR), so container sites land in the one
// site list with a source marker instead of a second truth.
func (m *Manager) siteConfDir() string {
	if m.SiteConfDir != "" {
		return m.SiteConfDir
	}
	if env := os.Getenv("TAOOPS_CONF_DIR"); env != "" {
		return env
	}
	return "/var/lib/taoops/conf"
}

// SiteMap binds domains to a running container's port: the container IP is
// resolved via docker inspect and an nginx conf with the container source
// marker is written into the shared site conf directory (fails if the site
// name already exists — no silent takeover of nginx-managed sites).
func (m *Manager) SiteMap(name, domains, container string, containerPort int) error {
	if !ResourceName.MatchString(name) {
		return fmt.Errorf("docker: invalid site name %q", name)
	}
	if !ContainerName.MatchString(container) {
		return fmt.Errorf("docker: invalid container name %q", container)
	}
	if containerPort <= 0 || containerPort > 65535 {
		return fmt.Errorf("docker: invalid container port %d", containerPort)
	}
	var doms []string
	for _, d := range strings.FieldsFunc(domains, func(r rune) bool { return r == ' ' || r == ',' || r == ';' }) {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if !Domain.MatchString(d) {
			return fmt.Errorf("docker: invalid domain %q", d)
		}
		doms = append(doms, d)
	}
	if len(doms) == 0 {
		return fmt.Errorf("docker: at least one domain is required")
	}
	out, err := m.run("inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", container)
	if err != nil {
		return err
	}
	ip := ""
	for _, f := range strings.Fields(out) {
		if net.ParseIP(f) != nil {
			ip = f
			break
		}
	}
	if ip == "" {
		return fmt.Errorf("docker: container %q has no docker network IP (running?)", container)
	}
	p := filepath.Join(m.siteConfDir(), name+".conf")
	if _, err := os.Stat(p); err == nil {
		return fmt.Errorf("docker: site %q already exists", name)
	}
	var b strings.Builder
	b.WriteString(siteSourceMarker + "\n")
	fmt.Fprintf(&b, "server {\n    listen 80;\n    server_name %s;\n", strings.Join(doms, " "))
	fmt.Fprintf(&b, "    location / {\n        proxy_pass http://%s:%d;\n        proxy_set_header Host $host;\n        proxy_set_header X-Real-IP $remote_addr;\n    }\n}\n", ip, containerPort)
	if err := os.MkdirAll(m.siteConfDir(), 0o755); err != nil {
		return fmt.Errorf("docker: mkdir site conf dir: %w", err)
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("docker: write site conf: %w", err)
	}
	m.audit("site_map", name, container+":"+strconv.Itoa(containerPort)+" "+strings.Join(doms, ","))
	return nil
}

// SiteUnmap removes a container site conf — only after verifying the
// container source marker, so nginx-managed sites can never be deleted
// through this path.
func (m *Manager) SiteUnmap(name string) error {
	if !ResourceName.MatchString(name) {
		return fmt.Errorf("docker: invalid site name %q", name)
	}
	p := filepath.Join(m.siteConfDir(), name+".conf")
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("docker: site %q does not exist", name)
		}
		return fmt.Errorf("docker: read site conf: %w", err)
	}
	found := false
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == siteSourceMarker {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("docker: site %q is not a container site (refusing to delete)", name)
	}
	if err := os.Remove(p); err != nil {
		return fmt.Errorf("docker: delete site conf: %w", err)
	}
	m.audit("site_unmap", name, "")
	return nil
}

// extOp handles the FR-B3-1~4 operations; ok=false means the op is not one
// of ours and the caller falls through to the unknown-op error.
func (m *Manager) extOp(args map[string]any) (registry.Result, error, bool) {
	op, _ := args["op"].(string)
	name, _ := args["name"].(string)
	switch op {
	// ---- B3-1 网络 ----
	case "network_list":
		list, err := m.NetworkList()
		if err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		b, _ := json.Marshal(map[string]any{"networks": list})
		return registry.Result{ExitCode: 0, Output: string(b)}, nil, true
	case "network_create":
		driver, _ := args["driver"].(string)
		subnet, _ := args["subnet"].(string)
		if err := m.NetworkCreate(name, driver, subnet); err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		return registry.Result{ExitCode: 0, Output: "network created"}, nil, true
	case "network_remove":
		if err := m.NetworkRemove(name); err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		return registry.Result{ExitCode: 0, Output: "network removed"}, nil, true
	case "network_connect", "network_disconnect":
		container, _ := args["container"].(string)
		var err error
		if op == "network_connect" {
			err = m.NetworkConnect(name, container)
		} else {
			err = m.NetworkDisconnect(name, container)
		}
		if err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		return registry.Result{ExitCode: 0, Output: op + " ok"}, nil, true
	// ---- B3-2 卷 ----
	case "volume_list":
		list, err := m.VolumeList()
		if err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		b, _ := json.Marshal(map[string]any{"volumes": list})
		return registry.Result{ExitCode: 0, Output: string(b)}, nil, true
	case "volume_create":
		driver, _ := args["driver"].(string)
		if err := m.VolumeCreate(name, driver); err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		return registry.Result{ExitCode: 0, Output: "volume created"}, nil, true
	case "volume_remove":
		if err := m.VolumeRemove(name); err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		return registry.Result{ExitCode: 0, Output: "volume removed"}, nil, true
	case "volume_usage":
		u, err := m.VolumeUsage(name)
		if err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		b, _ := json.Marshal(u)
		return registry.Result{ExitCode: 0, Output: string(b)}, nil, true
	// ---- B3-3 编排 ----
	case "compose_check":
		c := m.ComposeCheck()
		b, _ := json.Marshal(c)
		code := 0
		if !c.Available {
			code = 1
		}
		return registry.Result{ExitCode: code, Output: string(b)}, nil, true
	case "compose_list":
		out, err := m.run("compose", "ls", "--format", "{{json .}}")
		if err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		m.audit("compose_list", "*", "")
		return registry.Result{ExitCode: 0, Output: out}, nil, true
	case "compose_files":
		files, err := m.ComposeFiles()
		if err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		b, _ := json.Marshal(map[string]any{"files": files})
		return registry.Result{ExitCode: 0, Output: string(b)}, nil, true
	case "compose_save":
		if err := m.ComposeSave(name, args["content_b64"].(string)); err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		return registry.Result{ExitCode: 0, Output: "compose file saved"}, nil, true
	case "compose_delete":
		if err := m.ComposeDelete(name); err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		return registry.Result{ExitCode: 0, Output: "compose file deleted"}, nil, true
	case "compose_up", "compose_down", "compose_ps", "compose_logs":
		project, _ := args["project"].(string)
		file, _ := args["file"].(string)
		var out string
		var err error
		switch op {
		case "compose_up":
			out, err = m.ComposeUp(project, file)
		case "compose_down":
			out, err = m.ComposeDown(project, file)
		case "compose_ps":
			out, err = m.ComposePs(project, file)
		case "compose_logs":
			tail := 100
			if v, ok := args["tail"]; ok {
				if n, ok := toInt(v); ok {
					tail = n
				}
			}
			out, err = m.ComposeLogs(project, file, tail)
		}
		if err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		return registry.Result{ExitCode: 0, Output: out}, nil, true
	// ---- B3-4 建站 ----
	case "site_map":
		container, _ := args["container"].(string)
		domains, _ := args["domains"].(string)
		port, _ := toInt(args["port"])
		if err := m.SiteMap(name, domains, container, port); err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		return registry.Result{ExitCode: 0, Output: "container site mapped (see 网站页)"}, nil, true
	case "site_unmap":
		if err := m.SiteUnmap(name); err != nil {
			return registry.Result{ExitCode: 1}, err, true
		}
		return registry.Result{ExitCode: 0, Output: "container site unmapped"}, nil, true
	}
	return registry.Result{}, nil, false
}
