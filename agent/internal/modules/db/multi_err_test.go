package db

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// errFakeRunner fails the Nth call to a given bin, or all calls to it.
type callSpec struct{ failBin string }

func errFakeRunner(failBin string, redisDir string, sqlcmdNoFile bool) Runner {
	return func(bin string, args []string, stdin string) (string, string, error) {
		if bin == failBin {
			return "", "boom", fmt.Errorf("exit 1")
		}
		switch bin {
		case "redis-cli":
			if contains(args, "CONFIG") {
				if redisDir == "PARSE_FAIL" {
					return "dir\n", "", nil
				}
				return "dir\n" + redisDir + "\n", "", nil
			}
			return "OK\n", "", nil
		case "mysql":
			if contains(args, "SHOW VARIABLES LIKE 'log_bin'") {
				return "log_bin\tON\n", "", nil
			}
			if contains(args, "SHOW BINARY LOGS") {
				return "mysql-bin.000001\t1024\n", "", nil
			}
			return "", "", nil
		case "sqlite3":
			return "ok\n", "", nil
		case "sqlcmd":
			if !sqlcmdNoFile {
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
			}
			return "OK\n", "", nil
		}
		return "", "", nil
	}
}

func errMgr(t *testing.T, failBin string, opts ...func(*errOpts)) *Manager {
	t.Helper()
	o := &errOpts{redisDir: t.TempDir()}
	for _, f := range opts {
		f(o)
	}
	dir := t.TempDir()
	return &Manager{
		Run:       errFakeRunner(failBin, o.redisDir, o.sqlcmdNoFile),
		BackupDir: filepath.Join(dir, "bk"),
		Now:       func() time.Time { return time.Unix(1700000000, 0) },
	}
}

type errOpts struct {
	redisDir    string
	sqlcmdNoFile bool
}

func TestCheckEngineExtDirect(t *testing.T) {
	if err := CheckEngineExt("oracle"); err == nil {
		t.Fatal("oracle should fail")
	}
	if err := CheckEngineExt("redis"); err != nil {
		t.Fatalf("redis should pass: %v", err)
	}
}

