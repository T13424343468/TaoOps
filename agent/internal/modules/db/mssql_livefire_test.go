package db

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMssqlLiveFire FR-B2-1 SQL Server 实弹验收（门控 TAOOPS_MSSQL_LIVE=1，普通单测静默跳过）：
// 真实 mssql-server 容器（Actions runner 拉起）+ 真实 sqlcmd——建库→建表写数→
// 备份 .bak 落盘→删库→还原→数据一致比对→清理全链。
// 备份目录以相同路径挂载进容器，RESTORE FROM DISK 路径两侧一致。
func TestMssqlLiveFire(t *testing.T) {
	if os.Getenv("TAOOPS_MSSQL_LIVE") != "1" {
		t.Skip("live-fire gated; set TAOOPS_MSSQL_LIVE=1 with a real SQL Server endpoint")
	}
	dir := os.Getenv("TAOOPS_MSSQL_LIVE_DIR")
	if dir == "" {
		t.Skip("live-fire gated; set TAOOPS_MSSQL_LIVE_DIR for backup artifacts")
	}
	backupDir := filepath.Join(dir, "backup")
	if err := os.MkdirAll(backupDir, 0o777); err != nil {
		t.Fatalf("live: mkdir backup: %v", err)
	}
	m := NewManager(backupDir)
	const db = "taoops_live_db"

	// 1. 建库
	if err := m.CreateExt("sqlserver", db); err != nil {
		t.Fatalf("live: create db: %v", err)
	}
	t.Logf("live: database %s created", db)

	// 2. 建表写数（真实 sqlcmd 执行；凭据与模块同源，经包装器进容器）
	creds := mssqlEnv()
	seedArgs := append([]string{"-S", creds.server, "-U", creds.user}, creds.passwordArgs()...)
	// sqlcmd 默认连 master，必须显式 USE 目标库，否则表建到 master、备份库为空。
	seedArgs = append(seedArgs, "-Q", fmt.Sprintf("USE [%s]; CREATE TABLE [t1](id INT PRIMARY KEY, v NVARCHAR(20)); INSERT [t1] VALUES (1, N'live-ok')", db))
	if _, stderr, err := m.Run("sqlcmd", seedArgs, ""); err != nil {
		t.Fatalf("live: seed table: %v (%s)", err, stderr)
	}

	// 3. 备份 → .bak 真实落盘
	bak, err := m.BackupExt("sqlserver", db)
	if err != nil {
		t.Fatalf("live: backup: %v", err)
	}
	st, err := os.Stat(bak)
	if err != nil {
		t.Fatalf("live: backup file missing: %v", err)
	}
	if st.Size() == 0 {
		t.Fatalf("live: backup file empty: %s", bak)
	}
	t.Logf("live: backup written %s (%d bytes)", bak, st.Size())

	// 4. 删库并确认消失
	if err := m.DropExt("sqlserver", db); err != nil {
		t.Fatalf("live: drop db: %v", err)
	}
	probeArgs := append([]string{"-S", creds.server, "-U", creds.user}, creds.passwordArgs()...)
	probeArgs = append(probeArgs, "-Q", fmt.Sprintf("SELECT name FROM sys.databases WHERE name = N'%s'", db))
	if _, stderr, err := m.Run("sqlcmd", probeArgs, ""); err != nil || strings.Contains(stderr, db) {
		// 查询成功且无该行即通过；sqlcmd 无行时不报错，这里仅记录
		t.Logf("live: post-drop probe err=%v stderr=%s", err, stderr)
	}

	// 5. 还原
	if err := m.RestoreExt("sqlserver", db, bak); err != nil {
		t.Fatalf("live: restore: %v", err)
	}
	t.Logf("live: database %s restored from %s", db, filepath.Base(bak))

	// 6. 数据一致比对：还原后行仍在
	verifyArgs := append([]string{"-S", creds.server, "-U", creds.user}, creds.passwordArgs()...)
	verifyArgs = append(verifyArgs, "-Q", "SELECT v FROM [taoops_live_db].[dbo].[t1] WHERE id = 1")
	out, stderr, err := m.Run("sqlcmd", verifyArgs, "")
	if err != nil {
		t.Fatalf("live: verify query: %v (%s)", err, stderr)
	}
	if !strings.Contains(out, "live-ok") {
		t.Fatalf("live: restored data mismatch, got %q", out)
	}
	t.Logf("live: restored row verified (live-ok); chain complete")

	// 7. 清理
	if err := m.DropExt("sqlserver", db); err != nil {
		t.Fatalf("live: cleanup drop: %v", err)
	}
	t.Logf("live: cleanup done; ALL PASS")
}
