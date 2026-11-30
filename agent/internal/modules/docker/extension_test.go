package docker

// FR-B3-1~4 扩展测试：网络 CRUD/容器接入、卷 CRUD/用量统计、Compose 前置检查
// 与栈生命周期、容器建站（域名→容器端口）。沙箱无 Docker daemon：全部桩测，
// 重点覆盖真实 CLI 参数构造（--host 固定、子命令与参数逐项断言）与防御臂。

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newExtMgr(t *testing.T, fail bool) (*Manager, *[]string) {
	t.Helper()
	m, log := newMgr(t, fail)
	dir := t.TempDir()
	m.ComposeDir = filepath.Join(dir, "compose")
	m.SiteConfDir = filepath.Join(dir, "conf")
	return m, log
}

// fakeRunExt 在 fakeRun 基础上补网络/卷/编排/inspect 的罐头响应（每次调用只留痕一次）。
func fakeRunExt(log *[]string, fail bool) Runner {
	return func(bin string, args []string, stdin string) (string, string, error) {
		*log = append(*log, bin+" "+strings.Join(args, " "))
		if fail {
			return "", "Cannot connect to the Docker daemon", os.ErrPermission
		}
		sub := ""
		for i, a := range args {
			if a == "--host" {
				sub = args[i+2]
				break
			}
		}
		switch {
		case bin == "du":
			return "4096 /var/lib/docker/volumes/app-data/_data", "", nil
		case sub == "network" && len(args) > 3 && args[3] == "ls":
			return `{"Name":"bridge","Driver":"bridge","Scope":"local"}`, "", nil
		case sub == "volume" && len(args) > 3 && args[3] == "ls":
			return `{"Name":"app-data","Driver":"local"}`, "", nil
		case sub == "volume" && len(args) > 3 && args[3] == "inspect":
			return `{"Name":"app-data","Driver":"local","Mountpoint":"/var/lib/docker/volumes/app-data/_data"}`, "", nil
		case sub == "inspect":
			return "172.18.0.4 \n", "", nil
		case sub == "compose" && len(args) > 3 && args[3] == "version":
			return "Docker Compose version v2.29.7", "", nil
		case sub == "compose" && len(args) > 3 && args[3] == "ls":
			return `{"Name":"web","Status":"running(2)"}`, "", nil
		case sub == "compose":
			return "web-1 started", "", nil
		case sub == "ps":
			return "web", "", nil
		}
		return "", "", nil
	}
}

func newExtMgrExt(t *testing.T, fail bool) (*Manager, *[]string) {
	t.Helper()
	log := &[]string{}
	dir := t.TempDir()
	return &Manager{
		Run:         fakeRunExt(log, fail),
		Socket:      DefaultSocket,
		AuditPath:   filepath.Join(t.TempDir(), "audit.jsonl"),
		Now:         func() time.Time { return time.Unix(1700000000, 0) },
		ComposeDir:  filepath.Join(dir, "compose"),
		SiteConfDir: filepath.Join(dir, "conf"),
	}, log
}

// ---- FR-B3-1 网络 ----

func TestNetworkList(t *testing.T) {
	m, _ := newExtMgrExt(t, false)
	list, err := m.NetworkList()
	if err != nil || len(list) != 1 || list[0].Name != "bridge" || list[0].Driver != "bridge" || list[0].Scope != "local" {
		t.Fatalf("NetworkList = %+v, %v", list, err)
	}
}

func TestNetworkCreate_ArgsAndValidation(t *testing.T) {
	m, log := newExtMgrExt(t, false)
	if err := m.NetworkCreate("app-net", "bridge", "172.28.0.0/16"); err != nil {
		t.Fatalf("NetworkCreate: %v", err)
	}
	if !strings.Contains((*log)[0], "network create --driver bridge --subnet 172.28.0.0/16 app-net") {
		t.Fatalf("argv = %v", (*log)[0])
	}
	if !strings.Contains((*log)[0], "--host unix:///var/run/docker.sock") {
		t.Fatalf("socket not pinned: %v", (*log)[0])
	}
	// 无 driver/subnet 的最简形态
	if err := m.NetworkCreate("plain", "", ""); err != nil {
		t.Fatalf("NetworkCreate plain: %v", err)
	}
	if !strings.Contains((*log)[1], "network create plain") {
		t.Fatalf("argv = %v", (*log)[1])
	}
	// 防御臂：非法名 / 非法驱动 / 非法 CIDR
	if err := m.NetworkCreate("-bad", "", ""); err == nil {
		t.Fatal("invalid name should fail")
	}
	if err := m.NetworkCreate("ok", "weave", ""); err == nil {
		t.Fatal("unsupported driver should fail")
	}
	if err := m.NetworkCreate("ok", "bridge", "999.0.0.1/8"); err == nil {
		t.Fatal("invalid subnet should fail")
	}
}

