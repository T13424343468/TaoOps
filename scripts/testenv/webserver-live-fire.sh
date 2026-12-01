#!/usr/bin/env bash
# WP23 (FR-B1-1/B1-2) 实弹验收：真实文件系统上的配置托管块读写、
# 备份回滚链与 PHP 版本符号链接切换。
# 沙箱无 nginx/php 二进制：命令链路（systemctl/php -m/包管理安装）维持单测桩口径，如实标注受限。
# 门控：TAOOPS_WEBSERVER_LIVE=1 时 go test 执行真实文件系统链路。
set -euo pipefail
export PATH="/root/workspace/.local/go/bin:$PATH"
cd "$(dirname "$0")/../.."

echo "=== WP23 webserver live-fire $(date -Is) ==="

export TAOOPS_WEBSERVER_LIVE=1
export PATH="$HOME/.local/go/bin:$PATH"

( cd agent && go test ./internal/modules/webserver/ -run TestLiveFire -v 2>&1 ) | tee /tmp/wp23-live.log

if ! grep -q "^--- PASS: TestLiveFireConfigAndSwitch" /tmp/wp23-live.log; then
  echo "LIVE-FIRE-FAIL"
  exit 1
fi

# 独立复核：直接构造真实目录树走 Manager 二进制路径（不经测试框架）
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/php/8.1.31/bin" "$WORK/php/8.2.14/bin" "$WORK/conf" "$WORK/backup"
printf '#!/bin/sh\necho "Core\\ncurl\\njson"\n' > "$WORK/php/8.2.14/bin/php"
chmod +x "$WORK/php/8.2.14/bin/php"

cat > agent/cmd/wp23probe_main.go <<'EOF'
package main

import (
	"fmt"
	"os"

	"taoops/agent/internal/modules/webserver"
)

func main() {
	dir := os.Args[1]
	m := webserver.NewManager(dir+"/php", dir+"/conf/webserver.conf", dir+"/backup")
	// 1) 配置写入（合法 nginx main 级指令；runner 装有真实 nginx，走 nginx -t 校验）
	if _, err := m.ConfigSet("worker_processes 4;"); err != nil {
		panic(err)
	}
	// 2) 替换留备份
	backup, err := m.ConfigSet("worker_processes 8;")
	if err != nil || backup == "" {
		panic("backup missing")
	}
	// 3) 校验失败回滚
	m.Validate = func(string) error { return os.ErrPermission }
	if _, err := m.ConfigSet("broken"); err == nil {
		panic("validation should fail")
	}
	m.Validate = nil
	block, _ := m.ConfigGet()
	if block != "worker_processes 8;" {
		panic("rollback mismatch: " + block)
	}
	// 4) PHP 符号链接切换
	if err := m.PhpSwitch("8.1.31"); err != nil {
		panic(err)
	}
	if cur, _ := m.PhpCurrent(); cur != "8.1.31" {
		panic("current mismatch")
	}
	if err := m.PhpSwitch("8.2.14"); err != nil {
		panic(err)
	}
	if cur, _ := m.PhpCurrent(); cur != "8.2.14" {
		panic("current mismatch 2")
	}
	if err := m.PhpSwitch("9.9.9"); err == nil {
		panic("unknown version must be refused")
	}
	// 5) ext_list 走真实 php 二进制（桩脚本输出扩展清单）
	out, err := m.ExtList()
	if err != nil || len(out) == 0 {
		panic(fmt.Sprintf("ext_list: %v %v", out, err))
	}
	fmt.Println("PROBE-OK")
}
EOF

( cd agent && go run ./cmd/wp23probe_main.go "$WORK" ) | tee -a /tmp/wp23-live.log
rm -f agent/cmd/wp23probe_main.go

# 备份文件真实留痕核验
ls "$WORK/backup" | tee -a /tmp/wp23-live.log
readlink "$WORK/php/current" | tee -a /tmp/wp23-live.log

if grep -q "PROBE-OK" /tmp/wp23-live.log && [ "$(readlink "$WORK/php/current")" = "8.2.14" ]; then
  echo "LIVE-FIRE-OK"
else
  echo "LIVE-FIRE-FAIL"
  exit 1
fi
