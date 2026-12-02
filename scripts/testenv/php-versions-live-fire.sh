#!/usr/bin/env bash
# FR-B1-2 PHP 多版本实弹验收：发行版 PHP 与 Docker 官方 php:8.3 真实共存（runner 上
# ondrej PPA 对 26.04 已冻结且无 8.3，Docker 镜像是同机第二套真实 PHP 二进制）→
# 版本探测（两版本必须不同）→ 扩展列表真查 → 双版本真实执行 → php-fpm 真进程。
# 用法：php-versions-live-fire.sh [输出日志路径]
set -euo pipefail
OUT="${1:-/tmp/php-versions.log}"
export DEBIAN_FRONTEND=noninteractive
log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== FR-B1-2 PHP 多版本实弹验证开始 =="
sudo apt-get update -qq
sudo apt-get install -y -qq php-cli php-fpm php-curl asciinema
sudo systemctl start php*-fpm 2>/dev/null || sudo service php*-fpm start || true

log "-- 双版本共存探测 --"
vd="$(php -r 'echo PHP_VERSION;')"
docker pull -q php:8.3-cli >/dev/null
v3="$(docker run --rm php:8.3-cli php -r 'echo PHP_VERSION;')"
log "distro php=$vd docker php=$v3"
case "$v3" in 8.3*) ;; *) log "FAIL: docker php version $v3"; exit 1;; esac
[ "$vd" != "$v3" ] || { log "FAIL: distro php $vd same as docker 8.3 — no real coexistence"; exit 1; }

log "-- 扩展列表真查（curl 双版本在位）--"
php -m | grep -q curl || { log "FAIL: distro php curl missing"; exit 1; }
docker run --rm php:8.3-cli php -m | grep -q curl || { log "FAIL: docker php curl missing"; exit 1; }

log "-- 双版本真实执行 --"
echo '<?php echo "live-ok-distro";' | php | grep -q live-ok-distro || { log "FAIL: distro php exec"; exit 1; }
docker run --rm php:8.3-cli php -r 'echo "live-ok-83";' | grep -q live-ok-83 || { log "FAIL: docker php exec"; exit 1; }

log "-- php-fpm 真进程（发行版 fpm + Docker 8.3 fpm）--"
pgrep -a php-fpm | tee -a "$OUT" || { log "FAIL: no distro php-fpm process"; exit 1; }
docker run -d --name php83-fpm-live php:8.3-fpm >/dev/null
sleep 3
docker ps --filter name=php83-fpm-live --format '{{.Names}} {{.Status}}' | tee -a "$OUT" | grep -q php83-fpm-live || { log "FAIL: docker fpm not running"; docker rm -f php83-fpm-live || true; exit 1; }
docker exec php83-fpm-live php -v | head -1 | tee -a "$OUT"
docker rm -f php83-fpm-live >/dev/null

log "== FR-B1-2 PHP 多版本实弹验证结束，全链 PASS，证据见 $OUT =="
