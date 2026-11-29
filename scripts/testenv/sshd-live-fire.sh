#!/usr/bin/env bash
# FR-B9-5 SSH 管理面实弹验证：真实 sshd 起靶 → Go live-fire 全链
# （实读配置→改端口→sshd -t→重启可达→回滚还原→密钥增删登录→日志解析→审计留证）。
# 用法: sshd-live-fire.sh [输出日志路径]
set -euo pipefail
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
GO=/root/workspace/.local/go/bin/go
OUT="${1:-$SRC/docs/reviews/live-fire-sshmgr-$(date +%Y%m%d-%H%M%S).log}"
mkdir -p "$(dirname "$OUT")"
log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== FR-B9-5 SSH 管理面实弹验证开始 =="
log "起靶: sshd-testenv.sh start"
"$BASE/sshd-testenv.sh" start 2>&1 | tee -a "$OUT"
trap '"$BASE/sshd-testenv.sh" stop >/dev/null 2>&1' EXIT

log "执行 sshmgr live-fire 全链（Go test，真实 sshd -t / ssh 回环登录）"
( cd "$SRC/agent" && export PATH=/root/workspace/.local/go/bin:$PATH GOPROXY=https://goproxy.cn,direct \
  && export TAOOPS_SSH_LIVE=1 SSHD_TESTENV_SCRIPT="$BASE/sshd-testenv.sh" \
  && "$GO" test -v -run TestSshmgrLiveFire ./internal/modules/sshmgr/ ) 2>&1 | tee -a "$OUT"

log "== FR-B9-5 实弹验证结束，证据见 $OUT =="
