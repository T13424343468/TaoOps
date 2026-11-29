# 编码 WP2 交活记录：S3BackupExecutor 备份执行链路（B2-4①，2026-11-29）

- 交活人：小雪（调度核心，本体亲自编码；分身额度满，降级链本体承担，如实记录）
- 工作包：编码 WP2——SeaweedFS 实弹接线（B2-4① 收口）
- 过闸依据：编码阶段开工过闸记录（gates/编码阶段开工过闸记录-20261129.md，同阶段续包）；开工第一动作拉总线核验 MSG-20261129T1326（SeaweedFS 实弹靶固化脚本 a9eb2fa 已入仓实测通过），复用其靶场不重复造靶。

## 交付内容

1. `server/Services/S3Backup/S3BackupExecutor.cs`（新增）：PRD v0.5 验收链全链执行器——建桶（幂等，可关）→ 备份上传 → 落桶校验（ListObjectsV2 前缀命中，防"上传 200 但对象不可见"的假成功）→ 恢复下载字节级比对；任一步失败抛可读异常（口径同 S3Client）；附 RestoreAsync（还原侧入口）与 ProbeAsync（连通性探测）、ProbeObjectKey/ProbePayload（时间戳+随机段防碰撞）。
2. `server/Services/S3Backup/S3Client.cs`：新增 CreateBucketAsync（409/405 幂等臂，验收链第一步"建桶"）。
3. `server/Program.cs`：`POST /api/backup/targets/s3/{id}/verify`（全链验证，502 带可读原因）与 `POST /api/backup/targets/s3/{id}/probe`（连通性探测）；凭据 Unseal 仅在执行链路内部，接口不回明文（口径同 WP1）。
4. `server/tests/S3BackupExecutorTests.cs`（新增 13 条）：全绿路径、建桶幂等两臂（409/405）、建桶失败可读异常、上传失败、落桶列举未命中、恢复比对不一致、空键/空载荷拒绝、跳过建桶、Restore、Probe 两态、ProbeObjectKey/Payload 形状。
5. `server/tests/S3BackupLiveFireTests.cs`（新增 1 条实弹门控）：仅 TAOOPS_S3_LIVE_ENDPOINT 注入时执行，普通单测环境静默跳过，不冒充实弹。
6. `scripts/testenv/s3-live-fire.sh`（新增）：实弹验证脚本——weed-testenv.sh 起靶 → 冒烟 → dotnet test 实弹用例 → 留证日志入 docs/reviews/。
7. 实弹证据：`docs/reviews/live-fire-s3backup-20261129-133306.log`（SeaweedFS 4.55 @127.0.0.1:19303，冒烟 put/get OK + 实弹全链 Passed 1/1）。

## 测试与覆盖实账

- 全量：**934/934 全绿**（dotnet 10.0.404，`-m:1`；WP1 919 → +14 用例 +1 实弹门控）。
- 类级条件数：4662/4856 → **4694/4892**（豁免后可达分支 100% 口径维持）。
- 新模块：S3BackupExecutor 分支 **100%**；S3Client.CreateBucketAsync **100%**；S3Client 类剩余未覆盖臂仍为既有豁免项（:122 ReasonPhrase null 臂），**无新增欠账**。
- 实拍修复：初版测试假服务端两处缺陷（建桶路径带尾斜杠被误判为对象上传、列举分支被对象 GET 抢占 404）——属测试基建缺陷非产品缺陷，如实记录。

## 影响评估四问

1. **改了什么**：新增备份执行器与两个端点，S3Client 增一个方法；不改既有 CRUD 端点行为与存储格式。
2. **影响谁**：仅 B2-4① 备份链路；S3TargetStore/SecretCipher 零改动；既有 919 用例零修改零回归。
3. **破坏性**：无。verify/probe 均为只增端点；verify 会向目标桶写入探测对象（taoops-verify/ 前缀），对真实云桶属预期行为，探测对象不自动清理（SeaweedFS 靶场由实弹脚本管理）。
4. **回滚**：单提交回滚即可整体摘除，无数据迁移。

## 制度对照三行

- 一线一提交：本包单提交含源码+测试+脚本+证据日志，push 后 ls-remote 核验。
- 验证滚动收口：落码即跑全量单测与覆盖率，分支账当包更新，豁免清单无新增。
- 实弹口径：PRD v0.5 验收点「SeaweedFS 建桶→备份上传→文件落桶校验→恢复下载还原一致」全链实弹通过并留证，不冒充实弹（实弹用例环境门控显式声明）。

## 交叉验收安排

分身额度未恢复，独立交叉验收待额度恢复后补；恢复前由阶段末质量评审把关（口径同 WP1 过闸记录第 3 条）。
