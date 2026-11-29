package sftp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taoops/agent/internal/modules/registry"
)

// coverage backfill: reachable error branches (I/O failures, rollback chain,
// handler error paths) that the primary suite doesn't hit.
// readRandomHook is declared in crypto_go123.go (same package).

func TestEncryptSecretBadKeyLength(t *testing.T) {
	if _, err := encryptSecret([]byte("short"), "x"); err == nil {
		t.Fatal("expected key-length error")
	}
}

func TestEncryptRandomFailure(t *testing.T) {
	readRandomHook = func(b []byte) (int, error) { return 0, errors.New("no entropy") }
	defer func() { readRandomHook = nil }()
	if _, err := encryptSecret(testKey32(), "x"); err == nil {
		t.Fatal("expected entropy error")
	}
}

func TestAesGCMNonceMismatch(t *testing.T) {
	if _, _, err := aesGCM(testKey32(), make([]byte, 11), []byte("x")); err == nil {
		t.Fatal("expected nonce size error")
	}
	if _, err := aesGCMOpen(testKey32(), make([]byte, 11), []byte("x"), []byte("y")); err == nil {
		t.Fatal("expected nonce size error")
	}
}

func TestSanitizeRemoteEmpty(t *testing.T) {
	if _, err := sanitizeRemote("  "); err == nil {
		t.Fatal("expected empty-path error")
	}
}

func TestSanitizeLocalEmpty(t *testing.T) {
	if _, err := sanitizeLocal(""); err == nil {
		t.Fatal("expected empty-path error")
	}
}

func TestLoadConnsReadError(t *testing.T) {
	s := testStore(t)
	// conns.json is a directory → read error (not IsNotExist).
	path := s.connsPath()
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.MkdirAll(path, 0o755)
	if _, err := s.LoadConns(); err == nil {
		t.Fatal("expected read error")
	}
}

func TestBackupConnsStatError(t *testing.T) {
	s := testStore(t)
	// connsPath parent missing entirely: Stat error is IsNotExist → no backup.
	b, err := s.backupConns()
	if err != nil || b != "" {
		t.Fatalf("expected empty backup, got %q %v", b, err)
	}
}

func TestCommitRollbackOnValidationFailure(t *testing.T) {
	s := testStore(t)
	// Seed one valid profile.
	if _, err := s.SetConn(ConnProfile{Name: "ok", Host: "h", Port: 22, User: "u", AuthMode: "key"}); err != nil {
		t.Fatal(err)
	}
	// Force a corrupt profile into the store so validation fails post-save.
	conns, _ := s.LoadConns()
	conns = append(conns, ConnProfile{ID: "bad", Name: "bad", Host: "", Port: 0, User: "", AuthMode: "ftp"})
	if err := s.saveConns(conns); err != nil {
		t.Fatal(err)
	}
	// Any subsequent commit runs validate over all profiles → rollback.
	if _, err := s.SetConn(ConnProfile{Name: "another", Host: "h", Port: 22, User: "u", AuthMode: "key"}); err == nil {
		t.Fatal("expected validation-rollback error")
	}
	// Store must be rolled back to the pre-commit state (bad profile still there, new one not).
	after, _ := s.LoadConns()
	found := false
	for _, c := range after {
		if c.ID == "bad" {
			found = true
		}
		if c.Name == "another" {
			t.Fatal("rolled-back profile must not persist")
		}
	}
	if !found {
		t.Fatal("rollback lost pre-existing state")
	}
}

func TestCommitRollbackNoBackupCleansFile(t *testing.T) {
	s := testStore(t)
	// First-ever write with a corrupt profile: no backup exists → cleanup removes file.
	conns := []ConnProfile{{ID: "bad", Name: "bad", Host: "", Port: 0, User: "", AuthMode: "ftp"}}
	if err := s.commitConns(conns); err == nil {
		t.Fatal("expected validation error")
	}
	if _, err := os.Stat(s.connsPath()); !os.IsNotExist(err) {
		t.Fatal("expected cleaned-up store file")
	}
}

func TestDeleteRollbackOnValidationFailure(t *testing.T) {
	s := testStore(t)
	if _, err := s.SetConn(ConnProfile{Name: "ok", Host: "h", Port: 22, User: "u", AuthMode: "key"}); err != nil {
		t.Fatal(err)
	}
	// Corrupt the store so post-delete validation fails → rollback restores.
	conns, _ := s.LoadConns()
	var okID string
	for _, c := range conns {
		if c.Name == "ok" {
			okID = c.ID
		}
	}
	conns = append(conns, ConnProfile{ID: "bad", Name: "bad", Host: "", Port: 0, User: "", AuthMode: "ftp"})
	s.saveConns(conns)
	if err := s.DeleteConn(okID); err == nil {
		t.Fatal("expected validation-rollback error")
	}
	// Rollback restores the pre-delete file (with "ok" AND "bad").
	after, _ := s.LoadConns()
	found := false
	for _, c := range after {
		if c.ID == okID {
			found = true
		}
	}
	if !found {
		t.Fatal("rollback lost deleted profile")
	}
}

func TestUnsealEmptySecret(t *testing.T) {
	s := testStore(t)
	p := ConnProfile{ID: "x", Secret: ""}
	got, err := s.unseal(&p)
	if err != nil || got != "" {
		t.Fatalf("expected empty secret, got %q %v", got, err)
	}
}

func TestFirstLineWarningOnly(t *testing.T) {
	if got := firstLine("Warning: host added\nreal error"); got != "real error" {
		t.Fatalf("got %q", got)
	}
	// All-warning input falls through to the trimmed whole string.
	if got := firstLine("Warning: only"); got != "Warning: only" {
		t.Fatalf("got %q", got)
	}
}

