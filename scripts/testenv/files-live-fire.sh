#!/usr/bin/env bash
# FR-B4-1/B4-2 文件管理扩展实弹验收：真实分块上传合并字节级比对→分页下载还原→
# 回收站删除/恢复/彻底删除/定期清理全链。
# 用法：files-live-fire.sh [data_dir]；默认 /root/workspace/.local/testenv/files
set -euo pipefail
DATA_DIR="${1:-/root/workspace/.local/testenv/files}"
mkdir -p "$DATA_DIR"
export TAOOPS_FILES_LIVE=1 TAOOPS_FILES_DIR="$DATA_DIR"
export PATH="/root/workspace/.local/go/bin:$PATH"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
echo "[$(date '+%F %T')] == WP24 files live-fire 开始 =="
go test ./internal/modules/files/ -run TestFilesLiveFire -v 2>&1 | tee /tmp/files-live-fire.log | grep -E "PASS|FAIL|ok " | sed 's/^/    /'
go test ./internal/modules/files/ -run TestFilesLiveFire > /dev/null
echo "[$(date '+%F %T')] == files live-fire: ALL PASS ==="
echo "LIVE-FIRE-OK"
