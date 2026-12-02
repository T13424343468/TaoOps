#!/usr/bin/env bash
# FR-B9-2/B9-4 任务与工具箱实弹验收：真实 /proc 快照与进程查杀（tasks）；
# swap/IP/时区/DNS 真读写回环（toolbox，root 臂）。
# 用法：toolbox-tasks-live-fire.sh [输出日志路径]
set -euo pipefail
OUT="${1:-/tmp/toolbox-tasks.log}"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"

echo "== FR-B9-2/B9-4 任务与工具箱实弹验证开始 ==" | tee -a "$OUT"
go run scripts/live-fire/tasks_live_fire.go 2>&1 | tee -a "$OUT"
go run scripts/live-fire/toolbox_live_fire.go 2>&1 | tee -a "$OUT"
echo "==== toolbox-tasks live-fire: ALL PASS ====" | tee -a "$OUT"