func TestNetworkRemoveConnectDisconnect(t *testing.T) {
	m, log := newExtMgrExt(t, false)
	if err := m.NetworkRemove("app-net"); err != nil {
		t.Fatalf("NetworkRemove: %v", err)
	}
	if !strings.Contains((*log)[0], "network rm app-net") {
		t.Fatalf("argv = %v", (*log)[0])
	}
	if err := m.NetworkConnect("app-net", "web"); err != nil {
		t.Fatalf("NetworkConnect: %v", err)
	}
	if !strings.Contains((*log)[1], "network connect app-net web") {
		t.Fatalf("argv = %v", (*log)[1])
	}
	if err := m.NetworkDisconnect("app-net", "web"); err != nil {
		t.Fatalf("NetworkDisconnect: %v", err)
	}
	if !strings.Contains((*log)[2], "network disconnect app-net web") {
		t.Fatalf("argv = %v", (*log)[2])
	}
	// 防御臂
	if err := m.NetworkRemove("-bad"); err == nil {
		t.Fatal("invalid name should fail")
	}
	if err := m.NetworkConnect("app-net", "-bad"); err == nil {
		t.Fatal("invalid container should fail")
	}
	if err := m.NetworkDisconnect("-bad", "web"); err == nil {
		t.Fatal("invalid network should fail")
	}
}

// ---- FR-B3-2 卷 ----

func TestVolumeListCreateRemove(t *testing.T) {
	m, log := newExtMgrExt(t, false)
	list, err := m.VolumeList()
	if err != nil || len(list) != 1 || list[0].Name != "app-data" || list[0].Driver != "local" {
		t.Fatalf("VolumeList = %+v, %v", list, err)
	}
	if err := m.VolumeCreate("app-data", "local"); err != nil {
		t.Fatalf("VolumeCreate: %v", err)
	}
	if !strings.Contains((*log)[1], "volume create --driver local app-data") {
		t.Fatalf("argv = %v", (*log)[1])
	}
	if err := m.VolumeCreate("plain-vol", ""); err != nil {
		t.Fatalf("VolumeCreate plain: %v", err)
	}
	if !strings.Contains((*log)[2], "volume create plain-vol") {
		t.Fatalf("argv = %v", (*log)[2])
	}
	if err := m.VolumeRemove("app-data"); err != nil {
		t.Fatalf("VolumeRemove: %v", err)
	}
	if !strings.Contains((*log)[3], "volume rm app-data") {
		t.Fatalf("argv = %v", (*log)[3])
	}
	// 防御臂
	if err := m.VolumeCreate("-bad", ""); err == nil {
		t.Fatal("invalid name should fail")
	}
	if err := m.VolumeCreate("ok", "bad driver"); err == nil {
		t.Fatal("invalid driver should fail")
	}
	if err := m.VolumeRemove("-bad"); err == nil {
		t.Fatal("invalid name should fail")
	}
}

