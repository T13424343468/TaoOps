# 编码 WP3 交活记录：SSH 管理面全栈（FR-B9-5，2026-11-29）

- 交活人：小雪（调度核心，本体亲自编码；分身额度满，降级链本体承担，如实记录）
- 工作包：编码 WP3——SSH 管理面（B9-5：端口/密钥/登录日志/二次认证 + 回滚预案验证）
- 过闸依据：编码阶段开工过闸记录（同阶段续包）；开工第一动作拉总线（无新消息，最新为 MSG-20261129T1340 自家交活通报）。

## 交付内容

1. `agent/internal/modules/sshmgr/sshmgr.go`（新增，被控端）：`sshmgr.manage` 命令——
   - **端口**：get_config（生效行解析，多 Port 行收敛）、set_port（备份→写→`sshd -t -f` 校验→失败自动回滚）、rollback（副本先校验再写盘，全部失败拒绝写盘）、backups；
   - **密钥**：keys_list（SHA256 指纹）/keys_add（格式校验+去重）/keys_remove（按指纹）；
   - **登录日志**：logins（Accepted/Failed 正则解析，兼容 syslog 时间戳与 `sshd -E` 无时间戳两种格式，最新在前）；
   - **二次认证**：totp_status（模块探测如实报）/totp_enable（**防锁死前置**：模块缺失或公钥+密码认证全关时拒绝接线）/totp_disable（回滚入口）；PAM 备份与审计留痕（audit.jsonl）。
2. `agent/internal/modules/register.go`：注册 sshmgr 模块（路径：/etc/ssh/sshd_config、/root/.ssh/authorized_keys、dataDir/sshmgr 备份、logDir/sshd.log、/etc/pam.d/sshd）。
3. `server/Services/SshPolicy.cs`（新增，中控端）：操作→最低角色矩阵（只读 ReadOnly+；set_port/keys_*/totp_*/rollback 收紧 Admin；未知操作默认拒绝，口径同 SslPolicy）。
4. `server/Program.cs`：`POST /api/nodes/{id}/ssh` 下发端点（经 NodeCommandBridge 审计留痕，角色校验走 SshPolicy）。
5. 测试：`sshmgr_test.go`（15 条：配置解析/端口改写/校验失败自动回滚/回滚拒绝写盘/密钥 CRUD/日志解析/2FA 防锁死与接线解除/审计）+ `handler_test.go`（分发层逐 op 路由与错误路径 + toInt 形态）+ `live_test.go`（实弹门控）；`server/tests/SshPolicyTests.cs`（4 条：矩阵/未知操作/参数摊平含空格公钥）。
6. 实弹：`scripts/testenv/sshd-testenv.sh`（起靶/收靶/重载，端口 193xx 段、专用配置目录、StrictModes no 沙箱口径）+ `scripts/testenv/sshd-live-fire.sh`（全链留证脚本）。

## 测试与覆盖实账

- Go：全仓 **25 包全绿**；sshmgr 模块语句覆盖 **82.9%**（单测），runExec 等由实弹测试覆盖（live-fire 全链通过）。
- dotnet：**951/951 全绿**（WP2 934 → +17 用例：SshPolicyTests 矩阵与参数摊平）。
- 实弹修复三处测试基建问题（密钥重复生成提示、go test 相对路径、指纹定位口径），非产品缺陷，如实记录。

## 实弹验证（PRD 验收口径逐条）

| 验收点 | 实弹结果 |
| --- | --- |
| 端口管理 | 实读配置→改 19330→19331（真实 `sshd -t` 校验）→重启后新端口 ssh 回环公钥登录成功 |
| 回滚预案 | rollback 恢复 19330→重启后旧端口可达、新端口关闭；全部备份校验失败时拒绝写盘（控制台兜底口径） |
| 密钥管理 | 新钥添加→登录成功；按指纹删除→认证拒绝 |
| 登录日志 | 真实 sshd 日志解析出 Accepted/Failed 实录 |
| 二次认证 | PAM 模块缺失如实报 not_installed；防锁死拒绝逻辑单测实弹；真实模块接线待装包后复验（实弹受限标注，不冒充） |

证据：`docs/reviews/live-fire-sshmgr-20261129-162805.log`。

## 影响评估四问

1. **改了什么**：新增被控端 sshmgr 模块与中控 SSH 端点；不改既有模块行为。
2. **影响谁**：仅 SSH 管理面链路；既有 25 Go 包与 951 dotnet 用例零修改零回归。
3. **破坏性**：写操作全部先备份、`sshd -t` 校验通过才应用、失败自动回滚；2FA 启用有防锁死前置检查。对真实节点属高危变更面，已收紧 Admin。
4. **回滚**：单提交回滚整体摘除；运行期配置回滚走模块自带 rollback。

## 制度对照三行

- 一线一提交：本包单提交含源码+测试+实弹脚本+证据日志，push 后 ls-remote 核验。
- 验证滚动收口：落码即跑 Go 全仓与 dotnet 全量，分支账当包更新；实弹受限项如实标注不冒充。
- 实弹口径：PRD 验收点端口/回滚/密钥/日志四项真实 sshd 实弹通过并留证；2FA 模块接线实弹受限已标注。

## 交叉验收安排

分身额度未恢复，独立交叉验收待额度恢复后补；恢复前由阶段末质量评审把关（口径同 WP1/WP2）。
