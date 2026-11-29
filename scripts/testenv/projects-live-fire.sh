#!/usr/bin/env bash
# FR-B1-4 运行时项目（WP18）实弹验收：真实 Node 项目创建 → 启动（异步脱离拉起）→
# 业务端口 HTTP 200 → kill 进程 → FR-B1-7 守护引擎拉起（新 pid 复核）→ 自启清单可查 →
# 停止（禁守护规则+杀进程）→ 删除。
# 用法：projects-live-fire.sh [输出日志路径] （默认 docs/reviews/live-fire-runtime-projects-<时间戳>.log）
set -euo pipefail
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
OUT="${1:-$SRC/docs/reviews/live-fire-runtime-projects-$(date +%Y%m%d-%H%M%S).log}"
DATA_DIR="/root/workspace/.local/testenv/runtime-projects"
mkdir -p "$(dirname "$OUT")" "$DATA_DIR"
rm -rf "$DATA_DIR"/*

log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== WP18 运行时项目实弹验证开始 =="
log "靶场: 真实 Node 进程 + 真实端口拨测 + FR-B1-7 守护引擎 $DATA_DIR"

export TAOOPS_RUNTIME_LIVE=1 TAOOPS_RUNTIME_LIVE_DIR="$DATA_DIR"
cd "$SRC/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"
log "执行 TestProjectsLiveFire 全链（创建→启动→HTTP 200→kill→守护拉起新 pid→自启清单→停止→删除）"
go test ./internal/modules/runtime/ -run TestProjectsLiveFire -v -count=1 -timeout 180s 2>&1 | tee -a "$OUT" | grep -E "live:|PASS|FAIL|SKIP|ok " | sed 's/^/    /'
go test ./internal/modules/runtime/ -run TestProjectsLiveFire -count=1 -timeout 180s > /dev/null
log "落盘证据: 项目定义与守护规则文件"
ls -la "$DATA_DIR/data/runtime" 2>&1 | tee -a "$OUT" || true
log "== WP18 运行时项目实弹验证结束，证据见 $OUT =="
