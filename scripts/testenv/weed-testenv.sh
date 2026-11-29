#!/usr/bin/env bash
# SeaweedFS 4.55 测试环境实弹靶（B2-4 S3 兼容口径，裁定记录见 docs/resource-v14-boundary.md）
# 用法: weed-testenv.sh start|stop|smoke|restart
# 端口约定: master 19300 / volume 19301 / filer 19302 / s3 19303 (gRPC 自动 +10000)
# 已知坑(实测 2026-11-29):
#  1) 沙箱常驻服务占用 8080/18081 且自动重生 -> 必须用 193xx 段
#  2) master 异常重启触发 "volume growth frozen" 安全态 -> 启动后无条件 weed shell volume.growth.resume
#  3) volume 必须显式 -max=N, 默认 0 会无可写卷
set -u
BASE="$(cd "$(dirname "$0")" && pwd)"
BIN="${WEED_BIN:-/root/workspace/.local/testenv/weed/weed}"
DATA="${WEED_DATA:-/root/workspace/.local/testenv/weed/data}"
VER="4.55"
M=19300; V=19301; F=19302; S=19303
LOG="$DATA/logs"

ensure_bin() {
  [ -x "$BIN" ] && return 0
  mkdir -p "$(dirname "$BIN")"
  echo "[weed-testenv] downloading seaweedfs $VER ..."
  curl -sL -o "$BASE/.weed/weed.tgz" "https://github.com/seaweedfs/seaweedfs/releases/download/$VER/linux_amd64.tar.gz" \
    && tar xzf "$BASE/.weed/weed.tgz" -C "$BASE/.weed" weed \
    && chmod +x "$BIN" || { echo "download failed"; return 1; }
}

wait_http() { # url timeout_s
  local i=0; while [ $i -lt "$2" ]; do
    curl -s -m 2 -o /dev/null "$1" && return 0
    sleep 1; i=$((i+1))
  done; return 1
}

start() {
  ensure_bin || return 1
  mkdir -p "$DATA" "$LOG" "$DATA/v" "$DATA/f"
  if curl -s -m 2 -o /dev/null "http://127.0.0.1:$M/cluster/status"; then echo "already running"; return 0; fi
  setsid "$BIN" master  -port=$M -mdir="$DATA/m"            >"$LOG/master.log" 2>&1 &
  wait_http "http://127.0.0.1:$M/cluster/status" 20 || { echo "master failed"; tail -3 "$LOG/master.log"; return 1; }
  setsid "$BIN" volume  -port=$V -max=100 -ip=127.0.0.1 -dir="$DATA/v" -mserver=localhost:$M >"$LOG/volume.log" 2>&1 &
  sleep 3
  ( cd "$DATA/f" && setsid "$BIN" filer -port=$F -master=localhost:$M )       >"$LOG/filer.log" 2>&1 &
  wait_http "http://127.0.0.1:$F/" 20 || { echo "filer failed"; tail -3 "$LOG/filer.log"; return 1; }
  setsid "$BIN" s3      -port=$S -filer=localhost:$F        >"$LOG/s3.log"     2>&1 &
  wait_http "http://127.0.0.1:$S/" 20 || { echo "s3 failed"; tail -3 "$LOG/s3.log"; return 1; }
  # 防御性解除卷增长冻结(未冻结时报错无害)
  printf 'volume.growth.resume\nexit\n' | "$BIN" shell -master=localhost:$M >/dev/null 2>&1 || true
  sleep 2
  echo "S3 test target up: http://127.0.0.1:$S (creds test/test, data $DATA)"
}

stop() {
  pkill -x weed 2>/dev/null
  for i in $(seq 1 15); do pgrep -x weed >/dev/null || break; sleep 1; done
  pgrep -x weed >/dev/null && { pkill -9 -x weed 2>/dev/null; sleep 1; }
  echo "stopped"
}

smoke() {
  PY=/usr/bin/python3.12; [ -x "$PY" ] || PY=python3
  "$PY" - "$S" <<'PYEOF'
import sys, boto3
from botocore.config import Config
port = sys.argv[1]
s3 = boto3.client('s3', endpoint_url=f'http://127.0.0.1:{port}',
    aws_access_key_id='test', aws_secret_access_key='test', region_name='us-east-1',
    config=Config(retries={'max_attempts':2}, connect_timeout=3, read_timeout=10))
try: s3.create_bucket(Bucket='taoops-smoke')
except Exception: pass
s3.put_object(Bucket='taoops-smoke', Key='smoke.bin', Body=b'taoops-smoke-payload')
r = s3.get_object(Bucket='taoops-smoke', Key='smoke.bin')
assert r['Body'].read() == b'taoops-smoke-payload'
print('SMOKE OK: put/get roundtrip verified')
PYEOF
}

case "${1:-}" in
  start) start ;;
  stop) stop ;;
  restart) stop; sleep 1; start ;;
  smoke) smoke ;;
  *) echo "usage: $0 start|stop|smoke|restart"; exit 2 ;;
esac
