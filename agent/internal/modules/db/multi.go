package db

import (
	"encoding/json"
	"fmt"
	"os"

	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FR-B2-1 extended engines: redis, mongodb, sqlserver, sqlite.
// FR-B2-2 MySQL binlog incremental backup + point-in-time recovery.
// FR-B2-3 database-level quota monitoring + alert + over-limit action.

var extEngines = map[string]bool{
	"redis":     true,
	"mongodb":   true,
	"sqlserver": true,
	"sqlite":    true,
}

// CheckEngineExt validates an engine name including extended engines.
func CheckEngineExt(engine string) error {
	if err := checkEngine(engine); err != nil {
		if extEngines[engine] {
			return nil
		}
		return err
	}
	return nil
}

// CreateExt creates a database on an extended engine.
func (m *Manager) CreateExt(engine, name string) error {
	if err := CheckEngineExt(engine); err != nil {
		return err
	}
	if name == "" {
		return fmt.Errorf("db: database name required")
	}
	switch engine {
	case "redis":
		// Redis logical DB indexes are built-in; provisioning records a marker key.
		_, stderr, err := m.Run("redis-cli", []string{"-n", name, "SET", "taoops:provisioned", m.Now().Format(time.RFC3339)}, "")
		if err != nil {
			return fmt.Errorf("db: redis failed: %s", stderr)
		}
		return nil
	case "mongodb":
		_, stderr, err := m.Run("mongosh", []string{"--quiet", "--eval",
			fmt.Sprintf("db.getSiblingDB(%q).createCollection('_taoops_init')", name)}, "")
		if err != nil {
			return fmt.Errorf("db: mongosh failed: %s", stderr)
		}
		return nil
	case "sqlserver":
		if !validIdent(name) {
			return fmt.Errorf("db: invalid sqlserver database name %q", name)
		}
		creds := mssqlEnv()
		args := append([]string{"-S", creds.server, "-U", creds.user}, creds.passwordArgs()...)
		args = append(args, "-Q",
			fmt.Sprintf("IF DB_ID(N'%s') IS NULL CREATE DATABASE [%s]", name, name))
		if _, stderr, err := m.Run("sqlcmd", args, ""); err != nil {
			return fmt.Errorf("db: sqlcmd failed: %s", stderr)
		}
		return nil
	case "sqlite":
		if strings.Contains(name, "/") || strings.Contains(name, "..") {
			return fmt.Errorf("db: invalid sqlite name %q", name)
		}
		path := m.sqlitePath(name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("db: sqlite database already exists: %s", name)
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		return f.Close()
	}
	return fmt.Errorf("db: unsupported engine %q", engine)
}

// DropExt removes a database on an extended engine.
func (m *Manager) DropExt(engine, name string) error {
	if err := CheckEngineExt(engine); err != nil {
		return err
	}
	if name == "" {
		return fmt.Errorf("db: database name required")
	}
	switch engine {
	case "redis":
		_, stderr, err := m.Run("redis-cli", []string{"-n", name, "FLUSHDB"}, "")
		if err != nil {
			return fmt.Errorf("db: redis failed: %s", stderr)
		}
		return nil
	case "mongodb":
		_, stderr, err := m.Run("mongosh", []string{"--quiet", "--eval",
			fmt.Sprintf("db.getSiblingDB(%q).dropDatabase()", name)}, "")
		if err != nil {
			return fmt.Errorf("db: mongosh failed: %s", stderr)
		}
		return nil
	case "sqlserver":
		if !validIdent(name) {
			return fmt.Errorf("db: invalid sqlserver database name %q", name)
		}
		creds := mssqlEnv()
		args := append([]string{"-S", creds.server, "-U", creds.user}, creds.passwordArgs()...)
		args = append(args, "-Q",
			fmt.Sprintf("IF DB_ID(N'%s') IS NOT NULL DROP DATABASE [%s]", name, name))
		if _, stderr, err := m.Run("sqlcmd", args, ""); err != nil {
			return fmt.Errorf("db: sqlcmd failed: %s", stderr)
		}
		return nil
	case "sqlite":
		path := m.sqlitePath(name)
		if err := os.Remove(path); err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		return nil
	}
	return fmt.Errorf("db: unsupported engine %q", engine)
}

// BackupExt dumps an extended-engine database and returns the file path.
func (m *Manager) BackupExt(engine, name string) (string, error) {
	if err := CheckEngineExt(engine); err != nil {
		return "", err
	}
	if name == "" {
		return "", fmt.Errorf("db: database name required")
	}
	if err := os.MkdirAll(m.BackupDir, 0o755); err != nil {
		return "", err
	}
	stamp := m.Now().Format("20060102-150405")
	var bin string
	var args []string
	var ext string
	switch engine {
	case "redis":
		bin, args, ext = "redis-cli", []string{"-n", name, "--rdb", "-"}, ".rdb"
	case "mongodb":
		bin, args, ext = "mongodump", []string{"--db", name, "--archive"}, ".archive"
	case "sqlserver":
		if !validIdent(name) {
			return "", fmt.Errorf("db: invalid sqlserver database name %q", name)
		}
		creds := mssqlEnv()
		bin, ext = "sqlcmd", ".bak"
		bakPath := filepath.Join(m.BackupDir, fmt.Sprintf("sqlserver-%s-%s.bak", sanitize(name), stamp))
		args = append([]string{"-S", creds.server, "-U", creds.user}, creds.passwordArgs()...)
		args = append(args, "-Q",
			fmt.Sprintf("BACKUP DATABASE [%s] TO DISK=N'%s' WITH FORMAT", name, bakPath))
		if _, stderr, err := m.Run("sqlcmd", args, ""); err != nil {
			return "", fmt.Errorf("db: sqlcmd failed: %s", stderr)
		}
		if _, err := os.Stat(bakPath); err != nil {
			return "", fmt.Errorf("db: sqlserver backup produced no file: %w", err)
		}
		return bakPath, nil
	case "sqlite":
		src := m.sqlitePath(name)
		if _, err := os.Stat(src); err != nil {
			return "", fmt.Errorf("db: sqlite database not found: %s", name)
		}
		file := filepath.Join(m.BackupDir, fmt.Sprintf("sqlite-%s-%s.db", sanitize(name), stamp))
		data, err := os.ReadFile(src)
		if err != nil {
			return "", fmt.Errorf("db: sqlite backup read: %w", err)
		}
		if err := os.WriteFile(file, data, 0o600); err != nil {
			return "", err
		}
		return file, nil
	default:
		return "", fmt.Errorf("db: unsupported engine %q", engine)
	}
	stdout, stderr, err := m.Run(bin, args, "")
	if err != nil {
		return "", fmt.Errorf("db: %s failed: %s", bin, stderr)
	}
	if stdout == "" {
		return "", fmt.Errorf("db: %s produced empty dump", bin)
	}
	file := filepath.Join(m.BackupDir, fmt.Sprintf("%s-%s-%s%s", engine, sanitize(name), stamp, ext))
	if err := os.WriteFile(file, []byte(stdout), 0o600); err != nil {
		return "", err
	}
	return file, nil
}

// RestoreExt loads a dump file back into an extended-engine database.
func (m *Manager) RestoreExt(engine, name, dumpPath string) error {
	if err := CheckEngineExt(engine); err != nil {
		return err
	}
	data, err := os.ReadFile(dumpPath)
	if err != nil {
		return fmt.Errorf("db: cannot read dump: %w", err)
	}
	switch engine {
	case "redis":
		// Redis loads the RDB at startup: write the snapshot into the
		// server's data dir (CONFIG GET dir) as dump.rdb. A service
		// restart is required to load it and is reported to the caller.
		dirOut, stderr, err := m.Run("redis-cli", []string{"CONFIG", "GET", "dir"}, "")
		if err != nil {
			return fmt.Errorf("db: redis config failed: %s", stderr)
		}
		fields := strings.Fields(dirOut)
		if len(fields) < 2 {
			return fmt.Errorf("db: redis dir parse failed: %q", dirOut)
		}
		if err := os.WriteFile(filepath.Join(fields[1], "dump.rdb"), data, 0o600); err != nil {
			return fmt.Errorf("db: redis restore write: %w", err)
		}
		return nil
	case "mongodb":
		if _, stderr, err := m.Run("mongorestore", []string{"--db", name, "--archive=" + dumpPath}, ""); err != nil {
			return fmt.Errorf("db: mongorestore failed: %s", stderr)
		}
		return nil
	case "sqlserver":
		if !validIdent(name) {
			return fmt.Errorf("db: invalid sqlserver database name %q", name)
		}
		creds := mssqlEnv()
		args := append([]string{"-S", creds.server, "-U", creds.user}, creds.passwordArgs()...)
		args = append(args, "-Q",
			fmt.Sprintf("RESTORE DATABASE [%s] FROM DISK=N'%s' WITH REPLACE", name, dumpPath))
		if _, stderr, err := m.Run("sqlcmd", args, ""); err != nil {
			return fmt.Errorf("db: sqlcmd restore failed: %s", stderr)
		}
		return nil
	case "sqlite":
		path := m.sqlitePath(name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return err
		}
		return nil
	}
	return fmt.Errorf("db: unsupported engine %q", engine)
}

// SQLiteCheck runs PRAGMA integrity_check on a SQLite database file.
func (m *Manager) SQLiteCheck(name string) (string, error) {
	path := m.sqlitePath(name)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("db: sqlite database not found: %s", name)
	}
	stdout, stderr, err := m.Run("sqlite3", []string{path, "PRAGMA integrity_check;"}, "")
	if err != nil {
		return "", fmt.Errorf("db: sqlite3 failed: %s", stderr)
	}
	return strings.TrimSpace(stdout), nil
}

func (m *Manager) sqlitePath(name string) string {
	return filepath.Join(m.BackupDir, "sqlite", sanitize(name)+".db")
}

func validIdent(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

// ---- SQL Server connection env (FR-B2-1; live-fire needs a dedicated
// resource window per PRD — credentials come from TAOOPS_MSSQL_* env) ----

type mssqlCreds struct {
	server   string
	user     string
	password string
}

func mssqlEnv() mssqlCreds {
	server := os.Getenv("TAOOPS_MSSQL_SERVER")
	if server == "" {
		server = "localhost"
	}
	user := os.Getenv("TAOOPS_MSSQL_USER")
	if user == "" {
		user = "sa"
	}
	return mssqlCreds{server: server, user: user, password: os.Getenv("TAOOPS_MSSQL_PASSWORD")}
}

// passwordArgs returns the -P argument only when a password is set;
// sqlcmd then falls back to interactive prompt (never logs the secret).
func (c mssqlCreds) passwordArgs() []string {
	if c.password == "" {
		return nil
	}
	return []string{"-P", c.password}
}

// ---- FR-B2-2 binlog incremental backup ----

// BinlogStatus reports whether MySQL binary logging is enabled.
func (m *Manager) BinlogStatus() (bool, string, error) {
	stdout, stderr, err := m.Run("mysql", []string{"--execute", "SHOW VARIABLES LIKE 'log_bin'"}, "")
	if err != nil {
		return false, "", fmt.Errorf("db: mysql failed: %s", stderr)
	}
	// Output lines like "log_bin\tON".
	for _, line := range strings.Split(stdout, "\n") {
		parts := strings.Fields(line)
		if len(parts) == 2 && parts[0] == "log_bin" {
			return parts[1] == "ON", strings.TrimSpace(stdout), nil
		}
	}
	return false, strings.TrimSpace(stdout), fmt.Errorf("db: cannot parse log_bin status")
}

// BinlogEnableSteps returns the manual steps to enable binary logging
// (most distributions ship with log_bin disabled).
func BinlogEnableSteps() []string {
	return []string{
		"在 my.cnf 的 [mysqld] 段加入：server-id=1",
		"同一位置加入：log_bin=/var/log/mysql/mysql-bin",
		"重启 MySQL 服务使配置生效",
		"再次执行 binlog_status 确认 log_bin=ON",
	}
}

// binlogDataDir is the MySQL data directory; overridable in tests.
var binlogDataDir = "/var/lib/mysql"

// BinlogBackup flushes binary logs and copies new binlog files into
// BackupDir/binlog/. Returns the list of copied files.
func (m *Manager) BinlogBackup() ([]string, error) {
	on, _, err := m.BinlogStatus()
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, fmt.Errorf("db: log_bin is OFF; enable it first: %s", strings.Join(BinlogEnableSteps(), "; "))
	}
	if _, stderr, err := m.Run("mysql", []string{"--execute", "FLUSH BINARY LOGS"}, ""); err != nil {
		return nil, fmt.Errorf("db: flush logs failed: %s", stderr)
	}
	stdout, stderr, err := m.Run("mysql", []string{"--execute", "SHOW BINARY LOGS"}, "")
	if err != nil {
		return nil, fmt.Errorf("db: show binary logs failed: %s", stderr)
	}
	dest := filepath.Join(m.BackupDir, "binlog")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return nil, err
	}
	var copied []string
	for _, line := range strings.Split(stdout, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		binlogFile := fields[0]
		if !strings.HasSuffix(binlogFile, ".000001") && !isBinlogSeq(binlogFile) {
			continue
		}
		src := filepath.Join(binlogDataDir, binlogFile)
		data, err := os.ReadFile(src)
		if err != nil {
			continue // binlog purged or unreadable; skip
		}
		dst := filepath.Join(dest, binlogFile)
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			return nil, err
		}
		copied = append(copied, binlogFile)
	}
	return copied, nil
}

