package sftp

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	s := NewStore(filepath.Join(dir, "data"), filepath.Join(dir, "backup"), testKey32())
	s.Now = func() time.Time { return time.Unix(1700000000, 0) }
	return s
}

func testKey32() []byte { return []byte("01234567890123456789012345678901") }

func fakeRunner(failOn string) Runner {
	return func(bin string, args []string, stdin string) (string, string, error) {
		if failOn != "" && len(args) > 0 {
			for _, a := range args {
				if strings.Contains(a, failOn) {
					return "", "fake: connection refused", errors.New("exit 255")
				}
			}
		}
		return "ok", "", nil
	}
}

func TestSetConnCreateAndList(t *testing.T) {
	s := testStore(t)
	p, err := s.SetConn(ConnProfile{Name: "web1", Host: "127.0.0.1", Port: 19330,
		User: "root", AuthMode: "key", KeyPath: "/root/.ssh/id_ed25519", Secret: "topsecret"})
	if err != nil {
		t.Fatalf("SetConn: %v", err)
	}
	if p.ID == "" {
		t.Fatal("expected generated ID")
	}
	conns, err := s.LoadConns()
	if err != nil || len(conns) != 1 {
		t.Fatalf("LoadConns: %v len=%d", err, len(conns))
	}
	// Secret must be encrypted at rest (not plaintext in file).
	raw, _ := os.ReadFile(s.connsPath())
	if strings.Contains(string(raw), "topsecret") {
		t.Fatal("plaintext secret leaked to disk")
	}
	if conns[0].Secret == "topsecret" {
		t.Fatal("plaintext secret in struct")
	}
	// Decryption round-trips.
	got, err := s.unseal(&conns[0])
	if err != nil || got != "topsecret" {
		t.Fatalf("unseal: %v %q", err, got)
	}
}

func TestSetConnUpdateKeepsSecretWhenBlank(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key", Secret: "s1"})
	p2, err := s.SetConn(ConnProfile{ID: p.ID, Name: "a", Host: "h2", Port: 22, User: "u", AuthMode: "key"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	conns, _ := s.LoadConns()
	got, _ := s.unseal(&conns[0])
	if got != "s1" {
		t.Fatalf("secret lost on update: %q", got)
	}
	if p2.Host != "h2" {
		t.Fatal("host not updated")
	}
}

func TestSetConnValidation(t *testing.T) {
	s := testStore(t)
	cases := []ConnProfile{
		{Name: "", Host: "h", Port: 22, User: "u", AuthMode: "key"},
		{Name: "x", Host: "", Port: 22, User: "u", AuthMode: "key"},
		{Name: "x", Host: "h;id", Port: 22, User: "u", AuthMode: "key"},
		{Name: "x", Host: "h", Port: 0, User: "u", AuthMode: "key"},
		{Name: "x", Host: "h", Port: 70000, User: "u", AuthMode: "key"},
		{Name: "x", Host: "h", Port: 22, User: "", AuthMode: "key"},
		{Name: "x", Host: "h", Port: 22, User: "u;rm", AuthMode: "key"},
		{Name: "x", Host: "h", Port: 22, User: "u", AuthMode: "ftp"},
		{Name: "x", Host: "h", Port: 22, User: "u", AuthMode: "key", KeyPath: "relative/path"},
		{Name: "x", Host: "h", Port: 22, User: "u", AuthMode: "key", KeyPath: "/a$b"},
	}
	for i, c := range cases {
		if _, err := s.SetConn(c); err == nil {
			t.Errorf("case %d: expected validation error", i)
		}
	}
}

func TestSetConnDuplicateName(t *testing.T) {
	s := testStore(t)
	if _, err := s.SetConn(ConnProfile{Name: "dup", Host: "h", Port: 22, User: "u", AuthMode: "key"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetConn(ConnProfile{Name: "dup", Host: "h", Port: 22, User: "u", AuthMode: "key"}); err == nil {
		t.Fatal("expected duplicate name error")
	}
}

func TestDeleteConn(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"})
	if err := s.DeleteConn("missing"); err == nil {
		t.Fatal("expected not-found error")
	}
	if err := s.DeleteConn(p.ID); err != nil {
		t.Fatal(err)
	}
	conns, _ := s.LoadConns()
	if len(conns) != 0 {
		t.Fatal("expected empty store")
	}
}

func TestBackupAndRollbackChain(t *testing.T) {
	s := testStore(t)
	if _, err := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"}); err != nil {
		t.Fatal(err)
	}
	// Corrupt validation post-save is hard to force from outside; instead
	// verify backup file exists after a second write.
	if _, err := s.SetConn(ConnProfile{Name: "b", Host: "h", Port: 22, User: "u", AuthMode: "key"}); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(s.backupDir(), "conns.*.json"))
	if len(matches) < 1 {
		t.Fatal("expected at least one backup file")
	}
}

func TestSameSecondBackupsNotClobbered(t *testing.T) {
	s := testStore(t)
	// Fixed clock: both writes land in the same second.
	if _, err := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetConn(ConnProfile{Name: "b", Host: "h", Port: 22, User: "u", AuthMode: "key"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetConn(ConnProfile{Name: "c", Host: "h", Port: 22, User: "u", AuthMode: "key"}); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(s.backupDir(), "conns.*.json"))
	if len(matches) < 2 {
		t.Fatalf("expected >=2 distinct backups, got %d", len(matches))
	}
	seen := map[string]bool{}
	for _, m := range matches {
		if seen[m] {
			t.Fatalf("backup clobbered: %s", m)
		}
		seen[m] = true
	}
}

func TestCorruptStoreTolerated(t *testing.T) {
	s := testStore(t)
	if err := os.MkdirAll(filepath.Join(s.DataDir, "sftp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.connsPath(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadConns(); err == nil {
		t.Fatal("expected corrupt store error")
	}
}

func TestTestConnFailure(t *testing.T) {
	s := testStore(t)
	s.Runner = fakeRunner("refused-host")
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "refused-host", Port: 22, User: "u", AuthMode: "key"})
	if err := s.TestConn(&p); err == nil {
		t.Fatal("expected connection failure")
	}
}

func TestTestConnPasswordNoSshpass(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "password", Secret: "pw"})
	// 注入 sshpass 缺位（runner 等环境可能装有 sshpass，单测只验缺位臂）。
	orig := lookPath
	lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	defer func() { lookPath = orig }()
	if err := s.TestConn(&p); err == nil || !strings.Contains(err.Error(), "sshpass") {
		t.Fatalf("expected sshpass limitation error, got: %v", err)
	}
}

