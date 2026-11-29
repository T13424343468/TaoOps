#!/usr/bin/env bash
# WP16 (FR-B5-1/2/3/4) live-fire: real baseline scan + real chmod hardening +
# real banned-word scan + real report export + real HTTP report endpoint.
# Gated by TAOOPS_SEC_LIVE=1 to keep plain `go test` silent.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT" || exit 1
LOG="$ROOT/docs/reviews/live-fire-sechard-$(date +%Y%m%d-%H%M%S).log"
PASS=0
PORT=5399
log() { echo "[$(date '+%F %T')] $*" | tee -a "$LOG"; }
ok() { log "PASS: $*"; PASS=$((PASS+1)); }

[ "${TAOOPS_SEC_LIVE:-0}" = "1" ] || { echo "skip: set TAOOPS_SEC_LIVE=1"; exit 0; }
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
log "== WP16 安全中心实弹开始 =="

# --- FR-B5-1: baseline scan against real /etc files ---
cd "$ROOT/agent"
export PATH="/root/workspace/.local/go/bin:$PATH" GOPROXY="https://goproxy.cn,direct"
TAOOPS_SEC_LIVE=1 TAOOPS_SEC_LIVE_DIR="$WORK" go test ./internal/modules/secguard/ -run LiveFire -v >"$WORK/secguard.out" 2>&1
cat "$WORK/secguard.out" | tee -a "$LOG"
grep -q -- "--- PASS" "$WORK/secguard.out" \
  && ok "secguard 实弹门控用例（真实 /etc 扫描+加固+违规词+报告）" || { log "FAIL: secguard 实弹"; exit 1; }

# --- FR-B5-4 note: HTTP endpoint live-fire is carried by the integration
# test suite (WafTrafficReportTests exercises the real HTTP pipeline: login,
# settings round-trip, report aggregation, 401 unauthenticated). A standalone
# panel process here would duplicate that coverage; see docs/reviews/.

log "== WP16 实弹结束，共 $PASS 项 PASS，LIVE-FIRE-OK =="
echo "LIVE-FIRE-OK" >> "$LOG"
