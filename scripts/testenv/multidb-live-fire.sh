#!/usr/bin/env bash
# FR-B2-1 多数据库实弹验收：SQLite 真实文件全链——建库→真实写入→备份→
# 完整性检查→删库→还原→数据一致比对→还原后完整性复核。
# MySQL/PostgreSQL/Redis/MongoDB/SQL Server 受沙箱包源限制无服务端二进制，
# 实弹标注受限（与 PRD B2-1 SQL Server 独立资源窗口口径一致），不冒充实弹。
# 用法：multidb-live-fire.sh
set -euo pipefail
export TAOOPS_DB_LIVE=1
export PATH="/root/workspace/.local/go/bin:$PATH"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
echo "[$(date '+%F %T')] == WP28 multi-db live-fire 开始 =="
go test ./internal/modules/db/ -run TestSQLiteLiveFire -v 2>&1 | tee /tmp/multidb-live-fire.log | grep -E "PASS|FAIL|ok " | sed 's/^/    /'
go test ./internal/modules/db/ -run TestSQLiteLiveFire > /dev/null
echo "[$(date '+%F %T')] == multi-db live-fire: ALL PASS ==="
echo "LIVE-FIRE-OK"
