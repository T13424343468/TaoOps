package docker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDockerLiveFire FR-B3 Docker 实弹验收（门控 TAOOPS_DOCKER_LIVE=1，普通单测静默跳过）：
// 真实 docker.sock（Actions runner 自带 daemon）——拉镜像→起容器→列表→日志→
// 容器内真实 exec→停止→再启动→删除容器→删镜像→审计留痕全链。
func TestDockerLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_DOCKER_LIVE") != "1" {
		t.Skip("live-fire gated; set TAOOPS_DOCKER_LIVE=1 with a real docker.sock")
	}
	sock := os.Getenv("TAOOPS_DOCKER_SOCKET")
	if sock == "" {
		sock = DefaultSocket
	}
	audit := filepath.Join(t.TempDir(), "audit.json")
	m := &Manager{Run: runExec, Socket: sock, AuditPath: audit, Now: time.Now}

	const name = "taoops-live-1"
	const img = "busybox:latest"

	// 1. 拉真实镜像
	if _, err := m.PullImage(img); err != nil {
		t.Fatalf("live: pull %s: %v", img, err)
	}
	t.Logf("live: pulled %s", img)

	// 2. 起真实容器（长驻进程）
	if out, err := m.run("run", "-d", "--name", name, img, "sleep", "300"); err != nil {
		t.Fatalf("live: run container: %v (%s)", err, out)
	}
	t.Logf("live: container %s started", name)

	// 3. 列表可见且 running
	containers, err := m.ListContainers()
	if err != nil {
		t.Fatalf("live: list: %v", err)
	}
	found := false
	for _, c := range containers {
		for _, n := range c.Names {
			if n == name || n == "/"+name {
				found = true
				if c.State != "running" {
					t.Fatalf("live: container state = %q, want running", c.State)
				}
			}
		}
	}
	if !found {
		t.Fatalf("live: container %s not in list (%d rows)", name, len(containers))
	}

	// 4. 容器内真实 exec
	out, err := m.Terminal(name, "echo live-ok-$$")
	if err != nil {
		t.Fatalf("live: terminal exec: %v", err)
	}
	if !strings.Contains(out, "live-ok-") {
		t.Fatalf("live: terminal output = %q, want live-ok-*", out)
	}
	t.Logf("live: terminal exec output: %s", strings.TrimSpace(out))

	// 5. 日志通道
	if _, err := m.Logs(name, 10); err != nil {
		t.Fatalf("live: logs: %v", err)
	}

	// 6. 停止 → 状态 exited → 再启动 → running
	if err := m.ContainerAction("stop", name); err != nil {
		t.Fatalf("live: stop: %v", err)
	}
	containers, _ = m.ListContainers()
	for _, c := range containers {
		for _, n := range c.Names {
			if n == name || n == "/"+name {
				if c.State != "exited" {
					t.Fatalf("live: after stop state = %q, want exited", c.State)
				}
			}
		}
	}
	if err := m.ContainerAction("start", name); err != nil {
		t.Fatalf("live: start: %v", err)
	}
	t.Logf("live: stop/start cycle OK")

	// 7. 清理：删容器 + 删镜像
	if _, err := m.run("rm", "-f", name); err != nil {
		t.Fatalf("live: rm container: %v", err)
	}
	if err := m.RemoveImage(img); err != nil {
		t.Fatalf("live: remove image: %v", err)
	}
	t.Logf("live: container and image removed; chain complete")

	// 8. 审计留痕核验（审计为 JSONL，一行一条）
	raw, err := os.ReadFile(audit)
	if err != nil {
		t.Fatalf("live: read audit: %v", err)
	}
	var entries []AuditEntry
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var e AuditEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("live: audit line not valid JSON: %v (%q)", err, line)
		}
		entries = append(entries, e)
	}
	actions := map[string]bool{}
	for _, e := range entries {
		actions[e.Action] = true
	}
	for _, want := range []string{"image_pull", "list", "terminal", "logs", "stop", "start", "image_remove"} {
		if !actions[want] {
			t.Fatalf("live: audit missing action %q (got %v)", want, actions)
		}
	}
	t.Logf("live: audit trail verified (%d entries)", len(entries))
}
