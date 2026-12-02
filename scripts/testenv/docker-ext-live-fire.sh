#!/usr/bin/env bash
# FR-B3-1~4 Docker 扩展实弹验收：真实 docker.sock——网络（建/连/断/删）、
# 卷（建/列/用量/删）、Compose（检/存/起/列/日志/停/删）、容器建站
# （域名→容器端口映射真落盘+卸载+防误删护栏）。
# 用法：docker-ext-live-fire.sh [输出日志路径]
set -euo pipefail
OUT="${1:-/tmp/docker-ext.log}"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT/agent"
export PATH="/root/workspace/.local/go/bin:$PATH"

echo "== FR-B3-1~4 Docker 扩展实弹验证开始 ==" | tee -a "$OUT"
go run scripts/live-fire/docker_ext_live_fire.go 2>&1 | tee -a "$OUT"
# 容器生命周期基线（既有门控实弹，同跑留证）
export TAOOPS_DOCKER_LIVE=1
go test ./internal/modules/docker/ -run TestDockerLiveFire -v -count=1 2>&1 | tee -a "$OUT"
echo "==== docker-ext live-fire: ALL PASS ====" | tee -a "$OUT"
