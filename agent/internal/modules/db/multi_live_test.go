package db

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// FR-B2-1 live-fire: real sqlite3 binary against real database files.
// Gated by TAOOPS_DB_LIVE=1; skipped silently otherwise (不冒充实弹).
func TestSQLiteLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_DB_LIVE") != "1" {
		t.Skip("live-fire gated by TAOOPS_DB_LIVE=1")
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 not installed")
	}
	dir := t.TempDir()
	m := &Manager{Run: runExec, BackupDir: filepath.Join(dir, "bk"), Now: time.Now}

	// 1. create
	if err := m.Create("sqlite", "live"); err != nil {
		t.Fatalf("create: %v", err)
	}
	// 2. write real data through the real sqlite3 binary
	path := m.sqlitePath("live")
	write := func(sql string) {
		out, err := exec.Command("sqlite3", path, sql).CombinedOutput()
		if err != nil {
			t.Fatalf("sqlite3 %s: %v: %s", sql, err, out)
		}
	}
	write("CREATE TABLE t(id INTEGER PRIMARY KEY, v TEXT);")
	write("INSERT INTO t(v) VALUES('alpha'),('beta');")

	// 3. backup
	file, err := m.Backup("sqlite", "live")
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	// 4. integrity check on live db
	verdict, err := m.SQLiteCheck("live")
	if err != nil || verdict != "ok" {
		t.Fatalf("integrity: %q err=%v", verdict, err)
	}
	// 5. drop (delete live file)
	if err := m.Drop("sqlite", "live"); err != nil {
		t.Fatalf("drop: %v", err)
	}
	// 6. restore from backup
	if err := m.Restore("sqlite", "live", file); err != nil {
		t.Fatalf("restore: %v", err)
	}
	// 7. data consistency: restored db must return both rows
	out, err := exec.Command("sqlite3", path, "SELECT v FROM t ORDER BY id;").Output()
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	got := strings.TrimSpace(string(out))
	if got != "alpha\nbeta" {
		t.Fatalf("data mismatch after restore: %q", got)
	}
	// 8. integrity on restored db
	if verdict, err := m.SQLiteCheck("live"); err != nil || verdict != "ok" {
		t.Fatalf("restored integrity: %q err=%v", verdict, err)
	}
}
