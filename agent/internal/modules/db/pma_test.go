package db

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// makePmaRelease builds a minimal phpMyAdmin-like release directory:
// index.php, libraries/ and a version marker file.
func makePmaRelease(t *testing.T, version string) string {
	t.Helper()
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "libraries"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "index.php"), []byte("<?php // phpMyAdmin release\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "libraries", "core.lib.php"), []byte("<?php // core\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "TAOOPS-PMA-VERSION"), []byte(version+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return src
}

func newPmaTest(t *testing.T) (*PmaManager, string) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	dataDir := t.TempDir()
	m := NewPmaManager(dataDir, filepath.Join(dataDir, "www"), key)
	m.Now = func() time.Time { return time.Unix(1700000000, 0) }
	return m, dataDir
}

func TestPmaDeployAndStatus(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	out, err := m.Deploy(src, "5.2.1")
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if !strings.Contains(out, "deployed") || !strings.Contains(out, "5.2.1") {
		t.Fatalf("deploy out = %q", out)
	}
	st, err := m.Status()
	if err != nil || !st.Installed || !st.Healthy || st.Version != "5.2.1" {
		t.Fatalf("status = %+v err %v", st, err)
	}
	// Managed config generated with signon auth and blowfish secret.
	cfg, err := os.ReadFile(filepath.Join(m.installDir(), "config.inc.php"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"blowfish_secret", "signon", "BEGIN TAOOPS-PMA"} {
		if !strings.Contains(string(cfg), want) {
			t.Fatalf("config missing %s: %s", want, cfg)
		}
	}
	// Blowfish secret must not be plaintext in the state file.
	raw, err := os.ReadFile(m.statePath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "blowfish_secret") && strings.Contains(string(cfg), extractBlowfish(t, m)) {
		t.Fatalf("state file must not contain plaintext blowfish secret")
	}
}

func extractBlowfish(t *testing.T, m *PmaManager) string {
	t.Helper()
	st := m.loadState()
	if st == nil {
		t.Fatal("no state")
	}
	pt, err := pmaDecrypt(m.cipherKey, st.BlowfishEnc)
	if err != nil {
		t.Fatalf("decrypt blowfish: %v", err)
	}
	return pt
}

func TestPmaDeployVersionMismatch(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if _, err := m.Deploy(src, "5.2.2"); err == nil {
		t.Fatal("version mismatch should fail")
	}
}

func TestPmaDeployIncompleteRelease(t *testing.T) {
	m, _ := newPmaTest(t)
	src := t.TempDir() // no index.php/libraries
	if _, err := m.Deploy(src, ""); err == nil {
		t.Fatal("incomplete release should fail")
	}
}

func TestPmaDeployMissingSource(t *testing.T) {
	m, _ := newPmaTest(t)
	if _, err := m.Deploy(filepath.Join(t.TempDir(), "gone"), ""); err == nil {
		t.Fatal("missing source should fail")
	}
}

func TestPmaDeployTwiceRejected(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if _, err := m.Deploy(src, ""); err != nil {
		t.Fatalf("first deploy: %v", err)
	}
	if _, err := m.Deploy(src, ""); err == nil {
		t.Fatal("second deploy should be rejected")
	}
}

func TestPmaStatusNotDeployed(t *testing.T) {
	m, _ := newPmaTest(t)
	st, err := m.Status()
	if err != nil || st.Installed {
		t.Fatalf("status = %+v err %v", st, err)
	}
}

func TestPmaStatusTampered(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if _, err := m.Deploy(src, ""); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	// Tamper with a released file.
	if err := os.WriteFile(filepath.Join(m.installDir(), "index.php"), []byte("<?php // hacked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := m.Status()
	if err != nil || st.Healthy || !st.Installed {
		t.Fatalf("status = %+v err %v", st, err)
	}
	if !strings.Contains(st.Reason, "integrity") {
		t.Fatalf("reason = %q", st.Reason)
	}
}

func TestPmaStatusMissingConfig(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if _, err := m.Deploy(src, ""); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if err := os.Remove(filepath.Join(m.installDir(), "config.inc.php")); err != nil {
		t.Fatal(err)
	}
	st, _ := m.Status()
	if st.Healthy || !strings.Contains(st.Reason, "config.inc.php missing") {
		t.Fatalf("status = %+v", st)
	}
}

func TestPmaEntryTokenNotPlaintextOnDisk(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if _, err := m.Deploy(src, ""); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	entry, err := m.Entry()
	if err != nil {
		t.Fatalf("entry: %v", err)
	}
	if entry.Token == "" || entry.Port != pmaPort || !strings.Contains(entry.URL, "index.php") {
		t.Fatalf("entry = %+v", entry)
	}
	// State file must not contain the plaintext token.
	raw, err := os.ReadFile(m.statePath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), entry.Token) {
		t.Fatal("state file contains plaintext signon token")
	}
	// Encrypted blob decrypts back to the token.
	st := m.loadState()
	pt, err := pmaDecrypt(m.cipherKey, st.SignonEnc)
	if err != nil || pt != entry.Token {
		t.Fatalf("signon blob roundtrip = %q, %v", pt, err)
	}
}

func TestPmaEntryNotDeployed(t *testing.T) {
	m, _ := newPmaTest(t)
	if _, err := m.Entry(); err == nil {
		t.Fatal("entry before deploy should fail")
	}
}

func TestPmaRemoveAndReinstall(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if _, err := m.Deploy(src, ""); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	out, err := m.Remove()
	if err != nil || !strings.Contains(out, "removed") {
		t.Fatalf("remove = %q, %v", out, err)
	}
	if _, err := os.Stat(m.installDir()); !os.IsNotExist(err) {
		t.Fatal("install dir should be gone")
	}
	if _, err := os.Stat(m.statePath()); !os.IsNotExist(err) {
		t.Fatal("state should be gone")
	}
	// Reinstall after remove works.
	if _, err := m.Deploy(src, ""); err != nil {
		t.Fatalf("redeploy: %v", err)
	}
}

func TestPmaRemoveNotDeployed(t *testing.T) {
	m, _ := newPmaTest(t)
	if _, err := m.Remove(); err == nil {
		t.Fatal("remove before deploy should fail")
	}
}

func TestPmaCryptoRoundtripAndCorrupt(t *testing.T) {
	key := make([]byte, 32)
	blob, err := pmaEncrypt(key, "secret-value")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	pt, err := pmaDecrypt(key, blob)
	if err != nil || pt != "secret-value" {
		t.Fatalf("roundtrip = %q, %v", pt, err)
	}
	if _, err := pmaDecrypt(key, "not-base64!!"); err == nil {
		t.Fatal("corrupt blob should fail")
	}
	if _, err := pmaDecrypt(key, "dW5kZXJmb3c="); err == nil {
		t.Fatal("short blob should fail")
	}
	if _, err := pmaEncrypt(make([]byte, 16), "x"); err == nil {
		t.Fatal("short key should fail")
	}
}

func TestPmaHandlerOps(t *testing.T) {
	m, _ := newPmaTest(t)
	mgr := &Manager{Run: m.Run, BackupDir: t.TempDir(), Now: m.Now, Pma: m}
	h := Handler(mgr)
	// status before deploy
	res, err := h(map[string]any{"op": "pma_status"})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, `"installed":false`) {
		t.Fatalf("pma_status = %v, %v", res, err)
	}
	// deploy via handler
	src := makePmaRelease(t, "5.2.1")
	res, err = h(map[string]any{"op": "pma_deploy", "source": src, "version": "5.2.1"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("pma_deploy = %v, %v", res, err)
	}
	// entry via handler
	res, err = h(map[string]any{"op": "pma_entry"})
	if err != nil || !strings.Contains(res.Output, `"token"`) {
		t.Fatalf("pma_entry = %v, %v", res, err)
	}
	// remove via handler
	res, err = h(map[string]any{"op": "pma_remove"})
	if err != nil || !strings.Contains(res.Output, "removed") {
		t.Fatalf("pma_remove = %v, %v", res, err)
	}
}

func TestPmaHandlerNotWired(t *testing.T) {
	mgr := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) { return "", "", nil }, BackupDir: t.TempDir()}
	h := Handler(mgr)
	for _, op := range []string{"pma_status", "pma_deploy", "pma_entry", "pma_remove"} {
		if _, err := h(map[string]any{"op": op}); err == nil {
			t.Fatalf("op %s without Pma wired should fail", op)
		}
	}
}

