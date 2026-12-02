#!/usr/bin/env bash
# FR-B1-2 PHP 多版本实弹验收：ondrej PPA 双版本真实共存（8.1/8.3）→
# 版本探测 → 扩展列表真查 → 双版本真实执行 → php-fpm 双进程真起 → sock 落位。
# 用法：php-versions-live-fire.sh [输出日志路径]
set -euo pipefail
OUT="${1:-/tmp/php-versions.log}"
export DEBIAN_FRONTEND=noninteractive
log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

log "== FR-B1-2 PHP 多版本实弹验证开始 =="
sudo apt-get update -qq
sudo apt-get install -y -qq software-properties-common
sudo add-apt-repository -y ppa:ondrej/php
sudo apt-get update -qq
sudo apt-get install -y -qq php8.1-cli php8.1-fpm php8.1-curl php8.3-cli php8.3-fpm php8.3-curl

log "-- 双版本共存探测 --"
v1="$(php8.1 -r 'echo PHP_VERSION;')"
v3="$(php8.3 -r 'echo PHP_VERSION;')"
log "php8.1=$v1 php8.3=$v3"
case "$v1" in 8.1*) ;; *) log "FAIL: php8.1 version $v1"; exit 1;; esac
case "$v3" in 8.3*) ;; *) log "FAIL: php8.3 version $v3"; exit 1;; esac

log "-- 扩展列表真查（curl 双版本在位）--"
php8.1 -m | grep -q curl || { log "FAIL: php8.1 curl missing"; exit 1; }
php8.3 -m | grep -q curl || { log "FAIL: php8.3 curl missing"; exit 1; }

log "-- 双版本真实执行 --"
echo '<?php echo "live-ok-81";' | php8.1 | grep -q live-ok-81 || { log "FAIL: php8.1 exec"; exit 1; }
echo '<?php echo "live-ok-83";' | php8.3 | grep -q live-ok-83 || { log "FAIL: php8.3 exec"; exit 1; }

log "-- php-fpm 双进程真起 --"
sudo systemctl start php8.1-fpm php8.3-fpm
sudo systemctl is-active php8.1-fpm | grep -q active || { log "FAIL: fpm 8.1 not active"; exit 1; }
sudo systemctl is-active php8.3-fpm | grep -q active || { log "FAIL: fpm 8.3 not active"; exit 1; }
pgrep -a php-fpm | tee -a "$OUT"
ls /run/php/ | tee -a "$OUT" | grep -q "php-fpm8.1.sock" || { log "FAIL: fpm 8.1 sock missing"; exit 1; }
ls /run/php/ | grep -q "php-fpm8.3.sock" || { log "FAIL: fpm 8.3 sock missing"; exit 1; }

log "== FR-B1-2 PHP 多版本实弹验证结束，全链 PASS，证据见 $OUT =="
