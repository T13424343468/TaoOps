#!/usr/bin/env bash
# FR-B4-3 文件搜索实弹验收：真实文件系统目录树——按名命中、按内容命中（行号+预览）、
# 扩展名过滤、二进制跳过、限流截断、深度剪枝、恶意扩展名归一。
# 用法：search-live-fire.sh [root_dir]；默认 /root/workspace/.local/testenv/files-search
set -euo pipefail
ROOT_DIR="${1:-/root/workspace/.local/testenv/files-search}"
mkdir -p "$ROOT_DIR"
export TAOOPS_FILES_LIVE=1 TAOOPS_SEARCH_ROOT="$ROOT_DIR"
export PATH="/root/workspace/.local/go/bin:$PATH"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
echo "[$(date '+%F %T')] == WP25 files.search live-fire 开始（root=$ROOT_DIR）=="
go test ./internal/modules/files/ -run TestSearchLiveFire -v 2>&1 | tee /tmp/search-live-fire.log | grep -E "PASS|FAIL|ok " | sed 's/^/    /'
go test ./internal/modules/files/ -run TestSearchLiveFire > /dev/null
echo "[$(date '+%F %T')] == files.search live-fire: ALL PASS ==="
echo "LIVE-FIRE-OK"
