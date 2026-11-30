#!/usr/bin/env bash
# FR-B1-6 站点调优（WP13）实弹验收：真实文件系统建站 → settings_set（base64 通道）→
# 配置渲染断言（gzip on/http2/301/auth_basic/禁目录）→ 重应用替换旧调优块 → 备份留痕 → settings_get 回读。
# 沙箱无真实 nginx，nginx -t 语法校验受限，如实标注（渲染为纯函数，单测覆盖）。
# 用法：sitesettings-live-fire.sh [输出日志路径]  （默认 docs/reviews/live-fire-sitesettings-<时间戳>.log）
set -euo pipefail
export PATH="/root/workspace/.local/go/bin:$PATH"
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
OUT="${1:-$SRC/docs/reviews/live-fire-sitesettings-$(date +%Y%m%d-%H%M%S).log}"
DATA_DIR="/root/workspace/.local/testenv/sitesettings"
mkdir -p "$(dirname "$OUT")" "$DATA_DIR"
rm -rf "$DATA_DIR"/*

log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== WP13 站点调优实弹验证开始 =="
log "靶场: 真实文件系统 $DATA_DIR（conf/ + backups/）"
log "[受限] 沙箱无 nginx 二进制，nginx -t 语法校验不可用；渲染逻辑为纯函数，单测覆盖"

export TAOOPS_SITE_LIVE=1 TAOOPS_SITE_LIVE_DIR="$DATA_DIR"
cd "$SRC/agent"
log "执行 TestSiteSettingsLiveFire 全链（建站→settings_set→渲染断言→重应用替换→备份→回读）"
go test ./internal/modules/site/ -run TestSiteSettingsLiveFire -v -count=1 2>&1 | tee -a "$OUT" | grep -E "PASS|FAIL|SKIP|ok " | sed 's/^/    /'
# 二次静默确认前回收靶场，避免脏状态断言失败
rm -rf "$DATA_DIR"
mkdir -p "$DATA_DIR"
go test ./internal/modules/site/ -run TestSiteSettingsLiveFire -count=1 > /dev/null
log "落盘证据: conf/ 与 backups/ 内容抽样"
ls -la "$DATA_DIR/conf" "$DATA_DIR/backups" 2>&1 | tee -a "$OUT"
log "== WP13 站点调优实弹验证结束，证据见 $OUT =="