func TestBatchFileWriteError(t *testing.T) {
	s := testStore(t)
	// tmp path is a file → MkdirAll fails.
	p := &ConnProfile{AuthMode: "key"}
	tmp := filepath.Join(s.DataDir, "sftp")
	os.MkdirAll(filepath.Dir(tmp), 0o755)
	os.WriteFile(tmp, []byte("not a dir"), 0o644)
	if _, err := s.batchFile(p, []string{"pwd"}); err == nil {
		t.Fatal("expected mkdir error")
	}
}

func TestLoadQueueCorrupt(t *testing.T) {
	s := testStore(t)
	os.MkdirAll(filepath.Dir(s.QueueFile), 0o755)
	os.WriteFile(s.QueueFile, []byte("nope{"), 0o600)
	if _, err := s.loadQueue(); err == nil {
		t.Fatal("expected corrupt queue error")
	}
}

func TestEnqueueLoadQueueError(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"})
	local := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(local, []byte("x"), 0o644)
	// Queue file corrupt → Enqueue fails on loadQueue.
	os.MkdirAll(filepath.Dir(s.QueueFile), 0o755)
	os.WriteFile(s.QueueFile, []byte("nope{"), 0o600)
	if _, err := s.Enqueue(p.ID, "upload", "/r", local); err == nil {
		t.Fatal("expected queue-load error")
	}
}

func TestEnqueueSaveError(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"})
	local := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(local, []byte("x"), 0o644)
	// Queue file itself is a directory → save fails.
	os.MkdirAll(s.QueueFile, 0o755)
	if _, err := s.Enqueue(p.ID, "upload", "/r", local); err == nil {
		t.Fatal("expected save error")
	}
}

func TestRunNextLoadErrorAndSaveError(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "good", Port: 22, User: "u", AuthMode: "key"})
	local := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(local, []byte("x"), 0o644)
	s.Enqueue(p.ID, "upload", "/r", local)
	// Corrupt queue between running and final save: RunNext returns save error.
	os.WriteFile(s.QueueFile, []byte("nope{"), 0o600)
	if _, _, err := s.RunNext(); err == nil {
		t.Fatal("expected load error")
	}
}

func TestRunNextEmptyQueueLoadError(t *testing.T) {
	s := testStore(t)
	os.MkdirAll(filepath.Dir(s.QueueFile), 0o755)
	os.WriteFile(s.QueueFile, []byte("nope{"), 0o600)
	if _, _, err := s.RunNext(); err == nil {
		t.Fatal("expected load error")
	}
}

func TestExecuteProfileMissing(t *testing.T) {
	s := testStore(t)
	task := TransferTask{ID: "t-1", ConnID: "c-none", Direction: "upload", Status: "running"}
	if err := s.execute(&task); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("got: %v", err)
	}
}

func TestExecuteUnknownDirection(t *testing.T) {
	s := testStore(t)
	p, _ := s.SetConn(ConnProfile{Name: "a", Host: "h", Port: 22, User: "u", AuthMode: "key"})
	task := TransferTask{ID: "t-1", ConnID: p.ID, Direction: "sideways", Status: "running"}
	if err := s.execute(&task); err == nil || !strings.Contains(err.Error(), "unknown direction") {
		t.Fatalf("got: %v", err)
	}
}

func TestHandlerSetLoadError(t *testing.T) {
	s := hStore(t)
	// Corrupt conns store → update path (ID set) fails on LoadConns.
	os.MkdirAll(filepath.Dir(s.connsPath()), 0o755)
	os.WriteFile(s.connsPath(), []byte("{broken"), 0o600)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "set", "id": "c-1", "name": "a", "host": "h", "port": 22, "user": "u", "auth_mode": "key"}); err == nil {
		t.Fatal("expected load error")
	}
}

func TestHandlerDeleteLoadError(t *testing.T) {
	s := hStore(t)
	os.MkdirAll(filepath.Dir(s.connsPath()), 0o755)
	os.WriteFile(s.connsPath(), []byte("{broken"), 0o600)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "delete", "id": "c-1"}); err == nil {
		t.Fatal("expected load error")
	}
}

func TestHandlerTestLoadError(t *testing.T) {
	s := hStore(t)
	os.MkdirAll(filepath.Dir(s.connsPath()), 0o755)
	os.WriteFile(s.connsPath(), []byte("{broken"), 0o600)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "test", "id": "c-1"}); err == nil {
		t.Fatal("expected load error")
	}
}

func TestHandlerEnqueueLoadConnsError(t *testing.T) {
	s := hStore(t)
	os.MkdirAll(filepath.Dir(s.connsPath()), 0o755)
	os.WriteFile(s.connsPath(), []byte("{broken"), 0o600)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "enqueue", "conn_id": "c-1", "direction": "upload",
		"remote": "/r", "local": "/tmp/x"}); err == nil {
		t.Fatal("expected load error")
	}
}

func TestHandlerEnqueueMissingProfile(t *testing.T) {
	s := hStore(t)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "enqueue", "conn_id": "c-none", "direction": "upload",
		"remote": "/r", "local": "/tmp/x"}); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestHandlerQueueLoadError(t *testing.T) {
	s := hStore(t)
	os.MkdirAll(filepath.Dir(s.QueueFile), 0o755)
	os.WriteFile(s.QueueFile, []byte("nope{"), 0o600)
	h := SftpHandler(s)
	if _, err := h(map[string]any{"op": "queue"}); err == nil {
		t.Fatal("expected load error")
	}
}

func TestRegisterInstallsHandler(t *testing.T) {
	s := testStore(t)
	r := registry.New()
	if err := Register(r, s); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, n := range r.Names() {
		if n == "sftp.manage" {
			found = true
		}
	}
	if !found {
		t.Fatal("sftp.manage not registered")
	}
}