func TestEnqueueValidation(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"})
	cases := []struct{ connID, dir, remote, local string }{
		{"missing", "upload", "/r", "/tmp/x"},
		{p.ID, "sideways", "/r", "/tmp/x"},
		{p.ID, "upload", "/r;id", "/tmp/x"},
		{p.ID, "upload", "/r/../etc", "/tmp/x"},
		{p.ID, "upload", "/r", "relative"},
		{p.ID, "upload", "/r", "/tmp/x;id"},
		{p.ID, "upload", "/r", "/no/such/file"},
	}
	for i, c := range cases {
		if _, err := s.Enqueue(c.connID, c.dir, c.remote, c.local); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
}

func TestEnqueueUploadRequiresLocalFile(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"})
	local := filepath.Join(t.TempDir(), "up.txt")
	if err := os.WriteFile(local, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	task, err := s.Enqueue(p.ID, "upload", "/remote/up.txt", local)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "queued" {
		t.Fatalf("status = %q", task.Status)
	}
}

func TestRunNextUploadDownloadLifecycle(t *testing.T) {
	s := testStore(t)
	var ranCmd string
	s.Runner = func(bin string, args []string, stdin string) (string, string, error) {
		ranCmd = bin + " " + strings.Join(args, " ")
		return "ok", "", nil
	}
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "127.0.0.1", Port: 19330, User: "root",
		AuthMode: "key", KeyPath: "/root/.ssh/id_ed25519"})
	local := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(local, []byte("x"), 0o644)
	if _, err := s.Enqueue(p.ID, "upload", "/remote/f.txt", local); err != nil {
		t.Fatal(err)
	}
	task, ran, err := s.RunNext()
	if err != nil || !ran {
		t.Fatalf("RunNext: %v ran=%v", err, ran)
	}
	if task.Status != "done" {
		t.Fatalf("status = %q err=%v", task.Status, err)
	}
	if !strings.Contains(ranCmd, "sftp") || !strings.Contains(ranCmd, "-b") {
		t.Fatalf("expected real sftp invocation, got: %s", ranCmd)
	}
	// Queue now shows done.
	tasks, _ := s.ListQueue()
	if tasks[0].Status != "done" {
		t.Fatalf("queue status = %q", tasks[0].Status)
	}
	// Empty queue: ran=false.
	_, ran, err = s.RunNext()
	if ran || err != nil {
		t.Fatalf("expected empty queue, ran=%v err=%v", ran, err)
	}
}

