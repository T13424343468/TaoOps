#!/usr/bin/env bash
# FR-B6-1/B6-2 ACME 证书签发与自动部署（WP22）实弹验收：真实 pebble（ACME 测试服务器）
# + 桩 DNS（本地 UDP 应答 TXT 查询）→ 中控 AcmeClient 全真 ACME 协议对话
# （directory → newAccount → newOrder → DNS-01 挑战 → poll → finalize → 证书下载）→
# 证书落盘 → 自动部署到测试站点目录 → 篡改目标触发回滚 → 重部署自愈 → 清理。
# 用法：acme-live-fire.sh [输出日志路径]  （默认 docs/reviews/live-fire-acme-<时间戳>.log）
set -euo pipefail
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
OUT="${1:-$SRC/docs/reviews/live-fire-acme-$(date +%Y%m%d-%H%M%S).log}"
LIVE_DIR="/root/workspace/.local/testenv/acme"
mkdir -p "$(dirname "$OUT")" "$LIVE_DIR"
rm -rf "$LIVE_DIR"/*

log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== WP22 ACME 证书签发与自动部署实弹验证开始 =="
log "靶场: pebble(ACME 测试服务器, VA 指向桩 DNS) + 中控 AcmeClient 全真协议对话"

cd "$SRC/server"
export PATH="/root/workspace/.local/go/bin:$PATH"
export TAOOPS_ACME_LIVE=1
export TAOOPS_ACME_LIVE_DIR="$LIVE_DIR"
export PEBBLE_VA_NOSLEEP=1
export PEBBLE_WFE_NONCEREJECT=0
/root/workspace/.local/dotnet/dotnet test tests -p:ParallelizeTestCollections=false -m:1 \
  --filter "FullyQualifiedName~AcmeLiveFireTests" --logger "console;verbosity=detailed" 2>&1 | tee -a "$OUT"
if grep -q "FAIL" "$OUT"; then
  log "FAIL: 实弹链路存在失败项"
  exit 1
fi
log "== WP22 ACME 实弹验证结束，全链 PASS，证据见 $OUT =="
log "受限标注: 真实 Let's Encrypt 签发需公网 DNS 授权与 443 可达，沙箱不具备；本环境以 pebble(ACME 测试服务器)+桩 DNS(本地 UDP TXT 应答) 走全真 ACME 协议对话(DNS-01 真实验证)，不冒充真实签发。"
