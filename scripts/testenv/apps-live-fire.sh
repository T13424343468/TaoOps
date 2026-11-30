#!/usr/bin/env bash
# FR-B9-1 统一软件管理实弹验收：真实 dpkg 列表→真实卸载（沙箱小包 sl）→版本切换（真实符号链接）。
# 服务启停（systemctl）沙箱无 systemd，实弹受限，如实标注（单测桩覆盖）。
set -euo pipefail
DATA_DIR="${1:-/root/workspace/.local/testenv/apps}"
export TAOOPS_APPS_LIVE=1 TAOOPS_APPS_VERSIONS_DIR="$DATA_DIR/versions"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"

# 准备真实卸载靶：装小包 sl（已装则幂等跳过）
if ! dpkg -s sl > /dev/null 2>&1; then
  apt-get install -y -qq sl > /dev/null 2>&1 || { echo "[FAIL] apt-get install sl"; exit 1; }
fi
dpkg -s sl > /dev/null 2>&1 || { echo "[FAIL] sl not installed"; exit 1; }
echo "[PASS] 卸载靶就绪（sl 已装）"

cd "$MOD_ROOT/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"
go test ./internal/modules/apps/ -run TestAppsLiveFire -v 2>&1 | grep -E "PASS|FAIL|SKIP|ok " | sed 's/^/    /'
go test ./internal/modules/apps/ -run TestAppsLiveFire > /dev/null
echo "==== apps live-fire: ALL PASS ===="
