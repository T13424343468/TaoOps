#!/usr/bin/env bash
# FR-B7-4 + FR-B9-6 命令库与脚本库实弹验收：命令片段 CRUD+持久化重载+
# 一键运行（真实 term exec 管道）；计划任务脚本库 存/取/真执行/列/删。
# 用法：cmdlib-cronlib-live-fire.sh [输出日志路径]
set -euo pipefail
OUT="${1:-/tmp/cmdlib-cronlib.log}"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"

echo "== FR-B7-4/FR-B9-6 命令库与脚本库实弹验证开始 ==" | tee -a "$OUT"
go run scripts/live-fire/cmdlib_cronlib_live_fire.go 2>&1 | tee -a "$OUT"
echo "==== cmdlib-cronlib live-fire: ALL PASS ====" | tee -a "$OUT"
