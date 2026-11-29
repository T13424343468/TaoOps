# 编码阶段·编码工程师（调度核心亲自）·工作包 1 交活记录：S3BackupTarget（B2-4①）

- 日期：2026-11-29
- 岗位：编码工程师（调度核心亲自承担，§一21 核心模块编码；分身额度满，降级链如实记录）
- 工作包：编码阶段·编码工程师·S3 备份目标核心模块（契约 /api/backup/targets/s3 CRUD + S3 签名 v4 客户端子集 + 凭据密文落库）

## 交付物

| 件 | 位置 | 说明 |
|---|---|---|
| 源码（一线一提交） | server/Security/SecretCipher.cs | AES-256-GCM 凭据加密助手：密钥文件 dataDir/secret.key 自动生成收紧权限；密文格式 [12B nonce][cipher][16B tag]；失败路径零明文 |
| 源码 | server/Services/S3Backup/S3SigV4.cs | 签名 v4 纯函数：canonical request→string to sign→HMAC 派生链→Authorization 头；S3 canonical URI 逐段编码不归一化 |
| 源码 | server/Services/S3Backup/S3Client.cs | 备份子集客户端：PutObject/GetObject/DeleteObject/ListObjectsV2；路径式+虚拟主机式；失败给可读原因（HTTP 状态+截断短语），不裸错误码直出 |
| 源码 | server/Services/S3Backup/S3TargetStore.cs | 目标存储：JSON 真源 dataDir/backup/s3_targets.json，tmp+move 原子写（口径同 WafRuleStore）；AK/SK 密文落盘；损坏文件空集容错；Unseal 仅备份执行链路可调 |
| 端点 | server/Program.cs | /api/backup/targets/s3 GET/POST/DELETE；接口只回脱敏指纹（AK 首四位+掩码），凭据永不出接口 |
| 单元测试 | server/tests/S3BackupTargetTests.cs | 12 用例：签名 v4 双向量交叉验证（AWS 文档派生链 f4780e2d… + 独立 Python 实现同值）、canonical URI、ListV2 解析、密文往返+篡改检测、存储 CRUD+落盘无明文 |
| 单元测试 | server/tests/S3BackupTargetWave2Tests.cs | 13 用例：mock HttpMessageHandler 全路径（签名头实弹断言、失败态可读原因、长短语截断）、损坏密钥重生成、短密文拒绝、损坏 JSON/"null" 字面量容错、缺省 region、短 AK 掩码、空库删除 |

## 实拍抓出真缺陷并修复（1 项）

- **S3TargetStore.Load 损坏 JSON 抛裸异常**：初版 `JsonSerializer.Deserialize` 对损坏文件直接抛 JsonException 穿透接口层。修复：ReadFileLocked 捕获 JsonException 按空集容错（口径同 KubeClusterStore 三态），下次保存即重建。修复后由 Store_CorruptJsonFallsBackToEmpty 用例实弹验证。

## 影响评估四问（项目经理规范七）

1. **影响面**：中控新增独立模块（Security/S3Backup 目录）+ Program.cs 服务注册与 3 端点；不触碰既有模块与被控端。
2. **回归面**：无破坏——全部为新增文件；Program.cs 仅追加注册与端点，既有 894 用例全数保留并通过（919/919）。
3. **取舍**：自实现签名 v4（约 200 行）vs 引入 AWS SDK（依赖重、引入面大）——按选型 T2 取自实现，天然兼容 OSS/COS/七牛/SeaweedFS，零厂商锁定；不做完整 S3 客户端面（契约边界）。
4. **验证面**：定向回归=新模块 25 用例（签名向量交叉验证+mock 实弹）；全测=919/919 全绿（-m:1）；覆盖率=类级条件数 4662/4856，新模块 92/96，余 4 条件防御性不可达已入豁免清单；待真机验证=真实 SeaweedFS 实弹上传/下载/恢复链路（编码期后续包接 SeaweedFS 启动脚本固化后实弹）。

## 交活制度对照三行

1. 制度要求：源码一线一提交、单元测试与自测记录、影响评估四问落档、交活制度对照三行——本记录即对照，全部满足。
2. 制度要求：核心模块由独立分身交叉验收，不给自己放行——分身额度满，交叉验收挂账待额度恢复补做；恢复前由阶段末质量评审把关（降级链如实记录）。
3. 制度要求：验证滚动收口——本包落码即跑全测与分支账（对账表-分支账、对账表-豁免清单已同步），未积压到期末。

## 自测结论

919/919 全绿（dotnet test -m:1，含覆盖率模式复跑）；零错零警（TreatWarningsAsErrors=true 下编译通过）。
