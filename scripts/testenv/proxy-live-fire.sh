#!/usr/bin/env bash
# FR-B1-5 反向代理（WP12）实弹验收：真实文件系统建站 → site.proxy add（缓存/头改写/移除头）→
# 渲染 nginx location 证据落盘 → update 替换上游 → 备份留痕 → 强制校验失败回滚 → delete 清空。
# 沙箱无真实 nginx，nginx -t 语法校验受限，走桩校验（括号平衡）并如实标注（渲染为纯函数，单测覆盖）。
# 用法：proxy-live-fire.sh [输出日志路径]  （默认 docs/reviews/live-fire-proxy-<时间戳>.log）
set -euo pipefail
export PATH="/root/workspace/.local/go/bin:$PATH"
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
OUT="${1:-$SRC/docs/reviews/live-fire-proxy-$(date +%Y%m%d-%H%M%S).log}"
DATA_DIR="/root/workspace/.local/testenv/proxy"
mkdir -p "$(dirname "$OUT")" "$DATA_DIR"
rm -rf "$DATA_DIR"/* "$DATA_DIR"/.[!.]* 2>/dev/null || true

log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== WP12 反向代理实弹验证开始 =="
log "靶场: 真实文件系统 $DATA_DIR（conf/ + backups/）"
if command -v nginx > /dev/null 2>&1; then
  log "靶场: 真实 nginx $(nginx -v 2>&1) 在位，走真实 nginx -t 校验"
else
  log "[受限] 沙箱无 nginx 二进制，nginx -t 语法校验不可用；走桩校验（括号平衡），渲染逻辑为纯函数，单测覆盖"
fi

export TAOOPS_PROXY_LIVE=1 TAOOPS_PROXY_LIVE_DIR="$DATA_DIR"
cd "$SRC/agent"
log "执行 TestProxyLiveFire 全链（建站→add→渲染断言→update→备份→回滚→delete）"
go test ./internal/modules/site/ -run TestProxyLiveFire -v -count=1 2>&1 | tee -a "$OUT" | grep -E "PASS|FAIL|SKIP|ok " | sed 's/^/    /'
go test ./internal/modules/site/ -run TestProxyLiveFire -count=1 > /dev/null
log "落盘证据: conf/ 与 backups/ 内容抽样"
ls -la "$DATA_DIR/conf" "$DATA_DIR/backups" 2>&1 | tee -a "$OUT"
log "渲染配置抽样（.proxy-validate/）："
cat "$DATA_DIR"/conf/.proxy-validate/*.conf 2>/dev/null | tee -a "$OUT" || true
log "== WP12 反向代理实弹验证结束，证据见 $OUT =="
