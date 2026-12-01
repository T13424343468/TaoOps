package s3mount

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taoops/agent/internal/modules/registry"
)

func newTestMgr(files map[string]string) (*Manager, *[]string) {
	var calls []string
	m := &Manager{
		Run: func(bin string, args []string) (string, string, error) {
			calls = append(calls, bin+" "+strings.Join(args, " "))
			if bin == "goofys" && args[0] == "--version" {
				return "goofys v0.24", "", nil
			}
			if bin == "s3fs" && args[0] == "--version" {
				return "", "", errors.New("not installed")
			}
			return "ok", "", nil
		},
		DataDir: files["datadir"],
		Fuse:    func() bool { return files["fuse"] == "1" },
	}
	return m, &calls
}

func TestAddAndList(t *testing.T) {
	dir := t.TempDir()
	m, _ := newTestMgr(map[string]string{"datadir": dir})
	mt, err := m.Add("media", "/mnt/media", "my-bucket", 3, "")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if mt.ID != 1 || mt.Tool != "auto" || mt.TargetRefID != 3 {
		t.Fatalf("mount wrong: %+v", mt)
	}
	list, err := m.List()
	if err != nil || len(list) != 1 || list[0].Name != "media" {
		t.Fatalf("list: %v %+v", err, list)
	}
	// Duplicate mount point refused.
	if _, err := m.Add("other", "/mnt/media", "b2", 3, ""); err == nil {
		t.Fatal("duplicate mount point must be refused")
	}
	// Credentials never persisted: file must not contain AK/SK-looking data.
	raw, _ := os.ReadFile(filepath.Join(dir, "s3mount", "mounts.json"))
	if strings.Contains(string(raw), "access_key") || strings.Contains(string(raw), "secret") {
		t.Fatal("credentials must not be persisted")
	}
}

func TestAddValidation(t *testing.T) {
	m, _ := newTestMgr(map[string]string{"datadir": t.TempDir()})
	cases := []struct {
		name, mp, bucket string
		ref              int
		tool             string
	}{
		{"", "/mnt/x", "b", 1, ""},              // empty name
		{"n;rm", "/mnt/x", "b", 1, ""},          // shell metachar in name
		{"n", "mnt/x", "b", 1, ""},              // relative path
		{"n", "/mnt/x;rm", "b", 1, ""},          // metachar in mount point
		{"n", "/mnt/x", "b;rm", 1, ""},          // metachar in bucket
		{"n", "/mnt/x", "", 1, ""},              // empty bucket
		{"n", "/mnt/x", "b", 0, ""},             // zero ref
		{"n", "/mnt/x", "b", -1, ""},            // negative ref
		{"n", "/mnt/x", "b", 1, "curlfs"},       // unknown tool
		{"n", "/a/../etc/x", "b", 1, ""},        // traversal
	}
	for i, c := range cases {
		if _, err := m.Add(c.name, c.mp, c.bucket, c.ref, c.tool); err == nil {
			t.Fatalf("case %d must fail: %+v", i, c)
		}
	}
}

