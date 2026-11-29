# WP23 交活记录：Web 服务器与 PHP 多版本管理（FR-B1-1/B1-2）

- 日期：2026-11-30
- 承接：PRD v0.5 FR-B1-1（Web 服务器管理）/ FR-B1-2（PHP 多版本与扩展）；原型承接面 env 页扩展（B1-1/B1-2），前端落网站页「Web 服务器与 PHP」卡片
- 执行：调度核心本体（WP23 分身 max_turns 失败且无落盘产物，按降级链本体重做）

## 交付范围

- 被控端新增 `agent/internal/modules/webserver`（第 22 个模块）：
  - `Detect`：nginx/apache2/httpd/php-fpm 探测（which + -v 版本解析，apache 双二进制去重）
  - `Service`：动作白名单（start/stop/restart/reload/status）+ 单元名消毒（空名/空白/`;`/`&`/`|` 拒绝）
  - `PhpVersions`/`PhpSwitch`/`PhpCurrent`：多版本目录 + `current` 符号链接原子切换（临时链接 → rename；先校验版本存在再重指向；路径消毒防穿越）
  - `ExtList`/`ExtInstall`：扩展列表走当前版本 `bin/php -m`；安装走 dpkg/rpm 双后端（名称消毒）
  - `ConfigGet`/`ConfigSet`：托管块（`# TaoOps-managed begin/end` 标记）读写；变更前时间戳备份（同秒碰撞追加序号，WP13 同款问题预防性规避）；校验失败自动回滚原文件（无原文件则清理半成品）；校验器优先 `nginx -t`（在位时），否则结构校验（花括号配平），可注入
- 中控侧：`WebServerPolicy`（detect/php_versions/php_current/ext_list/config_get 只读 ReadOnly；service/php_switch/ext_install/config_set 限 Operator；未知操作默认 Admin 拒绝）+ `POST /api/nodes/{id}/webserver` 下发端点（op 缺失 400，经下发桥审计留痕）
- 前端：网站页新增「Web 服务器与 PHP」卡片——探测结果展示、PHP 版本列表与一键切换（当前版本高亮禁用）

## 测试实账

- Go：webserver 包 26 条用例（两波）全绿，语句覆盖 95.3%；全仓 31 包全绿（`go test ./... -p 1`）
- dotnet：全量 **1274/1274 全绿**（基线 1251 → +23：策略矩阵 14 + 端点集成 9）
- vitest：39/39 全绿；`npm run build` 成功；`tsc --noEmit` 零错
- 豁免清单：6 个未覆盖块逐条定性入 WP23 节（1 处实弹覆盖口径 + 5 处防御性不可达），可达臂全清

## 实弹验证

- `scripts/testenv/webserver-live-fire.sh`（门控 TAOOPS_WEBSERVER_LIVE=1）：
  - 门控用例 + 独立探针双通道：真实文件系统配置托管块写入 → 替换留备份（备份文件真实落盘，同秒两份序号留痕）→ 校验失败回滚复核 → PHP 版本符号链接原子切换（8.1.31 → 8.2.14，readlink 复核）→ 未知版本拒绝 → ext_list 走真实可执行桩
  - 证据：`docs/reviews/live-fire-webserver-20261130-042500.log`（LIVE-FIRE-OK）

## 实拍抓出缺陷（已修）

1. `replaceBlock` 切片下标错位（blockBegin 长度重复计入）导致越界 panic——单测实拍抓出，修正块尾绝对下标计算
2. 无既有托管块时 `replaceBlock` 直接返回原文不落块——改为追加到文件末尾（空文件即全新写入）
3. 实弹脚本桩 php 无输出致 ext_list 空断言失败——测试脚本修正（桩补 echo），非产品缺陷

## 受限项（如实标注，不冒充实弹）

- 沙箱无 nginx/php-fpm 二进制：`nginx -t` 语法校验降级结构校验（有 nginx 时自动切换真实 -t，两臂单测覆盖）；systemctl 服务启停、包管理扩展安装链路维持单测桩口径
- 真实 PHP 多版本共存需发行版装包（remi/sury 等），生产环境版本目录对齐 `VersionsDir` 约定即可用

## 纪律

- 未发总线（按新规由调度核心统一发）；未动他人交活记录与豁免清单既有章节（仅新增 WP23 节）；提交后 fetch 核验远端一致
