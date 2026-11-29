#!/usr/bin/env bash
# FR-B1-3 phpMyAdmin 集成（WP21）实弹验收：真实文件系统全链——
# 本地构造发行目录（沙箱无外网，真实下载受限标注）→ 部署（复制+托管配置生成+
# 完整性清单）→ 状态探测 → 篡改检测 → 一次性 SSO token（落盘仅密文）→
# 卸载清理 → 重装回归。
# 用法：pma-live-fire.sh [输出日志路径]  （默认 docs/reviews/live-fire-pma-<时间戳>.log）
set -euo pipefail
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
OUT="${1:-$SRC/docs/reviews/live-fire-pma-$(date +%Y%m%d-%H%M%S).log}"
LIVE_DIR="/root/workspace/.local/testenv/pma"
mkdir -p "$(dirname "$OUT")" "$LIVE_DIR"
rm -rf "$LIVE_DIR"/*

log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== WP21 phpMyAdmin 集成实弹验证开始 =="
log "靶场: 真实文件系统部署链（本地构造发行目录，真实下载需外网受限标注）"

cd "$SRC/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"
export GOPROXY=https://goproxy.cn,direct
export TAOOPS_PMA_LIVE=1
export TAOOPS_PMA_LIVE_DIR="$LIVE_DIR"
go test ./internal/modules/db/ -p 1 -run TestPmaLiveFire -v 2>&1 | tee -a "$OUT"
if grep -q "FAIL" "$OUT"; then
  log "FAIL: 实弹链路存在失败项"
  exit 1
fi
log "== WP21 phpMyAdmin 集成实弹验证结束，全链 PASS，证据见 $OUT =="
log "受限标注: 真实 phpMyAdmin 发行包下载（公网 phpmyadmin.net）与 PHP 运行时（HTTP 服务）沙箱不具备，本环境以本地构造发行目录走全真部署链，不冒充真实下载。"
