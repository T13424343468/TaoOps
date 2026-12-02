package db

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// FR-B2-2 live-fire: real MySQL binlog incremental backup + point-in-time
// recovery against a real mysqld. Gated by TAOOPS_DB_LIVE=1 (不冒充实弹).
func TestMysqlBinlogLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_DB_LIVE") != "1" {
		t.Skip("live-fire gated by TAOOPS_DB_LIVE=1")
	}
	if _, err := exec.LookPath("mysql"); err != nil {
		t.Skip("mysql not installed")
	}
	if out, err := exec.Command("mysqladmin", "ping").CombinedOutput(); err != nil {
		t.Skipf("mysqld not running: %v: %s", err, out)
	}
	dir := t.TempDir()
	m := &Manager{Run: runExec, BackupDir: filepath.Join(dir, "bk"), Now: time.Now}
	run := func(sql string) {
		if _, stderr, err := m.Run("mysql", []string{"--execute", sql}, ""); err != nil {
			t.Fatalf("mysql %q: %v: %s", sql, err, stderr)
		}
	}
	query := func(sql string) string {
		out, stderr, err := m.Run("mysql", []string{"--batch", "--execute", sql}, "")
		if err != nil {
			t.Fatalf("mysql %q: %v: %s", sql, err, stderr)
		}
		return out
	}

	run("DROP DATABASE IF EXISTS taoops_live_db")
	run("CREATE DATABASE taoops_live_db")
	run("CREATE TABLE taoops_live_db.t1(id INT PRIMARY KEY AUTO_INCREMENT, v TEXT)")
	run("INSERT INTO taoops_live_db.t1(v) VALUES ('alpha'),('beta')")

	// 1. first incremental backup: binlog files copied into BackupDir/binlog.
	files1, err := m.BinlogBackup()
	if err != nil {
		t.Fatalf("binlog backup #1: %v", err)
	}
	if len(files1) == 0 {
		t.Fatalf("binlog backup #1 copied nothing")
	}

	// 2. more writes, second incremental backup.
	run("INSERT INTO taoops_live_db.t1(v) VALUES ('gamma')")
	files2, err := m.BinlogBackup()
	if err != nil {
		t.Fatalf("binlog backup #2: %v", err)
	}
	all := append(append([]string{}, files1...), files2...)

	// 3. disaster: drop the database.
	run("DROP DATABASE taoops_live_db")
	if out := query("SHOW DATABASES LIKE 'taoops_live_db'"); strings.TrimSpace(out) != "" {
		t.Fatalf("database still present after drop: %q", out)
	}

	// 4. point-in-time recovery: replay the copied binlogs (they contain
	// CREATE DATABASE / CREATE TABLE / all inserts, but not the DROP).
	if err := m.BinlogRestore("", all); err != nil {
		t.Fatalf("binlog restore: %v", err)
	}

	// 5. data consistency: all three rows must be back.
	out := query("SELECT v FROM taoops_live_db.t1 ORDER BY id")
	for _, want := range []string{"alpha", "beta", "gamma"} {
		if !strings.Contains(out, want) {
			t.Fatalf("restored data missing %q; got %q", want, out)
		}
	}

	// 6. cleanup.
	run("DROP DATABASE IF EXISTS taoops_live_db")
}

// FR-B2-3 live-fire: real quota monitoring against real mysqld — measured
// size, over-limit flag, and the pause action (write privileges revoked).
func TestMysqlQuotaLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_DB_LIVE") != "1" {
		t.Skip("live-fire gated by TAOOPS_DB_LIVE=1")
	}
	if _, err := exec.LookPath("mysql"); err != nil {
		t.Skip("mysql not installed")
	}
	if out, err := exec.Command("mysqladmin", "ping").CombinedOutput(); err != nil {
		t.Skipf("mysqld not running: %v: %s", err, out)
	}
	dir := t.TempDir()
	m := &Manager{Run: runExec, BackupDir: filepath.Join(dir, "bk"), Now: time.Now}
	run := func(sql string) {
		if _, stderr, err := m.Run("mysql", []string{"--execute", sql}, ""); err != nil {
			t.Fatalf("mysql %q: %v: %s", sql, err, stderr)
		}
	}

	run("DROP DATABASE IF EXISTS taoops_quota_db")
	run("CREATE DATABASE taoops_quota_db")
	run("CREATE TABLE taoops_quota_db.t(id INT PRIMARY KEY, payload VARCHAR(255))")
	run("INSERT INTO taoops_quota_db.t VALUES (1,'pad'),(2,'pad'),(3,'pad')")

	// notify action: over-limit flagged, no side effect.
	if err := m.QuotaSet(QuotaConfig{Limits: map[string]int64{"taoops_quota_db": 1}, Action: "notify"}); err != nil {
		t.Fatalf("quota set: %v", err)
	}
	usages, paused, err := m.QuotaCheck("mysql")
	if err != nil {
		t.Fatalf("quota check: %v", err)
	}
	if len(paused) != 0 {
		t.Fatalf("notify action must not pause, got %v", paused)
	}
	found := false
	for _, u := range usages {
		if u.Database == "taoops_quota_db" {
			found = true
			if !u.Over {
				t.Fatalf("expected over-limit, got %+v", u)
			}
			if u.Bytes <= 1 {
				t.Fatalf("measured size implausible: %+v", u)
			}
		}
	}
	if !found {
		t.Fatalf("taoops_quota_db missing from usage report: %+v", usages)
	}

	// pause action: write privileges revoked for the over-limit database.
	// root 只有全局权限时库级无可撤销项（REVOKE 报 1147），先真实授出库级权限再走模块回收。
	run(fmt.Sprintf("GRANT ALL ON `%s`.* TO CURRENT_USER", "taoops_quota_db"))
	if err := m.QuotaSet(QuotaConfig{Limits: map[string]int64{"taoops_quota_db": 1}, Action: "pause"}); err != nil {
		t.Fatalf("quota set pause: %v", err)
	}
	_, paused, err = m.QuotaCheck("mysql")
	if err != nil {
		t.Fatalf("quota check pause: %v", err)
	}
	pausedHit := false
	for _, p := range paused {
		if p == "taoops_quota_db" {
			pausedHit = true
		}
	}
	if !pausedHit {
		t.Fatalf("pause action did not report taoops_quota_db; paused=%v", paused)
	}
	if out, stderr, qerr := m.Run("mysql", []string{"--batch", "--execute", "SHOW GRANTS FOR CURRENT_USER"}, ""); qerr != nil {
		t.Fatalf("show grants: %v: %s", qerr, stderr)
	} else if strings.Contains(out, "`taoops_quota_db`.*") && strings.Contains(out, "ALL PRIVILEGES") {
		t.Fatalf("db-level privileges not revoked after pause action: %s", out)
	}

	run("DROP DATABASE IF EXISTS taoops_quota_db")
}
