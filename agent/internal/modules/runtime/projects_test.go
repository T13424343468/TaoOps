package runtime

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func validProject() Project {
	return Project{ID: "web1", Name: "官网", Kind: "node", StartCmd: "node,server.js",
		WorkDir: "", Port: 0, Autostart: false}
}

func TestLoadProjects_EmptyWhenMissing(t *testing.T) {
	s := newTestStore(t)
	projects, err := s.LoadProjects()
	if err != nil || projects != nil {
		t.Fatalf("empty load: %+v err=%v", projects, err)
	}
}

func TestSetProject_CreateUpdateKeepsCreatedAt(t *testing.T) {
	s := newTestStore(t)
	p := validProject()
	if err := s.SetProject(p); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, _ := s.LoadProjects()
	if len(got) != 1 || got[0].ID != "web1" || got[0].CreatedAt == "" {
		t.Fatalf("create round-trip: %+v", got)
	}
	first := got[0].CreatedAt

	p.Name = "改名"
	if err := s.SetProject(p); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, _ = s.LoadProjects()
	if len(got) != 1 || got[0].Name != "改名" {
		t.Fatalf("update should replace in place: %+v", got)
	}
	if got[0].CreatedAt != first {
		t.Fatalf("CreatedAt must be preserved: %s != %s", got[0].CreatedAt, first)
	}
}

func TestValidateProject_Branches(t *testing.T) {
	cases := []struct {
		name  string
		mut   func(*Project)
		valid bool
	}{
		{"empty id", func(p *Project) { p.ID = "" }, false},
		{"bad id chars", func(p *Project) { p.ID = "../evil" }, false},
		{"unknown kind", func(p *Project) { p.Kind = "rust" }, false},
		{"empty cmd", func(p *Project) { p.StartCmd = "" }, false},
		{"missing workdir", func(p *Project) { p.WorkDir = "/nonexistent-dir-xyz" }, false},
		{"port negative", func(p *Project) { p.Port = -1 }, false},
		{"port overflow", func(p *Project) { p.Port = 65536 }, false},
		{"ok", func(p *Project) {}, true},
	}
	for _, tc := range cases {
		p := validProject()
		tc.mut(&p)
		err := validateProject(&p)
		if tc.valid != (err == nil) {
			t.Fatalf("%s: err=%v want valid=%v", tc.name, err, tc.valid)
		}
	}
}

func TestValidateProject_WorkDirMustBeDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := validProject()
	p.WorkDir = file
	if err := validateProject(&p); err == nil {
		t.Fatal("file as workdir must be rejected")
	}
	p.WorkDir = dir
	if err := validateProject(&p); err != nil {
		t.Fatalf("real dir rejected: %v", err)
	}
}

func TestStartProject_MissingAndSpawnFailure(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.StartProject("ghost"); err == nil {
		t.Fatal("missing project must error")
	}
	if err := s.SetProject(validProject()); err != nil {
		t.Fatal(err)
	}
	s.Spawn = func(argv []string) error { return errFakeSpawn }
	st, err := s.StartProject("web1")
	if err == nil || st.Detail == "" {
		t.Fatalf("spawn failure must surface: %+v err=%v", st, err)
	}
}

var errFakeSpawn = &fakeSpawnError{}

type fakeSpawnError struct{}

func (*fakeSpawnError) Error() string { return "spawn boom" }

