#!/usr/bin/env bash
# FR-B9-5 SSH 管理面实弹靶：沙箱内真实 sshd（专用配置目录，端口 193xx 段）。
# 用法: sshd-testenv.sh start|stop|reload
# 端口约定: 初始 19330（live-fire 测试会改到 19331 再回滚验证）。
# 已知坑(实测 2026-11-29):
#  1) root 下 sshd 必须 mkdir -p /run/sshd（privilege separation 目录）
#  2) 配置里 HostKey/PidFile/AuthorizedKeysFile/日志 全部用绝对路径指向靶场目录
#  3) UsePAM no 简化（PAM 2FA 接线走 sshmgr 模块的独立路径，实弹受限标注）
#  4) /tmp 轮次间回收 → 靶场放 /root/workspace/.local/testenv/sshd/
set -u
BASE="$(cd "$(dirname "$0")" && pwd)"
BIN="/usr/sbin/sshd"
KEYGEN="/usr/bin/ssh-keygen"
DIR="${SSHD_TESTENV_DIR:-/root/workspace/.local/testenv/sshd}"
PORT="${SSHD_TESTENV_PORT:-19330}"
LOG="$DIR/sshd-test.log"
CFG="$DIR/sshd_config"
# 非 root 环境（如 CI runner）下 sshd 必须 root 起靶：privsep 用户读不了
# 靶场 authorized_keys，也无法为 root 会话 setuid（2026-12-01 云真机实跑暴露）。
SUDO=""
[ "$(id -u)" = 0 ] || SUDO=sudo

ensure_keys() {
  [ -f "$DIR/ssh_host_ed25519_key" ] || "$KEYGEN" -q -t ed25519 -N '' -f "$DIR/ssh_host_ed25519_key"
  [ -f "$DIR/client_ed25519_key" ] || "$KEYGEN" -q -t ed25519 -N '' -f "$DIR/client_ed25519_key"
}

write_config() { # $1=port
  cat > "$CFG" <<EOF
# TaoOps sshd 实弹靶配置（scripts/testenv/sshd-testenv.sh 生成）
Port $1
ListenAddress 127.0.0.1
HostKey $DIR/ssh_host_ed25519_key
PidFile $DIR/sshd.pid
AuthorizedKeysFile $DIR/authorized_keys
PermitRootLogin yes
PubkeyAuthentication yes
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
Subsystem sftp /usr/lib/openssh/sftp-server
StrictModes no
LogLevel VERBOSE
EOF
}

start() {
  [ -x "$BIN" ] || { echo "sshd not installed (apt-get install openssh-server)"; return 1; }
  mkdir -p "$DIR"
  $SUDO mkdir -p /run/sshd
  ensure_keys
  if [ -f "$DIR/sshd.pid" ] && $SUDO kill -0 "$(cat "$DIR/sshd.pid")" 2>/dev/null; then echo "already running"; return 0; fi
  write_config "$PORT"
  # 靶场公钥：客户端公钥入 authorized_keys
  cat "$DIR/client_ed25519_key.pub" > "$DIR/authorized_keys"
  chmod 600 "$DIR/authorized_keys" "$CFG"
  $SUDO "$BIN" -f "$CFG" -E "$LOG" || { echo "sshd start failed"; tail -3 "$LOG"; return 1; }
  sleep 1
  # 探活也走 $SUDO：非 root 下对 root 进程 kill -0 会 EPERM（2026-12-01 云真机实跑暴露）
  if $SUDO kill -0 "$(cat "$DIR/sshd.pid" 2>/dev/null)" 2>/dev/null; then
    echo "sshd test target up: port $PORT (cfg $CFG, log $LOG)"
  else
    echo "sshd test target died after start"; tail -10 "$LOG"; return 1
  fi
  # root 起靶后 pid/log 文件为 root 属主（-E 日志 0600），交还给调用用户，
  # 否则 sshmgr 实弹读审计日志报 permission denied（2026-12-01 云真机实跑暴露）。
  $SUDO chown "$(id -u):$(id -g)" "$LOG" "$DIR/sshd.pid" 2>/dev/null || true
}

stop() {
  [ -f "$DIR/sshd.pid" ] && $SUDO kill "$(cat "$DIR/sshd.pid")" 2>/dev/null
  rm -f "$DIR/sshd.pid"
  echo "stopped"
}

reload() { # 按当前配置文件重启（live-fire 改端口后调用）
  [ -f "$DIR/sshd.pid" ] && $SUDO kill "$(cat "$DIR/sshd.pid")" 2>/dev/null
  sleep 1
  $SUDO "$BIN" -f "$CFG" -E "$LOG"
  sleep 1
  $SUDO kill -0 "$(cat "$DIR/sshd.pid" 2>/dev/null)" 2>/dev/null && echo "reloaded on port $(grep -m1 '^Port ' "$CFG" | awk '{print $2}')"
  $SUDO chown "$(id -u):$(id -g)" "$LOG" "$DIR/sshd.pid" 2>/dev/null || true
}

case "${1:-}" in
  start) start ;;
  stop) stop ;;
  reload) reload ;;
  *) echo "usage: $0 start|stop|reload"; exit 2 ;;
esac
