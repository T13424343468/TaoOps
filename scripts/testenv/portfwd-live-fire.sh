#!/usr/bin/env bash
# FR-B7-3 端口转发实弹验收：真实 TCP 全链——真实 HTTP 后端 → Go 原生转发器 → 客户端只见监听侧，
# 含占位地址校验拒绝、启停、StopAll。命令库（FR-B7-4）真实落盘与真实 shell 执行
# 已由 term 包常规用例覆盖（t.TempDir 真实文件系统 + cmd_run 走真实会话 exec 管道）。
# 门控：TAOOPS_PORTFWD_LIVE=1，普通单测静默跳过。
set -euo pipefail
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"
export TAOOPS_PORTFWD_LIVE=1
go test ./internal/modules/term/ -run TestPortFwdLiveFire -v 2>&1 | grep -E "PASS|FAIL|SKIP|ok " | sed 's/^/    /' || true
go test ./internal/modules/term/ -run TestPortFwdLiveFire > /dev/null
echo "==== portfwd live-fire: ALL PASS ===="