func TestStartProject_SpawnAndAutostartRule(t *testing.T) {
	s := newTestStore(t)
	var spawned [][]string
	s.Spawn = func(argv []string) error { spawned = append(spawned, argv); return nil }

	p := validProject()
	p.Autostart = true
	if err := s.SetProject(p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartProject("web1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if len(spawned) != 1 || spawned[0][0] != "node" || spawned[0][1] != "server.js" {
		t.Fatalf("spawn argv mismatch: %v", spawned)
	}
	rule, err := s.findRule("project-web1")
	if err != nil || !rule.Enabled || rule.Match != "node server.js" || rule.RestartCmd != p.StartCmd {
		t.Fatalf("autostart guard rule mismatch: %+v err=%v", rule, err)
	}
}

func TestStopProject_DisablesRuleAndKills(t *testing.T) {
	s := newTestStore(t)
	p := validProject()
	p.Autostart = true
	if err := s.SetProject(p); err != nil {
		t.Fatal(err)
	}
	s.Spawn = func(argv []string) error { return nil }
	if _, err := s.StartProject("web1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StopProject("web1"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	rule, err := s.findRule("project-web1")
	if err != nil || rule.Enabled {
		t.Fatalf("rule must be disabled after stop: %+v err=%v", rule, err)
	}
}

func TestStopProject_Missing(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.StopProject("ghost"); err == nil {
		t.Fatal("missing project must error")
	}
}

func TestStatusProject_RunningAndPort(t *testing.T) {
	s := newTestStore(t)
	p := validProject()
	p.Port = 0
	if err := s.SetProject(p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StatusProject("web1"); err != nil {
		t.Fatalf("status: %v", err)
	}

	// Fake proc: one matching pid with cmdline containing the head binary.
	pid := 4242
	procDir := filepath.Join(s.ProcDir, strconv.Itoa(pid))
	if err := os.MkdirAll(procDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(procDir, "cmdline"), []byte("node\x00server.js\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := s.StatusProject("web1")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Running || len(st.Pids) != 1 || st.Pids[0] != pid {
		t.Fatalf("running status mismatch: %+v", st)
	}

	// Port probe: open listener reports reachable.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	_ = port
	p2 := validProject()
	p2.ID = "web2"
	p2.Port = ln.Addr().(*net.TCPAddr).Port
	if err := s.SetProject(p2); err != nil {
		t.Fatal(err)
	}
	st2, err := s.StatusProject("web2")
	if err != nil || !st2.PortOpen {
		t.Fatalf("open port must be reachable: %+v err=%v", st2, err)
	}

	// Closed port reports unreachable.
	p3 := validProject()
	p3.ID = "web3"
	p3.Port = 1 // nothing listens on port 1 in sandbox
	if err := s.SetProject(p3); err != nil {
		t.Fatal(err)
	}
	st3, err := s.StatusProject("web3")
	if err != nil || st3.PortOpen {
		t.Fatalf("closed port must be unreachable: %+v err=%v", st3, err)
	}
}

func TestStatusProject_Missing(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.StatusProject("ghost"); err == nil {
		t.Fatal("missing project must error")
	}
}

func TestEnableAutostart_TogglesRule(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetProject(validProject()); err != nil {
		t.Fatal(err)
	}
	if err := s.EnableAutostart("web1", true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	rule, err := s.findRule("project-web1")
	if err != nil || !rule.Enabled {
		t.Fatalf("enable must create active rule: %+v err=%v", rule, err)
	}
	if err := s.EnableAutostart("web1", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	rule, err = s.findRule("project-web1")
	if err != nil || rule.Enabled {
		t.Fatalf("disable must deactivate rule: %+v err=%v", rule, err)
	}
	if err := s.EnableAutostart("ghost", true); err == nil {
		t.Fatal("missing project must error")
	}
}

func TestAutostartManifest_FiltersAndSorts(t *testing.T) {
	s := newTestStore(t)
	a := validProject()
	a.Autostart = true
	b := validProject()
	b.ID = "aaa0"
	b.Autostart = true
	c := validProject()
	c.ID = "zzz9"
	for _, p := range []Project{a, b, c} {
		if err := s.SetProject(p); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.AutostartManifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "aaa0" || got[1].ID != "web1" {
		t.Fatalf("manifest filter/sort mismatch: %+v", got)
	}
}

func TestDeleteProject_RemovesAndStops(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetProject(validProject()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteProject("ghost"); err == nil {
		t.Fatal("missing delete must error")
	}
	if _, err := s.DeleteProject("web1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	projects, _ := s.LoadProjects()
	if len(projects) != 0 {
		t.Fatalf("delete must remove: %+v", projects)
	}
}

func TestProjectHandler_Ops(t *testing.T) {
	s := newTestStore(t)
	h := ProjectHandler(s)

	// create
	res, err := h(map[string]any{"op": "project_create", "id": "web1", "name": "官网",
		"kind": "node", "start_cmd": "node,server.js", "port": "3000", "autostart": "true"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("create: %+v err=%v", res, err)
	}
	// create validation failure
	if _, err := h(map[string]any{"op": "project_create", "id": "bad", "kind": "rust",
		"start_cmd": "x"}); err == nil {
		t.Fatal("invalid kind must error")
	}
	// start
	res, err = h(map[string]any{"op": "project_start", "id": "web1"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("start: %+v err=%v", res, err)
	}
	var st ProjectStatus
	if err := json.Unmarshal([]byte(res.Output), &st); err != nil || st.ID != "web1" {
		t.Fatalf("start payload: %s err=%v", res.Output, err)
	}
	// start missing
	if _, err := h(map[string]any{"op": "project_start", "id": "ghost"}); err == nil {
		t.Fatal("start missing must error")
	}
	// status
	res, err = h(map[string]any{"op": "project_status", "id": "web1"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("status: %+v err=%v", res, err)
	}
	// enable
	res, err = h(map[string]any{"op": "project_enable", "id": "web1", "enable": "false"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("enable: %+v err=%v", res, err)
	}
	// stop
	res, err = h(map[string]any{"op": "project_stop", "id": "web1"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("stop: %+v err=%v", res, err)
	}
	// stop missing
	if _, err := h(map[string]any{"op": "project_stop", "id": "ghost"}); err == nil {
		t.Fatal("stop missing must error")
	}
	// autostart manifest
	res, err = h(map[string]any{"op": "project_autostart"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("autostart: %+v err=%v", res, err)
	}
	// list
	res, err = h(map[string]any{"op": "project_list"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("list: %+v err=%v", res, err)
	}
	var lst struct {
		Projects []Project `json:"projects"`
	}
	if err := json.Unmarshal([]byte(res.Output), &lst); err != nil || len(lst.Projects) != 1 {
		t.Fatalf("list payload: %s err=%v", res.Output, err)
	}
	// delete
	res, err = h(map[string]any{"op": "project_delete", "id": "web1"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("delete: %+v err=%v", res, err)
	}
	// delete missing
	if _, err := h(map[string]any{"op": "project_delete", "id": "ghost"}); err == nil {
		t.Fatal("delete missing must error")
	}
	// unknown op
	if _, err := h(map[string]any{"op": "project_fly"}); err == nil {
		t.Fatal("unknown op must error")
	}
}

func TestCheck_ProjectRuleRespawnsViaSpawnDir(t *testing.T) {
	s := newTestStore(t)
	workDir := t.TempDir()
	// SpawnDir 记录调用；规则带 WorkDir 时 Check 必须走 SpawnDir。
	var dirUsed string
	s.SpawnDir = func(argv []string, dir string) error { dirUsed = dir; return nil }
	if err := s.upsertRule(GuardRule{ID: "proj", Name: "p", Match: "no-such-proc",
		MatchMode: "cmdline", RestartCmd: "sleep,1", Enabled: true, WorkDir: workDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Check(); err != nil {
		t.Fatal(err)
	}
	if dirUsed != workDir {
		t.Fatalf("Check must spawn in rule WorkDir: %q", dirUsed)
	}
}

func TestPortReachable_ClosedPort(t *testing.T) {
	if portReachable(1) {
		t.Fatal("port 1 must be unreachable in sandbox")
	}
}

// --- branch-completion tests (WP18) ---

// corruptProjectsStore writes invalid projects.json so LoadProjects fails.
func corruptProjectsStore(t *testing.T) *GuardStore {
	t.Helper()
	s := newTestStore(t)
	if err := os.MkdirAll(filepath.Join(s.DataDir, "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.projectsPath(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLoadProjects_ReadError(t *testing.T) {
	s := newTestStore(t)
	// runtime path is a file: reading projects.json under it fails with
	// an error that is not NotExist.
	if err := os.MkdirAll(s.DataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.DataDir, "runtime"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadProjects(); err == nil || os.IsNotExist(err) {
		t.Fatalf("read error must surface: %v", err)
	}
}

func TestLoadProjects_Corrupt(t *testing.T) {
	s := corruptProjectsStore(t)
	if _, err := s.LoadProjects(); err == nil {
		t.Fatal("corrupt projects.json must error")
	}
}

func TestSaveProjects_MkdirAllError(t *testing.T) {
	s := newTestStore(t)
	if err := os.MkdirAll(s.DataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.DataDir, "runtime"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetProject(validProject()); err == nil {
		t.Fatal("MkdirAll failure must surface")
	}
}

func TestSaveProjects_WriteFileError(t *testing.T) {
	s := newTestStore(t)
	if err := os.MkdirAll(filepath.Join(s.DataDir, "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.projectsPath()+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.SetProject(validProject()); err == nil {
		t.Fatal("WriteFile failure must surface")
	}
}

func TestSaveProjects_RenameError(t *testing.T) {
	s := newTestStore(t)
	if err := os.MkdirAll(filepath.Join(s.DataDir, "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.projectsPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.SetProject(validProject()); err == nil {
		t.Fatal("Rename failure must surface")
	}
}

func TestValidateProject_EmptyArgv(t *testing.T) {
	p := validProject()
	p.StartCmd = ","
	if err := validateProject(&p); err == nil {
		t.Fatal("argv-less start command must be rejected")
	}
}

func TestSetProject_LoadError(t *testing.T) {
	s := corruptProjectsStore(t)
	if err := s.SetProject(validProject()); err == nil {
		t.Fatal("load failure must surface")
	}
}

func TestDeleteProject_LoadError(t *testing.T) {
	s := corruptProjectsStore(t)
	if _, err := s.DeleteProject("web1"); err == nil {
		t.Fatal("load failure must surface")
	}
}

// injectRawProject writes projects.json directly, bypassing validation.
func injectRawProject(t *testing.T, s *GuardStore, p Project) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.projectsPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal([]Project{p})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.projectsPath(), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStartProject_EmptyArgv(t *testing.T) {
	s := newTestStore(t)
	injectRawProject(t, s, Project{ID: "bad", Kind: "node", StartCmd: ","})
	if _, err := s.StartProject("bad"); err == nil {
		t.Fatal("argv-less start must error")
	}
}

func TestEnableAutostart_Branches(t *testing.T) {
	// load error
	s := corruptProjectsStore(t)
	if err := s.EnableAutostart("web1", true); err == nil {
		t.Fatal("load failure must surface")
	}
	// empty argv (raw injected project)
	s2 := newTestStore(t)
	injectRawProject(t, s2, Project{ID: "bad", Kind: "node", StartCmd: ","})
	if err := s2.EnableAutostart("bad", true); err == nil {
		t.Fatal("argv-less enable must error")
	}
	// disable without existing rule → nil
	s3 := newTestStore(t)
	if err := s3.SetProject(validProject()); err != nil {
		t.Fatal(err)
	}
	if err := s3.EnableAutostart("web1", false); err != nil {
		t.Fatalf("disable without rule must be nil: %v", err)
	}
}

func TestAutostartManifest_LoadError(t *testing.T) {
	s := corruptProjectsStore(t)
	if _, err := s.AutostartManifest(); err == nil {
		t.Fatal("load failure must surface")
	}
}

func TestUpsertRuleAndFindRule_LoadError(t *testing.T) {
	s := newTestStore(t)
	if err := os.MkdirAll(filepath.Join(s.DataDir, "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.DataDir, "runtime", "guards.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.upsertRule(GuardRule{ID: "r1", Name: "n", Match: "m", MatchMode: "name", RestartCmd: "sleep,1"}); err == nil {
		t.Fatal("upsert load failure must surface")
	}
	if _, err := s.findRule("r1"); err == nil {
		t.Fatal("findRule load failure must surface")
	}
	if _, err := s.findRule("nope"); err == nil {
		t.Fatal("findRule miss must error")
	}
}

func TestProbeProject_Branches(t *testing.T) {
	// empty argv → no pids
	s := newTestStore(t)
	injectRawProject(t, s, Project{ID: "bad", Kind: "node", StartCmd: ","})
	st, err := s.StatusProject("bad")
	if err != nil || st.Running {
		t.Fatalf("empty argv must report not running: %+v err=%v", st, err)
	}

	// ReadDir error (ProcDir missing)
	s2 := newTestStore(t)
	if err := s2.SetProject(validProject()); err != nil {
		t.Fatal(err)
	}
	s2.ProcDir = filepath.Join(s2.ProcDir, "missing")
	if _, err := s2.StatusProject("web1"); err != nil {
		t.Fatalf("ReadDir failure degrades to not running: %v", err)
	}

	// fake proc: non-numeric entry, pid dir without cmdline, cwd match/mismatch
	s3 := newTestStore(t)
	workDir := t.TempDir()
	other := t.TempDir()
	p := validProject()
	p.WorkDir = workDir
	if err := s3.SetProject(p); err != nil {
		t.Fatal(err)
	}
	procDir := s3.ProcDir
	if err := os.MkdirAll(procDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(procDir, "notapid"), 0o755); err != nil {
		t.Fatal(err)
	}
	// non-dir entry must be skipped
	if err := os.WriteFile(filepath.Join(procDir, "plain.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(procDir, "5151") // no cmdline file
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	// cmdline matches but no cwd link: Readlink fails → excluded
	noCwd := filepath.Join(procDir, "4444")
	if err := os.MkdirAll(noCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(noCwd, "cmdline"), []byte("node\x00server.js\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	match := filepath.Join(procDir, "4242")
	if err := os.MkdirAll(match, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(match, "cmdline"), []byte("node\x00server.js\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(workDir, filepath.Join(match, "cwd")); err != nil {
		t.Fatal(err)
	}
	mismatch := filepath.Join(procDir, "4343")
	if err := os.MkdirAll(mismatch, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mismatch, "cmdline"), []byte("node\x00server.js\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(mismatch, "cwd")); err != nil {
		t.Fatal(err)
	}
	st3, err := s3.StatusProject("web1")
	if err != nil {
		t.Fatal(err)
	}
	if len(st3.Pids) != 1 || st3.Pids[0] != 4242 {
		t.Fatalf("only cwd-matching pid must be reported: %+v", st3)
	}
}

func TestStopProject_KillsFakePids(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetProject(validProject()); err != nil {
		t.Fatal(err)
	}
	procDir := filepath.Join(s.ProcDir, "4242")
	if err := os.MkdirAll(procDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(procDir, "cmdline"), []byte("node\x00server.js\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := s.StopProject("web1")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Pids) != 1 || st.Pids[0] != 4242 || st.Running {
		t.Fatalf("stop must report killed pids: %+v", st)
	}
}
