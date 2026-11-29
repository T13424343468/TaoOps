// FR-B1-3 phpMyAdmin integration: local deployment from a release directory,
// managed config generation, integrity manifest, status probing, one-time
// SSO signon tokens (encrypted at rest, never plaintext on disk) and removal.
// Sandbox has no internet: deployment accepts a local release directory; a
// real upstream download is honestly out of scope (restricted annotation).
package db

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// PmaManager manages a local phpMyAdmin installation under InstallBase.
type PmaManager struct {
	Run         Runner
	DataDir     string // state root: pma.json lives at DataDir/db/pma.json
	InstallBase string // deployment root, e.g. /var/www (tests inject temp dirs)
	Now         func() time.Time

	mu        sync.Mutex
	cipherKey []byte
}

// NewPmaManager wires a PmaManager over real directories with a cipher key.
func NewPmaManager(dataDir, installBase string, cipherKey []byte) *PmaManager {
	return &PmaManager{Run: runExec, DataDir: dataDir, InstallBase: installBase, Now: time.Now, cipherKey: cipherKey}
}

// PmaState is the persisted deployment record. Secrets (blowfish secret,
// signon token) are stored only as AES-256-GCM blobs — never plaintext.
type PmaState struct {
	Version     string            `json:"version"`
	InstallDir  string            `json:"install_dir"`
	WebPath     string            `json:"web_path"`
	Port        int               `json:"port"`
	DeployedAt  string            `json:"deployed_at"`
	BlowfishEnc string            `json:"blowfish_enc"`
	SignonEnc   string            `json:"signon_enc,omitempty"`
	SignonExp   string            `json:"signon_exp,omitempty"`
	Manifest    map[string]string `json:"manifest"`
}

