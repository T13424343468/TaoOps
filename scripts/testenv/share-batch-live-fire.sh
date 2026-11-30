#!/usr/bin/env bash
# FR-B4-4/5/6 文件扩展实弹验收：外链生成/取件/过期/撤销全链→批量多文件
# 乱序分块上传合并字节级比对→大文本分页读取还原。
# 用法：share-batch-live-fire.sh [root_dir]；默认 /root/workspace/.local/testenv/files-search
set -euo pipefail
ROOT_DIR="${1:-/root/workspace/.local/testenv/files-search}"
mkdir -p "$ROOT_DIR"
export TAOOPS_FILES_LIVE=1 TAOOPS_SEARCH_ROOT="$ROOT_DIR"
export PATH="/root/workspace/.local/go/bin:$PATH"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
echo "[$(date '+%F %T')] == WP26 share/batch live-fire 开始（root=$ROOT_DIR）=="
go test ./internal/modules/files/ -run TestShareBatchLiveFire -v 2>&1 | tee /tmp/share-batch-live-fire.log | grep -E "PASS|FAIL|ok " | sed 's/^/    /'
go test ./internal/modules/files/ -run TestShareBatchLiveFire > /dev/null
echo "[$(date '+%F %T')] == share/batch live-fire: ALL PASS ==="
echo "LIVE-FIRE-OK"
