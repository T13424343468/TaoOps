#!/usr/bin/env bash
# LIVE-FIRE push (FR-B10-1): 真实 HTTP 全链——建 log 渠道→建模板 webhook 渠道→/api/push/test 触发→
# 推送日志核验（log 渠道落盘、模板渲染）→列渠道→删渠道。零成本口径：webhook 外发无资源，如实标注受限。
set -u
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR/../../server"
BASE=http://127.0.0.1:5299
TS=$(date +%Y%m%d-%H%M%S)
LOG="$SCRIPT_DIR/live-fire-push-$TS.log"
PASS=0; FAIL=0
say() { echo "$@" | tee -a "$LOG"; }
ck() { # ck <desc> <expected> <actual>
  if [ "$2" = "$3" ]; then say "PASS $1 (got $3)"; PASS=$((PASS+1));
  else say "FAIL $1 (want $2 got $3)"; FAIL=$((FAIL+1)); fi
}

say "# LIVE-FIRE push $TS base=$BASE"

## 启动服务（独立数据目录，避免污染既有数据）
DATA_DIR=$(mktemp -d)
PORT=5299
export PATH=/root/workspace/.local/dotnet:$PATH
ASPNETCORE_URLS=http://127.0.0.1:$PORT TAOOPS_INSECURE=1 TAOOPS_DATA_DIR=$DATA_DIR \
  dotnet bin/Debug/net10.0/TaoOps.Server.dll >/tmp/push-live-server.log 2>&1 &
SRV=$!
trap 'kill $SRV 2>/dev/null; rm -rf "$DATA_DIR"' EXIT
for i in $(seq 1 40); do curl -s -o /dev/null --max-time 2 $BASE/ && break; sleep 0.5; done

## bootstrap & login
code=$(curl -s -o /tmp/pl.out -w '%{http_code}' -X POST $BASE/api/auth/bootstrap -H 'Content-Type: application/json' -d '{"username":"wp10admin","password":"LiveFire#2026"}')
ck "bootstrap admin" 200 "$code"
code=$(curl -s -o /tmp/pl.out -w '%{http_code}' -X POST $BASE/api/auth/login -H 'Content-Type: application/json' -d '{"username":"wp10admin","password":"LiveFire#2026"}')
ck "login" 200 "$code"
TOKEN=$(grep -o '"token":"[^"]*"' /tmp/pl.out | cut -d'"' -f4)
AUTH="Authorization: Bearer $TOKEN"

## 建 log 渠道（零成本兜底，无 URL 免 SSRF）
resp=$(curl -s -H "$AUTH" -X POST $BASE/api/push/channels -H 'Content-Type: application/json' -d '{"name":"livefire-log","type":"log","template":"[{{level}}] {{node}} {{detail}}"}')
say "log channel: $resp"
CID_LOG=$(echo "$resp" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)
[ -n "$CID_LOG" ] && ck "log channel created" ok ok || ck "log channel created" ok missing

## 建模板 webhook 渠道（指向本地回环白名单外——SSRF 应拒绝，验证守卫仍在）
code=$(curl -s -o /tmp/pl.out -w '%{http_code}' -H "$AUTH" -X POST $BASE/api/push/channels -H 'Content-Type: application/json' -d '{"name":"livefire-hook","type":"webhook","url":"http://169.254.169.254/x","template":"{{title}}"}')
ck "webhook ssrf guard rejects non-whitelisted" 400 "$code"

## 触发测试推送（log 渠道）
code=$(curl -s -o /tmp/pl.out -w '%{http_code}' -H "$AUTH" -X POST $BASE/api/push/test -H 'Content-Type: application/json' -d "{\"channelId\":\"$CID_LOG\"}")
ck "push test log channel" 200 "$code"
say "test resp: $(cat /tmp/pl.out)"

## 推送日志核验：log 渠道落盘且 Ok
sleep 0.5
entry=$(curl -s -H "$AUTH" "$BASE/api/push/log?channelId=$CID_LOG")
say "push log: $entry"
echo "$entry" | grep -q '"ok":true' && ck "log entry ok=true" ok ok || ck "log entry ok=true" ok missing
echo "$entry" | grep -q '"url":"(log)"' && ck "log entry url=(log)" ok ok || ck "log entry url=(log)" ok missing

## 渠道列表含 type/template
lst=$(curl -s -H "$AUTH" $BASE/api/push/channels)
say "channels: $lst"
echo "$lst" | grep -q '"type":"log"' && ck "channel type persisted" ok ok || ck "channel type persisted" ok missing
echo "$lst" | grep -q '\[{{level}}\] {{node}} {{detail}}' && ck "template persisted" ok ok || ck "template persisted" ok missing

## 删渠道
code=$(curl -s -o /dev/null -w '%{http_code}' -H "$AUTH" -X DELETE $BASE/api/push/channels/$CID_LOG)
ck "delete channel" 200 "$code"

## webhook 外发受限如实标注
say "LIMITED: webhook outbound not live-fired (no external endpoint resource; SSRF guard verified 400 above; payload rendering unit-tested)"

if [ $FAIL -eq 0 ]; then say "LIVE-FIRE-OK push"; else say "LIVE-FIRE-FAILED push ($FAIL)"; exit 1; fi
