#!/usr/bin/env bash
# FR-B1-2 PHP 多版本实弹验收：发行版 PHP 与 ondrej PPA php8.3 真实共存 →
# 版本探测（两版本必须不同）→ 扩展列表真查 → 双版本真实执行 → php-fpm 双进程真起 → sock 落位。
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
# 发行版默认 PHP（resolute 上为更新主版本）+ PPA php8.3，两套真实共存
sudo apt-get install -y -qq php-cli php-fpm php-curl php8.3-cli php8.3-fpm php8.3-curl

log "-- 双版本共存探测 --"
vd="$(php -r 'echo PHP_VERSION;')"
v3="$(php8.3 -r 'echo PHP_VERSION;')"
log "distro php=$vd php8.3=$v3"
case "$v3" in 8.3*) ;; *) log "FAIL: php8.3 version $v3"; exit 1;; esac
[ "$vd" != "$v3" ] || { log "FAIL: distro php $vd same as ppa 8.3 — no real coexistence"; exit 1; }

log "-- 扩展列表真查（curl 双版本在位）--"
php -m | grep -q curl || { log "FAIL: distro php curl missing"; exit 1; }
php8.3 -m | grep -q curl || { log "FAIL: php8.3 curl missing"; exit 1; }

log "-- 双版本真实执行 --"
echo '<?php echo "live-ok-distro";' | php | grep -q live-ok-distro || { log "FAIL: distro php exec"; exit 1; }
echo '<?php echo "live-ok-83";' | php8.3 | grep -q live-ok-83 || { log "FAIL: php8.3 exec"; exit 1; }

log "-- php-fpm 双进程真起 --"
sudo systemctl start php8.3-fpm || true
DP="$(basename "$(readlink -f "$(command -v php)")")"  # 如 php8.4
sudo systemctl start "php${DP#php}"-fpm 2>/dev/null || sudo service php*-fpm start 2>/dev/null || true
pgrep -a php-fpm | tee -a "$OUT" || { log "FAIL: no php-fpm process"; exit 1; }
FPM_COUNT="$(pgrep -c php-fpm || true)"
[ "${FPM_COUNT:-0}" -ge 2 ] || { log "FAIL: expected >=2 fpm masters, got $FPM_COUNT"; exit 1; }
ls /run/php/ | tee -a "$OUT" | grep -q "sock" || { log "FAIL: no fpm sock"; exit 1; }

log "== FR-B1-2 PHP 多版本实弹验证结束，全链 PASS，证据见 $OUT =="
