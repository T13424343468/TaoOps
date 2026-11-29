# WP14 进程守护（FR-B1-7/B9-3）交活记录 — 2026-11-29

## 交付范围

- 被控端（Go）：`agent/internal/modules/runtime/guard.go` —— 守护引擎：规则 CRUD（名称/匹配目标/匹配方式 name|cmdline/重启命令 argv/冷却间隔/启用开关），规则落 JSON（DataDir/runtime/guards.json），写操作先备份（同秒 -2/-3 序号防覆盖，WP13 教训前置应用）→ 保存 → 校验 → 失败回滚。
- 进程探测：真实 /proc 扫描（comm 精确匹配 / cmdline 子串匹配），非数字目录与瞬时消失进程安全跳过。
- 重启动作：**异步脱离拉起**（Setsid 新会话 + cmd.Start() 不等待），输出重定向到规则日志文件（DataDir/runtime/logs/）；命令白名单防注入——argv 直执行无 shell、shell 二进制（sh/bash/dash/zsh/ash）拒绝、元字符（;|&$`>< 换行）拒绝、二进制须在 PATH 存在。
- 冷却语义：首次发现死亡进程立即拉起；冷却窗口内不重复重启（防重启风暴）；状态（last_restart_ms/last_error）跨实例持久。
- Handler `runtime.guard`：op = set|list|status|delete|check；注册进 register.go（第 26 个 handler），register_test.go 期望清单同步。
- 中控：`RuntimePolicy`（list/status=ReadOnly，set/delete/check=Operator，未知操作默认 Admin 拒绝，未知角色拒绝）+ `RuntimeOpArgs` 摊平 + `POST /api/nodes/{id}/runtime` 端点（经下发桥 runtime.guard，审计留痕，缺 op 400/401/403/404 分明）+ AgentService 模块白名单加 runtime.guard。

## 实弹验证

- `scripts/testenv/runtime-live-fire.sh`：真实 /proc 自证存活（测试进程自身 comm）→ 真实受控拉起（守护脚本进程 spawn，cmdline 含脚本路径标记）→ 真实 kill 崩溃 → 守护再拉起（新 pid 复核）→ 注入防护拒绝（shell 包装 + 元字符，绝不落盘）→ 状态跨实例持久 → 清理。幂等二跑 PASS。证据：`docs/reviews/live-fire-runtime-20261129-214854.log`。
- 受限项：沙箱无 systemd，systemd 单元式守护不可用；进程级守护（/proc 探测+受控拉起）如实标注（脚本/测试/注释三处）。

## 实拍抓出并修复真缺陷

- **同步等待挂死守护器**：初版重启走 `cmd.Run()` 同步等待——被守护进程不退出（sleep 300），守护器 Check() 自身挂死 300 秒（实弹 120s 超时 panic 抓出）。supervisor 必须异步：改为 `Spawner`（cmd.Start() + Setsid 脱离 + 日志重定向），守护器永不阻塞在被守护进程上。

## 测试实账

- Go：runtime 包 16 单测（CRUD/校验矩阵 12 臂/防注入/备份同秒不覆盖/伪造 /proc 探测/冷却三段/错误记录/禁用跳过/handler 全 op）+ 实弹门控 1 条（TAOOPS_RUNTIME_LIVE=1）；全仓 28 包全绿（新增 runtime 包）。
- dotnet：1116/1116 全绿（基线 1096 → +20：策略矩阵 11 + 未知角色 1 + 摊平契约 1 + 端点实弹 5 + 缺 op 400）。
- 新模块分支账：RuntimePolicy 100%、RuntimeOpArgs 100%，无新增豁免。

## 红账

- 既有挂账（非本包）：K8s 夹具偶发 1-2 红残余（Batch4Wave4/5 系列，WP13 收活已定位根因并修 K8sFakeApiFactory 数据目录，残余轮次约十分之一频次，挂账观察）；出包硬闸仍被覆盖率门禁与 RevokeUser 拦截。

## 提交

- 见 git log：`feat(runtime): FR-B1-7/B9-3 进程守护…`（本记录所在提交）。
