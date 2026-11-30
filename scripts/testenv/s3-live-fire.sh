#!/usr/bin/env bash
# B2-4① 编码 WP2 实弹验证脚本：SeaweedFS 起靶 → S3BackupExecutor 全链（建桶→上传→落桶校验→恢复比对）→ 留证
# 用法: s3-live-fire.sh [输出日志路径]   （默认 docs/reviews/live-fire-s3backup-<date>.log）
# 依赖: weed-testenv.sh（起靶/收靶）、dotnet 10（/root/workspace/.local/dotnet）
set -euo pipefail
export PATH="/root/workspace/.local/go/bin:$PATH"
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
DOTNET="${DOTNET_ROOT:-/root/workspace/.local/dotnet}"
OUT="${1:-$SRC/docs/reviews/live-fire-s3backup-$(date +%Y%m%d-%H%M%S).log}"
mkdir -p "$(dirname "$OUT")"

log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== WP2 实弹验证开始 =="
log "起靶: weed-testenv.sh start"
"$BASE/weed-testenv.sh" start 2>&1 | tee -a "$OUT"
PIDS=$(pgrep -x weed || true)
trap '{ [ -n "${PIDS:-}" ] && "$BASE/weed-testenv.sh" stop; }' EXIT

log "靶场冒烟: weed-testenv.sh smoke"
"$BASE/weed-testenv.sh" smoke 2>&1 | tee -a "$OUT"

export TAOOPS_S3_LIVE_ENDPOINT="http://127.0.0.1:19303"
export TAOOPS_S3_LIVE_BUCKET="taoops-live"
log "执行 S3BackupExecutor 实弹全链（建桶→上传→落桶校验→恢复比对，dotnet test -m:1）"
( cd "$SRC/server" && "$DOTNET/dotnet" test tests/TaoOps.Server.Tests.csproj -m:1 --no-build --nologo \
    --filter "FullyQualifiedName~S3BackupLiveFireTests" ) 2>&1 | tee -a "$OUT"

log "== WP2 实弹验证结束，证据见 $OUT =="
