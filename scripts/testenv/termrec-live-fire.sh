#!/usr/bin/env bash
# FR-B7-1 终端录像审计实弹验收：真实 shell 会话（/bin/sh 管道执行真实命令）
# 输出落盘为 asciicast v2 录像 → 分页回放逐字节比对 → 完整性校验 →
# 篡改检测（翻 1 字节必判破）→ 桥输出形状（base64 页）复核。
# 用法：termrec-live-fire.sh
set -euo pipefail
export TAOOPS_TERMREC_LIVE=1
export PATH="/root/workspace/.local/go/bin:$PATH"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
# 靶场目录轮次间回收：脏录像会让 entries 断言失败
rm -rf /root/workspace/.local/testenv/termrec
mkdir -p /root/workspace/.local/testenv/termrec
echo "[$(date '+%F %T')] == WP30 term-recording live-fire 开始 =="
go test ./internal/modules/term/ -run TestTermRecordingLiveFire -v 2>&1 | tee /tmp/termrec-live-fire.log | grep -E "PASS|FAIL|ok |LIVE-FIRE" | sed 's/^/    /'
# 二次静默确认前同样回收靶场，避免脏录像断言失败
rm -rf /root/workspace/.local/testenv/termrec
mkdir -p /root/workspace/.local/testenv/termrec
go test ./internal/modules/term/ -run TestTermRecordingLiveFire > /dev/null
echo "[$(date '+%F %T')] == term-recording live-fire: ALL PASS ==="
echo "LIVE-FIRE-OK"
