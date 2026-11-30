#!/usr/bin/env bash
# FR-B8-1/2 监控报表实弹验收：真实 SQLite 落盘（重启不丢）+ 真实 HTTP 全链（引导→登录→趋势查询→日报）。
# 由 dotnet test 驱动真实 Kestrel 测试服务与真实 Microsoft.Data.Sqlite，证据以 LIVE-FIRE-OK 输出留痕。
set -euo pipefail
export PATH="/root/workspace/.local/go/bin:$PATH"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
export PATH="/root/workspace/.local/dotnet:$PATH"

cd "$MOD_ROOT"
dotnet test server/tests -v q --nologo -m:1 \
  --filter "FullyQualifiedName~TrendStoreTests|FullyQualifiedName~TrendEndpointLiveFireTests|FullyQualifiedName~TrendSamplerWiringTests" \
  2>&1 | tee /tmp/trends-live-fire.log | grep -E "Passed!|Failed!" | sed 's/^/    /'

grep -q "Failed:     0" /tmp/trends-live-fire.log || { echo "[FAIL] trends live-fire"; exit 1; }
echo "==== trends live-fire: LIVE-FIRE-OK ===="
