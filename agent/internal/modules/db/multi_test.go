package db

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// extFakeRunner routes extended-engine commands to canned replies.
func extFakeRunner(log *[]string, failBin string, redisDir string) Runner {
	return func(bin string, args []string, stdin string) (string, string, error) {
		*log = append(*log, bin+" "+strings.Join(args, " "))
		if bin == failBin {
			return "", "boom", fmt.Errorf("exit 1")
		}
		switch bin {
		case "redis-cli":
			if contains(args, "--scan") {
				return "taoops:db:app:a\ntaoops:db:app:__meta__\n", "", nil
			}
			if contains(args, "CONFIG") {
				// CONFIG GET dir → value on second line.
				return "dir\n" + redisDir + "\n", "", nil
			}
			return "OK\n", "", nil
		case "mongosh":
			return "{}\n", "", nil
		case "mongodump":
			return "dump-bytes\n", "", nil
		case "mongorestore":
			return "restored\n", "", nil
		case "sqlcmd":
			// Emulate sqlcmd: create the .bak file named in the -Q arg.
			for i, a := range args {
				if a == "-Q" && strings.Contains(args[i+1], ".bak") {
					q := args[i+1]
					if start := strings.Index(q, "N'"); start >= 0 {
						if end := strings.Index(q[start+2:], "'"); end >= 0 {
							os.WriteFile(q[start+2:start+2+end], []byte("bak"), 0o600)
						}
					}
				}
			}
			return "OK\n", "", nil
		case "mysql":
			if contains(args, "SHOW VARIABLES LIKE 'log_bin'") {
				return "log_bin\tON\n", "", nil
			}
			if contains(args, "SHOW BINARY LOGS") {
				return "mysql-bin.000001\t1024\nmysql-bin.000002\t2048\n", "", nil
			}
			if contains(args, "information_schema.tables") {
				return "shop\t1000\nmysql\t0\n", "", nil
			}
			return "", "", nil
		case "psql":
			if contains(args, "pg_database_size") {
				return "shop|2000\npostgres|0\n", "", nil
			}
			return "", "", nil
		case "mysqlbinlog":
			return "-- replay\n", "", nil
		case "sqlite3":
			return "ok\n", "", nil
		}
		return "", "", nil
	}
}

func contains(args []string, want string) bool {
	for _, a := range args {
		if strings.Contains(a, want) {
			return true
		}
	}
	return false
}

func extMgr(t *testing.T, failBin string) (*Manager, *[]string) {
	t.Helper()
	dir := t.TempDir()
	log := &[]string{}
	return &Manager{
		Run:       extFakeRunner(log, failBin, t.TempDir()),
		BackupDir: filepath.Join(dir, "bk"),
		Now:       func() time.Time { return time.Unix(1700000000, 0) },
	}, log
}

// ---- FR-B2-1: extended engines ----

func TestCreateExtEngines(t *testing.T) {
	m, log := extMgr(t, "")
	for _, engine := range []string{"redis", "mongodb", "sqlserver", "sqlite"} {
		if err := m.Create(engine, "app"); err != nil {
			t.Fatalf("Create %s: %v", engine, err)
		}
	}
	if len(*log) < 3 {
		t.Fatalf("expected CLI calls for redis/mongo/sqlserver, got %v", *log)
	}
	// sqlite: file must exist under sqlite dir.
	if _, err := os.Stat(m.sqlitePath("app")); err != nil {
		t.Fatalf("sqlite file missing: %v", err)
	}
}

func TestCreateExtValidation(t *testing.T) {
	m, _ := extMgr(t, "")
	if err := m.Create("oracle", "x"); err == nil {
		t.Fatal("oracle should be unsupported")
	}
	if err := m.Create("redis", ""); err == nil {
		t.Fatal("empty name should fail")
	}
	if err := m.CreateExt("sqlserver", "bad;name"); err == nil {
		t.Fatal("sqlserver injection name should fail")
	}
	if err := m.CreateExt("sqlite", "../escape"); err == nil {
		t.Fatal("sqlite traversal name should fail")
	}
}

func TestCreateSQLiteDuplicate(t *testing.T) {
	m, _ := extMgr(t, "")
	if err := m.Create("sqlite", "app"); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if err := m.Create("sqlite", "app"); err == nil {
		t.Fatal("duplicate sqlite create should fail")
	}
}

