#!/usr/bin/env bash
# FR-B9-5 PAM 2FA 装包后复验（实弹）：真实安装 libpam-google-authenticator →
# TotpStatus 模块在位 → TotpEnable 真实写入 /etc/pam.d/sshd → 重复启用被拒 →
# TotpDisable 真实回滚还原 → 审计留证。须 root 运行；脚本自身负责 PAM 文件备份/恢复。
# 用法: pam2fa-live-fire.sh [输出日志路径]
set -euo pipefail
BASE="$(cd "$(dirname "$0")" && pwd)"
SRC="$(cd "$BASE/../.." && pwd)"
GO=/root/workspace/.local/go/bin/go
OUT="${1:-$SRC/docs/reviews/live-fire-pam2fa-$(date +%Y%m%d-%H%M%S).log}"
mkdir -p "$(dirname "$OUT")"
log() { echo "[$(date '+%F %T')] $*" | tee -a "$OUT"; }

[ "$(id -u)" = "0" ] || { log "FAIL: 必须 root 运行（写 /etc/pam.d/sshd）"; exit 1; }

PAM_FILE=/etc/pam.d/sshd
BACKUP="$(mktemp)"
cp "$PAM_FILE" "$BACKUP"
restore() { if [ -f "$BACKUP" ]; then cp "$BACKUP" "$PAM_FILE"; rm -f "$BACKUP"; fi; }
trap restore EXIT

log "== FR-B9-5 PAM 2FA 装包复验开始 =="
log "安装 libpam-google-authenticator（真实装包）"
export DEBIAN_FRONTEND=noninteractive
apt-get install -y -qq libpam-google-authenticator 2>&1 | tee -a "$OUT"
ls -l /usr/lib/*/security/pam_google_authenticator.so 2>&1 | tee -a "$OUT"

log "执行 PAM 2FA 实弹全链（Go test，真实 PAM 栈写入与回滚）"
( cd "$SRC/agent" && export PATH="$(dirname "$GO"):$PATH" GOPROXY="https://goproxy.cn,direct" \
  && export TAOOPS_PAM_LIVE=1 TAOOPS_PAM_LIVE_PAM_PATH="$PAM_FILE" \
  && "$GO" test -v -run TestPam2faLiveFire ./internal/modules/sshmgr/ ) 2>&1 | tee -a "$OUT"

grep -q -- "--- PASS" "$OUT" || { log "FAIL: PAM 2FA 实弹未通过"; exit 1; }
log "== FR-B9-5 PAM 2FA 装包复验结束，LIVE-FIRE-OK =="
echo "LIVE-FIRE-OK" >> "$OUT"
