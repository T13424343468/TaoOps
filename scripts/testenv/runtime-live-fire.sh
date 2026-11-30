#!/usr/bin/env bash
# FR-B1-7/B9-3 进程守护（WP14）实弹验收：真实 /proc 探测（自证存活）→ 真实受控拉起
# （脚本进程 spawn）→ 真实 kill 崩溃 → 守护再拉起（新 pid 复核）→ 注入防护拒绝 → 状态跨实例持久。
# 沙箱无 systemd：systemd 单元式守护受限，进程级守护如实标注。
# 用法：runtime-live-fire.sh [输出日志路径]  （默认 docs/reviews/live-fire-runtime-<时间戳>.log）
set -euo pipefail
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
OUT="${1:-$SRC/docs/reviews/live-fire-runtime-$(date +%Y%m%d-%H%M%S).log}"
DATA_DIR="/root/workspace/.local/testenv/runtime"
mkdir -p "$(dirname "$OUT")" "$DATA_DIR"
rm -rf "$DATA_DIR"/*

log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== WP14 进程守护实弹验证开始 =="
log "靶场: 真实 /proc + 真实进程拉起 $DATA_DIR"
log "[受限] 沙箱无 systemd，systemd 单元式守护不可用；进程级守护（/proc 探测+受控拉起）如实标注"

export TAOOPS_RUNTIME_LIVE=1 TAOOPS_RUNTIME_LIVE_DIR="$DATA_DIR"
cd "$SRC/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"
log "执行 TestGuardLiveFire 全链（/proc 自证→受控拉起→kill 崩溃→再拉起新 pid→注入拒绝→状态持久）"
go test ./internal/modules/runtime/ -run TestGuardLiveFire -v -count=1 -timeout 120s 2>&1 | tee -a "$OUT" | grep -E "PASS|FAIL|SKIP|ok " | sed 's/^/    /'
go test ./internal/modules/runtime/ -run TestGuardLiveFire -count=1 -timeout 120s > /dev/null
log "落盘证据: 守护规则与状态文件"
ls -la "$DATA_DIR/data/runtime" "$DATA_DIR/backups/runtime" 2>&1 | tee -a "$OUT" || true
log "== WP14 进程守护实弹验证结束，证据见 $OUT =="