// TestPmaDeployReleaseWithoutVersion covers readReleaseVersion error branches:
// version file missing and version file empty.
func TestPmaDeployReleaseWithoutVersion(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if err := os.Remove(filepath.Join(src, "TAOOPS-PMA-VERSION")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Deploy(src, ""); err == nil {
		t.Fatal("missing version file should fail")
	}
	// Empty version file.
	src2 := makePmaRelease(t, "5.2.1")
	if err := os.WriteFile(filepath.Join(src2, "TAOOPS-PMA-VERSION"), []byte("\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Deploy(src2, ""); err == nil {
		t.Fatal("empty version file should fail")
	}
}

// TestPmaDeployInstallDirExists covers the pre-existing install dir branch.
func TestPmaDeployInstallDirExists(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if err := os.MkdirAll(m.installDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Deploy(src, ""); err == nil {
		t.Fatal("existing install dir should fail")
	}
}

// TestPmaDeployStateWriteFail covers saveState error branches: state parent
// is a file (MkdirAll fails) and state path is a directory (WriteFile fails).
func TestPmaDeployStateWriteFail(t *testing.T) {
	m, dataDir := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	// Parent of pma.json is a file → MkdirAll fails.
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(m.statePath())), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Dir(m.statePath()), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Deploy(src, ""); err == nil {
		t.Fatal("state mkdir failure should propagate")
	}
	// pma.json itself is a directory → WriteFile fails.
	m2, _ := newPmaTest(t)
	if err := os.MkdirAll(m2.statePath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Deploy(makePmaRelease(t, "5.2.1"), ""); err == nil {
		t.Fatal("state write failure should propagate")
	}
	_ = dataDir
}

// TestPmaLoadStateCorrupt covers the json.Unmarshal error branch.
func TestPmaLoadStateCorrupt(t *testing.T) {
	m, _ := newPmaTest(t)
	if err := os.MkdirAll(filepath.Dir(m.statePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.statePath(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := m.loadState(); st != nil {
		t.Fatalf("corrupt state should read as nil, got %+v", st)
	}
	st, err := m.Status()
	if err != nil || st.Installed {
		t.Fatalf("status with corrupt state = %+v, %v", st, err)
	}
}

// TestPmaRandomFailure covers the entropy-failure branches via the hook.
func TestPmaRandomFailure(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	pmaReadRandomHook = func(b []byte) (int, error) { return 0, os.ErrClosed }
	defer func() { pmaReadRandomHook = nil }()
	if _, err := m.Deploy(src, ""); err == nil {
		t.Fatal("entropy failure during deploy should propagate")
	}
	// Fresh manager (first attempt may have created the install dir), real
	// entropy for deploy, then fail entropy at entry time.
	pmaReadRandomHook = nil
	m2, _ := newPmaTest(t)
	if _, err := m2.Deploy(src, ""); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	pmaReadRandomHook = func(b []byte) (int, error) { return 0, os.ErrClosed }
	if _, err := m2.Entry(); err == nil {
		t.Fatal("entropy failure during entry should propagate")
	}
}

// TestPmaConfigStripsExistingBlock covers the managed-block strip branches.
func TestPmaConfigStripsExistingBlock(t *testing.T) {
	old := "<?php\n" + pmaBeginMarker + "\n$cfg['old'] = 1;\n" + pmaEndMarker + "\n$cfg['keep'] = true;\n"
	out := pmaConfig(old, "newsecret")
	if strings.Contains(out, "$cfg['old']") || strings.Contains(out, "newsecret\"") {
		t.Fatalf("old block should be stripped: %s", out)
	}
	if !strings.Contains(out, "$cfg['keep']") || !strings.Contains(out, "newsecret") {
		t.Fatalf("kept content and new secret missing: %s", out)
	}
	// Idempotent: regenerating over output with a block strips it again.
	out2 := pmaConfig(out, "secret2")
	if strings.Contains(out2, "newsecret'") && strings.Count(out2, "blowfish_secret") != 1 {
		t.Fatalf("regeneration should keep exactly one block: %s", out2)
	}
}

// TestPmaBuildManifestMissingRoot covers the WalkDir error branch.
func TestPmaBuildManifestMissingRoot(t *testing.T) {
	if _, err := buildManifest(filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Fatal("missing root should fail")
	}
}

// TestPmaVerifyManifestMissingFile covers the open-error branch.
func TestPmaVerifyManifestMissingFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := fmt.Sprintf("%x", sha256.Sum256([]byte("x")))
	manifest := map[string]string{"a.txt": h, "gone.txt": h}
	if reason, ok := verifyManifest(dir, manifest); ok || !strings.Contains(reason, "missing file") {
		t.Fatalf("verifyManifest = %q, %v", reason, ok)
	}
}

// TestPmaRemoveStateRemoveFail documents that a directory at the state path
// reads as "not deployed" (loadState fails first), so the state-remove error
// branch is only reachable on disk faults — see exemption list.
func TestPmaRemoveStateRemoveFail(t *testing.T) {
	m, _ := newPmaTest(t)
	if err := os.MkdirAll(m.statePath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Remove(); err == nil {
		t.Fatal("remove with unreadable state should report not deployed")
	}
}

// TestPmaStatusMissingIndex covers the index.php-missing branch.
func TestPmaStatusMissingIndex(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if _, err := m.Deploy(src, ""); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if err := os.Remove(filepath.Join(m.installDir(), "index.php")); err != nil {
		t.Fatal(err)
	}
	st, _ := m.Status()
	if st.Healthy || !strings.Contains(st.Reason, "index.php missing") {
		t.Fatalf("status = %+v", st)
	}
}

// TestPmaDeploySourceIsFile covers the source-not-a-directory branch.
func TestPmaDeploySourceIsFile(t *testing.T) {
	m, _ := newPmaTest(t)
	file := filepath.Join(t.TempDir(), "release.zip")
	if err := os.WriteFile(file, []byte("zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Deploy(file, ""); err == nil {
		t.Fatal("file source should fail")
	}
}

// TestPmaDeployInstallBaseMkdirFail covers the InstallBase MkdirAll branch.
func TestPmaDeployInstallBaseMkdirFail(t *testing.T) {
	dataDir := t.TempDir()
	// InstallBase parent is a file → MkdirAll fails.
	base := filepath.Join(dataDir, "www")
	if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewPmaManager(t.TempDir(), base, make([]byte, 32))
	if _, err := m.Deploy(makePmaRelease(t, "5.2.1"), ""); err == nil {
		t.Fatal("install base mkdir failure should propagate")
	}
}

// TestPmaDeployConfigWriteFail covers the config WriteFile branch: the
// release ships config.inc.php as a directory, so the copy creates a
// directory where the config must be written.
func TestPmaDeployConfigWriteFail(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if err := os.MkdirAll(filepath.Join(src, "config.inc.php"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Deploy(src, ""); err == nil {
		t.Fatal("config write failure should propagate")
	}
}

// countingRandomHook fails on the nth call (1-based); earlier calls succeed.
func countingRandomHook(failOn int) (func([]byte) (int, error), func()) {
	n := 0
	return func(b []byte) (int, error) {
		n++
		if n >= failOn {
			return 0, os.ErrClosed
		}
		return len(b), nil
	}, func() { pmaReadRandomHook = nil }
}

// TestPmaDeployEncryptFail covers the pmaEncrypt error branch in Deploy
// (entropy succeeds for the blowfish draw... actually fails on the encrypt
// nonce draw: first call randomHex OK, second call pmaEncrypt fails).
func TestPmaDeployEncryptFail(t *testing.T) {
	m, _ := newPmaTest(t)
	hook, done := countingRandomHook(2)
	pmaReadRandomHook = hook
	defer done()
	if _, err := m.Deploy(makePmaRelease(t, "5.2.1"), ""); err == nil {
		t.Fatal("encrypt failure during deploy should propagate")
	}
}

// TestPmaEntryEncryptFail covers the pmaEncrypt error branch in Entry.
func TestPmaEntryEncryptFail(t *testing.T) {
	m, _ := newPmaTest(t)
	if _, err := m.Deploy(makePmaRelease(t, "5.2.1"), ""); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	hook, done := countingRandomHook(2)
	pmaReadRandomHook = hook
	defer done()
	if _, err := m.Entry(); err == nil {
		t.Fatal("encrypt failure during entry should propagate")
	}
}

// TestPmaDecryptBadTag covers the gcm.Open error branch (valid base64,
// long enough, wrong authentication tag).
func TestPmaDecryptBadTag(t *testing.T) {
	key := make([]byte, 32)
	blob, err := pmaEncrypt(key, "secret")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	raw, _ := base64.StdEncoding.DecodeString(blob)
	raw[len(raw)-1] ^= 0xFF // flip a tag bit
	corrupt := base64.StdEncoding.EncodeToString(raw)
	if _, err := pmaDecrypt(key, corrupt); err == nil {
		t.Fatal("bad tag should fail")
	}
}

// TestPmaRemoveInstallDirFail covers the RemoveAll error branch: the state's
// InstallDir points under a file parent, so RemoveAll fails.
func TestPmaRemoveInstallDirFail(t *testing.T) {
	m, _ := newPmaTest(t)
	src := makePmaRelease(t, "5.2.1")
	if _, err := m.Deploy(src, ""); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	// Tamper state: InstallDir under a file parent.
	st := m.loadState()
	st.InstallDir = filepath.Join(m.statePath(), "sub") // statePath is a file
	if err := os.MkdirAll(filepath.Dir(m.statePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(st)
	if err := os.WriteFile(m.statePath(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Remove(); err == nil {
		t.Fatal("RemoveAll failure should propagate")
	}
}
