#!/usr/bin/env bash
# FR-B10-3 主题定制（WP19）实弹验收：真实服务进程（dotnet run）→ 真实 HTTP 全链——
# 未登录 401 → 登录 → GET 默认主题 → 非法色 400 → PUT 合法主题 → GET 回显 →
# theme.json 落盘核验 → 重启进程后 GET 仍为新值（持久）→ 审计留痕。
# 用法：themes-live-fire.sh [输出日志路径]  （默认 docs/reviews/live-fire-themes-<时间戳>.log）
set -euo pipefail
export PATH="/root/workspace/.local/go/bin:$PATH"
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
OUT="${1:-$SRC/docs/reviews/live-fire-themes-$(date +%Y%m%d-%H%M%S).log}"
DATA_DIR="/root/workspace/.local/testenv/themes"
PORT=5173
mkdir -p "$(dirname "$OUT")" "$DATA_DIR"
rm -rf "$DATA_DIR"/*

log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== WP19 主题定制实弹验证开始 =="
log "靶场: 真实服务进程 + 真实 HTTP $DATA_DIR"

export TAOOPS_DATA_DIR="$DATA_DIR"
export PATH="/root/workspace/.local/dotnet:$PATH"
cd "$SRC/server"

cleanup() { [[ -n "${SRV_PID:-}" ]] && kill "$SRV_PID" 2>/dev/null || true; }
trap cleanup EXIT

log "启动真实服务进程（端口 $PORT）"
TAOOPS_PORT=$PORT dotnet run --no-build > "$DATA_DIR/server.log" 2>&1 &
SRV_PID=$!
for i in $(seq 1 60); do
  if curl -skf "https://127.0.0.1:$PORT/api/health" > /dev/null 2>&1 || curl -skf "https://127.0.0.1:$PORT/" > /dev/null 2>&1; then
    break
  fi
  sleep 1
done
log "服务进程就绪 (pid $SRV_PID)"

# ① 未登录 PUT → 401
CODE=$(curl -sk -o /dev/null -w "%{http_code}" -X PUT "https://127.0.0.1:$PORT/api/themes" \
  -H "Content-Type: application/json" -d '{"themeColor":"#00b96b","darkMode":false}')
log "① 未登录 PUT → $CODE（期望 401）"
[[ "$CODE" == "401" ]] || { log "FAIL: 未登录应 401"; exit 1; }

# ② 登录（bootstrap 管理员）
LOGIN=$(curl -sk -X POST "https://127.0.0.1:$PORT/api/auth/login" \
  -H "Content-Type: application/json" -d '{"username":"admin","password":"taoops-admin"}')
TOKEN=$(echo "$LOGIN" | python3 -c "import sys,json;print(json.load(sys.stdin).get('token',''))" 2>/dev/null || true)
if [[ -z "$TOKEN" ]]; then
  # bootstrap 后重试一次（LoginAdminAsync 401 先 bootstrap 再重登的既有口径）
  curl -sk -X POST "https://127.0.0.1:$PORT/api/auth/bootstrap" -H "Content-Type: application/json" \
    -d '{"username":"admin","password":"taoops-admin"}' > /dev/null || true
  LOGIN=$(curl -sk -X POST "https://127.0.0.1:$PORT/api/auth/login" \
    -H "Content-Type: application/json" -d '{"username":"admin","password":"taoops-admin"}')
  TOKEN=$(echo "$LOGIN" | python3 -c "import sys,json;print(json.load(sys.stdin).get('token',''))")
fi
log "② 登录取得 token（长度 ${#TOKEN}）"
[[ -n "$TOKEN" ]] || { log "FAIL: 登录失败"; exit 1; }
AUTH="Authorization: Bearer $TOKEN"

# ③ GET 默认主题
DEF=$(curl -sk "https://127.0.0.1:$PORT/api/themes" -H "$AUTH")
log "③ 默认主题: $DEF（期望 #1677ff / dark=true）"
echo "$DEF" | grep -q '"theme_color":"#1677ff"' || { log "FAIL: 默认主题色不符"; exit 1; }

# ④ 非法色 → 400
CODE=$(curl -sk -o /dev/null -w "%{http_code}" -X PUT "https://127.0.0.1:$PORT/api/themes" \
  -H "$AUTH" -H "Content-Type: application/json" -d '{"themeColor":"green","darkMode":false}')
log "④ 非法主题色 → $CODE（期望 400）"
[[ "$CODE" == "400" ]] || { log "FAIL: 非法色应 400"; exit 1; }

# ⑤ PUT 合法主题 → 200 + 回显
PUT=$(curl -sk -X PUT "https://127.0.0.1:$PORT/api/themes" -H "$AUTH" -H "Content-Type: application/json" \
  -d '{"themeColor":"#00b96b","darkMode":false}')
log "⑤ PUT 合法主题: $PUT"
echo "$PUT" | grep -q '"theme_color":"#00b96b"' || { log "FAIL: PUT 回显不符"; exit 1; }

# ⑥ theme.json 落盘核验
log "⑥ 落盘证据: $(cat "$DATA_DIR/theme.json" | tr -d '\n')"
grep -q "00b96b" "$DATA_DIR/theme.json" || { log "FAIL: theme.json 未落盘"; exit 1; }

# ⑦ 重启进程后 GET 仍为新值（持久；会话随进程重启失效，重登取新 token）
kill "$SRV_PID"; wait "$SRV_PID" 2>/dev/null || true
TAOOPS_PORT=$PORT dotnet run --no-build > "$DATA_DIR/server2.log" 2>&1 &
SRV_PID=$!
for i in $(seq 1 60); do
  curl -skf "https://127.0.0.1:$PORT/" > /dev/null 2>&1 && break
  sleep 1
done
LOGIN2=$(curl -sk -X POST "https://127.0.0.1:$PORT/api/auth/login" \
  -H "Content-Type: application/json" -d '{"username":"admin","password":"taoops-admin"}')
TOKEN=$(echo "$LOGIN2" | python3 -c "import sys,json;print(json.load(sys.stdin).get('token',''))")
AUTH="Authorization: Bearer $TOKEN"
AFTER=$(curl -sk "https://127.0.0.1:$PORT/api/themes" -H "$AUTH")
log "⑦ 重启后回读: $AFTER（期望 #00b96b / dark=false）"
echo "$AFTER" | grep -q '"theme_color":"#00b96b"' && echo "$AFTER" | grep -q '"dark_mode":false' \
  || { log "FAIL: 重启后主题未持久"; exit 1; }

# ⑧ 审计留痕
AUDIT=$(curl -sk "https://127.0.0.1:$PORT/api/audit" -H "$AUTH")
echo "$AUDIT" | grep -q "settings.theme" || { log "FAIL: 审计无 settings.theme"; exit 1; }
log "⑧ 审计留痕: settings.theme 事件在链"

log "== WP19 主题定制实弹验证结束，全链 PASS，证据见 $OUT =="