func TestDropExtEngines(t *testing.T) {
	m, _ := extMgr(t, "")
	if err := m.Create("sqlite", "app"); err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, engine := range []string{"redis", "mongodb", "sqlserver", "sqlite"} {
		if err := m.Drop(engine, "app"); err != nil {
			t.Fatalf("Drop %s: %v", engine, err)
		}
	}
	if _, err := os.Stat(m.sqlitePath("app")); !os.IsNotExist(err) {
		t.Fatalf("sqlite file should be gone: %v", err)
	}
	// Drop of missing sqlite is idempotent.
	if err := m.Drop("sqlite", "app"); err != nil {
		t.Fatalf("idempotent drop: %v", err)
	}
}

func TestBackupRestoreExt(t *testing.T) {
	m, _ := extMgr(t, "")
	for _, engine := range []string{"redis", "mongodb", "sqlserver", "sqlite"} {
		if engine == "sqlite" {
			if err := m.Create("sqlite", "app"); err != nil {
				t.Fatalf("create: %v", err)
			}
		}
		file, err := m.Backup(engine, "app")
		if err != nil {
			t.Fatalf("Backup %s: %v", engine, err)
		}
		if _, err := os.Stat(file); err != nil {
			t.Fatalf("backup file missing: %v", err)
		}
		if err := m.Restore(engine, "app", file); err != nil {
			t.Fatalf("Restore %s: %v", engine, err)
		}
	}
}

func TestBackupExtFailures(t *testing.T) {
	m, _ := extMgr(t, "redis-cli")
	if _, err := m.Backup("redis", "app"); err == nil {
		t.Fatal("redis backup failure should propagate")
	}
	m2, _ := extMgr(t, "mongodump")
	if _, err := m2.Backup("mongodb", "app"); err == nil {
		t.Fatal("mongodump failure should propagate")
	}
	m3, _ := extMgr(t, "sqlcmd")
	if _, err := m3.Backup("sqlserver", "app"); err == nil {
		t.Fatal("sqlcmd failure should propagate")
	}
	// sqlite backup of missing db fails.
	if _, err := m.Backup("sqlite", "ghost"); err == nil {
		t.Fatal("sqlite backup of missing db should fail")
	}
}

func TestBackupExtEmptyDump(t *testing.T) {
	// Runner returning empty stdout for dump bins → error.
	m := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) {
		return "", "", nil
	}, BackupDir: t.TempDir(), Now: func() time.Time { return time.Unix(0, 0) }}
	if _, err := m.Backup("redis", "app"); err == nil {
		t.Fatal("empty dump should fail")
	}
}

func TestRestoreExtMissingDump(t *testing.T) {
	m, _ := extMgr(t, "")
	if err := m.Restore("redis", "app", "/nonexistent/dump"); err == nil {
		t.Fatal("missing dump should fail")
	}
}

func TestSQLiteCheck(t *testing.T) {
	m, _ := extMgr(t, "")
	if err := m.Create("sqlite", "app"); err != nil {
		t.Fatalf("create: %v", err)
	}
	verdict, err := m.SQLiteCheck("app")
	if err != nil {
		t.Fatalf("integrity: %v", err)
	}
	if verdict == "" {
		t.Fatal("verdict should not be empty")
	}
	if _, err := m.SQLiteCheck("ghost"); err == nil {
		t.Fatal("missing db should fail")
	}
}

func TestListBackupsExtended(t *testing.T) {
	m, _ := extMgr(t, "")
	for _, engine := range []string{"redis", "mongodb", "sqlserver", "sqlite"} {
		if engine == "sqlite" {
			if err := m.Create("sqlite", "app"); err != nil {
				t.Fatalf("create: %v", err)
			}
		}
		if _, err := m.Backup(engine, "app"); err != nil {
			t.Fatalf("backup %s: %v", engine, err)
		}
		files, err := m.ListBackups(engine)
		if err != nil {
			t.Fatalf("list %s: %v", engine, err)
		}
		if len(files) != 1 {
			t.Fatalf("%s: expected 1 backup, got %v", engine, files)
		}
	}
}

// ---- FR-B2-2: binlog ----

func TestBinlogStatus(t *testing.T) {
	m, _ := extMgr(t, "")
	on, _, err := m.BinlogStatus()
	if err != nil || !on {
		t.Fatalf("status: on=%v err=%v", on, err)
	}
	// Unparseable output → error.
	m2 := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) {
		return "garbage\n", "", nil
	}, BackupDir: t.TempDir()}
	if _, _, err := m2.BinlogStatus(); err == nil {
		t.Fatal("unparseable status should fail")
	}
}

