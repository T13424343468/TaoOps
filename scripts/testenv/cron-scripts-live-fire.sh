#!/usr/bin/env bash
# FR-B9-6 计划任务脚本库实弹验收：真实文件系统保存→运行（真实 /bin/sh）→运行日志→删除。
# 用法：cron-scripts-live-fire.sh [data_dir]；默认 /root/workspace/.local/testenv/cron-scripts
set -euo pipefail
DATA_DIR="${1:-/root/workspace/.local/testenv/cron-scripts}"
mkdir -p "$DATA_DIR"
export TAOOPS_CRON_SCRIPTS_LIVE=1 TAOOPS_CRON_SCRIPTS_DIR="$DATA_DIR"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"
go test ./internal/modules/cron/ -run TestCronScriptsLiveFire -v 2>&1 | grep -E "PASS|FAIL|ok " | sed 's/^/    /'
go test ./internal/modules/cron/ -run TestCronScriptsLiveFire > /dev/null
echo "==== cron-scripts live-fire: ALL PASS ===="
