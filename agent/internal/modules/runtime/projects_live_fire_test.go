package runtime

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// TestProjectsLiveFire is the FR-B1-4 live-fire chain, gated behind
// TAOOPS_RUNTIME_LIVE=1 (same gate as the FR-B1-7 guard live fire):
// create a real Node project → start it detached → probe the business port
// over HTTP → kill the process → the FR-B1-7 guard engine respawns it (new
// pid verified) → autostart manifest lists it → stop disables the guard and
// kills the process → delete removes the project.
func TestProjectsLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_RUNTIME_LIVE") != "1" {
		t.Skip("live-fire: set TAOOPS_RUNTIME_LIVE=1 to run")
	}
	root := os.Getenv("TAOOPS_RUNTIME_LIVE_DIR")
	if root == "" {
		t.Fatal("live-fire: TAOOPS_RUNTIME_LIVE_DIR required")
	}
	dataDir := filepath.Join(root, "data")
	backupDir := filepath.Join(root, "backups")
	// 幂等：上次运行残留先清掉
	_ = os.RemoveAll(filepath.Join(dataDir, "runtime"))
	_ = os.RemoveAll(filepath.Join(backupDir, "runtime"))
	s := NewGuardStore(dataDir, backupDir)

	// ① 真实 Node 项目：HTTP 服务回显 200。
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	appDir := filepath.Join(root, "app")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	serverJs := fmt.Sprintf(`
const http = require('http');
http.createServer((req, res) => { res.writeHead(200); res.end('taoops-live'); })
  .listen(%d, '127.0.0.1');
`, port)
	// .cjs：沙箱 /root/package.json 声明 type=module，.js 会被当 ESM。
	appPath := filepath.Join(appDir, "server.cjs")
	if err := os.WriteFile(appPath, []byte(serverJs), 0o644); err != nil {
		t.Fatal(err)
	}

	p := Project{
		ID: "live-web", Name: "实弹站点", Kind: "node",
		StartCmd: "node," + appPath, WorkDir: appDir,
		Port: port, Autostart: true,
	}
	if err := s.SetProject(p); err != nil {
		t.Fatalf("create project: %v", err)
	}

	// ② 启动（异步脱离拉起）并等待业务端口 HTTP 200。
	st, err := s.StartProject("live-web")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	waitHTTP(t, port, 15*time.Second)
	st, err = s.StatusProject("live-web")
	if err != nil || !st.Running || !st.PortOpen {
		t.Fatalf("running status mismatch: %+v err=%v", st, err)
	}
	if len(st.Pids) == 0 {
		t.Fatal("expected real pid via /proc probe")
	}
	oldPid := st.Pids[0]
	t.Logf("live: started pid=%d port=%d http=200", oldPid, port)

	// ③ kill 进程 → FR-B1-7 守护引擎拉起（新 pid 复核）。
	if err := syscall.Kill(oldPid, syscall.SIGKILL); err != nil {
		t.Fatalf("kill: %v", err)
	}
	// 守护引擎 Check 周期拉起：轮询直到新 pid 出现。
	deadline := time.Now().Add(30 * time.Second)
	newPid := 0
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		if _, err := s.Check(); err != nil {
			t.Fatalf("guard check: %v", err)
		}
		cur, err := s.StatusProject("live-web")
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if cur.Running && len(cur.Pids) > 0 && cur.Pids[0] != oldPid {
			newPid = cur.Pids[0]
			break
		}
	}
	if newPid == 0 {
		t.Fatal("guard engine did not respawn the project within 30s")
	}
	waitHTTP(t, port, 15*time.Second)
	t.Logf("live: respawned pid=%d (old %d) http=200", newPid, oldPid)

	// ④ 自启清单可查。
	manifest, err := s.AutostartManifest()
	if err != nil || len(manifest) != 1 || manifest[0].ID != "live-web" {
		t.Fatalf("autostart manifest mismatch: %+v err=%v", manifest, err)
	}

	// ⑤ 停止：先禁守护规则再杀进程，守护不得再拉起。
	if _, err := s.StopProject("live-web"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	time.Sleep(2 * time.Second)
	if _, err := s.Check(); err != nil {
		t.Fatalf("guard check after stop: %v", err)
	}
	if rule, err := s.findRule("project-live-web"); err != nil || rule.Enabled {
		t.Fatalf("guard rule must be disabled after stop: %+v err=%v", rule, err)
	}
	st, err = s.StatusProject("live-web")
	if err != nil || st.Running {
		t.Fatalf("project must be stopped: %+v err=%v", st, err)
	}
	t.Log("live: stopped, guard rule disabled")

	// ⑥ 删除。
	if _, err := s.DeleteProject("live-web"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if projects, _ := s.LoadProjects(); len(projects) != 0 {
		t.Fatalf("project must be gone: %+v", projects)
	}
	t.Log("live: deleted; FR-B1-4 live-fire chain complete")
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func waitHTTP(t *testing.T, port int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	url := "http://127.0.0.1:" + strconv.Itoa(port) + "/"
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("HTTP 200 not observed on port %d within %s", port, timeout)
}