func TestRemoveAndMissing(t *testing.T) {
	m, _ := newTestMgr(map[string]string{"datadir": t.TempDir()})
	if err := m.Remove(9); err == nil {
		t.Fatal("remove missing must fail")
	}
	if _, err := m.Add("n", "/mnt/x", "b", 1, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(1); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := m.Remove(1); err == nil {
		t.Fatal("second remove must fail")
	}
}

func TestMountOpRestrictedWithoutFuse(t *testing.T) {
	m, calls := newTestMgr(map[string]string{"datadir": t.TempDir(), "fuse": "0"})
	_, _ = m.Add("n", "/mnt/x", "b", 1, "")
	if err := m.MountOp(1, "AK", "SK", ""); err == nil || !strings.Contains(err.Error(), "restricted") {
		t.Fatalf("want restricted error, got %v", err)
	}
	if len(*calls) != 0 {
		t.Fatal("no command must run without fuse")
	}
}

func TestMountOpBuildsGoofysCmd(t *testing.T) {
	m, calls := newTestMgr(map[string]string{"datadir": t.TempDir(), "fuse": "1"})
	_, _ = m.Add("n", "/mnt/x", "my-bucket", 1, "goofys") // explicit tool: no --version probe
	if err := m.MountOp(1, "AKIA", "SECRET", ""); err != nil {
		t.Fatalf("mount: %v", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("want 1 mount call, got %v", *calls)
	}
	got := (*calls)[0]
	if !strings.HasPrefix(got, "goofys --dir-mode 0755") || !strings.Contains(got, "my-bucket /mnt/x") {
		t.Fatalf("goofys cmd wrong: %s", got)
	}
	// Credentials must not appear in the command line for goofys.
	if strings.Contains(got, "AKIA") || strings.Contains(got, "SECRET") {
		t.Fatal("credentials leaked into command")
	}
}

func TestMountOpMissingTool(t *testing.T) {
	m, _ := newTestMgr(map[string]string{"datadir": t.TempDir(), "fuse": "1"})
	m.Run = func(bin string, args []string) (string, string, error) {
		return "", "", errors.New("not found")
	}
	_, _ = m.Add("n", "/mnt/x", "b", 1, "")
	if err := m.MountOp(1, "", "", ""); err == nil || !strings.Contains(err.Error(), "no FUSE tool") {
		t.Fatalf("want no-tool error, got %v", err)
	}
}

func TestMountOpS3fsPasswdFile(t *testing.T) {
	dir := t.TempDir()
	m, calls := newTestMgr(map[string]string{"datadir": dir, "fuse": "1"})
	m.Run = func(bin string, args []string) (string, string, error) {
		if bin == "s3fs" && args[0] == "--version" {
			return "s3fs 1.94", "", nil
		}
		*calls = append(*calls, bin+" "+strings.Join(args, " "))
		return "ok", "", nil
	}
	_, _ = m.Add("n", "/mnt/x", "b", 1, "s3fs")
	if err := m.MountOp(1, "AKIA", "SECRET", ""); err != nil {
		t.Fatalf("mount: %v", err)
	}
	got := (*calls)[0]
	if !strings.Contains(got, "passwd_file=") {
		t.Fatalf("s3fs must use passwd_file: %s", got)
	}
	if strings.Contains(got, "AKIA") || strings.Contains(got, "SECRET") {
		t.Fatal("credentials leaked into s3fs command line")
	}
	// passwd file must be cleaned up after mount.
	matches, _ := filepath.Glob(filepath.Join(dir, "s3mount", ".pw-*"))
	if len(matches) != 0 {
		t.Fatalf("passwd file not cleaned: %v", matches)
	}
}

func TestMountOpMountPointCreateFailure(t *testing.T) {
	m, _ := newTestMgr(map[string]string{"datadir": t.TempDir(), "fuse": "1"})
	_, _ = m.Add("n", "/proc/definitely/not/writable/x", "b", 1, "")
	if err := m.MountOp(1, "", "", ""); err == nil || !strings.Contains(err.Error(), "create mount point") {
		t.Fatalf("want mkdir failure, got %v", err)
	}
}

func TestUmountOpFallbackChain(t *testing.T) {
	m, calls := newTestMgr(map[string]string{"datadir": t.TempDir()})
	_, _ = m.Add("n", "/mnt/x", "b", 1, "")
	// fusermount3 fails, fusermount fails, umount -l succeeds.
	m.Run = func(bin string, args []string) (string, string, error) {
		if bin == "umount" {
			*calls = append(*calls, bin)
			return "ok", "", nil
		}
		return "", "no such command", errors.New("fail")
	}
	if err := m.UmountOp(1); err != nil {
		t.Fatalf("umount fallback: %v", err)
	}
	if len(*calls) != 1 || (*calls)[0] != "umount" {
		t.Fatalf("fallback chain wrong: %v", *calls)
	}
	// All three fail → error.
	m.Run = func(bin string, args []string) (string, string, error) {
		return "", "err", errors.New("fail")
	}
	if err := m.UmountOp(1); err == nil {
		t.Fatal("all-fail umount must error")
	}
}

func TestStatus(t *testing.T) {
	m, _ := newTestMgr(map[string]string{"datadir": t.TempDir(), "fuse": "0"})
	_, _ = m.Add("n", "/mnt/x", "b", 1, "")
	st, err := m.Status(1)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st["fuse_available"] != false || st["rw_probe"] != "restricted" {
		t.Fatalf("status wrong: %v", st)
	}
	if _, err := m.Status(99); err == nil {
		t.Fatal("status missing must fail")
	}
}

func TestHandlerOps(t *testing.T) {
	m, _ := newTestMgr(map[string]string{"datadir": t.TempDir()})
	h := Handler(m)
	res, err := h(map[string]any{"op": "add", "name": "n", "mount_point": "/mnt/x", "bucket": "b", "target_ref_id": float64(1)})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("add: %v %v", res, err)
	}
	res, err = h(map[string]any{"op": "list"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("list: %v %v", res, err)
	}
	res, err = h(map[string]any{"op": "status", "id": float64(1)})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("status: %v %v", res, err)
	}
	res, err = h(map[string]any{"op": "mount", "id": float64(1), "access_key": "a", "secret_key": "s"})
	if err == nil || res.ExitCode != 1 { // fuse=0 in test mgr → restricted
		t.Fatalf("mount must fail restricted: %v %v", res, err)
	}
	res, err = h(map[string]any{"op": "umount", "id": float64(1)})
	if err != nil && res.ExitCode != 0 && res.ExitCode != 1 {
		t.Fatalf("umount: %v %v", res, err)
	}
	res, err = h(map[string]any{"op": "remove", "id": float64(1)})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("remove: %v %v", res, err)
	}
	res, err = h(map[string]any{"op": "bogus"})
	if err == nil || res.ExitCode != 2 {
		t.Fatal("unknown op must exit 2")
	}
}

func TestRegister(t *testing.T) {
	r := registry.New()
	if err := Register(r, NewManager(t.TempDir())); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, ok := r.Get("s3mount.manage"); !ok {
		t.Fatal("s3mount.manage not registered")
	}
}

func TestLoadCorruptFileStartsClean(t *testing.T) {
	dir := t.TempDir()
	m, _ := newTestMgr(map[string]string{"datadir": dir})
	os.MkdirAll(filepath.Join(dir, "s3mount"), 0o700)
	os.WriteFile(filepath.Join(dir, "s3mount", "mounts.json"), []byte("not-json{"), 0o600)
	list, err := m.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("corrupt file must start clean: %v %v", err, list)
	}
}
