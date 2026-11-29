# 编码 WP9 交活记录：开放 API B10-2（FR-B10-2）

- 日期：2026-11-29；提交：（见 git log，远端 ls-remote 核验一致）
- 范围：开放 API token 体系 + 权限分级中间件 + /api/openapi/tokens CRUD（契约 §2 B10-2 行；T11）

## 交付内容
- 中控新文件 `server/Services/OpenApiAuth.cs`：
  - `OpenApiTokenStore`：CSPRNG 明文 token（`tao_` 前缀 base64url 32 字节）→ SHA-256 哈希落盘 `dataDir/openapi/tokens.json`；明文只在创建响应返回一次，列表与落盘均无明文无哈希泄露；撤销即失效（重复撤销/不存在返回 false）。
  - `OpenApiPolicy`：ro/rw 两级 scope 单一正源——ro 只放行 GET，rw 全放行，未知 scope 默认拒绝。
  - `OpenApiMiddleware`：仅接管 `/api/openapi/*` 前缀（其余路径原样让路给既有 AuthMiddleware）。校验次序：API token 哈希比对 → Admin 会话兜底（首个 token 由界面签发，避免鸡生蛋）。无 token/坏 token/已撤销 → 401；ro token 打写方法 → 403；身份写入 `taoops.user/role` 供外层审计中间件留痕。
- `server/Auth/AuthMiddleware.cs`：最小增量——`/api/openapi/*` 前缀让路（由 OpenApiMiddleware 接管），不触碰既有判定逻辑。
- `server/Program.cs`：DI 注册 `OpenApiTokenStore`；中间件次序改为 审计(外)→OpenApi→Auth(内)；端点三条：
  - `GET /api/openapi/tokens`：列表（id/name/scope/created/revoked，不含哈希）。
  - `POST /api/openapi/tokens`：创建（name 必填 400、scope 仅 ro/rw 400），响应含一次性明文；审计 `openapi.token` 落哈希链账本。
  - `DELETE /api/openapi/tokens/{id}`：撤销，404 兜底；审计同上。

## 实账
- Go：27 包全绿（WP9 为中控侧工作包，Go 被控端无改动，全仓回归确认无破坏）。
- dotnet：1027/1027 全绿（1005 → +22：`tests/OpenApiTests.cs`——存储生命周期 4 条（明文一次性/SHA-256 独立复算/往返与篡改/撤销幂等/落盘重载）+ 中间件矩阵 10 条（无 token 401、坏 token 401、ro GET 放行、ro 写 403、rw 写放行、rw GET 放行、撤销后 401、Admin 会话引导放行、非 Admin 会话 401、非 openapi 路径原样让路）+ scope 策略矩阵 8 条）。
- 实弹：`docs/reviews/live-fire-openapi-20261129-192311.log`——真实 HTTP 全链 17 项全过：bootstrap→登录→Admin 会话建 rw token→rw GET/POST 放行→经 rw token 建 ro token→ro GET 200/ro POST 403→落盘核验（tokens.json 无明文、SHA-256 哈希在盘）→撤销 200→撤销后调用 401→重复撤销 404→审计账本 9 条 `openapi.token` 哈希链留痕。终判 `LIVE-FIRE-OK openapi`。
- 红账（如实）：
  - 开工闸 `scripts/pack-gate.sh` 首跑被既有挂账拦截：`docs/对账表-分支账.md`「删号不吊销会话是否改为删除即吊销，挂账待老板拍板」——非 WP9 范围，未擅自清账，出包闸以最终提交+推送后复跑为准。
  - 实弹前两跑中断未计入证据（一次服务进程随命令回收全 000，一次脚本断言笔误 bootstrap 期望 201 实为 200），已修正脚本后第三跑全过；中断日志已清理，过程如实记录于此。
  - 首版端点审计未填 Ts（沿用 push.channel 既有写法会落 Ts:0），已在本工作包新端点补齐；既有端点的 Ts:0 属既有口径，只记录不擅改。
  - ro token 可列出全部 token 元数据（含名称）——scope 模型内 GET 即读，未做元数据级过滤，如需收紧待老板拍板。

## 验收对照（T11 / 契约 B10-2）
- Token 体系（创建/列表/撤销，SHA-256 哈希存储，明文一次性）✅（实弹）
- 权限分级中间件（ro/rw，401/403 分明）✅（单测矩阵+实弹）
- /api/openapi/tokens CRUD ✅（实弹）
- 调用审计 ✅（实弹哈希链账本核验）
