# 编码 WP5 交活记录：统一软件管理（FR-B9-1）

- 日期：2026-11-29；提交：3a0f4208（远端 ls-remote 核验一致）
- 范围：已装软件面板——启停/卸载/版本切换（PRD v0.5 FR-B9-1；契约 apps 模块行）

## 交付内容
- 被控端新模块 apps（第 21 个模块）：list（dpkg/rpm 双后端）、service（systemctl 白名单动作 start/stop/restart/status，单元名消毒防注入）、uninstall（dpkg --remove / rpm erase）、versions/version_switch（VersionsDir 多版本目录 + current 符号链接原子切换，先校验版本存在再重指向）。
- 中控：AppsPolicy（list/versions ReadOnly；service/uninstall/version_switch Operator；未知默认拒绝）+ POST /api/nodes/{id}/software 下发端点（/apps 已被 FR-A24 应用部署占用，路由避让）。

## 实账
- Go 25 包全绿；apps 语句覆盖 82.4%（dpkg/rpm 双路径、注入防护、版本切换生命周期、错误分支均覆盖）。
- dotnet 969/969 全绿（958→+11）。
- 实弹：scripts/testenv/apps-live-fire.sh 全链通过——真实 dpkg 列表→真实卸载（沙箱小包 sl 装后经模块卸净，dpkg -s 复核）→版本切换（真实目录+符号链接 1.0→2.0 切换复核）。
- 红账：systemctl 服务启停沙箱无 systemd，实弹受限如实标注（单测桩覆盖动作白名单与错误分支）；实弹首跑修正 dpkg 卸载参数（remove -y → --remove），属产品代码修正已入提交。

## 验收对照（PRD v0.5 FR-B9-1）
- 已装软件面板：列表 ✅（实弹）；启停 ✅（桩+受限标注）；卸载 ✅（实弹）；版本切换 ✅（实弹）。
