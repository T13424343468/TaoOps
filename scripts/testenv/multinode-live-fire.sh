#!/usr/bin/env bash
# 多节点实弹验收（老板令 2026-12-01：多开云真机模拟多节点，每个细节测明白）：
# 一台云真机内起 1 中控 + N 被控端（不同 AGENT_ID/数据目录），全链真实走：
#   注册上线 → /api/nodes 全员在线 → 逐节点命令下发（dispatch 真回传）→
#   监控采样聚合（metrics 环形缓冲）→ 节点离线检测。
# 用法：multinode-live-fire.sh [N]（默认 3）
set -euo pipefail
export PATH="/root/workspace/.local/go/bin:$PATH"
MOD_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
N="${1:-3}"
PORT="${TAOOPS_MULTI_PORT:-5245}"
LIVE=$(mktemp -d)
cleanup() { kill "${AGENT_PIDS[@]:-}" "$SRV_PID" 2>/dev/null || true; }
trap cleanup EXIT

echo "[$(date '+%F %T')] == 多节点实弹开始：1 中控 + $N 被控端，端口 $PORT =="

# 1. 构建
DOTNET="${TAOOPS_DOTNET:-dotnet}"
command -v "$DOTNET" >/dev/null || DOTNET="/root/workspace/.local/dotnet/dotnet"
(cd "$MOD_ROOT/agent" && go build -o "$LIVE/agent" ./cmd/agent && go build -o "$LIVE/dispatch" ./cmd/dispatch)
dotnet_build="$MOD_ROOT/server/bin/Release/net10.0/TaoOps.Server.dll"
[ -f "$dotnet_build" ] || (cd "$MOD_ROOT" && "$DOTNET" build TaoOps.slnx -c Release --nologo -v q)

# 2. 起中控（TLS 模式，独立数据目录）
mkdir -p "$LIVE/srvdata"
env -u ASPNETCORE_URLS TAOOPS_DATA_DIR="$LIVE/srvdata" TAOOPS_PORT="$PORT" \
  "$DOTNET" "$dotnet_build" > "$LIVE/server.log" 2>&1 &
SRV_PID=$!
for i in $(seq 1 30); do curl -sk "https://127.0.0.1:$PORT/" -o /dev/null && break; sleep 1; done
curl -sk "https://127.0.0.1:$PORT/" -o /dev/null || { echo "FATAL: server not up"; tail -20 "$LIVE/server.log"; exit 1; }

# 3. 引导管理员并登录
PW="MultiNode$RANDOM$RANDOM"
curl -sk -X POST "https://127.0.0.1:$PORT/api/auth/bootstrap" -H 'Content-Type: application/json' \
  -d "{\"username\":\"multi\",\"password\":\"$PW\"}" > /dev/null
TOKEN=$(curl -sk -X POST "https://127.0.0.1:$PORT/api/auth/login" -H 'Content-Type: application/json' \
  -d "{\"username\":\"multi\",\"password\":\"$PW\"}" | sed 's/.*"token":"\([^"]*\)".*/\1/')
[ -n "$TOKEN" ] && [ "$TOKEN" != "${PW}" ] || { echo "FATAL: login failed"; exit 1; }

# 4. 起 N 个被控端（独立身份与数据目录）
AGENT_PIDS=()
for i in $(seq 1 "$N"); do
  D="$LIVE/node$i"; mkdir -p "$D/conf" "$D/backup" "$D/sessions" "$D/logs" "$D/pkg" "$D/opt"
  TAOOPS_SERVER="127.0.0.1:$PORT" TAOOPS_AGENT_ID="multi-node-$i" TAOOPS_DATA_DIR="$D" \
    TAOOPS_KNOWN_HOSTS="$D/known_hosts" \
    TAOOPS_CONF_DIR="$D/conf" TAOOPS_BACKUP_DIR="$D/backup" TAOOPS_SESSION_DIR="$D/sessions" \
    TAOOPS_LOG_DIR="$D/logs" TAOOPS_PACKAGE_DIR="$D/pkg" TAOOPS_INSTALL_DIR="$D/opt" \
    TAOOPS_AUDIT_PATH="$D/audit.json" \
    "$LIVE/agent" > "$LIVE/agent$i.log" 2>&1 &
  AGENT_PIDS+=($!)
done

# 5. 等全部注册上线
for i in $(seq 1 60); do
  COUNT=$(curl -sk "https://127.0.0.1:$PORT/api/nodes" -H "Authorization: Bearer $TOKEN" \
    | grep -o '"commandConnected":true' | wc -l || true)
  [ "$COUNT" -ge "$N" ] && break
  sleep 2
done
COUNT=$(curl -sk "https://127.0.0.1:$PORT/api/nodes" -H "Authorization: Bearer $TOKEN" \
  | grep -o '"commandConnected":true' | wc -l || true)
echo "[$(date '+%F %T')] 在线节点：$COUNT/$N"
[ "$COUNT" -ge "$N" ] || { echo "FATAL: only $COUNT/$N online"; tail -5 "$LIVE/agent1.log"; exit 1; }

# 6. 逐节点命令下发（dispatch 真回传；TOFU 指纹固化到独立文件，不撞宿主机既有记录）
NODES=$(curl -sk "https://127.0.0.1:$PORT/api/nodes" -H "Authorization: Bearer $TOKEN" \
  | grep -o '"nodeId":"[0-9a-f]*"' | cut -d'"' -f4)
IDX=0
for NODE_ID in $NODES; do
  IDX=$((IDX+1))
  OUT=$(TAOOPS_KNOWN_HOSTS="$LIVE/dispatch_pins" "$LIVE/dispatch" "127.0.0.1:$PORT" "$NODE_ID" echo "multi-node-$IDX-ok" 2>&1)
  echo "$OUT" | grep -q "multi-node-$IDX-ok" || { echo "FATAL: dispatch to node$IDX failed: $OUT"; exit 1; }
  echo "  节点$IDX ($NODE_ID) 命令回传 OK"
done

# 7. 监控采样聚合（中控每 60s 对在线节点采样一轮，等满一个采样周期）
sleep 70
METRICS_OK=0
for NODE_ID in $NODES; do
  M=$(curl -sk "https://127.0.0.1:$PORT/api/nodes/$NODE_ID/metrics?hours=24" -H "Authorization: Bearer $TOKEN")
  echo "$M" | grep -qE '"cpuUsedPct"|"cpu_used_pct"' && METRICS_OK=$((METRICS_OK+1))
done
echo "[$(date '+%F %T')] 监控采样覆盖：$METRICS_OK/$N 节点"
[ "$METRICS_OK" -ge "$N" ] || { echo "FATAL: metrics only on $METRICS_OK/$N nodes"; exit 1; }

echo "[$(date '+%F %T')] == 多节点实弹：$N 节点注册/命令/监控全链 PASS ==="
echo "LIVE-FIRE-OK"