func TestBinlogBackup(t *testing.T) {
	m, _ := extMgr(t, "")
	// Fake datadir with binlog files.
	datadir := t.TempDir()
	os.WriteFile(filepath.Join(datadir, "mysql-bin.000001"), []byte("log1"), 0o600)
	os.WriteFile(filepath.Join(datadir, "mysql-bin.000002"), []byte("log2"), 0o600)
	os.WriteFile(filepath.Join(datadir, "mysql-bin.index"), []byte("x"), 0o600)
	// Redirect the datadir the code reads from.
	oldRead := binlogDataDir
	binlogDataDir = datadir
	defer func() { binlogDataDir = oldRead }()
	files, err := m.BinlogBackup()
	if err != nil {
		t.Fatalf("binlog backup: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 binlog files, got %v", files)
	}
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(m.BackupDir, "binlog", f)); err != nil {
			t.Fatalf("copied file missing: %v", err)
		}
	}
	// log_bin OFF → error with enable steps.
	m3 := &Manager{Run: func(bin string, args []string, stdin string) (string, string, error) {
		if contains(args, "SHOW VARIABLES LIKE 'log_bin'") {
			return "log_bin\tOFF\n", "", nil
		}
		return "", "", nil
	}, BackupDir: t.TempDir()}
	if _, err := m3.BinlogBackup(); err == nil || !strings.Contains(err.Error(), "log_bin") {
		t.Fatalf("OFF should error with steps: %v", err)
	}
}

func TestBinlogRestore(t *testing.T) {
	m, _ := extMgr(t, "")
	if err := os.MkdirAll(filepath.Join(m.BackupDir, "binlog"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(m.BackupDir, "binlog", "mysql-bin.000001"), []byte("log"), 0o600)
	if err := m.BinlogRestore("2030-01-01 00:00:00", []string{"mysql-bin.000001"}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if err := m.BinlogRestore("", nil); err == nil {
		t.Fatal("no files should fail")
	}
	if err := m.BinlogRestore("", []string{"bad-name"}); err == nil {
		t.Fatal("invalid binlog name should fail")
	}
	many := make([]string, 65)
	for i := range many {
		many[i] = "mysql-bin.000001"
	}
	if err := m.BinlogRestore("", many); err == nil {
		t.Fatal("too many files should fail")
	}
	// mysqlbinlog failure propagates.
	m2, _ := extMgr(t, "mysqlbinlog")
	if err := m2.BinlogRestore("", []string{"mysql-bin.000001"}); err == nil {
		t.Fatal("mysqlbinlog failure should propagate")
	}
}

// ---- FR-B2-3: quota ----

func TestQuotaCheckMySQL(t *testing.T) {
	m, _ := extMgr(t, "")
	if err := m.QuotaSet(QuotaConfig{Limits: map[string]int64{"shop": 500}, Action: "notify"}); err != nil {
		t.Fatalf("quota set: %v", err)
	}
	usages, paused, err := m.QuotaCheck("mysql")
	if err != nil {
		t.Fatalf("quota check: %v", err)
	}
	if len(usages) != 2 {
		t.Fatalf("expected 2 usages, got %v", usages)
	}
	var over *QuotaUsage
	for i := range usages {
		if usages[i].Database == "shop" {
			over = &usages[i]
		}
	}
	if over == nil || !over.Over {
		t.Fatalf("shop should be over quota: %v", usages)
	}
	if len(paused) != 0 {
		t.Fatalf("notify action should not pause: %v", paused)
	}
}

func TestQuotaPause(t *testing.T) {
	m, _ := extMgr(t, "")
	if err := m.QuotaSet(QuotaConfig{Limits: map[string]int64{"shop": 500}, Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	_, paused, err := m.QuotaCheck("mysql")
	if err != nil {
		t.Fatal(err)
	}
	if len(paused) != 1 || paused[0] != "shop" {
		t.Fatalf("expected shop paused, got %v", paused)
	}
}

func TestQuotaConfigPersistence(t *testing.T) {
	m, _ := extMgr(t, "")
	if err := m.QuotaSet(QuotaConfig{Limits: map[string]int64{"a": 1}, Action: "bogus"}); err == nil {
		t.Fatal("bogus action should fail")
	}
	if err := m.QuotaSet(QuotaConfig{Action: "notify"}); err != nil {
		t.Fatalf("nil limits should default: %v", err)
	}
	cfg, err := m.QuotaGet()
	if err != nil || cfg.Action != "notify" || len(cfg.Limits) != 0 {
		t.Fatalf("roundtrip: %+v err=%v", cfg, err)
	}
	// Corrupt file → error.
	os.WriteFile(filepath.Join(m.BackupDir, "dbquota.json"), []byte("{bad"), 0o600)
	if _, err := m.QuotaGet(); err == nil {
		t.Fatal("corrupt config should fail")
	}
}

func TestQuotaUnsupportedEngine(t *testing.T) {
	m, _ := extMgr(t, "")
	if _, _, err := m.QuotaCheck("redis"); err == nil {
		t.Fatal("quota for redis should be unsupported")
	}
}
