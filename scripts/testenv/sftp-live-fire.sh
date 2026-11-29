#!/usr/bin/env bash
# FR-B7-2 SFTP 连接与传输实弹验证：真实 sshd（WP3 靶）→ Go live-fire 全链
# （建连接→测试连通→真实上传→字节级比对→真实下载→比对→队列流转→取消路径）。
# 用法: sftp-live-fire.sh [输出日志路径]
set -euo pipefail
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
GO=/root/workspace/.local/go/bin/go
OUT="${1:-$SRC/docs/reviews/live-fire-sftp-$(date +%Y%m%d-%H%M%S).log}"
mkdir -p "$(dirname "$OUT")"
log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== FR-B7-2 SFTP 实弹验证开始 =="
log "起靶: sshd-testenv.sh start"
"$BASE/sshd-testenv.sh" start 2>&1 | tee -a "$OUT"
trap '"$BASE/sshd-testenv.sh" stop >/dev/null 2>&1' EXIT

log "执行 sftp live-fire 全链（真实 sftp 二进制对真实 sshd）"
( cd "$SRC/agent" && export PATH=/root/workspace/.local/go/bin:$PATH GOPROXY=https://goproxy.cn,direct \
  && export TAOOPS_SFTP_LIVE=1 SSHD_TESTENV_SCRIPT="$BASE/sshd-testenv.sh" \
  && "$GO" test -v -run TestSftpLiveFire ./internal/modules/sftp/ ) 2>&1 | tee -a "$OUT"

log "== FR-B7-2 实弹验证结束，证据见 $OUT =="
