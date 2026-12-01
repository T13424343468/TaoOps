#!/usr/bin/env bash
# FR-B2-1 云真机 PostgreSQL/MongoDB 实弹验收（multidb 沙箱受限项补齐）：
# PG：createdb→真实写入→pg_dump 备份→dropdb→restore→数据一致比对→清理；
# Mongo：mongosh 真实写入→读回比对→索引→drop。
# 依赖：真实 PostgreSQL 与 MongoDB 服务端（云真机安装），psql/pg_dump/mongosh 在位。
# 用法：pg-mongo-live-fire.sh
set -euo pipefail
OUT=/tmp/pg-mongo-live-fire.log
: > "$OUT"
log(){ echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== WP28b PG/Mongo live-fire 开始 =="

for bin in psql pg_dump createdb dropdb mongosh; do
  command -v "$bin" >/dev/null 2>&1 || { log "FAIL: $bin 未安装"; exit 1; }
done
log "① psql/pg_dump/mongosh 二进制在位"

# ---------- PostgreSQL 全链 ----------
PGDB="taoops_pg_live_$$"
PGDB_R="${PGDB}_restore"
log "② PG: 建库 $PGDB"
sudo -u postgres createdb "$PGDB"
log "③ PG: 真实写入"
sudo -u postgres psql -q -d "$PGDB" -c "CREATE TABLE live_fire(id int PRIMARY KEY, val text);" \
  -c "INSERT INTO live_fire VALUES (1,'alpha'),(2,'beta'),(3,'伽马');"
log "④ PG: pg_dump 备份"
sudo -u postgres pg_dump "$PGDB" > /tmp/pg_live_dump.sql
wc -l /tmp/pg_live_dump.sql
log "⑤ PG: dropdb 后还原"
sudo -u postgres dropdb "$PGDB"
sudo -u postgres createdb "$PGDB_R"
sudo -u postgres psql -q -d "$PGDB_R" < /tmp/pg_live_dump.sql
GOT="$(sudo -u postgres psql -tA -d "$PGDB_R" -c "SELECT string_agg(id::text || ':' || val, ',' ORDER BY id) FROM live_fire")"
EXPECT="1:alpha,2:beta,3:伽马"
[ "$GOT" = "$EXPECT" ] || { log "FAIL: PG 还原比对不一致 got=[$GOT]"; exit 1; }
log "⑥ PG: 还原数据一致比对 PASS（$GOT）"
sudo -u postgres dropdb "$PGDB_R"
rm -f /tmp/pg_live_dump.sql

# ---------- MongoDB 全链 ----------
log "⑦ Mongo: mongosh 真实写入"
mongosh --quiet --eval '
  const db = db.getSiblingDB("taoops_live_fire");
  db.live_fire.drop();
  db.live_fire.insertMany([{_id:1, tag:"alpha"},{_id:2, tag:"beta"},{_id:3, tag:"伽马"}]);
  db.live_fire.createIndex({tag:1});
'
log "⑧ Mongo: 读回比对"
GOT_M="$(mongosh --quiet --eval '
  const r = db.getSiblingDB("taoops_live_fire").live_fire.find().sort({_id:1}).toArray();
  print(r.map(x => x._id + ":" + x.tag).join(","));
')"
EXPECT_M="1:alpha,2:beta,3:伽马"
[ "$GOT_M" = "$EXPECT_M" ] || { log "FAIL: Mongo 读回比对不一致 got=[$GOT_M]"; exit 1; }
log "⑨ Mongo: 读回比对 PASS（$GOT_M）"
mongosh --quiet --eval 'db.getSiblingDB("taoops_live_fire").dropDatabase()' >/dev/null

log "== WP28b PG/Mongo live-fire: ALL PASS =="
echo "LIVE-FIRE-OK"
