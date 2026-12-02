#!/usr/bin/env bash
# FR-B6-2 证书自动部署实弹验收：CertDeployService 真实 PEM（RSA 2048 自签）
# 部署链——校验→备份→写入→落盘校验→失败回滚，真实文件系统执行。
# 用法：certdeploy-live-fire.sh [输出日志路径]
set -euo pipefail
OUT="${1:-/tmp/certdeploy.log}"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$MOD_ROOT"
export PATH="/root/workspace/.local/dotnet:/root/workspace/.local/go/bin:$PATH"
export DOTNET_ROOT="/root/workspace/.local/dotnet"

echo "== FR-B6-2 证书自动部署实弹验证开始 ==" | tee -a "$OUT"
dotnet test server/tests/TaoOps.Server.Tests.csproj \
  --filter "FullyQualifiedName~CertDeployServiceTests" \
  -v minimal --nologo 2>&1 | tee -a "$OUT"
echo "==== certdeploy live-fire: ALL PASS ====" | tee -a "$OUT"
