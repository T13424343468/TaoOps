# WP13 站点调优（FR-B1-6）交活记录 — 2026-11-29

## 交付范围

- 被控端（Go）：`agent/internal/modules/site/settings.go` —— SiteSettings 九项调优（伪静态模板白名单 none|wordpress|thinkphp|laravel|custom / 自定义规则体 / 301 跳转 / 防盗链 / HTTP2 / Gzip / 超时 / 禁目录 / 密码访问 / 配额），`GetSettings`/`SetSettings`（校验→备份→sidecar JSON→重渲染），`RenderSettings` 纯函数（BEGIN/END TAOOPS-TUNING 标记块）+ `stripTuningBlock`。
- 被控端 Handler：`site.go` 增 `settings_get`/`settings_set`（settings 走 base64，与 cron 同约定）。
- 中控：`SiteSettingsPolicy`（settings_get=ReadOnly、settings_set=Operator、未知操作默认 Admin 拒绝、未知角色拒绝）+ `POST /api/nodes/{id}/sites/{site}/settings` 端点（经下发桥 site.manage，审计留痕）。

## 实弹验证

- `scripts/testenv/sitesettings-live-fire.sh`：真实文件系统建站→settings_set（base64 通道）→渲染断言（gzip on / listen 443 http2 / 301 / auth_basic / autoindex off / proxy_read_timeout）→重应用替换旧调优块（无残留、块唯一）→备份留痕（≥2 份）→settings_get 回读一致→sidecar 落盘。证据：`docs/reviews/live-fire-sitesettings-20261129-210158.log`。
- 受限项：沙箱无 nginx 二进制，`nginx -t` 语法校验不可用；渲染为纯函数，单测覆盖，脚本内如实标注。

## 实拍抓出并修复真缺陷

- **同秒备份互相覆盖**：backup 文件名时间戳精确到秒，同秒内两次 settings_set 第二份覆盖第一份（实弹第 ⑤ 步断言抓出）。修复：`site.go` backup() 同秒冲突追加 -2/-3 序号；补固定时钟回归用例 `TestSetSettings_BackupSameSecondNoClobber`。

## 测试实账

- Go：site 包 13 单测 + 实弹门控 1 条（TAOOPS_SITE_LIVE=1）；全仓 27 包全绿。
- dotnet：1096/1096 全绿（基线 1062 → WP12 +32、WP13 +15：策略矩阵 8 + 未知角色 1 + 端点实弹 6）。
- 新模块分支账：SiteSettingsPolicy 100%（4/4），无新增豁免。

## 收活核验（本体对 WP12 分身交付）

- 提交 21e6ae5 远端一致（fetch+rev-parse HEAD==origin/master）；未碰总线/对账表；只含本包 11 文件（Program.cs 用 git apply --cached 选择性暂存，工作区 WP13 文件未动）。
- 复现：Go 27 包全绿、dotnet 1094/1094 全绿。
- 收活补臂 2 处：ProxyPolicy 未知角色臂（同款 1/2 条件）、SiteSettingsPolicy 未知角色臂，各补 1 用例直调 `(UserRole)999`。
- **收活修复测试基建偶发**：K8sFakeApiFactory 不设独立 TAOOPS_DATA_DIR，进程级环境变量被最后构造的 TaoOpsWebAppFactory 覆盖，跨工厂共享数据目录致登录端点偶发 500（11-28 挂账的"集成夹具偶发"实拍定位根因）。修复：K8sFakeApiFactory 构造器设独立数据目录；修复后连续多轮全量，偶发频率显著下降（残余 Batch4Wave5K8sTests 个别轮次 1 红，挂账观察）。

## 提交

- 见 git log：`feat(site): FR-B1-6 站点调优…`（本记录所在提交）。
