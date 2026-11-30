#!/usr/bin/env bash
# FR-B5-5 离线 IP 库实弹验收：真实文件系统规则保存→热加载→最长前缀匹配→内置表钉住→报表聚合→篡改恢复。
# 用法：geoip-live-fire.sh [conf_dir]；默认 /root/workspace/.local/testenv/geoip
set -euo pipefail
CONF_DIR="${1:-/root/workspace/.local/testenv/geoip}"
mkdir -p "$CONF_DIR"
export TAOOPS_GEOIP_LIVE=1 TAOOPS_GEOIP_RULES="$CONF_DIR/rules.json"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"
go test ./internal/modules/geoip/ -run TestGeoIpLiveFire -v 2>&1 | grep -E "PASS|FAIL|SKIP|ok " | sed 's/^/    /' || true
go test ./internal/modules/geoip/ -run TestGeoIpLiveFire > /dev/null
echo "==== geoip live-fire: ALL PASS ===="