// PmaStatus is the pma_status probe result.
type PmaStatus struct {
	Installed  bool   `json:"installed"`
	Healthy    bool   `json:"healthy"`
	Version    string `json:"version,omitempty"`
	InstallDir string `json:"install_dir,omitempty"`
	WebPath    string `json:"web_path,omitempty"`
	Port       int    `json:"port,omitempty"`
	DeployedAt string `json:"deployed_at,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// PmaEntry is the single-sign-on entry payload: the panel redirects the
// browser to URL and injects Token into the signon session. Token is returned
// once and stored only encrypted.
type PmaEntry struct {
	URL       string `json:"url"`
	WebPath   string `json:"web_path"`
	Port      int    `json:"port"`
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
}

const (
	pmaStateFile   = "pma.json"
	pmaWebPath     = "/taoops-pma"
	pmaPort        = 18090
	pmaSignonTTL   = 5 * time.Minute
	pmaBeginMarker = "/* BEGIN TAOOPS-PMA */"
	pmaEndMarker   = "/* END TAOOPS-PMA */"
)

func (m *PmaManager) statePath() string { return filepath.Join(m.DataDir, "db", pmaStateFile) }
func (m *PmaManager) installDir() string {
	return filepath.Join(m.InstallBase, "taoops-pma")
}

// ---------- credential cipher (AES-256-GCM, same format as server SecretCipher) ----------

// pmaReadRandomHook lets tests inject entropy failure (nil = real random).
var pmaReadRandomHook func([]byte) (int, error)

func pmaReadRandom(b []byte) (int, error) {
	if pmaReadRandomHook != nil {
		return pmaReadRandomHook(b)
	}
	return rand.Read(b)
}

func pmaEncrypt(key []byte, plaintext string) (string, error) {
	if len(key) != 32 {
		return "", fmt.Errorf("pma: cipher key must be 32 bytes")
	}
	nonce := make([]byte, 12)
	if _, err := pmaReadRandom(nonce); err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	out := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(out), nil
}

func pmaDecrypt(key []byte, blob string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		return "", fmt.Errorf("pma: secret blob corrupt: %w", err)
	}
	if len(raw) < 12+16 {
		return "", fmt.Errorf("pma: secret blob too short")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	pt, err := gcm.Open(nil, raw[:12], raw[12:], nil)
	if err != nil {
		return "", fmt.Errorf("pma: secret decrypt failed: %w", err)
	}
	return string(pt), nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := pmaReadRandom(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ---------- state ----------

func (m *PmaManager) loadState() *PmaState {
	data, err := os.ReadFile(m.statePath())
	if err != nil {
		return nil
	}
	var st PmaState
	if json.Unmarshal(data, &st) != nil {
		return nil
	}
	return &st
}

func (m *PmaManager) saveState(st *PmaState) error {
	if err := os.MkdirAll(filepath.Dir(m.statePath()), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.statePath(), data, 0o600)
}

// ---------- integrity manifest ----------

// buildManifest hashes every file under root (relative path → sha256).
func buildManifest(root string) (map[string]string, error) {
	manifest := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		manifest[rel] = hex.EncodeToString(h.Sum(nil))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return manifest, nil
}

// verifyManifest checks every manifest entry still matches on disk.
func verifyManifest(root string, manifest map[string]string) (string, bool) {
	for rel, want := range manifest {
		f, err := os.Open(filepath.Join(root, rel))
		if err != nil {
			return "missing file: " + rel, false
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return "read error: " + rel, false
		}
		if hex.EncodeToString(h.Sum(nil)) != want {
			return "modified file: " + rel, false
		}
	}
	return "", true
}

// ---------- config generation ----------

// pmaConfig renders config.inc.php: kept user content plus the managed block
// (blowfish secret + signon auth so the panel can inject sessions).
func pmaConfig(existing, blowfish string) string {
	// Strip any previous managed block from existing content.
	var kept []string
	inBlock := false
	for _, line := range strings.Split(existing, "\n") {
		switch {
		case strings.HasPrefix(line, pmaBeginMarker):
			inBlock = true
		case strings.HasPrefix(line, pmaEndMarker):
			inBlock = false
		case !inBlock:
			kept = append(kept, line)
		}
	}
	out := strings.TrimRight(strings.Join(kept, "\n"), "\n")
	if out != "" {
		out += "\n"
	}
	block := pmaBeginMarker + `
$cfg['blowfish_secret'] = '` + blowfish + `';
$cfg['Servers'][1]['auth_type'] = 'signon';
$cfg['Servers'][1]['SignonSession'] = 'TaoOpsPanelSession';
$cfg['Servers'][1]['SignonURL'] = 'index.php';
$cfg['Servers'][1]['host'] = '127.0.0.1';
$cfg['Servers'][1]['AllowNoPassword'] = false;
` + pmaEndMarker + "\n"
	return out + block
}

// ---------- ops ----------

// Deploy installs a phpMyAdmin release directory into the managed install
// dir, generates the managed config and records an integrity manifest.
// source must be a local directory containing index.php, libraries/ and a
// release version file; a real upstream download is out of scope (sandbox).
func (m *PmaManager) Deploy(source, version string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st := m.loadState(); st != nil {
		return "", fmt.Errorf("pma: already deployed (version %s); remove first", st.Version)
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", fmt.Errorf("pma: release source: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("pma: release source %s is not a directory", source)
	}
	for _, req := range []string{"index.php", "libraries"} {
		if _, err := os.Stat(filepath.Join(source, req)); err != nil {
			return "", fmt.Errorf("pma: release incomplete: %s missing", req)
		}
	}
	relVersion, err := m.readReleaseVersion(source)
	if err != nil {
		return "", err
	}
	if version != "" && version != relVersion {
		return "", fmt.Errorf("pma: release version %s does not match requested %s", relVersion, version)
	}

	install := m.installDir()
	if _, err := os.Stat(install); err == nil {
		return "", fmt.Errorf("pma: install dir %s already exists", install)
	}
	if err := os.MkdirAll(m.InstallBase, 0o755); err != nil {
		return "", fmt.Errorf("pma: mkdir install base: %w", err)
	}
	if err := os.CopyFS(install, os.DirFS(source)); err != nil {
		return "", fmt.Errorf("pma: copy release: %w", err)
	}

	blowfish, err := randomHex(24)
	if err != nil {
		return "", fmt.Errorf("pma: blowfish secret: %w", err)
	}
	cfgPath := filepath.Join(install, "config.inc.php")
	existing, _ := os.ReadFile(cfgPath)
	if err := os.WriteFile(cfgPath, []byte(pmaConfig(string(existing), blowfish)), 0o640); err != nil {
		return "", fmt.Errorf("pma: write config: %w", err)
	}

	manifest, err := buildManifest(install)
	if err != nil {
		return "", fmt.Errorf("pma: manifest: %w", err)
	}
	blowfishEnc, err := pmaEncrypt(m.cipherKey, blowfish)
	if err != nil {
		return "", err
	}
	st := &PmaState{
		Version:     relVersion,
		InstallDir:  install,
		WebPath:     pmaWebPath,
		Port:        pmaPort,
		DeployedAt:  m.Now().UTC().Format(time.RFC3339),
		BlowfishEnc: blowfishEnc,
		Manifest:    manifest,
	}
	if err := m.saveState(st); err != nil {
		return "", fmt.Errorf("pma: save state: %w", err)
	}
	return fmt.Sprintf("phpMyAdmin %s deployed at %s (web path %s, port %d, %d files verified)",
		relVersion, install, pmaWebPath, pmaPort, len(manifest)), nil
}

// readReleaseVersion reads the release marker file (first line = version).
func (m *PmaManager) readReleaseVersion(source string) (string, error) {
	data, err := os.ReadFile(filepath.Join(source, "TAOOPS-PMA-VERSION"))
	if err != nil {
		return "", fmt.Errorf("pma: release version file missing")
	}
	v := strings.TrimSpace(string(data))
	if v == "" {
		return "", fmt.Errorf("pma: release version file empty")
	}
	return v, nil
}

// Status probes the deployment: state present, install dir intact, manifest
// clean. A tampered install reports healthy=false with the reason.
func (m *PmaManager) Status() (*PmaStatus, error) {
	st := m.loadState()
	if st == nil {
		return &PmaStatus{Installed: false, Reason: "not deployed"}, nil
	}
	out := &PmaStatus{
		Installed:  true,
		Version:    st.Version,
		InstallDir: st.InstallDir,
		WebPath:    st.WebPath,
		Port:       st.Port,
		DeployedAt: st.DeployedAt,
	}
	if _, err := os.Stat(filepath.Join(st.InstallDir, "index.php")); err != nil {
		out.Reason = "index.php missing"
		return out, nil
	}
	if _, err := os.Stat(filepath.Join(st.InstallDir, "config.inc.php")); err != nil {
		out.Reason = "config.inc.php missing"
		return out, nil
	}
	if reason, ok := verifyManifest(st.InstallDir, st.Manifest); !ok {
		out.Reason = "integrity check failed: " + reason
		return out, nil
	}
	out.Healthy = true
	return out, nil
}

// Entry issues a one-time signon token for the panel redirect. The token is
// returned once and stored only as an encrypted blob with an expiry.
func (m *PmaManager) Entry() (*PmaEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.loadState()
	if st == nil {
		return nil, fmt.Errorf("pma: not deployed")
	}
	token, err := randomHex(24)
	if err != nil {
		return nil, fmt.Errorf("pma: signon token: %w", err)
	}
	enc, err := pmaEncrypt(m.cipherKey, token)
	if err != nil {
		return nil, err
	}
	exp := m.Now().Add(pmaSignonTTL).UTC().Format(time.RFC3339)
	st.SignonEnc = enc
	st.SignonExp = exp
	if err := m.saveState(st); err != nil {
		return nil, fmt.Errorf("pma: save state: %w", err)
	}
	return &PmaEntry{
		URL:       fmt.Sprintf("http://127.0.0.1:%d%s/index.php", st.Port, st.WebPath),
		WebPath:   st.WebPath,
		Port:      st.Port,
		Token:     token,
		ExpiresAt: exp,
	}, nil
}

// Remove uninstalls phpMyAdmin: install dir and state are deleted.
func (m *PmaManager) Remove() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.loadState()
	if st == nil {
		return "", fmt.Errorf("pma: not deployed")
	}
	if err := os.RemoveAll(st.InstallDir); err != nil {
		return "", fmt.Errorf("pma: remove install dir: %w", err)
	}
	if err := os.Remove(m.statePath()); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("pma: remove state: %w", err)
	}
	return fmt.Sprintf("phpMyAdmin %s removed (%s)", st.Version, st.InstallDir), nil
}