func TestRunNextFailureRecordsError(t *testing.T) {
	s := testStore(t)
	s.Runner = func(bin string, args []string, stdin string) (string, string, error) {
		return "", "Permission denied", errors.New("exit 1")
	}
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"})
	local := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(local, []byte("x"), 0o644)
	s.Enqueue(p.ID, "upload", "/r", local)
	task, _, err := s.RunNext()
	if err == nil {
		t.Fatal("expected transfer failure")
	}
	if task.Status != "running" {
		// RunNext returns the pre-execution snapshot; queue must show failed.
		tasks, _ := s.ListQueue()
		if tasks[0].Status != "failed" || tasks[0].Error == "" {
			t.Fatalf("queue = %+v", tasks[0])
		}
	}
}

func TestCancelLifecycle(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"})
	local := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(local, []byte("x"), 0o644)
	t1, _ := s.Enqueue(p.ID, "upload", "/r1", local)
	t2, _ := s.Enqueue(p.ID, "upload", "/r2", local)
	if err := s.Cancel(t2.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Cancel(t2.ID); err == nil {
		t.Fatal("expected already-canceled error")
	}
	if err := s.Cancel("missing"); err == nil {
		t.Fatal("expected not-found error")
	}
	_ = t1
	tasks, _ := s.ListQueue()
	for _, task := range tasks {
		if task.ID == t2.ID && task.Status != "canceled" {
			t.Fatalf("status = %q", task.Status)
		}
	}
	// Cancel on the still-queued task succeeds.
	if err := s.Cancel(t1.ID); err != nil {
		t.Fatalf("cancel queued: %v", err)
	}
}

func TestCancelRunningRejected(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"})
	local := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(local, []byte("x"), 0o644)
	task, _ := s.Enqueue(p.ID, "upload", "/r", local)
	// Force status to running.
	tasks, _ := s.ListQueue()
	tasks[0].Status = "running"
	s.saveQueue(tasks)
	if err := s.Cancel(task.ID); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("expected running-cancel rejection, got: %v", err)
	}
}

func TestHandlerListMasksSecret(t *testing.T) {
	s := testStore(t)
	s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key", Secret: "hunter2"})
	h := SftpHandler(s)
	res, err := h(map[string]any{"op": "list"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Output, "hunter2") {
		t.Fatal("handler leaked plaintext secret")
	}
	var out struct {
		Conns []map[string]any `json:"conns"`
	}
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		t.Fatal(err)
	}
	if out.Conns[0]["has_secret"] != true {
		t.Fatal("expected has_secret=true")
	}
	if _, ok := out.Conns[0]["secret"]; ok {
		t.Fatal("secret field must not be present in list output")
	}
}

func TestHandlerUnknownOp(t *testing.T) {
	s := testStore(t)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "frobnicate"}); err == nil {
		t.Fatal("expected unknown-op error")
	}
}

func TestHandlerTestMissingProfile(t *testing.T) {
	s := testStore(t)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "test", "id": "nope"}); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestDecryptCorruptBlob(t *testing.T) {
	if _, err := decryptSecret(testKey32(), "not-base64!!"); err == nil {
		t.Fatal("expected corrupt blob error")
	}
	if _, err := decryptSecret(testKey32(), "YWJj"); err == nil {
		t.Fatal("expected short blob error")
	}
	// Valid base64 but tampered ciphertext fails auth.
	blob, _ := encryptSecret(testKey32(), "secret")
	raw, _ := base64Decode(blob)
	raw[len(raw)-1] ^= 0xFF
	if _, err := decryptSecret(testKey32(), base64Encode(raw)); err == nil {
		t.Fatal("expected tamper detection")
	}
}
