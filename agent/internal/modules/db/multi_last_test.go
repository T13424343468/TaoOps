package db

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Covers the last two reachable arms: PostgreSQL pause action and a
// FLUSH-only mysql failure (later mysql calls succeed).

func TestQuotaPausePostgreSQL(t *testing.T) {
	m := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) {
		if bin == "psql" && contains(args, "pg_database_size") {
			return "shop|2000\npostgres|0\n", "", nil
		}
		return "", "", nil
	}, BackupDir: t.TempDir(), Now: func() time.Time { return time.Unix(0, 0) }}
	if err := m.QuotaSet(QuotaConfig{Limits: map[string]int64{"shop": 500}, Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	_, paused, err := m.QuotaCheck("postgresql")
	if err != nil {
		t.Fatal(err)
	}
	if len(paused) != 1 || paused[0] != "shop" {
		t.Fatalf("expected shop paused, got %v", paused)
	}
}

func TestBinlogBackupFlushOnlyFailure(t *testing.T) {
	m := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) {
		if contains(args, "FLUSH BINARY LOGS") {
			return "", "boom", fmt.Errorf("exit 1")
		}
		if contains(args, "SHOW VARIABLES LIKE 'log_bin'") {
			return "log_bin\tON\n", "", nil
		}
		if contains(args, "SHOW BINARY LOGS") {
			return "mysql-bin.000001\t1024\n", "", nil
		}
		return "", "", nil
	}, BackupDir: t.TempDir(), Now: func() time.Time { return time.Unix(0, 0) }}
	if _, err := m.BinlogBackup(); err == nil {
		t.Fatal("flush failure should propagate")
	}
}

func TestBinlogBackupMkdirFailure(t *testing.T) {
	m := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) {
		if contains(args, "SHOW VARIABLES LIKE 'log_bin'") {
			return "log_bin\tON\n", "", nil
		}
		if contains(args, "SHOW BINARY LOGS") {
			return "mysql-bin.000001\t1024\n", "", nil
		}
		return "", "", nil
	}, BackupDir: t.TempDir(), Now: func() time.Time { return time.Unix(0, 0) }}
	// Pre-create BackupDir/binlog as a file → MkdirAll fails.
	if err := os.MkdirAll(m.BackupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.BackupDir, "binlog"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.BinlogBackup(); err == nil {
		t.Fatal("MkdirAll failure should propagate")
	}
}
