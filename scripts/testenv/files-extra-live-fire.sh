#!/usr/bin/env bash
# FR-B4-1/2/6 文件扩展实弹验收：分块上传断点续传（中断→续传→组装→字节比对）、
# 回收站（删→列→恢复→清空→定期清理）、在线编辑器（大文本回写+备份+Markdown）。
# 用法：files-extra-live-fire.sh [输出日志路径]
set -euo pipefail
OUT="${1:-/tmp/files-extra.log}"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"

echo "== FR-B4-1/2/6 文件扩展实弹验证开始 ==" | tee -a "$OUT"
go run scripts/live-fire/files_extra_live_fire.go 2>&1 | tee -a "$OUT"
echo "==== files-extra live-fire: ALL PASS ====" | tee -a "$OUT"
