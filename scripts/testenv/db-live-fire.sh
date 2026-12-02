#!/usr/bin/env bash
# FR-B2-2/B2-3 增量备份与配额实弹验收：真实 MySQL（mysqld 在位）→
# binlog 增量备份→灾难删库→时点恢复→数据比对；配额监控→超限标记→暂停动作真回收写权限。
# 用法：db-live-fire.sh [输出日志路径]
set -euo pipefail
OUT="${1:-/tmp/db-live.log}"
DATA_DIR="${2:-/tmp/db-live-data}"
mkdir -p "$DATA_DIR"
export TAOOPS_DB_LIVE=1
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"

echo "== FR-B2-2/B2-3 增量备份与配额实弹验证开始 ==" | tee -a "$OUT"
# mysqld 在位保障（runner 重启后服务可能未起）
sudo service mysql start || true
sleep 2
mysqladmin ping || { echo "FAIL: mysqld not running" | tee -a "$OUT"; exit 1; }

go test ./internal/modules/db/ -run 'TestMysqlBinlogLiveFire|TestMysqlQuotaLiveFire' -v 2>&1 | tee /tmp/db-live-verbose.log | grep -E "PASS|FAIL|ok " | sed 's/^/    /' | tee -a "$OUT"
go test ./internal/modules/db/ -run 'TestMysqlBinlogLiveFire|TestMysqlQuotaLiveFire' > /dev/null
echo "==== db live-fire: ALL PASS ====" | tee -a "$OUT"