func TestVolumeUsage(t *testing.T) {
	m, log := newExtMgrExt(t, false)
	u, err := m.VolumeUsage("app-data")
	if err != nil {
		t.Fatalf("VolumeUsage: %v", err)
	}
	if u.Name != "app-data" || u.Mountpoint != "/var/lib/docker/volumes/app-data/_data" {
		t.Fatalf("usage = %+v", u)
	}
	if u.Bytes != 4096 {
		t.Fatalf("bytes = %d", u.Bytes)
	}
	if len(u.Containers) != 1 || u.Containers[0] != "web" {
		t.Fatalf("containers = %v", u.Containers)
	}
	if !strings.Contains((*log)[1], "du -sb /var/lib/docker/volumes/app-data/_data") {
		t.Fatalf("du argv = %v", (*log)[1])
	}
	if !strings.Contains((*log)[2], "--filter volume=app-data") {
		t.Fatalf("ps argv = %v", (*log)[2])
	}
	if _, err := m.VolumeUsage("-bad"); err == nil {
		t.Fatal("invalid name should fail")
	}
}

// ---- FR-B3-3 编排 ----

func TestComposeCheck(t *testing.T) {
	m, log := newExtMgrExt(t, false)
	c := m.ComposeCheck()
	if !c.Available || !strings.Contains(c.Version, "v2.29.7") {
		t.Fatalf("check = %+v", c)
	}
	if !strings.Contains((*log)[0], "compose version") {
		t.Fatalf("argv = %v", (*log)[0])
	}
	// 缺失时如实回显安装指引
	m2, _ := newMgr(t, true)
	c2 := m2.ComposeCheck()
	if c2.Available || c2.InstallHint == "" || !strings.Contains(c2.InstallHint, "docker-compose-plugin") {
		t.Fatalf("check missing = %+v", c2)
	}
}

func TestComposeAvailable_GatesLifecycle(t *testing.T) {
	m, _ := newMgr(t, true) // daemon 不可达 → compose version 失败 → 引导安装
	if _, err := m.ComposeUp("web", "compose.yml"); err == nil || !strings.Contains(err.Error(), "docker-compose-plugin") {
		t.Fatalf("up without plugin should return install hint, got %v", err)
	}
	if _, err := m.ComposeDown("web", "compose.yml"); err == nil {
		t.Fatal("down should be gated")
	}
	if _, err := m.ComposePs("web", "compose.yml"); err == nil {
		t.Fatal("ps should be gated")
	}
	if _, err := m.ComposeLogs("web", "compose.yml", 100); err == nil {
		t.Fatal("logs should be gated")
	}
}