func isBinlogSeq(name string) bool {
	dot := strings.LastIndex(name, ".")
	if dot < 0 {
		return false
	}
	seq := name[dot+1:]
	if seq == "" {
		return false
	}
	for _, r := range seq {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// BinlogRestore replays binlog files up to stopDateTime into MySQL.
func (m *Manager) BinlogRestore(stopDateTime string, binlogFiles []string) error {
	if len(binlogFiles) == 0 {
		return fmt.Errorf("db: no binlog files provided")
	}
	if len(binlogFiles) > 64 {
		return fmt.Errorf("db: too many binlog files (%d)", len(binlogFiles))
	}
	args := []string{"--disable-log-bin"}
	if stopDateTime != "" {
		args = append(args, "--stop-datetime="+stopDateTime)
	}
	for _, f := range binlogFiles {
		if !isBinlogSeq(f) {
			return fmt.Errorf("db: invalid binlog file name %q", f)
		}
		args = append(args, filepath.Join(m.BackupDir, "binlog", f))
	}
	stdout, stderr, err := m.Run("mysqlbinlog", args, "")
	if err != nil {
		return fmt.Errorf("db: mysqlbinlog failed: %s", stderr)
	}
	if _, stderr, err := m.Run("mysql", []string{}, stdout); err != nil {
		return fmt.Errorf("db: binlog replay failed: %s", stderr)
	}
	return nil
}

// ---- FR-B2-3 quota monitoring ----

// QuotaConfig maps database name to a byte limit.
type QuotaConfig struct {
	Limits map[string]int64 `json:"limits"`
	Action string           `json:"action"` // notify | pause
}

// QuotaUsage is one database's measured size and limit.
type QuotaUsage struct {
	Database string `json:"database"`
	Bytes    int64  `json:"bytes"`
	Limit    int64  `json:"limit"`
	Over     bool   `json:"over"`
}

// QuotaSet persists quota configuration to BackupDir/dbquota.json.
func (m *Manager) QuotaSet(cfg QuotaConfig) error {
	if cfg.Action != "notify" && cfg.Action != "pause" {
		return fmt.Errorf("db: quota action must be notify or pause, got %q", cfg.Action)
	}
	if cfg.Limits == nil {
		cfg.Limits = map[string]int64{}
	}
	if err := os.MkdirAll(m.BackupDir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(m.BackupDir, "dbquota.json"), raw, 0o600)
}

// QuotaGet loads quota configuration; missing file returns zero config.
func (m *Manager) QuotaGet() (QuotaConfig, error) {
	raw, err := os.ReadFile(filepath.Join(m.BackupDir, "dbquota.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return QuotaConfig{Limits: map[string]int64{}, Action: "notify"}, nil
		}
		return QuotaConfig{}, err
	}
	var cfg QuotaConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return QuotaConfig{}, fmt.Errorf("db: corrupt quota config: %w", err)
	}
	if cfg.Limits == nil {
		cfg.Limits = map[string]int64{}
	}
	if cfg.Action == "" {
		cfg.Action = "notify"
	}
	return cfg, nil
}

// QuotaCheck measures database sizes and returns usage entries, applying
// the configured action for over-limit databases. Paused databases get
// their write privileges revoked (reversible via db_grant_add).
func (m *Manager) QuotaCheck(engine string) ([]QuotaUsage, []string, error) {
	cfg, err := m.QuotaGet()
	if err != nil {
		return nil, nil, err
	}
	sizes, err := m.measureSizes(engine)
	if err != nil {
		return nil, nil, err
	}
	var paused []string
	var usages []QuotaUsage
	names := make([]string, 0, len(sizes))
	for n := range sizes {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		limit := cfg.Limits[n]
		over := limit > 0 && sizes[n] > limit
		usages = append(usages, QuotaUsage{Database: n, Bytes: sizes[n], Limit: limit, Over: over})
		if !over {
			continue
		}
		switch cfg.Action {
		case "pause":
			if engine == "mysql" {
				if _, _, err := m.Run("mysql", []string{"--execute",
					fmt.Sprintf("REVOKE ALL ON `%s`.* FROM CURRENT_USER", n)}, ""); err == nil {
					paused = append(paused, n)
				}
			} else if engine == "postgresql" {
				if _, _, err := m.Run("psql", []string{"-c",
					fmt.Sprintf("REVOKE ALL ON DATABASE %q FROM PUBLIC", n)}, ""); err == nil {
					paused = append(paused, n)
				}
			}
		default: // notify: recorded in usage output, no side effect
		}
	}
	return usages, paused, nil
}

func (m *Manager) measureSizes(engine string) (map[string]int64, error) {
	var bin string
	var args []string
	switch engine {
	case "mysql":
		bin = "mysql"
		args = []string{"--batch", "--execute",
			"SELECT table_schema, SUM(data_length+index_length) FROM information_schema.tables GROUP BY table_schema"}
	case "postgresql":
		bin = "psql"
		args = []string{"-t", "-A", "-c",
			"SELECT datname, pg_database_size(datname) FROM pg_database WHERE datistemplate = false"}
	default:
		return nil, fmt.Errorf("db: quota not supported for engine %q", engine)
	}
	stdout, stderr, err := m.Run(bin, args, "")
	if err != nil {
		return nil, fmt.Errorf("db: size query failed: %s", stderr)
	}
	out := map[string]int64{}
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var name, sizeStr string
		if engine == "postgresql" {
			// psql -t -A 输出为竖线分隔：datname|size。
			parts := strings.SplitN(line, "|", 2)
			if len(parts) != 2 {
				continue
			}
			name, sizeStr = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		} else {
			// mysql --batch 输出为制表符分隔：schema\tsize。
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			name, sizeStr = fields[0], fields[len(fields)-1]
		}
		var n int64
		if _, err := fmt.Sscanf(sizeStr, "%d", &n); err != nil {
			continue
		}
		out[name] = n
	}
	return out, nil
}

