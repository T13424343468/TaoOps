# v1.4 资源依赖零成本替代实弹边界报告

日期：2026-11-29 12:40 ｜ 执行：本体（沙箱实测）｜ 性质：研发阶段开工前边界核查，供拍板参考

## 结论速览

| 资源项 | 零成本替代 | 沙箱实测结果 | 能验证到 | 不能验证到（不实弹） |
|---|---|---|---|---|
| 对象存储 B2-4（MinIO 全实弹） | **MinIO 已不可用**（见下） | SeaweedFS 4.55 可起但工程化成本高 | S3 API 兼容层的备份上传/下载/列表流程 | MinIO 专属特性（管理 API/IAM/纠删码行为） |
| FUSE 挂载 B2-4 | 无替代 | /dev/fuse 不存在（复测确认） | 仅错误路径与降级提示 | 真实挂载读写 |
| 邮局 B6-1 外发 | 本地 SMTP 服务端 | aiosmtpd 本地回路实测通过（panel→本地 2525 收发 OK） | SMTP 客户端全流程：握手/认证/发信/收件解析 | 真实互联网投递、SPF/DKIM/收件方反垃圾 |
| 证书/DNS B6-1 真实签发 | pebble v2.10.3 + challtestsrv | 实测 ACME 目录接口存活（newAccount/newNonce/newOrder） | 完整 ACME 流程：账号/订单/DNS-01/HTTP-01 挑战/签发/续期 | 真实公共 CA（Let's Encrypt 生产）、真实域名所有权、公网传播 |
| 通知渠道 webhook | 本地 mock HTTP 端点 | 无技术障碍（普通 HTTP） | 请求格式/重试/签名逻辑 | 真实群机器人投递与限流行为 |

## 关键发现：MinIO 开源版已死（影响验收口径）

- 2026-11-29 实测 `dl.min.io/server/minio/release/linux-amd64/minio` 返回 **410 Gone**，官方声明：开源版 MinIO Server / mc / KES **已归档，不再维护、不再提供下载**（含历史社区版与热修版全部下架）。
- 影响：B2-4「MinIO 全实弹」验收口径**按原文已无法搭建**——不是沙箱限制，是官方不再分发。曾列二选一：
  - **A（建议）**：验收口径改为「S3 兼容 API 实弹」（SeaweedFS 等开源 S3 兼容服务端实测），MinIO 专属特性列入不实弹清单；
  - **B**：坚持 MinIO 原版——只能找非官方镜像的历史二进制（来源不可信，不建议用于实弹账）。

## 裁定记录（2026-11-29，已闭环）

- 老板令（2026-11-29）：「实测发现：MinIO 开源版已被官方下架，B2-4『MinIO 全实弹』找更好的替代品」；同日授权「你自行按照制度推进 把好关 不用等我拍板」。
- 调度核心据此裁定：**采用方案 A，实弹靶定为 SeaweedFS（S3 兼容）**。理由：Apache 2.0 许可、S3 兼容、单二进制零成本零服务器、实测可起；B 方案来源不可信，不用于实弹账。
- 口径同步：PRD v0.5（FR-B2-4① 及验收点）、设计选型 T2、架构图对象存储流、契约 R1、原型覆盖表与 05 册样例数据已同步改 SeaweedFS；MinIO 专属特性（IAM/纠删码/管理 API）入不实弹清单。

## SeaweedFS 4.55 实测细节（方案 A 的成本账）

- 单二进制可得（GitHub releases），master/volume/filer/s3 四进程可起，S3 端点可响应。
- 但在本沙箱踩到三处坑，须写成脚本固化，不能裸跑：
  1. 默认端口 8080（volume）、18081（volume gRPC）被沙箱常驻服务占用且占用者会自动重生，必须显式改端口（如 193xx 段）；
  2. master 异常退出后重启会触发「volume growth frozen after master state loss」安全态，需 `weed shell -master=…` 执行 `volume.growth.resume` 恢复（实测有效）；
  3. volume 须显式 `-max=N`（默认 0 会导致无可写卷）。
- 结论：**可行，固化启动脚本已入仓并实测通过**（scripts/testenv/weed-testenv.sh，a9eb2fa：start/stop/smoke/restart 四命令，重启韧性冒烟验证通过）。
- 追加实测踩坑（2026-11-29 下午，脚本固化过程）：④ `-max` 是节点总卷数上限、所有 collection 共享，设小了按 bucket 的按需扩容会报「no free volumes left」，测试环境用 -max=100；⑤ 4.55 的 filer 已无 `-dir` 旗标，本地存储落进程 cwd，须在专用子目录里启动防污染仓库；⑥ weed 优雅退出需数秒，stop 须等待进程清零再重启，否则新 volume 抢不到 gRPC 端口；⑦ 仓内 .weed/ 目录会被周期清理，二进制与数据须放 /root/workspace/.local/testenv/。

## 沙箱环境约束（测试包须知的通用事实）

- `/tmp` 与后台进程在轮次间会被回收：测试脚本、二进制、数据目录必须放仓库或持久目录，不能放 /tmp。
- 默认 `python3` 是无 pip 的 venv；系统解释器 `/usr/bin/python3.12` 才有 pip 装的库（aiosmtpd/boto3 已装）。
- `ss -tln` 在本沙箱输出不可靠，端口验证用 curl 实测。
- GitHub / pypi 出口可达；dl.min.io 410。

## 对拍板的影响

1. B2-4 验收口径改写（A/B 二选一）——建议随编码开工拍板一并定；
2. 其余三项零成本替代均实测可行，验收口径无需改，仅按上表「不能验证到」列标注不实弹项（与既有不实弹风险清单七项一致并细化）。