func TestComposeSaveFilesDelete(t *testing.T) {
	m, _ := newExtMgrExt(t, false)
	body := "services:\n  web:\n    image: nginx:stable\n"
	if err := m.ComposeSave("app.yml", base64.StdEncoding.EncodeToString([]byte(body))); err != nil {
		t.Fatalf("ComposeSave: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(m.ComposeDir, "app.yml"))
	if string(b) != body {
		t.Fatalf("file = %q", b)
	}
	files, err := m.ComposeFiles()
	if err != nil || len(files) != 1 || files[0]["name"] != "app.yml" {
		t.Fatalf("files = %v, %v", files, err)
	}
	if err := m.ComposeDelete("app.yml"); err != nil {
		t.Fatalf("ComposeDelete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.ComposeDir, "app.yml")); !os.IsNotExist(err) {
		t.Fatal("file should be gone")
	}
	// 防御臂：非法名 / 坏 base64 / 空 / 超限 / 删不存在
	if err := m.ComposeSave("../evil.yml", base64.StdEncoding.EncodeToString([]byte("x"))); err == nil {
		t.Fatal("path traversal should fail")
	}
	if err := m.ComposeSave("ok.yml", "not-base64!!"); err == nil {
		t.Fatal("bad base64 should fail")
	}
	if err := m.ComposeSave("ok.yml", base64.StdEncoding.EncodeToString(nil)); err == nil {
		t.Fatal("empty content should fail")
	}
	if err := m.ComposeSave("big.yml", base64.StdEncoding.EncodeToString(make([]byte, composeFileLimit+1))); err == nil {
		t.Fatal("oversize should fail")
	}
	if err := m.ComposeDelete("gone.yml"); err == nil {
		t.Fatal("missing file should fail")
	}
	if err := m.ComposeDelete("-bad"); err == nil {
		t.Fatal("invalid name should fail")
	}
}

func TestComposeLifecycle_Args(t *testing.T) {
	m, log := newExtMgrExt(t, false)
	if _, err := m.ComposeUp("web", "app.yml"); err != nil {
		t.Fatalf("ComposeUp: %v", err)
	}
	// log[0] 是前置检查 compose version，log[1] 才是 up
	if !strings.Contains((*log)[0], "compose version") {
		t.Fatalf("precheck argv = %v", (*log)[0])
	}
	if !strings.Contains((*log)[1], "compose -f "+filepath.Join(m.ComposeDir, "app.yml")+" -p web up -d") {
		t.Fatalf("argv = %v", (*log)[1])
	}
	if _, err := m.ComposeDown("web", "app.yml"); err != nil {
		t.Fatalf("ComposeDown: %v", err)
	}
	if _, err := m.ComposePs("web", "app.yml"); err != nil {
		t.Fatalf("ComposePs: %v", err)
	}
	if _, err := m.ComposeLogs("web", "app.yml", 50); err != nil {
		t.Fatalf("ComposeLogs: %v", err)
	}
	if !strings.Contains((*log)[7], "--tail 50") {
		t.Fatalf("tail argv = %v", (*log)[7])
	}
	// 防御臂：非法 project / file
	if _, err := m.ComposeUp("-bad", "app.yml"); err == nil {
		t.Fatal("invalid project should fail")
	}
	if _, err := m.ComposeUp("web", "../evil.yml"); err == nil {
		t.Fatal("path traversal should fail")
	}
}

// ---- FR-B3-4 建站 ----

func TestSiteMap_WritesMarkerConf(t *testing.T) {
	m, log := newExtMgrExt(t, false)
	if err := m.SiteMap("blog", "blog.example.com, www.example.com", "web", 8080); err != nil {
		t.Fatalf("SiteMap: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(m.SiteConfDir, "blog.conf"))
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	s := string(b)
	if !strings.HasPrefix(s, siteSourceMarker+"\n") {
		t.Fatalf("marker missing: %q", s)
	}
	if !strings.Contains(s, "server_name blog.example.com www.example.com;") {
		t.Fatalf("domains missing: %q", s)
	}
	if !strings.Contains(s, "proxy_pass http://172.18.0.4:8080;") {
		t.Fatalf("proxy target missing: %q", s)
	}
	if !strings.Contains((*log)[0], "inspect -f") {
		t.Fatalf("inspect argv = %v", (*log)[0])
	}
	// 重名拒绝——不吞掉 nginx 站点
	if err := m.SiteMap("blog", "blog.example.com", "web", 8080); err == nil {
		t.Fatal("duplicate site should fail")
	}
}

func TestSiteUnmap_OnlyContainerSites(t *testing.T) {
	m, _ := newExtMgrExt(t, false)
	if err := m.SiteMap("blog", "blog.example.com", "web", 8080); err != nil {
		t.Fatalf("SiteMap: %v", err)
	}
	// nginx 站点（无标记）不可经此删除
	nginx := filepath.Join(m.SiteConfDir, "legacy.conf")
	os.WriteFile(nginx, []byte("server { listen 80; server_name legacy.example.com; }"), 0o644)
	if err := m.SiteUnmap("legacy"); err == nil || !strings.Contains(err.Error(), "not a container site") {
		t.Fatalf("nginx site should be refused, got %v", err)
	}
	if _, err := os.Stat(nginx); err != nil {
		t.Fatal("nginx site must survive")
	}
	if err := m.SiteUnmap("blog"); err != nil {
		t.Fatalf("SiteUnmap: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.SiteConfDir, "blog.conf")); !os.IsNotExist(err) {
		t.Fatal("container site should be gone")
	}
	if err := m.SiteUnmap("blog"); err == nil {
		t.Fatal("missing site should fail")
	}
	if err := m.SiteUnmap("-bad"); err == nil {
		t.Fatal("invalid name should fail")
	}
}

func TestSiteMap_Validation(t *testing.T) {
	m, _ := newExtMgrExt(t, false)
	cases := []struct {
		name, domains, container string
		port                     int
	}{
		{"-bad", "a.com", "web", 80},
		{"ok", "", "web", 80},
		{"ok", "bad domain..com", "web", 80},
		{"ok", "a.com", "-bad", 80},
		{"ok", "a.com", "web", 0},
		{"ok", "a.com", "web", 70000},
	}
	for _, c := range cases {
		if err := m.SiteMap(c.name, c.domains, c.container, c.port); err == nil {
			t.Fatalf("case %+v should fail", c)
		}
	}
	// 容器无网络 IP（inspect 输出为空）→ 拒绝
	m.Run = func(bin string, args []string, stdin string) (string, string, error) { return "  \n", "", nil }
	if err := m.SiteMap("ok", "a.com", "web", 80); err == nil || !strings.Contains(err.Error(), "no docker network IP") {
		t.Fatalf("no-IP case should fail, got %v", err)
	}
}

// ---- Handler 扩展操作 ----

func TestHandlerExtOps(t *testing.T) {
	m, _ := newExtMgrExt(t, false)
	h := Handler(m)
	// 网络
	r, err := h(map[string]any{"op": "network_list"})
	if err != nil || r.ExitCode != 0 {
		t.Fatalf("network_list: %v %v", r, err)
	}
	var nl struct {
		Networks []Network `json:"networks"`
	}
	if err := json.Unmarshal([]byte(r.Output), &nl); err != nil || len(nl.Networks) != 1 {
		t.Fatalf("network_list output = %q %v", r.Output, err)
	}
	if _, err := h(map[string]any{"op": "network_create", "name": "n1", "driver": "bridge", "subnet": "172.28.0.0/16"}); err != nil {
		t.Fatalf("network_create: %v", err)
	}
	if _, err := h(map[string]any{"op": "network_connect", "name": "n1", "container": "web"}); err != nil {
		t.Fatalf("network_connect: %v", err)
	}
	if _, err := h(map[string]any{"op": "network_disconnect", "name": "n1", "container": "web"}); err != nil {
		t.Fatalf("network_disconnect: %v", err)
	}
	if _, err := h(map[string]any{"op": "network_remove", "name": "n1"}); err != nil {
		t.Fatalf("network_remove: %v", err)
	}
	// 卷
	r, err = h(map[string]any{"op": "volume_list"})
	if err != nil || r.ExitCode != 0 {
		t.Fatalf("volume_list: %v %v", r, err)
	}
	if _, err := h(map[string]any{"op": "volume_create", "name": "v1", "driver": "local"}); err != nil {
		t.Fatalf("volume_create: %v", err)
	}
	r, err = h(map[string]any{"op": "volume_usage", "name": "app-data"})
	if err != nil || r.ExitCode != 0 {
		t.Fatalf("volume_usage: %v %v", r, err)
	}
	var u VolumeUsage
	if err := json.Unmarshal([]byte(r.Output), &u); err != nil || u.Name != "app-data" {
		t.Fatalf("volume_usage output = %q", r.Output)
	}
	if _, err := h(map[string]any{"op": "volume_remove", "name": "v1"}); err != nil {
		t.Fatalf("volume_remove: %v", err)
	}
	// 编排
	r, err = h(map[string]any{"op": "compose_check"})
	if err != nil || r.ExitCode != 0 {
		t.Fatalf("compose_check: %v %v", r, err)
	}
	r, err = h(map[string]any{"op": "compose_list"})
	if err != nil || r.ExitCode != 0 {
		t.Fatalf("compose_list: %v %v", r, err)
	}
	if _, err := h(map[string]any{"op": "compose_save", "name": "app.yml", "content_b64": base64.StdEncoding.EncodeToString([]byte("services: {}"))}); err != nil {
		t.Fatalf("compose_save: %v", err)
	}
	r, err = h(map[string]any{"op": "compose_files"})
	if err != nil || r.ExitCode != 0 {
		t.Fatalf("compose_files: %v %v", r, err)
	}
	if _, err := h(map[string]any{"op": "compose_up", "project": "web", "file": "app.yml"}); err != nil {
		t.Fatalf("compose_up: %v", err)
	}
	if _, err := h(map[string]any{"op": "compose_ps", "project": "web", "file": "app.yml"}); err != nil {
		t.Fatalf("compose_ps: %v", err)
	}
	if _, err := h(map[string]any{"op": "compose_logs", "project": "web", "file": "app.yml", "tail": float64(20)}); err != nil {
		t.Fatalf("compose_logs: %v", err)
	}
	if _, err := h(map[string]any{"op": "compose_down", "project": "web", "file": "app.yml"}); err != nil {
		t.Fatalf("compose_down: %v", err)
	}
	if _, err := h(map[string]any{"op": "compose_delete", "name": "app.yml"}); err != nil {
		t.Fatalf("compose_delete: %v", err)
	}
	// 建站
	if _, err := h(map[string]any{"op": "site_map", "name": "blog", "domains": "blog.example.com", "container": "web", "port": float64(8080)}); err != nil {
		t.Fatalf("site_map: %v", err)
	}
	if _, err := h(map[string]any{"op": "site_unmap", "name": "blog"}); err != nil {
		t.Fatalf("site_unmap: %v", err)
	}
	// 失败臂与 unknown op 回落
	if r, err := h(map[string]any{"op": "network_create", "name": "-bad"}); err == nil || r.ExitCode != 1 {
		t.Fatalf("bad create should exit 1: %v %v", r, err)
	}
	if r, err := h(map[string]any{"op": "site_map", "name": "-bad"}); err == nil || r.ExitCode != 1 {
		t.Fatalf("bad site_map should exit 1: %v %v", r, err)
	}
	if r, err := h(map[string]any{"op": "definitely-not-an-op"}); err == nil || r.ExitCode != 2 {
		t.Fatalf("unknown op should still exit 2: %v %v", r, err)
	}
}

func TestHandlerExtOps_FailRunner(t *testing.T) {
	m, _ := newExtMgrExt(t, true)
	h := Handler(m)
	for _, op := range []string{"network_list", "volume_list", "volume_usage", "compose_check", "compose_list", "compose_up"} {
		args := map[string]any{"op": op, "name": "x", "project": "p", "file": "f.yml"}
		r, err := h(args)
		if op == "compose_check" {
			// 前置检查不报错，只如实回显不可用
			if r.ExitCode != 1 {
				t.Fatalf("%s should report unavailable: %v", op, r)
			}
			continue
		}
		if err == nil || r.ExitCode != 1 {
			t.Fatalf("%s should fail on dead daemon: %v %v", op, r, err)
		}
	}
}

func TestExtDirs_EnvFallback(t *testing.T) {
	m, _ := newMgr(t, false)
	t.Setenv("TAOOPS_DATA_DIR", t.TempDir())
	t.Setenv("TAOOPS_CONF_DIR", t.TempDir())
	if !strings.HasSuffix(m.composeDir(), "compose") {
		t.Fatalf("composeDir = %q", m.composeDir())
	}
	if m.siteConfDir() != os.Getenv("TAOOPS_CONF_DIR") {
		t.Fatalf("siteConfDir = %q", m.siteConfDir())
	}
	// 字段优先于环境变量
	m.ComposeDir = "/custom/compose"
	m.SiteConfDir = "/custom/conf"
	if m.composeDir() != "/custom/compose" || m.siteConfDir() != "/custom/conf" {
		t.Fatal("field override lost")
	}
	// 无环境变量时的生产默认
	os.Unsetenv("TAOOPS_DATA_DIR")
	os.Unsetenv("TAOOPS_CONF_DIR")
	m.ComposeDir = ""
	m.SiteConfDir = ""
	if m.composeDir() != "/var/lib/taoops/compose" || m.siteConfDir() != "/var/lib/taoops/conf" {
		t.Fatalf("defaults = %q %q", m.composeDir(), m.siteConfDir())
	}
}

// ---- 可达臂补测：失败臂 / 解析臂 / 边界钳制 ----

func TestExtFailRunner_ErrorArms(t *testing.T) {
	m, _ := newExtMgrExt(t, true)
	// 网络写操作失败臂
	if err := m.NetworkCreate("n1", "bridge", ""); err == nil {
		t.Fatal("NetworkCreate err arm")
	}
	if err := m.NetworkRemove("n1"); err == nil {
		t.Fatal("NetworkRemove err arm")
	}
	if err := m.NetworkConnect("n1", "web"); err == nil {
		t.Fatal("NetworkConnect err arm")
	}
	if err := m.NetworkDisconnect("n1", "web"); err == nil {
		t.Fatal("NetworkDisconnect err arm")
	}
	// 卷写操作失败臂
	if err := m.VolumeCreate("v1", ""); err == nil {
		t.Fatal("VolumeCreate err arm")
	}
	if err := m.VolumeRemove("v1"); err == nil {
		t.Fatal("VolumeRemove err arm")
	}
	// 建站 inspect 失败臂
	if err := m.SiteMap("s1", "a.com", "web", 80); err == nil {
		t.Fatal("SiteMap inspect err arm")
	}
}

func TestExtListParsing_BlankLinesAndBadJSON(t *testing.T) {
	log := &[]string{}
	m := &Manager{
		Run: func(bin string, args []string, stdin string) (string, string, error) {
			*log = append(*log, bin)
			return "\nnot-json\n\n", "", nil
		},
		Socket:    DefaultSocket,
		AuditPath: filepath.Join(t.TempDir(), "audit.jsonl"),
		Now:       func() time.Time { return time.Unix(0, 0) },
	}
	if _, err := m.NetworkList(); err == nil || !strings.Contains(err.Error(), "parse network row") {
		t.Fatalf("NetworkList bad row: %v", err)
	}
	if _, err := m.VolumeList(); err == nil || !strings.Contains(err.Error(), "parse volume row") {
		t.Fatalf("VolumeList bad row: %v", err)
	}
	// 空行被跳过、合法行正常解析（空行 continue 臂）
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		*log = append(*log, bin)
		return "\n" + `{"Name":"n","Driver":"d","Scope":"s"}` + "\n\n" + `{"Name":"n2","Driver":"d2","Scope":"s2"}` + "\n", "", nil
	}
	nl, err := m.NetworkList()
	if err != nil || len(nl) != 2 || nl[1].Name != "n2" {
		t.Fatalf("NetworkList blank-line skip: %v %v", nl, err)
	}
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		*log = append(*log, bin)
		return `{"Name":"v","Driver":"local"}` + "\n\n" + `{"Name":"v2","Driver":"local"}` + "\n", "", nil
	}
	vl, err := m.VolumeList()
	if err != nil || len(vl) != 2 || vl[1].Name != "v2" {
		t.Fatalf("VolumeList blank-line skip: %v %v", vl, err)
	}
	// volume inspect 坏 JSON
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		*log = append(*log, bin)
		return "{broken", "", nil
	}
	if _, err := m.VolumeUsage("v"); err == nil || !strings.Contains(err.Error(), "parse volume inspect") {
		t.Fatalf("VolumeUsage bad json: %v", err)
	}
}

func TestComposeFiles_MissingDirAndSort(t *testing.T) {
	m, _ := newExtMgrExt(t, false)
	// 目录不存在 → 空列表（IsNotExist 臂）
	files, err := m.ComposeFiles()
	if err != nil || len(files) != 0 {
		t.Fatalf("missing dir: %v %v", files, err)
	}
	// 两个文件 → 排序臂；子目录被跳过（IsDir 臂）
	os.MkdirAll(m.ComposeDir, 0o755)
	os.WriteFile(filepath.Join(m.ComposeDir, "b.yml"), []byte("b"), 0o644)
	os.WriteFile(filepath.Join(m.ComposeDir, "a.yml"), []byte("a"), 0o644)
	os.Mkdir(filepath.Join(m.ComposeDir, "subdir"), 0o755)
	files, err = m.ComposeFiles()
	if err != nil || len(files) != 2 || files[0]["name"] != "a.yml" || files[1]["name"] != "b.yml" {
		t.Fatalf("sorted files: %v %v", files, err)
	}
}

func TestComposeDelete_DirectoryRefused(t *testing.T) {
	m, _ := newExtMgrExt(t, false)
	os.MkdirAll(filepath.Join(m.ComposeDir, "sub"), 0o755)
	os.WriteFile(filepath.Join(m.ComposeDir, "sub", "x"), []byte("x"), 0o644)
	if err := m.ComposeDelete("sub"); err == nil {
		t.Fatal("deleting a directory should fail")
	}
}

func TestComposeDownPsPathValidation_LogsTailClamp(t *testing.T) {
	m, _ := newExtMgrExt(t, false)
	if _, err := m.ComposeDown("-bad", "f.yml"); err == nil {
		t.Fatal("down invalid project should fail")
	}
	if _, err := m.ComposePs("p", "../evil.yml"); err == nil {
		t.Fatal("ps invalid file should fail")
	}
	if _, err := m.ComposeLogs("p", "../evil.yml", 10); err == nil {
		t.Fatal("logs invalid file should fail")
	}
	// tail 钳制臂：0 → 100，20000 → 10000
	var got []string
	m.Run = func(bin string, args []string, stdin string) (string, string, error) {
		got = append(got, strings.Join(args, " "))
		return "", "", nil
	}
	if _, err := m.ComposeLogs("p", "f.yml", 0); err != nil {
		t.Fatalf("logs tail0: %v", err)
	}
	if !strings.Contains(got[len(got)-1], "--tail 100") {
		t.Fatalf("tail0 argv = %v", got[len(got)-1])
	}
	if _, err := m.ComposeLogs("p", "f.yml", 20000); err != nil {
		t.Fatalf("logs tail-max: %v", err)
	}
	if !strings.Contains(got[len(got)-1], "--tail 10000") {
		t.Fatalf("tail-max argv = %v", got[len(got)-1])
	}
}

func TestSiteMap_EmptyDomainFields_AndConfDirErrors(t *testing.T) {
	m, _ := newExtMgrExt(t, false)
	// 连续分隔符产生空字段 → continue 臂；仍能成功
	if err := m.SiteMap("s1", "a.com,,b.com", "web", 80); err != nil {
		t.Fatalf("empty domain fields: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(m.SiteConfDir, "s1.conf"))
	if !strings.Contains(string(b), "server_name a.com b.com;") {
		t.Fatalf("conf = %q", b)
	}
	// SiteConfDir 指向普通文件 → MkdirAll 失败臂
	fileDir := filepath.Join(t.TempDir(), "not-a-dir")
	os.WriteFile(fileDir, []byte("x"), 0o644)
	m.SiteConfDir = fileDir
	if err := m.SiteMap("s2", "a.com", "web", 80); err == nil {
		t.Fatal("mkdir err arm should fire")
	}
	// ComposeDir 指向普通文件 → MkdirAll 失败臂
	m.ComposeDir = fileDir
	if err := m.ComposeSave("f.yml", base64.StdEncoding.EncodeToString([]byte("x"))); err == nil {
		t.Fatal("compose mkdir err arm should fire")
	}
}

func TestHandlerExt_FailArms(t *testing.T) {
	m, _ := newExtMgrExt(t, true)
	h := Handler(m)
	for _, op := range []string{"network_remove", "network_connect", "network_disconnect", "volume_create", "volume_remove", "compose_delete", "site_unmap"} {
		args := map[string]any{"op": op, "name": "x", "container": "c", "content_b64": "aGk="}
		if r, err := h(args); err == nil || r.ExitCode != 1 {
			t.Fatalf("%s should fail on dead daemon: %v %v", op, r, err)
		}
	}
	// compose_save 不触 daemon：坏 base64 走错误臂
	if r, err := h(map[string]any{"op": "compose_save", "name": "x.yml", "content_b64": "!!"}); err == nil || r.ExitCode != 1 {
		t.Fatalf("compose_save bad payload should fail: %v %v", r, err)
	}
	// site_map 失败臂（inspect 失败）
	if r, err := h(map[string]any{"op": "site_map", "name": "s", "domains": "a.com", "container": "c", "port": float64(80)}); err == nil || r.ExitCode != 1 {
		t.Fatalf("site_map should fail: %v %v", r, err)
	}
	// compose_check 不可用时 Output 携带安装指引
	r, _ := h(map[string]any{"op": "compose_check"})
	var c ComposeCheckResult
	if json.Unmarshal([]byte(r.Output), &c) != nil || c.Available || c.InstallHint == "" {
		t.Fatalf("compose_check unavailable payload: %q", r.Output)
	}
}