func TestCreateExtErrorBranches(t *testing.T) {
	if err := errMgr(t, "").CreateExt("oracle", "x"); err == nil {
		t.Fatal("unsupported engine")
	}
	if err := errMgr(t, "redis-cli").CreateExt("redis", "app"); err == nil {
		t.Fatal("redis-cli failure should propagate")
	}
	if err := errMgr(t, "mongosh").CreateExt("mongodb", "app"); err == nil {
		t.Fatal("mongosh failure should propagate")
	}
	if err := errMgr(t, "sqlcmd").CreateExt("sqlserver", "app"); err == nil {
		t.Fatal("sqlcmd failure should propagate")
	}
	// sqlite: MkdirAll failure via dangling-symlink parent (WP20 pattern).
	m := errMgr(t, "")
	dangling := filepath.Join(t.TempDir(), "gone")
	if err := os.Symlink(filepath.Join(t.TempDir(), "nope"), dangling); err != nil {
		t.Skip("symlink unavailable")
	}
	m.BackupDir = dangling // sqlite dir derives from BackupDir
	if err := m.CreateExt("sqlite", "app"); err == nil {
		t.Fatal("MkdirAll failure should propagate")
	}
	// sqlite: target path exists as directory → OpenFile O_EXCL fails.
	m2 := errMgr(t, "")
	if err := os.MkdirAll(m2.sqlitePath("app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m2.CreateExt("sqlite", "app"); err == nil {
		t.Fatal("directory collision should fail")
	}
}

func TestDropExtErrorBranches(t *testing.T) {
	if err := errMgr(t, "").DropExt("oracle", "x"); err == nil {
		t.Fatal("unsupported engine")
	}
	if err := errMgr(t, "redis-cli").DropExt("redis", "app"); err == nil {
		t.Fatal("redis-cli failure should propagate")
	}
	if err := errMgr(t, "mongosh").DropExt("mongodb", "app"); err == nil {
		t.Fatal("mongosh failure should propagate")
	}
	if err := errMgr(t, "sqlcmd").DropExt("sqlserver", "app"); err == nil {
		t.Fatal("sqlcmd failure should propagate")
	}
	// sqlite: Remove on a non-empty directory fails.
	m := errMgr(t, "")
	if err := os.MkdirAll(m.sqlitePath("app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.sqlitePath("app"), "x"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.DropExt("sqlite", "app"); err == nil {
		t.Fatal("non-empty directory remove should fail")
	}
	if err := errMgr(t, "").DropExt("oracle", "x"); err == nil {
		t.Fatal("unsupported engine in DropExt")
	}
}

func TestBackupExtErrorBranches(t *testing.T) {
	m := errMgr(t, "")
	if _, err := m.BackupExt("oracle", "x"); err == nil {
		t.Fatal("unsupported engine")
	}
	if _, err := m.BackupExt("redis", ""); err == nil {
		t.Fatal("empty name")
	}
	if _, err := errMgr(t, "redis-cli").BackupExt("redis", "app"); err == nil {
		t.Fatal("redis SAVE failure should propagate")
	}
	// redis backup streams via --rdb (no CONFIG call); missing rdb file is
	// not an error path here — dump comes from stdout.
	// sqlite: backup of missing db.
	if _, err := errMgr(t, "").BackupExt("sqlite", "ghost"); err == nil {
		t.Fatal("missing sqlite db should fail")
	}
	// sqlserver: sqlcmd OK but no .bak file produced.
	if _, err := errMgr(t, "", func(o *errOpts) { o.sqlcmdNoFile = true }).BackupExt("sqlserver", "app"); err == nil {
		t.Fatal("missing bak file should fail")
	}
	// sqlserver: invalid name.
	if _, err := errMgr(t, "").BackupExt("sqlserver", "bad;name"); err == nil {
		t.Fatal("invalid name should fail")
	}
}

func TestRestoreExtErrorBranches(t *testing.T) {
	if err := errMgr(t, "").RestoreExt("oracle", "x", "d"); err == nil {
		t.Fatal("unsupported engine")
	}
	dump := filepath.Join(t.TempDir(), "d.bin")
	os.WriteFile(dump, []byte("data"), 0o600)
	if err := errMgr(t, "redis-cli").RestoreExt("redis", "app", dump); err == nil {
		t.Fatal("redis CONFIG failure should propagate")
	}
	if err := errMgr(t, "", func(o *errOpts) { o.redisDir = "PARSE_FAIL" }).RestoreExt("redis", "app", dump); err == nil {
		t.Fatal("redis dir parse failure should propagate")
	}
	// redis write failure: redisDir points at a file.
	f := filepath.Join(t.TempDir(), "notdir")
	os.WriteFile(f, []byte("x"), 0o600)
	if err := errMgr(t, "", func(o *errOpts) { o.redisDir = f }).RestoreExt("redis", "app", dump); err == nil {
		t.Fatal("redis write failure should propagate")
	}
	if err := errMgr(t, "mongorestore").RestoreExt("mongodb", "app", dump); err == nil {
		t.Fatal("mongorestore failure should propagate")
	}
	if err := errMgr(t, "").RestoreExt("sqlserver", "bad;name", dump); err == nil {
		t.Fatal("invalid sqlserver name should fail")
	}
	if err := errMgr(t, "sqlcmd").RestoreExt("sqlserver", "app", dump); err == nil {
		t.Fatal("sqlcmd restore failure should propagate")
	}
	if err := errMgr(t, "").RestoreExt("sqlite", "app", "/nonexistent"); err == nil {
		t.Fatal("missing dump should fail")
	}
}

func TestSQLiteCheckErrorBranch(t *testing.T) {
	if _, err := errMgr(t, "sqlite3").SQLiteCheck("app"); err == nil {
		t.Fatal("sqlite3 failure should propagate")
	}
}

func TestValidIdentEmpty(t *testing.T) {
	if validIdent("") {
		t.Fatal("empty ident should be invalid")
	}
}

func TestPasswordArgsEmpty(t *testing.T) {
	if args := (mssqlCreds{}).passwordArgs(); args != nil {
		t.Fatal("empty password should yield no -P arg")
	}
}

func TestBinlogStatusRunFailure(t *testing.T) {
	if _, _, err := errMgr(t, "mysql").BinlogStatus(); err == nil {
		t.Fatal("mysql failure should propagate")
	}
}

func TestBinlogBackupErrorBranches(t *testing.T) {
	// FLUSH failure.
	if _, err := errMgr(t, "mysql").BinlogBackup(); err == nil {
		t.Fatal("flush failure should propagate")
	}
	// binlog dir missing → unreadable files are skipped by design
	// (binlog purged), returns empty list without error.
	old := binlogDataDir
	binlogDataDir = filepath.Join(t.TempDir(), "missing")
	defer func() { binlogDataDir = old }()
	files, err := errMgr(t, "").BinlogBackup()
	if err != nil {
		t.Fatalf("missing binlog dir should skip, not fail: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("expected no copied files, got %v", files)
	}
}

func TestQuotaSetMkdirFailure(t *testing.T) {
	m := errMgr(t, "")
	dangling := filepath.Join(t.TempDir(), "gone")
	if err := os.Symlink(filepath.Join(t.TempDir(), "nope"), dangling); err != nil {
		t.Skip("symlink unavailable")
	}
	m.BackupDir = dangling
	if err := m.QuotaSet(QuotaConfig{Action: "notify"}); err == nil {
		t.Fatal("MkdirAll failure should propagate")
	}
}

func TestQuotaCheckRunFailure(t *testing.T) {
	if _, _, err := errMgr(t, "mysql").QuotaCheck("mysql"); err == nil {
		t.Fatal("size query failure should propagate")
	}
	if _, _, err := errMgr(t, "psql").QuotaCheck("postgresql"); err == nil {
		t.Fatal("size query failure should propagate")
	}
}
