package db

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Last reachable arms: quota config defaults, QuotaCheck error propagation,
// malformed size-query output lines.

func TestQuotaGetDefaultsFromPartialJSON(t *testing.T) {
	m := errMgr(t, "")
	if err := os.MkdirAll(m.BackupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(m.BackupDir, "dbquota.json"), []byte(`{"action":"notify"}`), 0o600)
	cfg, err := m.QuotaGet()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Limits == nil {
		t.Fatal("nil limits should default to empty map")
	}
	os.WriteFile(filepath.Join(m.BackupDir, "dbquota.json"), []byte(`{}`), 0o600)
	cfg2, err := m.QuotaGet()
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.Action != "notify" {
		t.Fatalf("empty action should default to notify, got %q", cfg2.Action)
	}
}

func TestQuotaCheckCorruptConfig(t *testing.T) {
	m := errMgr(t, "")
	if err := os.MkdirAll(m.BackupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(m.BackupDir, "dbquota.json"), []byte("{bad"), 0o600)
	if _, _, err := m.QuotaCheck("mysql"); err == nil {
		t.Fatal("corrupt config should propagate")
	}
}

func TestMeasureSizesMalformedLines(t *testing.T) {
	m := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) {
		if contains(args, "pg_database_size") {
			// malformed: no pipe, non-numeric size, empty lines.
			return "garbage\nshop|notanumber\n\nshop|2000\n", "", nil
		}
		if contains(args, "information_schema.tables") {
			return "onlyone\nshop\t1000\n", "", nil
		}
		return "", "", nil
	}, BackupDir: t.TempDir(), Now: func() time.Time { return time.Unix(0, 0) }}
	pg, err := m.measureSizes("postgresql")
	if err != nil {
		t.Fatal(err)
	}
	if len(pg) != 1 || pg["shop"] != 2000 {
		t.Fatalf("pg parse: %v", pg)
	}
	my, err := m.measureSizes("mysql")
	if err != nil {
		t.Fatal(err)
	}
	if len(my) != 1 || my["shop"] != 1000 {
		t.Fatalf("mysql parse: %v", my)
	}
}
