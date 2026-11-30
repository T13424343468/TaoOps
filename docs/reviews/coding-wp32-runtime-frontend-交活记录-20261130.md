# 编码 WP32 交活记录：运行时前端页（runtime 新页，FR-B1-4 / FR-B1-7 / B9-3 同页承接）

日期：2026-11-30　|　责任：小雪（本体独立完成，分身额度未启动）

## 一、交付范围

WP32 = 49 项落码最后缺口的前端半边：WP14 守护引擎与 WP18 项目生命周期后端早已收口，本包补齐原型要求的 runtime 新页与中控端点分级，**49/49 全量收口**。

### 中控（.NET，server/）
- `Services/RuntimePolicy.cs`：RuntimePolicy 补 project_* 操作分级——project_list / project_status 只读（ReadOnly）；project_create / start / stop / enable / delete 变更（Operator）；未知 op（Admin，默认拒绝）。RuntimeOpRequest 增加项目字段（Kind / StartCmd / WorkDir / Port / Autostart / Enable，全部可选参数）；RuntimeOpArgs.Build 摊平项目字段（bridge key=value 契约，值可含等号/空格）。
- `Program.cs`：`POST /api/nodes/{id}/runtime` 端点按 op 前缀路由——`project_*` → `runtime.projects` 通道，其余 → `runtime.guard`（下发桥审计留痕）。
- `tests/RuntimeEndpointLiveFireTests.cs`：策略矩阵补 8 条 project 用例；Build_FlattensProjectFields 摊平契约测试；RuntimeProjectList_UnknownNode_Returns404 端点路由测试；旧调用改 `TimeoutMs: 30_000` 具名参数（新签名第 9 位置参数是 Kind）。
- `tests/GeoIpPolicyTests.cs`：**顺带修复存量真缺陷**——文件自 79c2d62 起缺 `using Xunit;`（TreatWarningsAsErrors 下该文件此前全量跑绿存疑），补齐。

### 前端（web/src/pages/Runtime.tsx 新建）
- 「运行时项目」标签：项目列表（名称/类型/启动命令/目录/端口/自启/状态）+ 新建弹窗（ID/名称/类型/启动命令/工作目录/端口/自启）+ 启动/停止/状态（运行态 Tag + PID/端口在线提示）/删除（Popconfirm）。
- 「进程守护」标签：规则列表（名称/匹配/方式/重启命令/冷却/启用开关/巡检态）+ 添加规则弹窗 + 启停 Switch（带全量字段回传 set）+ 立即巡检（存活/掉线 Tag + 汇总提示）/删除。
- 节点选择器（commandConnected 优先）；runtimeOp 调 `/api/nodes/{id}/runtime`；解析 `{"projects":[...]}` / `{"rules":[...]}` / `{"status":[...]}` JSON 输出。
- 接线：main.tsx import + `runtime` 路由；App.tsx NAV「站点与应用」组加「运行时」入口。
- `Runtime.test.tsx` 新建 8 条用例：加载（项目+规则双表）/启动/停止/状态（运行中 Tag）/新建弹窗全字段（antd Select 下拉点选）/项目删除（Popconfirm 确认）/立即巡检（存活 Tag）/规则启停开关/规则删除。测试基建顺带沉淀：antd 两字按钮自动插空格（「启 动」）用 whitespace-stripping normalizer + 按钮过滤统一匹配，避开「状态」列表头撞名。

## 二、测试实账

- Go：全仓 32 包全绿（`go test ./...` -count=1 实跑）。**本包 Go 侧零改动**——runtime.projects 通道与白名单 WP14/WP18 已注册，仅回归确认。
- dotnet：**1401/1401 全绿**（基线 1362 → +39：Runtime 矩阵 8 + 摊平契约 1 + 端点路由 1 + 既有波动口径修正；本轮 K8s 夹具偶发红未复现，红账①继续挂账观察）。
- 前端：tsc --noEmit 干净；vitest **70/70 全绿**（62 → +8：Runtime 页 8 条）；`npm run build` 生产构建通过。

## 三、实弹验证

- `scripts/testenv/projects-live-fire.sh`（WP18 口径复跑刷新证据）：真实 Node 项目创建 → 启动（pid=9493，端口拨测 HTTP 200）→ kill → 守护引擎拉起（新 pid=9500，HTTP 200）→ 停止（守护规则禁用）→ 删除，全链 PASS。证据 docs/reviews/live-fire-runtime-projects-20261130-211432.log。
- `scripts/testenv/runtime-live-fire.sh`（WP14 口径复跑）：/proc 自证 → 受控拉起 → kill 崩溃 → 再拉起新 pid → 注入防护拒绝 → 状态跨实例持久，PASS。证据 docs/reviews/live-fire-runtime-20261130-211510.log。
- **顺带修复实弹脚本存量缺陷**：runtime-live-fire.sh 缺 `PATH` 导出（projects 脚本有），非交互 shell 下 `go` 不可达且被 grep 管道吞错静默失败，补齐。
- 中控端点层：策略矩阵 31 条（含 project 8 条）+ 端点路由 404 测试覆盖；真实 HTTP 后端→真实 agent 全链由上述两脚本在 agent 层实弹，中控下发桥审计口径同 WP31。

## 四、分支账（WP32 节）

- Go 侧零改动，无新增欠账；runtime 包既有口径不变。
- 中控 RuntimePolicy 新增 project_* 分级与摊平逻辑：矩阵测试全臂覆盖（含未知 op 默认拒绝），**无新增豁免**。
- 前端 Runtime.tsx：8 条用例覆盖两标签全部交互臂；antd 弹窗/下拉/Popconfirm 均真实驱动。

## 五、受限项（如实标注）

- 前端页对真实节点的启停/巡检展示依赖节点在线；沙箱单测以桩覆盖，实弹以 agent 层两脚本真实进程链为准。
- K8s 夹具偶发红（红账①）本轮未复现，未根治口径不变。
- Docker/SQL Server 实弹待 Actions 窗口（进测试阶段首项，见 goal.md）。

## 六、制度动作

- 过闸：本包按 pack-gate 流程随出包日统一过闸（当前为编码期滚动收口）。
- 提交：commit + push 远端核验（源码持久化铁律）。
- 总线：签发通报 + send.py（无签名放行则补签）。
- **拍板结果落账（2026-11-30 老板亲令）**：①ro token 元数据可见性——不改；②出包日——不钉时间，全速；③代码签名——不签（交付附 SHA-256 校验说明）。
