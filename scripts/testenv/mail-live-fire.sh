#!/usr/bin/env bash
# FR-B11-1 自建邮局（WP20）实弹验收：真实 Postfix/Dovecot/OpenDKIM 全链——
# 一键配置（备份→校验→应用）→ 建两个真实邮箱账号 → 本机 SMTP 互发 →
# Maildir 收信回显 → DKIM 密钥生成与 DNS 记录文本输出 → 反垃圾基础设置在链 →
# 账号清理。外发投递依赖真实服务器+域名，环境受限如实标注，不在本脚本冒充。
# 用法：mail-live-fire.sh [输出日志路径]  （默认 docs/reviews/live-fire-mail-<时间戳>.log）
set -euo pipefail
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
OUT="${1:-$SRC/docs/reviews/live-fire-mail-$(date +%Y%m%d-%H%M%S).log}"
LIVE_DIR="/root/workspace/.local/testenv/mail"
mkdir -p "$(dirname "$OUT")" "$LIVE_DIR"
rm -rf "$LIVE_DIR"/*

log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== WP20 自建邮局实弹验证开始 =="
log "靶场: 真实 Postfix/Dovecot/OpenDKIM（本机）"

for bin in postfix dovecot opendkim-genkey; do
  command -v "$bin" >/dev/null 2>&1 || { log "FAIL: $bin 未安装"; exit 1; }
done
log "① Postfix/Dovecot/OpenDKIM 二进制在位"

cd "$SRC/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"
export GOPROXY=https://goproxy.cn,direct
export TAOOPS_MAIL_LIVE=1
export TAOOPS_MAIL_LIVE_DIR="$LIVE_DIR"
go test ./internal/modules/mail/ -p 1 -run TestMailLiveFire -v 2>&1 | tee -a "$OUT"
if grep -q "FAIL" "$OUT"; then
  log "FAIL: 实弹链路存在失败项"
  exit 1
fi
log "== WP20 自建邮局实弹验证结束，全链 PASS，证据见 $OUT =="
log "受限标注: 外发投递（公网 25 端口出站与真实域名 DNS 生效）需真实服务器+域名，本环境不冒充。"
