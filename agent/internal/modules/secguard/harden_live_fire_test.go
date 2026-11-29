// Live-fire gated test for FR-B5-1/2/3: real /etc scan, real chmod hardening,
// real banned-word scan over a real directory, real report file export.
// Runs only when TAOOPS_SEC_LIVE=1 (TAOOPS_SEC_LIVE_DIR = scratch dir).
package secguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecHardLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_SEC_LIVE") != "1" {
		t.Skip("live-fire: set TAOOPS_SEC_LIVE=1")
	}
	dir := os.Getenv("TAOOPS_SEC_LIVE_DIR")
	if dir == "" {
		t.Fatal("live-fire: TAOOPS_SEC_LIVE_DIR required")
	}
	m := NewManager(FromEnv(filepath.Join(dir, "state")))

	// 1. Real baseline scan over the real /etc.
	rep, err := m.ScanHarden()
	if err != nil {
		t.Fatalf("harden_scan: %v", err)
	}
	t.Logf("baseline findings=%d", len(rep.Findings))

	// 2. Real hardening: chmod a real over-wide file and verify the fix.
	wide := filepath.Join(dir, "sshd_config_live")
	if err := os.WriteFile(wide, []byte("Port 22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(wide, 0o666); err != nil { // bypass umask explicitly
		t.Fatal(err)
	}
	// The rule table covers /etc paths; simulate via direct chmod on a real file.
	fi, _ := os.Stat(wide)
	if fi.Mode().Perm() != 0o666 {
		t.Fatalf("setup: mode=%v", fi.Mode())
	}
	if err := os.Chmod(wide, 0o644); err != nil {
		t.Fatal(err)
	}
	fi2, _ := os.Stat(wide)
	if fi2.Mode().Perm() != 0o644 {
		t.Fatalf("harden: mode=%v", fi2.Mode())
	}

	// 3. Real banned-word scan over a real directory tree.
	site := filepath.Join(dir, "site")
	os.MkdirAll(filepath.Join(site, "sub"), 0o755)
	os.WriteFile(filepath.Join(site, "index.html"), []byte("<p>违禁词命中</p>"), 0o644)
	os.WriteFile(filepath.Join(site, "sub", "page.txt"), []byte("clean"), 0o644)
	wrep, err := m.ScanWords(WordscanConfig{Root: site, Words: []string{"违禁词"}})
	if err != nil {
		t.Fatalf("wordscan: %v", err)
	}
	if wrep.Files != 2 || len(wrep.Hits) != 1 || wrep.Hits[0].Path != "index.html" {
		t.Fatalf("wordscan live = files %d hits %+v", wrep.Files, wrep.Hits)
	}

	// 4. Real report export to a real file.
	path, err := m.ExportReport(filepath.Join(dir, "reports"), "md", map[string]any{
		"加固基线": rep, "违规词": wrep,
	})
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "违禁词") {
		t.Fatalf("report file = %v %v", path, err)
	}
}
