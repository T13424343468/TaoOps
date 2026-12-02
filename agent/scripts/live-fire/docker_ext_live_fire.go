//go:build ignore

// FR-B3-1~4 live-fire: real docker.sock — network create/connect/disconnect/
// remove, volume create/usage/remove, compose save/up/ps/logs/down/delete,
// container site map (domain→container port) with real conf assert + unmap.
// Run: go run scripts/live-fire/docker_ext_live_fire.go
package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"taoops/agent/internal/modules/docker"
)

func realRun(bin string, args []string, stdin string) (string, string, error) {
	cmd := exec.Command(bin, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// confUpstreamIP extracts the upstream host from the proxy_pass line and
// verifies it parses as an IP (SiteMap resolves the container name to its
// real docker network IP before writing the conf).
func confUpstreamIP(conf string) string {
	for _, line := range strings.Split(conf, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "proxy_pass http://") {
			continue
		}
		host := strings.TrimPrefix(t, "proxy_pass http://")
		host = strings.Split(host, ":")[0]
		if net.ParseIP(host) != nil {
			return host
		}
	}
	return ""
}

func main() {
	fail := func(format string, args ...any) {
		fmt.Printf("LIVE-FIRE-FAIL: "+format+"\n", args...)
		os.Exit(1)
	}
	tmp, err := os.MkdirTemp("", "taoops-docker-live-*")
	if err != nil {
		fail("tmp: %v", err)
	}
	defer os.RemoveAll(tmp)

	m := &docker.Manager{
		Run:         realRun,
		Socket:      docker.DefaultSocket,
		AuditPath:   filepath.Join(tmp, "audit.json"),
		Now:         time.Now,
		ComposeDir:  filepath.Join(tmp, "compose"),
		SiteConfDir: filepath.Join(tmp, "conf"),
	}

	const net = "taoops-live-net"
	const vol = "taoops-live-vol"
	const box = "taoops-live-box"
	const stack = "taoops-live-stack"
	const site = "taoops-live-site"

	// ── FR-B3-1 network: create → list → connect → disconnect → remove ──
	if err := m.NetworkCreate(net, "bridge", ""); err != nil {
		fail("network create: %v", err)
	}
	nets, err := m.NetworkList()
	if err != nil {
		fail("network list: %v", err)
	}
	found := false
	for _, n := range nets {
		if n.Name == net {
			found = true
		}
	}
	if !found {
		fail("network %s not in list (%d networks)", net, len(nets))
	}
	fmt.Printf("LIVE-FIRE network created+listed: %s\n", net)

	if _, _, err := realRun("docker", []string{"run", "-d", "--name", box, "busybox:latest", "sleep", "300"}, ""); err != nil {
		fail("run container: %v", err)
	}
	defer func() { _, _, _ = realRun("docker", []string{"rm", "-f", box}, "") }()

	if err := m.NetworkConnect(net, box); err != nil {
		fail("network connect: %v", err)
	}
	// 连接核验走 docker network inspect（Containers 字段含容器名），stderr 带入诊断。
	niOut, niErrb, niErr := realRun("docker", []string{"network", "inspect", net}, "")
	if niErr != nil {
		if psOut, _, psErr := realRun("docker", []string{"ps", "-a"}, ""); psErr == nil {
			fmt.Printf("DIAG docker ps -a:\n%s\n", psOut)
		}
		fail("network inspect: %v (%s)", niErr, niErrb)
	}
	if !strings.Contains(niOut, box) {
		fail("network %s does not list container %s: %s", net, box, niOut)
	}
	fmt.Printf("LIVE-FIRE network connected to %s (network inspect verified)\n", box)

	if err := m.NetworkDisconnect(net, box); err != nil {
		fail("network disconnect: %v", err)
	}
	if err := m.NetworkRemove(net); err != nil {
		fail("network remove: %v", err)
	}
	fmt.Println("LIVE-FIRE network disconnected+removed")

	// ── FR-B3-2 volume: create → list → usage → remove ──
	if err := m.VolumeCreate(vol, ""); err != nil {
		fail("volume create: %v", err)
	}
	vols, err := m.VolumeList()
	if err != nil {
		fail("volume list: %v", err)
	}
	found = false
	for _, v := range vols {
		if v.Name == vol {
			found = true
		}
	}
	if !found {
		fail("volume %s not in list (%d volumes)", vol, len(vols))
	}
	if _, err := m.VolumeUsage(vol); err != nil {
		fail("volume usage: %v", err)
	}
	if err := m.VolumeRemove(vol); err != nil {
		fail("volume remove: %v", err)
	}
	fmt.Println("LIVE-FIRE volume create/list/usage/remove PASS")

	// ── FR-B3-3 compose: check → save → up → ps → logs → down → delete ──
	if c := m.ComposeCheck(); !c.Available {
		fail("compose plugin unavailable: %s", c.InstallHint)
	} else {
		fmt.Printf("LIVE-FIRE compose plugin: %s\n", c.Version)
	}
	composeYaml := "services:\n  sleeper:\n    image: busybox:latest\n    command: sleep 300\n"
	const file = "compose.yaml"
	if err := m.ComposeSave(file, base64.StdEncoding.EncodeToString([]byte(composeYaml))); err != nil {
		fail("compose save: %v", err)
	}
	if _, err := m.ComposeUp(stack, file); err != nil {
		fail("compose up: %v", err)
	}
	psOut, err := m.ComposePs(stack, file)
	if err != nil || !strings.Contains(psOut, stack) {
		fail("compose ps: err=%v out=%q", err, psOut)
	}
	if _, err := m.ComposeLogs(stack, file, 20); err != nil {
		fail("compose logs: %v", err)
	}
	if _, err := m.ComposeDown(stack, file); err != nil {
		fail("compose down: %v", err)
	}
	if err := m.ComposeDelete(file); err != nil {
		fail("compose delete: %v", err)
	}
	fmt.Println("LIVE-FIRE compose save/up/ps/logs/down/delete PASS")

	// ── FR-B3-4 container site: map → conf assert → unmap ──
	if err := m.SiteMap(site, "taoops-live.example.test", box, 8080); err != nil {
		fail("site map: %v", err)
	}
	conf, err := os.ReadFile(filepath.Join(m.SiteConfDir, site+".conf"))
	if err != nil {
		fail("site conf read: %v", err)
	}
	s := string(conf)
	// SiteMap 把容器名解析成真实容器 IP 再写 proxy_pass；断言按 IP:端口口径。
	if !strings.Contains(s, "server_name taoops-live.example.test") || !strings.Contains(s, ":8080") || !strings.Contains(s, "proxy_pass http://") {
		fail("site conf missing domain/upstream:\n%s", s)
	}
	if ip := confUpstreamIP(s); ip == "" {
		fail("site conf upstream not a valid container IP:\n%s", s)
	}
	fmt.Printf("LIVE-FIRE site mapped: %s → container upstream (conf verified)\n", site)

	if err := m.SiteUnmap(site); err != nil {
		fail("site unmap: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.SiteConfDir, site+".conf")); !os.IsNotExist(err) {
		fail("site conf still present after unmap")
	}
	if err := m.SiteUnmap(site); err == nil {
		fail("double unmap should fail")
	}
	fmt.Println("LIVE-FIRE site unmap + guard PASS")

	// Audit trail must exist for the whole chain.
	if _, err := os.Stat(m.AuditPath); err != nil {
		fail("audit file missing: %v", err)
	}
	fmt.Println("==== docker-ext live-fire: ALL PASS ====")
}
